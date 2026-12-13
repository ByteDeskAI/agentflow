package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/templates"
)

func templateConfig(t *testing.T) []byte {
	t.Helper()
	b, err := templates.Repo.ReadFile("repo/.agentflow/config.yml")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Init writes the Jira and Confluence files only when those providers are
// selected (problem 5 of #348), and saves the selection with the template
// (problem 4).
func TestInitWritesProviderFilesOnlySelected(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	base := templateConfig(t)
	for _, tc := range []struct {
		name, add  string
		jira, conf bool
	}{
		{"none", "", false, false},
		{"github-issues", "task_management: {provider: github-issues}\n", false, false},
		{"jira", "task_management: {provider: jira}\n", true, false},
		{"confluence", "knowledge_base: {provider: confluence}\n", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := gitRepo(t)
			opt := InitOptions{}
			if tc.add != "" {
				opt.Providers = &ProviderEdit{Before: base, After: append(append([]byte{}, base...), tc.add...)}
			}
			res, err := InitWith(t.Context(), dir, opt)
			if err != nil {
				t.Fatal(err)
			}
			for rel, want := range map[string]bool{".jira/config.yml": tc.jira, "docs/confluence.yml": tc.conf} {
				_, err := os.Stat(filepath.Join(dir, rel))
				if got := err == nil; got != want {
					t.Errorf("%s written %v, want %v (written %v)", rel, got, want, res.Written)
				}
			}
			cfg, _ := os.ReadFile(filepath.Join(dir, ".agentflow", "config.yml"))
			if tc.add != "" && !strings.Contains(string(cfg), tc.add) {
				t.Errorf("provider selection not saved:\n%s", cfg)
			}
			// remove undoes exactly what init wrote.
			if _, err := Remove(t.Context(), dir, RemoveOptions{}); err != nil {
				t.Fatal(err)
			}
			for _, gone := range []string{".agentflow", ".jira", "docs"} {
				if _, err := os.Stat(filepath.Join(dir, gone)); err == nil {
					t.Errorf("%s still exists after remove", gone)
				}
			}
		})
	}
}

// Init detects the test and lint commands instead of assuming a Makefile
// (problem 6 of #348).
func TestInitDetectsCommands(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tc := range []struct {
		name       string
		files      map[string]string
		test, lint string
	}{
		{"nothing", nil, `test_cmd: ""`, `lint_cmd: ""`},
		{"makefile", map[string]string{"Makefile": "test:\n\tgo test ./...\nlint:\n\tgolangci-lint run\n"}, "test_cmd: make test", "lint_cmd: make lint"},
		{"makefile without targets", map[string]string{"Makefile": "build:\n\tgo build\n"}, `test_cmd: ""`, `lint_cmd: ""`},
		{"npm", map[string]string{"package.json": `{"scripts":{"test":"vitest run","typecheck":"tsc -b"}}`}, "test_cmd: npm test", "lint_cmd: npm run typecheck"},
		{"pnpm", map[string]string{"package.json": `{"scripts":{"test":"vitest","lint":"eslint ."}}`, "pnpm-lock.yaml": "lockfileVersion: 9\n"}, "test_cmd: pnpm run test", "lint_cmd: pnpm run lint"},
		{"npm placeholder test", map[string]string{"package.json": `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`}, `test_cmd: ""`, `lint_cmd: ""`},
		{"go", map[string]string{"go.mod": "module x\n"}, "test_cmd: go test ./...", "lint_cmd: go vet ./..."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := gitRepo(t)
			for name, body := range tc.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Init(t.Context(), dir, false); err != nil {
				t.Fatal(err)
			}
			cfg, _ := os.ReadFile(filepath.Join(dir, ".agentflow", "config.yml"))
			for _, want := range []string{tc.test, tc.lint} {
				if !strings.Contains(string(cfg), "  "+want) {
					t.Errorf("config lacks %q:\n%s", want, cfg)
				}
			}
		})
	}
}

// A provider selection prepared from an existing configuration is saved over
// it, keeping the rest of the file.
func TestInitSavesProvidersOverExistingConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := gitRepo(t)
	before := []byte("agentflow: 1\npolicy:\n  test_cmd: npm test\n")
	if err := os.MkdirAll(filepath.Join(dir, ".agentflow"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".agentflow", "config.yml"), before, 0o644); err != nil {
		t.Fatal(err)
	}
	after := append(append([]byte{}, before...), "task_management: {provider: github-issues}\n"...)
	if _, err := InitWith(t.Context(), dir, InitOptions{Providers: &ProviderEdit{Before: before, After: after}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, ".agentflow", "config.yml")); string(got) != string(after) {
		t.Fatalf("config = %q", got)
	}
}

// Selecting Jira after init and running init again adds its file.
func TestInitAddsProviderFileLater(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := gitRepo(t)
	if _, err := Init(t.Context(), dir, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".jira", "config.yml")); err == nil {
		t.Fatal(".jira/config.yml written without Jira")
	}
	cfg := filepath.Join(dir, ".agentflow", "config.yml")
	b, _ := os.ReadFile(cfg)
	if err := os.WriteFile(cfg, append(b, "task_management: {provider: jira}\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(t.Context(), dir, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".jira", "config.yml")); err != nil {
		t.Fatalf(".jira/config.yml after selecting Jira: %v", err)
	}
}
