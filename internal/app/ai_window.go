package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/config"
)

// accountAgentflowHome is the OS account's own agentflow home. A test
// binary never reads the developer's own one: there it is "" unless a
// test replaces this.
var accountAgentflowHome = func() (string, error) {
	if testing.Testing() {
		return "", nil
	}
	return config.AccountAgentflowHome()
}

// accountAIWindow is the approval window of the OS account's own agentflow
// home when home is another folder that exists: its approval_window, or
// the default when it sets none (owner answer Q6: the account's stricter
// settings win, as a session's account layer reads them). It is 0 when
// there is no such home. A failed account lookup, a home that cannot be
// checked, or a file there that does not load gives the shortest window.
func accountAIWindow(home string) time.Duration {
	acct, err := accountAgentflowHome()
	switch {
	case err != nil:
		return config.MinApprovalWindow // the account could not be looked up
	case acct == "" || sameFolder(acct, home):
		return 0
	}
	if _, err := os.Stat(acct); errors.Is(err, fs.ErrNotExist) {
		return 0
	} else if err != nil {
		return config.MinApprovalWindow
	}
	u, err := config.LoadUserAt(acct)
	if err != nil {
		return config.MinApprovalWindow
	}
	if u.ApprovalWindow == nil {
		return config.DefaultApprovalWindow
	}
	return *u.ApprovalWindow
}

func sameFolder(a, b string) bool {
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		a = ra
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
