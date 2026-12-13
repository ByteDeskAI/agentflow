package webui

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/bus"
)

// recordUsage writes the ledger line of a session of the repository at
// common that ended ago before now.
func recordUsage(t *testing.T, home, common string, id aisession.ID, code string, ago time.Duration, cost float64) {
	t.Helper()
	end := time.Now().Add(-ago)
	s := aisession.Session{ID: id, State: aisession.StateEnded, Code: code, Common: common, Harness: "demo", HarnessName: "Demo",
		CreatedAt: end.Add(-2 * time.Second), EndedAt: &end, Usage: &aisession.Usage{Used: 5, Size: 10}}
	if cost >= 0 {
		s.Usage.CostAmount, s.Usage.CostCurrency = cost, "USD"
	}
	if err := aisession.RecordUsage(home, s); err != nil {
		t.Fatal(err)
	}
}

// An ai.run operation shows its session's usage after ai.session.ended
// (ADR "Phase 10B usage"), and never another repository's.
func TestTimelineUsage(t *testing.T) {
	c := newLiveConsole(t)
	st, err := aisession.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	setAI(AIOptions{Store: st})
	t.Cleanup(func() { setAI(AIOptions{}) })
	home := aisession.StoreHome(st)
	mine, theirs := aisession.NewID(), aisession.NewID()
	recordUsage(t, home, t.TempDir(), theirs, aisession.CodeEndTurn, 0, 9)

	stream, _ := c.open(t, "?topic="+url.QueryEscape("*/*/op.**")+"&topic="+url.QueryEscape("*/*/ai.session.**"))
	stream.expect(t, FrameSnapshot)
	applied := func(op string, session aisession.ID) TimelineState {
		t.Helper()
		c.publish(t, bus.Event{Type: bus.TypeOpApplied, Source: "cli", Repo: c.ev.id, Worktree: c.worktree, CorrelationID: op,
			Payload: payload(t, bus.OpPayload{Operation: "ai.run", Client: "cli", Links: []bus.OpLink{{Kind: bus.OpLinkSession, ID: string(session)}}})})
		got, _ := nextState[TimelineState](t, stream, ProjectionTimeline, "")
		return got
	}
	applied(opA, mine)
	for _, op := range applied(opB, theirs).Operations {
		if op.Usage != nil {
			t.Fatalf("usage of a running or another repository's session: %+v", op.Usage)
		}
	}

	recordUsage(t, home, c.ev.common, mine, aisession.CodeEndTurn, 0, 0)
	c.publish(t, bus.Event{Type: bus.TypeAISessionEnded, Source: "ai-host", Repo: c.ev.id, Worktree: c.worktree,
		Payload: payload(t, map[string]string{"session": string(mine)})})
	got, d := nextState[TimelineState](t, stream, ProjectionTimeline, "")
	if d.Event.Type != bus.TypeAISessionEnded || len(got.Operations) != 2 {
		t.Fatalf("after %s: %+v", d.Event.Type, got)
	}
	want := TimelineUsage{Session: string(mine), Harness: "demo", Code: aisession.CodeEndTurn, DurationMS: 2000,
		ContextUsed: 5, ContextSize: 10, CostReported: true, CostAmount: 0, CostCurrency: "USD"}
	for _, op := range got.Operations {
		switch {
		case op.ID == opA && (op.Usage == nil || *op.Usage != want):
			t.Errorf("ai.run usage %+v, want %+v", op.Usage, want)
		case op.ID == opB && op.Usage != nil:
			t.Errorf("another repository's usage is shown: %+v", op.Usage)
		}
	}
	// A reported cost of 0 is sent, so the console does not read none.
	if raw, _ := json.Marshal(want); !json.Valid(raw) || !strings.Contains(string(raw), `"cost_amount":0,`) {
		t.Errorf("wire %s", raw)
	}
}

// The ai state totals this repository's last 30 days by feature and
// harness.
func TestAIStateUsage(t *testing.T) {
	st, err := aisession.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, here := aisession.StoreHome(st), t.TempDir()
	recordUsage(t, home, here, aisession.NewID(), aisession.CodeEndTurn, 40*24*time.Hour, 5)
	recordUsage(t, home, here, aisession.NewID(), aisession.CodeEndTurn, time.Hour, 1)
	recordUsage(t, home, here, aisession.NewID(), aisession.CodeExited, time.Minute, -1)
	recordUsage(t, home, t.TempDir(), aisession.NewID(), aisession.CodeEndTurn, time.Minute, 7)

	p := &aiProjection{repo: &repoEvents{id: "home", common: here}, runtime: func() AIOptions { return AIOptions{Store: st} }}
	raw, err := p.State(context.Background(), ProjectionKey{Repo: "home"})
	if err != nil {
		t.Fatal(err)
	}
	var got AIState
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	u := got.Usage
	if u.Sessions != 2 || len(u.Rows) != 1 || time.Since(u.Since) < 29*24*time.Hour || time.Since(u.Since) > 31*24*time.Hour {
		t.Fatalf("usage %+v", u)
	}
	row := u.Rows[0]
	if row.Feature != "run" || row.Harness != "demo" || row.HarnessName != "Demo" || row.Sessions != 2 || row.Failed != 1 ||
		row.DurationMS != 4000 || len(row.Cost) != 1 || row.Cost[0] != (AICost{Currency: "USD", Amount: 1, Sessions: 1}) {
		t.Errorf("row %+v", row)
	}
}
