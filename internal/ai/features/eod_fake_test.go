package features_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
)

// Phase 11 B.15: an EOD draft against the fake agent returns one eod.post
// candidate and posts nothing.
func TestPhase11EODDraftAgainstTheFakeAgent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent is a /bin/sh wrapper")
	}
	bin, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	args := acptest.Install(t, bin, "fake-draft", acptest.Script{Session: acptest.Draft(), Log: filepath.Join(t.TempDir(), "fake.log")})
	home := aisessiontest.Home(t, aisessiontest.Settings{AgentStart: true,
		Features:  config.UserAIFeatures{EOD: config.UserAIFeature{Harness: "drafter"}},
		Overrides: map[string]harnessdef.Definition{"drafter": {Name: "Drafter", Command: "fake-draft", Args: args}}}, bin)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	aisessiontest.Ready(t, home, "drafter")
	wt, _ := aisessiontest.Worktree(t)
	t.Setenv("AGENTFLOW_HOME", home)
	git(t, wt, "config", "user.name", "Dev")
	git(t, wt, "config", "user.email", "dev@example.invalid")
	write(t, wt, ".agentflow/config.yml", "task_management:\n"+reportJira)
	git(t, wt, "add", ".agentflow/config.yml")
	git(t, wt, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "feat(PLAT-1): add the notes")
	transport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = transport })
	http.DefaultTransport = replyTransport{http.HandlerFunc(noRequests(t))}

	detach, d := aisessiontest.InProcessDetach(t)
	o := aisession.Options{Home: home, Version: "test", Detach: detach, FinishDraft: ai.Finish,
		WorktreeID: func(context.Context, string) (string, error) { return "wt-test", nil }}
	d.Use(aisession.NewManager(o))
	r := &rig{home: home, wt: wt, o: o, d: d}
	draft := r.draft(t, r.mustPrepare(t, ai.Request{Feature: ai.FeatureEOD}))
	if draft.State != ai.DraftReady || len(draft.Candidates) != 1 {
		t.Fatalf("draft %+v", draft)
	}
	if c := draft.Candidates[0]; c.Operation != "eod.post" || c.Tool != "agentflow_eod_post" {
		t.Errorf("candidate %+v", c)
	}
}
