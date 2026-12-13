package aicompare

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// IDPrefix starts every compare ID: "aic_" and 16 hex.
const IDPrefix = "aic_"

// Compare states (Compare.State). StateDiscarded is never stored: it is the
// state ai.compare.changed carries when ai discard removed the record.
const (
	StateCreating  State = "creating"
	StateRunning   State = "running"
	StateEnded     State = "ended"
	StateTesting   State = "testing"
	StateDone      State = "done"
	StateFailed    State = "failed"
	StateCancelled State = "cancelled"
	StateDiscarded State = "discarded"
	// StateInvalid is never stored: ai compare status lists a record it
	// cannot trust with this state, its ID and a code, and nothing else
	// (phase 11 P9.11, P9.12). Nothing acts on it.
	StateInvalid State = "invalid"
)

// Test codes (Test.Code).
const (
	TestPassed  = "passed"
	TestFailed  = "failed"
	TestTimeout = "timeout"
	TestRefused = "refused"
)

// Plan.Tests texts.
const (
	TestsAfter         = "after the sessions end, in each worktree"
	TestsNeedsPerson   = "not_run: needs_person"
	TestsNoTestCommand = "not_run: no_test_command"
)

// Codes of this package's own refusals and run results. The session
// refusals (nested, limit_running, compare_exists and the rest) are
// aisession's; the git refusals (git_include and the rest) are gitx's.
const (
	CodeUsage       = "usage"
	CodeNeedsPerson = aisession.AnswerNeedsPerson // tests and discard: only a person at a terminal
	CodeNotFound    = "not_found"
	CodeNotEnded    = "not_ended" // tests before every run ended
	// CodeDiff: a run's changes could not be listed; the run keeps no diff.
	CodeDiff = "diff_failed"
	// CodeRecord: compare.json names a worktree, branch or harness that is
	// not the compare's own; nothing acts on it.
	CodeRecord = "record_changed"
	// CodeOutsideRoot: a run's worktree is not where a compare of this
	// repository puts it under the person's worktree.root (phase 11 P9.12),
	// for example after worktree.root changed. Nothing acts on it.
	CodeOutsideRoot = "outside_worktree_root"
	// CodeAgentCompare: tests run only for a compare a person started.
	CodeAgentCompare = "agent_compare"
	// CodeTestCommand: the test command is refused (shell characters,
	// quoting, the never-list, the boundary or the program lookup).
	CodeTestCommand = "test_command"
)

// KeepText is Plan.Keep: what happens to the worktrees.
func KeepText(id ID) string {
	return "kept until agentflow ai discard " + string(id)
}

var idRe = regexp.MustCompile(`^aic_[0-9a-f]{16}$`)

// ValidID reports whether s is a compare ID.
func ValidID(s string) bool { return idRe.MatchString(s) }

// NewID is the compare ID of a request: "aic_" and the first 16 hex of
// SHA-256 over the home common directory, the base, the harnesses in order
// and the prompt. No clock and no random part, so a preview's token applies
// (ADR "Phase 9 decisions", 2).
func NewID(common, base string, harnesses []string, prompt string) ID {
	h := sha256.New()
	for _, part := range []string{common, base, strings.Join(harnesses, "\x00"), prompt} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return ID(IDPrefix + hex.EncodeToString(h.Sum(nil))[:16])
}

var harnessIDRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// validHarness reports whether id is a harness ID that is also safe as one
// path segment (the run's worktree and file names).
func validHarness(id string) bool { return harnessIDRe.MatchString(id) }

func refuse(code, msg, fix string) error {
	return &aisession.Refusal{Code: code, Message: msg, Fix: fix}
}
