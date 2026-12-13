package ai_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/ai"
)

// The phase 10B inputs belong to their own features.
func TestSinceAndCheckInputs(t *testing.T) {
	long := strings.Repeat("c", 257)
	for _, c := range []struct {
		name string
		req  ai.Request
		ok   bool
	}{
		{"standup since", ai.Request{Feature: ai.FeatureStandup, Since: time.Hour}, true},
		{"eod since", ai.Request{Feature: ai.FeatureEOD, Since: 48 * time.Hour}, true},
		{"commit since", ai.Request{Feature: ai.FeatureCommit, Since: time.Hour}, false},
		{"ci since", ai.Request{Feature: ai.FeatureCI, Since: time.Hour}, false},
		{"since in the future", ai.Request{Feature: ai.FeatureStandup, Since: -time.Hour}, false},
		{"ci check", ai.Request{Feature: ai.FeatureCI, Check: "test (ubuntu-latest)"}, true},
		{"standup check", ai.Request{Feature: ai.FeatureStandup, Check: "test"}, false},
		{"a check name past the limit", ai.Request{Feature: ai.FeatureCI, Check: long}, false},
		{"standup with a thread", ai.Request{Feature: ai.FeatureStandup, Thread: "PRRT_1"}, false},
	} {
		err := ai.ValidateRequest(c.req)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
		if err != nil && code(t, err) != ai.CodeUsage {
			t.Errorf("%s: %v, want usage", c.name, err)
		}
	}
}

// ci is in the order, last (ADR "Phase 10B report features"); the
// features package registers it (TestEveryFeatureIsRegistered).
func TestCIInTheOrder(t *testing.T) {
	if want := []ai.FeatureID{"commit", "pr", "ticket", "ac", "reply", "standup", "eod", "ci"}; !slices.Equal(ai.IDs(), want) {
		t.Errorf("IDs = %v", ai.IDs())
	}
	if !ai.Known(ai.FeatureCI) {
		t.Fatal("ci is not a known feature ID")
	}
}
