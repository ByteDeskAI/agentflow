package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/delegate"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// TestDelegateSessionAlwaysAsks: delegate --harness gates delegate.session
// with Plan.Force, so it asks at autonomy auto; the dry run and the
// question write nothing; the confirmed call creates the worktree, starts
// the session once with the delegation and records it started.
func TestDelegateSessionAlwaysAsks(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found: the ACP delegation is not proven")
	}
	a, _ := issueApp(t)
	a.Gate.Autonomy.Local = config.Auto
	base, _ := filepath.EvalSymlinks(t.TempDir())
	acct, afHome, target := filepath.Join(base, "acct"), filepath.Join(base, "acct", ".agentflow"), filepath.Join(base, "target")
	hooks, scratch := filepath.Join(afHome, "ai", "git", "empty-hooks"), filepath.Join(afHome, "ai", "git", "scratch")
	for _, d := range []string{hooks, scratch} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	mustGit(t, &gitx.Repo{Dir: base}, "init", "-q", "-b", "main", target)
	mustGit(t, &gitx.Repo{Dir: target}, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "chore: init")
	user := &config.User{}
	user.Worktree.Root = filepath.Join(base, "worktrees")
	user.Worktree.Checkouts = map[string]string{"target": target}
	var starts []aisession.StartRequest
	old := DelegateSession
	t.Cleanup(func() { DelegateSession = old })
	DelegateSession = func(ctx context.Context, _ *App) (context.Context, delegate.SessionDeps, error) {
		env := gitx.SafeEnv{Git: git, Home: acct, PATH: []string{filepath.Dir(git), "/usr/bin", "/bin"}, HooksDir: hooks, Scratch: scratch, NoSystemConfig: true}
		ctx = gitx.WithSafeEnv(aisession.WithRequester(ctx, aisession.Requester{Kind: aisession.RequesterPerson, Surface: aisession.SurfaceTerminal}), env)
		return ctx, delegate.SessionDeps{Home: afHome, User: user, AccountHome: acct,
			Prepare: func(_ context.Context, sr aisession.StartRequest) (aisession.Plan, error) {
				return aisession.Plan{Harness: sr.Harness, Prompt: sr.Prompt}, nil
			},
			Start: func(_ context.Context, sr aisession.StartRequest) (aisession.Session, error) {
				starts = append(starts, sr)
				return aisession.Session{ID: "ais_0123456789abcdef0123456789abcdef"}, nil
			}}, nil
	}
	req := delegate.Request{Repo: "target", Task: "fix the flaky test", Harness: "fake"}
	dry := req
	dry.DryRun = true
	v, err := a.Delegate(t.Context(), dry, "")
	if err != nil {
		t.Fatal(err)
	}
	p, ok := v.(*delegate.Plan)
	if !ok || p.Status != delegate.StatusSession || p.ACP == nil {
		t.Fatalf("dry run: %#v", v)
	}
	wt := filepath.Join(user.Worktree.Root, "target", "delegate", p.ACP.Delegation)
	v, err = a.Delegate(t.Context(), req, "")
	if err != nil {
		t.Fatal(err)
	}
	tok := confirmation(t, v)
	if _, err := os.Stat(wt); !os.IsNotExist(err) || len(starts) != 0 {
		t.Fatalf("wrote before the confirmation: %v %d", err, len(starts))
	}
	if _, err := aisession.ReadDelegation(afHome, p.ACP.Delegation); err == nil {
		t.Fatal("a record before the confirmation")
	}
	v, err = a.Delegate(t.Context(), req, tok)
	if err != nil {
		t.Fatal(err)
	}
	p = v.(*delegate.Plan)
	if p.Status != delegate.StatusSessionStarted || len(starts) != 1 || starts[0].Delegate == nil || !starts[0].Detach {
		t.Fatalf("started %+v %+v", p, starts)
	}
	if fi, err := os.Stat(filepath.Join(wt, ".git")); err != nil || fi.IsDir() {
		t.Fatalf("no linked worktree at %s: %v", wt, err)
	}
	rec, err := aisession.ReadDelegation(afHome, p.ACP.Delegation)
	if err != nil || rec.State != aisession.DelegationStarted || rec.Session == "" {
		t.Fatalf("record %+v %v", rec, err)
	}
	discardDelegation(t, a, afHome, git, acct, hooks, scratch, target, wt, p.ACP.Delegation, p.ACP.Branch)
}

// endedManager reports every session in state.
type endedManager struct {
	aisession.Manager
	state aisession.State
}

func (m *endedManager) Get(_ context.Context, id aisession.ID) (aisession.Session, []aisession.AskRecord, error) {
	return aisession.Session{ID: id, State: m.state}, nil, nil
}

// discardDelegation: ai discard of an aid_ ID is a person's only, refuses
// while the session runs, lists the loss, and removes only the worktree,
// its branch and the record.
func discardDelegation(t *testing.T, a *App, afHome, git, acct, hooks, scratch, target, wt, id, branch string) {
	t.Helper()
	m := &endedManager{state: aisession.StateRunning}
	withManager(t, m)
	rec, err := aisession.ReadDelegation(afHome, id)
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(afHome, "config.yml")
	settings := "worktree:\n  root: " + filepath.Dir(filepath.Dir(filepath.Dir(wt))) + "\n  checkouts:\n    target: " + target + "\n"
	if err := os.WriteFile(cfg, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	var events []string
	o := aisession.Options{Home: afHome, EmitDelegate: func(_ context.Context, origin string, e bus.Event) error {
		events = append(events, string(e.Type)+" "+string(e.Payload))
		return nil
	}}
	env := gitx.SafeEnv{Git: git, Home: acct, PATH: []string{filepath.Dir(git), "/usr/bin", "/bin"}, HooksDir: hooks, Scratch: scratch, NoSystemConfig: true}
	base := gitx.WithSafeEnv(t.Context(), env)
	person := aisession.WithRequester(base, aisession.Requester{Kind: aisession.RequesterPerson, Surface: aisession.SurfaceTerminal})
	agent := aisession.WithRequester(base, aisession.Requester{Kind: aisession.RequesterAgent, Surface: aisession.SurfaceMCP})
	codeOf := func(err error) string {
		var r *aisession.Refusal
		if errors.As(err, &r) {
			return r.Code
		}
		return ""
	}
	if _, err := a.AIDelegationDiscardPlan(agent, o, id); codeOf(err) != aisession.AnswerNeedsPerson {
		t.Fatalf("agent: %v", err)
	}
	// Review 6: a record changed on disk to name another branch or
	// worktree removes nothing.
	for name, edit := range map[string]func(*aisession.DelegationRecord){
		"branch":   func(r *aisession.DelegationRecord) { r.Branch = "main" },
		"worktree": func(r *aisession.DelegationRecord) { r.Worktree = target },
		"checkout": func(r *aisession.DelegationRecord) { r.Checkout = acct },
	} {
		if _, err := aisession.UpdateDelegation(afHome, id, func(r *aisession.DelegationRecord) error { edit(r); return nil }); err != nil {
			t.Fatal(err)
		}
		var sr *gitx.SafeRefusal
		if _, err := a.AIDelegationDiscardPlan(person, o, id); !errors.As(err, &sr) || sr.Code != gitx.CodeChanged {
			t.Errorf("a changed %s: %v", name, err)
		}
		if _, err := aisession.UpdateDelegation(afHome, id, func(r *aisession.DelegationRecord) error { *r = rec; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.AIDelegationDiscardPlan(person, o, id); codeOf(err) != aisession.RefuseRunning {
		t.Fatalf("running: %v", err)
	}
	m.state = aisession.StateEnded
	if err := os.WriteFile(filepath.Join(wt, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := a.AIDelegationDiscardPlan(person, o, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Worktrees) != 1 || plan.Worktrees[0].Branch != branch || len(plan.Worktrees[0].Loss.Untracked) != 1 {
		t.Fatalf("plan %+v", plan)
	}
	if _, err := a.AIDelegationDiscard(agent, o, id, plan); codeOf(err) != aisession.AnswerNeedsPerson {
		t.Fatalf("agent discard: %v", err)
	}
	res, err := a.AIDelegationDiscard(person, o, id, plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 1 {
		t.Fatalf("result %+v", res)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree kept: %v", err)
	}
	if _, err := aisession.ReadDelegation(afHome, id); !errors.Is(err, aisession.ErrNoDelegation) {
		t.Fatalf("record kept: %v", err)
	}
	out, err := exec.Command(git, "-C", target, "for-each-ref", "--format=%(refname)", "refs/heads").Output()
	if err != nil || strings.Contains(string(out), branch) || !strings.Contains(string(out), "refs/heads/main") {
		t.Fatalf("branches %q %v", out, err)
	}
	if len(events) != 1 || !strings.Contains(events[0], `"state":"discarded"`) {
		t.Fatalf("events %v", events)
	}
	if _, err := a.AIDelegationDiscardPlan(person, o, id); codeOf(err) != aisession.AnswerNotFound {
		t.Fatalf("again: %v", err)
	}
}

// TestDelegateSessionWithoutManager: a build without AI sessions refuses
// --harness and leaves the tmux path alone.
func TestDelegateSessionWithoutManager(t *testing.T) {
	a, _ := issueApp(t)
	old := DelegateSession
	t.Cleanup(func() { DelegateSession = old })
	DelegateSession = nil
	if _, err := a.Delegate(t.Context(), delegate.Request{Repo: "x", Task: "y", Harness: "fake"}, ""); !errors.Is(err, ErrNoAISessions) {
		t.Fatalf("got %v", err)
	}
}
