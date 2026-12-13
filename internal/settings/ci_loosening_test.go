package settings_test

import (
	"testing"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/settings"
)

// Turning CI job log tails on, or setting CI triage's harness, loosens: under
// console.autonomy: suggest an agent gets the commands and no token, and
// nothing is written.
func TestCIKeysAnswerToConsoleAutonomy(t *testing.T) {
	const personal = "autonomy:\n  actions:\n    console.autonomy: suggest\n"
	for name, edit := range map[string]settings.Edit{
		"logs on":     set("personal:ai.features.ci.logs", true),
		"harness set": set("personal:ai.features.ci.harness", "claude-acp"),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "task-1")
			f.writePersonal(t, personal)
			out, err := f.svc.Save(t.Context(), settings.ChangeSet{Edits: []settings.Edit{edit}}, "", f.app.GateOperation)
			if err != nil {
				t.Fatal(err)
			}
			if p, ok := out.(*app.Pending); !ok || p.Status != "suggest" || p.ConfirmToken != "" {
				t.Fatalf("save returned %#v", out)
			}
			if got := f.personal(t); got != personal {
				t.Errorf("the personal settings changed:\n%s", got)
			}
		})
	}
}
