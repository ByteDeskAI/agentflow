package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/setup"
	"github.com/Helms-AI/agentflow/templates"
)

// `agentflow init --provider task_management=github-issues` saves the
// provider even when release setup fails afterwards (problem 4 of #348), and
// a monorepo with two worker folders gets unique units (problem 7).
func TestInitRepoSavesProvidersBeforeReleaseSetup(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AGENTFLOW_HOME", t.TempDir())
	before, err := templates.Repo.ReadFile("repo/.agentflow/config.yml")
	if err != nil {
		t.Fatal(err)
	}
	after := append(append([]byte{}, before...), "task_management: {provider: github-issues}\n"...)
	repo := func(t *testing.T, files map[string]string) string {
		t.Helper()
		dir := t.TempDir()
		if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		for name, body := range files {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	opt := setup.InitOptions{Providers: &setup.ProviderEdit{Before: before, After: after}}
	saved := func(t *testing.T, dir string) {
		t.Helper()
		cfg, _ := os.ReadFile(filepath.Join(dir, ".agentflow", "config.yml"))
		if !strings.Contains(string(cfg), "task_management: {provider: github-issues}") {
			t.Errorf("provider not saved:\n%s", cfg)
		}
	}

	t.Run("release setup fails", func(t *testing.T) {
		dir := repo(t, map[string]string{".agentflow/releases.yml": "units: [\n"})
		if _, err := InitRepoWith(t.Context(), dir, "test", opt); err == nil || !strings.Contains(err.Error(), "release setup") {
			t.Fatalf("want a release setup error, got %v", err)
		}
		saved(t, dir)
	})
	t.Run("two workers", func(t *testing.T) {
		dir := repo(t, map[string]string{
			"package.json":                      `{"scripts":{"test":"vitest run","typecheck":"tsc -b"}}`,
			"core/worker/package.json":          "{}\n",
			"control-plane/worker/package.json": "{}\n",
		})
		res, err := InitRepoWith(t.Context(), dir, "test", opt)
		if err != nil {
			t.Fatal(err)
		}
		saved(t, dir)
		var names []string
		for _, u := range res.Release.Units {
			names = append(names, u.Name)
		}
		if got := strings.Join(names, ","); !strings.Contains(got, "control-plane-worker") || !strings.Contains(got, "core-worker") {
			t.Errorf("units = %s", got)
		}
		for _, rel := range []string{".jira/config.yml", "docs/confluence.yml"} {
			if _, err := os.Stat(filepath.Join(dir, rel)); err == nil {
				t.Errorf("%s written without its provider", rel)
			}
		}
	})
}
