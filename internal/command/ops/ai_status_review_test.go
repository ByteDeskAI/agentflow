package ops

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
)

// `ai status` prints a finished review's findings, and a draft's
// candidates.
func TestPrintFinishedDraft(t *testing.T) {
	var b bytes.Buffer
	review := ai.Draft{Session: "s1", Feature: ai.FeatureReview, State: ai.DraftReady,
		Findings: []ai.Finding{{Target: &ai.Target{Index: 1, Kind: "file", Label: "a.go"}, Line: 3, Severity: "high", Title: "nil map write"}}}
	if err := printFinishedDraft(&b, review); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Review s1: ready", "Finding 1: high, file 1: a.go, line 3", "  | nil map write", "Nothing was posted."} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("review output lacks %q:\n%s", want, b.String())
		}
	}
	b.Reset()
	draft := ai.Draft{Session: "s2", Feature: ai.FeatureCommit, State: ai.DraftReady, Candidates: []ai.Candidate{{Operation: "commit"}}}
	if err := printFinishedDraft(&b, draft); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Candidate 1: commit") || strings.Contains(b.String(), "Finding") {
		t.Errorf("draft output:\n%s", b.String())
	}
}
