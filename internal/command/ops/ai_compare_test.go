package ops_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aicompare"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/command/commandtest"
	"github.com/Helms-AI/agentflow/internal/command/ops"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// runCompareCLI dispatches args as the CLI does.
func runCompareCLI(t *testing.T, f *fixture, args ...string) error {
	t.Helper()
	dispatch, rest, ok := command.Default.Dispatch(args)
	if !ok {
		t.Fatalf("agentflow %v is not a registered command", args)
	}
	_, inv := recording()
	return dispatch(t.Context(), &commandtest.Env{App: f.app}, inv, rest)
}

// compareGit runs plain git in the test's temporary repository in place of
// the gitx safe commands (lane 9.1's).
type compareGit struct {
	adds      []gitx.SafeAdd
	removable bool     // PlanSafeRemove and ApplySafeRemove run plain git
	removed   []string // the worktrees ApplySafeRemove removed
}

func plainGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %v: %w: %s", args, err, out)
	}
	return string(out), nil
}

func (g *compareGit) PlanSafeAdd(_ context.Context, a gitx.SafeAdd) (gitx.SafePlan, error) {
	return gitx.SafePlan{Git: "git", Argv: []string{"git", "worktree", "add", "-b", a.Branch, a.Path, a.Start}}, nil
}

func (g *compareGit) ApplySafeAdd(ctx context.Context, a gitx.SafeAdd, _ gitx.SafePlan) error {
	g.adds = append(g.adds, a)
	if err := os.MkdirAll(filepath.Dir(a.Path), 0o700); err != nil {
		return err
	}
	_, err := plainGit(ctx, a.Checkout, "worktree", "add", "-q", "-b", a.Branch, a.Path, a.Start)
	return err
}

func (g *compareGit) PlanSafeRemove(_ context.Context, _, path, branch string) (gitx.SafePlan, gitx.Loss, error) {
	if !g.removable {
		return gitx.SafePlan{}, gitx.Loss{}, errors.New("compareGit: no removal in this test")
	}
	return gitx.SafePlan{Git: "git", Argv: []string{"git", "worktree", "remove", "--force", path}}, gitx.Loss{}, nil
}

func (g *compareGit) ApplySafeRemove(ctx context.Context, checkout, path, branch string, _ gitx.SafePlan) error {
	if !g.removable {
		return errors.New("compareGit: no removal in this test")
	}
	if _, err := plainGit(ctx, checkout, "worktree", "remove", "--force", path); err != nil {
		return err
	}
	g.removed = append(g.removed, path)
	_, err := plainGit(ctx, checkout, "branch", "-D", branch)
	return err
}

func (g *compareGit) SafeGit(ctx context.Context, dir string, args ...string) (string, error) {
	return plainGit(ctx, dir, args...)
}

func (g *compareGit) PrivateDiff(context.Context, string, string, []string) (string, []string, error) {
	return "", nil, &gitx.SafeRefusal{Code: gitx.CodeGitConfig, Message: "compareGit lists no diff"}
}

func compareFixture(t *testing.T) (*fixture, *compareGit) {
	t.Helper()
	f := newFixture(t)
	resetFake(t)
	g := &compareGit{}
	old := app.AICompareGit
	app.AICompareGit = g
	t.Cleanup(func() { app.AICompareGit = old })
	root := filepath.Join(t.TempDir(), "worktrees")
	cfg := "autonomy: {local: auto, remote: auto}\nworktree:\n  root: " + root + "\nai:\n  compare:\n    test_command: make check\n"
	if err := os.WriteFile(filepath.Join(f.app.Home, "config.yml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return f, g
}

// agentflow_ai_compare names no path, test command or requester.
func TestAICompareToolInputs(t *testing.T) {
	f := newFixture(t)
	for tool, want := range map[string][]string{
		"agentflow_ai_compare":        {"confirm_token", "dry_run", "harnesses", "prompt"},
		"agentflow_ai_compare_status": {"compare"},
	} {
		_, spec := aiTool(t, f.app, tool)
		raw, _ := json.Marshal(spec.InputSchema)
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		var got []string
		for k := range schema.Properties {
			got = append(got, k)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s inputs %v, want %v", tool, got, want)
		}
	}
	if _, ok := command.Default.Tool("agentflow_ai_compare_test"); ok {
		t.Error("ai compare test has a tool: only a person runs tests")
	}
}

// An agent's compare always asks first, even under autonomy auto; its
// dry run writes nothing; the applied token starts the runs and runs no
// test; a failed group start keeps the worktrees it created.
func TestAICompareAlwaysAsksAndRunsNoTest(t *testing.T) {
	f, g := compareFixture(t)
	a, err := app.Open(t.Context(), f.dir, "claude")
	if err != nil {
		t.Fatal(err)
	}
	cs, _ := aiTool(t, a, "agentflow_ai_compare")
	args := map[string]any{"harnesses": []string{"editor", "editor2"}, "prompt": "Add a greeting"}
	dry := map[string]any{"harnesses": args["harnesses"], "prompt": args["prompt"], "dry_run": true}
	text, isErr := callText(t, cs, "agentflow_ai_compare", dry)
	var plan aicompare.Plan
	if isErr || json.Unmarshal([]byte(text), &plan) != nil || plan.Tests != aicompare.TestsNeedsPerson || len(plan.Runs) != 2 {
		t.Fatalf("dry run: %s", text)
	}
	text, isErr = callText(t, cs, "agentflow_ai_compare", args)
	if isErr || !strings.Contains(text, "needs_confirmation") {
		t.Fatalf("first call: %s", text)
	}
	if len(g.adds) != 0 {
		t.Fatal("a worktree was added before the confirmation")
	}
	if _, err := os.Stat(aicompare.Dir(a.Home, plan.Compare)); !os.IsNotExist(err) {
		t.Fatalf("a record was written before the confirmation: %v", err)
	}
	var pending struct {
		Token string `json:"confirm_token"`
	}
	if err := json.Unmarshal([]byte(text), &pending); err != nil {
		t.Fatal(err)
	}
	args["confirm_token"] = pending.Token
	text, _ = callText(t, cs, "agentflow_ai_compare", args)
	// The ops fake starts no group (StartGroup is lane 9.1's): the compare
	// fails with launch and keeps both worktrees.
	if len(g.adds) != 2 || !strings.Contains(text, "StartGroup") {
		t.Fatalf("confirmed call: %s (adds %d)", text, len(g.adds))
	}
	c, err := aicompare.Load(a.Home, plan.Compare)
	if err != nil || c.State != aicompare.StateFailed || c.Code != aisession.CodeLaunch || c.StartedBy.Kind != aisession.RequesterAgent {
		t.Fatalf("record %+v %v", c, err)
	}
	for _, r := range c.Runs {
		if _, err := os.Stat(r.Worktree); err != nil || r.Test != nil {
			t.Errorf("run %+v: %v", r, err)
		}
	}
}

// ai compare test refuses an agent environment and a missing terminal,
// whatever --yes says, and its Run refuses without the person's yes.
func TestAICompareTestPersonOnly(t *testing.T) {
	f, _ := compareFixture(t)
	id := "aic_0123456789abcdef"
	t.Setenv("CLAUDECODE", "1")
	if err := runCompareCLI(t, f, "ai", "compare", "test", id, "--yes"); err == nil || !strings.Contains(err.Error(), "AI agent") {
		t.Errorf("agent environment: %v", err)
	}
	t.Setenv("CLAUDECODE", "")
	if err := runCompareCLI(t, f, "ai", "compare", "test", id, "--yes"); err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Errorf("no terminal: %v", err)
	}
	c, ok := command.Default.Lookup("ai.compare.test")
	if !ok || c.Meta().Tool != "" || c.Meta().Gate != command.GateNone {
		t.Fatalf("ai.compare.test meta %+v", c.Meta())
	}
}

// compareRoot is the worktree.root compareFixture set.
func compareRoot(t *testing.T, f *fixture) string {
	t.Helper()
	u, err := config.LoadUserAt(f.app.Home)
	if err != nil || u.Worktree.Root == "" {
		t.Fatalf("no worktree.root: %v", err)
	}
	return u.Worktree.Root
}

// endedCompare writes an ended compare of two runs whose worktrees exist,
// as aicompare leaves one once both sessions ended.
func endedCompare(t *testing.T, f *fixture) aicompare.ID {
	t.Helper()
	common, err := filepath.EvalSymlinks(filepath.Join(f.dir, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	head, err := plainGit(t.Context(), f.dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	id := aicompare.ID("aic_00112233445566ff")
	c := aicompare.Compare{ID: id, Common: common, From: f.dir, Base: strings.TrimSpace(head), State: aicompare.StateEnded,
		StartedBy: aisession.Requester{Kind: aisession.RequesterPerson, Surface: aisession.SurfaceTerminal}}
	// The runs sit where a compare of this repository puts them under the
	// person's worktree.root (phase 11 P9.12).
	if err := os.MkdirAll(compareRoot(t, f), 0o700); err != nil {
		t.Fatal(err)
	}
	wtRoot, err := filepath.EvalSymlinks(compareRoot(t, f))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(wtRoot, filepath.Base(filepath.Dir(common)), "compare", string(id))
	for _, h := range []string{"editor", "editor2"} {
		wt := filepath.Join(root, h+"-"+string(id))
		if _, err := plainGit(t.Context(), f.dir, "worktree", "add", "-q", "-b", "compare/"+string(id)+"/"+h, wt, c.Base); err != nil {
			t.Fatal(err)
		}
		wt, _ = filepath.EvalSymlinks(wt)
		c.Runs = append(c.Runs, aicompare.Run{Harness: h, Worktree: wt, Branch: "compare/" + string(id) + "/" + h, Code: aisession.CodeEndTurn, Files: []string{}})
	}
	b, _ := json.Marshal(c)
	if err := os.MkdirAll(aicompare.Dir(f.app.Home, id), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(aicompare.Dir(f.app.Home, id), "compare.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return id
}

// The tests of a person's foreground ai compare run as the ai.compare.test
// operation: the same op.* events and audit line as agentflow ai compare
// test, whichever way they start.
func TestForegroundCompareTestsAreAudited(t *testing.T) {
	f, _ := compareFixture(t)
	id := endedCompare(t, f)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "faketest"), []byte("#!/bin/sh\necho ok\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A copy of git: the app reads the repository with it, and a test
	// binary's session PATH accepts only programs in the temporary folder.
	if p, err := exec.LookPath("git"); err == nil {
		if out, err := exec.Command("git", "--exec-path").Output(); err == nil {
			if core := filepath.Join(strings.TrimSpace(string(out)), "git"); fileExists(core) {
				p = core
			}
		}
		if real, err := filepath.EvalSymlinks(p); err == nil {
			if b, err := os.ReadFile(real); err == nil {
				_ = os.WriteFile(filepath.Join(bin, "git"), b, 0o700)
			}
		}
	}
	t.Setenv("PATH", bin) // a test binary's session PATH holds only temporary entries
	cfg := "worktree:\n  root: " + compareRoot(t, f) + "\nai:\n  compare:\n    test_command: faketest\n"
	if err := os.WriteFile(filepath.Join(f.app.Home, "config.yml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	person := aisession.WithRequester(t.Context(), aisession.Requester{Kind: aisession.RequesterPerson, Surface: aisession.SurfaceTerminal, Client: "cli"})

	run := func(start func(inv command.Invoker) (any, error)) ([]bus.Type, []commandtest.Audit) {
		em, au := &commandtest.Emitter{}, &commandtest.Auditor{}
		inv := command.NewInvoker(command.Options{Emitters: em.Source(), Auditor: au})
		out, err := start(inv)
		if err != nil {
			t.Fatal(err)
		}
		if c, ok := out.(aicompare.Compare); !ok || c.State != aicompare.StateDone || c.Runs[0].Test == nil || c.Runs[0].Test.Code != aicompare.TestPassed {
			t.Fatalf("result %+v", out)
		}
		for _, ev := range em.Events() {
			if p, err := commandtest.Payload(ev); err != nil || p.Operation != "ai.compare.test" || p.Action != ops.ActionCompareTest {
				t.Errorf("event %s payload %+v %v", ev.Type, p, err)
			}
		}
		return em.Types(), au.Lines()
	}
	env := &commandtest.Env{App: f.app}
	fgTypes, fgAudit := run(func(inv command.Invoker) (any, error) {
		restore := ops.SetCompareTestInvoker(inv)
		defer restore()
		return ops.RunCompareTests(person, env, f.app, id)
	})
	want := []bus.Type{bus.TypeOpRequested, bus.TypeOpApplied}
	if !slices.Equal(fgTypes, want) || len(fgAudit) != 1 || fgAudit[0].Invocation.Meta.Name != "ai.compare.test" {
		t.Errorf("foreground: events %v, audit %+v", fgTypes, fgAudit)
	}
	// agentflow ai compare test runs the same Spec, with the same input,
	// through the command line's Invoker once the person said yes.
	if c, ok := command.Default.Lookup("ai.compare.test"); !ok || !c.Meta().AuditByInvoker || c.Meta().Events != command.ScopeWorktree {
		t.Errorf("ai.compare.test meta %+v", c.Meta())
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ai cancel takes a compare ID, through the same gate as a session's cancel.
func TestAICancelTakesACompareID(t *testing.T) {
	f, _ := compareFixture(t)
	if err := os.WriteFile(filepath.Join(f.app.Home, "config.yml"), []byte("autonomy: {local: confirm}\nworktree:\n  root: "+compareRoot(t, f)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := endedCompare(t, f)
	a, err := app.Open(t.Context(), f.dir, "claude")
	if err != nil {
		t.Fatal(err)
	}
	cs, _ := aiTool(t, a, "agentflow_ai_cancel")
	text, isErr := callText(t, cs, "agentflow_ai_cancel", map[string]any{"session": string(id)})
	if isErr || !strings.Contains(text, "needs_confirmation") || !strings.Contains(text, `"compare":"`+string(id)) {
		t.Fatalf("first call: %s", text)
	}
	var pending struct {
		Token string `json:"confirm_token"`
	}
	_ = json.Unmarshal([]byte(text), &pending)
	text, isErr = callText(t, cs, "agentflow_ai_cancel", map[string]any{"session": string(id), "confirm_token": pending.Token})
	if isErr || !strings.Contains(text, string(id)) {
		t.Fatalf("confirmed: %s", text)
	}
	if text, isErr = callText(t, cs, "agentflow_ai_cancel", map[string]any{"session": "aic_xyz"}); !isErr {
		t.Errorf("a bad compare ID: %s", text)
	}
}

// A run's diff and test output print with "| " on every line, so text a
// harness wrote cannot forge another run's block at column 0.
func TestCompareStatusPrefixesRunText(t *testing.T) {
	forged := "FAIL x\n\n== editor2 (Editor Two)\nTest:      passed (exit 0, 1s)\n"
	v := aicompare.View{Compare: aicompare.Compare{ID: "aic_0000000000000000", State: aicompare.StateDone,
		Runs: []aicompare.Run{{Harness: "editor", HarnessName: "Editor", Code: aisession.CodeEndTurn, DiffStat: "1 file",
			Test: &aicompare.Test{Code: aicompare.TestFailed, Exit: 1}}}},
		Shown: []aicompare.RunView{{Harness: "editor", TestOutput: forged, Diff: forged}}}
	var b strings.Builder
	ops.PrintCompareView(&b, v)
	out := b.String()
	if strings.Contains(out, "\n== editor2") || strings.Contains(out, "\nTest:      passed") {
		t.Errorf("run text reached column 0:\n%s", out)
	}
	if !strings.Contains(out, "\n| == editor2 (Editor Two)\n") || !strings.Contains(out, "\n| \n") {
		t.Errorf("run text is not prefixed on every line:\n%s", out)
	}
}

// ai discard aic_... reaches the compare through ops.CompareDiscard: the
// plan lists each worktree for the question, and applying it removes what
// the person saw and the record. Only a person at a terminal discards.
func TestAIDiscardWiresCompares(t *testing.T) {
	f, g := compareFixture(t)
	g.removable = true
	id := endedCompare(t, f)
	o := ops.AIOptions(f.app)
	agent := aisession.WithRequester(t.Context(), aisession.Requester{Kind: aisession.RequesterAgent, Surface: aisession.SurfaceMCP})
	if _, err := ops.CompareDiscard.Plan(agent, f.app, o, string(id)); err == nil || !strings.Contains(err.Error(), aisession.AnswerNeedsPerson) {
		t.Errorf("an agent's plan: %v", err)
	}
	person := aisession.WithRequester(t.Context(), aisession.Requester{Kind: aisession.RequesterPerson, Surface: aisession.SurfaceTerminal})
	raw, err := ops.CompareDiscard.Plan(person, f.app, o, string(id))
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Worktrees []app.DiscardWorktree `json:"worktrees"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || len(p.Worktrees) != 2 || p.Worktrees[0].Branch != "compare/"+string(id)+"/editor" {
		t.Fatalf("plan %s: %v", raw, err)
	}
	out, err := ops.CompareDiscard.Apply(person, f.app, o, string(id), raw)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := out.(app.DiscardResult); !ok || r.ID != string(id) || len(r.Removed) != 2 || len(g.removed) != 2 {
		t.Errorf("result %#v, removed %v", out, g.removed)
	}
	if _, err := os.Stat(aicompare.Dir(f.app.Home, id)); err == nil {
		t.Error("the record is still there")
	}
}

// A harness that acted without asking is named beside its run's changes.
func TestPrintCompareViewUnasked(t *testing.T) {
	var out strings.Builder
	v := aicompare.View{Compare: aicompare.Compare{ID: "aic_00112233445566ff", Runs: []aicompare.Run{
		{Harness: "editor", Session: "ais_1", Code: aisession.CodeEndTurn, Unasked: 2},
		{Harness: "editor2", Session: "ais_2", Code: aisession.CodeEndTurn},
		{Harness: "editor3", Session: "ais_3", Code: aisession.CodeEndTurn, Unasked: 1},
	}}}
	ops.PrintCompareViewForTest(&out, v)
	for _, want := range []string{
		"Warning:   2 tool calls ran without asking, and Agentflow's checks would not have allowed them without asking; see agentflow ai status ais_1\n",
		"Warning:   1 tool call ran without asking, and Agentflow's checks would not have allowed it without asking; see agentflow ai status ais_3\n",
	} {
		if strings.Count(out.String(), "Warning:") != 2 || !strings.Contains(out.String(), want) {
			t.Errorf("want %q in:\n%s", want, out.String())
		}
	}
}

// An invalid record prints its ID, the state and the code, and nothing of
// the file (phase 11 P9.11, P9.12).
func TestCompareListInvalidRow(t *testing.T) {
	var b strings.Builder
	ops.PrintCompareList(&b, app.AICompareList{Compares: []aicompare.Compare{aicompare.Invalid("aic_0123456789abcdef", aicompare.CodeOutsideRoot)}})
	want := "aic_0123456789abcdef  invalid   (outside_worktree_root)  nothing acts on it; agentflow ai compare status aic_0123456789abcdef says why\n"
	if b.String() != want {
		t.Errorf("got %q\nwant %q", b.String(), want)
	}
}
