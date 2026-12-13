package ai_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/ai/aitest"
)

// splitSecrets are secrets with a hidden character in the middle: each
// half passes the secret check, the two joined do not.
var splitSecrets = map[string][2]string{
	"zero-width space": {"gh" + "p_" + strings.Repeat("A", 18) + "\u200b" + strings.Repeat("B", 18), "gh" + "p_" + strings.Repeat("A", 18) + strings.Repeat("B", 18)},
	"soft hyphen":      {"pass\u00adword = \"abcdefghijklmnop\"", "password = \"abcdefghijklmnop\""},
	"escape sequence":  {"pass\x1b[0mword = \"abcdefghijklmnop\"", "password = \"abcdefghijklmnop\""},
}

// sent is everything a prepared draft sends or stores.
func sent(t *testing.T, p ai.Prepared) string {
	t.Helper()
	m, err := json.Marshal(p.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	return p.Prompt() + "\n" + string(m) + "\n" + string(p.Targets()) + "\n" + ai.Record(p.Manifest)
}

// TestHiddenCharacterLabels: a target label (criterion, template section,
// thread, file), a part label and a left-out file name keep their hidden
// characters visible as <U+XXXX>, so a secret split by one is never joined
// in the prompt, the manifest, the transcript record or the targets file.
func TestHiddenCharacterLabels(t *testing.T) {
	r := newRig(t, acptest.Draft(), commitOn())
	for name, s := range splitSecrets {
		for _, kind := range []string{"criterion", "section", "thread", "file"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				aitest.Use(t, &aitest.Feature{
					Targets: []ai.Target{{Index: 1, Kind: kind, ID: "x", Label: "about " + s[0]}},
					Parts: []ai.Part{{Kind: ai.PartDiff, Label: "changes " + s[0], Source: "git",
						Text:     "diff --git a/go.sum b/go.sum\n--- a/go.sum\n+++ b/go.sum\n@@ -1 +1 @@\n-a\n+b\n",
						Excluded: []ai.Exclusion{{Path: "dir " + s[0] + "/x.bin", Reason: ai.ExcludedBinary}}}},
				})
				p, err := ai.Prepare(person(), r.a, r.o, ai.Request{Feature: ai.FeatureCommit})
				if err != nil {
					t.Fatal(err)
				}
				all := sent(t, p)
				if strings.Contains(all, s[1]) {
					t.Errorf("the joined secret is sent or stored")
				}
				if got := p.Manifest.Targets[0].Label; !strings.Contains(got, "<U+") {
					t.Errorf("target label %q does not show the hidden character", got)
				}
				if got := p.Manifest.Parts[0].Excluded[0].Path; !strings.Contains(got, "<U+") {
					t.Errorf("left-out name %q does not show the hidden character", got)
				}
			})
		}
	}
}

// A label, part name or left-out name that is a secret refuses the draft
// before anything is sent.
func TestSecretLabelsRefuse(t *testing.T) {
	r := newRig(t, acptest.Draft(), commitOn())
	secret := "gh" + "p_" + strings.Repeat("C", 36)
	diff := "diff --git a/n.txt b/n.txt\n--- a/n.txt\n+++ b/n.txt\n@@ -1 +1 @@\n-a\n+b\n"
	for name, f := range map[string]*aitest.Feature{
		"target":   {Targets: []ai.Target{{Index: 1, Kind: "criterion", ID: "x", Label: "use " + secret}}},
		"part":     {Parts: []ai.Part{{Kind: ai.PartDiff, Label: "changes " + secret, Source: "git", Text: diff}}},
		"left out": {Parts: []ai.Part{{Kind: ai.PartDiff, Label: "changes", Source: "git", Text: diff, Excluded: []ai.Exclusion{{Path: secret, Reason: ai.ExcludedBinary}}}}},
		"assigned": {Targets: []ai.Target{{Index: 1, Kind: "section", ID: "x", Label: `token = "abcdefghijklmnop"`}}},
	} {
		t.Run(name, func(t *testing.T) {
			aitest.Use(t, f)
			_, err := ai.Prepare(person(), r.a, r.o, ai.Request{Feature: ai.FeatureCommit})
			if code(t, err) != ai.CodeSecretInContext || strings.Contains(err.Error(), "CCCC") || strings.Contains(err.Error(), "abcdefgh") {
				t.Errorf("%v", err)
			}
		})
	}
}
