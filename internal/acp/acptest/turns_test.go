package acptest_test

import (
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/acp/acptest"
)

// --mode=multi-turn answers every prompt of one session, naming the turn,
// and plays the valid draft answer for a prompt holding a draft line.
func TestMultiTurnMode(t *testing.T) {
	s := launch(t, acptest.SessionModeScripts["multi-turn"](), nil)
	id := s.start(t)
	for n, text := range []string{"Say hello", "Again"} {
		resp, err := s.promptText(t, id, text)
		if err != nil || resp.StopReason != acp.StopEndTurn {
			t.Fatalf("turn %d: %+v %v", n+1, resp, err)
		}
	}
	resp, err := s.promptText(t, id, "the frame first\n"+draftPrompt("commit"))
	if err != nil || resp.StopReason != acp.StopEndTurn {
		t.Fatalf("draft turn: %+v %v", resp, err)
	}
	got := strings.Join(s.chunks(), "")
	want := "Turn 1 done.Turn 2 done." + acptest.DraftAnswers[acptest.DraftValid]["commit"]
	if got != want {
		t.Errorf("chunks %q, want %q", got, want)
	}
}
