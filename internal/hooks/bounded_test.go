package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/worktree"
)

// The whole pre-bash path reads the worst lines quickly, with and without a
// session home, and refuses a line it cannot read: the boundary check and
// every never-list rule together stay far inside the hook's time limit.
func TestPreBashWorstLinesStayFast(t *testing.T) {
	home, _, _ := twoRepos(t)
	MergeGH = func(context.Context, string, ...string) (string, error) { return "develop\n", nil }
	t.Cleanup(func() { MergeGH = worktree.ExecGH })
	folders := t.TempDir()
	var many strings.Builder
	for i := range 200 {
		dir := filepath.Join(folders, fmt.Sprint(i))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&many, "git -C %s push; ", dir)
	}
	fill := func(unit, tail string) string {
		return strings.Repeat(unit, (boundary.MaxLine-len(tail))/len(unit)) + tail
	}
	big := strings.Repeat("a", 100<<10)
	lines := map[string]string{
		"env -C":        fill("env -Cx ", "agentflow plugin add x"),
		"sudo -D":       fill("sudo -D x ", "agentflow plugin add x"),
		"cd":            fill("cd x; ", "git push"),
		"git -C":        "git " + fill("-C x ", "push"),
		"cd $A":         "export A=" + big + "; cd " + strings.Repeat("$A", (boundary.MaxLine-len(big)-20)/2),
		"env -S":        fill("env -S env ", "agentflow plugin add x"),
		"open $(":       fill("$(", ""),
		"gh api":        fill("$a api ", "x"),
		"gh -R":         fill("$a -R ", "x"),
		"many folders":  many.String(),
		"too long":      strings.Repeat("true; ", boundary.MaxLine/6+1) + "agentflow plugin add x",
		"forks":         strings.Repeat("export a=1; ", boundary.MaxLine/24) + strings.Repeat("bash -c x; ", boundary.MaxLine/22),
		"many commands": fill("agentflow ai status; ", ""),
	}
	run := func(t *testing.T, setup string) {
		for name, cmd := range lines {
			in, _ := json.Marshal(map[string]any{"cwd": "", "tool_input": map[string]string{"command": cmd}})
			start := time.Now()
			err := preBash(t.Context(), strings.NewReader(string(in)), io.Discard, false)
			if d := time.Since(start); d > 2*time.Second*raceSlowdown {
				t.Errorf("%s, %s: took %v", setup, name, d)
			}
			// Only the boundary follows folders, and it needs a session home.
			folders := name == "cd" || name == "git -C" || name == "cd $A" || name == "many folders"
			readable := name == "many commands" || name == "gh api" || name == "gh -R" || name == "forks"
			unreadable := !readable && (!folders || setup == "session home")
			if unreadable && exitCode(err) != 2 {
				t.Errorf("%s, %s: exit %d, want 2", setup, name, exitCode(err))
			}
		}
	}
	t.Run("session home", func(t *testing.T) {
		t.Chdir(home)
		run(t, "session home")
	})
	t.Run("no session home", func(t *testing.T) {
		t.Setenv("CLAUDE_PROJECT_DIR", "")
		t.Setenv(boundary.SessionEnv, "")
		t.Chdir(t.TempDir())
		run(t, "no session home")
	})
}
