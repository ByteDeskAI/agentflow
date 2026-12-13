package webui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aiwork"
)

// Phase 10A (ADR "Phase 10A AI projection additions"): a session shows its
// turns and queued count, and a routed draft turn's draft.json is listed
// under drafts with its session's ID and turn.
func TestAIStateTurnsAndRoutedDrafts(t *testing.T) {
	home := t.TempDir()
	st, err := aisession.OpenStore(home)
	if err != nil {
		t.Fatal(err)
	}
	caps := aisession.Caps{MaxRunning: 10, PerWorktree: 10, StartsPerHour: 100}
	s, err := st.Create(aisession.Session{ID: "ais_0123456789abcdef0123456789abcdef", Repo: "home", Worktree: t.TempDir(), Harness: "fake"}, "p", caps)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Update(s.ID, func(s *aisession.Session) error { s.Turns, s.Queued = 2, 1; return nil }); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(st.Dir(s.ID), "turns", "2")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	doc := `{"session":"` + string(s.ID) + `","feature":"commit","state":"ready","candidates":[],"turn":2}`
	if err := os.WriteFile(filepath.Join(dir, "draft.json"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	state := aiStateOf(AIOptions{Store: st}, "home", t.TempDir())
	if len(state.Sessions) != 1 || state.Sessions[0].Turns != 2 || state.Sessions[0].Queued != 1 {
		t.Fatalf("sessions %+v", state.Sessions)
	}
	if len(state.Drafts) != 1 {
		t.Fatalf("drafts %+v", state.Drafts)
	}
	d := state.Drafts[0]
	if d.Session != string(s.ID) || d.Turn != 2 || d.Feature != "commit" || d.State != "ready" || d.Draft == nil ||
		d.Route.Target != aiwork.Session || d.Route.Session != s.ID {
		t.Errorf("routed draft %+v", d)
	}
	// Another repository's console reads no draft of this session.
	if other := aiStateOf(AIOptions{Store: st}, "other", t.TempDir()); len(other.Drafts) != 0 || len(other.Sessions) != 0 {
		t.Errorf("another repository sees %d drafts, %d sessions", len(other.Drafts), len(other.Sessions))
	}
	b, _ := json.Marshal(state.Sessions[0])
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if _, ok := m["turns"]; !ok {
		t.Errorf("turns missing from %s", b)
	}
}

// Phase 10B: turn 1's draft of a session started for routed work (the
// router's New target) is listed with the new route.
func TestAIStateNewSessionDraft(t *testing.T) {
	home := t.TempDir()
	st, err := aisession.OpenStore(home)
	if err != nil {
		t.Fatal(err)
	}
	caps := aisession.Caps{MaxRunning: 10, PerWorktree: 10, StartsPerHour: 100}
	s, err := st.Create(aisession.Session{ID: "ais_0123456789abcdef0123456789abcdee", Repo: "home", Worktree: t.TempDir(), Harness: "fake",
		Feature: "ci", Ceiling: aisession.CeilingConfirm}, `{"feature":"ci"}`, caps)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(st.Dir(s.ID), "turns", "1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	doc := `{"session":"` + string(s.ID) + `","feature":"ci","state":"ready","candidates":[],"turn":1}`
	if err := os.WriteFile(filepath.Join(dir, "draft.json"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	state := aiStateOf(AIOptions{Store: st}, "home", t.TempDir())
	if len(state.Drafts) != 1 || len(state.Sessions) != 1 {
		t.Fatalf("drafts %+v, sessions %d", state.Drafts, len(state.Sessions))
	}
	if d := state.Drafts[0]; d.Turn != 1 || d.Feature != "ci" || d.Route.Target != aiwork.New || d.Route.Ceiling != aisession.CeilingConfirm {
		t.Errorf("new-session draft %+v", d)
	}
}
