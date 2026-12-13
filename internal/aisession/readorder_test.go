package aisession_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
)

// A request belongs to the turn whose prompt was outstanding when it was
// read, not to the turn running when its handler runs: every request
// handler here is held 1 s (SetRequestDelayForTest), so it runs in a later
// turn than the one it was read in.

func asyncRead(path string) acptest.Step {
	return acptest.Step{Ask: &acptest.Ask{Read: acptest.JSON(map[string]any{"path": path})}, Async: true}
}

// readAnswers is what the fake was answered for its reads after start n.
func readAnswers(t *testing.T, log string, n int) []string {
	t.Helper()
	var out []string
	for _, e := range methodsAfterStart(t, log, n) {
		if e.Asked == acp.MethodReadTextFile {
			out = append(out, e.ErrData)
		}
	}
	return out
}

// R20: a read sent during the replay whose handler runs while turn 1 runs
// is still denied resume_replay.
func TestLateReplayedRequestIsDenied(t *testing.T) {
	script := acptest.MultiTurn()
	// The fake sends an Async ask from a goroutine: the pause lets it write
	// the read before the load is answered, so it is a replayed request and
	// not one read after the first prompt (the CI flake).
	script.Load = append([]acptest.Step{asyncRead("{cwd}/README.md"), {Sleep: "300ms"}}, script.Load[0])
	script.Steps = []acptest.Step{{Sleep: "3s"}} // turn 1 runs while the read is handled
	r := newDraftRig(t, script, aisessiontest.Settings{AgentStart: true})
	ctx := person(context.Background())
	old := r.ended(t, ctx, "Say hello")
	aisession.SetRequestDelayForTest(t, time.Second)
	s, err := r.resume(ctx, old.ID, "Continue")
	if err != nil {
		t.Fatal(err)
	}
	end := r.d.Wait(t, s.ID, 60*time.Second)
	if end.Code != aisession.CodeEndTurn {
		t.Fatalf("ended %q", end.Code)
	}
	if got := readAnswers(t, r.log, 2); strings.Join(got, ",") != aisession.CodeResumeReplay {
		t.Errorf("the late replayed read was answered %q, want resume_replay", got)
	}
	if end.Counters.Allowed != 0 {
		t.Errorf("allowed %d", end.Counters.Allowed)
	}
}

// F1: a read sent during turn 1 whose handler runs in turn 2, and a read
// sent between turns whose handler runs in turn 2, are both refused
// between_turns.
func TestLateRequestKeepsItsTurn(t *testing.T) {
	for _, tc := range []struct {
		name   string
		script func(*acptest.SessionScript)
	}{
		{"read during turn 1", func(s *acptest.SessionScript) { s.Steps = []acptest.Step{asyncRead("{cwd}/README.md")} }},
		{"read between turns", func(s *acptest.SessionScript) { s.AfterFirst = []acptest.Step{asyncRead("{cwd}/README.md")} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := acptest.MultiTurn()
			tc.script(script)
			script.LaterSteps = []acptest.Step{{Sleep: "3s"}} // turn 2 runs while the read is handled
			r := newDraftRig(t, script, staySettings(time.Minute, 0))
			aisession.SetRequestDelayForTest(t, time.Second)
			ctx := person(context.Background())
			s := r.run(t, ctx, "Say hello")
			r.waitFor(t, s.ID, "idle after turn 1", idleAfter(1))
			time.Sleep(400 * time.Millisecond) // the between-turns read is read now
			if _, err := r.m.FollowUp(ctx, s.ID, "Again", aisession.FollowUp{}); err != nil {
				t.Fatal(err)
			}
			r.waitFor(t, s.ID, "idle after turn 2", idleAfter(2))
			_, _ = r.m.Cancel(ctx, s.ID)
			end := r.d.Wait(t, s.ID, 60*time.Second)
			if got := readAnswers(t, r.log, 1); strings.Join(got, ",") != aisession.VerdictBetweenTurns {
				t.Errorf("the late read was answered %q, want between_turns", got)
			}
			if end.Counters.Allowed != 0 {
				t.Errorf("allowed %d", end.Counters.Allowed)
			}
		})
	}
}
