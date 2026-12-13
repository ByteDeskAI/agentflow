package settings_test

import (
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/settings"
)

// The phase 9 keys loosen as the ADR's Loosens column says.
func TestAIPhase9SettingsLoosen(t *testing.T) {
	unset := func(id string) settings.Edit { return settings.Edit{ID: id, Op: settings.OpUnset} }
	cases := []struct {
		name, file string
		edit       settings.Edit
		loose      bool
		message    string
	}{
		{"review harness added", "", set("personal:ai.features.review.harnesses", []string{"claude-acp"}), true, "harness claude-acp"},
		{"review harness added to a list", "ai:\n  features:\n    review:\n      harnesses: [claude-acp]\n", set("personal:ai.features.review.harnesses", []string{"claude-acp", "codex-acp"}), true, "harness codex-acp"},
		{"review harness removed", "ai:\n  features:\n    review:\n      harnesses: [claude-acp, codex-acp]\n", set("personal:ai.features.review.harnesses", []string{"codex-acp"}), false, ""},
		{"test command set", "", set("personal:ai.compare.test_command", "make test"), true, "Sets a test command"},
		{"test command changed", "ai:\n  compare:\n    test_command: make test\n", set("personal:ai.compare.test_command", "go test ./..."), true, "Changes the test command"},
		{"test command unset", "ai:\n  compare:\n    test_command: make test\n", unset("personal:ai.compare.test_command"), false, ""},
		{"test timeout raised", "", set("personal:ai.compare.test_timeout", "30m"), true, "30m instead of 10m"},
		{"test timeout lowered", "", set("personal:ai.compare.test_timeout", "2m"), false, ""},
		{"checkout added", "", set("personal:worktree.checkouts", map[string]any{"target": "/src/target"}), true, "Lists target"},
		{"checkout path changed", "worktree:\n  checkouts:\n    target: /src/target\n", set("personal:worktree.checkouts.target", "/src/other"), true, "Changes the checkout of target"},
		{"checkout removed", "worktree:\n  checkouts:\n    target: /src/target\n", unset("personal:worktree.checkouts.target"), false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, "task-1")
			f.writePersonal(t, tc.file)
			pv, err := f.svc.Preview(t.Context(), settings.ChangeSet{Edits: []settings.Edit{tc.edit}})
			if err != nil {
				t.Fatal(err)
			}
			got := has(codes(pv), "info:loosens")
			if got != tc.loose {
				t.Fatalf("loosens = %v (%v, %+v), want %v", got, codes(pv), pv.Diagnostics, tc.loose)
			}
			if tc.loose && (len(pv.Confirm) != 1 || !strings.Contains(pv.Confirm[0].Message, tc.message)) {
				t.Fatalf("confirm %+v, want a message with %q", pv.Confirm, tc.message)
			}
		})
	}
}

func TestAIPhase9SettingsAreChecked(t *testing.T) {
	f := newFixture(t, "task-1")
	f.writePersonal(t, "ai:\n  harnesses:\n    disabled: [codex-acp]\n")
	for name, tc := range map[string]struct {
		edit     settings.Edit
		severity settings.Severity // "" for none
	}{
		"registry review harness":  {set("personal:ai.features.review.harnesses", []string{"claude-acp"}), ""},
		"bad review ID":            {set("personal:ai.features.review.harnesses", []string{"Bad ID!"}), settings.SeverityError},
		"unknown review ID":        {set("personal:ai.features.review.harnesses", []string{"nobody-has-this"}), settings.SeverityWarning},
		"disabled review ID":       {set("personal:ai.features.review.harnesses", []string{"codex-acp"}), settings.SeverityWarning},
		"nine review harnesses":    {set("personal:ai.features.review.harnesses", []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}), settings.SeverityError},
		"test command":             {set("personal:ai.compare.test_command", "go test ./..."), ""},
		"test command with a pipe": {set("personal:ai.compare.test_command", "make test | tee out"), settings.SeverityError},
		"test command with $":      {set("personal:ai.compare.test_command", "echo $HOME"), settings.SeverityError},
		"blank test command":       {set("personal:ai.compare.test_command", "   "), settings.SeverityError},
		"test timeout in range":    {set("personal:ai.compare.test_timeout", "5m"), ""},
		"test timeout too long":    {set("personal:ai.compare.test_timeout", "2h"), settings.SeverityError},
		"absolute checkout":        {set("personal:worktree.checkouts", map[string]any{"target": "/src/target"}), ""},
		"home checkout":            {set("personal:worktree.checkouts", map[string]any{"target": "~/src/target"}), ""},
		"relative checkout":        {set("personal:worktree.checkouts", map[string]any{"target": "src/target"}), settings.SeverityError},
	} {
		pv, err := f.svc.Preview(t.Context(), settings.ChangeSet{Edits: []settings.Edit{tc.edit}})
		if err != nil {
			t.Fatal(err)
		}
		var got settings.Severity
		for _, d := range pv.Diagnostics {
			// Only the ai check's own diagnostics count, so the test shows
			// that check_ai.go, not another link, finds each problem.
			if d.Code == settings.CodeAI && (d.Severity == settings.SeverityError || d.Severity == settings.SeverityWarning) {
				if got != settings.SeverityError {
					got = d.Severity
				}
			}
			if strings.Contains(d.Message, "Bad ID!") {
				t.Errorf("%s: a diagnostic quotes the invalid ID: %q", name, d.Message)
			}
		}
		if got != tc.severity {
			t.Errorf("%s: severity = %q, want %q (%+v)", name, got, tc.severity, pv.Diagnostics)
		}
	}
}
