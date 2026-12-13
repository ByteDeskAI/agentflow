package aisession

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/gitx"
	"github.com/Helms-AI/agentflow/internal/harness"
	"github.com/Helms-AI/agentflow/internal/jsonrpc"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// maxUpdateBytes bounds what an agent may send in session/update text
// before the session ends limit_output. A variable only for tests.
var maxUpdateBytes int64 = 64 << 20

// askPoll is how often a held ask looks for its answer file.
const askPoll = 100 * time.Millisecond

// host runs one session (the Process Manager's worker). It is the
// acp.ClientHandler the harness talks to.
type host struct {
	m  *manager
	st *fileStore
	o  HostOptions
	id ID

	user   *config.User
	repo   *config.Repo
	w      worktree
	files  *files
	chain  []PermissionHandler
	gate   *policy.Gate
	env    sessionEnv
	limits Limits
	ev     *events
	terms  *terminals

	proc         jsonrpc.Process
	agentSession string

	mu          sync.Mutex
	sess        Session
	waiting     map[string]chan struct{}
	askTimes    []time.Time
	tools       map[string]*toolState
	activity    time.Time
	updateBytes int64
	diffBytes   int64 // diff text held in tools
	cancelling  bool
	cancelCode  string
	cancelCh    chan struct{}
	acct        *fileStore // the account store, for the stub; nil when the same home

	// A draft (phase 8): the profile is on, the agent's message text is
	// collected, and the worktree's state at the start is kept.
	draft      bool
	answer     strings.Builder
	overflow   bool // the answer passed MaxDraftAnswer
	draftStart map[string]string

	// Phase 10A (ADR "Phase 10A follow-up turns"): the turn running (1 for
	// the first), the routed draft turn running (its answer is collected
	// like a draft's), and the chain's settings, kept so that R28 can
	// raise the ceiling between turns.
	turn   int
	turnBy string // who asked for turn (TurnRequester), stamped on its items (phase 11 A.1)
	inTurn bool   // a prompt turn runs (F1: requests outside one are refused)
	// F1: turnSeq numbers the prompt turns run; turnDone is closed when the
	// current one ends, which denies its waiting asks; turnMu is held for
	// reading around what a request does and for writing when a turn ends,
	// so nothing a request starts begins after its turn ended; asks counts
	// the asks being held, which turn end waits for.
	turnSeq  int
	turnDone chan struct{}
	// turnCall is where the running (or last) turn's session/prompt sits
	// in the connection's read order, and firstCall the first turn's: a
	// request belongs to the turn whose prompt was outstanding when it was
	// read (jsonrpc.ReadSeq), however late its handler runs.
	turnCall  *jsonrpc.CallSeqs
	firstCall *jsonrpc.CallSeqs
	turnMu    sync.RWMutex
	asks      sync.WaitGroup
	turnDraft *FollowUp
	chainCfg  ChainConfig

	// Phase 10A resume (resume.go): when the session started, whether it
	// resumes another (requests before its first turn are denied), whether
	// session/load runs (updates are counted, not stored), and how many
	// updates it replayed.
	started   time.Time
	resumed   bool
	replaying bool
	replayed  int

	// The console Assistant's chat (chat.go): where the checkout stood at
	// the last turn, and the summary of the earlier turns a continued chat
	// starts with when the harness could not load its own record.
	chatAt  checkout
	summary string
}

// toolState is what the host follows of one tool call.
type toolState struct {
	ID        string         `json:"id"`
	Title     string         `json:"title"`
	Kind      acp.ToolKind   `json:"kind"`
	Status    string         `json:"status"`
	Locations []string       `json:"locations,omitempty"`
	Diffs     []toolDiff     `json:"diffs,omitempty"`
	Terminal  string         `json:"terminal,omitempty"`
	Asked     bool           `json:"asked"`
	Unasked   bool           `json:"unasked"`
	paths     []Path         // resolved locations
	terminals map[string]int // terminal IDs named in its content
}

type toolDiff struct {
	Path    string `json:"path"`
	OldText string `json:"old_text,omitempty"`
	NewText string `json:"new_text"`
	Cut     bool   `json:"cut,omitempty"`
}

func newHost(m *manager, st *fileStore, id ID, o HostOptions) (*host, error) {
	if o.Mode == "" {
		o.Mode = HostDetached
	}
	sess, err := st.Get(id)
	if err != nil {
		return nil, err
	}
	if sess.State != StateStarting {
		return nil, refuse(RefuseNested, "The session is not waiting for a host.", "")
	}
	// Only the host its starter launched may claim it.
	if !st.validClaim(id, o.ClaimToken) {
		return nil, refuse(RefuseNested, "Only the host agentflow started for this session may run it.", "")
	}
	claimTokens.Delete(id)
	// Claim it: the first host wins.
	f, err := os.OpenFile(st.path(id, claimFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, refuse(RefuseNested, "Another host has claimed the session.", "")
	}
	fmt.Fprintf(f, "%d\n", os.Getpid())
	_ = f.Close()
	h := &host{m: m, st: st, o: o, id: id, sess: sess, waiting: map[string]chan struct{}{}, tools: map[string]*toolState{},
		terms: newTerminals(st.path(id, terminalsFile)), cancelCh: make(chan struct{}), activity: m.o.Now(), draft: sess.IsDraft()}
	h.ev = newEvents(m.o, sess)
	return h, nil
}

func (h *host) now() time.Time { return h.m.o.Now() }

// transition moves the session to state with code, under the store lock,
// and publishes ai.session.changed.
func (h *host) transition(ctx context.Context, to State, code string, fn func(*Session)) Session {
	h.mu.Lock()
	counters, usage := h.sess.Counters, h.sess.Usage
	h.mu.Unlock()
	var prev State
	s, err := h.st.Update(h.id, func(s *Session) error {
		prev = s.State
		if s.State == StateEnded {
			return errors.New("ended")
		}
		if to != "" {
			s.State = to
		}
		if code != "" {
			s.Code = code
		}
		s.Counters, s.Usage = counters, usage
		if fn != nil {
			fn(s)
		}
		return nil
	})
	if err != nil {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.sess
	}
	h.mu.Lock()
	// Counters counted while the store was updated are kept.
	c, u := h.sess.Counters, h.sess.Usage
	h.sess = s
	h.sess.Counters, h.sess.Usage = c, u
	h.mu.Unlock()
	if prev != s.State {
		h.ev.changed(ctx, s, prev)
		h.delegateChanged(ctx, s)
	}
	return s
}

// delegateChanged publishes ai.delegate.changed to the home repository of
// a delegated session (phase 9), with IDs and codes only.
func (h *host) delegateChanged(ctx context.Context, s Session) {
	if s.Delegation == "" || s.Origin == "" || h.m.o.EmitDelegate == nil {
		return
	}
	b, err := json.Marshal(bus.AIDelegateChanged{Delegation: s.Delegation, Session: string(s.ID), State: string(s.State), Code: s.Code})
	if err != nil {
		return
	}
	_ = h.m.o.EmitDelegate(context.WithoutCancel(ctx), s.Origin, bus.Event{Type: bus.TypeAIDelegateChanged, Source: "cli", Time: h.now().UTC(), Payload: b})
}

func (h *host) state() State {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sess.State
}

// countWriter counts what is written to it and keeps none of it.
type countWriter struct{ n atomic.Int64 }

func (w *countWriter) Write(p []byte) (int, error) {
	w.n.Add(int64(len(p)))
	return len(p), nil
}

// record stores transcript items and hands them to the foreground and the
// output aggregator.
func (h *host) record(ctx context.Context, items ...Item) {
	if len(items) == 0 {
		return
	}
	items = h.stampTurn(items)
	if h.draft {
		items = draftItems(items)
	}
	stored, err := h.st.Append(h.id, items...)
	if err != nil {
		return
	}
	var n int64
	for _, it := range stored {
		n += int64(len(it.Text) + len(it.Data))
	}
	h.mu.Lock()
	h.sess.Counters.TranscriptBytes += n
	h.mu.Unlock()
	if h.o.OnItems != nil {
		h.o.OnItems(stored)
	}
	h.ev.output(ctx, stored)
}

// stampTurn is items, each one that names no turn given the running turn
// and its requester (phase 11 A.1). What the session records while it
// sets up, before turn 1's prompt is sent, is turn 1's, asked for by the
// session's starter. A later turn whose record named no requester gives
// its items none.
func (h *host) stampTurn(items []Item) []Item {
	h.mu.Lock()
	turn, by := max(h.turn, 1), h.turnBy
	if h.turn == 0 {
		// Before turn 1 is set; once a turn runs, its own requester holds,
		// and a turn whose requester is unknown names none (never the
		// starter's).
		by = TurnRequester(h.sess.StartedBy)
	}
	h.mu.Unlock()
	out := make([]Item, len(items))
	for i, it := range items {
		if it.Turn == 0 && it.Requester == "" {
			it.Turn, it.Requester = turn, by
		}
		out[i] = it
	}
	return out
}

func dataOf(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

// Run hosts the session until it ends.
func (h *host) Run(ctx context.Context) (Session, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	start := h.now()
	h.started = start
	h.transition(ctx, "", "", func(s *Session) {
		s.Host = HostInfo{PID: os.Getpid(), Mode: h.o.Mode, StartedAt: start.UTC(), Heartbeat: start.UTC()}
	})
	h.acct, _ = h.m.accountStore()
	h.beat()
	go h.heartbeat(ctx)

	code, err := h.setup(ctx)
	if err != nil {
		return h.end(ctx, code), nil
	}
	text, code := h.firstPrompt()
	if code != "" {
		return h.end(ctx, code), nil
	}
	text = h.chatFirst(ctx, text)
	h.mu.Lock()
	h.turn, h.turnBy = 1, TurnRequester(h.sess.StartedBy)
	h.mu.Unlock()
	h.transition(ctx, "", "", func(s *Session) { s.Turns = 1 })
	work := h.workTurn()
	code = h.prompt(ctx, start, text)
	if work != nil {
		_ = os.Remove(h.st.path(h.id, draftPromptFile))
		h.finishTurnDraft(ctx, *work, code)
	}
	if h.draft {
		// A draft's prompt lives only for its one turn.
		_ = os.Remove(h.st.path(h.id, draftPromptFile))
	}
	h.turnEnded(1, code)
	return h.end(ctx, h.followUps(ctx, code)), nil
}

// turnEnded tells the foreground caller (the console) that a prompt turn
// ended with code.
func (h *host) turnEnded(turn int, code string) {
	if h.o.OnTurn != nil {
		h.o.OnTurn(turn, code)
	}
}

func (h *host) heartbeat(ctx context.Context) {
	t := time.NewTicker(HeartbeatEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.beat()
		}
	}
}

// beat writes the heartbeat, and the account store stub's when the session
// home is not the account's.
func (h *host) beat() {
	_ = h.st.beat(h.id)
	if h.acct != nil {
		h.acct.beatStub(h.id)
	}
}

// setup launches the harness and runs initialize, session/new and
// set_mode. It returns the end code on failure.
func (h *host) setup(ctx context.Context) (string, error) {
	fail := func(code string) (string, error) { return code, errors.New(code) }
	home := h.m.o.Home
	user, accountRules, err := h.m.o.loadUser()
	if err != nil {
		return fail(CodeLaunch)
	}
	h.user = user
	sess := h.sess
	repo, _, err := config.LoadRepoCore(sess.Worktree)
	if err != nil || repo == nil {
		repo = &config.Repo{}
	}
	h.repo = repo
	root, gitDir, common, branch, err := worktreeOf(ctx, sess.Worktree)
	// A draft may run for the primary checkout (phase 8 owner decision 4):
	// it starts in an empty folder and can change nothing through agentflow.
	// The console's Assistant may run in the primary checkout, but only with
	// the confirm ceiling it was started with.
	primaryOK := sess.Ceiling == CeilingConfirm && sess.StartedBy.Kind == RequesterPerson && sess.StartedBy.Surface == SurfaceConsole &&
		sess.Kind == "" && (sess.Resumes == "" || sess.Chat != "") && sess.Origin == "" && sess.Delegation == "" && sess.Compare == ""
	if err != nil || (gitDir == common && !h.draft && !primaryOK) || !sameDir(root, sess.Worktree) {
		return fail(CodeLaunch)
	}
	if h.w, err = newWorktree(root); err != nil {
		return fail(CodeLaunch)
	}
	if h.files, err = openFiles(h.w); err != nil {
		return fail(CodeLaunch)
	}
	s := user.AI.Sessions
	h.limits = Limits{MaxRunning: s.EffectiveMaxRunning(), MaxDuration: s.EffectiveMaxDuration(), IdleTimeout: s.EffectiveIdleTimeout(), AskTimeout: s.EffectiveAskTimeout()}
	if h.draft {
		h.limits = draftLimits(user, 0)
		h.draftStart = worktreeState(ctx, root)
	}

	workDirs, err := h.m.o.workDirs(ctx, root)
	if err != nil {
		return fail(CodeLaunch)
	}
	found, hh, err := harness.Locate(ctx, home, h.m.o.Version, func() []string { return workDirs }, sess.Harness)
	if err != nil || found.Identity != sess.Identity {
		return fail(CodeLaunch)
	}
	if hh.State == "" {
		return fail(CodeLaunch)
	}
	if harness.GuardPath(found.Path) != nil || harness.GuardPath(found.Target) != nil {
		return fail(CodeLaunch)
	}
	dir := h.st.Dir(h.id)
	accountHome, _ := config.AccountHome()
	env, ref := buildEnv(ctx, envInput{
		Parent: os.Environ(), AccountHome: accountHome, SessionDir: dir, HomeMode: sess.Home,
		HarnessDir: found.PathDir, Definition: found.Definition, WorkDirs: workDirs, Session: h.id, Windows: isWindows(),
		SessionRepo: common,
	})
	if ref != nil {
		return fail(CodeLaunch)
	}
	h.env = env
	if err := mkdirPrivate(env.Tmp); err != nil {
		return fail(CodeLaunch)
	}
	if sess.Home == config.AISessionHomeIsolated {
		if err := mkdirPrivate(env.Home); err != nil {
			return fail(CodeLaunch)
		}
	}
	gate, err := newAuditGate(home, user, repo, common)
	if err != nil {
		return fail(CodeLaunch)
	}
	h.gate = gate
	repoHome, _ := boundary.ResolveDir(ctx, root)
	expand := map[string][]string{}
	if v := os.Getenv("HOME"); v != "" {
		expand["HOME"] = append(expand["HOME"], v)
	}
	if accountHome != "" {
		expand["HOME"] = append(expand["HOME"], accountHome)
	}
	if v := os.Getenv("AGENTFLOW_HOME"); v != "" {
		expand["AGENTFLOW_HOME"] = append(expand["AGENTFLOW_HOME"], v)
	}
	expand["AGENTFLOW_HOME"] = append(expand["AGENTFLOW_HOME"], home)
	protect := []string{home, filepath.Join(home, storeDir)}
	// The account's own agentflow home, when the session's is another one:
	// its settings, its audit and the stubs that count this session.
	if acct := h.m.o.accountStoreHome(); acct != "" {
		expand["AGENTFLOW_HOME"] = append(expand["AGENTFLOW_HOME"], acct)
		protect = append(protect, acct, filepath.Join(acct, storeDir))
	}
	for _, hd := range expand["HOME"] {
		protect = append(protect, filepath.Join(hd, ".agentflow-ui"))
	}
	h.chainCfg = ChainConfig{
		Session: h.id, Worktree: root, Ceiling: sess.Ceiling, User: user, AccountRules: accountRules, Repo: repo, Gate: gate,
		Protected: repo.Policy.ProtectedBranches, Branch: branch, CoordinatorMerge: repo.Policy.CoordinatorMerge,
		MergeBase: h.m.o.MergeBase, RepoHome: repoHome, Resolve: boundary.GitResolver(ctx),
		Protect: protect, Expand: expand, PluginDeny: h.m.o.PluginDeny, InTest: testing.Testing(), Guard: harness.GuardPath,
	}
	h.mu.Lock()
	h.chain = h.makeChain(h.chainCfg)
	h.mu.Unlock()
	// The harness of a draft starts in <session>/work, an empty folder in
	// the session directory: not the worktree, so it loads none of the
	// repository's agent configuration and has no files at hand.
	launchDir, allowDir, cwd := root, root, root
	if h.draft {
		launchDir, allowDir = filepath.Join(dir, draftWorkDir), ""
		if err := mkdirPrivate(launchDir); err != nil {
			return fail(CodeLaunch)
		}
		if launchDir, err = filepath.EvalSymlinks(launchDir); err != nil {
			return fail(CodeLaunch)
		}
		cwd = launchDir
	}

	logf, _ := os.OpenFile(filepath.Join(dir, hostLogFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	var stderr io.Writer
	if logf != nil {
		defer func() {
			if h.proc == nil {
				_ = logf.Close()
			}
		}()
		stderr = logf
	}
	var drafted *countWriter
	if h.draft && logf != nil {
		// A draft's log carries codes and counts only: its harness's
		// stderr may repeat the prompt or the answer.
		drafted = &countWriter{}
		stderr = drafted
	}
	proc, err := jsonrpc.Launch(ctx, jsonrpc.LaunchSpec{
		Path: found.Path, Root: harness.LaunchRoot(found.PathDir, found.Target), Dir: launchDir, AllowDir: allowDir, DataDir: dir,
		Args: append([]string{}, found.Definition.Args...), Env: env.Harness, AllowEnv: env.AllowEnv,
		Stderr: stderr, StderrLimit: 1 << 20, Limits: acp.SessionLimits, Handler: acp.NewClientHandler(h),
	})
	if err != nil {
		return fail(CodeLaunch)
	}
	h.proc = proc
	if logf != nil {
		go func() {
			<-proc.Exited()
			if drafted != nil {
				fmt.Fprintf(logf, "harness wrote %d bytes on standard error (not kept for a draft)\n", drafted.n.Load())
			}
			_ = logf.Close()
		}()
	}
	writeHarnessProc(h.st.path(h.id, harnessPIDFile), proc.PID())
	h.transition(ctx, StateInitializing, "", func(s *Session) { s.Host.HarnessPID = proc.PID() })

	callCtx, cancel := context.WithTimeout(ctx, SetupTimeout)
	init, err := acp.Initialize(callCtx, proc.Conn(), acp.SessionInitialize(h.m.o.Version))
	cancel()
	if err != nil {
		return fail(setupCode(err, callCtx))
	}
	if init.ProtocolVersion != 1 {
		return fail(CodeProtocolVersion)
	}
	h.transition(ctx, StateCreating, "", nil)

	servers := []acp.MCPServer{}
	// A draft never gets agentflow's MCP server.
	if mc := h.m.mcpServer(h.id, root, s.AgentflowMCPOn()); mc.ok && !h.draft && gitDir != common {
		servers = append(servers, *h.m.o.MCPServer(h.id))
	}
	// Phase 10A: a resume replaces session/new with session/load.
	if sess.Resumes != "" {
		code := h.resume(ctx, init, servers, cwd, s)
		if code == "" {
			return "", nil
		}
		// The console Assistant's chat does not end when the harness cannot
		// load its own record of it (no loadSession, a home it cannot see):
		// it starts a new ACP session and carries a bounded summary of the
		// earlier turns in the first prompt (ADR "Assistant keeps its memory").
		if sess.Chat == "" || (code != CodeResumeUnsupported && code != CodeResumeUnavailable) {
			return fail(code)
		}
		h.mu.Lock()
		h.resumed, h.replaying = false, false
		h.mu.Unlock()
		h.summary, _ = h.chatSummary()
	}
	callCtx, cancel = context.WithTimeout(ctx, SetupTimeout)
	ns, err := acp.NewSession(callCtx, proc.Conn(), acp.NewSessionRequest{Cwd: cwd, MCPServers: servers})
	cancel()
	if err != nil {
		var rerr *jsonrpc.Error
		if errors.As(err, &rerr) && rerr.Code == acp.CodeAuthRequired {
			_ = harness.NewFileStore(home).MarkAuthRequired(found.ID, found.Identity, h.now())
			return fail(CodeAuthRequired)
		}
		return fail(setupCode(err, callCtx))
	}
	h.agentSession = ns.SessionID
	if h.agentSession == "" || len(h.agentSession) > 1024 {
		return fail(CodeProtocol)
	}
	mode := ""
	if want := s.Modes[sess.Harness]; want != "" && ns.Modes != nil {
		for _, md := range ns.Modes.AvailableModes {
			if md.ID == want {
				callCtx, cancel = context.WithTimeout(ctx, SetupTimeout)
				err := acp.SetMode(callCtx, proc.Conn(), acp.SetSessionModeRequest{SessionID: ns.SessionID, ModeID: want})
				cancel()
				if err != nil {
					return fail(setupCode(err, callCtx))
				}
				mode = want
			}
		}
	}
	// The exact ID and the mode it starts in, for a later resume: the one
	// set, else the one the answer says is current.
	started := mode
	if started == "" && ns.Modes != nil {
		started = ns.Modes.CurrentModeID
	}
	h.st.writeAgentSession(h.id, ns.SessionID, started)
	// Activity is recorded before the session shows running: the idle
	// limit counts from a time no reader of "running" can come before.
	h.touch()
	h.transition(ctx, StateRunning, "", func(s *Session) {
		s.AgentSession = SanitizeLine(ns.SessionID, 128)
		s.Mode = SanitizeLine(mode, 128)
		s.MCP = len(servers) > 0
	})
	return "", nil
}

// makeChain is the session's chain for cfg. The draft link runs first: a
// draft's chain only ever sees think.
func (h *host) makeChain(cfg ChainConfig) []PermissionHandler {
	chain := DefaultChain(cfg)
	if h.draft {
		chain = append([]PermissionHandler{draftLink{}}, chain...)
	}
	return chain
}

// currentChain is the chain the next request goes through.
func (h *host) currentChain() []PermissionHandler {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.chain
}

// setupCode maps a setup call's error to an end code.
func setupCode(err error, ctx context.Context) string {
	var rerr *jsonrpc.Error
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return CodeTimeout
	case errors.As(err, &rerr), errors.Is(err, jsonrpc.ErrProtocol), errors.Is(err, acp.ErrProtocol), errors.Is(err, jsonrpc.ErrFrameTooLarge):
		return CodeProtocol
	case errors.Is(err, jsonrpc.ErrClosed):
		return CodeExited
	}
	return CodeProtocol
}

// firstPrompt is the first turn's prompt: the transcript's prompt item, or
// a draft's draft-prompt.txt (the transcript holds its manifest). A code is
// returned when it cannot be read.
func (h *host) firstPrompt() (string, string) {
	items, _ := h.st.Items(h.id, 0, 1)
	text := ""
	if len(items) > 0 && items[0].Kind == ItemPrompt {
		text = items[0].Text
	}
	if h.draft || h.isWork() {
		b, err := readGuarded(h.st.path(h.id, draftPromptFile), MaxDraftPrompt)
		if err != nil || len(b) > MaxDraftPrompt {
			return "", CodeLaunch
		}
		text = string(b)
	}
	return text, ""
}

// prompt runs one prompt turn, started at start, and returns its end code.
// max_duration and idle_timeout apply to each turn.
func (h *host) prompt(ctx context.Context, start time.Time, text string) string {
	seqs := &jsonrpc.CallSeqs{}
	h.mu.Lock()
	h.inTurn = true
	h.turnSeq++
	h.turnDone = make(chan struct{})
	h.turnCall = seqs
	if h.firstCall == nil {
		h.firstCall = seqs
	}
	h.mu.Unlock()
	deadline := start.Add(h.limits.MaxDuration + CancelWait + 5*time.Second)
	pctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	done := make(chan struct{})
	go h.watch(ctx, start, done)
	defer close(done)
	// The turn ends while watch still runs, so ai cancel and max_duration
	// keep working while it ends (F1).
	defer h.endTurn()
	res, err := acp.Prompt(jsonrpc.WithCallSeqs(pctx, seqs), h.proc.Conn(), acp.PromptRequest{SessionID: h.agentSession, Prompt: []acp.ContentBlock{{Type: "text", Text: text}}})
	h.mu.Lock()
	cancelling, cancelCode := h.cancelling, h.cancelCode
	h.mu.Unlock()
	if cancelling {
		return cancelCode
	}
	if err != nil {
		if errors.Is(pctx.Err(), context.DeadlineExceeded) {
			return CodeLimitDuration
		}
		var rerr *jsonrpc.Error
		if errors.As(err, &rerr) || errors.Is(err, jsonrpc.ErrProtocol) || errors.Is(err, jsonrpc.ErrFrameTooLarge) {
			return CodeProtocol
		}
		return CodeExited
	}
	switch res.StopReason {
	case acp.StopEndTurn, acp.StopMaxTokens, acp.StopMaxTurnRequests, acp.StopRefusal, acp.StopCancelled:
		return string(res.StopReason)
	}
	return CodeProtocol
}

// watch enforces the limits and picks up cancel requests while the turn
// runs.
func (h *host) watch(ctx context.Context, start time.Time, done <-chan struct{}) {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-h.proc.Exited():
			return
		case <-t.C:
		}
		now := h.now()
		h.mu.Lock()
		idle := now.Sub(h.activity) > h.limits.IdleTimeout && len(h.waiting) == 0
		output := h.updateBytes > maxUpdateBytes
		h.mu.Unlock()
		switch {
		case h.st.CancelRequested(h.id):
			h.cancel(ctx, CodeCancelled)
		case now.Sub(start) > h.limits.MaxDuration:
			h.cancel(ctx, CodeLimitDuration)
		case idle:
			h.cancel(ctx, CodeLimitIdle)
		case output:
			h.cancel(ctx, CodeLimitOutput)
		}
	}
}

func (h *host) touch() {
	h.mu.Lock()
	h.activity = h.now()
	h.mu.Unlock()
}

// cancel starts cancelling: session/cancel, every waiting ask answered
// cancelled at once, held requests answered -32800, then up to CancelWait
// for the turn to end before the process is stopped.
func (h *host) cancel(ctx context.Context, code string) {
	if h.markCancel(code) {
		h.stopHarness(ctx, code)
	}
}

// stopSoon is cancel for a handler of the harness's messages: the reason is
// recorded before the handler returns, so a turn that ends (or a harness
// that exits) right after the message that broke a rule still ends with
// that rule's code; the slower part (the transcript, the state, the ACP
// cancel) runs in the background, off the connection's handler.
func (h *host) stopSoon(ctx context.Context, code string) {
	if h.markCancel(code) {
		go h.stopHarness(context.WithoutCancel(ctx), code)
	}
}

// markCancel records the first stop reason; it reports whether this call
// recorded it.
func (h *host) markCancel(code string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cancelling {
		return false
	}
	h.cancelling, h.cancelCode = true, code
	close(h.cancelCh)
	return true
}

// stopHarness records the stop and asks the harness to cancel its turn,
// killing it after CancelWait.
func (h *host) stopHarness(ctx context.Context, code string) {
	h.record(ctx, Item{Kind: ItemLimit, Text: code})
	h.transition(ctx, StateCancelling, code, nil)
	if h.proc != nil {
		cctx, cancel := context.WithTimeout(ctx, time.Second)
		_ = acp.Cancel(cctx, h.proc.Conn(), h.agentSession)
		cancel()
		proc := h.proc
		go func() {
			select {
			case <-proc.Exited():
			case <-time.After(CancelWait):
				_ = proc.Kill()
			}
		}()
	}
}

func (h *host) isCancelling() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cancelling
}

// end stops everything, records what changed and ends the session.
func (h *host) end(ctx context.Context, code string) Session {
	if h.proc != nil {
		done := make(chan struct{})
		go func() { _ = h.proc.Stop(); close(done) }()
		select {
		case <-done:
		case <-time.After(StopGrace + 3*time.Second):
			_ = h.proc.Kill()
		}
	}
	h.terms.killAll()
	// Phase 10A: every turn still queued is dropped, its files removed,
	// and the queue closed before the session shows ended.
	dropped := h.st.dropQueue(h.id)
	for _, f := range dropped {
		h.ev.turn(ctx, h.id, f, bus.TurnDropped, code)
	}
	// Phase 11 (A.2): the store keeps each dropped turn with its reason.
	h.record(ctx, droppedItems(dropped, code)...)
	if h.files != nil {
		_ = h.files.Close()
	}
	var changed []string
	if h.w.real != "" {
		changed = changedFiles(ctx, h.w.real)
	}
	if h.draft {
		code = h.draftCode(code)
		var after map[string]string
		if h.w.real != "" {
			after = worktreeState(ctx, h.w.real)
		}
		before := h.draftStart
		if before == nil {
			before = after // setup failed before the start was recorded
		}
		h.finishDraft(ctx, code, before, after)
		h.st.removeDraftTurn(h.id)
	}
	// No ask outlives its session (their previews and env values go with
	// them), nor its TMPDIR or answer key.
	h.st.removeEnded(h.id)
	h.ev.flush(ctx)
	s := h.transition(ctx, StateEnded, code, func(s *Session) {
		s.ChangedFiles = changed
		t := h.now().UTC()
		s.EndedAt = &t
	})
	// Phase 10B: the usage record and its audit line, so a reader of
	// ai.session.ended finds the record.
	h.recordUsage(s)
	// A compare run's diff is read before ai.session.ended (phase 9).
	if s.Compare != "" && h.m.o.FinishCompare != nil {
		h.m.o.FinishCompare(context.WithoutCancel(ctx), s)
	}
	h.ev.ended(ctx, s)
	h.m.endStub(h.id)
	keep := h.user == nil || h.user.AI.Sessions.KeepTranscriptsOn()
	if !keep {
		h.st.dropTranscript(h.id)
	}
	if h.user != nil {
		_ = h.st.Prune(h.user.AI.Sessions.EffectiveKeepDays(), keep)
	}
	return s
}

// changedName shows a changed path as it is: hidden characters, terminal
// sequences included, are written as <U+XXXX> (VisibleAll) rather than
// deleted, so a name split by a hidden character never joins into a token
// shape in session.json, and no character of a name is lost (phase 11
// B.8); token shapes left whole are still redacted.
func changedName(name string) string { return Clamp(Redact(VisibleAll(name, 0)), 512) }

// changedFiles lists the worktree's changed paths, worktree-relative.
func changedFiles(ctx context.Context, root string) []string {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	out, err := (&gitx.Repo{Dir: root}).Git(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil
	}
	var files []string
	parts := strings.Split(out, "\x00")
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		if len(p) < 4 {
			continue
		}
		status, name := p[:2], p[3:]
		if status[0] == 'R' || status[0] == 'C' {
			i++ // the source path follows
		}
		files = append(files, changedName(name))
		if len(files) >= MaxChangedFiles {
			break
		}
	}
	return files
}

// ---- decisions ----

// errNotThisTurn is inTurnDo's refusal: the request's turn has ended.
var errNotThisTurn = errors.New("aisession: the request's turn has ended")

// endTurn ends the running turn (F1): once nothing a request of it is
// doing is still under way, no request of it may do anything more; its
// waiting asks are denied, as on cancel, and endTurn returns after they
// are let go, so the state is running again before the session goes idle.
func (h *host) endTurn() {
	h.turnMu.Lock()
	h.mu.Lock()
	h.inTurn = false
	if h.turnDone != nil {
		close(h.turnDone)
	}
	h.mu.Unlock()
	h.turnMu.Unlock()
	h.asks.Wait()
}

// turnFor returns the turn a request belongs to and the code that refuses
// it now, "" when it may act: between_turns when no turn runs although one
// ran. The turn is decided by the order the request was read in, not by
// when its handler runs: a request read while turn N's prompt was
// outstanding is turn N's, and one read before a prompt was sent or after
// its answer is between turns. Before the first turn the phase 7 rules
// hold. Every request the connection reads carries its read sequence; one
// without (a direct call) cannot be placed, so it is refused no_read_seq
// (ADR "Phase 11", A.3: it fails closed).
func (h *host) turnFor(ctx context.Context) (int, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.turnForLocked(ctx)
}

func (h *host) turnForLocked(ctx context.Context) (int, string) {
	seq, known := jsonrpc.ReadSeq(ctx)
	if !known {
		return h.turnSeq, VerdictNoReadSeq
	}
	if h.turnSeq == 0 {
		return 0, ""
	}
	if h.turnCall == nil {
		return h.turnSeq, h.inTurnCode()
	}
	// Sent is 0 until this turn's prompt is written, and a written prompt's
	// Sent is at least 1 (it follows the session's own answers): a request
	// handled in that gap was read before the prompt (fails closed).
	if sent := h.turnCall.Sent.Load(); sent == 0 || seq <= sent {
		return h.turnSeq - 1, VerdictBetweenTurns // read before this turn's prompt was sent
	}
	if a := h.turnCall.Answered.Load(); a != 0 && seq > a {
		return h.turnSeq, VerdictBetweenTurns // read after this turn's answer
	}
	return h.turnSeq, h.inTurnCode()
}

// inTurnCode is "" while a turn runs, else between_turns; h.mu is held.
func (h *host) inTurnCode() string {
	if h.inTurn {
		return ""
	}
	return VerdictBetweenTurns
}

// sameTurnLocked reports whether the turn r arrived in still runs; h.mu is held.
func (h *host) sameTurnLocked(r *Request) bool {
	return h.turnSeq == r.turn && (h.inTurn || h.turnSeq == 0)
}

// inTurnDo runs fn only while the turn r arrived in runs, and holds the
// turn's end until fn returns: a terminal fn starts is registered before
// the turn's terminals are killed. Otherwise r is refused between_turns.
func (h *host) inTurnDo(r *Request, fn func() error) error {
	h.turnMu.RLock()
	defer h.turnMu.RUnlock()
	h.mu.Lock()
	ok := h.sameTurnLocked(r)
	h.mu.Unlock()
	if !ok {
		h.refuseTurn(r, VerdictBetweenTurns)
		return errNotThisTurn
	}
	return fn()
}

// refuseTurn refuses r with code: between_turns because no turn runs (F1),
// or no_read_seq because it cannot be placed in one (A.3), counted and
// audited like every other denial.
func (h *host) refuseTurn(r *Request, code string) Verdict {
	v := deny(HandlerLimit, code)
	h.mu.Lock()
	h.sess.Counters.Denied++
	h.mu.Unlock()
	h.audit(r, v, "")
	return v
}

// decide runs the chain and, for an ask, holds the request for a person.
func (h *host) decide(ctx context.Context, r *Request) Verdict {
	if h.inReplay(ctx) {
		return h.refuseReplay(r)
	}
	turn, code := h.turnFor(ctx)
	if code != "" {
		return h.refuseTurn(r, code)
	}
	r.turn = turn
	h.touch()
	v := Run(ctx, h.currentChain(), r)
	if h.draft {
		// No ask is ever held for a draft, and no ask file is written.
		v = draftVerdict(v)
	}
	if v.Decision == Ask {
		v = h.ask(ctx, r)
	}
	h.mu.Lock()
	if v.Decision == Allow {
		h.sess.Counters.Allowed++
	} else {
		h.sess.Counters.Denied++
	}
	h.mu.Unlock()
	h.audit(r, v, "")
	h.touch()
	return v
}

func (h *host) audit(r *Request, v Verdict, by string) {
	if h.gate == nil {
		return
	}
	class, action := actionOf(r)
	subject := ""
	switch {
	case r.Command != nil:
		subject = programBase(r.Command.Resolved)
	case len(r.Paths) > 0:
		subject = r.Paths[0].Rel
	}
	if by == "" {
		by = "policy"
		if v.Handler == HandlerPerson {
			by = RequesterPerson
		}
	}
	h.gate.AuditSession(policy.SessionAudit{
		Class: class, Action: action, Session: string(h.id), Kind: string(r.Kind), ToolKind: string(r.ToolKind),
		Subject: subject, Decision: string(v.Decision), Handler: v.Handler, Code: v.Code, By: by,
	})
}

// canAllow: a permission request can be allowed only with an allow_once
// option.
func canAllow(r *Request) bool {
	if r.Kind != KindPermission {
		return true
	}
	return slices.ContainsFunc(r.Options, func(o acp.PermissionOption) bool { return o.Kind == acp.AllowOnce })
}

// fingerprintOf is the SHA-256 of the canonical ask (Fingerprint empty).
func fingerprintOf(a AskRecord) string {
	a.Fingerprint = ""
	b, _ := json.Marshal(a)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ask holds r for a person: the ask file, ai.session.asked, then the
// answer, the timeout (deny) or the cancel.
func (h *host) ask(ctx context.Context, r *Request) Verdict {
	now := h.now()
	h.mu.Lock()
	recent := h.askTimes[:0]
	for _, t := range h.askTimes {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	h.askTimes = recent
	switch {
	case h.cancelling:
		h.mu.Unlock()
		return deny(HandlerCancel, VerdictCancelled)
	case !h.sameTurnLocked(r):
		// The turn ended after decide began: nothing is held for it (F1).
		h.mu.Unlock()
		return deny(HandlerLimit, VerdictBetweenTurns)
	case len(h.waiting) >= MaxAsksWaiting:
		h.mu.Unlock()
		return deny(HandlerLimit, VerdictTooManyAsks)
	case len(h.askTimes) >= MaxAsksPerMinute:
		h.mu.Unlock()
		return deny(HandlerLimit, VerdictRate)
	}
	h.askTimes = append(h.askTimes, now)
	h.sess.Counters.Asks++
	rec := AskRecord{
		ID: newAskID(), Session: h.id, Kind: r.Kind, ToolCallID: r.ToolCallID, ToolKind: r.ToolKind, Title: VisibleRaw(r.Title, 0),
		Size: r.Size, Reason: r.Reason, CanAllow: canAllow(r),
		CreatedAt: now.UTC(), ExpiresAt: now.Add(h.limits.AskTimeout).UTC(),
	}
	for _, o := range r.Options {
		o.Name = VisibleRaw(o.Name, 0)
		rec.Options = append(rec.Options, o)
	}
	moved := false
	for _, p := range r.Paths {
		rec.Paths = append(rec.Paths, VisibleRaw(display(p), 0))
		res := display(p)
		if forms, _ := h.w.forms(p); len(forms) > 1 {
			res, moved = forms[1], true
		}
		rec.ResolvedPaths = append(rec.ResolvedPaths, VisibleRaw(res, 0))
	}
	if !moved {
		rec.ResolvedPaths = nil
	}
	if c := r.Command; c != nil {
		rec.Line, rec.Cwd, rec.EnvNames, rec.Program = VisibleRaw(c.Line, 0), VisibleRaw(c.Cwd.Rel, 0), c.EnvNames, VisibleRaw(tilde(c.Resolved), 0)
		if rec.Cwd == "" {
			rec.Cwd = "."
		}
		for _, e := range stateOf(ctx).env {
			rec.Env = append(rec.Env, AskEnv{Name: VisibleRaw(e.Name, 0), Value: VisibleRaw(e.Value, 0)})
		}
	}
	if r.Kind == KindWrite {
		pv, ok := previewFrom(ctx)
		if !ok {
			pv.diff.Cut = true
		}
		d := pv.diff
		rec.Diff, rec.NewSHA256 = &d, pv.newSHA256
		if d.Cut {
			rec.CanAllow, rec.Reason = false, ReasonPreviewTooLarge
		}
	}
	rec.Fingerprint = fingerprintOf(rec)
	signal := make(chan struct{})
	h.waiting[rec.ID] = signal
	first := len(h.waiting) == 1
	turnDone := h.turnDone
	h.asks.Add(1)
	h.mu.Unlock()

	defer h.asks.Done()
	defer func() {
		h.mu.Lock()
		delete(h.waiting, rec.ID)
		none := len(h.waiting) == 0
		h.mu.Unlock()
		_ = h.st.RemoveAsk(h.id, rec.ID)
		if none && h.state() == StateWaiting {
			h.touch() // as at the start: before the session shows running again
			h.transition(ctx, StateRunning, "", nil)
		}
	}()
	if err := h.st.PutAsk(rec); err != nil {
		return deny(HandlerLimit, VerdictIO)
	}
	if first && h.state() == StateRunning {
		h.transition(ctx, StateWaiting, "", nil)
	}
	h.ev.asked(ctx, rec)
	// The transcript never holds the write preview or env values, and
	// its copy may be shortened, with a cut mark; the ask file, which
	// every surface shows and answers from, holds every value whole.
	shown := transcriptAsk(rec, r)
	h.record(ctx, Item{Kind: ItemAsk, ToolCall: rec.ToolCallID, Data: dataOf(shown)})
	if h.o.OnAsk != nil {
		h.o.OnAsk(rec)
	}

	v, by := h.awaitAnswer(ctx, rec, turnDone)
	h.ev.answered(ctx, rec.ID, v, by)
	h.record(ctx, Item{Kind: ItemAnswer, ToolCall: rec.ToolCallID, Data: dataOf(map[string]string{
		"ask": rec.ID, "decision": string(v.Decision), "by": by, "handler": v.Handler, "code": v.Code,
	})})
	h.audit(r, v, by)
	return v
}

// transcriptAsk is the copy of an ask the transcript keeps: no write
// preview and no env values, and each value at most maxShownValue bytes,
// ending in a cut mark when it is longer. The harness's description and
// option names are copied from r as they were before the ask kept them
// whole: sanitized, redacted, on one line and at most 512 and 128 bytes.
func transcriptAsk(rec AskRecord, r *Request) AskRecord {
	shown := rec
	shown.Diff, shown.Env = nil, nil
	shown.Title = SanitizeLine(r.Title, 512)
	shown.Options = nil
	for _, o := range r.Options {
		o.Name = SanitizeLine(o.Name, 128)
		shown.Options = append(shown.Options, o)
	}
	cut := func(list []string) []string {
		if list == nil {
			return nil
		}
		out := make([]string, len(list))
		for i, v := range list {
			out[i] = VisibleCut(v, maxShownValue)
		}
		return out
	}
	shown.Paths, shown.ResolvedPaths, shown.EnvNames = cut(rec.Paths), cut(rec.ResolvedPaths), cut(rec.EnvNames)
	shown.Line, shown.Cwd, shown.Program = VisibleCut(rec.Line, maxShownValue), VisibleCut(rec.Cwd, maxShownValue), VisibleCut(rec.Program, maxShownValue)
	return shown
}

// maxShownValue bounds one value in a transcript item.
const maxShownValue = 4096

// awaitAnswer waits for the answer file. Only a person's allow with a
// valid HMAC over this ask's fingerprint allows; anything else rejects.
// The end of the turn the ask was held in denies it, as cancel does (F1).
func (h *host) awaitAnswer(ctx context.Context, rec AskRecord, turnDone <-chan struct{}) (Verdict, string) {
	t := time.NewTicker(askPoll)
	defer t.Stop()
	for {
		if a, ok, _ := h.st.ReadAnswer(h.id, rec.ID); ok {
			by := a.By.Kind
			if by != RequesterPerson && by != RequesterAgent {
				by = "unknown"
			}
			if a.Decision == Allow && h.validAllow(rec, a) {
				return Verdict{Decision: Allow, Handler: HandlerPerson, Code: VerdictAllowed}, by
			}
			return Verdict{Decision: Deny, Handler: HandlerPerson, Code: VerdictRejected}, by
		}
		if !h.now().Before(rec.ExpiresAt) {
			return Verdict{Decision: Deny, Handler: HandlerTimeout, Code: VerdictExpired}, ""
		}
		select {
		case <-ctx.Done():
			return Verdict{Decision: Deny, Handler: HandlerCancel, Code: VerdictCancelled}, ""
		case <-h.cancelCh:
			return Verdict{Decision: Deny, Handler: HandlerCancel, Code: VerdictCancelled}, ""
		case <-turnDone:
			return Verdict{Decision: Deny, Handler: HandlerCancel, Code: VerdictBetweenTurns}, ""
		case <-t.C:
		}
	}
}

func (h *host) validAllow(rec AskRecord, a AnswerRecord) bool {
	if a.By.Kind != RequesterPerson || policy.IsSessionClient(a.By.Client) || a.By.Session != "" {
		return false
	}
	if !rec.CanAllow || a.Fingerprint != rec.Fingerprint || a.At.After(rec.ExpiresAt) {
		return false
	}
	key, err := h.st.AnswerKey(h.id)
	if err != nil {
		return false
	}
	return hmac.Equal([]byte(a.MAC), []byte(fingerprintMAC(key, rec.Fingerprint)))
}
