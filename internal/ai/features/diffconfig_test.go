package features_test

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
)

// diffConfigRig is a worktree whose base holds a 200-line file and a
// submodule. The branch changes lines 100 and 150 of the file and moves
// the submodule to a commit that changes its file; the index changes lines
// 30 and 180 and moves the submodule again. Lines far from both changes, and the submodule's own file,
// are never sent.
func diffConfigRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t)
	r.ticket(t, "Acceptance criteria\n[ ] Lines change\n")
	var b strings.Builder
	for i := 1; i <= 200; i++ {
		fmt.Fprintf(&b, "line %d far-context-marker\n", i)
	}
	write(t, r.wt, "big.txt", b.String())
	// A repository inside the worktree, added as a gitlink: what a
	// submodule is to git diff.
	sub := filepath.Join(r.wt, "sub")
	git(t, r.wt, "init", "-q", "-b", "main", sub)
	git(t, sub, "config", "user.name", "Dev")
	git(t, sub, "config", "user.email", "dev@example.invalid")
	write(t, sub, "inner.txt", "inner one\n")
	git(t, sub, "add", "inner.txt")
	git(t, sub, "commit", "-q", "-m", "one")
	git(t, r.wt, "add", "sub")
	git(t, r.wt, "add", "big.txt")
	git(t, r.wt, "commit", "-q", "-m", "chore: base")
	git(t, r.wt, "update-ref", "refs/heads/main", "HEAD")
	// Two changes on the branch and two in the index, 50 or more lines
	// apart: a wide inter-hunk context would join them.
	branch := strings.Replace(strings.Replace(b.String(), "line 100 far-context-marker", "line 100 changed", 1), "line 150 far-context-marker", "line 150 changed", 1)
	write(t, r.wt, "big.txt", branch)
	write(t, sub, "inner.txt", "inner-submodule-marker\n")
	git(t, sub, "commit", "-q", "-am", "two")
	git(t, r.wt, "add", "big.txt", "sub")
	git(t, r.wt, "commit", "-q", "-m", "feat: change two lines")
	git(t, r.wt, "notes", "add", "-m", "notes-marker", "HEAD")
	write(t, r.wt, "big.txt", strings.Replace(strings.Replace(branch, "line 30 far-context-marker", "line 30 staged", 1), "line 180 far-context-marker", "line 180 staged", 1))
	write(t, sub, "inner.txt", "inner-staged-marker\n")
	git(t, sub, "commit", "-q", "-am", "three")
	git(t, r.wt, "add", "big.txt", "sub")
	return r
}

// TestDraftDiffIgnoresContentSettings: the person's diff.* and notes
// settings do not change what a draft's diff or commit log holds. For each
// setting, every feature's prompt is the same with it as without it.
func TestDraftDiffIgnoresContentSettings(t *testing.T) {
	r := diffConfigRig(t)
	features := []ai.FeatureID{ai.FeatureCommit, ai.FeaturePR, ai.FeatureAC}
	base := map[ai.FeatureID]ai.Prepared{}
	for _, f := range features {
		p := r.mustPrepare(t, ai.Request{Feature: f})
		base[f] = p
		for _, bad := range []string{"line 10 far-context-marker", "line 125 far-context-marker", "line 190 far-context-marker", "inner-submodule-marker", "inner-staged-marker", "notes-marker"} {
			if strings.Contains(p.Prompt(), bad) {
				t.Errorf("%s: the prompt holds %q without any setting", f, bad)
			}
		}
	}
	for _, setting := range [][2]string{
		{"diff.context", "100000"},
		{"diff.interHunkContext", "100000"},
		{"diff.submodule", "diff"},
		{"diff.relative", "true"},
		{"notes.displayRef", "refs/notes/*"},
		{"log.showRoot", "true"},
	} {
		t.Run(setting[0], func(t *testing.T) {
			git(t, r.wt, "config", setting[0], setting[1])
			defer git(t, r.wt, "config", "--unset", setting[0])
			for _, f := range features {
				p := r.mustPrepare(t, ai.Request{Feature: f})
				if p.Manifest.PromptSHA256 != base[f].Manifest.PromptSHA256 {
					t.Errorf("%s: %s=%s changed the prompt", f, setting[0], setting[1])
				}
			}
		})
	}
}

// The reply feature's diff ignores the same settings.
func TestReplyDiffIgnoresContentSettings(t *testing.T) {
	f := ticketFeature(t, ai.FeatureReply)
	a := replyRepo(t, replyThread("PRRT_one", "a.go", "alice", "Why?", 1, false))
	gather := func() string {
		t.Helper()
		c, err := f.Gather(context.Background(), a, ai.Request{Feature: ai.FeatureReply})
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, p := range c.Parts {
			b.WriteString(p.Text)
		}
		return b.String()
	}
	want := gather()
	for _, setting := range [][2]string{{"diff.context", "100000"}, {"diff.interHunkContext", "100000"}, {"diff.submodule", "diff"}, {"diff.relative", "true"}} {
		cmd := exec.Command("git", "config", setting[0], setting[1])
		cmd.Dir = a.Repo.Dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		if got := gather(); got != want {
			t.Errorf("%s changed the reply draft's context", setting[0])
		}
		cmd = exec.Command("git", "config", "--unset", setting[0])
		cmd.Dir = a.Repo.Dir
		_ = cmd.Run()
	}
}
