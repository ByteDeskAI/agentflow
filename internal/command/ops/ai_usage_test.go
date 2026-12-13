package ops_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/command/commandtest"
	"github.com/Helms-AI/agentflow/internal/command/ops"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// ai usage through both surfaces: only this repository's sessions, the
// labels printed, no events, and no session reads it.
func TestAIUsageParity(t *testing.T) {
	f := newFixture(t)
	t.Setenv(app.SessionEnv, "")
	add := func(common, code string, cost float64) {
		end := time.Now().Add(-time.Hour)
		s := aisession.Session{ID: aisession.NewID(), State: aisession.StateEnded, Code: code, Common: common, Harness: "fake", HarnessName: "Fake",
			CreatedAt: end.Add(-90 * time.Second), EndedAt: &end}
		if cost > 0 {
			s.Usage = &aisession.Usage{CostAmount: cost, CostCurrency: "USD"}
		}
		if err := aisession.RecordUsage(f.app.Home, s); err != nil {
			t.Fatal(err)
		}
	}
	mine := filepath.Join(f.dir, ".git")
	add(mine, aisession.CodeEndTurn, 0.1)
	add(mine, aisession.CodeExited, 0.2)
	add(t.TempDir(), aisession.CodeEndTurn, 5)

	a, err := app.Open(t.Context(), f.dir, "claude")
	if err != nil {
		t.Fatal(err)
	}
	cs, tool := aiTool(t, a, "agentflow_ai_usage")
	if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
		t.Error("the tool is not marked read-only")
	}
	schema, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var in struct {
		Properties map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(schema, &in); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(in.Properties)); !slices.Equal(got, []string{"by", "days"}) {
		t.Errorf("tool inputs %v", got)
	}
	var out app.AIUsageResult
	text, isErr := callText(t, cs, "agentflow_ai_usage", map[string]any{})
	if err := json.Unmarshal([]byte(text), &out); isErr || err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	if out.Sessions != 2 || len(out.Rows) != 1 || out.Rows[0].Feature != "run" || out.Rows[0].Harness != "fake" || out.Rows[0].Failed != 1 ||
		len(out.Rows[0].Cost) != 1 || out.Rows[0].Cost[0].Sessions != 2 || !strings.Contains(out.Note, "may count resumed sessions twice") || out.Since.IsZero() {
		t.Errorf("tool result: %s", text)
	}
	for _, bad := range []map[string]any{{"by": "repo"}, {"days": -1}, {"days": app.MaxAIUsageDays + 1}} {
		if text, isErr := callText(t, cs, "agentflow_ai_usage", bad); !isErr {
			t.Errorf("%v accepted: %s", bad, text)
		}
	}

	em, inv := recording()
	env := &commandtest.Env{App: f.app}
	printed := captureStdout(t, func() {
		if err := dispatch(t, env, inv, "ai", "usage"); err != nil {
			t.Fatal(err)
		}
	})
	for _, want := range []string{"sessions ended: 2\n", "run  fake  sessions 2, failed 1, ran 3m0s, cost as reported: 0.3 USD from 2 of 2\n", "as reported, may count resumed sessions twice", aisession.UsageFailedRule} {
		if !strings.Contains(printed, want) {
			t.Errorf("output lacks %q:\n%s", want, printed)
		}
	}
	if got := captureStdout(t, func() { _ = dispatch(t, env, inv, "ai", "usage", "--by", "harness", "--days", "7") }); !strings.Contains(got, "\nfake  sessions 2,") {
		t.Errorf("--by harness: %s", got)
	}
	if err := dispatch(t, env, inv, "ai", "usage", "--json"); err != nil {
		t.Fatal(err)
	}
	if got := env.Out.String(); !strings.Contains(got, `"rows"`) || !strings.Contains(got, `"sessions": 2`) {
		t.Errorf("--json: %s", got)
	}
	if len(em.Events()) != 0 {
		t.Errorf("a read published %v", em.Types())
	}
	if c, ok := command.Default.Tool("agentflow_ai_usage"); !ok || c.Meta().Class != policy.Read {
		t.Error("agentflow_ai_usage is not a read")
	}

	t.Setenv(app.SessionEnv, string(aisession.NewID()))
	if err := dispatch(t, env, inv, "ai", "usage"); err == nil || !strings.Contains(err.Error(), aisession.RefuseNested) {
		t.Errorf("inside a session: %v", err)
	}
}

// ai run's and ai resume's applied events link their session, and ai draft
// and ai review link the session of each result that has one.
func TestAIOperationsLinkTheirSession(t *testing.T) {
	f := newFixture(t)
	resetFake(t)
	if err := os.WriteFile(filepath.Join(f.app.Home, "config.yml"), []byte("autonomy: {local: auto, remote: auto}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := &commandtest.Env{App: f.app, Answer: true}
	want := []bus.OpLink{{Kind: "ai_session", ID: string(testSession)}}
	for _, args := range [][]string{
		{"ai", "run", "--harness", "fake", "--yes", "say hi"},
		{"ai", "resume", string(testSession), "--detach", "--yes", "Continue"},
	} {
		em, inv := recording()
		if err := dispatch(t, env, inv, args...); err != nil {
			t.Fatal(err)
		}
		var links []bus.OpLink
		for _, e := range em.Events() {
			if e.Type != bus.TypeOpApplied {
				continue
			}
			var p bus.OpPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatal(err)
			}
			links = p.Links
		}
		if !slices.Equal(links, want) {
			t.Errorf("ai %s links %+v", args[1], links)
		}
	}

	for name, out := range map[string]any{
		"running": ops.AIDraftRunning{Session: testSession},
		"queued":  ops.AIDraftQueued{Session: testSession},
		"result":  ops.AIDraftResult{Draft: ai.Draft{Session: testSession}},
		"draft":   ai.Draft{Session: testSession},
	} {
		if got := ops.AIDraftLinks(out); !slices.Equal(got, want) {
			t.Errorf("ai draft, %s: %+v", name, got)
		}
		if got := ops.AIReviewLinks(out); !slices.Equal(got, want) {
			t.Errorf("ai review, %s: %+v", name, got)
		}
	}
	for _, none := range []any{ai.Manifest{}, ai.Draft{}, nil} {
		if got := ops.AIDraftLinks(none); got != nil {
			t.Errorf("%T links %+v", none, got)
		}
	}
}
