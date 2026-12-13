package mcpserver

import (
	"os"
	"testing"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/config"
)

// No test reads the user's own boundary allowances or commit identity.
func TestMain(m *testing.M) {
	app.AccountUser = func() *config.User { return &config.User{} }
	os.Exit(m.Run())
}
