package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/gitx"
)

// With worktree.base set, start branches from origin/<base> and pr proposes
// <base>. Without it both keep the remote's default branch (the other start
// and pr_prepare golden files).
func TestGoldenStartFromWorktreeBase(t *testing.T) {
	a, _, g := goldenIssueApp(t, "autonomy: {remote: confirm, local: auto}\n")
	ctx := t.Context()
	// origin/develop is one commit ahead of main.
	mustGit(t, a.Repo, "switch", "-q", "-c", "develop", "main")
	mustGit(t, a.Repo, "commit", "-q", "--allow-empty", "-m", "chore: develop only")
	develop := strings.TrimSpace(mustOut(t, a.Repo, "rev-parse", "HEAD"))
	mustGit(t, a.Repo, "update-ref", "refs/remotes/origin/develop", develop)
	mustGit(t, a.Repo, "update-ref", "refs/remotes/origin/main", "main")
	mustGit(t, a.Repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	mustGit(t, a.Repo, "switch", "-q", "feature")
	setWorktreeBase(t, a, "develop")
	a = reopen(t, a, "autonomy: {remote: confirm, local: auto}\n")

	pending, err := a.Start(ctx, "#42", true, "")
	if err != nil {
		t.Fatal(err)
	}
	g.json("start/worktree_base_needs_confirmation.json", pending)
	done, err := a.Start(ctx, "#42", true, confirmation(t, pending))
	if err != nil {
		t.Fatal(err)
	}
	g.json("start/worktree_base_applied.json", done)
	w := &gitx.Repo{Dir: done.(StartResult).Worktree}
	if got := strings.TrimSpace(mustOut(t, w, "rev-parse", "HEAD")); got != develop {
		t.Fatalf("worktree starts at %s, want origin/develop %s", got, develop)
	}
	if got := a.baseRef(ctx); got != "refs/remotes/origin/develop" {
		t.Fatalf("baseRef = %q, want refs/remotes/origin/develop", got)
	}
}

func TestGoldenPRPrepareWorktreeBase(t *testing.T) {
	a, _, g := goldenJiraApp(t, "autonomy: {remote: confirm}\n")
	goldenPublication(t, a)
	a.Cfg.Worktree.Base = "develop"
	out, err := a.PRPrepare(t.Context(), PROpenInput{Title: "feat(PLAT-1): bound quota", Body: "Adds the quota check."})
	if err != nil {
		t.Fatal(err)
	}
	g.json("pr_prepare/worktree_base.json", out)
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); !strings.Contains(s, `"base":"develop"`) {
		t.Fatalf("pr prepare does not propose develop: %s", s)
	}
}

func mustOut(t *testing.T, r *gitx.Repo, args ...string) string {
	t.Helper()
	out, err := r.Git(t.Context(), args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

// setWorktreeBase adds worktree.base to the repository config and commits it.
func setWorktreeBase(t *testing.T, a *App, base string) {
	t.Helper()
	p := filepath.Join(a.Repo.Dir, ".agentflow", "config.yml")
	old, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(old, []byte("worktree:\n  base: "+base+"\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	mustGit(t, a.Repo, "add", ".agentflow/config.yml")
	mustGit(t, a.Repo, "commit", "-q", "-m", "chore(PLAT-1): set worktree.base")
}

// The Jira (legacy) start path also branches from origin/<worktree.base>.
func TestJiraStartFromWorktreeBase(t *testing.T) {
	a, _, _ := goldenJiraApp(t, "autonomy: {remote: auto, local: auto}\n")
	ctx := t.Context()
	mustGit(t, a.Repo, "branch", "develop", "HEAD~1")
	develop := strings.TrimSpace(mustOut(t, a.Repo, "rev-parse", "develop"))
	mustGit(t, a.Repo, "update-ref", "refs/remotes/origin/develop", develop)
	a.Cfg.Worktree.Base = "develop"
	done, err := a.Start(ctx, "PLAT-1", true, "")
	if err != nil {
		t.Fatal(err)
	}
	w := &gitx.Repo{Dir: done.(StartResult).Worktree}
	if got := strings.TrimSpace(mustOut(t, w, "rev-parse", "HEAD")); got != develop {
		t.Fatalf("worktree starts at %s, want origin/develop %s", got, develop)
	}
}

// worktree.base comes from a committed config, so it is resolved only as
// refs/remotes/origin/<base> or refs/heads/<base> (review F1, F2). Names of
// other git state fall back to the remote's default branch and never start
// the task branch on a stash, a tag, a commit prefix or FETCH_HEAD.
func TestWorktreeBaseResolvesOnlyBranches(t *testing.T) {
	a, _, _ := goldenIssueApp(t, "autonomy: {remote: auto, local: auto}\n")
	ctx := t.Context()
	mustGit(t, a.Repo, "update-ref", "refs/remotes/origin/main", "main")
	mustGit(t, a.Repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	main := strings.TrimSpace(mustOut(t, a.Repo, "rev-parse", "main"))
	// A planted commit that no branch holds, reachable as a stash, a tag, FETCH_HEAD and its prefix.
	mustGit(t, a.Repo, "commit", "-q", "--allow-empty", "-m", "chore: planted")
	planted := strings.TrimSpace(mustOut(t, a.Repo, "rev-parse", "HEAD"))
	mustGit(t, a.Repo, "reset", "-q", "--hard", "HEAD~1")
	mustGit(t, a.Repo, "tag", "release", planted)
	mustGit(t, a.Repo, "tag", "origin/develop", planted) // shadows origin/develop as a short name
	mustGit(t, a.Repo, "update-ref", "refs/stash", planted)
	if err := os.WriteFile(filepath.Join(a.Repo.GitDir(ctx), "FETCH_HEAD"), []byte(planted+"\t\tbranch 'x'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{"stash", "release", planted[:12], "FETCH_HEAD", "develop"} {
		t.Run(base, func(t *testing.T) {
			a.Cfg.Worktree.Base = base
			ref, commit := a.baseStart(ctx)
			if commit == planted || commit != main {
				t.Fatalf("base %q resolves to %s (%s), want the default branch %s", base, ref, commit, main)
			}
		})
	}
	// The real branch still wins over the tag of the same short name.
	mustGit(t, a.Repo, "update-ref", "refs/remotes/origin/develop", main)
	a.Cfg.Worktree.Base = "develop"
	if ref, commit := a.baseStart(ctx); ref != "refs/remotes/origin/develop" || commit != main {
		t.Fatalf("develop resolves to %s %s", ref, commit)
	}
}

// The branch starts at the commit the confirmed summary named. When
// origin/<base> moves between preview and apply, the old confirmation no
// longer matches and nothing is created (review F3).
func TestStartFromWorktreeBaseConfirmsTheCommit(t *testing.T) {
	a, _, _ := goldenIssueApp(t, "autonomy: {remote: confirm, local: auto}\n")
	ctx := t.Context()
	first := strings.TrimSpace(mustOut(t, a.Repo, "rev-parse", "main"))
	mustGit(t, a.Repo, "update-ref", "refs/remotes/origin/develop", first)
	setWorktreeBase(t, a, "develop")
	a = reopen(t, a, "autonomy: {remote: confirm, local: auto}\n")
	pending, err := a.Start(ctx, "#42", true, "")
	if err != nil {
		t.Fatal(err)
	}
	if c := pending.(*Pending).Summary.(map[string]any)["start_commit"]; c != first {
		t.Fatalf("start_commit = %v, want %s", c, first)
	}
	// origin/develop moves after the preview.
	mustGit(t, a.Repo, "commit", "-q", "--allow-empty", "-m", "chore(PLAT-1): moved")
	moved := strings.TrimSpace(mustOut(t, a.Repo, "rev-parse", "HEAD"))
	mustGit(t, a.Repo, "update-ref", "refs/remotes/origin/develop", moved)
	again, err := a.Start(ctx, "#42", true, confirmation(t, pending))
	if _, ok := again.(StartResult); ok || err == nil && again.(*Pending).Status != "needs_confirmation" {
		t.Fatalf("a stale confirmation started the task: %+v, %v", again, err)
	}
	if out := mustOut(t, a.Repo, "branch", "--list", "issue-42-*"); strings.TrimSpace(out) != "" {
		t.Fatalf("a branch was created: %s", out)
	}
}
