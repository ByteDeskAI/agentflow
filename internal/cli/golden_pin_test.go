package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/goldentest"
	"github.com/Helms-AI/agentflow/internal/hooks"
	"github.com/Helms-AI/agentflow/internal/version"
)

// TestGoldenPin pins what `agentflow pin` prints for the workflow and the launcher files.
func TestGoldenPin(t *testing.T) {
	goldenEnvironment(t, "")
	oldC, oldV := version.Commit, version.Version
	t.Cleanup(func() { version.Commit, version.Version = oldC, oldV })
	version.Commit, version.Version = strings.Repeat("abcdef1234", 4), "0.61.0"

	write := func(dir, rel string, data []byte, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, mode); err != nil {
			t.Fatal(err)
		}
	}
	stock, err := os.ReadFile(filepath.Join("..", "setup", "testdata", "stock", "v0.54.0", ".agentflow", "bin", "agentflow"))
	if err != nil {
		t.Fatal(err)
	}
	hook, err := os.ReadFile(filepath.Join("..", "setup", "testdata", "stock", "v0.53.0", ".githooks", "commit-msg"))
	if err != nil {
		t.Fatal(err)
	}
	workflow := []byte("jobs:\n  lint:\n    uses: Helms-AI/agentflow/.github/workflows/jira-key.yml@" +
		strings.Repeat("0123456789", 4) + " # v0.60.0\n")
	// Each scenario runs pin --check, pin and pin --check again.
	// exit checks that pin --check exits 1 when something is behind, and 0 otherwise.
	exit := func(r goldentest.Run, behind bool) goldentest.Run {
		t.Helper()
		var e *hooks.ExitError
		if got := errors.As(r.Err, &e) && e.Code == 1; got != behind || (!behind && r.Err != nil) {
			t.Errorf("%s: err = %v, want exit 1 = %v", r.Command, r.Err, behind)
		}
		return r
	}
	scenario := func(name string, files map[string][]byte) {
		t.Helper()
		dir := t.TempDir()
		goldenGit(t, dir, "init", "-q")
		for rel, data := range files {
			write(dir, rel, data, 0o755)
		}
		t.Chdir(dir)
		g := newGoldenCLI(t)
		g.check("pin/"+name+"_check.txt", exit(g.run("", "pin", "--check"), true))
		g.check("pin/"+name+"_apply.txt", g.run("", "pin"))
		g.check("pin/"+name+"_recheck.txt", exit(g.run("", "pin", "--check"), false))
	}

	// Only the workflow: today's output, unchanged.
	scenario("workflow_only", map[string][]byte{".github/workflows/agentflow.yml": workflow})

	// The workflow and a stock launcher from an older release.
	scenario("stock_launcher", map[string][]byte{".github/workflows/agentflow.yml": workflow, ".agentflow/bin/agentflow": stock})

	// A customised hook only warns; no workflow, but a stock launcher.
	scenario("no_workflow", map[string][]byte{".agentflow/bin/agentflow": stock, ".githooks/commit-msg": []byte("#!/bin/sh\nexit 0\n")})

	// A launcher that cannot be replaced: pin still shows everything it changed.
	dir := t.TempDir()
	goldenGit(t, dir, "init", "-q")
	for rel, data := range map[string][]byte{".github/workflows/agentflow.yml": workflow, ".agentflow/bin/agentflow": stock,
		".agentflow/bin/agentflow.agentflow-new": []byte("committed\n"), ".githooks/commit-msg": hook} {
		write(dir, rel, data, 0o755)
	}
	t.Chdir(dir)
	g := newGoldenCLI(t)
	r := g.run("", "pin")
	if r.Err == nil {
		t.Fatal("pin succeeded although a launcher could not be replaced")
	}
	g.check("pin/partial_failure_apply.txt", r)
}

// TestPinRefusesGitVariables: pin never runs while GIT_DIR or GIT_WORK_TREE is
// set, because either could point it at another checkout (R39).
func TestPinRefusesGitVariables(t *testing.T) {
	goldenEnvironment(t, "")
	oldC, oldV := version.Commit, version.Version
	t.Cleanup(func() { version.Commit, version.Version = oldC, oldV })
	version.Commit, version.Version = strings.Repeat("abcdef1234", 4), "0.61.0"
	dir := t.TempDir()
	goldenGit(t, dir, "init", "-q")
	other := t.TempDir()
	goldenGit(t, other, "init", "-q")
	t.Chdir(dir)
	for _, v := range []string{"GIT_DIR", "GIT_WORK_TREE"} {
		t.Run(v, func(t *testing.T) {
			t.Setenv(v, filepath.Join(other, ".git"))
			g := newGoldenCLI(t)
			r := g.run("", "pin")
			if r.Err == nil || !strings.Contains(r.Err.Error(), v+" is set") || !strings.Contains(r.Err.Error(), "env -u GIT_DIR -u GIT_WORK_TREE agentflow pin") {
				t.Fatalf("pin with %s set: %v", v, r.Err)
			}
			g.check("pin/refused_"+strings.ToLower(v)+".txt", r)
		})
	}
}

// TestPinLinkedWorkflowRefreshesLaunchers: a caller workflow that is a link is
// left alone with a warning, and the stock launcher files are still replaced (#141.9).
func TestPinLinkedWorkflowRefreshesLaunchers(t *testing.T) {
	goldenEnvironment(t, "")
	oldC, oldV := version.Commit, version.Version
	t.Cleanup(func() { version.Commit, version.Version = oldC, oldV })
	version.Commit, version.Version = strings.Repeat("abcdef1234", 4), "0.61.0"
	stock, err := os.ReadFile(filepath.Join("..", "setup", "testdata", "stock", "v0.54.0", ".agentflow", "bin", "agentflow"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	goldenGit(t, dir, "init", "-q")
	if err := os.MkdirAll(filepath.Join(dir, ".agentflow", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".agentflow", "bin", "agentflow"), stock, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "elsewhere.yml")
	if err := os.WriteFile(target, []byte("jobs: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, ".github", "workflows", "agentflow.yml")); err != nil {
		t.Skip("cannot create links here:", err)
	}
	t.Chdir(dir)
	g := newGoldenCLI(t)
	r := g.run("", "pin")
	if r.Err != nil {
		t.Fatalf("pin: %v", r.Err)
	}
	if !strings.Contains(r.Stderr, "use a regular file, not a link") {
		t.Fatalf("no warning about the linked workflow: %q", r.Stderr)
	}
	got, err := os.ReadFile(filepath.Join(dir, ".agentflow", "bin", "agentflow"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) == string(stock) {
		t.Fatal("the stock launcher was not replaced")
	}
	if b, _ := os.ReadFile(target); string(b) != "jobs: {}\n" {
		t.Fatalf("the link's target changed: %q", b)
	}
	g.check("pin/linked_workflow_apply.txt", r)
}
