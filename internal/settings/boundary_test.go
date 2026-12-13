package settings_test

import (
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/settings"
)

// The boundary and commit identity keys loosen, and are checked, as
// config.LoadUser would read them.
func TestBoundarySettingsLoosen(t *testing.T) {
	allow := map[string]any{"from": "o/home", "to": "o/target", "actions": []string{"local"}, "expires": "2026-12-31"}
	cases := []struct {
		name, file string
		edit       settings.Edit
		loose      bool
		message    string
	}{
		{"allowance added", "", set("personal:boundary.allow", []any{allow}), true, "Lets sessions in o/home change o/target (local) until 2026-12-31"},
		{"allowance removed", "boundary:\n  allow:\n    - {from: o/home, to: o/target, actions: [local], expires: 2026-12-31}\n", set("personal:boundary.allow", []any{}), false, ""},
		{"fetch is read", "", set("personal:boundary.fetch_is_read", true), true, "git fetch in other repositories"},
		{"pattern added", "", set("personal:worktree.checkout_patterns", []string{"~/GitHub/{owner}/{name}"}), true, "~/GitHub/{owner}/{name}"},
		{"forbidden e-mail dropped", "commit:\n  authors:\n    - {match: 'o/*', email: me@x.example, forbid_emails: ['*@work.example']}\n",
			set("personal:commit.authors", []any{map[string]any{"match": "o/*", "email": "me@x.example"}}), true, "*@work.example"},
		{"identity added", "", set("personal:commit.authors", []any{map[string]any{"match": "o/*", "email": "me@x.example"}}), false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, "task-1")
			f.writePersonal(t, tc.file)
			pv, err := f.svc.Preview(t.Context(), settings.ChangeSet{Edits: []settings.Edit{tc.edit}})
			if err != nil {
				t.Fatal(err)
			}
			if got := has(codes(pv), "info:loosens"); got != tc.loose {
				t.Fatalf("loosens = %v (%v, %+v), want %v", got, codes(pv), pv.Diagnostics, tc.loose)
			}
			if tc.loose && (len(pv.Confirm) != 1 || !strings.Contains(pv.Confirm[0].Message, tc.message)) {
				t.Fatalf("confirm %+v, want a message with %q", pv.Confirm, tc.message)
			}
		})
	}
}

func TestBoundarySettingsAreChecked(t *testing.T) {
	for name, edit := range map[string]settings.Edit{
		"wildcard target": set("personal:boundary.allow", []any{map[string]any{"from": "o/h", "to": "*", "actions": []string{"local"}}}),
		"star forever":    set("personal:boundary.allow", []any{map[string]any{"from": "*", "to": "o/t", "actions": []string{"local"}}}),
		"identity match":  set("personal:commit.authors", []any{map[string]any{"email": "me@x.example"}}),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "task-1")
			pv, err := f.svc.Preview(t.Context(), settings.ChangeSet{Edits: []settings.Edit{edit}})
			if err != nil {
				t.Fatal(err)
			}
			if !has(codes(pv), "error:config") {
				t.Fatalf("want error:config, got %v", codes(pv))
			}
		})
	}
}
