package policy

import (
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/config"
)

// AIWindowSource is the AutonomyDecision.WindowSource of a window the
// account's own approval_window shortened.
const AIWindowSource = "account approval_window"

// CapAIWindow makes the confirmations of agentflow's ai.* actions expire
// within window, the approval_window of the OS account's own agentflow home
// when AGENTFLOW_HOME is another folder (owner answer Q6, phase 11). Only a
// shorter window applies; other actions' windows do not change. A zero or
// negative window does nothing.
func (g *Gate) CapAIWindow(window time.Duration) {
	if window > 0 {
		g.aiWindow = window
	}
}

// capAIWindow shortens d's window to the account's for an ai.* operation.
func (g *Gate) capAIWindow(d config.AutonomyDecision, action string, related []string) config.AutonomyDecision {
	if g.aiWindow <= 0 || g.aiWindow >= d.Window || !touchesAI(action, related) {
		return d
	}
	d.Window, d.WindowSource, d.ApprovalWindow = g.aiWindow, AIWindowSource, g.aiWindow.String()
	return d
}

func touchesAI(action string, related []string) bool {
	if strings.HasPrefix(action, "ai.") {
		return true
	}
	for _, r := range related {
		if strings.HasPrefix(r, "ai.") {
			return true
		}
	}
	return false
}
