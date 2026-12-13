package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command/ops"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/goldentest"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
)

// TestGoldenAICompare pins what ai compare prints: an agent's confirmation
// summary, declined (nothing is created), the empty status, and ai compare
// test refused for an agent.
func TestGoldenAICompare(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent is a /bin/sh script")
	}
	goldentest.Isolate(t)
	gitDir := gitCopy(t)
	agent := aisessiontest.Install(t, "fake-agent", aisessiontest.Script{Steps: []aisessiontest.Step{{Update: aisessiontest.Message("hi")}}})
	home := aisessiontest.Home(t, aisessiontest.Settings{
		AgentStart: true,
		Overrides: map[string]harnessdef.Definition{
			"demo":  {Name: "Demo", Command: "fake-agent"},
			"demo2": {Name: "Demo 2", Command: "fake-agent"},
		},
		Autonomy: config.Autonomy{Local: config.Confirm, Remote: config.Confirm},
	}, agent.Dir, gitDir)
	aisessiontest.Ready(t, home, "demo")
	aisessiontest.Ready(t, home, "demo2")
	wt, primary := aisessiontest.Worktree(t)
	t.Chdir(wt)
	detach, d := aisessiontest.InProcessDetach(t)
	d.Use(aisession.NewManager(aisession.Options{Home: home, Version: "test", Detach: detach}))
	old := ops.AIOptions
	ops.AIOptions = func(a *app.App) aisession.Options {
		o := ops.AISessionOptions(a)
		o.Detach = detach
		return o
	}
	t.Cleanup(func() { ops.AIOptions = old })
	g := newGoldenCLI(t)
	g.norm.Path("<git-dir>", gitDir).Path("<git-dir>", resolvedPath(gitDir)).Path("<primary>", primary).Path("<fake-agent>", agent.Dir).Path("<tmp>", os.TempDir())
	g.norm.ElideArray("env_names")
	setTerminal := goldenPerson(t)
	setTerminal(false)

	t.Setenv("CLAUDECODE", "1")
	g.check("ai/compare_agent_declined.txt", g.run("n\n", "ai", "compare", "--harness", "demo", "--harness", "demo2", "--yes", "say hi"))
	if _, err := os.Stat(filepath.Join(home, "ai", "compares")); !os.IsNotExist(err) {
		t.Fatalf("a declined compare wrote a record: %v", err)
	}
	g.check("ai/compare_status_empty.txt", g.run("", "ai", "compare", "status"))
	g.check("ai/compare_test_refused_agent.txt", g.run("y\n", "ai", "compare", "test", "aic_0123456789abcdef", "--yes"))
	if list, _ := aisession.OpenStore(home); list != nil {
		if ss, _ := list.List(); len(ss) != 0 {
			t.Fatalf("sessions started: %v", ss)
		}
	}
}

// gitCopy is a temporary folder holding a copy of git: in a test binary the
// safe git's session PATH accepts a program only when its resolved target
// is in the temporary directory, so a link to the system git is not enough.
func gitCopy(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	if out, err := exec.Command("git", "--exec-path").Output(); err == nil {
		if core := filepath.Join(strings.TrimSpace(string(out)), "git"); fileOK(core) {
			p = core // not a launcher shim such as macOS's /usr/bin/git
		}
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(real)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), b, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func fileOK(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func resolvedPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}
