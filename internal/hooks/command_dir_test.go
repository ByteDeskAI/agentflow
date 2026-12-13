package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/worktree"
)

// startOutsideGit starts the session in a folder that is no repository and
// returns a repository next to it, configured with config.
func startOutsideGit(t *testing.T, config string) (start, repo string) {
	t.Helper()
	gitEnv(t)
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv(boundary.SessionEnv, "")
	t.Setenv("GH_REPO", "")
	root := t.TempDir()
	start, repo = filepath.Join(root, "session"), filepath.Join(root, "app")
	for _, d := range []string{start, filepath.Join(repo, ".agentflow")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	runGit(t, repo, "init", "-q", "-b", "develop")
	if err := os.WriteFile(filepath.Join(repo, ".agentflow", "config.yml"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(start)
	return start, repo
}

func cmdDirExit(t *testing.T, command, cwd string) int {
	t.Helper()
	in, err := json.Marshal(map[string]any{"cwd": cwd, "tool_input": map[string]string{"command": command}})
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	return exitCode(PreBash(t.Context(), bytes.NewReader(in), &stderr, false))
}

// The hook reads policy from the folder the command runs in, not from the
// folder the session started in (problem 1 of #348).
func TestPreBashReadsPolicyFromCommandFolder(t *testing.T) {
	start, repo := startOutsideGit(t, "task_management: {provider: github-issues}\npolicy: {protected_branches: [main, develop], coordinator_merge: true}\n")
	MergeGH = func(_ context.Context, dir string, args ...string) (string, error) {
		if dir != repo {
			return "", errors.New("asked gh in " + dir)
		}
		return "develop\n", nil
	}
	t.Cleanup(func() { MergeGH = worktree.ExecGH })

	runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "chore: init", "--no-verify")
	if got := cmdDirExit(t, "gh pr merge 12 --squash", repo); got != 0 {
		t.Errorf("merge in the hook's cwd: exit %d, want 0 under the repository's coordinator_merge", got)
	}
	// coordinator_merge still allows only a single command, so a leading cd
	// is refused; the branch for the protected-push check comes from the cd.
	if got := cmdDirExit(t, "cd "+repo+" && gh pr merge 12 --squash", start); got != 2 {
		t.Errorf("cd then merge: exit %d, want 2", got)
	}
	for _, command := range []string{"cd " + repo + " && git push", "cd ../app && git push"} {
		if got := cmdDirExit(t, command, start); got != 2 {
			t.Errorf("%s: exit %d, want 2 (develop is protected in that repository)", command, got)
		}
	}
	// The session's own folder has no such policy.
	if got := cmdDirExit(t, "gh pr merge 12 --squash", start); got != 2 {
		t.Errorf("merge from the session folder: exit %d, want 2", got)
	}
}

func TestCommandDir(t *testing.T) {
	home, _ := os.UserHomeDir()
	t.Setenv("WORK", "/srv/work")
	for cmd, want := range map[string]string{
		"git status":                         "/a/b",
		"cd /x && git status":                "/x",
		"cd x; cd y && git status":           "/a/b/x/y",
		"cd .. && git status":                "/a",
		"cd $WORK/repo && git status":        "/srv/work/repo",
		"cd ~/repo && git status":            filepath.Join(home, "repo"),
		"pushd /x && popd && git status":     "/a/b",
		"git status && cd /x":                "/a/b",
		"cd /x | git status":                 "/a/b",
		"(cd /x && git status)":              "/a/b",
		"cd \"/with space\" && git status":   "/with space",
		"cd /x && cd /y && cd /z && git log": "/z",
	} {
		if got := CommandDir(cmd, "/a/b"); got != want {
			t.Errorf("%q: %q want %q", cmd, got, want)
		}
	}
}

// A raw git commit through the hook and `agentflow commit` (app.Validate)
// accept and refuse the same subjects (problem 2 of #348).
func TestCommitRulesMatchAgentflowCommit(t *testing.T) {
	for _, tc := range []struct {
		name, config string
		ok           map[string]bool
	}{
		{"github-issues", "task_management: {provider: github-issues}\n", map[string]bool{
			"chore: tidy the build": true, "fix(#12): handle empty input": true, "feat(PLAT-1): add quota api": true, "tidy the build": false,
		}},
		{"no provider", "agentflow: 1\n", map[string]bool{
			"chore: tidy the build": true, "fix(api): handle empty input": true, "tidy the build": false,
		}},
		{"key required", "commit: {require_key: true}\n", map[string]bool{
			"chore: tidy the build": false, "feat(PLAT-1): add quota api": true,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, repo := startOutsideGit(t, tc.config)
			runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "chore: init", "--no-verify")
			a, err := app.Open(t.Context(), repo, "test")
			if err != nil {
				t.Fatal(err)
			}
			for subject, ok := range tc.ok {
				hook := cmdDirExit(t, "cd "+repo+" && git commit -m '"+subject+"'", start) == 0
				commitOK := len(a.Validate(t.Context(), subject)) == 0
				if hook != ok || commitOK != ok {
					t.Errorf("%q: hook accepts %v, agentflow commit accepts %v, want %v", subject, hook, commitOK, ok)
				}
			}
		})
	}
}

// Outside any repository the hook uses the same defaults as a repository
// without configuration: a conventional subject needs no key.
func TestPreBashDefaultsOutsideGit(t *testing.T) {
	startOutsideGit(t, "")
	if got := cmdDirExit(t, "git commit -m 'chore: tidy the build'", ""); got != 0 {
		t.Fatalf("plain conventional subject outside git: exit %d", got)
	}
	if got := cmdDirExit(t, "git commit -m 'tidy the build'", ""); got != 2 {
		t.Fatalf("non-conventional subject outside git: exit %d", got)
	}
}
