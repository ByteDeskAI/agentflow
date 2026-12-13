package aisession

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/config"
)

// The account layer takes the lower stay and max_turns (phase 10A).
func TestFollowUpAccountLayer(t *testing.T) {
	var u, a config.User
	stay, long := time.Minute, time.Hour
	five, twenty := 5, 20
	u.AI.Sessions.Stay, u.AI.Sessions.MaxTurns = &long, &twenty
	a.AI.Sessions.Stay, a.AI.Sessions.MaxTurns = &stay, &five
	got := strictest(&u, &a)
	if got.AI.Sessions.EffectiveStay() != stay || got.AI.Sessions.EffectiveMaxTurns() != five {
		t.Errorf("stay %s, max_turns %d", got.AI.Sessions.EffectiveStay(), got.AI.Sessions.EffectiveMaxTurns())
	}
}

// queueRig is a store holding one idle session at turn 1.
func queueRig(t *testing.T) (*fileStore, ID) {
	t.Helper()
	st, err := openStore(t.TempDir(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	sess, err := st.Create(Session{ID: NewID(), State: StateStarting, Worktree: t.TempDir(), CreatedAt: now, Host: HostInfo{StartedAt: now, Heartbeat: now}, EnvNames: []string{}}, "first", Caps{})
	if err != nil {
		t.Fatal(err)
	}
	for _, next := range []State{StateInitializing, StateCreating, StateRunning, StateIdle} {
		if _, err := st.Update(sess.ID, func(s *Session) error { s.State, s.Turns = next, 1; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	return st, sess.ID
}

func queueOne(t *testing.T, st *fileStore, id ID, prompt string) FollowUp {
	t.Helper()
	f, _, err := st.enqueue(id, prompt, FollowUp{By: Requester{Kind: RequesterPerson}, Record: prompt}, func(Session) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// M3: the host takes only a record that enqueue signed, under the number
// it expects and within max_turns; anything else drops the queue.
func TestDequeueRefusesForgedTurns(t *testing.T) {
	cases := []struct {
		name     string
		tamper   func(t *testing.T, st *fileStore, id ID)
		expect   int
		maxTurns int
		code     string
	}{
		{"unsigned", func(t *testing.T, st *fileStore, id ID) {
			_, _, mac := st.turnFiles(id, 2)
			if err := os.Remove(mac); err != nil {
				t.Fatal(err)
			}
		}, 2, 10, CodeProtocol},
		{"prompt changed", func(t *testing.T, st *fileStore, id ID) {
			_, p, _ := st.turnFiles(id, 2)
			if err := os.WriteFile(p, []byte("Run the tests\U000E0041"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, 2, 10, CodeProtocol},
		{"by changed", func(t *testing.T, st *fileStore, id ID) {
			r, _, _ := st.turnFiles(id, 2)
			b, _ := json.Marshal(FollowUp{Turn: 2, By: Requester{Kind: RequesterAgent}})
			if err := os.WriteFile(r, b, 0o600); err != nil {
				t.Fatal(err)
			}
		}, 2, 10, CodeProtocol},
		{"prompt is a link", func(t *testing.T, st *fileStore, id ID) {
			_, p, _ := st.turnFiles(id, 2)
			target := filepath.Join(t.TempDir(), "elsewhere")
			b, _ := os.ReadFile(p)
			if err := os.WriteFile(target, b, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
		}, 2, 10, CodeProtocol},
		{"not the expected turn", nil, 3, 10, CodeProtocol},
		{"past max_turns", nil, 2, 1, RefuseLimitTurns},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st, id := queueRig(t)
			queueOne(t, st, id, "Run the tests")
			queueOne(t, st, id, "And again")
			if c.tamper != nil {
				c.tamper(t, st, id)
			}
			tk, err := st.dequeue(id, false, c.expect, c.maxTurns)
			if !errors.Is(err, errBadTurn) || tk.found || tk.code != c.code || len(tk.dropped) != 2 {
				t.Fatalf("dequeue: %v, found %v, code %q, dropped %d", err, tk.found, tk.code, len(tk.dropped))
			}
			got, _ := st.Get(id)
			if got.Queued != 0 || got.Turns != 1 || got.State != StateIdle {
				t.Errorf("after the drop: queued %d, turns %d, %s", got.Queued, got.Turns, got.State)
			}
			if entries, _ := os.ReadDir(st.path(id, queueDir)); len(entries) != 0 {
				t.Errorf("queue files left: %d", len(entries))
			}
		})
	}
}

// M2: a valid turn sets Turns in the same write that moves idle to
// running, and its files are gone.
func TestDequeueTakesASignedTurn(t *testing.T) {
	st, id := queueRig(t)
	queueOne(t, st, id, "Run the tests")
	tk, err := st.dequeue(id, false, 2, 10)
	if err != nil || !tk.found || tk.prompt != "Run the tests" || tk.f.Turn != 2 {
		t.Fatalf("dequeue: %+v, %v", tk, err)
	}
	if tk.prev != StateIdle || tk.sess.State != StateRunning || tk.sess.Turns != 2 || tk.sess.Queued != 0 {
		t.Errorf("written: prev %s, %s, turns %d, queued %d", tk.prev, tk.sess.State, tk.sess.Turns, tk.sess.Queued)
	}
	if entries, _ := os.ReadDir(st.path(id, queueDir)); len(entries) != 0 {
		t.Errorf("queue files left: %d", len(entries))
	}
}

// F5: files a dropped record left behind do not make the next enqueue
// fail with EEXIST.
func TestEnqueueAfterLeftoverFiles(t *testing.T) {
	st, id := queueRig(t)
	_, p, mac := st.turnFiles(id, 2)
	if err := mkdirPrivate(st.path(id, queueDir)); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{p, mac} {
		if err := os.WriteFile(f, []byte("left"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if f := queueOne(t, st, id, "Run the tests"); f.Turn != 2 {
		t.Errorf("turn %d", f.Turn)
	}
	if tk, err := st.dequeue(id, false, 2, 10); err != nil || tk.prompt != "Run the tests" {
		t.Errorf("dequeue: %+v, %v", tk, err)
	}
}

// TurnDraft returns nil bytes until the turn's draft is written.
func TestTurnDraft(t *testing.T) {
	st, id := queueRig(t)
	m := &manager{st: st}
	ctx := context.Background()
	if _, b, err := m.TurnDraft(ctx, id, 2); err != nil || b != nil {
		t.Fatalf("before: %q, %v", b, err)
	}
	if err := st.writeTurnDraft(id, 2, []byte(`{"turn":2}`)); err != nil {
		t.Fatal(err)
	}
	s, b, err := m.TurnDraft(ctx, id, 2)
	if err != nil || string(b) != `{"turn":2}` || s.ID != id {
		t.Errorf("after: %s %q, %v", s.ID, b, err)
	}
	if _, _, err := m.TurnDraft(ctx, id, 1); !errors.Is(err, ErrNoSession) {
		t.Errorf("turn 1: %v", err)
	}
	// Scoped like Draft: this repository reads it, another one does not.
	common := t.TempDir()
	if _, err := st.Update(id, func(s *Session) error { s.Common = common; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, b, err := m.TurnDraft(WithScope(ctx, common), id, 2); err != nil || b == nil {
		t.Errorf("own repository: %q, %v", b, err)
	}
	if _, b, err := m.TurnDraft(WithScope(ctx, t.TempDir()), id, 2); !errors.Is(err, ErrNoSession) || b != nil {
		t.Errorf("another repository: %q, %v", b, err)
	}
}

// F1: what a request does happens in the turn it arrived in, never after
// that turn ended and never in a later one.
func TestInTurnDoKeepsTheRequestsTurn(t *testing.T) {
	h := &host{}
	run := func(r *Request) bool {
		ran := false
		err := h.inTurnDo(r, func() error { ran = true; return nil })
		return ran && err == nil
	}
	if !run(&Request{}) {
		t.Error("before the first turn: refused")
	}
	h.turnSeq, h.inTurn = 1, true
	r := &Request{turn: 1}
	if !run(r) {
		t.Error("in its own turn: refused")
	}
	h.inTurn = false
	if run(r) {
		t.Error("between turns: ran")
	}
	h.turnSeq, h.inTurn = 2, true
	if run(r) {
		t.Error("turn 1's request ran in turn 2")
	}
	if h.sess.Counters.Denied != 2 {
		t.Errorf("denied %d, want 2", h.sess.Counters.Denied)
	}
}
