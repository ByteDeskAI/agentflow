package webui_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/harness"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
	"github.com/Helms-AI/agentflow/internal/webui"
)

// The console's draft request for a console serving the primary checkout
// is refused primary_checkout (owner answer 9), with the feature on or off,
// and nothing starts. The request body cannot name another directory.
func TestDraftConsoleRefusesPrimaryCheckout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent is a /bin/sh wrapper")
	}
	for _, on := range []bool{true, false} {
		t.Run(map[bool]string{true: "feature on", false: "feature off"}[on], func(t *testing.T) {
			bin, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			args := acptest.Install(t, bin, "fake-draft", acptest.Script{Session: acptest.Draft()})
			var features config.UserAIFeatures
			if on {
				features.Commit = config.UserAIFeature{Harness: "drafter"}
			}
			home := aisessiontest.Home(t, aisessiontest.Settings{AgentStart: true, Features: features,
				Overrides: map[string]harnessdef.Definition{"drafter": {Name: "Drafter", Command: "fake-draft", Args: args}}}, bin)
			aisessiontest.Ready(t, home, "drafter")
			wt, primary := aisessiontest.Worktree(t)
			user := &config.User{}
			user.AI.Features = features
			webui.SetAIFeatureStateForTest(t, user, map[string]harness.PublishedState{"drafter": {State: harness.StateNative}})
			stageFile(t, primary, "notes.txt", "on main\n")
			for _, dir := range []string{primary, filepath.Join(primary, "sub")} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				console := webui.NewAIConsoleForTest(dir)
				webui.ResetAIDraftRateForTest()
				rec := console.Post(t, "/api/ai/draft", `{"feature":"commit","input":{}}`, nil)
				var got struct{ Code, Fix string }
				if rec.Code != 409 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Code != aisession.RefusePrimaryCheckout ||
					!strings.Contains(got.Fix, "agentflow start <task> --worktree") {
					t.Errorf("%s: %d %s", dir, rec.Code, rec.Body)
				}
				// The body names no directory: one that does is refused as before.
				body := `{"feature":"commit","input":{"dir":"` + wt + `"}}`
				if rec := console.Post(t, "/api/ai/draft", body, nil); rec.Code != 400 {
					t.Errorf("a body naming the worktree: %d %s", rec.Code, rec.Body)
				}
			}
			st, err := aisession.OpenStore(home)
			if err != nil {
				t.Fatal(err)
			}
			if list, _ := st.List(); len(list) != 0 {
				t.Errorf("%d sessions started", len(list))
			}
		})
	}
}
