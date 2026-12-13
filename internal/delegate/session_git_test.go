package delegate

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// acpRig is a home repository and a target repository in temporary
// folders, with the safe git environment and fake session functions.
type acpRig struct {
	t                  *testing.T
	base, acct, afHome string
	home, target       string
	homeRepo           boundary.Repo
	ctx                context.Context
	user               *config.User
	starts             []aisession.StartRequest
}

func newACPRig(t *testing.T) *acpRig {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found: the ACP delegation is not proven")
	}
	base, _ := filepath.EvalSymlinks(t.TempDir())
	r := &acpRig{t: t, base: base, acct: filepath.Join(base, "acct"), afHome: filepath.Join(base, "acct", ".agentflow"),
		home: filepath.Join(base, "home"), target: filepath.Join(base, "target")}
	for _, d := range []string{r.acct, filepath.Join(r.afHome, "ai", "git", "empty-hooks"), filepath.Join(r.afHome, "ai", "git", "scratch")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{r.home, r.target} {
		r.git(base, "init", "-q", "-b", "main", d)
		r.git(d, "commit", "-q", "--allow-empty", "-m", "chore: init")
	}
	common, _ := filepath.EvalSymlinks(filepath.Join(r.home, ".git"))
	r.homeRepo = boundary.Repo{CommonDir: common, Dir: r.home}
	env := gitx.SafeEnv{Git: git, Home: r.acct, PATH: []string{filepath.Dir(git), "/usr/bin", "/bin"},
		HooksDir: filepath.Join(r.afHome, "ai", "git", "empty-hooks"), Scratch: filepath.Join(r.afHome, "ai", "git", "scratch"), NoSystemConfig: os.Getenv("AGENTFLOW_TEST_GIT_SYSTEM") != "1"}
	r.ctx = gitx.WithSafeEnv(aisession.WithRequester(context.Background(), aisession.Requester{Kind: aisession.RequesterPerson, Surface: aisession.SurfaceTerminal}), env)
	r.user = &config.User{}
	r.user.Worktree.Root = filepath.Join(base, "worktrees")
	r.user.Worktree.Checkouts = map[string]string{"target": r.target}
	return r
}

func (r *acpRig) git(dir string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(r.base, "gitconfig"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *acpRig) deps() SessionDeps {
	return SessionDeps{Home: r.afHome, User: r.user, AccountHome: r.acct,
		Prepare: func(_ context.Context, sr aisession.StartRequest) (aisession.Plan, error) {
			if sr.Delegate == nil || sr.Dir == "" {
				r.t.Errorf("Prepare without the delegation: %+v", sr)
			}
			return aisession.Plan{Harness: sr.Harness, EnvNames: []string{"PATH"}, Prompt: sr.Prompt}, nil
		},
		Start: func(_ context.Context, sr aisession.StartRequest) (aisession.Session, error) {
			r.starts = append(r.starts, sr)
			return aisession.Session{ID: "ais_0123456789abcdef0123456789abcdef"}, nil
		},
	}
}

func code(err error) string {
	var ar *aisession.Refusal
	var sr *gitx.SafeRefusal
	switch {
	case errors.As(err, &ar):
		return ar.Code
	case errors.As(err, &sr):
		return sr.Code
	}
	return ""
}

// TestDelegateTargetsListedOnly: only a repository in the person's
// worktree.checkouts, never the ~/GitHub/<name> fallback; with an account
// layer, it must list the same path.
func TestDelegateTargetsListedOnly(t *testing.T) {
	r := newACPRig(t)
	if err := os.MkdirAll(filepath.Join(r.acct, "GitHub"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.git(r.base, "init", "-q", filepath.Join(r.acct, "GitHub", "other"))
	d := r.deps()
	for name, want := range map[string]string{"other": aisession.RefuseTargetNotListed, "nowhere": aisession.RefuseTargetNotListed} {
		if _, err := BuildSession(r.ctx, r.homeRepo, r.home, Request{Repo: name, Task: "x", Harness: "fake"}, d); code(err) != want {
			t.Errorf("%s: %v", name, err)
		}
	}
	acct := &config.User{}
	d.Account = acct
	if _, err := BuildSession(r.ctx, r.homeRepo, r.home, Request{Repo: "target", Task: "x", Harness: "fake"}, d); code(err) != aisession.RefuseTargetNotListedAccount {
		t.Errorf("account lists nothing: %v", err)
	}
	acct.Worktree.Checkouts = map[string]string{"target": r.home}
	if _, err := BuildSession(r.ctx, r.homeRepo, r.home, Request{Repo: "target", Task: "x", Harness: "fake"}, d); code(err) != aisession.RefuseTargetNotListedAccount {
		t.Errorf("account lists another path: %v", err)
	}
	acct.Worktree.Checkouts = map[string]string{"target": r.target}
	if _, err := BuildSession(r.ctx, r.homeRepo, r.home, Request{Repo: "target", Task: "x", Harness: "fake"}, d); code(err) != aisession.RefuseWorktreeRootAccount {
		t.Errorf("account root differs: %v", err)
	}
	acct.Worktree.Root = r.user.Worktree.Root
	if _, err := BuildSession(r.ctx, r.homeRepo, r.home, Request{Repo: "target", Task: "x", Harness: "fake"}, d); err != nil {
		t.Errorf("both layers agree: %v", err)
	}
	// The other refusals, in order.
	if _, err := BuildSession(r.ctx, r.homeRepo, r.home, Request{Repo: "target", Task: "x", Harness: "fake", Agent: "claude"}, d); code(err) != CodeUsage {
		t.Errorf("--agent: %v", err)
	}
	sess := aisession.WithRequester(r.ctx, aisession.Requester{Kind: aisession.RequesterSession})
	if _, err := BuildSession(sess, r.homeRepo, r.home, Request{Repo: "target", Task: "x", Harness: "fake"}, d); code(err) != aisession.RefuseNested {
		t.Errorf("nested: %v", err)
	}
	r.user.Worktree.Checkouts["self"] = r.home
	if _, err := BuildSession(r.ctx, r.homeRepo, r.home, Request{Repo: "self", Task: "x", Harness: "fake"}, SessionDeps{Home: r.afHome, User: r.user, AccountHome: r.acct, Prepare: d.Prepare}); code(err) != aisession.RefuseTargetIsHome {
		t.Errorf("home: %v", err)
	}
	r.user.Worktree.Checkouts["owner"] = r.target
	if _, err := BuildSession(r.ctx, r.homeRepo, r.home, Request{Repo: "someone/owner", Task: "x", Harness: "fake"}, SessionDeps{Home: r.afHome, User: r.user, AccountHome: r.acct, Prepare: d.Prepare}); code(err) != aisession.RefuseTargetOwner {
		t.Errorf("owner: %v", err)
	}
	r.user.Worktree.Root = filepath.Join(r.target, "inside")
	if _, err := BuildSession(r.ctx, r.homeRepo, r.home, Request{Repo: "target", Task: "x", Harness: "fake"}, SessionDeps{Home: r.afHome, User: r.user, AccountHome: r.acct, Prepare: d.Prepare}); code(err) != aisession.RefuseWorktreeRootUnsafe {
		t.Errorf("root in a repository: %v", err)
	}
}

// TestDelegatePlanDeterministic: the preview and the confirmed call plan
// the same; a moved start changes the plan (so the gate refuses
// operation_changed); applying writes the record, the worktree and the
// branch and starts one detached delegated session; a second delegation
// of the same task is refused.
func TestDelegatePlanDeterministic(t *testing.T) {
	r := newACPRig(t)
	d := r.deps()
	req := Request{Repo: "target", Task: "fix the docs", Harness: "fake"}
	p1, err := BuildSession(r.ctx, r.homeRepo, r.home, req, d)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := BuildSession(r.ctx, r.homeRepo, r.home, req, d)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := mustJSON(t, p1), mustJSON(t, p2); a != b {
		t.Fatalf("plans differ:\n%s\n%s", a, b)
	}
	sp := p1.ACP
	if !strings.HasPrefix(sp.Delegation, "aid_") || len(sp.Delegation) != 20 || sp.Branch != "delegate/"+sp.Delegation ||
		sp.AI.Ceiling != aisession.CeilingConfirm || sp.StartRef != "main" || !strings.Contains(sp.Keep, sp.Delegation) {
		t.Errorf("plan %+v", sp)
	}
	if !strings.Contains(strings.Join(sp.Git.Argv, " "), "worktree add -b "+sp.Branch) {
		t.Errorf("argv %q", sp.Git.Argv)
	}
	r.git(r.target, "commit", "-q", "--allow-empty", "-m", "chore: move")
	p3, err := BuildSession(r.ctx, r.homeRepo, r.home, req, d)
	if err != nil || mustJSON(t, p3) == mustJSON(t, p1) {
		t.Fatalf("a moved start planned the same: %v", err)
	}
	res, err := ApplySession(r.ctx, p3, d)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusSessionStarted || len(r.starts) != 1 || r.starts[0].Delegate == nil || r.starts[0].Delegate.ID != p3.ACP.Delegation || !r.starts[0].Detach {
		t.Fatalf("apply %+v starts %+v", res, r.starts)
	}
	rec, err := aisession.ReadDelegation(r.afHome, p3.ACP.Delegation)
	if err != nil || rec.State != aisession.DelegationStarted || rec.Session == "" {
		t.Fatalf("record %+v %v", rec, err)
	}
	if _, err := os.Stat(filepath.Join(rec.Worktree, ".git")); err != nil {
		t.Errorf("worktree %s: %v", rec.Worktree, err)
	}
	if got := r.git(rec.Worktree, "branch", "--show-current"); got != rec.Branch {
		t.Errorf("branch %q", got)
	}
	if _, err := BuildSession(r.ctx, r.homeRepo, r.home, req, d); code(err) != aisession.RefuseDelegationExists {
		t.Errorf("again: %v", err)
	}
	// Only the new branch appeared in the target.
	if got := r.git(r.target, "for-each-ref", "--format=%(refname)", "refs/heads"); got != "refs/heads/"+rec.Branch+"\nrefs/heads/main" {
		t.Errorf("refs %q", got)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := jsonMarshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Review 5: a link inside the worktree root that leads into an agentflow
// home (or outside the root) is refused worktree_root_unsafe, before any
// git command plans the add.
func TestDelegateRootLinkRefused(t *testing.T) {
	r := newACPRig(t)
	if err := os.MkdirAll(r.user.Worktree.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(r.afHome, "ai"), filepath.Join(r.user.Worktree.Root, "target")); err != nil {
		t.Fatal(err)
	}
	if _, err := BuildSession(r.ctx, r.homeRepo, r.home, Request{Repo: "target", Task: "x", Harness: "fake"}, r.deps()); code(err) != aisession.RefuseWorktreeRootUnsafe {
		t.Fatalf("a link into the agentflow home: %v", err)
	}
	_ = os.Remove(filepath.Join(r.user.Worktree.Root, "target"))
	if err := os.Symlink(t.TempDir(), filepath.Join(r.user.Worktree.Root, "target")); err != nil {
		t.Fatal(err)
	}
	if _, err := BuildSession(r.ctx, r.homeRepo, r.home, Request{Repo: "target", Task: "x", Harness: "fake"}, r.deps()); code(err) != aisession.RefuseWorktreeRootUnsafe {
		t.Fatalf("a link out of the root: %v", err)
	}
}
