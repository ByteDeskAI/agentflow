package worktree

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/gitx"
)

// DefaultCheckoutPattern is where a primary checkout is looked for when
// worktree.checkout_patterns is not set.
const DefaultCheckoutPattern = "~/GitHub/{name}"

// maxScanDepth is how many folders below a pattern's root the origin scan
// looks for a checkout.
const maxScanDepth = 2

// CheckoutNotFound says where a checkout was looked for, and what to add to
// the personal configuration.
type CheckoutNotFound struct {
	Repo  string
	Tried []string
	// Suggest is a checkout whose origin is Repo, found by the scan but not
	// by any pattern, or "".
	Suggest string
}

func (e *CheckoutNotFound) Error() string {
	dir := e.Suggest
	if dir == "" {
		dir = "/path/to/" + e.Repo
	}
	msg := fmt.Sprintf("no checkout of %s found (tried %s). ", e.Repo, strings.Join(e.Tried, ", "))
	if e.Suggest != "" {
		msg += fmt.Sprintf("%s has it as origin. ", e.Suggest)
	} else {
		msg += "Clone it, or "
	}
	return msg + fmt.Sprintf("add this to ~/.agentflow/config.yml:\n\nworktree:\n  checkouts:\n    %s: %s", e.Repo, dir)
}

// FindCheckout returns the primary checkout of repo (NAME or OWNER/NAME):
// worktree.checkouts.<owner/name>, then worktree.checkouts.<name>, then each
// of worktree.checkout_patterns with {owner} and {name} filled in (default
// ~/GitHub/{name}). A pattern match must have repo as origin when repo names
// an owner and the patterns are set; the default keeps today's behaviour.
// When nothing matches, the folders under the patterns' roots are scanned for
// a checkout whose origin is repo, and the error suggests the setting.
func (s Settings) FindCheckout(ctx context.Context, repo string) (string, error) {
	repo = strings.TrimSuffix(strings.Trim(strings.ToLower(repo), "/"), ".git")
	owner, name, hasOwner := strings.Cut(repo, "/")
	if !hasOwner {
		owner, name = "", repo
	}
	var tried []string
	for _, key := range []string{repo, name} {
		for k, dir := range s.Checkouts {
			if strings.EqualFold(k, key) {
				return dir, nil
			}
		}
	}
	patterns, custom := s.Patterns, true
	if len(patterns) == 0 {
		patterns, custom = []string{DefaultCheckoutPattern}, false
	}
	for _, p := range patterns {
		if strings.Contains(p, "{owner}") && owner == "" {
			continue
		}
		dir := expand(s.home, strings.NewReplacer("{owner}", owner, "{name}", name).Replace(p))
		tried = append(tried, dir)
		if !isGitCheckout(dir) {
			continue
		}
		if !custom || owner == "" || OriginSlug(ctx, dir) == repo {
			return dir, nil
		}
	}
	nf := &CheckoutNotFound{Repo: repo, Tried: tried}
	if owner != "" {
		nf.Suggest = s.scanOrigin(ctx, patterns, name, repo)
	}
	return "", nf
}

// scanOrigin looks under the static part of each pattern, at most
// maxScanDepth folders deep and without following links, for a folder named
// name whose origin is repo.
func (s Settings) scanOrigin(ctx context.Context, patterns []string, name, repo string) string {
	var roots []string
	for _, p := range patterns {
		root := p
		if i := strings.Index(p, "{"); i >= 0 {
			root = filepath.Dir(p[:i] + "x")
		}
		root = expand(s.home, root)
		if !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	for _, root := range roots {
		if dir := scan(ctx, root, name, repo, maxScanDepth); dir != "" {
			return dir
		}
	}
	return ""
}

func scan(ctx context.Context, dir, name, repo string, depth int) string {
	if depth == 0 {
		return ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") { // IsDir is false for a link
			continue
		}
		p := filepath.Join(dir, e.Name())
		if strings.EqualFold(e.Name(), name) && isGitCheckout(p) && OriginSlug(ctx, p) == repo {
			return p
		}
	}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			if found := scan(ctx, filepath.Join(dir, e.Name()), name, repo, depth-1); found != "" {
				return found
			}
		}
	}
	return ""
}

func isGitCheckout(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// OriginSlug returns the lower-case GitHub owner/name of dir's origin, or "".
func OriginSlug(ctx context.Context, dir string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "remote", "get-url", "origin")
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "GIT_DIR=") || strings.HasPrefix(kv, "GIT_WORK_TREE=") || strings.HasPrefix(kv, "GIT_COMMON_DIR=")
	})
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.ToLower(gitx.ParseGitHubRemote(strings.TrimSpace(string(out))))
}
