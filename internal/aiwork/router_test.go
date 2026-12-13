package aiwork_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/aiwork"
)

var (
	person  = aisession.Requester{Kind: aisession.RequesterPerson, Surface: aisession.SurfaceTerminal}
	console = aisession.Requester{Kind: aisession.RequesterPerson, Surface: aisession.SurfaceConsole}
	agent   = aisession.Requester{Kind: aisession.RequesterAgent, Surface: aisession.SurfaceMCP}
	session = aisession.Requester{Kind: aisession.RequesterSession, Session: "ais_0123456789abcdef0123456789abcdef"}
)

func code(err error) string {
	var r *aisession.Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	if err != nil {
		return "error"
	}
	return ""
}

// TestRouterTable: every row of "the rule" and the routed rows of the
// operation table ("Phase 10A delivery targets and the router").
func TestRouterTable(t *testing.T) {
	run := &aisession.Session{ID: "ais_00000000000000000000000000000001", Harness: "claude-acp", State: aisession.StateRunning}
	agentRun := &aisession.Session{ID: "ais_00000000000000000000000000000002", Harness: "codex-acp", State: aisession.StateIdle, Ceiling: aisession.CeilingConfirm}
	delegated := &aisession.Session{ID: "ais_00000000000000000000000000000003", Kind: aisession.KindDelegate, State: aisession.StateRunning}
	compare := &aisession.Session{ID: "ais_00000000000000000000000000000004", Kind: aisession.KindCompare, State: aisession.StateWaiting}
	linked := aiwork.Place{Worktree: "/w", Branch: "task"}
	with := func(s *aisession.Session) aiwork.Place { p := linked; p.Active = s; return p }
	primary := aiwork.Place{Worktree: "/r", Branch: "main", Primary: true}

	cases := []struct {
		name    string
		r       aisession.Requester
		p       aiwork.Place
		f       ai.FeatureID
		draft   bool // through DecideDraft (ai.draft)
		target  aiwork.Target
		code    string
		session aisession.ID
		ceiling string
	}{
		// Text.
		{"text, agentflow_ai_draft, active", agent, with(run), ai.FeatureCommit, true, aiwork.Draft, "", "", ""},
		{"text, agentflow_ai_draft, none", agent, linked, ai.FeaturePR, true, aiwork.Draft, "", "", ""},
		{"text, agentflow_ai_draft, primary", agent, primary, ai.FeatureCommit, true, "", aisession.RefusePrimaryCheckout, "", ""},
		{"text, agentflow_ai_work, active", agent, with(run), ai.FeatureTicket, false, aiwork.Caller, "", "", ""},
		{"text, agentflow_ai_work, none", agent, linked, ai.FeatureAC, false, aiwork.Caller, "", "", ""},
		{"text, agentflow_ai_work, primary", agent, primary, ai.FeatureReply, false, "", aisession.RefusePrimaryCheckout, "", ""},
		{"text, terminal, active", person, with(run), ai.FeatureCommit, true, aiwork.Session, "", run.ID, ""},
		{"text, terminal, active agent-started", person, with(agentRun), ai.FeatureCommit, true, aiwork.Session, "", agentRun.ID, aisession.CeilingConfirm},
		{"text, terminal, none", person, linked, ai.FeatureCommit, true, aiwork.Draft, "", "", ""},
		{"text, console, active", console, with(run), ai.FeaturePR, true, aiwork.Session, "", run.ID, ""},
		{"text, console, none", console, linked, ai.FeaturePR, true, aiwork.Draft, "", "", ""},
		{"text, terminal, primary", person, primary, ai.FeatureCommit, true, "", aisession.RefusePrimaryCheckout, "", ""},
		{"text, console, primary", console, primary, ai.FeatureCommit, true, "", aisession.RefusePrimaryCheckout, "", ""},
		// Edit (ci, phase 10B).
		{"edit, agentflow_ai_work", agent, with(run), "ci", false, aiwork.Caller, "", "", ""},
		{"edit, agentflow_ai_draft explains", agent, linked, "ci", true, aiwork.Draft, "", "", ""},
		{"edit, agent, primary", agent, primary, "ci", false, "", aisession.RefusePrimaryCheckout, "", ""},
		{"edit, terminal, active", person, with(run), "ci", false, aiwork.Session, "", run.ID, ""},
		{"edit, terminal, none", person, linked, "ci", false, aiwork.New, "", "", aisession.CeilingConfirm},
		{"edit, console, none", console, linked, "ci", false, aiwork.New, "", "", aisession.CeilingConfirm},
		{"edit, terminal, primary", person, primary, "ci", false, "", aisession.RefusePrimaryCheckout, "", ""},
		// Second opinions keep their own sessions, also in the primary checkout.
		{"second, agent", agent, with(run), ai.FeatureReview, false, aiwork.Own, "", "", ""},
		{"second, person", person, linked, ai.FeatureReview, true, aiwork.Own, "", "", ""},
		{"second, primary", person, primary, ai.FeatureReview, false, aiwork.Own, "", "", ""},
		// Delegate and compare worktrees never receive routed work.
		{"delegate, text", person, with(delegated), ai.FeatureCommit, true, aiwork.Draft, "", "", ""},
		{"compare, text", console, with(compare), ai.FeatureCommit, true, aiwork.Draft, "", "", ""},
		{"delegate, edit", person, with(delegated), "ci", false, "", aisession.RefuseWorktreeBusy, "", ""},
		{"delegate, agent", agent, with(delegated), "ci", false, aiwork.Caller, "", "", ""},
		// A session never routes; the primary checkout's refusal comes after it.
		{"session", session, linked, ai.FeatureCommit, false, "", aisession.RefuseNested, "", ""},
		{"session, primary", session, primary, ai.FeatureCommit, true, "", aisession.RefuseNested, "", ""},
		{"no requester", aisession.Requester{}, linked, ai.FeatureCommit, false, "", aisession.RefuseNested, "", ""},
		// Unknown features: an error, and in the primary checkout its refusal.
		{"unknown", person, linked, "push", false, "", ai.CodeUnknownFeature, "", ""},
		{"unknown, primary", person, primary, "push", false, "", aisession.RefusePrimaryCheckout, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			decide := aiwork.Decide
			if c.draft {
				decide = aiwork.DecideDraft
			}
			rt, err := decide(c.r, c.p, c.f)
			if got := code(err); got != c.code {
				t.Fatalf("code %q, want %q (%v)", got, c.code, err)
			}
			if err != nil {
				return
			}
			if rt.Target != c.target || rt.Session != c.session || rt.Ceiling != c.ceiling || rt.Reason == "" {
				t.Errorf("route %+v, want %s %s %s", rt, c.target, c.session, c.ceiling)
			}
			if rt.Target == aiwork.Session && rt.Harness == "" {
				t.Errorf("a session route names no harness: %+v", rt)
			}
		})
	}
}

func TestKindOf(t *testing.T) {
	for f, want := range map[ai.FeatureID]aiwork.Kind{
		ai.FeatureCommit: aiwork.Text, ai.FeaturePR: aiwork.Text, ai.FeatureTicket: aiwork.Text, ai.FeatureAC: aiwork.Text,
		ai.FeatureReply: aiwork.Text, "standup": aiwork.Text, "eod": aiwork.Text, "ci": aiwork.Edit, ai.FeatureReview: aiwork.Second,
	} {
		if got, err := aiwork.KindOf(f); err != nil || got != want {
			t.Errorf("%s: %s, %v", f, got, err)
		}
	}
	if _, err := aiwork.KindOf("Commit"); code(err) != ai.CodeUnknownFeature {
		t.Errorf("an unknown feature: %v", err)
	}
}

// PlaceOf finds the active non-draft session of the worktree only: not a
// draft, an ended or cancelling session, or one in another worktree.
func TestPlaceOf(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	wt, primary := aisessiontest.Worktree(t)
	other := filepath.Join(filepath.Dir(wt), "other")
	if out, err := exec.Command("git", "-C", primary, "worktree", "add", "-q", other, "-b", "other").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(wt, link); err != nil {
		t.Fatal(err)
	}
	sessions := []aisession.Session{
		{ID: "ais_00000000000000000000000000000001", Kind: aisession.KindDraft, State: aisession.StateRunning, Worktree: wt},
		{ID: "ais_00000000000000000000000000000002", State: aisession.StateEnded, Worktree: wt},
		{ID: "ais_00000000000000000000000000000003", State: aisession.StateCancelling, Worktree: wt},
		{ID: "ais_00000000000000000000000000000004", State: aisession.StateRunning, Worktree: other},
		{ID: "ais_00000000000000000000000000000005", State: aisession.StateIdle, Worktree: wt},
	}
	for _, dir := range []string{wt, link, filepath.Join(wt, ".")} {
		p, err := aiwork.PlaceOf(t.Context(), dir, sessions)
		if err != nil || p.Primary || p.Branch != "task" || p.Active == nil || p.Active.ID != sessions[4].ID {
			t.Errorf("%s: %+v %v", dir, p, err)
		}
	}
	p, err := aiwork.PlaceOf(t.Context(), wt, sessions[:4])
	if err != nil || p.Active != nil {
		t.Errorf("no active session: %+v %v", p, err)
	}
	p, err = aiwork.PlaceOf(t.Context(), primary, sessions)
	if err != nil || !p.Primary || p.Active != nil {
		t.Errorf("primary: %+v %v", p, err)
	}
	if _, err := aiwork.PlaceOf(t.Context(), t.TempDir(), nil); code(err) != aisession.RefuseNotWorktree {
		t.Errorf("not a worktree: %v", err)
	}
}
