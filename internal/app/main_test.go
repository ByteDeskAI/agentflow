package app

import (
	"os"
	"testing"

	"github.com/Helms-AI/agentflow/internal/config"
)

// No app test reads the user's own boundary allowances or commit identity
// (~/.agentflow/config.yml of the account); a test that needs them replaces
// AccountUser itself.
func TestMain(m *testing.M) {
	AccountUser = func() *config.User { return &config.User{} }
	os.Exit(m.Run())
}
