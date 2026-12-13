package settings

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
	"github.com/Helms-AI/agentflow/internal/plugin/manifest"
)

// The parts of the person-only override rule that no save can reach: what is
// missing, what cannot be checked and what other layers define.

func TestSamePlace(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		a, b string
		want bool
	}{
		"the same missing path":            {filepath.Join(real, "none"), filepath.Join(real, "none"), true},
		"a missing path through a link":    {filepath.Join(dir, "link", "a", "none"), filepath.Join(real, "a", "none"), true},
		"a missing path in another case":   {filepath.Join(real, ".AgentFlow"), filepath.Join(real, ".agentflow"), true},
		"two missing paths":                {filepath.Join(real, "none"), filepath.Join(real, "other"), false},
		"one that exists, one that is not": {real, filepath.Join(real, "none"), false},
		"two that exist":                   {real, file, false},
		// A file used as a folder: neither "there" nor "missing".
		"one that cannot be checked": {filepath.Join(file, "child"), filepath.Join(real, "none"), true},
	} {
		if got := samePlace(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: samePlace(%s, %s) = %v", name, tc.a, tc.b, got)
		}
	}
}

func TestWritesAccountFileWithoutAnAccountHome(t *testing.T) {
	home := t.TempDir()
	s := &Service{Home: home}
	p := &plan{files: files{personal: layer{abs: filepath.Join(home, "config.yml")}}}

	t.Cleanup(config.OverrideAccountHome(t.TempDir()))
	if s.writesAccountFile(p) {
		t.Fatal("another home counts as the account's")
	}
	// No account home can be told: the rule applies.
	t.Cleanup(config.OverrideAccountHome(""))
	if !s.writesAccountFile(p) {
		t.Fatal("without an account home, a home does not count as the account's")
	}
}

func TestDefinedHarnesses(t *testing.T) {
	account, home := t.TempDir(), t.TempDir()
	t.Cleanup(config.OverrideAccountHome(account))
	install := func(dir, id string) {
		t.Helper()
		err := manifest.UpdateRegistry(dir, func(r *manifest.Registry) error {
			p := manifest.Installed{ID: "extra", Version: "1.0.0", Tier: manifest.TierDeclarative}
			p.Manifest.Extensions.Harness = []manifest.HarnessEntry{{ID: id}}
			r.Plugins = append(r.Plugins, p)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	install(home, "here")
	install(filepath.Join(account, ".agentflow"), "account-plugin")
	install(filepath.Join(account, ".devflow"), "legacy-plugin")
	// Every ID of the shipped overlay is a registry ID, so the test gives the
	// overlay one of its own.
	old := loadOverlay
	t.Cleanup(func() { loadOverlay = old })
	loadOverlay = func() (map[string]harnessdef.Definition, error) {
		return map[string]harnessdef.Definition{"overlay-only": {}}, nil
	}

	s := &Service{Home: home}
	defined, err := s.definedHarnesses()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"goose", "overlay-only", "here", "account-plugin", "legacy-plugin"} {
		if !defined[id] {
			t.Errorf("%s is not counted as defined", id)
		}
	}

	loadOverlay = func() (map[string]harnessdef.Definition, error) { return nil, errors.New("broken") }
	if _, err := s.definedHarnesses(); err == nil {
		t.Error("an overlay that cannot be read gave no error")
	}
}
