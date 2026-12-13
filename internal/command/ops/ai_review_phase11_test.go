package ops_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/command/commandtest"
	"github.com/Helms-AI/agentflow/internal/command/ops"
	"github.com/Helms-AI/agentflow/internal/config"
)

// Phase 11 A.5: ai review --send with findings past 4 KiB sends what fits
// and states the left-out count in the turn and in what it prints.
func TestPhase11ReviewSendNamesLeftOutFindings(t *testing.T) {
	r := newDraftOps(t, config.Autonomy{})
	m := routed(t, r)
	d := ai.Draft{Session: "ais_00000000000000000000000000000def", Feature: ai.FeatureReview, State: ai.DraftReady}
	for i := range 12 {
		d.Findings = append(d.Findings, ai.Finding{Severity: "low", Title: fmt.Sprintf("Finding title %d", i+1), Detail: strings.Repeat("y", 400)})
	}
	_, inv := recording()
	env := &commandtest.Env{App: r.a, Answer: true}
	var err error
	out := captureStdout(t, func() { err = ops.SendFindingsForTest(t.Context(), r.a, env, inv, d) })
	if err != nil || len(m.turns) != 1 {
		t.Fatalf("sent: %v %+v\n%s", err, m.turns, out)
	}
	p := m.prompt[0]
	if len(p) > aisession.MaxPrompt {
		t.Fatalf("prompt of %d bytes", len(p))
	}
	var left int
	idx := strings.Index(out, " of the 12 findings did not fit in one turn")
	if idx < 0 || !strings.Contains(out, "agentflow ai status "+string(d.Session)) {
		t.Fatalf("output:\n%s", out)
	}
	start := strings.LastIndex(out[:idx], "\n") + 1
	if _, err := fmt.Sscanf(out[start:idx], "%d", &left); err != nil || left < 1 {
		t.Fatalf("left-out count in %q", out[start:idx])
	}
	if !strings.Contains(p, fmt.Sprintf("%d of 12 findings left out to fit", left)) {
		t.Errorf("the turn does not name %d left out: %q", left, p)
	}
}
