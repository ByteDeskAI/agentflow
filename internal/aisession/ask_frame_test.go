package aisession_test

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
)

// The one limit left on a request is the transport's: an ACP frame holds
// at most 8 MiB (acp.SessionLimits.MaxFrame; a larger frame ends the
// connection, see internal/jsonrpc). A large request is asked with every path
// whole, and Allow once works. With AGENTFLOW_SOAK=1 it is near that limit:
// 1,000 paths of 7 KiB each. The everyday run uses 100, because under -race
// on a loaded CI runner the full size takes longer than waitAsk waits.
func TestAskNearTheFrameLimitIsWhole(t *testing.T) {
	skipNotUnix(t)
	if testing.Short() {
		t.Skip("a large request")
	}
	n := 100
	if os.Getenv("AGENTFLOW_SOAK") == "1" {
		n = 1000
	}
	var locs []map[string]any
	for i := range n {
		locs = append(locs, map[string]any{"path": "$CWD/" + strings.Repeat("d", 7<<10) + "/f" + strconv.Itoa(i)})
	}
	r := newRig(t, aisessiontest.Script{Steps: []aisessiontest.Step{
		call(acp.MethodRequestPermission, map[string]any{"sessionId": "$SESSION",
			"toolCall": map[string]any{"toolCallId": "t1", "title": "Edit", "kind": acp.ToolEdit, "status": acp.ToolPending, "locations": locs},
			"options":  []map[string]any{{"optionId": "allow-once", "name": "Allow once", "kind": acp.AllowOnce}, {"optionId": "reject-once", "name": "Reject", "kind": acp.RejectOnce}},
		}),
	}}, aisessiontest.Settings{})
	ctx := person(context.Background())
	s := r.start(t, ctx, "edit")
	a := r.waitAsk(t, s.ID)
	if len(a.Paths) != n || !strings.HasSuffix(a.Paths[n-1], "/f"+strconv.Itoa(n-1)) || !a.CanAllow {
		_, _ = r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: a.ID, Decision: aisession.Deny})
		r.d.Wait(t, s.ID, 60*time.Second)
		t.Fatalf("the ask lists %d paths", len(a.Paths))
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

// A description near the frame limit is kept whole too: each DEL, one byte
// in the frame, is an 8-byte mark in the ask file, which still reads back
// (maxAskFile), and Allow once works. The transcript keeps 512 bytes of
// it. With AGENTFLOW_SOAK=1 the description is 7 MiB; the everyday run
// uses 256 KiB.
func TestAskWithADescriptionNearTheFrameLimitIsWhole(t *testing.T) {
	skipNotUnix(t)
	if testing.Short() {
		t.Skip("a large request")
	}
	n := 256 << 10
	if os.Getenv("AGENTFLOW_SOAK") == "1" {
		n = 7 << 20
	}
	title := strings.Repeat("\x7f", n) + "TITLE-TAIL"
	r := newRig(t, aisessiontest.Script{Steps: []aisessiontest.Step{
		call(acp.MethodRequestPermission, map[string]any{"sessionId": "$SESSION",
			"toolCall": map[string]any{"toolCallId": "t1", "title": title, "kind": acp.ToolExecute, "status": acp.ToolPending},
			"options":  []map[string]any{{"optionId": "allow-once", "name": "Allow once", "kind": acp.AllowOnce}, {"optionId": "reject-once", "name": "Reject", "kind": acp.RejectOnce}},
		}),
	}}, aisessiontest.Settings{})
	ctx := person(context.Background())
	s := r.start(t, ctx, "ask")
	a := r.waitAsk(t, s.ID)
	if len(a.Title) != 8*n+len("TITLE-TAIL") || !strings.HasSuffix(a.Title, "<U+007F>TITLE-TAIL") || !a.CanAllow {
		_, _ = r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: a.ID, Decision: aisession.Deny})
		r.d.Wait(t, s.ID, 60*time.Second)
		t.Fatalf("the ask's description is %d bytes, can_allow %v", len(a.Title), a.CanAllow)
	}
	if _, err := r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: a.ID, Decision: aisession.Allow, Fingerprint: a.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	r.d.Wait(t, s.ID, 60*time.Second)
	allowed := false
	for _, it := range r.items(t, s.ID) {
		switch it.Kind {
		case aisession.ItemAnswer:
			var v struct{ Decision string }
			_ = json.Unmarshal(it.Data, &v)
			allowed = v.Decision == string(aisession.Allow)
		case aisession.ItemAsk:
			if len(it.Data) > 4096 {
				t.Errorf("the transcript's ask is %d bytes", len(it.Data))
			}
		}
	}
	if !allowed {
		t.Error("the allow was not recorded")
	}
}
