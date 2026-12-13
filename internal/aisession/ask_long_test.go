package aisession_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
)

// A command far longer than any earlier limit (64 KiB of text and 20,000
// escape characters, each shown as an 8-byte mark) is shown whole in its
// ask: the tail after the padding is there, the person allows it, and it
// runs. The transcript's copy is shortened, with a cut mark.
func TestAskShowsAVeryLongCommandWhole(t *testing.T) {
	skipNotUnix(t)
	bin := script(t, "runit", `/bin/sh -c "$1"`+"\n")
	mark := filepath.Join(t.TempDir(), "tail-ran")
	line := ": " + strings.Repeat("a", 70<<10) + " " + strings.Repeat("\x1b", 20000) + "; touch " + mark
	r := newRig(t, aisessiontest.Script{Steps: []aisessiontest.Step{
		call(acp.MethodTerminalCreate, map[string]any{"sessionId": "$SESSION", "command": "runit", "args": []string{line}}),
		call(acp.MethodTerminalWaitForExit, map[string]any{"sessionId": "$SESSION", "terminalId": "$TERMINAL"}),
	}}, aisessiontest.Settings{}, bin)
	ctx := person(context.Background())
	s := r.start(t, ctx, "run it")
	a := r.waitAsk(t, s.ID)
	if !strings.HasSuffix(a.Line, "; touch "+mark+"'") || len(a.Line) < 70<<10+20000*8 || !a.CanAllow {
		_, _ = r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: a.ID, Decision: aisession.Deny})
		r.d.Wait(t, s.ID, 60*time.Second)
		t.Fatalf("the ask shows %d bytes ending %q, can_allow %v", len(a.Line), a.Line[max(0, len(a.Line)-80):], a.CanAllow)
	}
	if _, err := r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: a.ID, Decision: aisession.Allow, Fingerprint: a.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	r.d.Wait(t, s.ID, 60*time.Second)
	if _, err := os.Stat(mark); err != nil {
		t.Errorf("the allowed command did not run its tail: %v", err)
	}
	for _, it := range r.items(t, s.ID) {
		if (it.Kind == aisession.ItemAsk || it.Kind == aisession.ItemTerminal) && !strings.Contains(string(it.Data), "[cut: ") {
			t.Errorf("%s item without a cut mark: %d bytes", it.Kind, len(it.Data))
		}
	}
}

// A permission request lists every location, however many, and every path
// whole however long: none is left out of the ask, and Allow once works.
func TestAskListsEveryLongPath(t *testing.T) {
	skipNotUnix(t)
	var locs []map[string]any
	for i := range 40 {
		locs = append(locs, map[string]any{"path": "$CWD/f" + strconv.Itoa(i) + ".txt"})
	}
	long := "$CWD/" + strings.Repeat("\x1b", 800) + "/the-tail-name.txt"
	locs = append(locs, map[string]any{"path": long})
	r := newRig(t, aisessiontest.Script{Steps: []aisessiontest.Step{
		call(acp.MethodRequestPermission, map[string]any{"sessionId": "$SESSION",
			"toolCall": map[string]any{"toolCallId": "t1", "title": "Edit many", "kind": acp.ToolEdit, "status": acp.ToolPending, "locations": locs},
			"options":  []map[string]any{{"optionId": "allow-once", "name": "Allow once", "kind": acp.AllowOnce}, {"optionId": "reject-once", "name": "Reject", "kind": acp.RejectOnce}},
		}),
	}}, aisessiontest.Settings{})
	ctx := person(context.Background())
	s := r.start(t, ctx, "edit")
	a := r.waitAsk(t, s.ID)
	last := ""
	if len(a.Paths) > 0 {
		last = a.Paths[len(a.Paths)-1]
	}
	if len(a.Paths) != 41 || !strings.HasSuffix(last, "/the-tail-name.txt") || len(last) < 800*8 || !a.CanAllow {
		_, _ = r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: a.ID, Decision: aisession.Deny})
		r.d.Wait(t, s.ID, 60*time.Second)
		t.Fatalf("the ask lists %d paths, the last %d bytes ending %q", len(a.Paths), len(last), last[max(0, len(last)-40):])
	}
	if _, err := r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: a.ID, Decision: aisession.Allow, Fingerprint: a.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	r.d.Wait(t, s.ID, 60*time.Second)
	allowed := false
	for _, it := range r.items(t, s.ID) {
		if it.Kind == aisession.ItemAnswer {
			var v struct{ Decision string }
			_ = json.Unmarshal(it.Data, &v)
			allowed = v.Decision == string(aisession.Allow)
		}
	}
	if !allowed {
		t.Error("the allow was not recorded")
	}
}
