package policy

import (
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/config"
)

// Q6: the account's shorter approval_window applies to ai.* confirmations
// only; a longer one, and every other action, keep their window.
func TestCapAIWindowShortensOnlyAIActions(t *testing.T) {
	window := 30 * time.Minute
	user := &config.User{ApprovalWindow: &window}
	g, err := NewGate(t.TempDir(), config.Autonomy{Local: config.Confirm, Remote: config.Confirm}, "cli")
	if err != nil {
		t.Fatal(err)
	}
	g.Configure(t.TempDir(), user, &config.Repo{})
	g.CapAIWindow(2 * time.Minute)
	if d := g.Explain(Remote, "ai.run", nil, false); d.Window != 2*time.Minute || d.WindowSource != AIWindowSource {
		t.Errorf("ai.run: %v from %s", d.Window, d.WindowSource)
	}
	if d := g.Explain(Remote, "comment", []string{"ai.review"}, false); d.Window != 2*time.Minute {
		t.Errorf("an operation with an ai.* effect: %v", d.Window)
	}
	if d := g.Explain(Remote, "comment", nil, false); d.Window != window {
		t.Errorf("comment: %v, want the session home's %v", d.Window, window)
	}
	g.CapAIWindow(time.Hour)
	if d := g.Explain(Remote, "ai.run", nil, false); d.Window != window {
		t.Errorf("a longer account window won: %v", d.Window)
	}
	if d, err := g.Check(Remote, "ai.review", map[string]string{"x": "y"}, "", false); err != nil || d.Approval != nil && d.Approval.ExpiresAt.After(time.Now().Add(window+time.Minute)) {
		t.Errorf("check: %+v %v", d, err)
	}
}
