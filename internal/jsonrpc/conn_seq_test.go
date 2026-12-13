package jsonrpc_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/jsonrpc"
	"github.com/Helms-AI/agentflow/internal/jsonrpc/jsonrpctest"
)

// A request's read sequence is fixed when its frame is read, so it orders
// the request against the Call around it however late its handler runs:
// one read while the Call was outstanding has Sent < seq < Answered, one
// read after the answer has seq > Answered, one read before the request
// was written has seq <= Sent.
func TestReadSeqOrdersLateHandlers(t *testing.T) {
	for _, ordered := range []bool{false, true} {
		t.Run(fmt.Sprintf("ordered=%v", ordered), func(t *testing.T) {
			var mu sync.Mutex
			seqs := map[string]int64{}
			release := make(chan struct{})
			done := make(chan struct{}, 3)
			h := jsonrpc.HandlerFunc(func(ctx context.Context, r *jsonrpc.Request) (any, error) {
				<-release // every handler runs late: after the Call returned
				n, ok := jsonrpc.ReadSeq(ctx)
				if !ok {
					t.Errorf("%s: no read sequence", r.Method)
				}
				mu.Lock()
				seqs[r.Method] = n
				mu.Unlock()
				done <- struct{}{}
				return map[string]any{}, nil
			})
			c, peer := jsonrpctest.Wire(t, h, jsonrpc.Limits{OrderedResponses: ordered})
			if err := peer.WriteLine(`{"jsonrpc":"2.0","id":"a","method":"before"}`); err != nil {
				t.Fatal(err)
			}
			// Let the reader read "before" before the Call is written.
			time.Sleep(50 * time.Millisecond)
			var cs jsonrpc.CallSeqs
			errc := make(chan error, 1)
			go func() { errc <- c.Call(jsonrpc.WithCallSeqs(context.Background(), &cs), "turn", nil, nil) }()
			req := response(t, peer)
			for _, line := range []string{
				`{"jsonrpc":"2.0","id":"b","method":"during"}`,
				fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{}}`, req.ID),
				`{"jsonrpc":"2.0","id":"c","method":"after"}`,
			} {
				if err := peer.WriteLine(line); err != nil {
					t.Fatal(err)
				}
			}
			if err := <-errc; err != nil {
				t.Fatal(err)
			}
			close(release)
			for range 3 {
				<-done
			}
			sent, answered := cs.Sent.Load(), cs.Answered.Load()
			mu.Lock()
			defer mu.Unlock()
			if seqs["before"] > sent || sent >= seqs["during"] || seqs["during"] >= answered || answered >= seqs["after"] {
				t.Errorf("before %d, sent %d, during %d, answered %d, after %d", seqs["before"], sent, seqs["during"], answered, seqs["after"])
			}
			// The peer's answers arrive; drain them.
			for range 3 {
				response(t, peer)
			}
		})
	}
}
