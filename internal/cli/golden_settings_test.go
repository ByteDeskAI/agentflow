package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/consolecfg"
)

// TestGoldenConfigSettings pins the output of the settings commands: config
// set (preview, confirmed save, refusal), config undo and config fields.
func TestGoldenConfigSettings(t *testing.T) {
	g := goldenConfigRepo(t)
	g.check("config_settings/set_dry_run.txt", g.run("", "config", "set", "--dry-run", "autonomy.local=auto", "approval_window=10m"))
	g.check("config_settings/set_invalid.txt", g.run("", "config", "set", "--yes", "personal:autonomy.remote=always"))
	g.check("config_settings/set_protected.txt", g.run("", "config", "set", "--yes", "--mode", "worktree", "commit.subject_max=60"))
	g.check("config_settings/set.txt", g.run("", "config", "set", "--yes", "autonomy.remote=suggest", "approval_window=10m"))
	g.check("config_settings/fields_modified.txt", g.run("", "config", "fields", "--modified"))
	g.check("config_settings/undo_json.txt", g.run("", "config", "undo", "--yes", "--json"))
	g.check("config_settings/undo_redo.txt", g.run("", "config", "undo", "--yes"))
}

// TestGoldenProviderSwitch pins what a provider switch prints: a refusal for
// a missing required setting, the removals in the preview, the confirmation
// summary and the result, and config fields afterwards. It also checks what
// config list --active leaves out.
func TestGoldenProviderSwitch(t *testing.T) {
	g := goldenConfigRepo(t)
	const source = "agentflow: 1\ncommit: {require_key: false}\ntask_management:\n  provider: github-issues\n  settings:\n    repository: example/console\n    labels: [agentflow]\n"
	if err := os.WriteFile(consolecfg.MainFile, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	goldenGit(t, ".", "switch", "-q", "-c", "task-1")
	to := []string{"config", "set", "--mode", "worktree", "task_management.provider=jira", "task_management.settings.site=https://example.atlassian.net"}
	g.check("config_switch/needs_site.txt", g.run("", "config", "set", "--yes", "--mode", "worktree", "task_management.provider=jira"))
	g.check("config_switch/fields_before.txt", g.run("", "config", "fields", "--group", "providers.task_management"))
	g.check("config_switch/dry_run.txt", g.run("", "config", append([]string{"set", "--dry-run"}, to[2:]...)...))
	g.check("config_switch/declined.txt", g.run("n\n", to[0], to[1:]...))
	g.check("config_switch/set.txt", g.run("", "config", append([]string{"set", "--yes"}, to[2:]...)...))
	g.check("config_switch/fields_after.txt", g.run("", "config", "fields", "--group", "providers.task_management"))
	listed := g.run("", "config", "list", "--active")
	var list struct {
		Schemas map[string]map[string]any `json:"schemas"`
		Omitted struct {
			Schemas map[string][]string `json:"schemas"`
		} `json:"omitted"`
	}
	if err := json.Unmarshal([]byte(listed.Stdout), &list); err != nil || listed.Err != nil {
		t.Fatalf("config list --active: %v %v %s", err, listed.Err, listed.Stdout)
	}
	if tasks := list.Schemas["task_management"]; len(tasks) != 1 || tasks["jira"] == nil || !slices.Contains(list.Omitted.Schemas["task_management"], "github-issues") {
		t.Errorf("config list --active lists %v and omits %v", list.Schemas["task_management"], list.Omitted.Schemas["task_management"])
	}
	if plain := g.run("", "config", "list"); strings.Contains(plain.Stdout, `"omitted"`) {
		t.Errorf("config list changed without --active")
	}
	g.check("config_switch/undo.txt", g.run("", "config", "undo", "--yes"))
}

// TestGoldenSwitchWarnings pins two warnings of a provider switch: a kept
// repository value that changes meaning (S.2), and a required setting that
// only the person's own provider definitions give (S.1).
func TestGoldenSwitchWarnings(t *testing.T) {
	g := goldenConfigRepo(t)
	const source = "agentflow: 1\ncommit: {require_key: false}\ntask_management:\n  provider: github-issues\n  settings:\n    repository: example/console\n"
	if err := os.WriteFile(consolecfg.MainFile, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	goldenGit(t, ".", "switch", "-q", "-c", "task-1")
	g.check("config_switch/keeps_repository.txt", g.run("", "config", "set", "--dry-run", "--mode", "worktree", "task_management.provider=repository"))

	providers := filepath.Join(os.Getenv("AGENTFLOW_HOME"), "providers")
	if err := os.MkdirAll(providers, 0o700); err != nil {
		t.Fatal(err)
	}
	definition := "version: 1\nproviders:\n  jira:\n    task_management:\n      settings: {site: \"https://example.atlassian.net\"}\n"
	if err := os.WriteFile(filepath.Join(providers, "jira.yml"), []byte(definition), 0o600); err != nil {
		t.Fatal(err)
	}
	g.check("config_switch/only_personal.txt", g.run("", "config", "set", "--dry-run", "--mode", "worktree", "task_management.provider=jira"))
}
