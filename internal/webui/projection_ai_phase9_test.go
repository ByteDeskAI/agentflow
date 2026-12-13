package webui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// With no store, and before lane 9.1 fills them, the phase 9 lists are
// empty arrays, never null: the page always gets the same shape.
func TestAIStatePhase9ListsAreEmptyArrays(t *testing.T) {
	b, err := json.Marshal(aiStateOf(AIOptions{}, "0123456789abcdef", t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"delegations":[]`, `"compares":[]`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("state %s has no %s", b, want)
		}
	}
}

// TestAIStateDelegationsAndCompareRuns: the home repository lists only its
// own delegations, each with its session's state and asks once started;
// a compare run is never listed among the sessions.
func TestAIStateDelegationsAndCompareRuns(t *testing.T) {
	home := t.TempDir()
	st, err := aisession.OpenStore(home)
	if err != nil {
		t.Fatal(err)
	}
	mine, other := filepath.Join(t.TempDir(), ".git"), filepath.Join(t.TempDir(), ".git")
	caps := aisession.Caps{MaxRunning: 10, PerWorktree: 10, StartsPerHour: 100, DraftsPerWorktree: 10, DraftsPerHour: 100}
	s, err := st.Create(aisession.Session{ID: "ais_0123456789abcdef0123456789abcdef", Repo: "target", Worktree: t.TempDir(), Harness: "fake",
		Origin: mine, Delegation: "aid_0123456789abcdef"}, "p", caps)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(aisession.Session{ID: "ais_1123456789abcdef0123456789abcdef", Repo: "home", Worktree: t.TempDir(), Harness: "fake",
		Compare: "aic_0123456789abcdef"}, "p", caps); err != nil {
		t.Fatal(err)
	}
	for id, origin := range map[string]string{"aid_0123456789abcdef": mine, "aid_1123456789abcdef": other} {
		rec := aisession.DelegationRecord{ID: id, State: aisession.DelegationCreating, Origin: origin, Target: "target", Branch: "delegate/" + id, Start: strings.Repeat("a", 40)}
		if id == "aid_0123456789abcdef" {
			rec.State, rec.Session = aisession.DelegationStarted, s.ID
		}
		if err := aisession.CreateDelegation(home, rec); err != nil {
			t.Fatal(err)
		}
	}
	got := aiDelegationsOf(st, aisession.StoreHome(st), mine, t.TempDir())
	if len(got) != 1 || got[0].ID != "aid_0123456789abcdef" || got[0].Session == nil || got[0].State != string(s.State) || got[0].Start != strings.Repeat("a", 12) {
		t.Fatalf("delegations %+v", got)
	}
	state := aiStateOf(AIOptions{Store: st}, "home", t.TempDir())
	if len(state.Sessions) != 0 {
		t.Fatalf("a compare run is listed: %+v", state.Sessions)
	}
}

// TestAIStateCompareRuns: each run carries its branch, its session's state
// and waiting asks, diff_code, files_listed and unasked (the larger of the
// record's and the session's count, ended or not). An ended run with a kept
// diff and no changes lists its (empty) files; a refused diff lists none;
// a running run lists none yet.
func TestAIStateCompareRuns(t *testing.T) {
	home := t.TempDir()
	st, err := aisession.OpenStore(home)
	if err != nil {
		t.Fatal(err)
	}
	common := filepath.Join(t.TempDir(), "repo", ".git")
	caps := aisession.Caps{MaxRunning: 10, PerWorktree: 10, StartsPerHour: 100, DraftsPerWorktree: 10, DraftsPerHour: 100}
	id := "aic_0123456789abcdef"
	root := compareRoot(t, home)
	wt := func(h string) string { return filepath.Join(root, "repo", "compare", id, h+"-"+id) }
	ids := map[string]aisession.ID{"a": "ais_a123456789abcdef0123456789abcdef", "b": "ais_b123456789abcdef0123456789abcdef", "c": "ais_c123456789abcdef0123456789abcdef"}
	for h, sid := range ids {
		if _, err := st.Create(aisession.Session{ID: sid, Repo: "home", Worktree: t.TempDir(), Harness: h, Compare: id}, "p", caps); err != nil {
			t.Fatal(err)
		}
		if h != "c" {
			// a: the ended session counts 2 where an older record holds none. b: the record holds more than the session.
			if _, err := st.Update(sid, func(s *aisession.Session) error {
				s.State = aisession.StateEnded
				s.Counters.Unasked = map[string]int{"a": 2, "b": 1}[h]
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := st.PutAsk(aisession.AskRecord{ID: "ask_0123456789abcdef", Session: ids["c"], Kind: aisession.KindWrite}); err != nil {
		t.Fatal(err)
	}
	rec := map[string]any{"id": id, "common": common, "branch": "feature", "base": strings.Repeat("b", 40), "state": "running",
		"runs": []map[string]any{
			{"harness": "a", "session": ids["a"], "branch": "compare/" + id + "/a", "worktree": wt("a"), "files": []string{}, "diff_bytes": 0},
			{"harness": "b", "session": ids["b"], "branch": "compare/" + id + "/b", "worktree": wt("b"), "diff_code": "git_include", "unasked": 3},
			{"harness": "c", "session": ids["c"], "branch": "compare/" + id + "/c", "worktree": wt("c")},
		}}
	b, _ := json.Marshal(rec)
	dir := filepath.Join(home, "ai", "compares", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "compare.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	got := aiComparesOf(st, aisession.StoreHome(st), common, t.TempDir())
	if len(got) != 1 || got[0].Branch != "feature" || len(got[0].Runs) != 3 {
		t.Fatalf("compares %+v", got)
	}
	runs := map[string]AICompareRun{}
	for _, r := range got[0].Runs {
		runs[r.Harness] = r
	}
	if r := runs["a"]; !r.FilesListed || r.Files == nil || len(r.Files) != 0 || r.DiffCode != "" || r.Branch != "compare/"+id+"/a" || r.State != string(aisession.StateEnded) {
		t.Errorf("a: %+v", r)
	}
	if runs["a"].Unasked != 2 || runs["b"].Unasked != 3 || runs["c"].Unasked != 0 {
		t.Errorf("unasked is not the larger of the record's and the session's count: a %d, b %d, c %d", runs["a"].Unasked, runs["b"].Unasked, runs["c"].Unasked)
	}
	if r := runs["b"]; r.FilesListed || r.DiffCode != "git_include" {
		t.Errorf("b: %+v", r)
	}
	if r := runs["c"]; r.FilesListed || r.Asks != 1 || r.State == string(aisession.StateEnded) {
		t.Errorf("c: %+v", r)
	}
	if other := aiComparesOf(st, aisession.StoreHome(st), filepath.Join(t.TempDir(), ".git"), t.TempDir()); len(other) != 0 {
		t.Errorf("another repository sees %+v", other)
	}
}

// compareRoot sets a resolved temporary worktree.root in home's settings
// and returns it.
func compareRoot(t *testing.T, home string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yml"), []byte("worktree:\n  root: "+root+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// #281: the console lists compares as ai compare status does: a refused
// record, and one whose runs lie outside the person's worktree.root, are
// listed as invalid with their ID and code only, never left out.
func TestAIStateCompareInvalidRecords(t *testing.T) {
	home := t.TempDir()
	st, err := aisession.OpenStore(home)
	if err != nil {
		t.Fatal(err)
	}
	common := filepath.Join(t.TempDir(), "repo", ".git")
	root := compareRoot(t, home)
	write := func(id string, rec map[string]any) {
		t.Helper()
		b, _ := json.Marshal(rec)
		dir := filepath.Join(home, "ai", "compares", id)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "compare.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(id, base string) map[string]any {
		return map[string]any{"harness": "a", "branch": "compare/" + id + "/a", "worktree": filepath.Join(base, "repo", "compare", id, "a-"+id)}
	}
	const changed, outside, good = "aic_1111111111111111", "aic_2222222222222222", "aic_3333333333333333"
	write(changed, map[string]any{"id": changed, "common": common, "state": "ended", "runs": []map[string]any{{"harness": "a", "branch": "main", "worktree": "/elsewhere"}}})
	write(outside, map[string]any{"id": outside, "common": common, "state": "ended", "runs": []map[string]any{run(outside, t.TempDir())}})
	write(good, map[string]any{"id": good, "common": common, "state": "ended", "runs": []map[string]any{run(good, root)}})
	// More valid compares than the console lists: the invalid ones stay listed.
	for i := range aiMaxCompares {
		id := fmt.Sprintf("aic_9%015d", i)
		write(id, map[string]any{"id": id, "common": common, "state": "ended", "created_at": time.Now().Add(time.Duration(i) * time.Second), "runs": []map[string]any{run(id, root)}})
	}
	got := map[string]AICompare{}
	for _, c := range aiComparesOf(st, aisession.StoreHome(st), common, t.TempDir()) {
		got[c.ID] = c
	}
	if c := got[changed]; c.State != "invalid" || c.Code != "record_changed" || len(c.Runs) != 0 {
		t.Errorf("a changed record: %+v", c)
	}
	if c := got[outside]; c.State != "invalid" || c.Code != "outside_worktree_root" || len(c.Runs) != 0 {
		t.Errorf("a record outside worktree.root: %+v", c)
	}
	if _, ok := got[good]; ok || len(got) != aiMaxCompares+2 {
		t.Errorf("listed %d compares (the oldest valid one too: %v), want the newest %d and both invalid ones", len(got), ok, aiMaxCompares)
	}
	if c := got[fmt.Sprintf("aic_9%015d", 0)]; c.State != "ended" || len(c.Runs) != 1 || c.Tests == "" {
		t.Errorf("a valid record: %+v", c)
	}
	if c := got[changed]; c.Tests != "" {
		t.Errorf("an invalid record has a tests line: %q", c.Tests)
	}
}
