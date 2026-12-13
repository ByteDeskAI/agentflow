package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// A git refusal reaches the caller with its code, the offending keys and
// the manual fix (ADR "Phase 9 safe worktree creation", after a session).
func TestCompareRefusedShowsTheGitFix(t *testing.T) {
	err := compareRefused(&gitx.SafeRefusal{Code: gitx.CodeGitInclude, Message: "an include in local scope",
		Keys: []string{"local .git/config include.path"}})
	var ref *aisession.Refusal
	if !errors.As(err, &ref) || ref.Code != gitx.CodeGitInclude {
		t.Fatalf("%v", err)
	}
	for _, want := range []string{"(git_include)", "local .git/config include.path", "git config --local --list --show-origin", "git config --local --unset-all"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q lacks %q", err.Error(), want)
		}
	}
	if compareRefused(nil) != nil {
		t.Error("nil is not a refusal")
	}
}
