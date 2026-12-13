package aicompare

import (
	"context"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

func TestAICompareImports(t *testing.T) {
	allowed := map[string]bool{
		"github.com/Helms-AI/agentflow/internal/aisession": true, "github.com/Helms-AI/agentflow/internal/gitx": true,
		"github.com/Helms-AI/agentflow/internal/config": true, "github.com/Helms-AI/agentflow/internal/bus": true,
		"github.com/Helms-AI/agentflow/internal/boundary": true, "github.com/Helms-AI/agentflow/internal/harness": true,
		"github.com/Helms-AI/agentflow/internal/filelock": true,
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if strings.Contains(p, ".") && !allowed[p] {
				t.Errorf("%s imports %s", name, p)
			}
		}
	}
}

func TestNewIDIsDeterministic(t *testing.T) {
	a := NewID("/c", "abc", []string{"x", "y"}, "p")
	if a != NewID("/c", "abc", []string{"x", "y"}, "p") || !ValidID(string(a)) {
		t.Fatalf("NewID = %s", a)
	}
	for _, b := range []ID{NewID("/c", "abc", []string{"y", "x"}, "p"), NewID("/c", "abd", []string{"x", "y"}, "p"), NewID("/c", "abc", []string{"x", "y"}, "q")} {
		if a == b {
			t.Errorf("%s repeats for another request", b)
		}
	}
}

func TestPlanRefusals(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	person := f.ctx(aisession.RequesterPerson)
	for name, c := range map[string]struct {
		ctx  context.Context
		req  Request
		want string
	}{
		"one":         {person, f.request("a"), CodeUsage},
		"five":        {person, f.request("a", "b", "c", "d", "e"), CodeUsage},
		"twice":       {person, f.request("a", "a"), CodeUsage},
		"bad id":      {person, f.request("a", "../b"), CodeUsage},
		"empty":       {person, Request{Harnesses: []string{"a", "b"}, Dir: f.wt}, CodeUsage},
		"session":     {f.ctx(aisession.RequesterSession), f.request("a", "b"), aisession.RefuseNested},
		"over max":    {person, f.request("a", "b", "c"), aisession.RefuseLimitRunning},
		"no worktree": {person, Request{Harnesses: []string{"a", "b"}, Prompt: "x", Dir: f.tmp}, aisession.RefuseNotWorktree},
	} {
		if _, err := PlanCompare(c.ctx, d, c.req); code(err) != c.want {
			t.Errorf("%s: %v, want %s", name, err, c.want)
		}
	}
	// max_running 2 with one session running leaves one slot.
	f.running = 1
	if _, err := PlanCompare(person, d, f.request("a", "b")); code(err) != aisession.RefuseLimitRunning {
		t.Errorf("one slot: %v", err)
	}
	f.running = 0
	// A harness the session layer refuses refuses the compare.
	f.mgr.prepErr["b"] = &aisession.Refusal{Code: aisession.RefuseNotReady, Message: "b is disabled"}
	if _, err := PlanCompare(person, d, f.request("a", "b")); code(err) != aisession.RefuseNotReady {
		t.Errorf("not ready: %v", err)
	}
	delete(f.mgr.prepErr, "b")
	// A worktree root inside a repository.
	f.config("")
	_ = os.WriteFile(filepath.Join(f.home, "config.yml"), []byte("worktree:\n  root: "+filepath.Join(f.repo, "wts")+"\n"), 0o600)
	if _, err := PlanCompare(person, d, f.request("a", "b")); code(err) != aisession.RefuseWorktreeRootUnsafe {
		t.Errorf("root in a repository: %v", err)
	}
	_ = os.WriteFile(filepath.Join(f.home, "config.yml"), []byte("worktree:\n  root: "+filepath.Join(f.home, "wts")+"\n"), 0o600)
	if _, err := PlanCompare(person, d, f.request("a", "b")); code(err) != aisession.RefuseWorktreeRootUnsafe {
		t.Errorf("root in the agentflow home: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(f.home, "ai")); len(entries) != 0 {
		t.Errorf("a refused plan wrote %v", entries)
	}
}

func TestPlanSummary(t *testing.T) {
	f := newFixture(t)
	if err := os.WriteFile(filepath.Join(f.wt, "draft.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.config("ai:\n  compare:\n    test_command: go test ./...\n")
	d := f.deps()
	p, err := PlanCompare(f.ctx(aisession.RequesterAgent), d, f.request("editor", "editor2"))
	if err != nil {
		t.Fatal(err)
	}
	head := git(t, f.wt, "rev-parse", "HEAD")
	if p.Base != head || p.Branch != "demo" || !ValidID(string(p.Compare)) || p.Keep != KeepText(p.Compare) {
		t.Errorf("plan %+v", p)
	}
	if !slices.Equal(p.NotCarried, []string{"draft.txt"}) {
		t.Errorf("not carried %v", p.NotCarried)
	}
	if p.Tests != TestsNeedsPerson || !slices.Equal(p.TestCommand, []string{"go", "test", "./..."}) || p.TestTimeout != DefaultTestTimeout {
		t.Errorf("tests %q %v %s", p.Tests, p.TestCommand, p.TestTimeout)
	}
	if len(p.Runs) != 2 {
		t.Fatalf("runs %v", p.Runs)
	}
	for i, h := range []string{"editor", "editor2"} {
		r := p.Runs[i]
		want := filepath.Join(f.root, "repo", "compare", string(p.Compare), h+"-"+string(p.Compare))
		if r.Harness != h || r.Worktree != want || r.Branch != "compare/"+string(p.Compare)+"/"+h || r.AI.HarnessName != "Name of "+h || len(r.Git.Argv) == 0 {
			t.Errorf("run %d: %+v", i, r)
		}
	}
	// Every run is prepared as a detached compare run of this compare,
	// from the starting worktree.
	for _, r := range f.mgr.prepared {
		if r.Compare == nil || r.Compare.ID != string(p.Compare) || r.Compare.From != f.wt || !r.Detach {
			t.Errorf("prepared %+v", r)
		}
	}
	// The same request plans the same summary (a preview's token applies).
	again, err := PlanCompare(f.ctx(aisession.RequesterAgent), d, f.request("editor", "editor2"))
	a, _ := json.Marshal(p)
	b, _ := json.Marshal(again)
	if err != nil || string(a) != string(b) {
		t.Errorf("a second plan differs: %v", err)
	}
	// A person in the foreground runs the tests after the sessions end.
	d.Foreground = true
	if p, err := PlanCompare(f.ctx(aisession.RequesterPerson), d, f.request("editor", "editor2")); err != nil || p.Tests != TestsAfter {
		t.Errorf("person: %q %v", p.Tests, err)
	}
	f.config("")
	if p, err := PlanCompare(f.ctx(aisession.RequesterPerson), d, f.request("editor", "editor2")); err != nil || p.Tests != TestsNoTestCommand {
		t.Errorf("no command: %q %v", p.Tests, err)
	}
}

func TestCompareTestCommandPersonal(t *testing.T) {
	f := newFixture(t)
	acct := filepath.Join(f.tmp, "account-home")
	if err := os.MkdirAll(acct, 0o700); err != nil {
		t.Fatal(err)
	}
	d := f.deps()
	d.AccountHome = acct
	f.config("ai:\n  compare:\n    test_command: make check\n")
	// The account's own home sets no command, or another one: refused (R2).
	for _, acc := range []string{"", "ai:\n  compare:\n    test_command: make test\n"} {
		if err := os.WriteFile(filepath.Join(acct, "config.yml"), []byte(acc), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := PlanCompare(f.ctx(aisession.RequesterPerson), d, f.request("a", "b")); code(err) != aisession.RefuseTestCommandAccount {
			t.Errorf("account %q: %v", acc, err)
		}
	}
	if err := os.WriteFile(filepath.Join(acct, "config.yml"), []byte("ai:\n  compare:\n    test_command: make check\n    test_timeout: 2m\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := PlanCompare(f.ctx(aisession.RequesterPerson), d, f.request("a", "b"))
	if err != nil || p.TestTimeout != 2*time.Minute || !slices.Equal(p.TestCommand, []string{"make", "check"}) {
		t.Errorf("same command: %+v %v", p, err)
	}
	// Quoting is refused: agentflow reads none.
	for _, cmd := range []string{`go test "./..."`, `go test './...'`, `go test .\x`, "go test | tee x", "go test $X"} {
		if _, err := TestWords(cmd); err == nil {
			t.Errorf("%q passed", cmd)
		}
	}
}

func startOK(t *testing.T, f *fixture, d Deps) Compare {
	t.Helper()
	c, err := Start(f.ctx(aisession.RequesterPerson), d, f.request("editor", "editor2"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestStartAndFinish(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	indexBefore, _ := os.ReadFile(filepath.Join(f.common(), "index"))
	c := startOK(t, f, d)
	if c.State != StateRunning || len(c.Runs) != 2 || c.Runs[0].Session == "" || c.StartedBy.Kind != aisession.RequesterPerson {
		t.Fatalf("compare %+v", c)
	}
	if len(f.mgr.groups) != 1 || len(f.mgr.groups[0]) != 2 {
		t.Fatalf("groups %v", f.mgr.groups)
	}
	// Each run edits its worktree; one also adds a file.
	for i, r := range c.Runs {
		if got := git(t, r.Worktree, "rev-parse", "--abbrev-ref", "HEAD"); got != r.Branch {
			t.Errorf("run %d is on %s", i, got)
		}
		wtIndex, _ := os.ReadFile(filepath.Join(f.common(), "worktrees", filepath.Base(r.Worktree), "index"))
		if err := os.WriteFile(filepath.Join(r.Worktree, "notes.txt"), []byte("hello\nfrom "+r.Harness+"\x1b[31m\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			_ = os.WriteFile(filepath.Join(r.Worktree, "new.txt"), []byte("new\n"), 0o600)
		}
		ended := f.mgr.end(r.Session, aisession.CodeEndTurn)
		ended.Counters.Unasked = i // the second run acted without asking
		Finish(context.Background(), d, ended)
		after, _ := os.ReadFile(filepath.Join(f.common(), "worktrees", filepath.Base(r.Worktree), "index"))
		if string(wtIndex) != string(after) {
			t.Errorf("run %d: Finish changed the worktree's own index", i)
		}
	}
	if r, err := Load(f.home, c.ID); err != nil || r.Runs[0].Unasked != 0 || r.Runs[1].Unasked != 1 {
		t.Errorf("unasked runs %+v %v", r.Runs, err)
	}
	got, err := Load(f.home, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateEnded || got.EndedAt == nil {
		t.Errorf("state %s", got.State)
	}
	if r := got.Runs[1]; r.Code != aisession.CodeEndTurn || !slices.Equal(r.Files, []string{"new.txt", "notes.txt"}) || !strings.Contains(r.DiffStat, "2 files changed") {
		t.Errorf("run %+v", r)
	}
	v, err := Show(f.ctx(aisession.RequesterAgent), d, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v.Shown[0].Diff, "+from editor") || strings.Contains(v.Shown[0].Diff, "\x1b") || v.Branch != "demo" || v.From != f.wt {
		t.Errorf("shown %+v", v.Shown[0])
	}
	if indexAfter, _ := os.ReadFile(filepath.Join(f.common(), "index")); string(indexBefore) != string(indexAfter) {
		t.Error("the primary checkout's index changed")
	}
	if out := git(t, f.repo, "status", "--porcelain"); out != "" {
		t.Errorf("primary status: %q", out)
	}
	// Finishing twice changes nothing.
	Finish(context.Background(), d, f.mgr.end(c.Runs[0].Session, "other"))
	if again, _ := Load(f.home, c.ID); again.Runs[0].Code != aisession.CodeEndTurn {
		t.Errorf("finished again: %s", again.Runs[0].Code)
	}
	// A second start of the same request is refused (R7).
	if _, err := Start(f.ctx(aisession.RequesterPerson), d, f.request("editor", "editor2")); code(err) != aisession.RefuseCompareExists {
		t.Errorf("again: %v", err)
	}
	checkPrivate(t, Dir(f.home, c.ID))
}

func checkPrivate(t *testing.T, dir string) {
	t.Helper()
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		want := os.FileMode(0o600)
		if info.IsDir() {
			want = 0o700
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s is %v", p, info.Mode().Perm())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCompareAllOrNothing(t *testing.T) {
	t.Run("group refused", func(t *testing.T) {
		f := newFixture(t)
		f.mgr.failGroup = &aisession.Refusal{Code: aisession.RefuseLimitRate, Message: "rate"}
		c, err := Start(f.ctx(aisession.RequesterPerson), f.deps(), f.request("editor", "editor2"))
		if code(err) != aisession.RefuseLimitRate || c.State != StateFailed || c.Code != aisession.RefuseLimitRate {
			t.Fatalf("%+v %v", c, err)
		}
		if len(f.mgr.sessions) != 0 {
			t.Errorf("sessions started: %v", f.mgr.sessions)
		}
		// Kept: both worktrees stay.
		for _, r := range c.Runs {
			if _, err := os.Stat(r.Worktree); err != nil {
				t.Errorf("worktree removed: %v", err)
			}
		}
		if len(f.git.removes) != 0 {
			t.Errorf("removed %v", f.git.removes)
		}
	})
	t.Run("worktree refused", func(t *testing.T) {
		f := newFixture(t)
		f.git.failAdd = 2
		c, err := Start(f.ctx(aisession.RequesterPerson), f.deps(), f.request("editor", "editor2"))
		if code(err) != gitx.CodeGitInclude || c.State != StateFailed || c.Code != gitx.CodeGitInclude {
			t.Fatalf("%+v %v", c, err)
		}
		if len(f.mgr.groups) != 0 {
			t.Error("a session group started after a failed worktree")
		}
		if _, err := os.Stat(c.Runs[0].Worktree); err != nil {
			t.Errorf("the first worktree is gone: %v", err)
		}
	})
	t.Run("concurrent starts", func(t *testing.T) {
		f := newFixture(t)
		d := f.deps()
		var wg sync.WaitGroup
		errs := make([]error, 4)
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = Start(f.ctx(aisession.RequesterPerson), d, f.request("editor", "editor2"))
			}()
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			switch code(err) {
			case "":
				ok++
			case aisession.RefuseCompareExists, gitx.CodeWorktreeExists:
			default:
				t.Errorf("start: %v", err)
			}
		}
		if ok != 1 || len(f.mgr.groups) != 1 {
			t.Errorf("%d starts succeeded, %d groups", ok, len(f.mgr.groups))
		}
	})
}

func TestFinishRefusalKeepsNoDiff(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	c := startOK(t, f, d)
	f.git.refuseGit = gitx.CodeGitInclude
	Finish(context.Background(), d, f.mgr.end(c.Runs[0].Session, aisession.CodeEndTurn))
	got, _ := Load(f.home, c.ID)
	if got.Code != "" || got.Runs[0].DiffCode != gitx.CodeGitInclude || got.Runs[0].Code != aisession.CodeEndTurn || got.Runs[0].DiffStat != "" {
		t.Errorf("%+v", got)
	}
	if _, err := os.Stat(RunFile(f.home, c.ID, "editor", "diff")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a diff was kept: %v", err)
	}
	// gitx.SafeDiff without its safe environment refuses: no diff is kept.
	f.git.refuseGit = ""
	res := Deps{Git: privateDiffless{f.git}}.diff(context.Background(), c.Runs[1].Worktree, c.Base)
	if res.code != gitx.CodeGitConfig {
		t.Errorf("no safe environment: %+v", res)
	}
}

type privateDiffless struct{ *fakeGit }

func (privateDiffless) PrivateDiff(ctx context.Context, dir, base string, ex []string) (string, []string, error) {
	return SafeGitx{}.PrivateDiff(ctx, dir, base, ex)
}

func TestFinishCutsLargeDiffs(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	c := startOK(t, f, d)
	big := strings.Repeat("0123456789abcdef\n", (MaxDiffStored/17)+100)
	if err := os.WriteFile(filepath.Join(c.Runs[0].Worktree, "big.txt"), []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	Finish(context.Background(), d, f.mgr.end(c.Runs[0].Session, aisession.CodeEndTurn))
	got, _ := Load(f.home, c.ID)
	st, err := os.Stat(RunFile(f.home, c.ID, "editor", "diff"))
	if err != nil || !got.Runs[0].Cut || got.Runs[0].DiffBytes <= MaxDiffStored || st.Size() > MaxDiffStored {
		t.Errorf("cut %v bytes %d size %v %v", got.Runs[0].Cut, got.Runs[0].DiffBytes, st, err)
	}
	v, _ := Show(f.ctx(aisession.RequesterPerson), d, c.ID)
	if len(v.Shown[0].Diff) > MaxDiffShown || !v.Shown[0].DiffCut {
		t.Errorf("shown %d bytes", len(v.Shown[0].Diff))
	}
}

func TestFinishLeavesGitlinksAndNestedRepositories(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	c := startOK(t, f, d)
	nested := filepath.Join(c.Runs[0].Worktree, "vendor", "inner")
	git(t, f.tmp, "init", "-q", nested)
	_ = os.WriteFile(filepath.Join(nested, "x.txt"), []byte("x"), 0o600)
	Finish(context.Background(), d, f.mgr.end(c.Runs[0].Session, aisession.CodeEndTurn))
	got, _ := Load(f.home, c.ID)
	want := []string{"vendor/inner" + NestedNote}
	if !slices.Equal(got.Runs[0].Files, want) {
		t.Errorf("files %v", got.Runs[0].Files)
	}
	if diff := readRunFile(f.home, c.ID, "editor", "diff", MaxDiffStored, false); strings.Contains(diff, "x.txt") {
		t.Errorf("the nested repository was diffed: %s", diff)
	}
}

func TestCancelKeepsWorktrees(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	c := startOK(t, f, d)
	if _, err := Cancel(f.ctx(aisession.RequesterSession), d, c.ID); code(err) != aisession.RefuseNested {
		t.Errorf("session: %v", err)
	}
	got, err := Cancel(f.ctx(aisession.RequesterAgent), d, c.ID)
	if err != nil || got.State != StateCancelled || len(f.mgr.cancelled) != 2 {
		t.Fatalf("%+v %v %v", got, err, f.mgr.cancelled)
	}
	for _, r := range got.Runs {
		Finish(context.Background(), d, f.mgr.end(r.Session, aisession.CodeCancelled))
		if _, err := os.Stat(r.Worktree); err != nil {
			t.Errorf("worktree removed: %v", err)
		}
	}
	if got, _ := Load(f.home, c.ID); got.State != StateCancelled || got.EndedAt == nil {
		t.Errorf("after the runs ended: %s", got.State)
	}
}

func TestStatusScope(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	c := startOK(t, f, d)
	other := aisession.WithScope(f.ctx(aisession.RequesterPerson), filepath.Join(f.tmp, "other", ".git"))
	if _, err := Show(other, d, c.ID); code(err) != CodeNotFound {
		t.Errorf("another repository: %v", err)
	}
	if list, err := Status(other, d); err != nil || len(list) != 0 {
		t.Errorf("another repository lists %v %v", list, err)
	}
	if list, err := Status(f.ctx(aisession.RequesterAgent), d); err != nil || len(list) != 1 || list[0].ID != c.ID {
		t.Errorf("list %v %v", list, err)
	}
	// A run whose host was lost is finished by status.
	f.mgr.end(c.Runs[0].Session, aisession.CodeHostLost)
	f.mgr.end(c.Runs[1].Session, aisession.CodeHostLost)
	if list, _ := Status(f.ctx(aisession.RequesterAgent), d); list[0].State != StateEnded || list[0].Runs[0].Code != aisession.CodeHostLost {
		t.Errorf("reconciled %+v", list[0])
	}
}

func TestEventsCarryIDsCodesAndCounts(t *testing.T) {
	f := newFixture(t)
	d := f.deps()
	c := startOK(t, f, d)
	for _, r := range c.Runs {
		Finish(context.Background(), d, f.mgr.end(r.Session, aisession.CodeEndTurn))
	}
	var states []string
	for _, e := range f.events {
		if e.Type != bus.TypeAICompareChanged || e.Worktree != "wt1" {
			t.Errorf("event %+v", e)
		}
		var p map[string]any
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatal(err)
		}
		for k := range p {
			if !slices.Contains([]string{"compare", "state", "code", "runs", "ended", "passed", "failed"}, k) {
				t.Errorf("payload field %s", k)
			}
		}
		if strings.Contains(string(e.Payload), "greeting") || strings.Contains(string(e.Payload), f.tmp) {
			t.Errorf("payload %s", e.Payload)
		}
		states = append(states, p["state"].(string))
	}
	if !slices.Equal(states, []string{"creating", "running", "running", "ended"}) {
		t.Errorf("states %v", states)
	}
}

// Records store resolved paths: a worktree.root through a link is resolved.
func TestWorktreeRootIsResolved(t *testing.T) {
	f := newFixture(t)
	real := filepath.Join(f.tmp, "real")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.tmp, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	_ = os.WriteFile(filepath.Join(f.home, "config.yml"), []byte("worktree:\n  root: "+filepath.Join(link, "wts")+"\n"), 0o600)
	c, err := Start(f.ctx(aisession.RequesterPerson), f.deps(), f.request("editor", "editor2"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(real, "wts", "repo", "compare", string(c.ID), "editor-"+string(c.ID)); c.Runs[0].Worktree != want {
		t.Errorf("worktree %s, want %s", c.Runs[0].Worktree, want)
	}
}
