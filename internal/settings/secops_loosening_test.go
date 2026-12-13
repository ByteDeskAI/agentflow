package settings_test

import (
	"slices"
	"testing"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/settings"
)

// R36 (ADR "Phase 11 restrictive readings"): turning SecOps off is a
// loosening edit. The Save review lists it, the confirmation names it, and
// under console.autonomy: suggest an agent gets no token.
func TestSecOpsOffLoosens(t *testing.T) {
	off := settings.ChangeSet{Edits: []settings.Edit{set("repo:secops.provider", "none")}}
	loosens := func(pv settings.Preview) bool {
		return slices.ContainsFunc(pv.Confirm, func(c settings.Confirmation) bool {
			return c.ID == "repo:secops.provider" && c.Reason == settings.CodeLoosens
		})
	}

	f := newFixture(t, "task-1")
	pv, err := f.svc.Preview(t.Context(), off)
	if err != nil || pv.Status != settings.StatusOK || !loosens(pv) || !has(codes(pv), "info:loosens") {
		t.Fatalf("preview %+v, %v", pv, err)
	}
	out, err := f.svc.Save(t.Context(), off, "", f.app.GateOperation)
	if p, ok := out.(*app.Pending); err != nil || !ok || p.Status != "needs_confirmation" || p.ConfirmToken == "" {
		t.Fatalf("an agent's save: %#v, %v; want needs_confirmation", out, err)
	}

	// Choosing it again does not loosen.
	f.writeRepo(t, "secops:\n  provider: none\n")
	on := settings.ChangeSet{Edits: []settings.Edit{set("repo:secops.provider", "github")}}
	if pv, err := f.svc.Preview(t.Context(), on); err != nil || loosens(pv) {
		t.Errorf("turning it on: %+v, %v", pv, err)
	}

	// The coordinator's restrictive reading of R36: an empty list of finding
	// sources reads nothing either.
	t.Run("no finding sources", func(t *testing.T) {
		f := newFixture(t, "task-1")
		none := settings.ChangeSet{Edits: []settings.Edit{set("repo:secops.settings.findings", []string{})}}
		pv, err := f.svc.Preview(t.Context(), none)
		if err != nil || pv.Status != settings.StatusOK || !slices.ContainsFunc(pv.Confirm, func(c settings.Confirmation) bool {
			return c.ID == "repo:secops.settings.findings" && c.Reason == settings.CodeLoosens
		}) {
			t.Fatalf("preview %+v, %v", pv, err)
		}
		// Fewer sources, a higher severity or the default list do not.
		for name, edit := range map[string]settings.Edit{
			"one source":      set("repo:secops.settings.findings", []string{"dependabot"}),
			"higher severity": set("repo:secops.settings.min_severity", "critical"),
			"default list":    {ID: "repo:secops.settings.findings", Op: settings.OpUnset},
		} {
			pv, err := f.svc.Preview(t.Context(), settings.ChangeSet{Edits: []settings.Edit{edit}})
			if err != nil || len(pv.Confirm) != 0 {
				t.Errorf("%s: %+v, %v", name, pv, err)
			}
		}
		// Turning it off while the list is already empty is no loosening.
		f.writeRepo(t, "secops:\n  provider: github\n  settings:\n    findings: []\n")
		if pv, err := f.svc.Preview(t.Context(), off); err != nil || loosens(pv) {
			t.Errorf("off after an empty list: %+v, %v", pv, err)
		}
	})

	t.Run("under console.autonomy: suggest", func(t *testing.T) {
		f := newFixture(t, "task-1")
		f.writePersonal(t, "autonomy:\n  actions:\n    console.autonomy: suggest\n")
		out, err := f.svc.Save(t.Context(), off, "", f.app.GateOperation)
		if p, ok := out.(*app.Pending); err != nil || !ok || p.Status != "suggest" || p.ConfirmToken != "" {
			t.Fatalf("save returned %#v, %v", out, err)
		}
	})
}
