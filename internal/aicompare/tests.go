package aicompare

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/config"
)

// CodeNoTestCommand: ai compare test with no ai.compare.test_command set.
const CodeNoTestCommand = "no_test_command"

// mayRunTests: only a person at a terminal runs tests (owner decision 4).
// The command layer applies the person rules first (no agent environment,
// a terminal on standard input, --yes ignored); this is the last check.
func mayRunTests(ctx context.Context) bool {
	r, ok := aisession.RequesterFrom(ctx)
	return ok && r.Kind == aisession.RequesterPerson && r.Surface == aisession.SurfaceTerminal
}

// inScope reports whether c belongs to the caller's repository.
func inScope(ctx context.Context, c Compare) bool {
	scope, ok := aisession.ScopeFrom(ctx)
	return ok && sameDir(scope, c.Common)
}

// TestPlan is what ai compare test shows before it asks.
type TestPlan struct {
	Compare   ID            `json:"compare"`
	Argv      []string      `json:"argv"`
	Program   string        `json:"program"` // resolved, "~/..."
	Timeout   time.Duration `json:"timeout"`
	Worktrees []string      `json:"worktrees"` // "~/...", in the order they run
}

type testRun struct {
	plan    TestPlan
	c       Compare
	argv    []string
	program string
	timeout time.Duration
}

// PlanTests runs every check of ai compare test and returns what will run.
func PlanTests(ctx context.Context, d Deps, id ID) (TestPlan, error) {
	t, err := d.planTests(ctx, id)
	if err != nil {
		return TestPlan{}, err
	}
	return t.plan, nil
}

func (d Deps) planTests(ctx context.Context, id ID) (*testRun, error) {
	if !mayRunTests(ctx) {
		return nil, refuse(CodeNeedsPerson, "Only you, at your own terminal, run a compare's tests.", "Run agentflow ai compare test "+string(id)+" in your own terminal.")
	}
	c, err := d.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if c.StartedBy.Kind != aisession.RequesterPerson {
		return nil, refuse(CodeAgentCompare, "Compare "+string(id)+" was started by an agent; tests run only for a compare you started.",
			"Start the compare yourself with agentflow ai compare.")
	}
	switch c.State {
	case StateEnded, StateDone:
	default:
		return nil, refuse(CodeNotEnded, "Compare "+string(id)+" is "+string(c.State)+"; tests run only once every run has ended.", "Follow it with agentflow ai compare status "+string(id)+".")
	}
	user, account, err := d.layers()
	if err != nil {
		return nil, err
	}
	if ctx, err = d.safeCtx(ctx, c.From); err != nil {
		return nil, err
	}
	argv, timeout, err := testSettings(user, account)
	if err != nil {
		return nil, err
	}
	if len(argv) == 0 {
		return nil, refuse(CodeNoTestCommand, "No test command is set.", "Set ai.compare.test_command in your own settings (agentflow config).")
	}
	line := strings.Join(argv, " ")
	// NeverList reads simple commands, which drop a leading sudo; the
	// session chain checks the program apart, and so does this.
	if privileged(argv[0]) {
		return nil, refuse(CodeTestCommand, "The test command runs with other rights ("+aisession.Visible(argv[0], 64)+").", "")
	}
	if why := aisession.NeverList(line); why != "" {
		return nil, refuse(CodeTestCommand, "The test command is refused by the session never-list ("+why+").", "")
	}
	if d.Forbidden != nil {
		if why := d.Forbidden(line); why != "" {
			return nil, refuse(CodeTestCommand, "The test command is refused: "+why, "")
		}
	}
	_, path, err := d.testEnv(ctx, c.ID, c.Runs[0].Harness, c.Common)
	if err != nil {
		return nil, err
	}
	program, err := lookProgram(argv[0], c.Runs[0].Worktree, path)
	if err != nil {
		return nil, err
	}
	if privileged(program) {
		return nil, refuse(CodeTestCommand, "The test program runs with other rights.", "")
	}
	t := &testRun{c: c, argv: argv, program: program, timeout: timeout,
		plan: TestPlan{Compare: id, Argv: argv, Program: tildePath(program), Timeout: timeout}}
	for _, r := range c.Runs {
		ck := &boundary.Checker{Home: boundary.Repo{CommonDir: c.Common, Dir: r.Worktree}, Cwd: r.Worktree,
			Resolve: d.resolver(ctx), Getenv: func(string) string { return "" }}
		if ref := ck.Check(line); ref != nil {
			return nil, refuse(CodeTestCommand, "The test command acts on another repository: "+ref.Command, "")
		}
		t.plan.Worktrees = append(t.plan.Worktrees, tildePath(r.Worktree))
	}
	return t, nil
}

// resolver is boundary.GitResolver through SafeGit: the worktree a harness
// wrote into may hold git configuration that plain git would act on. It
// reads no remote (remote get-url is not a safe command), so repositories
// are told apart by their common git directory alone.
func (d Deps) resolver(ctx context.Context) boundary.Resolver {
	g := d.git()
	cache := map[string]boundary.Repo{}
	return func(dir string) (boundary.Repo, bool) {
		if r, ok := cache[dir]; ok {
			return r, r.CommonDir != ""
		}
		var r boundary.Repo
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			common, err := g.SafeGit(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
			if common = strings.TrimSpace(common); err == nil && common != "" {
				r.CommonDir = resolved(common)
				if top, err := g.SafeGit(ctx, dir, "rev-parse", "--show-toplevel"); err == nil {
					r.Dir = resolved(strings.TrimSpace(top))
				}
			}
		}
		cache[dir] = r
		return r, r.CommonDir != ""
	}
}

// RunTests runs the test command in each run's worktree in turn, each in
// its own process group, killed at the time limit or when ctx ends
// (Ctrl-C). The output tail is sanitized and kept in runs/<harness>.test.
// progress, when set, gets one line per run.
func RunTests(ctx context.Context, d Deps, id ID, progress io.Writer) (Compare, error) {
	t, err := d.planTests(ctx, id)
	if err != nil {
		return Compare{}, err
	}
	by, _ := aisession.RequesterFrom(ctx)
	// The testing lock is held until the tests end; a crash frees it, and
	// load then ends the compare again (settle). The record also names this
	// process, so a removed lock file does not end it early.
	release, ok, err := holdTesting(d.Home, id)
	if err != nil {
		return Compare{}, err
	}
	if !ok {
		return Compare{}, refuse(CodeNotEnded, "The tests of compare "+string(id)+" are running.", "Follow them with agentflow ai compare status "+string(id)+".")
	}
	defer release()
	c, err := update(d.Home, id, func(c *Compare) error {
		if c.State != StateEnded && c.State != StateDone {
			return refuse(CodeNotEnded, "Compare "+string(id)+" is "+string(c.State)+".", "")
		}
		c.State = StateTesting
		// The tests end by every run's time limit; the WaitDelay and a
		// minute's margin cover the kills and the record writes.
		until := d.now().Add(time.Duration(len(c.Runs)) * (t.timeout + time.Minute)) // testingSpan
		c.TestingPID, c.TestingUntil = os.Getpid(), &until
		for i := range c.Runs {
			c.Runs[i].Test = nil
		}
		return nil
	})
	if err != nil {
		return Compare{}, err
	}
	d.emit(ctx, c, c.State)
	for i, r := range t.c.Runs {
		if ctx.Err() != nil {
			break
		}
		env, _, err := d.testEnv(ctx, id, r.Harness, c.Common)
		var res Test
		var tail string
		if err != nil {
			res = Test{Argv: t.argv, Code: TestRefused, Exit: -1}
		} else {
			res, tail = runTest(ctx, t.program, t.argv, r.Worktree, env, t.timeout)
		}
		if ctx.Err() != nil && res.Code != TestTimeout {
			break // interrupted: this run's result is not kept
		}
		res.RanBy, res.At = by, d.now()
		if validHarness(r.Harness) {
			_ = writeFile(RunFile(d.Home, id, r.Harness, "test"), []byte(tail))
		}
		if progress != nil {
			fmt.Fprintf(progress, "%s: %s (exit %d, %s)\n", r.Harness, res.Code, res.Exit, time.Duration(res.DurationMS)*time.Millisecond)
		}
		if c, err = update(d.Home, id, func(c *Compare) error { c.Runs[i].Test = &res; return nil }); err != nil {
			return Compare{}, err
		}
	}
	final := StateDone
	if ctx.Err() != nil {
		final = StateEnded
	}
	c, err = update(d.Home, id, func(c *Compare) error {
		c.State, c.TestingPID, c.TestingUntil = final, 0, nil
		return nil
	})
	if err != nil {
		return Compare{}, err
	}
	d.emit(ctx, c, c.State)
	if final != StateDone {
		return c, ctx.Err()
	}
	return c, nil
}

// runTest runs one test: no shell, in its own process group, with the
// fixed environment, killed at the time limit or when ctx ends.
func runTest(ctx context.Context, program string, argv []string, dir string, env []string, timeout time.Duration) (Test, string) {
	res := Test{Argv: argv}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, program, argv[1:]...)
	cmd.Args[0] = argv[0]
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdin = nil
	out := &tailBuffer{max: MaxTestOutput}
	cmd.Stdout, cmd.Stderr = out, out
	processGroup(cmd)
	cmd.WaitDelay = 5 * time.Second
	start := time.Now()
	err := cmd.Run()
	res.DurationMS = time.Since(start).Milliseconds()
	res.Bytes = out.total
	var exit *exec.ExitError
	switch {
	case errors.Is(tctx.Err(), context.DeadlineExceeded):
		res.Code, res.Exit = TestTimeout, -1
	case err == nil:
		res.Code = TestPassed
	case errors.As(err, &exit):
		res.Code, res.Exit = TestFailed, exit.ExitCode()
	default:
		res.Code, res.Exit = TestRefused, -1
	}
	return res, aisession.Sanitize(out.String(), 0)
}

// tailBuffer keeps the last max bytes written and counts them all.
type tailBuffer struct {
	buf   bytes.Buffer
	max   int
	total int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.total += len(p)
	t.buf.Write(p)
	if over := t.buf.Len() - t.max; over > 0 {
		t.buf.Next(over)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return aisession.ClampStart(t.buf.String(), t.max) }

// testEnv is one run's test environment: aisession.TerminalEnv, the phase 7
// terminal environment (no credential_env value, no other AGENTFLOW_* or
// GIT_*), with AGENTFLOW_SESSION_REPO the run's repository and TMPDIR a
// private folder in the compare's store. It returns the env and the PATH.
func (d Deps) testEnv(ctx context.Context, id ID, harness, common string) ([]string, []string, error) {
	if d.TestEnv != nil {
		return d.TestEnv(ctx, id, harness, common)
	}
	if !validHarness(harness) {
		return nil, nil, refuse(CodeTestCommand, "The run has no valid harness ID.", "")
	}
	tmp := filepath.Join(Dir(d.Home, id), "tmp", harness)
	if err := ensureDir(filepath.Join(tmp, "tmp")); err != nil {
		return nil, nil, err
	}
	dirs, err := d.workDirs(ctx)
	if err != nil {
		return nil, nil, err
	}
	// The compare's own repository joins the work folders, so the test PATH
	// drops entries inside its checkout, the worktree it started from and
	// every run's worktree, which a harness could have written.
	c, err := Load(d.Home, id)
	if err != nil {
		return nil, nil, err
	}
	if err := d.checkRoot(c); err != nil {
		return nil, nil, err
	}
	dirs = append(dirs, filepath.Dir(c.Common))
	if c.From != "" {
		dirs = append(dirs, c.From)
	}
	for _, r := range c.Runs {
		if _, err := os.Stat(r.Worktree); err == nil {
			dirs = append(dirs, r.Worktree)
		}
	}
	return aisession.TerminalEnv(ctx, tmp, common, dirs)
}

// lookProgram resolves the test program as a session terminal does
// (aisession.LookProgram), on the test PATH. A relative path with a
// separator is refused, and so is a program inside a repository: the
// program comes from the person's machine, never from a worktree. In a test
// binary it must be inside the temporary directory (test_guard).
func lookProgram(name, cwd string, path []string) (string, error) {
	bad := func(why string) error {
		return refuse(CodeTestCommand, "The test program "+aisession.Visible(name, 256)+" "+why+".", "Name a program on your PATH, outside every repository.")
	}
	if strings.ContainsAny(name, `/\`) && !filepath.IsAbs(name) {
		return "", bad("is a relative path")
	}
	found, ok := aisession.LookProgram(name, cwd, path)
	if !ok {
		return "", bad("is not on the test PATH")
	}
	found = resolved(found)
	if in, why := config.InsideRepository(filepath.Dir(found)); in {
		return "", bad(why)
	}
	if testing.Testing() && !inside(found, os.TempDir()) {
		return "", refuse(aisession.RefuseTestGuard, "In a test binary, the test program is outside the temporary directory.", "")
	}
	return found, nil
}

// privileged reports whether program names sudo, doas, su, pkexec or runas.
func privileged(program string) bool {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(program, `\`, "/")))
	for _, ext := range []string{".exe", ".cmd", ".bat", ".com"} {
		base = strings.TrimSuffix(base, ext)
	}
	switch base {
	case "sudo", "doas", "su", "pkexec", "runas":
		return true
	}
	return false
}
