package aicompare

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// The production Git: gitx's safe commands with aisession.SafeGitEnv, from
// plan to finish, in temporary repositories. A test binary's session PATH
// holds only temporary entries, so git is linked into one.
func TestCompareThroughSafeGit(t *testing.T) {
	f := newFixture(t)
	fakeProgram(t, f, "unused", "exit 0")
	d := f.deps()
	d.Git = nil
	c, err := Start(f.ctx(aisession.RequesterPerson), d, f.request("editor", "editor2"))
	if err != nil {
		t.Fatal(err)
	}
	if c.State != StateRunning {
		t.Fatalf("%+v", c)
	}
	r := c.Runs[0]
	if err := os.WriteFile(filepath.Join(r.Worktree, "notes.txt"), []byte("hello\nsafe\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	Finish(context.Background(), d, f.mgr.end(r.Session, aisession.CodeEndTurn))
	got, err := Load(f.home, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run := got.Runs[0]; run.DiffCode != "" || !slices.Equal(run.Files, []string{"notes.txt"}) {
		t.Fatalf("run %+v", run)
	}
	if diff := readRunFile(f.home, c.ID, "editor", "diff", MaxDiffStored, false); !strings.Contains(diff, "+safe") {
		t.Errorf("diff %q", diff)
	}
	if out := git(t, r.Worktree, "status", "--porcelain"); out != "M notes.txt" {
		t.Errorf("the worktree's own index changed: %q", out)
	}
}

// ai discard through gitx's safe removal: the plan the person saw goes
// through JSON as the command line passes it, each worktree is removed and
// its branch deleted at the tip shown (update-ref -d), then the record.
func TestDiscardThroughSafeGit(t *testing.T) {
	f := newFixture(t)
	fakeProgram(t, f, "unused", "exit 0")
	d := f.deps()
	d.Git = nil
	c, err := Start(f.ctx(aisession.RequesterPerson), d, f.request("editor", "editor2"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.Runs[0].Worktree, "left.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, r := range c.Runs {
		Finish(context.Background(), d, f.mgr.end(r.Session, aisession.CodeEndTurn))
	}
	person := f.ctx(aisession.RequesterPerson)
	p, err := PlanDiscard(person, d, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Worktrees) != 2 || p.Worktrees[0].Git.Tip == "" || len(p.Worktrees[0].Git.Then) == 0 ||
		!slices.Contains(p.Worktrees[0].Loss.Untracked, "left.txt") {
		t.Fatalf("plan %+v", p.Worktrees)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var seen DiscardPlan
	if err := json.Unmarshal(raw, &seen); err != nil {
		t.Fatal(err)
	}
	res, err := Discard(person, d, c.ID, seen)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 2 {
		t.Errorf("removed %v", res.Removed)
	}
	for _, r := range c.Runs {
		if _, err := os.Stat(r.Worktree); err == nil {
			t.Errorf("%s is still there", r.Worktree)
		}
		if out := git(t, f.repo, "branch", "--list", r.Branch); out != "" {
			t.Errorf("branch %s is still there", r.Branch)
		}
	}
	if exists(f.home, c.ID) {
		t.Error("the record is still there")
	}
	if out := git(t, f.repo, "branch", "--list", "demo"); out == "" {
		t.Error("the task branch was deleted")
	}
}

// git names a worktree after its folder, and the safe add refuses a name
// the repository already uses. A kept compare, or the person's own
// worktree named like a harness, must not block the next compare.
func TestSecondCompareSameHarnesses(t *testing.T) {
	f := newFixture(t)
	fakeProgram(t, f, "unused", "exit 0")
	git(t, f.repo, "worktree", "add", "-q", filepath.Join(f.tmp, "mine", "editor"), "-b", "mine")
	d := f.deps()
	d.Git = nil
	person := f.ctx(aisession.RequesterPerson)
	first, err := Start(person, d, f.request("editor", "editor2"))
	if err != nil {
		t.Fatal(err)
	}
	next := f.request("editor", "editor2")
	next.Prompt = "Add a farewell"
	second, err := Start(person, d, next)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []Compare{first, second} {
		if _, err := Load(f.home, c.ID); err != nil {
			t.Errorf("%s: %v", c.ID, err)
		}
		for _, r := range c.Runs {
			if got := git(t, r.Worktree, "rev-parse", "--abbrev-ref", "HEAD"); got != r.Branch {
				t.Errorf("%s is on %s", r.Worktree, got)
			}
		}
	}
}
