package store_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/bus/store"
	"github.com/Helms-AI/agentflow/internal/filelock"
	"github.com/Helms-AI/agentflow/internal/notifysock"
)

// The concurrent writers soak runs in the external test package because
// internal/notifysock imports this package.

const writersKey = "0123456789abcdef0123456789abcdef"

// writersEndpoint is the file the parent advertises its socket in, as the
// daemon's registry does. No file means no daemon.
type writersEndpoint struct {
	Endpoint string `json:"endpoint"`
}

func writersLocator(path string) notifysock.Locator {
	return func(context.Context) (notifysock.Endpoint, error) {
		b, err := os.ReadFile(path)
		if err != nil {
			return notifysock.Endpoint{}, fmt.Errorf("%w: %w", notifysock.ErrNoDaemon, err)
		}
		var we writersEndpoint
		if err := json.Unmarshal(b, &we); err != nil {
			return notifysock.Endpoint{}, fmt.Errorf("%w: %w", notifysock.ErrNoDaemon, err)
		}
		ep, err := notifysock.ParseEndpoint(we.Endpoint)
		if err != nil {
			return notifysock.Endpoint{}, fmt.Errorf("%w: %w", notifysock.ErrNoDaemon, err)
		}
		ep.Key = []byte(writersKey)
		return ep, nil
	}
}

// ownedFirst is the producers' rule (internal/hooks, internal/command/
// deliver): skip the store's lock wait when the owner lock is held and a
// daemon is registered.
type ownedFirst struct {
	notifysock.Appender
	lock string
	loc  notifysock.Locator
}

func (o ownedFirst) Append(ctx context.Context, e bus.Event) (bus.Event, error) {
	if f, err := os.OpenFile(o.lock, os.O_RDWR, 0); err == nil {
		ok, err := filelock.TryExclusive(f)
		_ = f.Close()
		if err == nil && !ok {
			if _, err := o.loc(ctx); err == nil {
				return bus.Event{}, store.ErrOwned
			}
		}
	}
	return o.Appender.Append(ctx, e)
}

// lazySender dials on the first Send; the Client dials again after the
// daemon closed its connection.
type lazySender struct {
	loc notifysock.Locator
	c   *notifysock.Client
}

func (s *lazySender) Send(ctx context.Context, e bus.Event) error {
	if s.c == nil {
		c, err := notifysock.Dial(ctx, s.loc)
		if err != nil {
			return err
		}
		s.c = c
	}
	return s.c.Send(ctx, e)
}

// TestSoakWritersChild is the child of TestSoakConcurrentWriters. It does
// nothing unless SOAK_WRITERS_DIR is set. It delivers SOAK_WRITERS_COUNT
// events with notifysock.Deliver and prints one line per event: its ID
// and where Deliver put it. A failure that is not the documented fallback
// (no daemon) prints an "error" line.
func TestSoakWritersChild(t *testing.T) {
	dir := os.Getenv("SOAK_WRITERS_DIR")
	if dir == "" {
		t.Skip("child process only")
	}
	n, _ := strconv.Atoi(os.Getenv("SOAK_WRITERS_COUNT"))
	ctx := context.Background()
	s, err := store.Open(ctx, dir, store.RoleAppender)
	if err != nil {
		fmt.Println("error open", err)
		os.Exit(2)
	}
	loc := writersLocator(os.Getenv("SOAK_WRITERS_ENDPOINT"))
	app := ownedFirst{Appender: s, lock: filepath.Join(store.Path(dir), store.OwnerLock), loc: loc}
	send := &lazySender{loc: loc}
	// With no daemon at all, a drop can only mean that the other
	// appenders kept OwnerLock past the lock wait; the child then tries
	// the same event again, which cannot store it twice.
	retry := os.Getenv("SOAK_WRITERS_RETRY") == "1"
	out := bufio.NewWriter(os.Stdout)
	retries := 0
	for range n {
		e := bus.Event{Type: bus.TypeHookRan, Source: "hook:soak", Repo: s.Repo(), Worktree: "main",
			Payload: []byte(`{"hook":"commit-msg","client":"git","outcome":"passed","duration_ms":3}`)}.Normalize(time.Now())
		var warned error
		d := notifysock.Deliver(ctx, e, app, send, func(err error) { warned = err })
		for try := 0; retry && d == notifysock.Dropped && errors.Is(warned, notifysock.ErrNoDaemon) && try < 20; try++ {
			retries++
			d = notifysock.Deliver(ctx, e, app, send, func(err error) { warned = err })
		}
		if d == notifysock.Dropped && !errors.Is(warned, notifysock.ErrNoDaemon) {
			fmt.Fprintln(out, "error", e.ID, warned)
			continue
		}
		fmt.Fprintln(out, e.ID, d)
	}
	fmt.Fprintln(out, "retries", retries)
	_ = out.Flush()
	_ = s.Close()
	os.Exit(0)
}

// writersOwner is the parent playing the daemon: it owns the store and
// accepts events over the socket.
type writersOwner struct {
	s        store.Store
	cancel   context.CancelFunc
	done     chan error
	accepted atomic.Int64
}

func (o *writersOwner) Accept(ctx context.Context, e bus.Event) (bus.Event, error) {
	e, err := o.s.Append(ctx, e)
	if err == nil {
		o.accepted.Add(1)
	}
	return e, err
}

// startOwner opens the store as owner, listens and advertises the socket.
func startOwner(t *testing.T, dir, prefix, endpointFile string) *writersOwner {
	t.Helper()
	// Children appending in this moment can keep OwnerLock past the
	// owner's short wait, so the test tries again. The daemon does not:
	// a failed attach is not retried (left for lane 11.11).
	var s store.Store
	var err error
	for try := 0; ; try++ {
		if s, err = store.Open(context.Background(), dir, store.RoleOwner); !errors.Is(err, store.ErrOwned) || try == 20 {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	l, ep, err := notifysock.Listen(prefix)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	o := &writersOwner{s: s, cancel: cancel, done: make(chan error, 1)}
	go func() { o.done <- notifysock.Serve(ctx, l, []byte(writersKey), o) }()
	b, _ := json.Marshal(writersEndpoint{Endpoint: ep.String()})
	tmp := endpointFile + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, endpointFile); err != nil {
		t.Fatal(err)
	}
	return o
}

// stop withdraws the advertisement, stops serving, then closes the store,
// so no Accept ever meets a closed store.
func (o *writersOwner) stop(t *testing.T, endpointFile string) {
	t.Helper()
	_ = os.Remove(endpointFile)
	o.cancel()
	if err := <-o.done; err != nil {
		t.Fatal(err)
	}
	if err := o.s.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestSoakConcurrentWriters runs the test binary as child processes that
// deliver events by the single-writer rule: with no daemon they append
// under the owner lock; with the parent as owner they send over the local
// socket; and while the owner stops and starts again mid-run they switch
// between the two. Every event a child reports stored or sent is stored
// exactly once, no event is stored twice, Seq has no gap or repeat, no
// line is partial, a child sees only the documented fallback, and no lock
// is left held.
func TestSoakConcurrentWriters(t *testing.T) {
	if testing.Short() {
		t.Skip("starts child processes")
	}
	sc := soakScale(t)
	defer sc.done(t, 3*time.Minute)
	children, each := sc.pick(4, 8), sc.pick(25, 5000)
	dir := t.TempDir()
	// Under t.TempDir the socket path is often too long for a Unix
	// socket; Listen then uses loopback TCP, which is also a production
	// transport.
	reg := t.TempDir()
	prefix, endpointFile := filepath.Join(reg, "d"), filepath.Join(reg, "endpoint.json")
	// Only an owner creates a store (ADR, phase 3 decision 6).
	o := startOwner(t, dir, prefix, endpointFile)
	o.stop(t, endpointFile)

	reports := map[string]string{} // event ID -> delivery
	var dropped int
	retries := 0
	run := func(round string, during func(finished <-chan struct{})) {
		t.Helper()
		var wg sync.WaitGroup
		outs := make([][]byte, children)
		errs := make([]error, children)
		retry := "0"
		if round == "no daemon" {
			retry = "1"
		}
		for i := range children {
			cmd := exec.Command(os.Args[0], "-test.run=^TestSoakWritersChild$", "-test.count=1")
			cmd.Env = append(os.Environ(), "SOAK_WRITERS_DIR="+dir, "SOAK_WRITERS_COUNT="+strconv.Itoa(each),
				"SOAK_WRITERS_ENDPOINT="+endpointFile, "SOAK_WRITERS_RETRY="+retry)
			wg.Go(func() { outs[i], errs[i] = cmd.Output() })
		}
		finished := make(chan struct{})
		go func() { wg.Wait(); close(finished) }()
		if during != nil {
			during(finished)
		}
		<-finished
		counts := map[string]int{}
		for i := range children {
			if errs[i] != nil {
				t.Fatalf("%s: child %d: %v\n%s", round, i, errs[i], outs[i])
			}
			lines := strings.Split(strings.TrimSpace(string(outs[i])), "\n")
			if n := len(lines); n > 0 && strings.HasPrefix(lines[n-1], "retries ") {
				r, _ := strconv.Atoi(strings.TrimPrefix(lines[n-1], "retries "))
				retries += r
				lines = lines[:n-1]
			}
			if len(lines) != each {
				t.Fatalf("%s: child %d printed %d lines, want %d", round, i, len(lines), each)
			}
			for _, line := range lines {
				id, d, _ := strings.Cut(line, " ")
				if id == "error" {
					t.Fatalf("%s: child %d: %s", round, i, line)
				}
				reports[id] = d
				counts[d]++
			}
		}
		dropped += counts[string(notifysock.Dropped)]
		t.Logf("%s: %v", round, counts)
		switch round {
		case "no daemon":
			if counts[string(notifysock.Stored)] != children*each {
				t.Fatalf("%s: every event should be stored by its producer: %v", round, counts)
			}
		case "owner":
			if counts[string(notifysock.Sent)] != children*each {
				t.Fatalf("%s: every event should be sent to the owner: %v", round, counts)
			}
		}
	}

	run("no daemon", nil)
	o = startOwner(t, dir, prefix, endpointFile)
	run("owner", nil)
	o.stop(t, endpointFile)

	// Round 3: the owner stops after a third of the round and starts again
	// after another third.
	o = startOwner(t, dir, prefix, endpointFile)
	run("restart", func(finished <-chan struct{}) {
		third := int64(children * each / 3)
		waitFor(t, finished, func() bool { return o.accepted.Load() >= third })
		o.stop(t, endpointFile)
		r, err := store.Open(context.Background(), dir, store.RoleReader)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		h, _ := r.Head(context.Background())
		base := h[r.Repo()]
		waitFor(t, finished, func() bool {
			h, _ := r.Head(context.Background())
			return h[r.Repo()] >= base+uint64(third)
		})
		o = startOwner(t, dir, prefix, endpointFile)
	})
	o.stop(t, endpointFile)

	// Every line on disk is complete, and every event decodes.
	segs, _ := filepath.Glob(filepath.Join(store.Path(dir), "*"+store.SegmentExt))
	for _, seg := range segs {
		b, err := os.ReadFile(seg)
		if err != nil {
			t.Fatal(err)
		}
		if len(b) > 0 && b[len(b)-1] != '\n' {
			t.Fatalf("%s ends in a partial line", seg)
		}
		for _, line := range bytes.Split(bytes.TrimSuffix(b, []byte("\n")), []byte("\n")) {
			if !json.Valid(line) {
				t.Fatalf("%s holds a line that is not JSON: %.80s", seg, line)
			}
		}
	}
	r, err := store.Open(context.Background(), dir, store.RoleReader)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	stored := map[string]int{}
	var seq uint64
	for e, err := range r.ReadFrom(context.Background(), bus.Cursor{}) {
		if err != nil {
			t.Fatal(err)
		}
		if e.Seq != seq+1 {
			t.Fatalf("seq %d after %d", e.Seq, seq)
		}
		seq = e.Seq
		stored[e.ID]++
	}
	for id, n := range stored {
		if n != 1 {
			t.Errorf("event %s stored %d times", id, n)
		}
		if _, ok := reports[id]; !ok {
			t.Errorf("event %s stored but no child sent it", id)
		}
	}
	for id, d := range reports {
		if d != string(notifysock.Dropped) && stored[id] != 1 {
			t.Errorf("event %s was %s but is stored %d times", id, d, stored[id])
		}
	}
	// No lock is left held: an owner can take it.
	o = startOwner(t, dir, prefix, endpointFile)
	o.stop(t, endpointFile)
	t.Logf("%d events stored; %d dropped while the owner restarted (Deliver's documented fallback); "+
		"%d retries with no daemon after the other appenders kept OwnerLock past the lock wait", len(stored), dropped, retries)
}

// soakScale reads the soak scale (ADR, "Phase 11 soak tests"): smoke scale
// in make test and CI, full scale when AGENTFLOW_SOAK=1 (make soak).
func soakScale(t *testing.T) soak {
	t.Helper()
	s := soak{full: os.Getenv("AGENTFLOW_SOAK") == "1", start: time.Now()}
	if s.full {
		t.Log("soak: full scale")
	}
	return s
}

type soak struct {
	full  bool
	start time.Time
}

func (s soak) pick(smoke, full int) int {
	if s.full {
		return full
	}
	return smoke
}

func (s soak) done(t *testing.T, budget time.Duration) {
	t.Helper()
	took := time.Since(s.start)
	t.Logf("soak: %s took %s (full budget %s)", t.Name(), took.Round(time.Millisecond), budget)
	if s.full && took > budget+budget/2 {
		t.Logf("soak: WARNING %s took %s, more than half again its budget %s", t.Name(), took.Round(time.Millisecond), budget)
	}
}

// waitFor waits until cond holds or the children have finished.
func waitFor(t *testing.T, finished <-chan struct{}, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for !cond() {
		select {
		case <-finished:
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(time.Millisecond)
	}
}
