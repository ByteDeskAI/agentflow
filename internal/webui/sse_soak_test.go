package webui

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/bus/bustest"
	"github.com/Helms-AI/agentflow/internal/bus/store"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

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

// done logs the elapsed time and, at full scale, warns when it passed the
// budget by more than half. A slow machine is not a failure.
func (s soak) done(t *testing.T, budget time.Duration) {
	t.Helper()
	took := time.Since(s.start)
	t.Logf("soak: %s took %s (full budget %s)", t.Name(), took.Round(time.Millisecond), budget)
	if s.full && took > budget+budget/2 {
		t.Logf("soak: WARNING %s took %s, more than half again its budget %s", t.Name(), took.Round(time.Millisecond), budget)
	}
}

// newSoakStreamFixture is newStreamFixture with a file store, so that the
// events a soak publishes stay on disk, not in the heap.
func newSoakStreamFixture(t *testing.T) (*streamFixture, bus.RepoID) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	st, err := store.Open(ctx, t.TempDir(), store.RoleOwner)
	if err != nil {
		t.Fatal(err)
	}
	repo := st.Repo()
	f := &streamFixture{t: t, srv: map[bus.RepoID]*server{}, ts: map[bus.RepoID]*httptest.Server{}, proj: map[bus.RepoID]*fakeProjection{}}
	f.bus = bustest.New(bus.Options{Interceptors: []bus.Interceptor{store.Interceptor(func(id bus.RepoID) (store.Store, bool) {
		return st, id == repo
	})}})
	fp := &fakeProjection{repo: repo, worktrees: []bus.WorktreeID{"main", "feature-1a2b3c4d"}, states: map[bus.WorktreeID]string{"main": `{"branch":"main"}`, "feature-1a2b3c4d": `{"branch":"feature"}`}}
	ev := &repoEvents{id: repo, store: st, worktrees: map[bus.WorktreeID]registeredWorktree{}}
	ev.projector = newProjector(repo, []Projection{fp})
	sub, err := f.bus.Subscribe(bus.SubscribeOptions{Name: "projector"}, bus.Topic{Repo: repo, Worktree: bus.Any, Types: "**"})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() { ev.projector.run(ctx, sub) })
	s := &server{repo: &gitx.Repo{Dir: t.TempDir()}, session: randomKey(), instanceKey: randomKey(), rememberKey: randomKey(), events: ev, worktreePath: "/w/main/"}
	ts := httptest.NewServer(s.handler())
	s.origin = ts.URL
	f.srv[repo], f.ts[repo], f.proj[repo] = s, ts, fp
	t.Cleanup(func() {
		ts.CloseClientConnections()
		ts.Close()
		cancel()
		_ = f.bus.Close()
		wg.Wait()
		_ = st.Close()
	})
	return f, repo
}

// openStuck is streamFixture.open with an unbuffered frame channel and a
// small read buffer, so a client that stops reading stops taking frames
// off the connection (open's 4096-frame channel would take them all).
func openStuck(t *testing.T, f *streamFixture, repo bus.RepoID) *sseClient {
	t.Helper()
	s := f.srv[repo]
	req, err := http.NewRequest(http.MethodGet, s.origin+EventStreamPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+grantToken(s.session, "tab/v1", time.Now().Add(time.Hour)))
	tr := &http.Transport{ReadBufferSize: 512, DisableCompression: true}
	t.Cleanup(tr.CloseIdleConnections)
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream status %d", resp.StatusCode)
	}
	c := &sseClient{resp: resp, frames: make(chan sseFrame)}
	go func() {
		defer close(c.frames)
		br := bufio.NewReaderSize(resp.Body, 512)
		var cur sseFrame
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSuffix(line, "\n")
			switch {
			case line == "":
				if cur.event != "" {
					c.frames <- cur
				}
				cur = sseFrame{}
			case strings.HasPrefix(line, "event: "):
				cur.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "id: "), line == "id:":
				cur.id, cur.hasID = strings.TrimPrefix(strings.TrimPrefix(line, "id:"), " "), true
			case strings.HasPrefix(line, "data: "):
				cur.data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return c
}

func soakHeap() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// TestSoakSSEOverflow streams many events to one client that reads and
// one that stops reading, then resumes the stopped one with Last-Event-ID.
// The server drops the stopped client or sends it resync, never blocks the
// other client, keeps its heap bounded, and the resumed client's snapshot
// equals a fresh client's.
func TestSoakSSEOverflow(t *testing.T) {
	sc := soakScale(t)
	defer sc.done(t, time.Minute)
	total := sc.pick(10_000, 100_000)
	f, repo := newSoakStreamFixture(t)
	baseHeap := soakHeap()

	reader, _ := f.open(repo, "")
	reader.expect(t, FrameSnapshot)
	stopped := openStuck(t, f, repo)
	snap := stopped.expect(t, FrameSnapshot)
	lastID := snap.id
	// From here on nobody reads stopped.frames, which has no buffer: its
	// reader goroutine holds one frame, the connection fills, and the
	// server's writes to it block.

	// The reading client keeps reading while the events flow.
	var mu sync.Mutex
	var readerHead uint64
	var readerFrames, readerResyncs int
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for fr := range reader.frames {
			mu.Lock()
			readerFrames++
			if fr.event == FrameResync {
				readerResyncs++
			}
			if fr.hasID {
				if c, err := bus.ParseCursor(fr.id); err == nil {
					readerHead = max(readerHead, c[repo])
				}
			}
			mu.Unlock()
		}
	}()
	// waitReader waits until the reading client has seen event n.
	waitReader := func(n int, why string) {
		deadline := time.Now().Add(30 * time.Second)
		for {
			mu.Lock()
			h := readerHead
			mu.Unlock()
			if h >= uint64(n) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("the reading client stopped at %d of %d %s", h, n, why)
			}
			time.Sleep(time.Millisecond)
		}
	}
	// The publisher waits for the reading client after every pace events,
	// half its listener's queue, so that client never falls behind on its
	// own: every update the stopped client loses, it loses by not reading.
	const pace = listenerBuffer / 2
	ctx := context.Background()
	var heapPeak uint64
	for i := 1; i <= total; i++ {
		if _, err := f.bus.Publish(ctx, bus.Event{Type: bus.TypeGitHeadChanged, Source: "test", Repo: repo, Worktree: "main",
			Payload: json.RawMessage(`{"ref":"refs/heads/main"}`)}); err != nil {
			t.Fatal(err)
		}
		if i == total/2 {
			heapPeak = soakHeap()
		}
		if i%pace == 0 {
			waitReader(i, "while another client was stuck")
		}
	}
	// The reading client reaches the head although the other one is stuck,
	// and loses nothing.
	waitReader(total, "while another client was stuck")
	mu.Lock()
	if readerResyncs != 0 {
		t.Errorf("the reading client got %d resyncs while another client was stuck", readerResyncs)
	}
	mu.Unlock()
	heapPeak = max(heapPeak, soakHeap())
	if growth := int64(heapPeak) - int64(baseHeap); growth > 64<<20 {
		t.Errorf("heap grew %d MiB", growth>>20)
	} else {
		t.Logf("heap growth %d KiB", growth>>10)
	}

	// The stopped client resumes reading its connection: every gap in its
	// deltas comes after a resync, or the server dropped it.
	var seen uint64
	if c, err := bus.ParseCursor(lastID); err == nil {
		seen = c[repo]
	}
	resynced, dropped := false, false
	gaps := 0
	timeout := time.After(30 * time.Second)
read:
	for seen < uint64(total) {
		select {
		case fr, ok := <-stopped.frames:
			if !ok {
				dropped = true
				break read
			}
			if fr.event == FrameResync {
				resynced = true
				continue
			}
			c, err := bus.ParseCursor(fr.id)
			if err != nil {
				t.Fatalf("frame %s has id %q", fr.event, fr.id)
			}
			switch fr.event {
			case FrameSnapshot:
				if !resynced {
					t.Fatalf("snapshot without resync at %d", c[repo])
				}
				resynced = false
			case FrameDelta:
				if c[repo] != seen+1 {
					t.Fatalf("delta %d after %d without resync", c[repo], seen)
				}
			}
			if c[repo] > seen+1 {
				gaps++
			}
			seen = c[repo]
			lastID = fr.id
		case <-timeout:
			t.Fatalf("the stopped client stopped at %d of %d", seen, total)
		}
	}
	stopped.resp.Body.Close()
	t.Logf("reader: %d frames, %d resyncs; stopped client: %d gaps closed by resync, dropped %v", readerFrames, readerResyncs, gaps, dropped)
	if gaps == 0 && !dropped {
		t.Error("the stopped client never overflowed; the test did not stress the stream")
	}

	// It reconnects with Last-Event-ID; its snapshot equals a fresh one.
	resumed, _ := f.open(repo, "", "Last-Event-ID", lastID)
	var got SnapshotFrame
	for {
		fr := resumed.next(t)
		if fr.event == FrameSnapshot {
			got = decode[SnapshotFrame](t, fr)
			break
		}
	}
	fresh, _ := f.open(repo, "")
	want := decode[SnapshotFrame](t, fresh.expect(t, FrameSnapshot))
	if got.Cursor != want.Cursor || !slices.EqualFunc(got.States, want.States, func(a, b ProjectionState) bool {
		return a.Projection == b.Projection && a.Repo == b.Repo && a.Worktree == b.Worktree && string(a.State) == string(b.State)
	}) {
		t.Fatalf("resumed snapshot %+v, fresh %+v", got, want)
	}
	reader.resp.Body.Close()
	<-readDone
}
