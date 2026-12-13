package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/worktree"
)

// targetRepo gives the other repository of twoRepos a committed policy on
// origin's default branch (origin/HEAD), a working-tree policy that differs
// from it, and a linked worktree. It returns the linked worktree.
func targetRepo(t *testing.T, other, committed, workingTree string) string {
	t.Helper()
	write := func(content string) {
		if err := os.MkdirAll(filepath.Join(other, ".agentflow"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(other, ".agentflow", "config.yml"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(committed)
	runGit(t, other, "add", ".agentflow/config.yml")
	runGit(t, other, "commit", "-q", "-m", "chore: policy")
	runGit(t, other, "update-ref", "refs/remotes/origin/develop", "HEAD")
	runGit(t, other, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop")
	write(workingTree) // what a session could edit; never read for a crossing
	wt := filepath.Join(filepath.Dir(other), "agentflow-wt")
	runGit(t, other, "worktree", "add", "-q", "-b", "feat", wt)
	return wt
}

// allowUser sets the personal configuration the hooks read.
func allowUser(t *testing.T, other string, entries ...config.BoundaryAllow) {
	t.Helper()
	u := &config.User{}
	u.Boundary.Allow = entries
	u.Worktree.Checkouts = map[string]string{"helms-ai/agentflow": other}
	old := LoadUser
	LoadUser = func() (*config.User, error) { return u, nil }
	t.Cleanup(func() { LoadUser = old })
}

func fixedNow(t *testing.T, day string) {
	t.Helper()
	at, err := time.ParseInLocation(time.DateTime, day+" 23:30:00", time.Local)
	if err != nil {
		t.Fatal(err)
	}
	old := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = old })
}

func crossExit(t *testing.T, cmd, cwd string, conventionOnly bool) (int, string) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"cwd": cwd, "tool_input": map[string]string{"command": cmd}})
	var stderr bytes.Buffer
	return exitCode(PreBash(t.Context(), strings.NewReader(string(b)), &stderr, conventionOnly)), stderr.String()
}

func mergeBaseIs(t *testing.T, base string) {
	t.Helper()
	MergeGH = func(context.Context, string, ...string) (string, error) { return base + "\n", nil }
	t.Cleanup(func() { MergeGH = worktree.ExecGH })
}

var crossAllow = config.BoundaryAllow{From: "helms-ai/agent-commander", To: "helms-ai/agentflow", Actions: []string{"local", "remote"}}

// The original incident stays impossible: a coordinator in agent-commander
// merging an agentflow PR. Without an allowance the boundary refuses it; with
// one, agentflow's own committed policy decides, whatever the home allows,
// whatever agentflow's working tree says, and in convention-only mode too.
func TestIncidentStaysImpossible(t *testing.T) {
	home, _, other := twoRepos(t)
	targetRepo(t, other, "policy: {protected_branches: [main, develop]}\n", "policy: {coordinator_merge: true}\n")
	const merge = "gh pr merge 5 -R helms-ai/agentflow --squash"
	for _, conventionOnly := range []bool{false, true} {
		mergeBaseIs(t, "develop")
		allowUser(t, other) // no allowance
		code, msg := crossExit(t, merge, home, conventionOnly)
		if code != 2 || !strings.Contains(msg, "boundary.allow entry with from: helms-ai/agent-commander, to: helms-ai/agentflow and actions: [remote]") {
			t.Errorf("no allowance: exit %d %s", code, msg)
		}
		allowUser(t, other, crossAllow)
		code, msg = crossExit(t, merge, home, conventionOnly)
		if code != 2 || !strings.Contains(msg, "merging PRs is a human decision") || !strings.Contains(msg, "policy committed in helms-ai/agentflow") {
			t.Errorf("allowance, target without coordinator_merge committed: exit %d %s", code, msg)
		}
	}
	// The target commits coordinator_merge: a merge into main is still refused.
	runGit(t, other, "checkout", "-q", "--", ".")
	if err := os.WriteFile(filepath.Join(other, ".agentflow", "config.yml"), []byte("policy: {coordinator_merge: true}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, other, "commit", "-q", "-am", "chore: let the coordinator merge")
	runGit(t, other, "update-ref", "refs/remotes/origin/develop", "HEAD")
	allowUser(t, other, crossAllow)
	for _, conventionOnly := range []bool{false, true} {
		mergeBaseIs(t, "main")
		if code, msg := crossExit(t, merge, home, conventionOnly); code != 2 || !strings.Contains(msg, "merging into main is a release decision") {
			t.Errorf("base main: exit %d %s", code, msg)
		}
		mergeBaseIs(t, "develop")
		if code, msg := crossExit(t, merge, home, conventionOnly); code != 0 {
			t.Errorf("base develop, target allows it: exit %d %s", code, msg)
		}
	}
	// --admin and API merges are never allowed.
	for _, cmd := range []string{merge + " --admin", "gh api -X PUT repos/helms-ai/agentflow/pulls/5/merge"} {
		if code, msg := crossExit(t, cmd, home, false); code != 2 {
			t.Errorf("%s: exit %d %s", cmd, code, msg)
		}
	}
}

func TestAllowedCrossingsAndTheirLimits(t *testing.T) {
	home, _, other := twoRepos(t)
	otherWt := targetRepo(t, other, "policy: {protected_branches: [main, develop]}\n", "policy: {protected_branches: []}\n")
	allowUser(t, other, crossAllow)
	for _, c := range []struct {
		cmd  string
		want int
	}{
		{"git -C " + other + " fetch -q", 0},
		{"git -C " + other + " worktree add " + filepath.Join(filepath.Dir(other), "x") + " -b x", 0},
		{"git -C " + otherWt + " commit --allow-empty -m 'feat: add x'", 0},
		{"git -C " + other + " commit --allow-empty -m 'feat: add x'", 2}, // the primary checkout
		{"git -C " + otherWt + " push origin feat", 0},
		{"git -C " + otherWt + " push origin develop", 2}, // protected in the committed policy
		{"git -C " + otherWt + " push", 0},                // the worktree's branch, feat
		{"git -C " + otherWt + " push origin --tags", 2},  // release is not listed
		{"git -C " + otherWt + " push origin feat && echo ok", 2},
		{"git -C " + otherWt + " config core.hooksPath /dev/null", 2},
		{"gh pr create -R helms-ai/agentflow --title 'feat: add x' --body x", 0},
		{"gh pr create -R helms-ai/agentflow --title 'Add x' --body x", 2}, // the target's commit rules
		{"gh release create v1 -R helms-ai/agentflow", 2},
		// Forging the committed policy: rewriting origin/HEAD's branch locally.
		{"git -C " + otherWt + " fetch . HEAD:refs/remotes/origin/develop", 2},
		{"git -C " + otherWt + " push . HEAD:refs/remotes/origin/develop", 2},
		{"git -C " + other + " fetch origin +develop:refs/remotes/origin/develop", 2},
		{"git -C " + otherWt + " pull . feat", 2},
		{"git -C " + otherWt + " fetch " + otherWt + " feat", 2},
		{"git -C " + otherWt + " push origin HEAD:refs/remotes/origin/develop", 2},
		{"gh pr merge 5 -R helms-ai/agentflow --admin=true", 2},
	} {
		if code, msg := crossExit(t, c.cmd, home, false); code != c.want {
			t.Errorf("%s: exit %d want %d: %s", c.cmd, code, c.want, msg)
		}
	}
	b, err := os.ReadFile(filepath.Join(must(auditHome()), "audit.log"))
	if err != nil || !strings.Contains(string(b), `"target":"helms-ai/agentflow"`) || !strings.Contains(string(b), `"command":"gh pr create"`) {
		t.Errorf("audit log: %s %v", b, err)
	}
	if strings.Contains(string(b), "feat: add x") {
		t.Errorf("the audit log holds command arguments: %s", b)
	}
}

func must(s string, err error) string {
	if err != nil {
		panic(err)
	}
	return s
}

func TestAllowanceExpiresAtTheEndOfItsDay(t *testing.T) {
	home, _, other := twoRepos(t)
	targetRepo(t, other, "policy: {}\n", "policy: {}\n")
	e := crossAllow
	e.Expires = "2026-12-31"
	allowUser(t, other, e)
	cmd := "git -C " + other + " fetch -q"
	fixedNow(t, "2026-12-31")
	if code, msg := crossExit(t, cmd, home, false); code != 0 {
		t.Errorf("last day: exit %d %s", code, msg)
	}
	fixedNow(t, "2027-01-01")
	if code, _ := crossExit(t, cmd, home, false); code != 2 {
		t.Errorf("day after: exit %d", code)
	}
}

// A personal file that does not load, or an allowance for another home or
// target, changes nothing.
func TestDefaultsRefuseExactlyAsBefore(t *testing.T) {
	home, _, other := twoRepos(t)
	targetRepo(t, other, "policy: {}\n", "boundary: {allow: [{from: '*', to: helms-ai/agentflow, actions: [local, remote]}]}\n")
	cmds := []string{
		"git -C " + other + " fetch -q",
		"git -C " + other + " commit --allow-empty -m 'feat: x'",
		"gh pr merge 5 -R helms-ai/agentflow --squash",
		"gh pr create -R helms-ai/agentflow --title 'feat: x' --body x",
	}
	for name, load := range map[string]func() (*config.User, error){
		"empty":      func() (*config.User, error) { return &config.User{}, nil },
		"unreadable": func() (*config.User, error) { return nil, os.ErrPermission },
		"other home": func() (*config.User, error) {
			u := &config.User{}
			u.Boundary.Allow = []config.BoundaryAllow{{From: "ryanhelms/someone-else", To: "helms-ai/agentflow", Actions: config.BoundaryClasses}}
			return u, nil
		},
	} {
		LoadUser = load
		for _, cmd := range cmds {
			if code, msg := crossExit(t, cmd, home, false); code != 2 || !strings.Contains(msg, "agentflow delegate --repo agentflow") {
				t.Errorf("%s: %s: exit %d %s", name, cmd, code, msg)
			}
		}
	}
	LoadUser = func() (*config.User, error) { return &config.User{}, nil }
}

func TestGitHooksFollowTheAllowList(t *testing.T) {
	home, _, other := twoRepos(t)
	otherWt := targetRepo(t, other, "policy: {protected_branches: [main, develop]}\n", "policy: {protected_branches: []}\n")
	homeRepo, err := boundary.ResolveDir(t.Context(), home)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv(boundary.SessionEnv, homeRepo.CommonDir)
	line := func(ref string) string {
		return ref + " " + strings.Repeat("1", 40) + " " + ref + " " + strings.Repeat("0", 40) + "\n"
	}
	run := func(dir string, f func(*bytes.Buffer) error) (int, string) {
		t.Chdir(dir)
		var stderr bytes.Buffer
		return exitCode(f(&stderr)), stderr.String()
	}
	push := func(ref string) func(*bytes.Buffer) error {
		return func(b *bytes.Buffer) error { return PrePush(t.Context(), strings.NewReader(line(ref)), b) }
	}
	commit := func(b *bytes.Buffer) error { return PreCommit(t.Context(), b) }

	allowUser(t, other) // no allowance
	if code, msg := run(otherWt, push("refs/heads/feat")); code != 1 || !strings.Contains(msg, "boundary.allow") {
		t.Errorf("push without an allowance: exit %d %s", code, msg)
	}
	if code, _ := run(otherWt, commit); code != PreCommitRefused {
		t.Errorf("commit without an allowance: exit %d", code)
	}

	allowUser(t, other, crossAllow)
	if code, msg := run(otherWt, push("refs/heads/feat")); code != 0 {
		t.Errorf("push with remote: exit %d %s", code, msg)
	}
	if code, msg := run(otherWt, push("refs/heads/develop")); code != 1 {
		t.Errorf("push to the committed protected develop: exit %d %s", code, msg)
	}
	if code, _ := run(otherWt, push("refs/tags/v1")); code != 1 {
		t.Errorf("tag push without release: exit %d", code)
	}
	if code, msg := run(otherWt, commit); code != 0 {
		t.Errorf("commit in a linked worktree with local: exit %d %s", code, msg)
	}
	if code, msg := run(other, commit); code != PreCommitRefused || !strings.Contains(msg, "linked worktree") {
		t.Errorf("commit in the primary checkout: exit %d %s", code, msg)
	}
	t.Setenv("AGENTFLOW_ALLOW_PROMOTE", "1")
	if code, _ := run(otherWt, push("refs/heads/main")); code != 1 {
		t.Errorf("AGENTFLOW_ALLOW_PROMOTE must not help a session from another repository: exit %d", code)
	}
}

func TestCommitIdentity(t *testing.T) {
	home, wt, _ := twoRepos(t)
	_ = home
	u := &config.User{}
	u.Commit.Authors = []config.CommitAuthor{{Match: "helms-ai/*", Name: "Ryan", Email: "ryan@helms.example", ForbidEmails: []string{"*@work.example"}}}
	old := LoadUser
	LoadUser = func() (*config.User, error) { return u, nil }
	t.Cleanup(func() { LoadUser = old })
	msg := filepath.Join(t.TempDir(), "MSG")
	if err := os.WriteFile(msg, []byte("feat: add x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(wt)
	set := func(name, email string) {
		for _, k := range []string{"AUTHOR", "COMMITTER"} {
			t.Setenv("GIT_"+k+"_NAME", name)
			t.Setenv("GIT_"+k+"_EMAIL", email)
		}
	}
	for _, c := range []struct {
		name, email string
		want        int
		says        string
	}{
		{"Ryan", "ryan@helms.example", 0, ""},
		{"Ryan", "ryan@work.example", 1, `matches "*@work.example"`},
		{"Ryan", "other@helms.example", 1, "not ryan@helms.example"},
		{"Someone", "ryan@helms.example", 1, `not "Ryan"`},
	} {
		set(c.name, c.email)
		var stderr bytes.Buffer
		got := exitCode(CommitMsgHook(t.Context(), msg, &stderr))
		if got != c.want || !strings.Contains(stderr.String(), c.says) {
			t.Errorf("%s <%s>: exit %d want %d: %s", c.name, c.email, got, c.want, stderr.String())
		}
		if c.want == 1 && !strings.Contains(stderr.String(), "git config user.email 'ryan@helms.example'") {
			t.Errorf("no fix in: %s", stderr.String())
		}
	}
	// No entry matches another owner's repository.
	u.Commit.Authors[0].Match = "someone/*"
	set("Ryan", "ryan@work.example")
	if got := exitCode(CommitMsgHook(t.Context(), msg, &bytes.Buffer{})); got != 0 {
		t.Errorf("unmatched repository: exit %d", got)
	}
}
