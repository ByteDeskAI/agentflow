package aicompare

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// endedCompare starts a compare and ends both runs.
func endedCompare(t *testing.T, f *fixture, d Deps) Compare {
	t.Helper()
	c := startOK(t, f, d)
	for _, r := range c.Runs {
		Finish(context.Background(), d, f.mgr.end(r.Session, aisession.CodeEndTurn))
	}
	got, err := Load(f.home, c.ID)
	if err != nil || got.State != StateEnded {
		t.Fatalf("%+v %v", got, err)
	}
	return got
}

// fakeProgram writes an executable script in the test's temporary folder
// and makes that folder the whole PATH, with links to the few system
// programs the scripts and the fixture use: no real test command runs, and
// a test binary's session PATH holds only temporary entries.
func fakeProgram(t *testing.T, f *fixture, name, body string) {
	t.Helper()
	bin := filepath.Join(f.tmp, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"grep", "sleep", "touch"} {
		if p, err := exec.LookPath(tool); err == nil {
			_ = os.Symlink(p, filepath.Join(bin, tool))
		}
	}
	// A copy of git itself: a test binary's session PATH accepts a program
	// only when its resolved target is in the temporary directory.
	if p, err := exec.LookPath("git"); err == nil {
		if out, err := exec.Command("git", "--exec-path").Output(); err == nil {
			if core := filepath.Join(strings.TrimSpace(string(out)), "git"); fileExists(core) {
				p = core // not a launcher shim such as macOS's /usr/bin/git
			}
		}
		if real, err := filepath.EvalSymlinks(p); err == nil {
			if b, err := os.ReadFile(real); err == nil {
				_ = os.WriteFile(filepath.Join(bin, "git"), b, 0o700)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
}

func TestCompareTestsPersonOnly(t *testing.T) {
	f := newFixture(t)
	f.config("ai:\n  compare:\n    test_command: faketest --flag\n")
	fakeProgram(t, f, "faketest", `if grep -q editor2 notes.txt; then echo "fail $1 $AGENTFLOW_SESSION_REPO $SECRET"; exit 3; fi; echo "ok $1 $AGENTFLOW_SESSION_REPO $SECRET"`)
	t.Setenv("SECRET", "leaked")
	d := f.deps()
	c := endedCompare(t, f, d)
	for _, r := range c.Runs {
		if err := os.WriteFile(filepath.Join(r.Worktree, "notes.txt"), []byte(r.Harness+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{aisession.RequesterAgent, aisession.RequesterSession} {
		if _, err := RunTests(f.ctx(kind), d, c.ID, nil); code(err) != CodeNeedsPerson {
			t.Errorf("%s: %v", kind, err)
		}
	}
	// A person in the console is no person at a terminal.
	console := aisession.WithScope(aisession.WithRequester(context.Background(), aisession.Requester{Kind: aisession.RequesterPerson, Surface: aisession.SurfaceConsole}), f.common())
	if _, err := RunTests(console, d, c.ID, nil); code(err) != CodeNeedsPerson {
		t.Errorf("console: %v", err)
	}
	if got, _ := Load(f.home, c.ID); got.Runs[0].Test != nil {
		t.Fatal("a refused call ran a test")
	}
	var progress strings.Builder
	got, err := RunTests(f.ctx(aisession.RequesterPerson), d, c.ID, &progress)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateDone {
		t.Errorf("state %s", got.State)
	}
	if r := got.Runs[0].Test; r == nil || r.Code != TestPassed || r.RanBy.Kind != aisession.RequesterPerson || r.Argv[1] != "--flag" {
		t.Errorf("run 0 %+v", r)
	}
	if r := got.Runs[1].Test; r == nil || r.Code != TestFailed || r.Exit != 3 {
		t.Errorf("run 1 %+v", r)
	}
	v, _ := Show(f.ctx(aisession.RequesterAgent), d, c.ID)
	out := v.Shown[0].TestOutput
	if !strings.Contains(out, "ok --flag "+f.common()) || strings.Contains(out, "leaked") {
		t.Errorf("output %q", out)
	}
	if !strings.Contains(progress.String(), "editor2: failed") {
		t.Errorf("progress %q", progress.String())
	}
	checkPrivate(t, Dir(f.home, c.ID))
}

func TestCompareTestRefusals(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	c := startOK(t, f, d)
	person := f.ctx(aisession.RequesterPerson)
	f.config("ai:\n  compare:\n    test_command: faketest\n")
	fakeProgram(t, f, "faketest", "exit 0")
	if _, err := RunTests(person, d, c.ID, nil); code(err) != CodeNotEnded {
		t.Errorf("running: %v", err)
	}
	for _, r := range c.Runs {
		Finish(context.Background(), d, f.mgr.end(r.Session, aisession.CodeEndTurn))
	}
	for cmd, want := range map[string]string{
		"":                      CodeNoTestCommand,
		"sudo make":             CodeTestCommand,
		"agentflow commit":      CodeTestCommand,
		"missing-program-x":     CodeTestCommand,
		"/bin/echo hi":          aisession.RefuseTestGuard, // outside the temporary directory
		"faketest ../elsewhere": "",
	} {
		extra := ""
		if cmd != "" {
			extra = "ai:\n  compare:\n    test_command: " + cmd + "\n"
		}
		f.config(extra)
		if _, err := PlanTests(person, d, c.ID); code(err) != want {
			t.Errorf("%q: %v, want %q", cmd, err, want)
		}
	}
	f.config("ai:\n  compare:\n    test_command: faketest\n")
	d.Forbidden = func(line string) string {
		if strings.Contains(line, "faketest") {
			return "planted"
		}
		return ""
	}
	if _, err := PlanTests(person, d, c.ID); code(err) != CodeTestCommand {
		t.Errorf("forbidden: %v", err)
	}
}

func TestTestTimeoutKillsTheGroup(t *testing.T) {
	f := newFixture(t)
	marker := filepath.Join(f.tmp, "child-ran")
	fakeProgram(t, f, "slowtest", "(sleep 2; touch "+marker+") & sleep 30")
	tmp := filepath.Join(f.tmp, "term")
	if err := os.MkdirAll(filepath.Join(tmp, "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	env, path, err := aisession.TerminalEnv(context.Background(), tmp, f.common(), nil)
	if err != nil {
		t.Fatal(err)
	}
	prog, err := lookProgram("slowtest", f.wt, path)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	res, _ := runTest(context.Background(), prog, []string{"slowtest"}, f.wt, env, 300*time.Millisecond)
	if res.Code != TestTimeout || time.Since(start) > 10*time.Second {
		t.Fatalf("%+v after %s", res, time.Since(start))
	}
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Error("the test's child outlived the time limit")
	}
}

func TestTailBufferKeepsTheEnd(t *testing.T) {
	b := &tailBuffer{max: 8}
	_, _ = b.Write([]byte("0123456789"))
	_, _ = b.Write([]byte("abc"))
	if b.String() != "56789abc" || b.total != 13 {
		t.Errorf("%q %d", b.String(), b.total)
	}
}

func TestDiscardListsLoss(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	c := startOK(t, f, d)
	person := f.ctx(aisession.RequesterPerson)
	if _, err := PlanDiscard(f.ctx(aisession.RequesterAgent), d, c.ID); code(err) != CodeNeedsPerson {
		t.Errorf("agent: %v", err)
	}
	if _, err := PlanDiscard(person, d, c.ID); code(err) != aisession.RefuseRunning {
		t.Errorf("running: %v", err)
	}
	for _, r := range c.Runs {
		_ = os.WriteFile(filepath.Join(r.Worktree, "left.txt"), []byte("x"), 0o600)
		Finish(context.Background(), d, f.mgr.end(r.Session, aisession.CodeEndTurn))
	}
	// A listing that refuses removes nothing (ADR "Phase 9 discard", 1).
	f.git.refuseGit = "git_include"
	if _, err := PlanDiscard(person, d, c.ID); code(err) != "git_include" {
		t.Errorf("refused listing: %v", err)
	}
	if len(f.git.removes) != 0 {
		t.Fatalf("removed %v after a refused listing", f.git.removes)
	}
	f.git.refuseGit = ""
	p, err := PlanDiscard(person, d, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Worktrees) != 2 || len(p.Worktrees[0].Loss.Untracked) != 1 || p.Worktrees[0].Loss.Untracked[0] != "left.txt" {
		t.Fatalf("plan %+v", p)
	}
	if _, err := Discard(f.ctx(aisession.RequesterAgent), d, c.ID, p); code(err) != CodeNeedsPerson {
		t.Errorf("agent discard: %v", err)
	}
	f.events = nil
	res, err := Discard(person, d, c.ID, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 2 || len(f.git.removes) != 2 {
		t.Errorf("removed %v", res)
	}
	if _, err := os.Stat(Dir(f.home, c.ID)); !os.IsNotExist(err) {
		t.Errorf("the record is still there: %v", err)
	}
	if len(f.events) != 1 || !strings.Contains(string(f.events[0].Payload), `"discarded"`) || f.events[0].Worktree != "wt1" {
		t.Errorf("events %v", f.events)
	}
	for _, r := range c.Runs {
		if out := git(t, f.repo, "branch", "--list", r.Branch); out != "" {
			t.Errorf("branch %s kept", r.Branch)
		}
	}
}

// The test command's boundary check resolves folders through SafeGit, never
// plain git.
func TestTestBoundaryResolvesThroughSafeGit(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	r, ok := d.resolver(context.Background())(f.wt)
	if !ok || r.CommonDir != f.common() || r.Dir != f.wt {
		t.Fatalf("resolved %+v %v", r, ok)
	}
	want := []string{f.wt + ": rev-parse --path-format=absolute --git-common-dir", f.wt + ": rev-parse --show-toplevel"}
	if !slices.Equal(f.git.calls, want) {
		t.Errorf("calls %v", f.git.calls)
	}
	f.git.refuseGit = "git_include"
	if _, ok := d.resolver(context.Background())(f.repo); ok {
		t.Error("a refused listing resolved a repository")
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
