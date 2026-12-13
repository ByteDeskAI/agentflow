package aisession_test

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/config"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commonOf(t *testing.T, dir string) string {
	t.Helper()
	c := gitIn(t, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	r, err := filepath.EvalSymlinks(c)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// delegationRig: the rig's worktree is the home; a second repository is
// the target, with a delegate/<id> worktree made as gitx would make it.
type delegationRig struct {
	*rig
	id, target, targetWT, homeCommon string
	mu                               sync.Mutex
	homeEvents                       []bus.AIDelegateChanged
}

func newDelegationRig(t *testing.T, s aisessiontest.Script, set aisessiontest.Settings, extraPath ...string) *delegationRig {
	t.Helper()
	d := &delegationRig{id: "aid_0123456789abcdef"}
	d.rig = newRigWith(t, s, set, func(o *aisession.Options) {
		o.EmitDelegate = func(_ context.Context, origin string, e bus.Event) error {
			var p bus.AIDelegateChanged
			_ = json.Unmarshal(e.Payload, &p)
			if origin == d.homeCommon && e.Type == bus.TypeAIDelegateChanged {
				d.mu.Lock()
				d.homeEvents = append(d.homeEvents, p)
				d.mu.Unlock()
			}
			return nil
		}
	}, extraPath...)
	_, d.target = aisessiontest.Worktree(t)
	d.targetWT = filepath.Join(filepath.Dir(d.target), "delegate-wt")
	gitIn(t, d.target, "worktree", "add", "-q", "-b", "delegate/"+d.id, d.targetWT)
	d.homeCommon = commonOf(t, d.wt)
	return d
}

func (d *delegationRig) record(t *testing.T) {
	t.Helper()
	if err := aisession.CreateDelegation(d.home, aisession.DelegationRecord{
		ID: d.id, Origin: d.homeCommon, From: d.wt, Target: "target", Checkout: d.target, Common: commonOf(t, d.target),
		Worktree: d.targetWT, Branch: "delegate/" + d.id, Harness: "demo",
	}); err != nil {
		t.Fatal(err)
	}
}

func (d *delegationRig) req() aisession.StartRequest {
	return aisession.StartRequest{Harness: "demo", Prompt: "[agentflow delegate from home] task", Dir: d.targetWT,
		Delegate: &aisession.DelegateStart{ID: d.id, From: d.wt}}
}

// The directory rule: a delegated start runs only in the worktree its
// record names, from the record's home, while the record is creating.
func TestDelegateDirectoryRule(t *testing.T) {
	d := newDelegationRig(t, aisessiontest.Script{}, aisessiontest.Settings{AgentStart: true})
	ctx := person(context.Background())
	if _, err := d.m.Start(ctx, d.req()); refusal(t, err) != aisession.RefuseNotWorktree {
		t.Errorf("no record: %v", err)
	}
	d.record(t)
	if err := aisession.CreateDelegation(d.home, aisession.DelegationRecord{ID: d.id}); refusal(t, err) != aisession.RefuseDelegationExists {
		t.Errorf("a second record: %v", err)
	}
	for name, edit := range map[string]func(*aisession.StartRequest){
		"other dir":      func(r *aisession.StartRequest) { r.Dir = d.target },
		"from elsewhere": func(r *aisession.StartRequest) { r.Delegate = &aisession.DelegateStart{ID: d.id, From: d.target} },
		"both": func(r *aisession.StartRequest) {
			r.Compare = &aisession.CompareStart{ID: "aic_0123456789abcdef", From: d.wt}
		},
	} {
		r := d.req()
		edit(&r)
		if _, err := d.m.Start(ctx, r); refusal(t, err) != aisession.RefuseNotWorktree {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Before the worktree exists, Prepare previews the session; Start does not.
	pre := d.req()
	pre.Dir = filepath.Join(filepath.Dir(d.target), "not-yet")
	plan, err := d.m.Prepare(agentCtx(context.Background()), pre)
	if err != nil || plan.Ceiling != aisession.CeilingConfirm {
		t.Fatalf("preview: %+v %v", plan, err)
	}
	if _, err := d.m.Start(ctx, pre); refusal(t, err) != aisession.RefuseNotWorktree {
		t.Errorf("Start of a missing worktree: %v", err)
	}
	if _, err := aisession.UpdateDelegation(d.home, d.id, func(r *aisession.DelegationRecord) error { r.State = aisession.DelegationStarted; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := d.m.Start(ctx, d.req()); refusal(t, err) != aisession.RefuseNotWorktree {
		t.Errorf("record not creating: %v", err)
	}
}

// TestDelegatedSessionCeiling, TestDelegateFollowedFromHome and
// TestDelegateEventHome (aisession's part): a person's delegated session
// has the confirm ceiling; home sees, follows and cancels it, never
// answers it; home gets ai.delegate.changed with IDs only.
func TestDelegatedSessionFromHome(t *testing.T) {
	d := newDelegationRig(t, aisessiontest.Script{Steps: []aisessiontest.Step{{WaitCancel: true}}}, aisessiontest.Settings{AgentStart: true})
	d.record(t)
	s, err := d.m.Start(person(context.Background()), d.req())
	if err != nil {
		t.Fatal(err)
	}
	if s.Kind != aisession.KindDelegate || s.Ceiling != aisession.CeilingConfirm || s.Delegation != d.id ||
		s.Origin != d.homeCommon || !sameFile(s.Common, commonOf(t, d.target)) {
		t.Fatalf("session %+v", s)
	}
	home := aisession.WithScope(person(context.Background()), d.homeCommon)
	list, err := d.m.List(home)
	if err != nil || len(list) != 1 || list[0].ID != s.ID {
		t.Errorf("home's list: %v %v", list, err)
	}
	if _, _, err := d.m.Get(home, s.ID); err != nil {
		t.Errorf("home's get: %v", err)
	}
	if _, _, err := d.m.Items(home, s.ID, 0, 10); err != nil {
		t.Errorf("home's items: %v", err)
	}
	if _, err := d.m.Answer(home, aisession.AnswerRequest{Session: s.ID, Ask: "ask_x", Decision: aisession.Deny}); refusal(t, err) != aisession.AnswerNotFound {
		t.Errorf("an answer from home: %v", err)
	}
	other := aisession.WithScope(person(context.Background()), t.TempDir())
	if _, _, err := d.m.Get(other, s.ID); err == nil {
		t.Error("another repository sees the delegated session")
	}
	if _, err := d.m.Cancel(home, s.ID); err != nil {
		t.Fatalf("cancel from home: %v", err)
	}
	end := d.d.Wait(t, s.ID, 60*time.Second)
	if end.State != aisession.StateEnded {
		t.Fatalf("ended %+v", end)
	}
	d.mu.Lock()
	evs := append([]bus.AIDelegateChanged{}, d.homeEvents...)
	d.mu.Unlock()
	if len(evs) == 0 || evs[len(evs)-1].State != string(aisession.StateEnded) {
		t.Fatalf("home events %+v", evs)
	}
	for _, e := range evs {
		if e.Delegation != d.id || e.Session != string(s.ID) {
			t.Errorf("event %+v", e)
		}
	}
}

func sameFile(a, b string) bool {
	ra, _ := filepath.EvalSymlinks(a)
	rb, _ := filepath.EvalSymlinks(b)
	return ra == rb
}

// writeCompare writes a compare.json as aicompare would.
func writeCompare(t *testing.T, home, id, common, state string, runs [][2]string) {
	t.Helper()
	type run struct {
		Worktree string `json:"worktree"`
		Branch   string `json:"branch"`
	}
	rec := struct {
		ID     string `json:"id"`
		Common string `json:"common"`
		State  string `json:"state"`
		Runs   []run  `json:"runs"`
	}{ID: id, Common: common, State: state}
	for _, r := range runs {
		rec.Runs = append(rec.Runs, run{r[0], r[1]})
	}
	b, _ := json.Marshal(rec)
	p := aisession.CompareRecordPath(home, id)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestCompareAllOrNothing: a group starts all its runs or none, counted
// together, also under concurrent starts; each finished run reaches
// FinishCompare before ai.session.ended.
func TestCompareAllOrNothing(t *testing.T) {
	var mu sync.Mutex
	finished := map[aisession.ID]string{}
	r := newRigWith(t, aisessiontest.Script{}, aisessiontest.Settings{AgentStart: true}, func(o *aisession.Options) {
		o.FinishCompare = func(_ context.Context, s aisession.Session) {
			mu.Lock()
			finished[s.ID] = s.Compare
			mu.Unlock()
		}
	})
	common := commonOf(t, r.wt)
	id := "aic_0123456789abcdef"
	var runs [][2]string
	var rs []aisession.StartRequest
	for _, h := range []string{"a", "b", "c"} {
		wt := filepath.Join(filepath.Dir(r.primary), "cmp-"+h)
		br := "compare/" + id + "/" + h
		gitIn(t, r.primary, "worktree", "add", "-q", "-b", br, wt)
		runs = append(runs, [2]string{wt, br})
		rs = append(rs, aisession.StartRequest{Harness: "demo", Prompt: "p", Dir: wt, Detach: true, Compare: &aisession.CompareStart{ID: id, From: r.wt}})
	}
	writeCompare(t, r.home, id, common, "creating", runs)
	ctx := person(context.Background())
	// Three runs past max_running 2: none starts.
	if ss, err := r.m.StartGroup(ctx, rs); ss != nil || refusal(t, err) != aisession.RefuseLimitRunning {
		t.Fatalf("three runs: %v %v", ss, err)
	}
	if all, _ := r.m.List(context.Background()); len(all) != 0 {
		t.Fatalf("a refused group left %d sessions", len(all))
	}
	// Two concurrent groups of two: exactly one starts.
	var wg sync.WaitGroup
	results := make([][]aisession.Session, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = r.m.StartGroup(ctx, rs[:2])
		}(i)
	}
	wg.Wait()
	started := 0
	for i := range errs {
		if errs[i] == nil {
			started++
			if len(results[i]) != 2 || results[i][0].Kind != aisession.KindCompare || results[i][0].Compare != id {
				t.Errorf("group %+v", results[i])
			}
		}
	}
	if started != 1 {
		t.Fatalf("%d groups started: %v", started, errs)
	}
	for _, res := range results {
		for _, s := range res {
			r.d.Wait(t, s.ID, 60*time.Second)
			mu.Lock()
			got := finished[s.ID]
			mu.Unlock()
			if got != id {
				t.Errorf("FinishCompare for %s: %q", s.ID, got)
			}
		}
	}
	// A compare record that is not creating starts nothing.
	writeCompare(t, r.home, id, common, "ended", runs)
	if _, err := r.m.StartGroup(ctx, rs[2:]); refusal(t, err) != aisession.RefuseNotWorktree {
		t.Errorf("an ended compare: %v", err)
	}
}

// TestOnlyDelegateAndCompareSetStartDir: no production file outside
// internal/delegate, internal/aicompare and internal/aisession sets
// StartRequest.Delegate or .Compare.
func TestOnlyDelegateAndCompareSetStartDir(t *testing.T) {
	root := filepath.Join("..", "..")
	allowed := []string{filepath.Join("internal", "delegate"), filepath.Join("internal", "aicompare"), filepath.Join("internal", "aisession")}
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		for _, a := range allowed {
			if strings.HasPrefix(rel, a+string(filepath.Separator)) && !strings.Contains(strings.TrimPrefix(rel, a), string(filepath.Separator)+"aisessiontest") {
				return nil
			}
		}
		f, perr := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if perr != nil {
			return perr
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.KeyValueExpr:
				if k, ok := x.Key.(*ast.Ident); ok && (k.Name == "Delegate" || k.Name == "Compare") {
					if _, isUnary := x.Value.(*ast.UnaryExpr); isUnary {
						t.Errorf("%s sets StartRequest.%s", rel, k.Name)
					}
				}
			case *ast.CompositeLit:
				if sel, ok := x.Type.(*ast.SelectorExpr); ok && (sel.Sel.Name == "DelegateStart" || sel.Sel.Name == "CompareStart") {
					t.Errorf("%s builds aisession.%s", rel, sel.Sel.Name)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestDelegatedSessionCeiling (R1): a delegated session always asks; the
// person's allow rule for the program does not apply, and an agent cannot
// allow the request.
func TestDelegatedSessionCeiling(t *testing.T) {
	bin := script(t, "cat", "/bin/cat \"$@\"\n")
	allowCat := aisessiontest.Settings{AgentStart: true, Rules: map[string]config.AIRule{"cat": {Kind: config.AIRuleKindTerminal, Match: "cat", Decision: config.AIDecisionAllow}}}
	d := newDelegationRig(t, aisessiontest.Script{Steps: []aisessiontest.Step{
		call(acp.MethodTerminalCreate, map[string]any{"sessionId": "$SESSION", "command": "cat", "args": []string{"README.md"}}),
		call(acp.MethodTerminalWaitForExit, map[string]any{"sessionId": "$SESSION", "terminalId": "$TERMINAL"}),
	}}, allowCat, bin)
	// Control: the rule allows the same terminal in an ai run session.
	writeFile(t, filepath.Join(d.wt, "README.md"), "x\n")
	writeFile(t, filepath.Join(d.targetWT, "README.md"), "x\n")
	if run := d.run(t, person(context.Background()), "x"); run.Counters.Asks != 0 || run.Counters.Terminals != 1 {
		t.Fatalf("control: the allow rule did not apply to ai run (%+v)", run.Counters)
	}
	d.record(t)
	s, err := d.m.Start(person(context.Background()), d.req())
	if err != nil {
		t.Fatal(err)
	}
	a := askOrEnd(t, d.rig, s.ID)
	if a == nil {
		t.Fatal("the person's allow rule applied to a delegated session")
	}
	if _, err := d.m.Answer(agentCtx(context.Background()), aisession.AnswerRequest{Session: s.ID, Ask: a.ID, Decision: aisession.Allow, Fingerprint: a.Fingerprint}); refusal(t, err) != aisession.AnswerNeedsPerson {
		t.Errorf("an agent allowed: %v", err)
	}
	denyAndWait(t, d.rig, s.ID, a)
}

// TestDelegateNoFurther: a delegated session cannot delegate on: its
// terminal request for agentflow delegate is denied agentflow_in_session.
func TestDelegateNoFurther(t *testing.T) {
	bin := script(t, "agentflow", "exit 0\n")
	d := newDelegationRig(t, aisessiontest.Script{Steps: []aisessiontest.Step{
		call(acp.MethodTerminalCreate, map[string]any{"sessionId": "$SESSION", "command": "agentflow", "args": []string{"delegate", "--repo", "x", "y"}}),
	}}, aisessiontest.Settings{AgentStart: true}, bin)
	d.record(t)
	s, err := d.m.Start(person(context.Background()), d.req())
	if err != nil {
		t.Fatal(err)
	}
	denyAndWait(t, d.rig, s.ID, askOrEnd(t, d.rig, s.ID))
	creates := aisessiontest.Calls(aisessiontest.ReadLog(t, d.agent.Log), acp.MethodTerminalCreate)
	if len(creates) != 1 || creates[0].ErrorData != aisession.VerdictAgentflowInSession {
		t.Fatalf("terminal/create = %+v, want deny agentflow_in_session", creates)
	}
}

// TestSessionRepoVariable: AGENTFLOW_SESSION_REPO is the common git
// directory of the repository the session works in: the home's for ai
// run, the target's for a delegated session.
func TestSessionRepoVariable(t *testing.T) {
	out := filepath.Join(t.TempDir(), "repo.txt")
	bin := script(t, "showrepo", "printf %s \"$AGENTFLOW_SESSION_REPO\" > \"$1\"\n")
	steps := aisessiontest.Script{Steps: []aisessiontest.Step{
		call(acp.MethodTerminalCreate, map[string]any{"sessionId": "$SESSION", "command": "showrepo", "args": []string{out}}),
		call(acp.MethodTerminalWaitForExit, map[string]any{"sessionId": "$SESSION", "terminalId": "$TERMINAL"}),
	}}
	allow := aisessiontest.Settings{AgentStart: true, Rules: map[string]config.AIRule{"showrepo": {Kind: config.AIRuleKindTerminal, Match: "showrepo", Decision: config.AIDecisionAllow}}}
	read := func() string {
		b, err := os.ReadFile(out)
		if err != nil {
			t.Fatalf("the terminal did not run: %v", err)
		}
		_ = os.Remove(out)
		r, _ := filepath.EvalSymlinks(string(b))
		return r
	}
	d := newDelegationRig(t, steps, allow, bin)
	s := d.run(t, person(context.Background()), "x")
	if s.State != aisession.StateEnded {
		t.Fatalf("run %+v", s)
	}
	if got := read(); got != commonOf(t, d.wt) {
		t.Errorf("ai run: %q, want %q", got, commonOf(t, d.wt))
	}
	d.record(t)
	ds, err := d.m.Start(person(context.Background()), d.req())
	if err != nil {
		t.Fatal(err)
	}
	a := askOrEnd(t, d.rig, ds.ID)
	if a == nil {
		t.Fatal("the delegated terminal did not ask")
	}
	if _, err := d.m.Answer(person(context.Background()), aisession.AnswerRequest{Session: ds.ID, Ask: a.ID, Decision: aisession.Allow, Fingerprint: a.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	d.d.Wait(t, ds.ID, 60*time.Second)
	if got := read(); got != commonOf(t, d.target) {
		t.Errorf("delegate: %q, want %q", got, commonOf(t, d.target))
	}
}

// TestStartGroupLaunchFailureStopsAll: when the second run's host cannot
// be launched, the group returns no sessions and the first, already
// launched run is stopped before StartGroup returns.
func TestStartGroupLaunchFailureStopsAll(t *testing.T) {
	var n int
	var mu sync.Mutex
	r := newRigWith(t, aisessiontest.Script{Steps: []aisessiontest.Step{{WaitCancel: true}}}, aisessiontest.Settings{AgentStart: true}, func(o *aisession.Options) {
		orig := o.Detach
		o.Detach = func(ctx context.Context, id aisession.ID) error {
			mu.Lock()
			n++
			second := n == 2
			mu.Unlock()
			if second {
				return errors.New("planted launch failure")
			}
			return orig(ctx, id)
		}
	})
	id := "aic_1123456789abcdef"
	var runs [][2]string
	var rs []aisession.StartRequest
	for _, h := range []string{"a", "b"} {
		wt := filepath.Join(filepath.Dir(r.primary), "fail-"+h)
		br := "compare/" + id + "/" + h
		gitIn(t, r.primary, "worktree", "add", "-q", "-b", br, wt)
		runs = append(runs, [2]string{wt, br})
		rs = append(rs, aisession.StartRequest{Harness: "demo", Prompt: "p", Dir: wt, Detach: true, Compare: &aisession.CompareStart{ID: id, From: r.wt}})
	}
	writeCompare(t, r.home, id, commonOf(t, r.wt), "creating", runs)
	ss, err := r.m.StartGroup(person(context.Background()), rs)
	if err == nil || ss != nil {
		t.Fatalf("a failed launch: %v %v", ss, err)
	}
	all, err := r.m.List(context.Background())
	if err != nil || len(all) != 2 {
		t.Fatalf("sessions %v %v", all, err)
	}
	for _, s := range all {
		if s.State != aisession.StateEnded {
			t.Errorf("%s is %s after StartGroup returned", s.ID, s.State)
		}
	}
}
