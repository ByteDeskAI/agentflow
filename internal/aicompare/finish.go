package aicompare

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// NestedNote marks an untracked folder holding .git in a run's files: its
// content is never diffed.
const NestedNote = " (nested repository, not diffed)"

// Finish gathers one run whose session ended: it lists the run's changes
// against Base on a private index (never the worktree's own), stores the
// sanitized diff in runs/<harness>.diff, cut at MaxDiffStored, records the
// run under the lock, and sets the compare ended once every run has
// ended. It is the host's Options.FinishCompare. When the listing refuses
// (git_include and the rest), the run keeps no diff and carries that code
// in DiffCode; Code stays the session's end code.
func Finish(ctx context.Context, d Deps, s aisession.Session) {
	id := ID(s.Compare)
	if !ValidID(string(id)) {
		return
	}
	c, err := Load(d.Home, id)
	if err != nil || d.checkRoot(c) != nil {
		return
	}
	i := runIndex(c, s)
	if i < 0 || c.Runs[i].Code != "" {
		return
	}
	run := c.Runs[i]
	var res diffResult
	if sctx, err := d.safeCtx(ctx, run.Worktree); err != nil {
		res = diffResult{code: failCode(err)}
	} else {
		// The run's worktree must belong to the compare's repository,
		// whatever its .git or commondir say (re-review 5).
		res = d.diff(gitx.WithSafeCommon(sctx, c.Common), run.Worktree, c.Base)
	}
	if res.code == "" && validHarness(run.Harness) {
		if err := writeFile(RunFile(d.Home, id, run.Harness, "diff"), []byte(res.patch)); err != nil {
			res = diffResult{code: CodeDiff}
		}
	}
	code := s.Code
	if code == "" {
		code = string(aisession.StateEnded)
	}
	c, err = update(d.Home, id, func(c *Compare) error {
		r := &c.Runs[i]
		if r.Code != "" {
			return errAlready
		}
		r.Code = code
		r.Unasked = s.Counters.Unasked
		r.Files, r.DiffStat, r.DiffBytes, r.Cut = res.files, res.stat, res.bytes, res.cut
		r.DiffCode = res.code
		if res.code != "" {
			r.Files, r.DiffStat, r.DiffBytes, r.Cut = []string{}, "", 0, false
		}
		if allEnded(*c) {
			if c.State == StateRunning {
				c.State = StateEnded
			}
			if c.EndedAt == nil {
				t := d.now()
				c.EndedAt = &t
			}
		}
		return nil
	})
	if err != nil {
		return
	}
	d.emit(ctx, c, c.State)
}

var errAlready = errors.New("aicompare: the run is already finished")

func runIndex(c Compare, s aisession.Session) int {
	for i, r := range c.Runs {
		if r.Session != "" && r.Session == s.ID {
			return i
		}
	}
	return -1
}

func allEnded(c Compare) bool {
	for _, r := range c.Runs {
		if r.Code == "" {
			return false
		}
	}
	return len(c.Runs) > 0
}

type diffResult struct {
	patch string // sanitized, at most MaxDiffStored
	files []string
	stat  string
	bytes int
	cut   bool
	code  string // why no diff is kept
}

// diff lists a run's changes against base: gitlinks (the 160000 entries of
// the index and of base) are left out of the private add, and an untracked
// folder holding .git is listed but not diffed.
func (d Deps) diff(ctx context.Context, worktree, base string) diffResult {
	g := d.git()
	fail := func(err error) diffResult {
		var sr *gitx.SafeRefusal
		if errors.As(err, &sr) {
			return diffResult{code: sr.Code}
		}
		return diffResult{code: CodeDiff}
	}
	var exclude []string
	for _, args := range [][]string{{"ls-files", "-s", "-z"}, {"ls-tree", "-r", "-z", base}} {
		out, err := g.SafeGit(ctx, worktree, args...)
		if err != nil {
			return fail(err)
		}
		for _, p := range gitlinks(out) {
			if !slices.Contains(exclude, p) {
				exclude = append(exclude, p)
			}
		}
	}
	status, err := g.SafeGit(ctx, worktree, "status", "--porcelain=v1", "-z", "--ignore-submodules=all")
	if err != nil {
		return fail(err)
	}
	var nested []string
	for _, e := range statusEntries(status) {
		if e.code == "??" && strings.HasSuffix(e.path, "/") {
			for _, p := range nestedRepos(worktree, strings.TrimSuffix(e.path, "/")) {
				nested = append(nested, p)
				exclude = append(exclude, p)
			}
		}
	}
	slices.Sort(exclude)
	patch, names, err := g.PrivateDiff(ctx, worktree, base, exclude)
	if err != nil {
		return fail(err)
	}
	res := diffResult{bytes: len(patch), stat: diffStat(patch)}
	res.patch = aisession.Sanitize(patch, 0)
	if len(res.patch) > MaxDiffStored {
		res.patch, res.cut = aisession.Clamp(res.patch, MaxDiffStored), true
	}
	for _, n := range names {
		if n == "" || len(res.files) >= aisession.MaxChangedFiles {
			continue
		}
		res.files = append(res.files, aisession.Visible(n, 512))
	}
	for _, n := range nested {
		if len(res.files) < aisession.MaxChangedFiles {
			res.files = append(res.files, aisession.Visible(n, 512)+NestedNote)
		}
	}
	if res.files == nil {
		res.files = []string{}
	}
	return res
}

// maxNestedWalk bounds the folders nestedRepos looks at in one untracked
// folder.
const maxNestedWalk = 10000

// nestedRepos lists the folders at or below the untracked folder rel that
// hold .git: repositories git status shows only as their untracked parent.
// It does not look inside one it found, nor follow links.
func nestedRepos(worktree, rel string) []string {
	var out []string
	seen := 0
	root := filepath.Join(worktree, filepath.FromSlash(rel))
	_ = filepath.WalkDir(root, func(p string, e os.DirEntry, err error) error {
		if err != nil || !e.IsDir() {
			return nil
		}
		if seen++; seen > maxNestedWalk {
			return filepath.SkipAll
		}
		if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
			if r, err := filepath.Rel(worktree, p); err == nil {
				out = append(out, filepath.ToSlash(r))
			}
			return filepath.SkipDir
		}
		return nil
	})
	return out
}

// gitlinks are the paths of the 160000 entries of `ls-files -s -z` and
// `ls-tree -r -z` output.
func gitlinks(out string) []string {
	var paths []string
	for _, rec := range strings.Split(out, "\x00") {
		meta, path, ok := strings.Cut(rec, "\t")
		if ok && strings.HasPrefix(meta, "160000 ") {
			paths = append(paths, path)
		}
	}
	return paths
}

// diffStat summarizes a patch: files, insertions and deletions, as git's
// --shortstat says them.
func diffStat(patch string) string {
	files, add, del := 0, 0, 0
	inHunk := false
	for _, line := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			files++
			inHunk = false
		case strings.HasPrefix(line, "@@"):
			inHunk = true
		case !inHunk:
		case strings.HasPrefix(line, "+"):
			add++
		case strings.HasPrefix(line, "-"):
			del++
		}
	}
	if files == 0 {
		return "no changes"
	}
	plural := func(n int, one, many string) string {
		if n == 1 {
			return fmt.Sprintf("%d %s", n, one)
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	return fmt.Sprintf("%s, %s, %s", plural(files, "file changed", "files changed"),
		plural(add, "insertion(+)", "insertions(+)"), plural(del, "deletion(-)", "deletions(-)"))
}
