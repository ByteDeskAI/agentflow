package aisession

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/jsonrpc"
)

// Resume (ADR "Phase 10A resume", R17 to R20, and "Phase 10A amendments
// from the lanes" rows 4 to 6): a new ai run session that starts by asking
// the harness to reload an ended session's conversation (session/load)
// instead of session/new, then runs one prompt turn and takes follow-ups
// like any other.

// Files beside session.json, each 0600 and written once: the exact ACP
// sessionId (session.json keeps it sanitized and cut to 128 bytes, so it
// cannot be used), and the mode the session started in. Neither is ever
// put in an event, a log or an audit line.
const (
	agentSessionFile = "agent-session.id"
	agentModeFile    = "agent-session.mode"
)

// maxAgentSessionID is the longest ACP sessionId agentflow keeps.
const maxAgentSessionID = 1024

// ResumeNote is the fixed line of every resume confirmation.
const ResumeNote = "The harness reloads its own record of this conversation, which agentflow cannot read or check."

// ResumePlan is what a resume's confirmation adds to the ai run summary.
type ResumePlan struct {
	Session ID     `json:"session"`              // the session it continues
	Ended   string `json:"ended,omitempty"`      // RFC 3339
	First   string `json:"first_line,omitempty"` // the first line of its first prompt, when kept
	Note    string `json:"note"`                 // ResumeNote
}

// printableASCII reports whether s is 1 to max bytes of printable ASCII.
func printableASCII(s string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// writeAgentSession writes agent-session.id and agent-session.mode once:
// the ID only when it is at most 1,024 bytes of printable ASCII (otherwise
// the session cannot be resumed), the mode when it is set.
func (s *fileStore) writeAgentSession(id ID, agentSession, mode string) {
	if !printableASCII(agentSession, maxAgentSessionID) {
		return
	}
	if err := writeExclusive(s.path(id, agentSessionFile), []byte(agentSession)); err != nil {
		return
	}
	if printableASCII(mode, 128) {
		_ = writeExclusive(s.path(id, agentModeFile), []byte(mode))
	}
}

// readSmall reads a regular file of at most max bytes, without following
// a link.
func readSmall(path string, max int64) (string, bool) {
	b, err := readGuarded(path, max)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// readAgentSession returns the exact ACP sessionId of id and the mode it
// started in ("" when none was recorded); ok is false when the ID was not
// kept.
func (s *fileStore) readAgentSession(id ID) (agentSession, mode string, ok bool) {
	agentSession, ok = readSmall(s.path(id, agentSessionFile), maxAgentSessionID)
	if !ok || !printableASCII(agentSession, maxAgentSessionID) {
		return "", "", false
	}
	if m, ok := readSmall(s.path(id, agentModeFile), 128); ok && printableASCII(m, 128) {
		mode = m
	}
	return agentSession, mode, true
}

// ---- the checks (Prepare) ----

// resumeFrom runs the checks that need only the old record: who may
// resume it (owner decision 6), not_found outside the caller's scope,
// resume_kind and running (R17).
func (m *manager) resumeFrom(ctx context.Context, r StartRequest, req Requester) (Session, error) {
	if !ValidID(string(r.Resume.From)) {
		return Session{}, refuse(AnswerNotFound, "There is no such session.", "List the sessions with agentflow ai status.")
	}
	st, err := m.store()
	if err != nil {
		return Session{}, err
	}
	old, err := m.scoped(ctx, st, r.Resume.From)
	if err != nil {
		if errors.Is(err, ErrNoSession) {
			return Session{}, refuse(AnswerNotFound, "There is no such session.", "List the sessions with agentflow ai status.")
		}
		return Session{}, err
	}
	if chat := AssistantFrom(ctx); chat != "" && (old.Chat != chat || old.ChatClosed || req.Kind != RequesterPerson || req.Surface != SurfaceConsole) {
		// The Assistant continues its own chat only.
		return Session{}, refuse(AnswerNotFound, "There is no such session.", "")
	}
	switch {
	case req.Kind == RequesterAgent && old.StartedBy.Kind != RequesterAgent:
		return Session{}, refuse(AnswerNeedsPerson, "An agent may resume only a session an agent started.", "Ask the person to run agentflow ai resume in their own terminal.")
	case old.Kind != "" || old.Elsewhere:
		return Session{}, refuse(CodeResumeKind, "Only an ai run session can be resumed: never a draft, a delegated session or a compare run.", "Start a new session with agentflow ai run.")
	case old.State != StateEnded:
		return Session{}, refuse(RefuseRunning, "The session has not ended.", "Send it a turn with agentflow ai send, or wait for it to end.")
	}
	return old, nil
}

// resumeChecks runs the checks that need the caller's worktree and the
// located harness: resume_scope, harness_changed (R17) and
// resume_unavailable.
func (m *manager) resumeChecks(old Session, root, branch, harnessID, identity string, chat bool) error {
	// session.json keeps the branch sanitized and cut, so compare the same.
	// The Assistant's chat belongs to the checkout, not a branch: it resumes
	// after the person switched branches (the next turn says so).
	if !sameDir(root, old.Worktree) || (!chat && SanitizeLine(branch, 256) != old.Branch) {
		return refuse(CodeResumeScope, "A session is resumed only from its own worktree, on the branch it ran on.", "Run agentflow ai resume in "+tilde(old.Worktree)+" on "+SanitizeLine(old.Branch, 256)+".")
	}
	if harnessID != old.Harness || identity != old.Identity {
		return refuse(CodeHarnessChanged, fmt.Sprintf("The harness %s is not the program the session ran with.", harnessText(old.Harness)), "Start a new session with agentflow ai run.")
	}
	st, err := m.store()
	if err != nil {
		return err
	}
	// The Assistant falls back to a summary of the earlier turns when the
	// harness's own ID was not kept or cannot be loaded.
	if _, _, ok := st.readAgentSession(old.ID); !ok && !chat {
		return refuse(CodeResumeUnavailable, "agentflow did not keep the harness's ID for this session (it ran before resume existed, or its ID was too long), so it cannot be resumed.",
			"Start a new session with agentflow ai run.")
	}
	return nil
}

// resumePlan is the confirmation's part about the old session.
func (m *manager) resumePlan(old Session) *ResumePlan {
	p := &ResumePlan{Session: old.ID, Note: ResumeNote}
	if old.EndedAt != nil {
		p.Ended = old.EndedAt.UTC().Format(time.RFC3339)
	}
	if st, err := m.store(); err == nil {
		if items, _ := st.Items(old.ID, 0, 1); len(items) > 0 && items[0].Kind == ItemPrompt {
			line, _, _ := strings.Cut(items[0].Text, "\n")
			p.First = SanitizeLine(line, 200)
		}
	}
	return p
}

// ---- the run (the host) ----

// inReplay reports whether a request of a resumed session was read before
// its first prompt was sent: during the replay, or after it and before the
// turn. Every such request is denied resume_replay (R20), decided by the
// order it was read in (jsonrpc.ReadSeq), however late its handler runs.
// Until the first prompt is written (CallSeqs.Sent is 0) every request is
// replayed. A request without a read sequence (a direct call) is judged by
// whether a turn has started: before it, resume_replay; after it, turnFor refuses
// it no_read_seq.
func (h *host) inReplay(ctx context.Context) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.resumed {
		return false
	}
	if h.turnSeq == 0 {
		return true
	}
	seq, known := jsonrpc.ReadSeq(ctx)
	if !known || h.firstCall == nil {
		return false
	}
	// Sent is 0 until the first prompt is written (a prompt always follows
	// the load's answer, so a written prompt's Sent is at least 1): a
	// request handled in that gap was read before the prompt, so it is
	// replayed (fails closed).
	sent := h.firstCall.Sent.Load()
	return sent == 0 || seq <= sent
}

// refuseReplay denies r resume_replay, counted and audited like every
// other denial. It takes no lock but h.mu and does no blocking I/O but the
// audit line.
func (h *host) refuseReplay(r *Request) Verdict {
	v := deny(HandlerLimit, CodeResumeReplay)
	h.mu.Lock()
	h.sess.Counters.Denied++
	h.mu.Unlock()
	h.audit(r, v, "")
	return v
}

// replayUpdate takes a session/update that arrives while session/load
// runs: it is counted (Session.Replayed and the output limit), never
// stored, never followed as a tool call nor checked as unasked (R20). It
// reports false outside the replay.
func (h *host) replayUpdate(ctx context.Context, u acp.SessionUpdate) bool {
	h.mu.Lock()
	if !h.replaying {
		h.mu.Unlock()
		return false
	}
	h.replayed++
	h.activity = h.now()
	h.updateBytes += updateSize(u)
	over := h.updateBytes > maxUpdateBytes
	h.mu.Unlock()
	if over {
		h.stopSoon(ctx, CodeLimitOutput)
	}
	return true
}

// updateSize is what a replayed update counts toward the output limit.
func updateSize(u acp.SessionUpdate) int64 {
	if len(u.Raw) > 0 {
		return int64(len(u.Raw))
	}
	b, err := json.Marshal(u)
	if err != nil {
		return 0
	}
	return int64(len(b))
}

// resume replaces session/new: session/load with the exact ID, the
// worktree root and the ai run MCP server rule, under the session's own
// deadline, with the replay counted and every request denied. Then the
// mode (row 4). It returns the end code, empty on success.
func (h *host) resume(ctx context.Context, init acp.InitializeResponse, servers []acp.MCPServer, cwd string, s config.UserAISessions) string {
	sess := h.sess
	if !init.AgentCapabilities.LoadSession {
		return CodeResumeUnsupported // R19: never a pasted transcript
	}
	agentSession, startMode, ok := h.st.readAgentSession(sess.Resumes)
	if !ok {
		return CodeResumeUnavailable
	}
	h.mu.Lock()
	h.agentSession = agentSession
	h.resumed, h.replaying = true, true
	h.mu.Unlock()

	// The session's own deadline, as a prompt turn's: never jsonrpc's call
	// timeout. ai cancel and the limits are watched meanwhile, and a stop
	// ends the load at once.
	deadline := h.started.Add(h.limits.MaxDuration + CancelWait + 5*time.Second)
	lctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	done := make(chan struct{})
	go h.watch(ctx, h.started, done)
	go func() {
		select {
		case <-h.cancelCh:
			cancel()
		case <-done:
		}
	}()
	resp, err := acp.LoadSession(lctx, h.proc.Conn(), acp.LoadSessionRequest{SessionID: agentSession, Cwd: cwd, MCPServers: servers})
	close(done)
	h.mu.Lock()
	h.replaying = false
	replayed := h.replayed
	cancelling, cancelCode := h.cancelling, h.cancelCode
	h.mu.Unlock()
	if cancelling {
		return cancelCode
	}
	if err != nil {
		var rerr *jsonrpc.Error
		switch {
		case errors.As(err, &rerr):
			// Row 5: an error answer means the harness cannot load it.
			isolated := sess.Home == config.AISessionHomeIsolated
			if old, err := h.st.Get(sess.Resumes); err == nil && old.Home == config.AISessionHomeIsolated {
				isolated = true
			}
			if sess.Chat == "" { // the Assistant's chat goes on with a summary instead
				h.record(ctx, Item{Kind: ItemInfo, Text: resumeUnavailableText(isolated)})
			}
			return CodeResumeUnavailable
		case errors.Is(lctx.Err(), context.DeadlineExceeded):
			return CodeLimitDuration
		}
		return setupCode(err, lctx)
	}

	// Row 4: a mode is set whatever the harness restored: the configured
	// one when the answer offers it, else the one the original session
	// started in. When neither can be set, the restored mode stands. With
	// an account layer only the account's mode applies (Q6): the recorded
	// one may come from the session home's settings.
	account := h.m.o.accountLayer() != nil
	mode := ""
	for _, want := range resumeModes(s.Modes[sess.Harness], startMode, account) {
		if want == "" || !offers(resp.Modes, want) {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, SetupTimeout)
		err := acp.SetMode(callCtx, h.proc.Conn(), acp.SetSessionModeRequest{SessionID: agentSession, ModeID: want})
		cancel()
		if err != nil {
			return setupCode(err, callCtx)
		}
		mode = want
		break
	}
	recorded := mode
	if recorded == "" && !account {
		recorded = startMode
	}
	h.st.writeAgentSession(h.id, agentSession, recorded)
	h.record(ctx, Item{Kind: ItemInfo, Text: fmt.Sprintf("continues %s; the harness replayed %d updates", sess.Resumes, replayed)})
	h.touch()
	h.transition(ctx, StateRunning, "", func(s *Session) {
		s.AgentSession = SanitizeLine(agentSession, 128)
		s.Mode = SanitizeLine(mode, 128)
		s.MCP = len(servers) > 0
		s.Replayed = replayed
	})
	return ""
}

// resumeModes are the modes a resume tries in turn: the configured one,
// then the one the original session started in, except with an account
// layer (Q6), whose configured mode is the only one that applies.
func resumeModes(configured, start string, account bool) []string {
	if account {
		return []string{configured}
	}
	return []string{configured, start}
}

// offers reports whether modes offers the mode id.
func offers(modes *acp.SessionModeState, id string) bool {
	if modes == nil {
		return false
	}
	for _, md := range modes.AvailableModes {
		if md.ID == id {
			return true
		}
	}
	return false
}

// resumeUnavailableText is the transcript's fix text for a load the
// harness refused (row 5).
func resumeUnavailableText(isolated bool) string {
	text := "resume_unavailable: the harness could not load the earlier conversation. Start a new session with agentflow ai run."
	if isolated {
		text += " With ai.sessions.home: isolated, the harness's record is probably in the earlier session's private home, which this session cannot see; sessions run with ai.sessions.home: real can be resumed."
	}
	return text
}
