package features

import (
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
)

// Every feature's own task and example, with the fixed frame, pass the
// last check on the built prompt (the assignment rule included), so
// agentflow's own text never refuses a draft.
func TestFeatureTextPassesLastCheck(t *testing.T) {
	fs := ai.Features()
	if f, ok := ai.Lookup(ai.FeatureReview); ok {
		fs = append(fs, f)
	}
	if len(fs) < 5 {
		t.Fatalf("only %d features registered", len(fs))
	}
	for _, f := range fs {
		b := ai.PromptBuilder{Feature: f.ID(), Task: f.Task(), Example: f.Example(),
			Targets: []ai.Target{{Index: 1, Kind: "file", ID: "x", Label: "a"}},
			Parts:   []ai.Part{{Kind: ai.PartText, Label: "l", Source: "s", Text: "t"}}}.Build()
		if ai.PromptSecret(b.Prompt) {
			t.Errorf("%s: its own prompt text fails the last check", f.ID())
		}
	}
}
