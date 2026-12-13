// Package setup implements `agentflow init` (repo bootstrap) and `agentflow install`
// (per-client configuration).
package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/Helms-AI/agentflow/adapters"
	"github.com/Helms-AI/agentflow/internal/gitx"
	"github.com/Helms-AI/agentflow/internal/version"
	"github.com/Helms-AI/agentflow/templates"
)

// Result lists what a setup step did.
type Result struct {
	Written []string `json:"written,omitempty"`
	Merged  []string `json:"merged,omitempty"`
	Removed []string `json:"removed,omitempty"`
	Skipped []string `json:"skipped,omitempty"`
	Notes   []string `json:"notes,omitempty"`
}

const (
	blockStart = "<!-- agentflow:start -->"
	blockEnd   = "<!-- agentflow:end -->"
)

var executables = map[string]bool{".agentflow/bin/agentflow": true, ".githooks/commit-msg": true, ".githooks/pre-commit": true, ".githooks/pre-push": true}

// Init writes templates/repo into the repository root. Existing files are left
// alone unless force is set; AGENTS.md gets its agentflow block inserted or refreshed.
func Init(ctx context.Context, repoDir string, force bool) (*Result, error) {
	return InitWith(ctx, repoDir, InitOptions{Force: force})
}

// InitWith is Init with the provider selection. It writes the selection into
// .agentflow/config.yml, writes Jira and Confluence files only when those
// providers are selected, and sets policy.test_cmd and policy.lint_cmd from
// the commands it finds in the repository.
func InitWith(ctx context.Context, repoDir string, opt InitOptions) (*Result, error) {
	force := opt.Force
	res := &Result{}
	root, err := os.OpenRoot(repoDir)
	if err != nil {
		return res, err
	}
	defer root.Close()
	if err := checkProjectMigration(root); err != nil {
		return res, err
	}
	if err := recordEnrollment(root, "", true); err != nil {
		return res, err
	}
	if err := writeAgentInstructions(res, repoDir); err != nil {
		return res, err
	}
	// The configuration this init leaves decides which provider files it writes.
	config, err := templates.Repo.ReadFile("repo/.agentflow/config.yml")
	if err != nil {
		return res, err
	}
	if existing, err := readProjectFile(root, ".agentflow/config.yml"); err == nil && existing != nil && !force {
		config = existing
	}
	if opt.Providers != nil {
		config = opt.Providers.After
	}
	selected := selectedProviders(config)
	providersWritten := false
	err = fs.WalkDir(templates.Repo, "repo", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(p, "repo/")
		if rel == agentInstructionsFile {
			return nil
		}
		data, err := templates.Repo.ReadFile(p)
		if err != nil {
			return err
		}
		info, statErr := root.Lstat(rel)
		if statErr == nil && !info.Mode().IsRegular() {
			return fmt.Errorf("%s: expected a regular project file", rel)
		}
		if statErr != nil && !os.IsNotExist(statErr) {
			return statErr
		}
		if info != nil && !force {
			res.Skipped = append(res.Skipped, rel)
			return nil
		}
		if only, ok := providerFiles[rel]; ok && selected[only.role] != only.provider {
			return nil
		}
		if rel == CallerWorkflow {
			data = PinWorkflow(data, version.Commit, version.Version)
		}
		if rel == ".agentflow/config.yml" {
			if opt.Providers != nil && bytes.Equal(opt.Providers.Before, data) {
				data, providersWritten = opt.Providers.After, true
			}
			data = withCommands(root, data)
		}
		mode := os.FileMode(0o644)
		if executables[rel] {
			mode = 0o755
		}
		if err := root.MkdirAll(path.Dir(rel), 0o755); err != nil {
			return err
		}
		if err := publishAfter(root, rel, data, nil); err != nil {
			return err
		}
		if err := root.Chmod(rel, mode); err != nil {
			return err
		}
		res.Written = append(res.Written, rel)
		return nil
	})
	if err != nil {
		return res, err
	}
	if opt.Providers != nil && !providersWritten {
		if err := SaveInitProviderConfig(repoDir, opt.Providers.Before, opt.Providers.After); err != nil {
			return res, err
		}
		providersWritten = true
	}
	if providersWritten {
		res.Notes = append(res.Notes, "saved the provider selections in .agentflow/config.yml")
	}
	if repo, err := gitx.Open(ctx, repoDir); err == nil {
		hooks, _ := repo.Git(ctx, "config", "--get", "core.hooksPath")
		hooks = strings.TrimSpace(hooks)
		switch {
		case hooks == "" && hasDefaultHooks(ctx, repo):
			res.Notes = append(res.Notes, "kept the existing Git hooks; chain .githooks/commit-msg, pre-commit and pre-push from your hooks to enable Agentflow lint and worktree protection")
		case hooks == "":
			if _, err := repo.Git(ctx, "config", "--local", managedHooks, "true"); err != nil {
				return res, err
			}
			if _, err := repo.Git(ctx, "config", "--local", "core.hooksPath", ".githooks"); err != nil {
				return res, err
			}
			res.Notes = append(res.Notes, "set core.hooksPath=.githooks for this clone")
		case hooks != ".githooks":
			res.Notes = append(res.Notes, "kept the existing core.hooksPath; chain .githooks/commit-msg, pre-commit and pre-push from your hooks to enable Agentflow lint and worktree protection")
		}
		// An explicit init undoes the opt-out `agentflow remove` leaves behind.
		_, _ = repo.Git(ctx, "config", "--local", "--unset", AutoInitKey)
	}
	res.Notes = append(res.Notes,
		"review .agentflow/config.yml and run `agentflow setup providers --explain` to see the selected providers",
		"review and commit the generated project files")
	return res, nil
}

// Keep init from creating a new project with defaults over an existing installation.
func checkProjectMigration(root *os.Root) error {
	if _, err := root.Lstat(".agentflow/config.yml"); !os.IsNotExist(err) {
		return err
	}
	if _, err := root.Lstat(".devflow/config.yml"); err == nil {
		return fmt.Errorf("existing .devflow/config.yml: migrate the project before running agentflow init (see docs/agentflow-migration.md)")
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Git's default hooks can live in the shared Git directory of a linked worktree.
func hasDefaultHooks(ctx context.Context, repo *gitx.Repo) bool {
	location, err := repo.Git(ctx, "rev-parse", "--git-path", "hooks")
	if err != nil {
		return true
	}
	hooks := strings.TrimSpace(location)
	if !filepath.IsAbs(hooks) {
		hooks = filepath.Join(repo.Dir, hooks)
	}
	entries, err := os.ReadDir(hooks)
	if err != nil {
		return !os.IsNotExist(err)
	}
	for _, e := range entries {
		if !e.IsDir() && !strings.HasSuffix(e.Name(), ".sample") {
			return true
		}
	}
	return false
}

func writeFile(dest string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(dest, data, mode); err != nil {
		return err
	}
	return os.Chmod(dest, mode)
}

// Clients supported by Install.
var Clients = []string{"claude", "codex", "grok", "cursor", "vscode", "gemini"}

var clientBinaries = map[string][]string{
	"claude": {"claude"}, "codex": {"codex"}, "grok": {"grok"},
	"cursor": {"cursor", "cursor-agent"}, "vscode": {"code"}, "gemini": {"gemini"},
}

// Detect returns clients whose CLI is on PATH.
func Detect() []string {
	var found []string
	for _, c := range Clients {
		for _, bin := range clientBinaries[c] {
			if _, err := exec.LookPath(bin); err == nil {
				found = append(found, c)
				break
			}
		}
	}
	return found
}

var clientSettings = map[string]string{
	"claude": ".claude/settings.json", "codex": ".codex/config.toml", "cursor": ".cursor/mcp.json",
	"vscode": ".vscode/mcp.json", "grok": ".grok/settings.json", "gemini": ".gemini/settings.json",
}

// Install configures clients for the repo at repoDir.
func Install(repoDir string, clients []string) (*Result, error) {
	res := &Result{}
	root, err := os.OpenRoot(repoDir)
	if err != nil {
		return res, err
	}
	defer root.Close()
	for _, client := range clients {
		rel, ok := clientSettings[client]
		if !ok {
			return res, fmt.Errorf("unknown client %q (supported: %s)", client, strings.Join(Clients, ", "))
		}
		if err := recordEnrollment(root, rel, true); err != nil {
			return res, err
		}
	}
	if err := writeAgentInstructions(res, repoDir); err != nil {
		return res, err
	}
	for _, client := range clients {
		rel := clientSettings[client]
		if err := root.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
			return res, err
		}
		if client == "codex" {
			err = installCodex(res, root)
		} else {
			src := mustTemplate(rel)
			if client != "claude" {
				src = mustAdapter(client + "/" + filepath.Base(rel))
			}
			err = mergeJSON(res, root, rel, src)
		}
		if err != nil {
			return res, fmt.Errorf("%s: %w", client, err)
		}
		if client == "gemini" {
			res.Notes = append(res.Notes, `Gemini CLI: set "contextFileName": "AGENTS.md" in .gemini/settings.json if you don't use GEMINI.md`)
		}
	}
	return res, nil
}

func mustAdapter(p string) []byte {
	b, err := adapters.FS.ReadFile(p)
	if err != nil {
		panic(err)
	}
	return b
}

func mustTemplate(p string) []byte {
	b, err := templates.Repo.ReadFile(path.Join("repo", p))
	if err != nil {
		panic(err)
	}
	return b
}

// Merge only missing declarations. A project can deliberately use different
// values for client preferences or an existing server with the same name.
func mergeJSON(res *Result, root *os.Root, rel string, src []byte) error {
	var adapter map[string]any
	if err := json.Unmarshal(src, &adapter); err != nil {
		return err
	}
	return withClientLock(root, rel, func() error {
		current, err := readProjectFile(root, rel)
		if err != nil {
			return err
		}
		doc := registrationJSON(current, &ClientRegistration{})
		if doc == nil {
			return fmt.Errorf("%s is not a valid JSON object", rel)
		}
		changed := false
		for key, expected := range adapter {
			existing, found := doc[key]
			if !found {
				doc[key] = expected
				changed = true
				continue
			}
			if reflect.DeepEqual(existing, expected) {
				continue
			}
			entries, ok := existing.(map[string]any)
			wanted, group := expected.(map[string]any)
			if !ok || !group {
				res.Notes = append(res.Notes, "kept existing setting "+rel+" "+key)
				continue
			}
			for name, value := range wanted {
				if _, found := entries[name]; found {
					continue
				}
				entries[name] = value
				changed = true
			}
		}
		if note := legacyNote(rel, doc); note != "" {
			res.Notes = append(res.Notes, note)
		}
		if !changed {
			res.Skipped = append(res.Skipped, rel)
			return nil
		}
		out, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return err
		}
		if err := publishAfter(root, rel, append(out, '\n'), nil); err != nil {
			return err
		}
		if current == nil {
			res.Written = append(res.Written, rel)
		} else {
			res.Merged = append(res.Merged, rel)
		}
		return nil
	})
}

func deepMerge(dst, src map[string]any) {
	for k, v := range src {
		if sm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				deepMerge(dm, sm)
				continue
			}
		}
		dst[k] = v
	}
}

func installCodex(res *Result, root *os.Root) error {
	block := mustAdapter("codex/config.toml")
	const rel = ".codex/config.toml"
	if err := withClientLock(root, rel, func() error {
		b, err := readProjectFile(root, rel)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), "[mcp_servers.agentflow]") {
			res.Skipped = append(res.Skipped, rel)
			return nil
		}
		next := block
		if b != nil {
			next = append(append(b, '\n'), block...)
		}
		if err := publishAfter(root, rel, next, nil); err != nil {
			return err
		}
		if b == nil {
			res.Written = append(res.Written, rel)
		} else {
			res.Merged = append(res.Merged, rel)
		}
		return nil
	}); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	promptDir := filepath.Join(home, ".codex", "prompts")
	entries, err := adapters.FS.ReadDir("codex/prompts")
	if err != nil {
		return err
	}
	for _, e := range entries {
		data, _ := adapters.FS.ReadFile("codex/prompts/" + e.Name())
		if err := writeFile(filepath.Join(promptDir, e.Name()), data, 0o644); err != nil {
			return err
		}
	}
	res.Written = append(res.Written, promptDir+"/agentflow-*.md")
	res.Notes = append(res.Notes, "Codex reads .codex/config.toml only for trusted projects; if agentflow tools don't appear, copy the [mcp_servers.agentflow] block into ~/.codex/config.toml")
	return nil
}
