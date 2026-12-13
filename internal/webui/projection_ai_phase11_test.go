package webui

import (
	"encoding/json"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// Phase 11 (A.1, A.2, B.12): each transcript item carries its turn and
// requester, and a dropped queued turn's record says which turn and why.
func TestAIStateItemTurnsAndDroppedTurns(t *testing.T) {
	st, err := aisession.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	caps := aisession.Caps{MaxRunning: 10, PerWorktree: 10, StartsPerHour: 100}
	s, err := st.Create(aisession.Session{ID: "ais_0123456789abcdef0123456789abcdef", Repo: "home", Worktree: t.TempDir(), Harness: "fake"}, "p", caps)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"dropped_turn": 3, "code": "cancelled"})
	if _, err := st.Append(s.ID,
		aisession.Item{Kind: aisession.ItemMessage, Text: "first answer", Turn: 1, Requester: aisession.TurnByPerson},
		aisession.Item{Kind: aisession.ItemMessage, Text: "second answer", Turn: 2, Requester: aisession.TurnByConsole},
		aisession.Item{Kind: aisession.ItemInfo, Text: "Queued turn 3 was dropped: cancelled.", Turn: 3, Requester: aisession.TurnByAgent, Data: data},
	); err != nil {
		t.Fatal(err)
	}
	state := aiStateOf(AIOptions{Store: st}, "home", t.TempDir())
	if len(state.Sessions) != 1 {
		t.Fatalf("sessions %+v", state.Sessions)
	}
	var got []AIItem
	for _, it := range state.Sessions[0].Items {
		if it.Kind != aisession.ItemPrompt {
			got = append(got, it)
		}
	}
	if len(got) != 3 || got[0].Turn != 1 || got[0].Requester != "person" || got[0].Dropped != nil ||
		got[1].Turn != 2 || got[1].Requester != "console" ||
		got[2].Turn != 3 || got[2].Requester != "agent" || got[2].Dropped == nil || *got[2].Dropped != (AIDroppedTurn{Turn: 3, Code: "cancelled"}) {
		b, _ := json.Marshal(got)
		t.Fatalf("items %s", b)
	}
}

// #285 review: only the requesters the host records reach the projection.
func TestAIItemRequesterIsAllowListed(t *testing.T) {
	for in, want := range map[string]string{
		aisession.TurnByPerson: "person", aisession.TurnByAgent: "agent", aisession.TurnByConsole: "console",
		"": "", "admin": "", "Person": "", "person\u202e": "", "<b>x</b>": "",
	} {
		if got := aiItemOf(aisession.Item{Kind: aisession.ItemMessage, Requester: in}).Requester; got != want {
			t.Errorf("requester %q shown as %q, want %q", in, got, want)
		}
	}
}

// Phase 11 UI review: a session started for draft work carries its feature,
// so the console can say that Agentflow built its first prompt. An ai run
// session carries none.
func TestAIStateSessionFeature(t *testing.T) {
	st, err := aisession.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	caps := aisession.Caps{MaxRunning: 10, PerWorktree: 10, StartsPerHour: 100}
	if _, err := st.Create(aisession.Session{ID: "ais_0123456789abcdef0123456789abcdef", Repo: "home", Worktree: t.TempDir(), Harness: "fake", Feature: "ci"}, "manifest", caps); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(aisession.Session{ID: "ais_fedcba9876543210fedcba9876543210", Repo: "home", Worktree: t.TempDir(), Harness: "fake"}, "my own prompt", caps); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range aiStateOf(AIOptions{Store: st}, "home", t.TempDir()).Sessions {
		got[s.ID] = s.Feature
	}
	if len(got) != 2 || got["ais_0123456789abcdef0123456789abcdef"] != "ci" || got["ais_fedcba9876543210fedcba9876543210"] != "" {
		t.Fatalf("features %v", got)
	}
	b, err := json.Marshal(AISession{ID: "x"})
	if err != nil || containsKey(b, "feature") {
		t.Fatalf("a session without a feature sends the key: %s %v", b, err)
	}
}

func containsKey(b []byte, key string) bool {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(b, &m)
	_, ok := m[key]
	return ok
}
