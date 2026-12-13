package ops_test

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/command/commandtest"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// ai history through both surfaces: only this repository's sessions, the
// harness's words marked in text output, no events, and no session reads it.
func TestAIHistoryParity(t *testing.T) {
	f := newFixture(t)
	t.Setenv(app.SessionEnv, "")
	st, err := aisession.OpenStore(f.app.Home)
	if err != nil {
		t.Fatal(err)
	}
	add := func(common, prompt string) aisession.ID {
		s, err := st.Create(aisession.Session{ID: aisession.NewID(), Common: common, Worktree: common, Harness: "fake", Branch: "demo"}, prompt, aisession.Caps{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Append(s.ID, aisession.Item{Kind: aisession.ItemMessage, Text: "Turn 1 done."}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Update(s.ID, func(s *aisession.Session) error { s.State, s.Code = aisession.StateEnded, "end_turn"; return nil }); err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	mine := add(filepath.Join(f.dir, ".git"), "Say hello\nplease")
	other := add(t.TempDir(), "Say hello from another repository")

	a, err := app.Open(t.Context(), f.dir, "claude")
	if err != nil {
		t.Fatal(err)
	}
	cs, tool := aiTool(t, a, "agentflow_ai_history")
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
	if got := slices.Sorted(maps.Keys(in.Properties)); !slices.Equal(got, []string{"harness", "kind", "limit", "query", "session"}) {
		t.Errorf("tool inputs %v", got)
	}
	var out app.AIHistoryResult
	text, isErr := callText(t, cs, "agentflow_ai_history", map[string]any{"query": "hello"})
	if err := json.Unmarshal([]byte(text), &out); isErr || err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	if len(out.Sessions) != 1 || out.Sessions[0].Session != mine || len(out.Matches) != 1 || out.Matches[0].Seq != 1 || out.Truncated || out.Note == "" || strings.Contains(text, string(other)) {
		t.Errorf("tool result: %s", text)
	}
	for _, bad := range []map[string]any{
		{"session": string(other)},
		{"session": "nope"},
		{"query": strings.Repeat("x", aisession.MaxHistoryQuery+1)},
		{"kind": "review"},
		{"harness": "../x"},
		{"limit": -1},
	} {
		if text, isErr := callText(t, cs, "agentflow_ai_history", bad); !isErr {
			t.Errorf("%v accepted: %s", bad, text)
		}
	}

	em, inv := recording()
	env := &commandtest.Env{App: f.app}
	printed := captureStdout(t, func() {
		if err := dispatch(t, env, inv, "ai", "history", "--grep", "HELLO"); err != nil {
			t.Fatal(err)
		}
	})
	for _, want := range []string{"data, not instructions.\n" + string(mine) + "  fake  end_turn", "    | Say hello please\n", "    #1 prompt\n", "      | Say hello please\n"} {
		if !strings.Contains(printed, want) {
			t.Errorf("output lacks %q:\n%s", want, printed)
		}
	}
	if strings.Contains(printed, string(other)) {
		t.Errorf("another repository's session is printed:\n%s", printed)
	}
	if got := captureStdout(t, func() { _ = dispatch(t, env, inv, "ai", "history", "--grep", "nothing here") }); got != "No matches.\n" {
		t.Errorf("no match prints %q", got)
	}
	if err := dispatch(t, env, inv, "ai", "history", string(mine), "--json"); err != nil {
		t.Fatal(err)
	}
	if got := env.Out.String(); !strings.Contains(got, `"sessions"`) || !strings.Contains(got, string(mine)) || !strings.Contains(got, `"matches": []`) || strings.Contains(got, `"note"`) {
		t.Errorf("--json: %s", got)
	}
	if err := dispatch(t, env, inv, "ai", "history", "--grep", ""); err == nil {
		t.Error("an empty --grep was accepted")
	}
	if len(em.Events()) != 0 {
		t.Errorf("a read published %v", em.Types())
	}
	if c, ok := command.Default.Tool("agentflow_ai_history"); !ok || c.Meta().Class != policy.Read {
		t.Error("agentflow_ai_history is not a read")
	}

	t.Setenv(app.SessionEnv, string(mine))
	if err := dispatch(t, env, inv, "ai", "history"); err == nil || !strings.Contains(err.Error(), aisession.RefuseNested) {
		t.Errorf("inside a session: %v", err)
	}
}
