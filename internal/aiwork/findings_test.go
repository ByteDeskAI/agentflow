package aiwork

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
)

// Phase 11 A.5 (D10): findings past the 4 KiB turn cap are left out whole,
// in order, and the turn names how many and where to read them.
func TestFindingsPromptLeavesOutWhatDoesNotFit(t *testing.T) {
	d := ai.Draft{Session: "ais_00000000000000000000000000000abc", Summary: "Two problems."}
	for i := range 10 {
		d.Findings = append(d.Findings, ai.Finding{Severity: "high", Title: fmt.Sprintf("Problem %02d", i+1), Detail: strings.Repeat("d", 500)})
	}
	p, left := FindingsPrompt(d, aisession.MaxPrompt)
	if len(p) > aisession.MaxPrompt || left < 1 || left > 9 {
		t.Fatalf("%d bytes, %d left", len(p), left)
	}
	sent := 10 - left
	for i := range 10 {
		if got, want := strings.Contains(p, fmt.Sprintf("Problem %02d", i+1)), i < sent; got != want {
			t.Errorf("finding %d in the prompt: %v", i+1, got)
		}
	}
	if !strings.Contains(p, fmt.Sprintf("%d of 10 findings left out to fit", left)) || !strings.Contains(p, "agentflow ai status "+string(d.Session)) || strings.Contains(p, "cut to fit") {
		t.Errorf("prompt %q", p)
	}

	// All of it fits: no note.
	small := ai.Draft{Session: d.Session, Findings: d.Findings[:2]}
	if p, left := FindingsPrompt(small, aisession.MaxPrompt); left != 0 || strings.Contains(p, "left out") {
		t.Errorf("small: %d left, %q", left, p)
	}

	// Not even the first fits: it is cut, the rest are left out.
	huge := ai.Draft{Session: d.Session, Findings: []ai.Finding{{Title: "Big", Detail: strings.Repeat("x", 6000)}, {Title: "Next"}}}
	p, left = FindingsPrompt(huge, aisession.MaxPrompt)
	if len(p) > aisession.MaxPrompt || left != 1 || !strings.Contains(p, "(cut to fit; 1 of 2 findings left out") || strings.Contains(p, "Next") {
		t.Errorf("huge: %d bytes, %d left, %q", len(p), left, p[:200])
	}
}
