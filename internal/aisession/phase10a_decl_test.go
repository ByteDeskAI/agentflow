package aisession_test

import (
	"context"
	"slices"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
)

// Resume runs now (lane 10A.3): an unknown session is refused not_found
// and nothing starts.
func TestResumeUnknownStartsNothing(t *testing.T) {
	r := newRig(t, aisessiontest.Script{}, aisessiontest.Settings{})
	ctx := person(context.Background())
	_, err := r.m.Start(ctx, aisession.StartRequest{Harness: "demo", Prompt: "go on", Dir: r.wt, Detach: true,
		Resume: &aisession.ResumeStart{From: aisession.NewID()}})
	if code := refusal(t, err); code != aisession.AnswerNotFound {
		t.Errorf("resume = %s", code)
	}
	ss, err := r.m.List(ctx)
	if err != nil || len(ss) != 0 {
		t.Errorf("sessions = %v, %v; want none", ss, err)
	}
}

// idle is between turns: reached only from running, and left for running,
// cancelling or ended.
func TestIdleTransitions(t *testing.T) {
	want := []aisession.State{aisession.StateRunning, aisession.StateCancelling, aisession.StateEnded}
	if got := aisession.Transitions[aisession.StateIdle]; !slices.Equal(got, want) {
		t.Errorf("idle -> %v, want %v", got, want)
	}
	for from, tos := range aisession.Transitions {
		if slices.Contains(tos, aisession.StateIdle) != (from == aisession.StateRunning) {
			t.Errorf("%s -> idle: allowed %v", from, slices.Contains(tos, aisession.StateIdle))
		}
	}
}
