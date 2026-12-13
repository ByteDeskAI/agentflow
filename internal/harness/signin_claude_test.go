package harness

import (
	"context"
	"testing"

	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
)

// #119.1: claude auth status exiting 1 is signed out only with the
// documented authMethod line; any other output is unknown.
func TestClaudeSignedOutNeedsTheKnownLine(t *testing.T) {
	overlay, err := LoadOverlay()
	if err != nil {
		t.Fatal(err)
	}
	claude := overlay["claude-acp"]
	if claude.StatusSignedOutLine == "" {
		t.Fatal("claude-acp has no status_signed_out_line")
	}
	for _, c := range []struct {
		name, line, status, code string
	}{
		{"documented line", claude.StatusSignedOutLine, SignedOut, CodeSignedOut},
		{"no output", "", SignInUnknown, CodeExitCode},
		{"other failure", "Error: network unreachable", SignInUnknown, CodeExitCode},
		{"compact JSON", `{"authMethod":"none"}`, SignInUnknown, CodeExitCode},
	} {
		t.Run(c.name, func(t *testing.T) {
			check, _ := newTestCheck(t)
			d := harnessdef.Definition{StatusSignedIn: claude.StatusSignedIn, StatusSignedOut: claude.StatusSignedOut,
				StatusSignedOutLine: claude.StatusSignedOutLine}
			f, _ := statusFound(t, 1, c.line, d)
			if v := check.Check(context.Background(), f, person()); v.Status != c.status || v.Code != c.code {
				t.Fatalf("got %+v, want %s/%s", v, c.status, c.code)
			}
		})
	}
}
