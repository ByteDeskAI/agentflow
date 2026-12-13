package ai_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// InPrimaryCheckout needs both git and the files on disk to say "linked
// worktree": a subdirectory, a symlink, GIT_DIR, GIT_WORK_TREE and
// GIT_COMMON_DIR, a separate git directory and a hand-written .git file
// cannot make the primary checkout look linked.
func TestInPrimaryCheckout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	wt, primary := aisessiontest.Worktree(t)
	admin := gitIn(t, wt, "rev-parse", "--path-format=absolute", "--git-dir")
	mkdir := func(p string) string {
		t.Helper()
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	link := func(target string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// A primary checkout whose .git is a file naming its git directory.
	separate := filepath.Join(t.TempDir(), "sep")
	gitIn(t, mkdir(filepath.Join(t.TempDir(), "x")), "init", "-q", "--separate-git-dir", filepath.Join(t.TempDir(), "sep.git"), separate)
	// A folder whose .git file names the primary checkout's git directory.
	forged := mkdir(filepath.Join(t.TempDir(), "forged"))
	if err := os.WriteFile(filepath.Join(forged, ".git"), []byte("gitdir: "+filepath.Join(primary, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// A folder inside the primary checkout whose .git file names the real
	// linked worktree's admin folder: commondir checks out, gitdir does not
	// point back.
	stolen := mkdir(filepath.Join(primary, "stolen"))
	if err := os.WriteFile(filepath.Join(stolen, ".git"), []byte("gitdir: "+admin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A folder whose .git is a link to the worktree's .git file.
	linkedGit := mkdir(filepath.Join(t.TempDir(), "linkedgit"))
	if err := os.Symlink(filepath.Join(wt, ".git"), filepath.Join(linkedGit, ".git")); err != nil {
		t.Fatal(err)
	}
	// A worktree moved with plain mv: its admin folder still names the old
	// place until git worktree repair.
	moved, _ := aisessiontest.Worktree(t)
	movedTo := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(moved, movedTo); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		dir     string
		env     map[string]string
		primary bool
	}{
		{"the primary checkout", primary, nil, true},
		{"a subdirectory of it", mkdir(filepath.Join(primary, "a", "b")), nil, true},
		{"a symlink to it", link(primary), nil, true},
		{"a linked worktree", wt, nil, false},
		{"a subdirectory of the worktree", mkdir(filepath.Join(wt, "sub")), nil, false},
		{"a symlink to the worktree", link(wt), nil, false},
		{"GIT_DIR names the worktree's admin folder", primary, map[string]string{"GIT_DIR": admin, "GIT_WORK_TREE": primary}, true},
		{"GIT_DIR alone names the admin folder", mkdir(filepath.Join(primary, "c")), map[string]string{"GIT_DIR": admin}, true},
		{"GIT_DIR names the primary git directory in the worktree", wt, map[string]string{"GIT_DIR": filepath.Join(primary, ".git"), "GIT_WORK_TREE": wt}, true},
		{"GIT_COMMON_DIR names another folder", primary, map[string]string{"GIT_COMMON_DIR": t.TempDir()}, true},
		{"a separate git directory", separate, nil, true},
		{"a forged .git file", forged, nil, true},
		{"a .git file naming the real worktree's admin folder", stolen, nil, true},
		{"a .git that is a link", linkedGit, nil, true},
		{"a worktree moved without git worktree repair", movedTo, nil, true},
		{"not a repository", t.TempDir(), nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			if got := ai.InPrimaryCheckout(t.Context(), c.dir); got != c.primary {
				t.Errorf("InPrimaryCheckout(%s) = %v, want %v", c.dir, got, c.primary)
			}
		})
	}
}
