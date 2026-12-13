package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command/ops"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/goldentest"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
)

// TestGoldenAIReview pins what ai review prints: the manifest of a dry
// run, an agent's --yes ignored with nothing on standard input (cancelled,
// nothing starts), a harness that is not listed, ai draft review refused,
// and an empty list.
func TestGoldenAIReview(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent is a /bin/sh wrapper")
	}
	goldentest.Isolate(t)
	bin, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	args := acptest.Install(t, bin, "fake-review", acptest.Script{Session: acptest.Review()})
	defs := map[string]harnessdef.Definition{"reviewer": {Name: "Reviewer", Command: "fake-review", Args: args}}
	home := aisessiontest.Home(t, aisessiontest.Settings{AgentStart: true,
		Autonomy:  config.Autonomy{Local: config.Confirm, Remote: config.Confirm},
		Features:  config.UserAIFeatures{Review: config.UserAIReview{Harnesses: []string{"reviewer"}}},
		Overrides: defs}, bin)
	aisessiontest.Ready(t, home, "reviewer")
	wt, primary := aisessiontest.Worktree(t)
	t.Chdir(wt)
	detach, d := aisessiontest.InProcessDetach(t)
	m := aisession.NewManager(aisession.Options{Home: home, Version: "test", Detach: detach, FinishDraft: ai.Finish})
	d.Use(m)
	old := ops.AIOptions
	ops.AIOptions = func(a *app.App) aisession.Options {
		o := ops.AISessionOptions(a)
		o.Detach = detach
		return o
	}
	t.Cleanup(func() { ops.AIOptions = old })
	if err := os.WriteFile(filepath.Join(wt, "notes.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", wt, "add", "notes.txt").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v %s", err, out)
	}
	g := newGoldenCLI(t)
	g.norm.Path("<primary>", primary).Path("<fake-agent>", bin).Path("<tmp>", os.TempDir())
	setTerminal := goldenPerson(t)
	setTerminal(false)

	t.Setenv("CLAUDECODE", "1")
	g.check("ai/review_dry_run_agent.txt", g.run("", "ai", "review", "--with", "reviewer", "--dry-run", "--json"))
	// --yes does not confirm an agent's review: it is asked, standard input
	// is empty, and nothing starts.
	ignored := g.run("", "ai", "review", "--with", "reviewer", "--yes", "--json")
	if list, _ := m.List(context.Background()); len(list) != 0 {
		t.Fatalf("an agent's --yes started %d sessions", len(list))
	}
	g.check("ai/review_agent_yes_ignored.txt", ignored)
	g.check("ai/review_harness_off.txt", g.run("", "ai", "review", "--with", "other", "--json"))
	g.check("ai/draft_review_usage.txt", g.run("", "ai", "draft", "review", "--json"))
	aisessiontest.Write(t, home, aisessiontest.Settings{AgentStart: true, Overrides: defs})
	g.check("ai/review_off.txt", g.run("", "ai", "review", "--with", "reviewer", "--json"))
	t.Setenv("CLAUDECODE", "")
	if list, _ := m.List(context.Background()); len(list) != 0 {
		t.Fatalf("%d sessions started", len(list))
	}
}
