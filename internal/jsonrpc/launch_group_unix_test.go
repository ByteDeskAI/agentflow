//go:build unix

package jsonrpc_test

import (
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/jsonrpc/jsonrpctest"
)

// #119.3: with KillGroupOnExit, what the child started is killed when the
// child exits on its own, before the child is reaped.
func TestKillGroupOnExitEndsTheRest(t *testing.T) {
	s := jsonrpctest.ChildSpec(t, "serve")
	s.KillGroupOnExit = true
	p := launch(t, s)
	gc := spawnGrandchild(t, p)
	_ = p.Stop() // the child exits on end of input
	waitExited(t, p)
	waitGone(t, gc)
}

// #119.3: once the child is reaped, its process group is never signalled
// again: the group ID may belong to another process by then. Without
// KillGroupOnExit, a Kill after the exit leaves the grandchild alone.
func TestNoGroupSignalAfterTheChildIsReaped(t *testing.T) {
	p := launch(t, jsonrpctest.ChildSpec(t, "serve"))
	gc := spawnGrandchild(t, p)
	_ = p.Stop()
	waitExited(t, p)
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if !alive(gc) {
		t.Fatal("the group was signalled after the child was reaped")
	}
}
