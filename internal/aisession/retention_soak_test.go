package aisession

import (
	"bufio"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/policy"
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

// soakClock is a settable clock for the retention soak.
type soakClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *soakClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *soakClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// TestSoakSessionRetention ends many sessions and drafts over 30 simulated
// days, with transcripts of 1 KiB to 2 MiB and a usage record each, while
// a few sessions keep running. After every prune at most MaxEndedKept
// ended sessions and MaxStoreBytes remain, none older than the keep days;
// drafts are gone after DraftKeep; a running session is never pruned; and
// the usage ledger stays within UsageKeep and MaxUsageBytes. It logs the
// audit.log bytes a session adds, for owner question Q7.
func TestSoakSessionRetention(t *testing.T) {
	sc := soakScale(t)
	defer sc.done(t, time.Minute)
	endedN, draftsN, runningN := sc.pick(60, 500), sc.pick(30, 200), sc.pick(3, 10)
	home := t.TempDir()
	clk := &soakClock{t: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
	s, err := openStore(home, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(9, 10))

	var running []ID
	for range runningN {
		running = append(running, addSession(t, s, StateRunning, clk.now(), time.Time{}, 0))
	}
	// One step per ended session or draft, spread over 30 days.
	steps := endedN + draftsN
	step := 30 * 24 * time.Hour / time.Duration(steps)
	kinds := make([]bool, steps) // true: a draft
	for i := range draftsN {
		kinds[i] = true
	}
	rng.Shuffle(len(kinds), func(i, j int) { kinds[i], kinds[j] = kinds[j], kinds[i] })

	beat := func() {
		for _, id := range running {
			if _, err := s.Update(id, func(x *Session) error { x.Host.Heartbeat = clk.now(); return nil }); err != nil {
				t.Fatalf("running session %s: %v", id, err)
			}
		}
	}
	var transcriptBytes int64
	for i, draft := range kinds {
		clk.advance(step)
		now := clk.now()
		created := now.Add(-time.Duration(1+rng.IntN(30)) * time.Minute)
		var id ID
		if draft {
			id = addDraft(t, s, StateEnded, created, now, "/wt")
		} else {
			id = addSession(t, s, StateEnded, created, now, 0)
		}
		size := int64(1<<10 + rng.IntN(2<<20-1<<10))
		f, err := os.Create(s.path(id, transcriptFile))
		if err != nil {
			t.Fatal(err)
		}
		// Sparse: the store counts apparent sizes.
		if err := f.Truncate(size); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		transcriptBytes += size
		sess, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.recordUsage(sess); err != nil {
			t.Fatal(err)
		}
		beat()
		if err := s.Prune(DefaultKeepDays, true); err != nil {
			t.Fatal(err)
		}
		checkRetention(t, s, i, running)
	}

	// The usage ledger.
	path := filepath.Join(s.dir, usageFile)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > MaxUsageBytes {
		t.Errorf("usage ledger %d bytes", info.Size())
	}
	records, err := readUsage(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		if clk.now().Sub(r.Time) > UsageKeep {
			t.Errorf("usage record of %s ended %s ago", r.Session, clk.now().Sub(r.Time))
		}
	}
	if len(records) != steps {
		t.Errorf("usage ledger holds %d records, %d sessions ended", len(records), steps)
	}

	// Q7: what one session adds to audit.log. The host writes one
	// ai.usage line when a session ends, and one line per decision on a
	// request; a run also has its op line from the command Invoker.
	auditDir := t.TempDir()
	g, err := policy.NewGate(auditDir, config.Effective(&config.User{}, &config.Repo{}), "ai-host")
	if err != nil {
		t.Fatal(err)
	}
	sizeOf := func() int64 {
		info, err := os.Stat(filepath.Join(auditDir, "audit.log"))
		if err != nil {
			return 0
		}
		return info.Size()
	}
	before := sizeOf()
	g.AuditSession(policy.SessionAudit{Action: "ai.usage", Session: string(NewID()), Subject: "claude-code", Code: CodeEndTurn})
	usageLine := sizeOf() - before
	before = sizeOf()
	g.AuditSession(policy.SessionAudit{Class: policy.Local, Action: "ai.permission", Session: string(NewID()), Kind: string(KindPermission),
		ToolKind: "edit", Subject: "internal/app/task.go", Decision: "allow", Handler: HandlerRule, By: "policy"})
	decisionLine := sizeOf() - before
	lines := 0
	if f, err := os.Open(filepath.Join(auditDir, "audit.log")); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			lines++
		}
		_ = f.Close()
	}
	if lines != 2 || usageLine <= 0 || decisionLine <= 0 {
		t.Fatalf("audit.log: %d lines, usage %d bytes, decision %d bytes", lines, usageLine, decisionLine)
	}
	t.Logf("Q7: audit.log grows %d bytes per ended session (the ai.usage line) plus about %d bytes per audited request decision",
		usageLine, decisionLine)
	t.Logf("%d ended sessions, %d drafts, %d running over 30 simulated days; %d MiB of transcripts written (sparse)",
		endedN, draftsN, runningN, transcriptBytes>>20)
}

// checkRetention checks the store after a prune.
func checkRetention(t *testing.T, s *fileStore, step int, running []ID) {
	t.Helper()
	all, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	now := s.now()
	var ended, drafts int
	var bytes int64
	for _, sess := range all {
		if sess.State != StateEnded {
			continue
		}
		end := *sess.EndedAt
		if sess.IsDraft() {
			drafts++
			if now.Sub(end) > DraftKeep {
				t.Fatalf("step %d: draft %s ended %s ago", step, sess.ID, now.Sub(end))
			}
			continue
		}
		ended++
		bytes += dirSize(s.Dir(sess.ID))
		if now.Sub(end) > DefaultKeepDays*24*time.Hour {
			t.Fatalf("step %d: session %s ended %s ago", step, sess.ID, now.Sub(end))
		}
	}
	if ended > MaxEndedKept || bytes > MaxStoreBytes || drafts > MaxDraftsKept {
		t.Fatalf("step %d: %d ended sessions (%d MiB), %d drafts", step, ended, bytes>>20, drafts)
	}
	for _, id := range running {
		if !exists(s, id) {
			t.Fatalf("step %d: running session %s was pruned", step, id)
		}
	}
}
