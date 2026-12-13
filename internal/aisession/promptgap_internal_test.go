package aisession

import (
	"context"
	"testing"

	"github.com/Helms-AI/agentflow/internal/jsonrpc"
)

// A request handled after a turn starts but before its prompt is written
// (CallSeqs.Sent still 0) was read before that prompt: in a resumed session
// it is a replayed request, and it is never the new turn's.
func TestRequestBeforeThePromptIsWrittenFailsClosed(t *testing.T) {
	seqs := &jsonrpc.CallSeqs{} // the turn has started; the prompt is not written yet
	h := &host{resumed: true, turnSeq: 1, inTurn: true, firstCall: seqs, turnCall: seqs}
	ctx := jsonrpc.WithReadSeq(context.Background(), 3)
	if !h.inReplay(ctx) {
		t.Fatal("a request read before the first prompt was written is not treated as replayed")
	}
	turn, code := h.turnFor(ctx)
	if turn != 0 || code != VerdictBetweenTurns {
		t.Fatalf("turnFor = %d %q, want 0 %q", turn, code, VerdictBetweenTurns)
	}
	seqs.Sent.Store(5) // written: a request read after it is the turn's
	if h.inReplay(jsonrpc.WithReadSeq(context.Background(), 6)) {
		t.Fatal("a request read after the prompt was written is treated as replayed")
	}
	if turn, code := h.turnFor(jsonrpc.WithReadSeq(context.Background(), 6)); turn != 1 || code != "" {
		t.Fatalf("after the write: %d %q", turn, code)
	}
}
