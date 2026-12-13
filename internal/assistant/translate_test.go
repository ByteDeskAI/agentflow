package assistant_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/assistant"
)

func msg(s string) aisession.Item     { return aisession.Item{Kind: aisession.ItemMessage, Text: s} }
func thought(s string) aisession.Item { return aisession.Item{Kind: aisession.ItemThought, Text: s} }

func tool(id, title, kind, status string) aisession.Item {
	b, _ := json.Marshal(map[string]any{"id": id, "title": title, "kind": kind, "status": status})
	return aisession.Item{Kind: aisession.ItemTool, ToolCall: id, Data: b}
}

func shape(es []assistant.Event) string {
	var out []string
	for _, e := range es {
		out = append(out, e.Type)
	}
	return strings.Join(out, " ")
}

func TestTranslateShapes(t *testing.T) {
	plan, _ := json.Marshal(map[string]any{"entries": []map[string]string{{"content": "a", "priority": "high", "status": "pending"}}})
	for name, c := range map[string]struct {
		items []aisession.Item
		want  string
	}{
		"one message": {[]aisession.Item{msg("a"), msg("b")}, "TEXT_MESSAGE_START TEXT_MESSAGE_CONTENT TEXT_MESSAGE_CONTENT"},
		"kind change opens a new message": {[]aisession.Item{msg("a"), thought("b"), msg("c")},
			"TEXT_MESSAGE_START TEXT_MESSAGE_CONTENT TEXT_MESSAGE_END REASONING_MESSAGE_START REASONING_MESSAGE_CONTENT REASONING_MESSAGE_END TEXT_MESSAGE_START TEXT_MESSAGE_CONTENT"},
		"interleaved with a tool": {[]aisession.Item{thought("t"), msg("m"), tool("1", "Read", "read", "in_progress"), tool("1", "Read", "read", "completed"), msg("n")},
			"REASONING_MESSAGE_START REASONING_MESSAGE_CONTENT REASONING_MESSAGE_END TEXT_MESSAGE_START TEXT_MESSAGE_CONTENT TEXT_MESSAGE_END " +
				"TOOL_CALL_START TOOL_CALL_ARGS TOOL_CALL_END TOOL_CALL_RESULT TEXT_MESSAGE_START TEXT_MESSAGE_CONTENT"},
		"a tool update is not a new call": {[]aisession.Item{tool("1", "x", "edit", "pending"), tool("1", "x", "edit", "in_progress")}, "TOOL_CALL_START TOOL_CALL_ARGS TOOL_CALL_END"},
		"result once":                     {[]aisession.Item{tool("1", "x", "edit", "failed"), tool("1", "x", "edit", "failed")}, "TOOL_CALL_START TOOL_CALL_ARGS TOOL_CALL_END TOOL_CALL_RESULT"},
		"plan":                            {[]aisession.Item{{Kind: aisession.ItemPlan, Data: plan}}, "STATE_SNAPSHOT"},
		"limit is info":                   {[]aisession.Item{{Kind: aisession.ItemLimit, Text: "too long"}}, "CUSTOM"},
		"not shown": {[]aisession.Item{{Kind: aisession.ItemPrompt, Text: "p"}, {Kind: aisession.ItemUsage}, {Kind: aisession.ItemMode, Text: "m"},
			{Kind: aisession.ItemAsk}, {Kind: aisession.ItemUnknown, Text: "u"}, msg("")}, ""},
		"bad tool data": {[]aisession.Item{{Kind: aisession.ItemTool, ToolCall: "1", Data: json.RawMessage(`{`)}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := shape(assistant.NewTranslator("r").Feed(c.items)); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

func TestTranslateKeepsMessageIDsAndLargeChunks(t *testing.T) {
	big := strings.Repeat("x", 64<<10)
	tr := assistant.NewTranslator("run9")
	es := append(tr.Feed([]aisession.Item{msg(big), thought("t"), msg("m")}), tr.Finish()...)
	var ids []string
	var content int
	for _, e := range es {
		if e.Type == assistant.TextStart || e.Type == assistant.ReasoningStart {
			ids = append(ids, e.MessageID)
		}
		if e.Type == assistant.TextContent && len(e.Delta) == 64<<10 {
			content++
		}
		if e.MessageID == "" && strings.HasPrefix(e.Type, "TEXT_") {
			t.Errorf("%s without a messageId", e.Type)
		}
	}
	if strings.Join(ids, ",") != "run9-m1,run9-m2,run9-m3" || content != 1 {
		t.Errorf("ids %v, big chunks %d", ids, content)
	}
	if last := es[len(es)-1]; last.Type != assistant.TextEnd || last.MessageID != "run9-m3" {
		t.Errorf("Finish closes the open message: %+v", last)
	}
	if again := tr.Finish(); len(again) != 0 {
		t.Errorf("a second Finish sent %v", again)
	}
	// Every frame is valid JSON.
	for _, e := range es {
		var m map[string]any
		if err := json.Unmarshal(e.JSON(), &m); err != nil || m["type"] != e.Type {
			t.Errorf("frame %v: %v", e.Type, err)
		}
	}
}

func TestToolResultCarriesStatusAndDiffs(t *testing.T) {
	b, _ := json.Marshal(map[string]any{"id": "e", "title": "Edit", "kind": "edit", "status": "completed",
		"diffs": []map[string]any{{"path": "a.txt", "new_text": "hi"}}})
	es := assistant.NewTranslator("r").Feed([]aisession.Item{{Kind: aisession.ItemTool, ToolCall: "e", Data: b}})
	res := es[len(es)-1]
	if res.Type != assistant.ToolResult || res.ToolCallID != "e" || !strings.Contains(res.Content, `"path":"a.txt"`) || !strings.Contains(res.Content, `"status":"completed"`) {
		t.Errorf("result %+v", res)
	}
}

func TestAskOptions(t *testing.T) {
	rec := aisession.AskRecord{ID: "ask_0123456789abcdef", Fingerprint: strings.Repeat("a", 64), Title: "Write a.txt", Options: []acp.PermissionOption{
		{OptionID: "y", Name: "Yes", Kind: acp.AllowOnce}, {OptionID: "ya", Name: "Always", Kind: acp.AllowAlways},
		{OptionID: "n", Name: "No", Kind: acp.RejectOnce}, {OptionID: "na", Name: "Never", Kind: acp.RejectAlways}, {OptionID: "", Name: "x", Kind: acp.AllowOnce},
	}}
	a := assistant.NewAsk(rec)
	if len(a.Options) != 3 {
		t.Fatalf("options %+v", a.Options)
	}
	for opt, want := range map[string]string{"y": "allow", "n": "reject", "na": "reject"} {
		if d, ok := a.Decide(opt); !ok || d != want {
			t.Errorf("Decide(%s) = %q %v", opt, d, ok)
		}
	}
	for _, opt := range []string{"ya", "", "allow", "other"} {
		if _, ok := a.Decide(opt); ok {
			t.Errorf("Decide(%q) accepted an option that was not offered", opt)
		}
	}
	raw, _ := json.Marshal(a.Event().Value)
	if strings.Contains(string(raw), "aaaa") || !strings.Contains(string(raw), `"askId":"ask_0123456789abcdef"`) {
		t.Errorf("the event shows %s", raw)
	}
	// A request with no options of its own (a write, a command) gets two.
	b := assistant.NewAsk(aisession.AskRecord{ID: "ask_0123456789abcdef", Kind: aisession.KindWrite, Paths: []string{"src/a.go"}})
	if d, ok := b.Decide("allow"); !ok || d != "allow" || len(b.Options) != 2 || !strings.Contains(b.Title, "src/a.go") {
		t.Errorf("synthetic %+v", b)
	}
	// The ask closes the open message first.
	tr := assistant.NewTranslator("r")
	tr.Feed([]aisession.Item{msg("a")})
	if got := shape(tr.Ask(a)); got != "TEXT_MESSAGE_END CUSTOM" {
		t.Errorf("ask events %s", got)
	}
}

func TestFailedKeepsTheFixApart(t *testing.T) {
	e := assistant.Failed("not_ready", "The harness is not ready.", "Run agentflow ai harnesses.")
	if e.Type != assistant.RunError || e.Code != "not_ready" || e.Message != "The harness is not ready." || e.Metadata["fix"] != "Run agentflow ai harnesses." {
		t.Errorf("%+v", e)
	}
	if got := string(assistant.Failed("error", "m", "").JSON()); got != `{"type":"RUN_ERROR","message":"m","code":"error"}` {
		t.Errorf("a failure with no fix is %s", got)
	}
}
