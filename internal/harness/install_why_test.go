package harness

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/harness/acpregistry"
)

// Where agentflow does not install, the fix says why in one sentence, by
// the trust rule that stops it.
func TestFixSaysWhyItDoesNotInstall(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "me", ".agentflow")
	npm := entryWith(acpregistry.Distribution{NPX: &acpregistry.Package{Package: "demo-acp@1.2.3"}})
	unpinned := entryWith(acpregistry.Distribution{NPX: &acpregistry.Package{Package: "demo-acp"}})
	binary := entryWith(acpregistry.Distribution{Binary: map[string]acpregistry.BinaryTarget{"linux-x86_64": {Archive: "https://example.com/a.tar.gz", Cmd: "./demo"}}})
	missing := Harness{ID: "demo", Name: "Demo", State: StateNotInstalled}
	for name, c := range map[string]struct {
		in   FixInput
		want string
	}{
		"plugin or personal definition": {FixInput{Harness: Harness{ID: "mine", Name: "Mine", State: StateNotInstalled}, Home: home}, "plugin or your overrides is not trusted"},
		"windows":                       {FixInput{Harness: missing, Entry: npm, Home: home, Windows: true}, "command scripts it never starts"},
		"no home":                       {FixInput{Harness: missing, Entry: npm}, "no usable home folder"},
		"unpinned":                      {FixInput{Harness: missing, Entry: unpinned, Home: home}, "does not pin a version"},
		"binary":                        {FixInput{Harness: missing, Entry: binary, Home: home, Platform: "linux-x86_64"}, "does not download or unpack"},
	} {
		f := FixFor(c.in)
		if f == nil || f.Runs != "" || !strings.Contains(f.Text, c.want) {
			t.Errorf("%s: fix %+v", name, f)
		}
	}
}
