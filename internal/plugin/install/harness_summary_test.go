package install_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
	"github.com/Helms-AI/agentflow/internal/plugin/install"
	"github.com/Helms-AI/agentflow/internal/plugin/manifest"
)

func TestSummaryListsHarnesses(t *testing.T) {
	m := manifest.Manifest{Tier: manifest.TierDeclarative, Extensions: manifest.Extensions{Harness: []manifest.HarnessEntry{
		{ID: "acme-agent", Definition: harnessdef.Definition{Command: "acme", Args: []string{"acp"}}},
		{ID: "acme-adapter", Definition: harnessdef.Definition{Command: "acme-acp", BaseCommands: []string{"acme"}}},
		{ID: "acme-v", Definition: harnessdef.Definition{Command: "acme", Args: []string{"acp"}, VersionArgs: []string{"-V", "--short"}}},
		{ID: "acme-n", Definition: harnessdef.Definition{Command: "acme", NoVersion: true}},
	}}}
	got := install.DescribeExtensions(m)
	want := []string{
		"harness acme-agent: when you probe it, runs acme acp, and for its version acme --version; found on your PATH, only when you probe it by name (agentflow ai harnesses --probe --id acme-agent)",
		"harness acme-adapter: when you probe it, runs acme-acp, and for its version acme-acp --version (adapter for acme); found on your PATH, only when you probe it by name (agentflow ai harnesses --probe --id acme-adapter)",
		"harness acme-v: when you probe it, runs acme acp, and for its version acme -V --short; found on your PATH, only when you probe it by name (agentflow ai harnesses --probe --id acme-v)",
		"harness acme-n: when you probe it, runs acme, no version command; found on your PATH, only when you probe it by name (agentflow ai harnesses --probe --id acme-n)",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

// Q2 (phase 11): replacing an enabled plugin turns its harnesses on at once,
// so the confirmation names each harness the new version adds or changes,
// with its program. An unchanged harness, or a plugin left off, adds nothing.
func TestSummaryNamesHarnessesAnEnabledUpgradeTurnsOn(t *testing.T) {
	old := manifest.Manifest{ID: "acme", Tier: manifest.TierDeclarative, Extensions: manifest.Extensions{Harness: []manifest.HarnessEntry{
		{ID: "same", Definition: harnessdef.Definition{Command: "acme", Args: []string{"acp"}}},
		{ID: "changed", Definition: harnessdef.Definition{Command: "acme"}},
	}}}
	next := old
	next.Extensions.Harness = []manifest.HarnessEntry{
		old.Extensions.Harness[0],
		{ID: "changed", Definition: harnessdef.Definition{Command: "other-prog", Args: []string{"--acp"}}},
		{ID: "added", Definition: harnessdef.Definition{Command: "new-prog"}},
	}
	p := &install.AddPlan{Manifest: next, Outcome: install.Upgraded, Previous: &manifest.Installed{ID: "acme", Manifest: old}}
	joined := func(s install.Summary) string { return strings.Join(s.Warnings, "\n") }
	on := joined(p.Summary(true))
	for _, want := range []string{`harness changed is available at once: it runs "other-prog --acp"`, `harness added is available at once: it runs "new-prog"`} {
		if !strings.Contains(on, want) {
			t.Errorf("missing %q in\n%s", want, on)
		}
	}
	if strings.Contains(on, "harness same ") {
		t.Errorf("an unchanged harness is named:\n%s", on)
	}
	if off := joined(p.Summary(false)); strings.Contains(off, "available at once") {
		t.Errorf("a plugin left off names harnesses:\n%s", off)
	}
}
