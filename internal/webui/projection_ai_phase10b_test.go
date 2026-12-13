package webui

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// Phase 10B (ADR "Phase 10B AI projection additions"): the stream sends
// history and usage rows as lists, empty rather than null.
func TestAIStateHistoryAndUsageListsAreNeverNull(t *testing.T) {
	raw, err := json.Marshal(aiStateOf(AIOptions{}, "repo", t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		History json.RawMessage `json:"history"`
		Usage   struct {
			Rows json.RawMessage `json:"rows"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if string(got.History) != "[]" || string(got.Usage.Rows) != "[]" {
		t.Fatalf("history = %s, usage.rows = %s, want [] and []", got.History, got.Usage.Rows)
	}
}

// The state's history is this repository's ended sessions and drafts,
// compare runs included, and no other repository's.
func TestAIStateHistory(t *testing.T) {
	st, err := aisession.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	here, there := t.TempDir(), t.TempDir()
	add := func(common, kind string, ended bool) string {
		s, err := st.Create(aisession.Session{ID: aisession.NewID(), Repo: "home", Common: common, Worktree: common, Harness: "fake", Kind: kind}, "Say hello", aisession.Caps{})
		if err != nil {
			t.Fatal(err)
		}
		if ended {
			if _, err := st.Update(s.ID, func(s *aisession.Session) error { s.State = aisession.StateEnded; return nil }); err != nil {
				t.Fatal(err)
			}
		}
		return string(s.ID)
	}
	run := add(here, "", true)
	compare := add(here, aisession.KindCompare, true)
	add(here, "", false)
	add(there, "", true)

	p := &aiProjection{repo: &repoEvents{id: "home", common: here}, runtime: func() AIOptions { return AIOptions{Store: st} }}
	raw, err := p.State(context.Background(), ProjectionKey{Repo: "home"})
	if err != nil {
		t.Fatal(err)
	}
	var got AIState
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.History) != 2 || got.History[0].Session != compare || got.History[1].Session != run {
		t.Fatalf("history %+v", got.History)
	}
	if h := got.History[1]; h.Prompt != "Say hello" || !h.Transcript || h.Resumable || h.Harness != "fake" || h.CreatedAt.IsZero() {
		t.Errorf("entry %+v", h)
	}
}
