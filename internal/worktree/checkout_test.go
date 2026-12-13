package worktree

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/config"
)

func cloneAt(t *testing.T, dir, slug string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "https://github.com/" + slug + ".git"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

func settingsFor(t *testing.T, home string, user *config.User) Settings {
	t.Helper()
	s := Resolve(nil, user)
	s.home = home
	for name, dir := range s.Checkouts {
		if strings.HasPrefix(dir, "~/") {
			s.Checkouts[name] = filepath.Join(home, dir[2:])
		}
	}
	return s
}

func TestFindCheckout(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	home := t.TempDir()
	nested := filepath.Join(home, "GitHub", "helms-ai", "harness-router")
	flat := filepath.Join(home, "GitHub", "agentflow")
	fork := filepath.Join(home, "GitHub", "ryanhelms", "tool")
	cloneAt(t, nested, "Helms-AI/harness-router")
	cloneAt(t, flat, "Helms-AI/agentflow")
	cloneAt(t, fork, "someone/tool")
	ctx := t.Context()

	// Default: ~/GitHub/{name} only, as before.
	s := settingsFor(t, home, nil)
	if got, err := s.FindCheckout(ctx, "agentflow"); err != nil || got != flat {
		t.Errorf("default by name: %q %v", got, err)
	}
	if got, err := s.FindCheckout(ctx, "Helms-AI/agentflow"); err != nil || got != flat {
		t.Errorf("default by slug: %q %v", got, err)
	}
	_, err := s.FindCheckout(ctx, "Helms-AI/harness-router")
	var nf *CheckoutNotFound
	if !errors.As(err, &nf) || nf.Suggest != nested || !strings.Contains(err.Error(), "helms-ai/harness-router: "+nested) {
		t.Errorf("default misses the nested layout and suggests it: %v", err)
	}

	// Patterns, in order, with the origin checked when an owner is given.
	u := &config.User{}
	u.Worktree.CheckoutPatterns = []string{"~/GitHub/{name}", "~/GitHub/{owner}/{name}"}
	s = settingsFor(t, home, u)
	if got, err := s.FindCheckout(ctx, "Helms-AI/harness-router"); err != nil || got != nested {
		t.Errorf("owner pattern: %q %v", got, err)
	}
	if _, err := s.FindCheckout(ctx, "harness-router"); err == nil {
		t.Error("{owner} patterns need an owner")
	}
	if _, err := s.FindCheckout(ctx, "ryanhelms/tool"); err == nil {
		t.Error("a checkout whose origin is another repository matched")
	}

	// worktree.checkouts wins, by owner/name or by name.
	u.Worktree.Checkouts = map[string]string{"ryanhelms/tool": fork}
	s = settingsFor(t, home, u)
	if got, err := s.FindCheckout(ctx, "ryanhelms/tool"); err != nil || got != fork {
		t.Errorf("checkouts by slug: %q %v", got, err)
	}
}

// The scan follows no links and goes at most two folders deep.
func TestScanLimits(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	home := t.TempDir()
	deep := filepath.Join(home, "GitHub", "a", "b", "c", "x")
	cloneAt(t, deep, "o/x")
	elsewhere := filepath.Join(t.TempDir(), "x")
	cloneAt(t, elsewhere, "o/x")
	if err := os.Symlink(filepath.Dir(elsewhere), filepath.Join(home, "GitHub", "link")); err != nil {
		t.Fatal(err)
	}
	s := settingsFor(t, home, nil)
	_, err := s.FindCheckout(t.Context(), "o/x")
	var nf *CheckoutNotFound
	if !errors.As(err, &nf) || nf.Suggest != "" {
		t.Errorf("scan went too deep or through a link: %v", err)
	}
}
