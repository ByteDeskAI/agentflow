package aicompare

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// Phase 11 lane 11.10: P9.10 (a removed testing.lock does not end a
// compare whose tests run), P9.11 (a tampered record is listed invalid)
// and P9.12 (a record is checked against worktree.root).

func statusOf(t *testing.T, f *fixture, d Deps, ctx context.Context, id ID) (Compare, bool) {
	t.Helper()
	list, err := Status(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.ID == id {
			return c, true
		}
	}
	return Compare{}, false
}

func wantInvalid(t *testing.T, got Compare, ok bool, code string) {
	t.Helper()
	if !ok {
		t.Fatal("the record is not listed")
	}
	if got.State != StateInvalid || got.Code != code || len(got.Runs) != 0 || got.Common != "" || !got.CreatedAt.IsZero() {
		t.Errorf("listed as %+v, want only the ID, invalid and %s", got, code)
	}
}

func TestP911TamperedRecordListedInvalid(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	c := endedCompare(t, f, d)
	other := aisession.WithScope(f.ctx(aisession.RequesterPerson), filepath.Join(f.tmp, "other", ".git"))

	tamper(t, f, c.ID, 0, func(run map[string]any) { run["branch"] = "demo" })
	got, ok := statusOf(t, f, d, f.ctx(aisession.RequesterAgent), c.ID)
	wantInvalid(t, got, ok, CodeRecord)
	if _, ok := statusOf(t, f, d, other, c.ID); ok {
		t.Error("a refused record that names this repository is listed in another")
	}

	// A record that is not JSON names no repository: it is listed in every one.
	if err := os.WriteFile(recordPath(f.home, c.ID), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, ok = statusOf(t, f, d, f.ctx(aisession.RequesterAgent), c.ID)
	wantInvalid(t, got, ok, CodeRecord)
	got, ok = statusOf(t, f, d, other, c.ID)
	wantInvalid(t, got, ok, CodeRecord)

	// A link where the record belongs is invalid, not followed.
	real := filepath.Join(f.tmp, "real.json")
	if err := os.Rename(recordPath(f.home, c.ID), real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, recordPath(f.home, c.ID)); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	got, ok = statusOf(t, f, d, f.ctx(aisession.RequesterAgent), c.ID)
	wantInvalid(t, got, ok, CodeRecord)
	if _, err := PlanDiscard(f.ctx(aisession.RequesterPerson), d, c.ID); err == nil {
		t.Error("discard plans an invalid compare")
	}
	if len(f.git.removes) != 0 {
		t.Errorf("removed %v", f.git.removes)
	}
}

func TestP912RecordOutsideWorktreeRoot(t *testing.T) {
	f := newFixture(t)
	f.config("ai:\n  compare:\n    test_command: faketest\n")
	fakeProgram(t, f, "faketest", "touch ran-here")
	d := f.deps()
	c := endedCompare(t, f, d)
	person := f.ctx(aisession.RequesterPerson)

	refused := func(what string) {
		t.Helper()
		got, ok := statusOf(t, f, d, f.ctx(aisession.RequesterAgent), c.ID)
		wantInvalid(t, got, ok, CodeOutsideRoot)
		if _, err := PlanDiscard(person, d, c.ID); code(err) != CodeOutsideRoot {
			t.Errorf("%s: discard: %v", what, err)
		}
		if _, err := PlanTests(person, d, c.ID); code(err) != CodeOutsideRoot {
			t.Errorf("%s: tests: %v", what, err)
		}
		if _, err := RunTests(person, d, c.ID, nil); code(err) != CodeOutsideRoot {
			t.Errorf("%s: run tests: %v", what, err)
		}
		if len(f.git.removes) != 0 {
			t.Errorf("%s: removed %v", what, f.git.removes)
		}
	}

	// A run moved to the same compare path under another folder: the record
	// rule (validRuns) passes it, worktree.root does not.
	elsewhere := filepath.Join(f.tmp, "elsewhere", filepath.Base(f.repo), "compare", string(c.ID), runDir(c.ID, c.Runs[0].Harness))
	if err := os.MkdirAll(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	orig := c.Runs[0].Worktree
	tamper(t, f, c.ID, 0, func(run map[string]any) { run["worktree"] = elsewhere })
	refused("a run under another folder")
	for _, r := range []string{orig, elsewhere} {
		if _, err := os.Stat(filepath.Join(r, "ran-here")); err == nil {
			t.Errorf("a test ran in %s", r)
		}
	}
	tamper(t, f, c.ID, 0, func(run map[string]any) { run["worktree"] = orig })

	// worktree.root changed after the compare started.
	f.root = filepath.Join(f.tmp, "new-root")
	f.config("ai:\n  compare:\n    test_command: faketest\n")
	refused("worktree.root changed")

	// Set back, the compare is valid again.
	f.root = filepath.Join(f.tmp, "worktrees")
	f.config("ai:\n  compare:\n    test_command: faketest\n")
	if got, _ := statusOf(t, f, d, f.ctx(aisession.RequesterAgent), c.ID); got.State != StateEnded {
		t.Errorf("state after worktree.root is set back: %s", got.State)
	}
	if _, err := PlanDiscard(person, d, c.ID); err != nil {
		t.Errorf("discard after worktree.root is set back: %v", err)
	}
}

// A removed or replaced testing.lock leaves the compare testing while the
// process that runs its tests lives; then the tests end it as usual.
func TestP910RemovedTestingLock(t *testing.T) {
	f := newFixture(t)
	f.config("ai:\n  compare:\n    test_command: faketest\n")
	fakeProgram(t, f, "faketest", "echo ran")
	d := f.deps()
	c := endedCompare(t, f, d)
	person := f.ctx(aisession.RequesterPerson)
	calls, inside := 0, false
	var seen []State
	d.TestEnv = func(ctx context.Context, id ID, harness, common string) ([]string, []string, error) {
		calls++
		if calls > 1 && !inside { // the plan's call comes before the lock
			inside = true
			defer func() { inside = false }()
			lock := testingLock(f.home, id)
			if err := os.Remove(lock); err != nil {
				t.Errorf("remove the lock: %v", err)
			}
			got, err := d.load(person, id)
			if err != nil {
				t.Fatal(err)
			}
			seen = append(seen, got.State)
			if err := os.WriteFile(lock, nil, 0o600); err != nil { // a fresh, unlocked file
				t.Fatal(err)
			}
			got, err = d.load(person, id)
			if err != nil {
				t.Fatal(err)
			}
			seen = append(seen, got.State)
			if _, err := PlanTests(person, d, id); code(err) != CodeNotEnded {
				t.Errorf("tests while tests run: %v", err)
			}
			if _, err := PlanDiscard(person, d, id); code(err) != aisession.RefuseRunning {
				t.Errorf("discard while tests run: %v", err)
			}
		}
		return []string{"PATH=" + filepath.Join(f.tmp, "bin")}, []string{filepath.Join(f.tmp, "bin")}, nil
	}
	got, err := RunTests(person, d, c.ID, nil)
	if err != nil || got.State != StateDone {
		t.Fatalf("run: %s %v", got.State, err)
	}
	for _, s := range seen {
		if s != StateTesting {
			t.Errorf("states while the tests ran: %v", seen)
			break
		}
	}
	if len(seen) == 0 {
		t.Fatal("no run's test environment was asked for")
	}
	if after := mustLoad(t, f, c.ID); after.TestingPID != 0 || after.TestingUntil != nil {
		t.Errorf("the testing process is still named: %d %v", after.TestingPID, after.TestingUntil)
	}
}

// A crash with the lock file removed still ends the compare again: the
// recorded process is gone, or its time limit passed.
func TestP910CrashWithoutLockSettles(t *testing.T) {
	gone := exec.Command(os.Args[0], "-test.run=^$")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(5 * time.Minute) // within what RunTests sets for two runs
	past := time.Now().Add(-time.Minute)
	forever := time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	// Past what RunTests could set: two runs of the default limit plus a
	// minute each, and an hour more.
	beyond := time.Now().Add(2*(DefaultTestTimeout+time.Minute) + time.Hour)
	cases := map[string]func(c *Compare){
		"process gone":      func(c *Compare) { c.TestingPID, c.TestingUntil = gone.Process.Pid, &future },
		"time limit passed": func(c *Compare) { c.TestingPID, c.TestingUntil = os.Getpid(), &past },
		"no process named":  func(c *Compare) { c.TestingPID, c.TestingUntil = 0, nil },
		// A record a harness forged: init is alive for ever, and a limit no
		// test run sets.
		"forged: pid 1":           func(c *Compare) { c.TestingPID, c.TestingUntil = 1, &future },
		"forged: limit far ahead": func(c *Compare) { c.TestingPID, c.TestingUntil = os.Getpid(), &forever },
		"forged: past the span":   func(c *Compare) { c.TestingPID, c.TestingUntil = os.Getpid(), &beyond },
		"alive, within time":      nil,
	}
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			d := f.deps()
			c := endedCompare(t, f, d)
			if _, err := update(f.home, c.ID, func(x *Compare) error {
				x.State = StateTesting
				if set != nil {
					set(x)
				} else {
					x.TestingPID, x.TestingUntil = os.Getpid(), &future
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(testingLock(f.home, c.ID))
			got, err := d.load(f.ctx(aisession.RequesterPerson), c.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := StateEnded
			if set == nil {
				want = StateTesting
			}
			if got.State != want {
				t.Errorf("state %s, want %s", got.State, want)
			}
		})
	}
}

// Discard holds the testing lock while it removes: it refuses while
// another process holds it, and removes nothing.
func TestDiscardHoldsTheTestingLock(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	c := endedCompare(t, f, d)
	person := f.ctx(aisession.RequesterPerson)
	p, err := PlanDiscard(person, d, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	release, ok, err := holdTesting(f.home, c.ID)
	if err != nil || !ok {
		t.Fatalf("hold: %v %v", ok, err)
	}
	if _, err := Discard(person, d, c.ID, p); code(err) != aisession.RefuseRunning {
		t.Errorf("discard while the lock is held: %v", err)
	}
	if len(f.git.removes) != 0 {
		t.Errorf("removed %v", f.git.removes)
	}
	release()
	if _, err := Discard(person, d, c.ID, p); err != nil {
		t.Fatalf("discard: %v", err)
	}
	if exists(f.home, c.ID) {
		t.Error("the record is kept")
	}
}
