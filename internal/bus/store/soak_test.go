package store

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/bus"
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

// soakEvent is a durable event whose payload makes its line about size
// bytes long (50 B to 4 KiB of padding).
func soakEvent(repo bus.RepoID, now time.Time, size int) bus.Event {
	payload, _ := json.Marshal(map[string]string{"pad": strings.Repeat("x", size)})
	return bus.Event{Type: bus.TypeGitRefsChanged, Source: "soak", Repo: repo, Payload: payload}.Normalize(now)
}

// storeBytes is the size of every segment, and the segments themselves.
func storeBytes(t *testing.T, dir string) (int64, []segment) {
	t.Helper()
	segs, err := listSegments(dir)
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, seg := range segs {
		if info, err := os.Stat(seg.path); err == nil {
			total += info.Size()
		}
	}
	return total, segs
}

// TestSoakStoreRetention appends many events of mixed size over 30
// simulated days while a follower reads from the start and a reader
// replays from random cursors. Retention keeps the store within its
// limits, Seq never skips or repeats, every kept cursor replays contiguous
// events, an expired cursor gets ErrCursorExpired and never wrong events,
// and the follower never errors.
func TestSoakStoreRetention(t *testing.T) {
	sc := soakScale(t)
	defer sc.done(t, 2*time.Minute)
	total := sc.pick(2_000, 200_000)
	const maxPad = 4 << 10
	clk := newClock()
	opt := testOptions()
	opt.now = clk.now
	opt.segmentBytes = 64 << 10
	opt.retainBytes = 1 << 20
	opt.retainAge = 7 * 24 * time.Hour
	dir := t.TempDir()
	s := mustOpen(t, dir, RoleOwner, opt)
	repo := s.Repo()
	// Three quiet spells of eight days each, plus six days of steady
	// appends: thirty simulated days.
	jumps := map[int]bool{total / 4: true, total / 2: true, 3 * total / 4: true}
	step := 6 * 24 * time.Hour / time.Duration(total)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	var followed atomic.Uint64
	followErr := make(chan error, 1)
	wg.Go(func() {
		var last uint64
		for e, err := range s.Follow(ctx, bus.Cursor{}) {
			if err != nil {
				if ctx.Err() == nil {
					followErr <- err
				}
				return
			}
			if e.Seq != last+1 {
				followErr <- errors.New("follower: seq " + itoa(e.Seq) + " after " + itoa(last))
				return
			}
			last = e.Seq
			followed.Store(last)
		}
	})
	var head atomic.Uint64
	var replays, expired atomic.Int64
	replayErr := make(chan error, 1)
	wg.Go(func() {
		rng := rand.New(rand.NewPCG(1, 2))
		for ctx.Err() == nil {
			h := head.Load()
			if h < 2 {
				time.Sleep(time.Millisecond)
				continue
			}
			// A cursor that has seen something: Seq 0 means "from the
			// oldest retained event", not a position.
			from := 1 + rng.Uint64N(h-1)
			want := from + 1
			for e, err := range s.ReadFrom(ctx, bus.Cursor{repo: from}) {
				if errors.Is(err, ErrCursorExpired) {
					// Retention only moves forward: the cursor is still
					// older than the oldest event.
					if segs, _ := listSegments(s.dir); len(segs) > 0 && want >= segs[0].first {
						replayErr <- errors.New("cursor " + itoa(from) + " expired but " + itoa(segs[0].first) + " is retained")
						return
					}
					expired.Add(1)
					break
				}
				if err != nil {
					if ctx.Err() == nil {
						replayErr <- err
					}
					return
				}
				if e.Seq != want {
					replayErr <- errors.New("replay from " + itoa(from) + ": seq " + itoa(e.Seq) + ", want " + itoa(want))
					return
				}
				if want++; want > from+50 {
					break
				}
			}
			replays.Add(1)
			time.Sleep(200 * time.Microsecond) // leave the writer the CPU
		}
	})

	rng := rand.New(rand.NewPCG(3, 4))
	limit := opt.retainBytes + opt.segmentBytes + maxPad + 1024
	var peak int64
	for i := 1; i <= total; i++ {
		if jumps[i] {
			// The follower reads everything before a quiet spell, which
			// retention may then remove as a whole.
			waitFollowed(t, &followed, uint64(i-1), followErr)
			clk.advance(8 * 24 * time.Hour)
		}
		clk.advance(step)
		e, err := s.Append(ctx, soakEvent(repo, clk.now(), 50+rng.IntN(maxPad-50)))
		if err != nil {
			t.Fatal(err)
		}
		if e.Seq != uint64(i) {
			t.Fatalf("append %d got seq %d", i, e.Seq)
		}
		head.Store(e.Seq)
		// The follower may lag, but never so far that retention passes it.
		for e.Seq-followed.Load() > 64 {
			select {
			case err := <-followErr:
				t.Fatal(err)
			default:
				time.Sleep(50 * time.Microsecond)
			}
		}
		if i%32 != 0 && i != total {
			continue
		}
		size, segs := storeBytes(t, s.dir)
		peak = max(peak, size)
		if size > limit {
			t.Fatalf("after %d events the store holds %d bytes, limit %d", i, size, limit)
		}
		newest := segs[len(segs)-1]
		start, _, err := segmentTimes(newest.path)
		if err != nil {
			t.Fatal(err)
		}
		for _, seg := range segs[:len(segs)-1] {
			_, end, err := segmentTimes(seg.path)
			if err != nil {
				t.Fatal(err)
			}
			if start.Sub(end) > opt.retainAge {
				t.Fatalf("segment %d ended %s before the newest began", seg.first, start.Sub(end))
			}
		}
	}
	waitFollowed(t, &followed, uint64(total), followErr)
	cancel()
	wg.Wait()
	select {
	case err := <-followErr:
		t.Fatal(err)
	case err := <-replayErr:
		t.Fatal(err)
	default:
	}
	if replays.Load() == 0 || expired.Load() == 0 {
		t.Errorf("replays %d, expired %d: the reader did not cover both cases", replays.Load(), expired.Load())
	}
	t.Logf("%d events over %s simulated, peak %d KiB, %d replays (%d expired)",
		total, clk.now().Sub(newClock().now()).Round(time.Hour), peak>>10, replays.Load(), expired.Load())
}

func waitFollowed(t *testing.T, followed *atomic.Uint64, seq uint64, errs <-chan error) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for followed.Load() < seq {
		select {
		case err := <-errs:
			t.Fatal(err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("follower stopped at %d of %d", followed.Load(), seq)
		}
		time.Sleep(100 * time.Microsecond)
	}
}

func itoa(n uint64) string { return strconv.FormatUint(n, 10) }

// TestSoakStoreRealLimits writes 120 MiB with the real RetainBytes and
// segment size. The store stays within RetainBytes plus one segment, and
// reopening it and replaying its last 1,000 events takes under a second.
func TestSoakStoreRealLimits(t *testing.T) {
	sc := soakScale(t)
	if !sc.full {
		t.Skip("full scale only (AGENTFLOW_SOAK=1)")
	}
	defer sc.done(t, time.Minute)
	const pad = 1 << 10
	dir := t.TempDir()
	opt := defaultOptions()
	s, err := open(context.Background(), dir, RoleOwner, opt)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var written int64
	var last bus.Event
	for written < 120<<20 {
		e, err := s.Append(ctx, soakEvent(s.Repo(), time.Now(), pad))
		if err != nil {
			t.Fatal(err)
		}
		line, _ := json.Marshal(e)
		written += int64(len(line)) + 1
		last = e
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	size, segs := storeBytes(t, s.dir)
	if limit := int64(RetainBytes + SegmentMaxBytes + pad + 1024); size > limit {
		t.Fatalf("store holds %d bytes in %d segments, limit %d", size, len(segs), limit)
	}

	start := time.Now()
	r, err := open(ctx, dir, RoleReader, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	from := last.Seq - 1000
	n := 0
	for e, err := range r.ReadFrom(ctx, bus.Cursor{r.Repo(): from}) {
		if err != nil {
			t.Fatal(err)
		}
		if n++; e.Seq != from+uint64(n) {
			t.Fatalf("replay: seq %d, want %d", e.Seq, from+uint64(n))
		}
	}
	took := time.Since(start)
	if n != 1000 {
		t.Fatalf("replayed %d events", n)
	}
	if took > time.Second {
		t.Fatalf("open and replay of the last 1,000 events took %s", took)
	}
	t.Logf("wrote %d MiB, kept %d MiB in %d segments; open and replay took %s", written>>20, size>>20, len(segs), took)
}
