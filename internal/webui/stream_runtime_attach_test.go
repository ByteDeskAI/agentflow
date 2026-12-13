package webui

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/bus/store"
)

// startBareRuntime starts an event runtime without extensions and with
// open as its store opener.
func startBareRuntime(t *testing.T, open func(context.Context, string, store.Role) (store.Store, error)) *eventRuntime {
	t.Helper()
	old, oldExts := openEventStore, runtimeExtensions
	openEventStore, runtimeExtensions = open, nil
	t.Cleanup(func() { openEventStore, runtimeExtensions = old, oldExts })
	rt, stop, err := startEventRuntime(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return rt
}

// Opening one repository's store never holds rt.mu: while it waits,
// another repository's events are still stored, and a second attach of
// the same repository waits for the first instead of opening it again.
func TestAttachOpensTheStoreOutsideTheLock(t *testing.T) {
	a, _, err := inspectWorktree(context.Background(), eventRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := inspectWorktree(context.Background(), eventRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var opensB atomic.Int32
	rt := startBareRuntime(t, func(ctx context.Context, common string, role store.Role) (store.Store, error) {
		if common == b.Common {
			if opensB.Add(1) == 1 {
				close(entered)
			}
			<-release
		}
		return app.OpenEventStore(ctx, common, role)
	})
	evA, err := rt.attach(a)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make([]*repoEvents, 2)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], _ = rt.attach(b)
		}()
	}
	<-entered
	got := make(chan bool, 1)
	go func() {
		_, ok := rt.store(evA.id)
		got <- ok
	}()
	select {
	case ok := <-got:
		if !ok {
			t.Fatal("repository A has no store")
		}
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("looking up repository A's store waited for repository B's open")
	}
	close(release)
	wg.Wait()
	if results[0] == nil || results[0] != results[1] || opensB.Load() != 1 {
		t.Fatalf("attaches of B = %p %p, opens %d; want one repository opened once", results[0], results[1], opensB.Load())
	}
}

// A console whose store could not be opened gets its live events on a
// later request, on the same server and session.
func TestDaemonRetriesAFailedAttach(t *testing.T) {
	r, _, err := inspectWorktree(context.Background(), eventRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	var fail atomic.Bool
	fail.Store(true)
	rt := startBareRuntime(t, func(ctx context.Context, common string, role store.Role) (store.Store, error) {
		if fail.Load() {
			return nil, errors.New("store busy")
		}
		return app.OpenEventStore(ctx, common, role)
	})
	d := &daemon{clones: map[string]*cloneConsole{}, live: map[string]*workspace{}, events: rt}
	d.mu.Lock()
	defer d.mu.Unlock()
	ws := d.activate(r)
	if ws.server.liveEvents() != nil {
		t.Fatal("events after a failed open")
	}
	fail.Store(false)
	if again := d.activate(r); again != ws || ws.server.liveEvents() != nil {
		t.Fatal("retried before eventsRetry passed")
	}
	session := ws.server.session
	ws.eventsTried = time.Now().Add(-eventsRetry)
	if again := d.activate(r); again != ws || ws.server.session != session {
		t.Fatal("the retry replaced the console")
	}
	ev := ws.server.liveEvents()
	if ev == nil {
		t.Fatal("no events after the retry")
	}
	if ev.tabHub() != ws.server.tabRoutes() {
		t.Fatal("the late events are not bound to the console's tab hub")
	}
}
