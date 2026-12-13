package aisession_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
)

// Phase 11 (ADR "Phase 11", lane 11.5), against the fake agent.

// A.1: every stored transcript item names its turn and the requester of
// that turn: the person's turns 1 and 3, an agent's turn 2.
func TestPhase11TranscriptNamesTurnAndRequester(t *testing.T) {
	r := newDraftRig(t, acptest.MultiTurn(), staySettings(time.Minute, 0))
	ctx := person(context.Background())
	s := r.run(t, ctx, "Say hello")
	r.waitFor(t, s.ID, "idle", idleAfter(1))
	aisession.EnqueueForTest(t, r.home, s.ID, "From an agent", aisession.FollowUp{
		By: aisession.Requester{Kind: aisession.RequesterAgent, Surface: aisession.SurfaceMCP}, Record: "From an agent"})
	r.waitFor(t, s.ID, "turn 2", idleAfter(2))
	if _, err := r.m.FollowUp(ctx, s.ID, "Back to me", aisession.FollowUp{}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, s.ID, "turn 3", idleAfter(3))
	_, _ = r.m.Cancel(ctx, s.ID)
	r.d.Wait(t, s.ID, 60*time.Second)

	items, _, err := r.m.Items(ctx, s.ID, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]string{1: aisession.TurnByPerson, 2: aisession.TurnByAgent, 3: aisession.TurnByPerson}
	prompts := map[int]bool{}
	for _, it := range items {
		if it.Turn < 1 || it.Turn > 3 || it.Requester != want[it.Turn] {
			t.Errorf("item %d (%s, %q): turn %d, requester %q", it.Seq, it.Kind, it.Text, it.Turn, it.Requester)
		}
		if it.Kind == aisession.ItemPrompt {
			prompts[it.Turn] = true
		}
	}
	if len(prompts) != 3 {
		t.Errorf("prompt items for turns %v", prompts)
	}
}

// A.2: a cancel drops every queued turn, and the store keeps one record per
// dropped turn with its reason.
func TestPhase11DroppedTurnsAreStored(t *testing.T) {
	r := newDraftRig(t, acptest.SessionHang(), aisessiontest.Settings{AgentStart: true})
	ctx := person(context.Background())
	s := r.run(t, ctx, "Work slowly")
	r.waitFor(t, s.ID, "waiting", func(s aisession.Session) bool { return s.State == aisession.StateWaiting })
	for range aisession.MaxQueued {
		if _, err := r.m.FollowUp(ctx, s.ID, "queued prompt", aisession.FollowUp{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.m.Cancel(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	r.d.Wait(t, s.ID, 60*time.Second)
	items, _, err := r.m.Items(ctx, s.ID, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	var turns []int
	for _, it := range items {
		var d struct {
			Dropped int    `json:"dropped_turn"`
			Code    string `json:"code"`
		}
		if json.Unmarshal(it.Data, &d) != nil || d.Dropped == 0 {
			continue
		}
		if it.Kind != aisession.ItemInfo || d.Code != aisession.CodeCancelled || it.Turn != d.Dropped || it.Requester != aisession.TurnByPerson {
			t.Errorf("dropped record %+v", it)
		}
		turns = append(turns, it.Turn)
	}
	if len(turns) != aisession.MaxQueued || turns[0] != 2 {
		t.Errorf("dropped turns stored: %v", turns)
	}
}
