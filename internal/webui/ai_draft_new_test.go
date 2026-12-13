package webui_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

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

// TestConsoleNewRouteCarriesStart: the console's confirmation of ci work
// routed to a new session carries the session's plan as start, with the
// confirm ceiling, every time; nothing starts before the person confirms,
// and the confirmation starts the session at that ceiling.
func TestConsoleNewRouteCarriesStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent is a /bin/sh wrapper")
	}
	// The gate's prompt owner as on a runner: no agent session in the
	// environment, so each request the console handles owns its own.
	for _, name := range []string{"CLAUDE_CODE_SESSION_ID", "CODEX_THREAD_ID", "CLAUDECODE"} {
		t.Setenv(name, "")
	}
	bin, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	args := acptest.Install(t, bin, "fake-draft", acptest.Script{Session: acptest.Draft()})
	features := config.UserAIFeatures{CI: config.UserAICI{UserAIFeature: config.UserAIFeature{Harness: "drafter"}}}
	home := aisessiontest.Home(t, aisessiontest.Settings{AgentStart: true, Features: features,
		Overrides: map[string]harnessdef.Definition{"drafter": {Name: "Drafter", Command: "fake-draft", Args: args}}}, bin)
	aisessiontest.Ready(t, home, "drafter")
	wt, _ := aisessiontest.Worktree(t)
	user := &config.User{}
	user.AI.Features = features
	webui.SetAIFeatureStateForTest(t, user, map[string]harness.PublishedState{"drafter": {State: harness.StateNative}})
	oldManager := app.NewAIManager
	app.NewAIManager = aisession.NewManager
	t.Cleanup(func() { app.NewAIManager = oldManager })
	detach, d := aisessiontest.InProcessDetach(t)
	oldOptions := ops.AIOptions
	ops.AIOptions = func(a *app.App) aisession.Options {
		o := ops.AISessionOptions(a)
		o.Detach = detach
		return o
	}
	t.Cleanup(func() { ops.AIOptions = oldOptions })
	a, err := app.Open(t.Context(), wt, "cli")
	if err != nil {
		t.Fatal(err)
	}
	d.Use(aisession.NewManager(ops.AIOptions(a)))

	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", wt}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("remote", "add", "origin", "https://github.com/o/r.git")
	head := git("rev-parse", "HEAD")
	git("update-ref", "refs/remotes/origin/"+git("symbolic-ref", "--short", "HEAD"), "HEAD")
	t.Setenv("GH_TOKEN", "fixture-token")
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	// Each request reads a new check summary, so each is its own
	// confirmation: an identical request while the first one's prompt is
	// open is awaiting_approval, for every console draft.
	run := 0 // the check's run: set per request, read again by its confirmation
	http.DefaultTransport = transportFunc(func(req *http.Request) (*http.Response, error) {
		status, body := http.StatusOK, "[]"
		switch req.URL.Path {
		case "/repos/o/r/commits/" + head + "/check-runs":
			body = fmt.Sprintf(`{"total_count":1,"check_runs":[{"id":77,"name":"test","head_sha":%q,"conclusion":"failure","app":{"slug":"github-actions"},"check_suite":{"id":9},"output":{"title":"1 failed","summary":"TestQuota failed on run %d"}}]}`, head, run)
		case "/repos/o/r/check-runs/77/annotations":
		default:
			status, body = http.StatusNotFound, "{}"
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: req}, nil
	})

	console := webui.NewAIConsoleForTest(wt)
	confirm := ""
	for i := range 2 {
		run = i
		webui.ResetAIDraftRateForTest()
		rec := console.Post(t, "/api/ai/draft", `{"feature":"ci","input":{}}`, nil)
		var got struct {
			Confirm string          `json:"confirm"`
			Route   *aiwork.Route   `json:"route"`
			Start   *aisession.Plan `json:"start"`
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Route == nil || got.Confirm == "" {
			t.Fatalf("request %d: %d %s", i, rec.Code, rec.Body)
		}
		if got.Route.Target != aiwork.New || got.Start == nil || got.Start.Ceiling != aisession.CeilingConfirm || got.Start.Harness != "drafter" ||
			got.Start.StartedBy.Surface != aisession.SurfaceConsole {
			t.Fatalf("request %d: route %+v, start %+v", i, got.Route, got.Start)
		}
		confirm = got.Confirm
	}
	st, err := aisession.OpenStore(home)
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := st.List(); len(list) != 0 {
		t.Fatalf("%d sessions started before a confirmation", len(list))
	}
	webui.ResetAIDraftRateForTest()
	if rec := console.Post(t, "/api/ai/draft/confirm", `{"confirm":"`+confirm+`"}`, nil); rec.Code != 202 {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	list, _ := st.List()
	if len(list) != 1 || list[0].Kind != "" || list[0].Feature != "ci" || list[0].Ceiling != aisession.CeilingConfirm ||
		list[0].StartedBy.Surface != aisession.SurfaceConsole {
		t.Fatalf("sessions after the confirmation %+v", list)
	}
	d.Wait(t, list[0].ID, 60*time.Second)
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
