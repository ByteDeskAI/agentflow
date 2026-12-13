package ops

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Helms-AI/agentflow/internal/goldentest"
	"github.com/Helms-AI/agentflow/internal/settings"
	"github.com/Helms-AI/agentflow/internal/webui"
)

// The Settings page filters by the unsaved selection, so the console must get
// every field, while config.fields filters by the saved one. Without the
// other providers' fields a drafted switch would show nothing to fill in.
func TestConsoleCatalogListsEveryProvidersFields(t *testing.T) {
	goldentest.Isolate(t)
	t.Setenv("AGENTFLOW_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	cmd := exec.Command("git", "init", "-q", "-b", "task-1")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".agentflow"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".agentflow", "config.yml"), []byte("task_management: {provider: github-issues}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := consoleSettings{}.Catalog(t.Context(), webui.SettingsCall{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	view, ok := out.(settings.View)
	if !ok {
		t.Fatalf("catalog is %T", out)
	}
	var got []string
	for _, f := range view.Fields {
		got = append(got, f.ID+" "+f.Provider)
	}
	for _, want := range []string{"repo:task_management.settings.site jira", "repo:flow_map ", "repo:task_management.settings.labels github-issues"} {
		if !slices.Contains(got, want) {
			t.Errorf("the console catalog misses %q", want)
		}
	}
	if len(view.Values) != 0 {
		t.Errorf("the catalog carries values: %v", view.Values)
	}
}
