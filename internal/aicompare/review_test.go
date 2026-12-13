package aicompare

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// tamper rewrites run i of the stored record with fn, as a same-user
// process (a run's harness) could.
func tamper(t *testing.T, f *fixture, id ID, i int, fn func(run map[string]any)) {
	t.Helper()
	b, err := os.ReadFile(recordPath(f.home, id))
	if err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	fn(rec["runs"].([]any)[i].(map[string]any))
	if b, err = json.Marshal(rec); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(recordPath(f.home, id), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A record whose run names another worktree, branch or harness is refused
// before discard removes, or tests run in, what it names.
func TestTamperedRecordIsRefused(t *testing.T) {
	cases := map[string]func(f *fixture, run map[string]any){
		"the person's task worktree and branch": func(f *fixture, run map[string]any) { run["worktree"], run["branch"] = f.wt, "demo" },
		"the primary checkout":                  func(f *fixture, run map[string]any) { run["worktree"] = f.repo },
		"another branch":                        func(_ *fixture, run map[string]any) { run["branch"] = "demo" },
		"a bad harness":                         func(_ *fixture, run map[string]any) { run["harness"] = "../x" },
		"a worktree not clean": func(_ *fixture, run map[string]any) {
			run["worktree"] = run["worktree"].(string) + "/../" + filepath.Base(run["worktree"].(string))
		},
	}
	for name, fn := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.config("ai:\n  compare:\n    test_command: faketest\n")
			fakeProgram(t, f, "faketest", "touch ran-here")
			d := f.deps()
			c := endedCompare(t, f, d)
			tamper(t, f, c.ID, 0, func(run map[string]any) { fn(f, run) })
			person := f.ctx(aisession.RequesterPerson)
			if _, err := PlanDiscard(person, d, c.ID); code(err) != CodeRecord {
				t.Errorf("discard: %v", err)
			}
			if _, err := PlanTests(person, d, c.ID); code(err) != CodeRecord {
				t.Errorf("tests: %v", err)
			}
			if _, err := RunTests(person, d, c.ID, nil); code(err) != CodeRecord {
				t.Errorf("run tests: %v", err)
			}
			if _, err := os.Stat(filepath.Join(f.repo, "ran-here")); err == nil {
				t.Error("the test command ran in the primary checkout")
			}
			if len(f.git.removes) != 0 {
				t.Errorf("removed %v", f.git.removes)
			}
		})
	}
}

// A run's worktree replaced by a link to another folder is refused, though
// its path still ends in compare/<id>/<harness>.
func TestLinkedWorktreeIsRefused(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	c := endedCompare(t, f, d)
	wt := c.Runs[0].Worktree
	if err := os.Rename(wt, wt+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.wt, wt); err != nil {
		t.Fatal(err)
	}
	if _, err := PlanDiscard(f.ctx(aisession.RequesterPerson), d, c.ID); code(err) != CodeRecord {
		t.Errorf("discard through a link: %v", err)
	}
}

// Cancel and reconcile act only on sessions whose record names the
// compare: a run's session ID pointed at another session is left alone.
func TestCancelActsOnTheComparesSessionsOnly(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	c := startOK(t, f, d)
	other := aisession.Session{ID: aisession.NewID(), Harness: "editor", State: aisession.StateRunning, Compare: "aic_ffffffffffffffff"}
	f.mgr.sessions[other.ID] = other
	tamper(t, f, c.ID, 0, func(run map[string]any) { run["session"] = string(other.ID) })
	if _, err := Cancel(f.ctx(aisession.RequesterPerson), d, c.ID); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(f.mgr.cancelled, other.ID) {
		t.Error("cancelled a session of another compare")
	}
	if !slices.Contains(f.mgr.cancelled, c.Runs[1].Session) {
		t.Error("the compare's own session was not cancelled")
	}
	// reconcile finishes no run from another compare's ended session.
	f.mgr.end(other.ID, aisession.CodeEndTurn)
	got := d.reconcile(f.ctx(aisession.RequesterPerson), mustLoad(t, f, c.ID))
	if got.Runs[0].Code != "" {
		t.Errorf("reconcile finished run 0 from another compare's session: %+v", got.Runs[0])
	}
}

// A group start that fails part way keeps the sessions it launched in the
// record and cancels them; discard refuses while one has not ended,
// including a session of the compare the record does not name.
func TestPartialGroupStartIsRecordedAndCancelled(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	f.mgr.partial = errors.New("the second host does not start")
	c, err := Start(f.ctx(aisession.RequesterPerson), d, f.request("editor", "editor2"))
	if err == nil || c.State != StateFailed {
		t.Fatalf("start: %+v %v", c, err)
	}
	if c.Runs[0].Session == "" || c.Runs[1].Session == "" {
		t.Fatalf("sessions not recorded: %+v", c.Runs)
	}
	if !slices.Contains(f.mgr.cancelled, c.Runs[0].Session) {
		t.Error("the launched session was not cancelled")
	}
	if slices.Contains(f.mgr.cancelled, c.Runs[1].Session) {
		t.Error("cancelled a session that had already ended")
	}
	person := f.ctx(aisession.RequesterPerson)
	if _, err := PlanDiscard(person, d, c.ID); code(err) != aisession.RefuseRunning {
		t.Errorf("discard while the launched session cancels: %v", err)
	}
	f.mgr.end(c.Runs[0].Session, aisession.CodeCancelled)
	// A session of this compare that the record does not name.
	stray := aisession.Session{ID: aisession.NewID(), Harness: "editor", State: aisession.StateRunning, Compare: string(c.ID)}
	f.mgr.sessions[stray.ID] = stray
	if _, err := PlanDiscard(person, d, c.ID); code(err) != aisession.RefuseRunning {
		t.Errorf("discard while an unrecorded session runs: %v", err)
	}
	if _, err := Cancel(person, d, c.ID); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.mgr.cancelled, stray.ID) {
		t.Error("ai cancel did not reach the unrecorded session")
	}
	f.mgr.end(stray.ID, aisession.CodeCancelled)
	if _, err := PlanDiscard(person, d, c.ID); err != nil {
		t.Errorf("discard once every session ended: %v", err)
	}
}

// An account home that does not exist yet is an empty layer: a test
// command only the session home sets is refused.
func TestMissingAccountHomeIsAnEmptyLayer(t *testing.T) {
	f := newFixture(t)
	f.config("ai:\n  compare:\n    test_command: faketest\n")
	fakeProgram(t, f, "faketest", "echo ran")
	d := f.deps()
	c := endedCompare(t, f, d)
	d.AccountHome = filepath.Join(f.tmp, "no-such-agentflow-home")
	if _, err := PlanTests(f.ctx(aisession.RequesterPerson), d, c.ID); code(err) != aisession.RefuseTestCommandAccount {
		t.Errorf("account home missing: %v", err)
	}
}

// The test PATH drops entries inside the compare's repository: its
// primary checkout, the worktree it started from and each run's worktree.
func TestTestPATHDropsTheComparesRepository(t *testing.T) {
	f := newFixture(t)
	fakeProgram(t, f, "faketest", "echo ran")
	d := f.deps()
	d.TestEnv = nil
	c := endedCompare(t, f, d)
	var dirs []string
	for _, dir := range []string{filepath.Join(f.repo, "tools"), filepath.Join(f.wt, "bin"), filepath.Join(c.Runs[1].Worktree, "bin")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, dir)
	}
	path := os.Getenv("PATH")
	for _, dir := range dirs {
		path = dir + string(os.PathListSeparator) + path
	}
	t.Setenv("PATH", path)
	_, got, err := d.testEnv(f.ctx(aisession.RequesterPerson), c.ID, c.Runs[0].Harness, c.Common)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		if slices.Contains(got, dir) {
			t.Errorf("the test PATH keeps %s", dir)
		}
	}
}

// Tests run only for a compare a person started (agent_compare), from
// ai compare test and from the foreground flow alike: both plan here.
func TestAgentStartedCompareRunsNoTests(t *testing.T) {
	f := newFixture(t)
	f.config("ai:\n  compare:\n    test_command: faketest\n")
	fakeProgram(t, f, "faketest", "touch ran-here")
	d := f.deps()
	c := endedCompare(t, f, d)
	if _, err := update(f.home, c.ID, func(x *Compare) error {
		x.StartedBy = aisession.Requester{Kind: aisession.RequesterAgent, Surface: aisession.SurfaceMCP}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	person := f.ctx(aisession.RequesterPerson)
	if _, err := PlanTests(person, d, c.ID); code(err) != CodeAgentCompare {
		t.Errorf("plan: %v", err)
	}
	if _, err := RunTests(person, d, c.ID, nil); code(err) != CodeAgentCompare {
		t.Errorf("run: %v", err)
	}
	for _, r := range c.Runs {
		if _, err := os.Stat(filepath.Join(r.Worktree, "ran-here")); err == nil {
			t.Errorf("a test ran in %s", r.Worktree)
		}
	}
}

// A compare left testing by a crash (its testing lock free) is ended
// again: its tests can run and it can be discarded. While a process holds
// the lock it stays testing.
func TestCrashedTestingEndsAgain(t *testing.T) {
	f := newFixture(t)
	f.config("ai:\n  compare:\n    test_command: faketest\n")
	fakeProgram(t, f, "faketest", "echo ran")
	d := f.deps()
	c := endedCompare(t, f, d)
	person := f.ctx(aisession.RequesterPerson)

	release, ok, err := holdTesting(f.home, c.ID)
	if err != nil || !ok {
		t.Fatalf("hold: %v %v", ok, err)
	}
	if _, err := update(f.home, c.ID, func(x *Compare) error { x.State = StateTesting; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := PlanTests(person, d, c.ID); code(err) != CodeNotEnded {
		t.Errorf("tests while another process tests: %v", err)
	}
	if _, err := PlanDiscard(person, d, c.ID); code(err) != aisession.RefuseRunning {
		t.Errorf("discard while another process tests: %v", err)
	}
	release() // the testing process crashed

	if _, err := PlanTests(person, d, c.ID); err != nil {
		t.Errorf("tests after the crash: %v", err)
	}
	if got := mustLoad(t, f, c.ID); got.State != StateEnded {
		t.Errorf("state after the crash: %s", got.State)
	}
	got, err := RunTests(person, d, c.ID, nil)
	if err != nil || got.State != StateDone {
		t.Fatalf("run: %+v %v", got.State, err)
	}
	if _, err := PlanDiscard(person, d, c.ID); err != nil {
		t.Errorf("discard after the tests: %v", err)
	}
}

// RunTests holds the testing lock while the tests run.
func TestRunTestsHoldsTheTestingLock(t *testing.T) {
	f := newFixture(t)
	f.config("ai:\n  compare:\n    test_command: faketest\n")
	fakeProgram(t, f, "faketest", "echo ran")
	d := f.deps()
	c := endedCompare(t, f, d)
	var held []bool
	d.TestEnv = func(ctx context.Context, id ID, harness, common string) ([]string, []string, error) {
		held = append(held, testingHeld(f.home, id))
		return []string{"PATH=" + filepath.Join(f.tmp, "bin")}, []string{filepath.Join(f.tmp, "bin")}, nil
	}
	if _, err := RunTests(f.ctx(aisession.RequesterPerson), d, c.ID, nil); err != nil {
		t.Fatal(err)
	}
	// The first call is the plan's, before the lock; each run's call holds it.
	if len(held) != 1+len(c.Runs) || held[0] || slices.Contains(held[1:], false) {
		t.Errorf("held %v", held)
	}
	if testingHeld(f.home, c.ID) {
		t.Error("the lock is still held after the tests")
	}
}

func mustLoad(t *testing.T, f *fixture, id ID) Compare {
	t.Helper()
	c, err := Load(f.home, id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// The test confirmation names every worktree the command runs in.
func TestTestPlanNamesEveryWorktree(t *testing.T) {
	f := newFixture(t)
	f.config("ai:\n  compare:\n    test_command: faketest\n")
	fakeProgram(t, f, "faketest", "echo ran")
	d := f.deps()
	c := endedCompare(t, f, d)
	p, err := PlanTests(f.ctx(aisession.RequesterPerson), d, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, r := range c.Runs {
		want = append(want, tildePath(r.Worktree))
	}
	if !slices.Equal(p.Worktrees, want) {
		t.Errorf("worktrees %v, want %v", p.Worktrees, want)
	}
}

// A missing account home is no layer for max_running, as in the session
// layer: a 3-harness compare under this home's raised limit plans.
func TestMissingAccountHomeKeepsThisHomesLimit(t *testing.T) {
	f := newFixture(t)
	f.config("ai:\n  sessions:\n    max_running: 4\n")
	d := f.deps()
	d.AccountHome = filepath.Join(f.tmp, "no-such-agentflow-home")
	if _, err := PlanCompare(f.ctx(aisession.RequesterPerson), d, f.request("editor", "editor2", "editor3")); err != nil {
		t.Errorf("plan: %v", err)
	}
}
