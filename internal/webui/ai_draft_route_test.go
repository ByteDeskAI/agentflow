package webui_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/aiwork"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command/ops"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/harness"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
	"github.com/Helms-AI/agentflow/internal/webui"
)

// consoleRouted is the real Manager, optionally with one active ai run
// session in the worktree; its FollowUp records instead of queuing.
type consoleRouted struct {
	aisession.Manager
	active *aisession.Session
	mu     sync.Mutex
	turns  []aisession.FollowUp
}

func (m *consoleRouted) List(ctx context.Context) ([]aisession.Session, error) {
	all, err := m.Manager.List(ctx)
	if m.active != nil {
		all = append([]aisession.Session{*m.active}, all...)
	}
	return all, err
}

func (m *consoleRouted) FollowUp(_ context.Context, _ aisession.ID, _ string, f aisession.FollowUp) (aisession.FollowUp, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f.Turn = 2
	m.turns = append(m.turns, f)
	return f, nil
}

// TestConsoleRoutesWork: the console's Draft routes like a terminal. With
// an ai run session active in its worktree, the answer names that session
// and the allow-rules warning, and Send queues the draft on it; with none,
// it is a fresh draft session. Nothing new starts for routed work.
func TestConsoleRoutesWork(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent is a /bin/sh wrapper")
	}
	bin, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	args := acptest.Install(t, bin, "fake-draft", acptest.Script{Session: acptest.Draft()})
	features := config.UserAIFeatures{Commit: config.UserAIFeature{Harness: "drafter"}}
	home := aisessiontest.Home(t, aisessiontest.Settings{AgentStart: true, Features: features,
		Overrides: map[string]harnessdef.Definition{"drafter": {Name: "Drafter", Command: "fake-draft", Args: args}}}, bin)
	aisessiontest.Ready(t, home, "drafter")
	wt, _ := aisessiontest.Worktree(t)
	user := &config.User{}
	user.AI.Features = features
	webui.SetAIFeatureStateForTest(t, user, map[string]harness.PublishedState{"drafter": {State: harness.StateNative}})
	m := &consoleRouted{}
	oldManager := app.NewAIManager
	app.NewAIManager = func(o aisession.Options) aisession.Manager {
		m.Manager = aisession.NewManager(o)
		return m
	}
	t.Cleanup(func() { app.NewAIManager = oldManager })
	detach, _ := aisessiontest.InProcessDetach(t)
	oldOptions := ops.AIOptions
	ops.AIOptions = func(a *app.App) aisession.Options {
		o := ops.AISessionOptions(a)
		o.Detach = detach
		return o
	}
	t.Cleanup(func() { ops.AIOptions = oldOptions })
	stageFile(t, wt, "notes.txt", "notes\n")
	console := webui.NewAIConsoleForTest(wt)

	type answer struct {
		Confirm string        `json:"confirm"`
		Route   *aiwork.Route `json:"route"`
		Warning string        `json:"warning"`
	}
	request := func() answer {
		t.Helper()
		webui.ResetAIDraftRateForTest()
		rec := console.Post(t, "/api/ai/draft", `{"feature":"commit","input":{}}`, nil)
		var got answer
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Route == nil {
			t.Fatalf("draft: %d %s", rec.Code, rec.Body)
		}
		return got
	}
	if got := request(); got.Route.Target != aiwork.Draft || got.Warning != "" {
		t.Errorf("no active session: %+v", got)
	}
	m.active = &aisession.Session{ID: "ais_00000000000000000000000000000abc", Harness: "busy", State: aisession.StateRunning, Worktree: wt,
		StartedBy: aisession.Requester{Kind: aisession.RequesterPerson}}
	got := request()
	if got.Route.Target != aiwork.Session || got.Route.Session != m.active.ID || got.Warning != aiwork.PersonRulesWarning {
		t.Fatalf("active session: %+v", got)
	}
	webui.ResetAIDraftRateForTest()
	if rec := console.Post(t, "/api/ai/draft/confirm", `{"confirm":"`+got.Confirm+`"}`, nil); rec.Code != 202 {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	if len(m.turns) != 1 || !m.turns[0].Untrusted || m.turns[0].By.Surface != aisession.SurfaceConsole {
		t.Errorf("turns %+v", m.turns)
	}
	st, err := aisession.OpenStore(home)
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := st.List(); len(list) != 0 {
		t.Errorf("%d sessions started", len(list))
	}
}
