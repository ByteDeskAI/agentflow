package aisession_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
)

// A permission request's description (the tool call's title) and its
// option names can be all a person reads of what the harness's own tool
// does, so the ask keeps them whole: nothing cut, removed, redacted or
// folded, every hidden character marked. The transcript keeps its
// shortened, sanitized copy as before.
func TestAskShowsTheDescriptionAndOptionNamesWhole(t *testing.T) {
	skipNotUnix(t)
	token := "ghp_" + strings.Repeat("A", 36)
	title := strings.Repeat("a", 600) + "\nTITLE\u200bTAIL " + token
	option := strings.Repeat("b", 200) + "\nOPTION\u200bTAIL"
	r := newRig(t, aisessiontest.Script{Steps: []aisessiontest.Step{
		call(acp.MethodRequestPermission, map[string]any{"sessionId": "$SESSION",
			"toolCall": map[string]any{"toolCallId": "t1", "title": title, "kind": acp.ToolExecute, "status": acp.ToolPending},
			"options":  []map[string]any{{"optionId": "allow-once", "name": option, "kind": acp.AllowOnce}, {"optionId": "reject-once", "name": "Reject", "kind": acp.RejectOnce}},
		}),
	}}, aisessiontest.Settings{})
	ctx := person(context.Background())
	s := r.start(t, ctx, "ask")
	a := r.waitAsk(t, s.ID)
	_, _ = r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: a.ID, Decision: aisession.Deny})
	r.d.Wait(t, s.ID, 60*time.Second)

	if want := strings.Repeat("a", 600) + "<U+000A>TITLE<U+200B>TAIL " + token; a.Title != want {
		t.Errorf("the ask's description is %d bytes ending %q, want %d bytes ending %q",
			len(a.Title), a.Title[max(0, len(a.Title)-60):], len(want), want[len(want)-60:])
	}
	if len(a.Options) != 2 || a.Options[0].Name != strings.Repeat("b", 200)+"<U+000A>OPTION<U+200B>TAIL" {
		t.Errorf("the ask's options are %+v", a.Options)
	}
	for _, it := range r.items(t, s.ID) {
		if it.Kind != aisession.ItemAsk {
			continue
		}
		d := string(it.Data)
		if strings.Contains(d, token) || strings.Contains(d, "TITLE") || strings.Contains(d, "OPTION") || strings.Contains(d, `\n`) {
			t.Errorf("the transcript's ask holds more than its shortened, sanitized copy: %s", d[max(0, len(d)-400):])
		}
	}
}
