package assistant_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/assistant"
)

func TestThreadForIsStableAndValid(t *testing.T) {
	a := assistant.ThreadFor("/repo/main")
	if a != assistant.ThreadFor("/repo/main") || a == assistant.ThreadFor("/repo/other") {
		t.Errorf("thread ids %q %q", a, assistant.ThreadFor("/repo/other"))
	}
	if !assistant.ValidThread(a) || strings.Contains(a, "repo") {
		t.Errorf("%q is not a plain thread id", a)
	}
	for _, bad := range []string{"", "short", "../../etc/passwd", "a b c d e f g h", strings.Repeat("a", 65)} {
		if assistant.ValidThread(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestOneTurnAtATime(t *testing.T) {
	c := assistant.NewChat("chat_0123456789")
	n, err := c.BeginTurn()
	if err != nil || n != 1 {
		t.Fatalf("first turn: %d %v", n, err)
	}
	if _, err := c.BeginTurn(); !errors.Is(err, assistant.ErrBusy) {
		t.Errorf("a second turn while one runs: %v", err)
	}
	if _, ok := c.Outcome(n); ok {
		t.Error("an outcome before the turn ended")
	}
	c.Finish(n, assistant.Outcome{Turn: 1, Code: "end_turn"})
	if o, ok := c.Outcome(n); !ok || o.Code != "end_turn" || o.RunSeq != n {
		t.Errorf("outcome %+v %v", o, ok)
	}
	// A stale run cannot end the next one.
	m, err := c.BeginTurn()
	if err != nil || m != 2 {
		t.Fatalf("next turn: %d %v", m, err)
	}
	c.Finish(n, assistant.Outcome{Code: "cancelled"})
	if running, _ := c.Running(); !running {
		t.Error("a stale run ended the turn that runs")
	}
}

func TestSubscribersAreBoundedAndWakeNeverBlocks(t *testing.T) {
	c := assistant.NewChat("chat_0123456789")
	var subs []*assistant.Sub
	for i := 0; i < assistant.MaxViewers; i++ {
		s, err := c.Subscribe()
		if err != nil {
			t.Fatal(err)
		}
		subs = append(subs, s)
	}
	if _, err := c.Subscribe(); !errors.Is(err, assistant.ErrViewers) {
		t.Errorf("a stream past the bound: %v", err)
	}
	// A reader that never reads costs the writer nothing.
	for i := 0; i < 10000; i++ {
		c.Wake()
	}
	for _, s := range subs {
		if len(s.C) != 1 {
			t.Errorf("signals held %d, want one", len(s.C))
		}
	}
	subs[0].Close()
	if _, err := c.Subscribe(); err != nil {
		t.Errorf("after a stream left: %v", err)
	}
}

func TestAsksAreHeldUntilAnsweredOrTheTurnEnds(t *testing.T) {
	c := assistant.NewChat("chat_0123456789")
	n, _ := c.BeginTurn()
	c.AddAsk(assistant.Ask{ID: "ask_1", Fingerprint: "f1"})
	c.AddAsk(assistant.Ask{ID: "ask_2", Fingerprint: "f2"})
	if got := c.OpenAsks(); len(got) != 2 || got[0].ID != "ask_1" {
		t.Fatalf("open asks %+v", got)
	}
	c.CloseAsk("ask_1")
	if _, ok := c.Ask("ask_1"); ok {
		t.Error("an answered ask still waits")
	}
	c.Finish(n, assistant.Outcome{Code: "end_turn"})
	if got := c.OpenAsks(); len(got) != 0 {
		t.Errorf("asks after the turn ended: %+v", got)
	}
}
