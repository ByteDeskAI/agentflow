package watch_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/watch"
)

// repoBatch is the repository-wide Batch the Watcher sends for paths in
// the common git dir.
func repoBatch(tg watch.Target, rels ...string) watch.Batch {
	b := watch.Batch{Target: watch.Target{Repo: tg.Repo, CommonDir: tg.CommonDir}}
	for _, rel := range rels {
		b.Changes = append(b.Changes, watch.Change{Path: filepath.Join(tg.CommonDir, filepath.FromSlash(rel)), Kind: watch.Modified, Time: time.Now()})
	}
	return b
}

func headEvents(t *testing.T, evs []bus.Event) []bus.GitHeadChanged {
	t.Helper()
	var out []bus.GitHeadChanged
	for _, e := range evs {
		if e.Type == bus.TypeGitHeadChanged {
			out = append(out, payload[bus.GitHeadChanged](t, e))
		}
	}
	return out
}

// On a case-insensitive file system HEAD can name a branch in another case
// than its loose ref file (git switch Feature for the branch feature). A
// commit writes the file under its own name, so the changed ref and HEAD's
// ref differ in case, and HEAD must still be resolved again.
func TestCommitOnABranchNamedInAnotherCase(t *testing.T) {
	root := newRepo(t)
	if _, err := os.Stat(filepath.Join(root, ".git", "REFS")); err != nil {
		t.Skip("the file system is case-sensitive")
	}
	git(t, root, "branch", "feature")
	git(t, root, "symbolic-ref", "HEAD", "refs/heads/Feature")
	tg := target(t, root, "main")
	tr := watch.NewGitTranslator()
	ctx := context.Background()
	if err := tr.Track(ctx, tg); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "a.txt"), "two\n")
	git(t, root, "commit", "-q", "-am", "two")
	evs, err := tr.Translate(ctx, repoBatch(tg, "refs/heads/feature"))
	if err != nil {
		t.Fatal(err)
	}
	heads := headEvents(t, evs)
	if len(heads) != 1 || heads[0].OID != git(t, root, "rev-parse", "HEAD") {
		t.Fatalf("head events = %+v, want one for the commit", heads)
	}
}

// A worktree whose HEAD could not be resolved is resolved again in the
// next repository batch, whatever ref changed.
func TestHeadIsResolvedAgainAfterAFailure(t *testing.T) {
	root := newRepo(t)
	tg := target(t, root, "main")
	headFile := filepath.Join(root, ".git", "HEAD")
	good, err := os.ReadFile(headFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(headFile, []byte("not a ref\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tr := watch.NewGitTranslator()
	ctx := context.Background()
	if err := tr.Track(ctx, tg); err == nil {
		t.Fatal("Track resolved a broken HEAD")
	}
	if err := os.WriteFile(headFile, good, 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, root, "branch", "other")
	evs, err := tr.Translate(ctx, repoBatch(tg, "refs/heads/other"))
	if err != nil {
		t.Fatal(err)
	}
	heads := headEvents(t, evs)
	if len(heads) != 1 || heads[0].Ref != strings.TrimSpace(string(good))[len("ref: "):] {
		t.Fatalf("head events = %+v, want the HEAD resolved again", heads)
	}
}
