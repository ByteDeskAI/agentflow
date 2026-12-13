package aisession

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/jsonrpc"
)

// A write whose turn ended before its rename is refused between_turns, not
// io: writeGuarded returns the guard's refusal unchanged.
func TestWriteGuardedKeepsBetweenTurns(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w, err := newWorktree(root)
	if err != nil {
		t.Fatal(err)
	}
	f, err := openFiles(w)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := &host{turnSeq: 1} // the turn the request arrived in has ended
	r := &Request{turn: 1}
	_, err = f.writeGuarded("late.txt", "late\n", nil, nil, func(commit func() error) error { return h.inTurnDo(r, commit) })
	if !isBetweenTurns(err) {
		t.Fatalf("err %v, want between_turns", err)
	}
	if _, err := os.Stat(filepath.Join(root, "late.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the late write landed: %v", err)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatalf("left behind %v", entries)
	}
}

// R20: in a resumed session every request before its first prompt turn is
// denied resume_replay (during the replay, and after the load answered but
// before the turn starts), counted, without the turn lock; from the first
// turn on, the phase 10A turn rules hold.
func TestReplayDeniesRequestsBeforeTheFirstTurn(t *testing.T) {
	h := &host{resumed: true, agentSession: "s"}
	h.turnMu.Lock() // held: the denial must never need the turn lock
	v := h.decide(context.Background(), &Request{Kind: KindRead})
	h.turnMu.Unlock()
	if v.Decision != Deny || v.Code != CodeResumeReplay || h.sess.Counters.Denied != 1 {
		t.Fatalf("before the first turn: %+v, denied %d", v, h.sess.Counters.Denied)
	}
	replayDenied := func(err error) bool {
		var rerr *jsonrpc.Error
		return errors.As(err, &rerr) && strings.Contains(string(rerr.Data), CodeResumeReplay)
	}
	if _, err := h.ReadTextFile(context.Background(), acp.ReadTextFileRequest{SessionID: "s", Path: "/x"}); !replayDenied(err) {
		t.Fatalf("a read before the first turn: %v", err)
	}
	if _, err := h.CreateTerminal(context.Background(), acp.CreateTerminalRequest{SessionID: "s", Command: "true"}); !replayDenied(err) {
		t.Fatalf("a terminal before the first turn: %v", err)
	}
	perm, _ := h.RequestPermission(context.Background(), acp.RequestPermissionRequest{SessionID: "s", Options: []acp.PermissionOption{
		{OptionID: "a", Kind: acp.AllowOnce}, {OptionID: "r", Kind: acp.RejectOnce}}})
	if perm.Outcome.OptionID != "r" {
		t.Fatalf("a permission before the first turn: %+v", perm)
	}
	h.turnSeq, h.inTurn = 1, true
	if h.inReplay(context.Background()) {
		t.Fatal("still replaying in turn 1")
	}
	// An update outside session/load is not a replayed one.
	if h.replayUpdate(context.Background(), acp.SessionUpdate{Kind: acp.UpdateAgentMessageChunk}) {
		t.Fatal("an update in turn 1 was counted as replayed")
	}
}
