package aisession_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/config"
)

// Phase 10A resume (ADR "Phase 10A resume", R17 to R20, and "Phase 10A
// amendments from the lanes" rows 4 to 6), with the fake agent only.

func (r *draftRig) resume(ctx context.Context, from aisession.ID, prompt string) (aisession.Session, error) {
	return r.m.Start(ctx, aisession.StartRequest{Prompt: prompt, Dir: r.wt, Detach: true, Resume: &aisession.ResumeStart{From: from}})
}

func (r *draftRig) sessionDir(id aisession.ID) string {
	return filepath.Join(r.home, "ai", "sessions", string(id))
}

// methods is what the fake received, by method, after the n-th start.
func methodsAfterStart(t *testing.T, log string, n int) []acptest.LogEntry {
	t.Helper()
	var out []acptest.LogEntry
	seen := 0
	for _, e := range readLog(t, log) {
		if e.Dir != "" && e.Method == "" {
			seen++
			continue
		}
		if seen == n {
			out = append(out, e)
		}
	}
	return out
}

func (r *draftRig) ended(t *testing.T, ctx context.Context, prompt string) aisession.Session {
	t.Helper()
	s := r.run(t, ctx, prompt)
	end := r.d.Wait(t, s.ID, 60*time.Second)
	if end.Code != aisession.CodeEndTurn {
		t.Fatalf("first session ended %q", end.Code)
	}
	return end
}

// TestResumeLoadsThenPrompts: a person resumes an ended session. The new
// session sends session/load with the exact ID instead of session/new;
// the replay is counted, not stored; its read is denied resume_replay;
// then one prompt turn runs.
func TestResumeLoadsThenPrompts(t *testing.T) {
	r := newDraftRig(t, acptest.MultiTurn(), aisessiontest.Settings{AgentStart: true})
	ctx := person(context.Background())
	old := r.ended(t, ctx, "Say hello")
	idFile := filepath.Join(r.sessionDir(old.ID), "agent-session.id")
	info, err := os.Stat(idFile)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("agent-session.id: %v %v", info, err)
	}
	if b, _ := os.ReadFile(idFile); string(b) != acptest.DefaultSessionID {
		t.Fatalf("agent-session.id holds %q", b)
	}

	s, err := r.resume(ctx, old.ID, "Continue")
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if s.Resumes != old.ID || s.Ceiling != "" {
		t.Fatalf("resumed record %+v", s)
	}
	end := r.d.Wait(t, s.ID, 60*time.Second)
	if end.Code != aisession.CodeEndTurn || end.Turns != 1 || end.Replayed != acptest.MultiTurnReplayed {
		t.Fatalf("ended %q, turns %d, replayed %d", end.Code, end.Turns, end.Replayed)
	}

	got := methodsAfterStart(t, r.log, 2)
	var seq []string
	for _, e := range got {
		switch {
		case e.Method != "":
			seq = append(seq, e.Method)
		case e.Asked != "":
			seq = append(seq, "asked "+e.Asked+" "+e.ErrData)
			if e.Code != acp.CodeDenied {
				t.Errorf("replayed read answered %d", e.Code)
			}
		}
	}
	want := "initialize session/load asked fs/read_text_file resume_replay session/prompt"
	if strings.Join(seq, " ") != want {
		t.Errorf("the resumed harness saw\n %s\nwant\n %s", strings.Join(seq, " "), want)
	}
	for _, e := range got {
		if e.Method == acp.MethodSessionLoad {
			var p acp.LoadSessionRequest
			_ = json.Unmarshal(e.Params, &p)
			if p.SessionID != acptest.DefaultSessionID || p.Cwd != r.wt {
				t.Errorf("session/load %s", e.Params)
			}
		}
		if e.Method == acp.MethodSessionPrompt && !strings.Contains(string(e.Params), "Continue") {
			t.Errorf("prompt %s", e.Params)
		}
	}

	items, _, _ := r.m.Items(ctx, s.ID, 0, 100)
	var texts []string
	for _, it := range items {
		texts = append(texts, it.Text) // consecutive chunks join with no separator
	}
	joined := strings.Join(texts, "")
	if strings.Contains(joined, "Say hello") {
		t.Errorf("a replayed update was stored: %s", joined)
	}
	if !strings.Contains(joined, "continues "+string(old.ID)+"; the harness replayed 2 updates") || !strings.Contains(joined, "Turn 1 done.") {
		t.Errorf("transcript %s", joined)
	}
	if end.Counters.Denied != 1 {
		t.Errorf("denied %d, want the replayed read", end.Counters.Denied)
	}
	// The exact ID is never in an event.
	if strings.Contains(string(mustJSON(t, r.drainAll())), acptest.DefaultSessionID) {
		t.Error("an event carries the ACP session ID")
	}
	// A resumed session keeps the ID for the next resume: a chain.
	if b, _ := os.ReadFile(filepath.Join(r.sessionDir(s.ID), "agent-session.id")); string(b) != acptest.DefaultSessionID {
		t.Errorf("the resumed session's agent-session.id holds %q", b)
	}
	if _, err := r.resume(ctx, s.ID, "Once more"); err != nil {
		t.Fatalf("resume the resumed session: %v", err)
	}
}

// TestResumeChecks: each check refuses before anything starts.
func TestResumeChecks(t *testing.T) {
	r := newDraftRig(t, acptest.MultiTurn(), staySettings(time.Minute, 0))
	ctx := person(context.Background())
	if _, err := r.resume(ctx, aisession.NewID(), "x"); refusal(t, err) != aisession.AnswerNotFound {
		t.Errorf("unknown: %v", err)
	}
	live := r.run(t, ctx, "Say hello")
	r.waitFor(t, live.ID, "idle", idleAfter(1))
	if _, err := r.resume(ctx, live.ID, "x"); refusal(t, err) != aisession.RefuseRunning {
		t.Errorf("not ended: %v", err)
	}
	if _, err := r.m.Cancel(ctx, live.ID); err != nil {
		t.Fatal(err)
	}
	old := r.d.Wait(t, live.ID, 60*time.Second)

	// R17: another worktree.
	other, _ := aisessiontest.Worktree(t)
	if _, err := r.m.Start(ctx, aisession.StartRequest{Prompt: "x", Dir: other, Detach: true, Resume: &aisession.ResumeStart{From: old.ID}}); refusal(t, err) != aisession.CodeResumeScope {
		t.Errorf("another worktree: %v", err)
	}
	// A session may not resume one.
	self := aisession.WithRequester(context.Background(), aisession.Requester{Kind: aisession.RequesterSession, Session: old.ID})
	if _, err := r.resume(self, old.ID, "x"); refusal(t, err) != aisession.RefuseNested {
		t.Errorf("a session resuming: %v", err)
	}
	// Owner decision 6: an agent only an agent-started session.
	if _, err := r.resume(agentCtx(context.Background()), old.ID, "x"); refusal(t, err) != aisession.AnswerNeedsPerson {
		t.Errorf("agent on a person's session: %v", err)
	}
	// R17: the harness changed.
	path := filepath.Join(r.sessionDir(old.ID), "session.json")
	orig, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	_ = json.Unmarshal(orig, &rec)
	rec["identity"] = "sha256:another"
	changed, _ := json.Marshal(rec)
	if err := os.WriteFile(path, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.resume(ctx, old.ID, "x"); refusal(t, err) != aisession.CodeHarnessChanged {
		t.Errorf("harness changed: %v", err)
	}
	// R17: the kind.
	rec["kind"] = aisession.KindDraft
	drafted, _ := json.Marshal(rec)
	if err := os.WriteFile(path, drafted, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.resume(ctx, old.ID, "x"); refusal(t, err) != aisession.CodeResumeKind {
		t.Errorf("a draft: %v", err)
	}
	if err := os.WriteFile(path, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	// No exact ID kept (a session recorded before 10A).
	if err := os.Remove(filepath.Join(r.sessionDir(old.ID), "agent-session.id")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.resume(ctx, old.ID, "x"); refusal(t, err) != aisession.CodeResumeUnavailable {
		t.Errorf("no agent-session.id: %v", err)
	}
}

// TestResumeUnsupported: R19, a harness without loadSession ends the
// session resume_unsupported and is never sent session/load.
func TestResumeUnsupported(t *testing.T) {
	script := acptest.MultiTurn()
	script.NoLoadSession = true
	r := newDraftRig(t, script, aisessiontest.Settings{AgentStart: true})
	ctx := person(context.Background())
	old := r.ended(t, ctx, "Say hello")
	s, err := r.resume(ctx, old.ID, "Continue")
	if err != nil {
		t.Fatal(err)
	}
	end := r.d.Wait(t, s.ID, 60*time.Second)
	if end.Code != aisession.CodeResumeUnsupported {
		t.Fatalf("ended %q", end.Code)
	}
	for _, e := range methodsAfterStart(t, r.log, 2) {
		if e.Method == acp.MethodSessionLoad || e.Method == acp.MethodSessionNew || e.Method == acp.MethodSessionPrompt {
			t.Errorf("sent %s", e.Method)
		}
	}
}

// TestResumeLoadRefused: row 5, an error answer to session/load ends the
// session resume_unavailable; with ai.sessions.home: isolated the
// transcript says where the record probably is.
func TestResumeLoadRefused(t *testing.T) {
	for _, home := range []string{config.AISessionHomeReal, config.AISessionHomeIsolated} {
		t.Run(home, func(t *testing.T) {
			script := acptest.MultiTurn()
			script.Load = nil // session/load gets -32601
			set := aisessiontest.Settings{AgentStart: true}
			set.Sessions.Home = home
			r := newDraftRig(t, script, set)
			ctx := person(context.Background())
			old := r.ended(t, ctx, "Say hello")
			s, err := r.resume(ctx, old.ID, "Continue")
			if err != nil {
				t.Fatal(err)
			}
			end := r.d.Wait(t, s.ID, 60*time.Second)
			if end.Code != aisession.CodeResumeUnavailable {
				t.Fatalf("ended %q", end.Code)
			}
			items, _, _ := r.m.Items(ctx, s.ID, 0, 100)
			hint := false
			for _, it := range items {
				if it.Kind == aisession.ItemInfo && strings.Contains(it.Text, "private home") {
					hint = true
				}
			}
			if hint != (home == config.AISessionHomeIsolated) {
				t.Errorf("isolated-home hint %v", hint)
			}
		})
	}
}

// setModes is what the fake was asked to set, after the n-th start.
func setModes(t *testing.T, log string, n int) []string {
	t.Helper()
	var out []string
	for _, e := range methodsAfterStart(t, log, n) {
		if e.Method == acp.MethodSessionSetMode {
			var p acp.SetSessionModeRequest
			_ = json.Unmarshal(e.Params, &p)
			out = append(out, p.SessionID+" "+p.ModeID)
		}
	}
	return out
}

// TestResumeSetsMode: row 4. After session/load the configured mode is set
// when the answer offers it, else the mode the original session started
// in; with neither, the harness's restored mode stands.
func TestResumeSetsMode(t *testing.T) {
	modes := &acp.SessionModeState{CurrentModeID: "ask", AvailableModes: []acp.SessionMode{{ID: "ask", Name: "Ask"}, {ID: "code", Name: "Code"}}}
	t.Run("configured", func(t *testing.T) {
		script := acptest.MultiTurn()
		script.Modes = modes
		set := aisessiontest.Settings{AgentStart: true}
		set.Sessions.Modes = map[string]string{"drafter": "code"}
		r := newDraftRig(t, script, set)
		ctx := person(context.Background())
		old := r.ended(t, ctx, "Say hello")
		s, err := r.resume(ctx, old.ID, "Continue")
		if err != nil {
			t.Fatal(err)
		}
		end := r.d.Wait(t, s.ID, 60*time.Second)
		if got := setModes(t, r.log, 2); strings.Join(got, ",") != acptest.DefaultSessionID+" code" || end.Mode != "code" {
			t.Errorf("set %v, mode %q", got, end.Mode)
		}
	})
	t.Run("original", func(t *testing.T) {
		script := acptest.MultiTurn()
		script.Modes = modes
		r := newDraftRig(t, script, aisessiontest.Settings{AgentStart: true})
		ctx := person(context.Background())
		old := r.ended(t, ctx, "Say hello")
		if b, _ := os.ReadFile(filepath.Join(r.sessionDir(old.ID), "agent-session.mode")); string(b) != "ask" {
			t.Fatalf("agent-session.mode holds %q", b)
		}
		s, err := r.resume(ctx, old.ID, "Continue")
		if err != nil {
			t.Fatal(err)
		}
		r.d.Wait(t, s.ID, 60*time.Second)
		if got := setModes(t, r.log, 2); strings.Join(got, ",") != acptest.DefaultSessionID+" ask" {
			t.Errorf("set %v", got)
		}
	})
	t.Run("none offered", func(t *testing.T) {
		r := newDraftRig(t, acptest.MultiTurn(), aisessiontest.Settings{AgentStart: true})
		ctx := person(context.Background())
		old := r.ended(t, ctx, "Say hello")
		s, err := r.resume(ctx, old.ID, "Continue")
		if err != nil {
			t.Fatal(err)
		}
		r.d.Wait(t, s.ID, 60*time.Second)
		if got := setModes(t, r.log, 2); len(got) != 0 {
			t.Errorf("set %v", got)
		}
	})
}

// TestResumeCeilingAndFollowUps: R18 and owner decision 6. An agent
// resumes an agent-started session under confirm; a person resuming it
// keeps confirm; a resumed session takes follow-ups like any other.
func TestResumeCeilingAndFollowUps(t *testing.T) {
	r := newDraftRig(t, acptest.MultiTurn(), staySettings(time.Minute, 0))
	agent := agentCtx(context.Background())
	first := r.run(t, agent, "Say hello")
	r.waitFor(t, first.ID, "idle", idleAfter(1))
	_, _ = r.m.Cancel(person(context.Background()), first.ID)
	old := r.d.Wait(t, first.ID, 60*time.Second)

	s, err := r.resume(agent, old.ID, "Continue")
	if err != nil {
		t.Fatalf("an agent resuming its own: %v", err)
	}
	if s.Ceiling != aisession.CeilingConfirm || s.StartedBy.Kind != aisession.RequesterAgent {
		t.Errorf("agent resume: ceiling %q, by %q", s.Ceiling, s.StartedBy.Kind)
	}
	r.waitFor(t, s.ID, "idle", idleAfter(1))
	if _, err := r.m.FollowUp(agent, s.ID, "Again", aisession.FollowUp{}); err != nil {
		t.Fatalf("follow-up on a resumed session: %v", err)
	}
	r.waitFor(t, s.ID, "idle after turn 2", idleAfter(2))
	_, _ = r.m.Cancel(person(context.Background()), s.ID)
	agentResumed := r.d.Wait(t, s.ID, 60*time.Second)
	if got := prompts(t, r.log); strings.Join(got, "|") != "Say hello|Continue|Again" {
		t.Errorf("prompts %q", got)
	}

	p, err := r.resume(person(context.Background()), agentResumed.ID, "Me now")
	if err != nil {
		t.Fatal(err)
	}
	if p.Ceiling != aisession.CeilingConfirm {
		t.Errorf("a person resuming an agent's session: ceiling %q, want confirm", p.Ceiling)
	}
	_, _ = r.m.Cancel(person(context.Background()), p.ID)
	r.d.Wait(t, p.ID, 60*time.Second)
}

// TestResumeReplayOutputLimit: replayed updates count toward the output
// limit.
func TestResumeReplayOutputLimit(t *testing.T) {
	script := acptest.MultiTurn()
	for range 50 {
		script.Load = append(script.Load, acptest.Step{Update: acptest.JSON(map[string]any{
			"sessionUpdate": acp.UpdateAgentMessageChunk,
			"content":       map[string]any{"type": "text", "text": strings.Repeat("y", 1024)},
		})})
	}
	r := newDraftRig(t, script, aisessiontest.Settings{AgentStart: true})
	ctx := person(context.Background())
	old := r.ended(t, ctx, "Say hello")
	aisession.SetMaxUpdateBytesForTest(t, 8<<10)
	s, err := r.resume(ctx, old.ID, "Continue")
	if err != nil {
		t.Fatal(err)
	}
	end := r.d.Wait(t, s.ID, 60*time.Second)
	if end.Code != aisession.CodeLimitOutput {
		t.Fatalf("ended %q", end.Code)
	}
	for _, e := range methodsAfterStart(t, r.log, 2) {
		if e.Method == acp.MethodSessionPrompt {
			t.Error("the prompt ran after the replay passed the limit")
		}
	}
}

// slowLoad is a multi-turn script whose session/load sleeps d before it
// answers.
func slowLoad(d time.Duration) *acptest.SessionScript {
	s := acptest.MultiTurn()
	s.Load = append(s.Load, acptest.Step{Sleep: d.String()})
	return s
}

// TestResumeLoadHasTheSessionsDeadline: session/load runs under the
// session's own deadline, never jsonrpc's call timeout.
func TestResumeLoadHasTheSessionsDeadline(t *testing.T) {
	r := newDraftRig(t, slowLoad(time.Second), aisessiontest.Settings{AgentStart: true})
	ctx := person(context.Background())
	old := r.ended(t, ctx, "Say hello")
	saved := acp.SessionLimits.CallTimeout
	acp.SessionLimits.CallTimeout = 200 * time.Millisecond
	t.Cleanup(func() { acp.SessionLimits.CallTimeout = saved })
	s, err := r.resume(ctx, old.ID, "Continue")
	if err != nil {
		t.Fatal(err)
	}
	end := r.d.Wait(t, s.ID, 60*time.Second)
	if end.Code != aisession.CodeEndTurn {
		t.Fatalf("a load longer than the call timeout ended %q", end.Code)
	}
}

// TestResumeCancelDuringReplay: ai cancel stops a long replay at once, and
// the prompt never runs.
func TestResumeCancelDuringReplay(t *testing.T) {
	r := newDraftRig(t, slowLoad(time.Hour), aisessiontest.Settings{AgentStart: true})
	ctx := person(context.Background())
	old := r.ended(t, ctx, "Say hello")
	s, err := r.resume(ctx, old.ID, "Continue")
	if err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, s.ID, "creating", func(s aisession.Session) bool { return s.State == aisession.StateCreating })
	deadline := time.Now().Add(30 * time.Second)
	for {
		loaded := false
		for _, e := range methodsAfterStart(t, r.log, 2) {
			loaded = loaded || e.Method == acp.MethodSessionLoad
		}
		if loaded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("session/load was never sent")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := r.m.Cancel(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	end := r.d.Wait(t, s.ID, 60*time.Second)
	if end.Code != aisession.CodeCancelled {
		t.Fatalf("ended %q", end.Code)
	}
	for _, e := range methodsAfterStart(t, r.log, 2) {
		if e.Method == acp.MethodSessionPrompt {
			t.Error("the prompt ran after a cancel during the replay")
		}
	}
}
