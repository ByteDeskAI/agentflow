package settings_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/plugin/manifest"
	"github.com/Helms-AI/agentflow/internal/settings"
)

// R34 (ADR "Phase 11 restrictive readings"): the person-only override rule
// covers every home but one inside a fixed temporary folder. TMPDIR is not
// read, so a repository's environment cannot exempt a home.
func TestOverridePersonOnlyMovedHome(t *testing.T) {
	edit := change(set(mineID+".command", "other-agent"))

	// Every test folder sits in a temporary folder, so the fixed list is
	// replaced by one that leaves the fixture's home out.
	t.Run("a moved home", func(t *testing.T) {
		f := newFixture(t, "task-1")
		t.Cleanup(config.OverrideAccountHome(t.TempDir()))
		t.Cleanup(settings.OverrideTempRoots(filepath.Join(t.TempDir(), "elsewhere")))
		f.writePersonal(t, overridden)
		f.refusedNeedsPerson(t, "an agent", func() (any, error) { return f.svc.Save(t.Context(), edit, "", noGate(t)) })
		saves(t, f.saving(asPerson(t), edit))
	})
	t.Run("TMPDIR set inside the repository does not exempt a home", func(t *testing.T) {
		f := newFixture(t, "task-1")
		t.Cleanup(config.OverrideAccountHome(t.TempDir()))
		t.Cleanup(settings.OverrideTempRoots(filepath.Join(t.TempDir(), "elsewhere")))
		t.Setenv("TMPDIR", f.dir)
		t.Setenv("TEMP", f.dir)
		t.Setenv("TMP", f.dir)
		// The home itself is inside the repository's TMPDIR.
		f.home = filepath.Join(f.dir, "home")
		if err := os.Mkdir(f.home, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("AGENTFLOW_HOME", f.home)
		f.reopen(t)
		f.writePersonal(t, overridden)
		f.refusedNeedsPerson(t, "an agent", func() (any, error) { return f.svc.Save(t.Context(), edit, "", noGate(t)) })
	})
	t.Run("a temporary home whose file is elsewhere", func(t *testing.T) {
		f := newFixture(t, "task-1")
		inTempRoot(t, f)
		own := filepath.Join(t.TempDir(), "config.yml")
		if err := os.WriteFile(own, []byte(overridden), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(own, filepath.Join(f.home, "config.yml")); err != nil {
			t.Fatal(err)
		}
		f.reopen(t)
		f.refusedNeedsPerson(t, "an agent", func() (any, error) { return f.svc.Save(t.Context(), edit, "", noGate(t)) })
	})
	t.Run("a temporary home stays open", func(t *testing.T) {
		f := newFixture(t, "task-1")
		inTempRoot(t, f)
		f.writePersonal(t, overridden)
		saves(t, f.saving(t.Context(), edit))
	})
	// The account's own home counts even inside a temporary folder.
	t.Run("the account's home inside a temporary folder", func(t *testing.T) {
		f := accountFixture(t, overridden)
		t.Cleanup(settings.OverrideTempRoots(filepath.Dir(f.home), os.TempDir()))
		f.refusedNeedsPerson(t, "an agent", func() (any, error) { return f.svc.Save(t.Context(), edit, "", noGate(t)) })
	})
}

// inTempRoot moves f's home into a folder that stands for a fixed temporary
// folder, and nothing else is in one.
func inTempRoot(t *testing.T, f *fixture) {
	t.Helper()
	t.Cleanup(config.OverrideAccountHome(t.TempDir()))
	root := filepath.Join(t.TempDir(), "tmp")
	f.home = filepath.Join(root, "home")
	if err := os.MkdirAll(f.home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTFLOW_HOME", f.home)
	t.Cleanup(settings.OverrideTempRoots(root))
	f.reopen(t)
}

// The fixed temporary folders are fixed paths, whatever the environment says.
func TestTempRootsAreFixed(t *testing.T) {
	t.Setenv("TMPDIR", "/somewhere/else")
	t.Setenv("TEMP", `C:\somewhere\else`)
	account := filepath.Join(string(filepath.Separator)+"Users", "dev")
	got := settings.TempRoots(account)
	want := []string{"/tmp", "/private/tmp", "/var/folders", "/private/var/folders"}
	if runtime.GOOS == "windows" {
		want = []string{filepath.Join(account, "AppData", "Local", "Temp")}
	}
	if !slices.Equal(got, want) {
		t.Errorf("TempRoots = %q, want %q", got, want)
	}
}

// installHarnessPlugin records an installed declarative plugin; harnesses are
// the harness IDs its manifest adds.
func installHarnessPlugin(t *testing.T, home, id string, harnesses ...string) {
	t.Helper()
	err := manifest.UpdateRegistry(home, func(r *manifest.Registry) error {
		p := manifest.Installed{ID: id, Version: "1.0.0", Tier: manifest.TierDeclarative}
		for _, h := range harnesses {
			p.Manifest.Extensions.Harness = append(p.Manifest.Extensions.Harness, manifest.HarnessEntry{ID: h})
		}
		r.Plugins = append(r.Plugins, p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// pluginFixture is a fixture whose settings catalog knows the plugin id;
// harnesses are the harness IDs its manifest adds.
func pluginFixture(t *testing.T, id string, harnesses ...string) *fixture {
	t.Helper()
	f := newFixture(t, "task-1")
	installHarnessPlugin(t, f.home, id, harnesses...)
	f.reopen(t)
	return f
}

// Q2 (ADR "Phase 11 owner decisions"): only a person turns on a plugin whose
// manifest adds a harness, in every home.
func TestEnablePluginWithHarnessPersonOnly(t *testing.T) {
	on := func(id string) settings.ChangeSet { return change(set("personal:plugins."+id+".enabled", true)) }

	t.Run("a plugin that adds a harness", func(t *testing.T) {
		f := pluginFixture(t, "runner", "runner-acp")
		for who, ctx := range notPersons(t) {
			f.refusedNeedsPerson(t, who, func() (any, error) { return f.svc.Save(ctx, on("runner"), "", noGate(t)) })
		}
		saves(t, f.saving(asPerson(t), on("runner")))
		// Turning it off again is open to anyone.
		saves(t, f.saving(t.Context(), change(set("personal:plugins.runner.enabled", false))))
	})
	t.Run("on undo", func(t *testing.T) {
		f := pluginFixture(t, "runner", "runner-acp")
		f.writePersonal(t, "plugins:\n  runner: {enabled: true}\n")
		saves(t, f.saving(asPerson(t), change(set("personal:plugins.runner.enabled", false))))
		for who, ctx := range notPersons(t) {
			f.refusedNeedsPerson(t, who, func() (any, error) {
				return f.svc.Undo(ctx, settings.UndoRequest{}, "", noGate(t))
			})
		}
	})
	// Removed after the catalog was read: it may come back with a harness.
	t.Run("a plugin that is not installed", func(t *testing.T) {
		f := pluginFixture(t, "later")
		if err := manifest.UpdateRegistry(f.home, func(r *manifest.Registry) error { r.Plugins = nil; return nil }); err != nil {
			t.Fatal(err)
		}
		f.refusedNeedsPerson(t, "an agent", func() (any, error) { return f.svc.Save(t.Context(), on("later"), "", noGate(t)) })
	})
	t.Run("a registry that cannot be read", func(t *testing.T) {
		f := pluginFixture(t, "plain")
		if err := os.WriteFile(manifest.RegistryPath(f.home), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		f.refusedNeedsPerson(t, "an agent", func() (any, error) { return f.svc.Save(t.Context(), on("plain"), "", noGate(t)) })
	})
	t.Run("a plugin without a harness stays open", func(t *testing.T) {
		f := pluginFixture(t, "plain")
		saves(t, f.saving(t.Context(), on("plain")))
	})
	t.Run("a plugin already on", func(t *testing.T) {
		f := pluginFixture(t, "runner", "runner-acp")
		f.writePersonal(t, "plugins:\n  runner: {enabled: true}\n")
		saves(t, f.saving(t.Context(), change(set("personal:approval_window", "10m"))))
	})
}
