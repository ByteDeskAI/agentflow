package aicompare

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// planned is a Plan with what Start needs and output never shows.
type planned struct {
	plan     Plan
	id       ID
	common   string // the home repository's common git directory, resolved
	top      string // the starting worktree's top level
	checkout string // the primary checkout
	branch   string
	from     string // the starting process's directory
	runs     []plannedRun
	tests    []string
	timeout  time.Duration
}

type plannedRun struct {
	harness string
	name    string
	add     gitx.SafeAdd
	git     gitx.SafePlan
}

// MaxNotCarried caps Plan.NotCarried.
const MaxNotCarried = 50

// PlanCompare runs every check of a compare and returns the confirmation
// summary. It writes nothing and starts nothing. A failed check is an
// *aisession.Refusal or a *gitx.SafeRefusal.
func PlanCompare(ctx context.Context, d Deps, r Request) (Plan, error) {
	p, err := d.plan(ctx, r)
	if err != nil {
		return Plan{}, err
	}
	return p.plan, nil
}

func (d Deps) plan(ctx context.Context, r Request) (*planned, error) {
	req, _ := aisession.RequesterFrom(ctx)
	if req.Kind == aisession.RequesterSession {
		return nil, refuse(aisession.RefuseNested, "An AI session cannot start a compare.", "Ask the person to run agentflow ai compare in their own terminal.")
	}
	if err := checkRequest(r); err != nil {
		return nil, err
	}
	if d.Manager == nil {
		return nil, errors.New("aicompare: no session manager")
	}
	ctx, err := d.safeCtx(ctx, r.Dir)
	if err != nil {
		return nil, err
	}
	g := d.git()
	p := &planned{from: r.Dir}
	if p.top, p.common, p.plan.Base, p.branch, err = repoOf(ctx, g, r.Dir); err != nil {
		return nil, err
	}
	p.plan.Branch = p.branch
	if filepath.Base(p.common) != ".git" {
		return nil, refuse(aisession.RefuseNotWorktree, "agentflow compares only in a repository with a primary checkout.", "")
	}
	p.checkout = filepath.Dir(p.common)

	user, account, err := d.layers()
	if err != nil {
		return nil, err
	}
	maxRunning := user.AI.Sessions.EffectiveMaxRunning()
	if account != nil && account != noAccount {
		maxRunning = min(maxRunning, account.AI.Sessions.EffectiveMaxRunning())
	}
	running, err := d.running(ctx)
	if err != nil {
		return nil, err
	}
	if running+len(r.Harnesses) > maxRunning {
		return nil, refuse(aisession.RefuseLimitRunning,
			fmt.Sprintf("A compare of %d harnesses needs %d free session slots; ai.sessions.max_running is %d and %d sessions run.", len(r.Harnesses), len(r.Harnesses), maxRunning, running),
			"Wait for running sessions to end, compare fewer harnesses, or raise ai.sessions.max_running in your own settings.")
	}
	root, err := worktreeRoot(d, user)
	if err != nil {
		return nil, err
	}

	p.id = NewID(p.common, p.plan.Base, r.Harnesses, r.Prompt)
	p.plan.Compare = p.id
	if exists(d.Home, p.id) {
		return nil, refuse(aisession.RefuseCompareExists, "This compare ("+string(p.id)+") already exists: the same harnesses, prompt and base commit.",
			"See it with agentflow ai compare status "+string(p.id)+", or discard it first with agentflow ai discard "+string(p.id)+".")
	}
	if p.tests, p.timeout, err = testSettings(user, account); err != nil {
		return nil, err
	}
	p.plan.TestCommand = p.tests
	p.plan.TestTimeout = p.timeout
	switch {
	case len(p.tests) == 0:
		p.plan.Tests = TestsNoTestCommand
	case req.Kind != aisession.RequesterPerson || req.Surface != aisession.SurfaceTerminal || !d.Foreground:
		p.plan.Tests = TestsNeedsPerson
	default:
		p.plan.Tests = TestsAfter
	}
	if p.plan.NotCarried, err = notCarried(ctx, g, p.top); err != nil {
		return nil, err
	}
	p.plan.Keep = KeepText(p.id)

	repoName := filepath.Base(p.checkout)
	for _, h := range r.Harnesses {
		wt := filepath.Join(root, repoName, "compare", string(p.id), runDir(p.id, h))
		ai, err := d.Manager.Prepare(ctx, startRequest(p.id, h, r.Prompt, wt, r.Dir))
		if err != nil {
			return nil, err
		}
		add := gitx.SafeAdd{Checkout: p.checkout, Path: wt, Branch: "compare/" + string(p.id) + "/" + h, Start: p.plan.Base}
		gp, err := g.PlanSafeAdd(ctx, add)
		if err != nil {
			return nil, err
		}
		p.runs = append(p.runs, plannedRun{harness: h, name: aisession.SanitizeLine(ai.HarnessName, 64), add: add, git: gp})
		p.plan.Runs = append(p.plan.Runs, RunPlan{Harness: h, Worktree: tildePath(wt), Branch: add.Branch, Git: gp, AI: ai})
	}
	return p, nil
}

// startRequest is one run's session request. Only this package sets
// StartRequest.Compare (TestOnlyDelegateAndCompareSetStartDir).
func startRequest(id ID, harness, prompt, worktree, from string) aisession.StartRequest {
	return aisession.StartRequest{Harness: harness, Prompt: prompt, Dir: worktree, Detach: true,
		Compare: &aisession.CompareStart{ID: string(id), From: from}}
}

func checkRequest(r Request) error {
	n := len(r.Harnesses)
	if n < MinHarnesses || n > MaxHarnesses {
		return refuse(CodeUsage, fmt.Sprintf("A compare runs %d to %d harnesses; this one names %d.", MinHarnesses, MaxHarnesses, n), "Give --harness two to four times.")
	}
	for i, h := range r.Harnesses {
		if !validHarness(h) {
			return refuse(CodeUsage, fmt.Sprintf("%q is not a harness ID.", aisession.Visible(h, 80)), "Use the IDs agentflow ai harnesses lists.")
		}
		if slices.Contains(r.Harnesses[:i], h) {
			return refuse(CodeUsage, "The harness "+h+" is named twice.", "Name each harness once.")
		}
	}
	if strings.TrimSpace(r.Prompt) == "" {
		return refuse(CodeUsage, "The prompt is empty.", "")
	}
	if len(r.Prompt) > aisession.MaxPrompt {
		return refuse(CodeUsage, fmt.Sprintf("The prompt is longer than %d bytes.", aisession.MaxPrompt), "")
	}
	if r.Dir == "" || !filepath.IsAbs(r.Dir) {
		return refuse(aisession.RefuseNotWorktree, "A compare starts from a worktree, and this process has none.", "")
	}
	return nil
}

// repoOf reads the starting worktree through SafeGit: its top level, the
// common git directory, HEAD's full SHA and its branch ("" when detached).
func repoOf(ctx context.Context, g Git, dir string) (top, common, head, branch string, err error) {
	run := func(args ...string) (string, error) {
		out, err := g.SafeGit(ctx, dir, args...)
		return strings.TrimSpace(out), err
	}
	notRepo := func(err error) error {
		var sr *gitx.SafeRefusal
		if errors.As(err, &sr) {
			return err
		}
		return refuse(aisession.RefuseNotWorktree, "This directory is not in a git worktree with a commit.", "")
	}
	if top, err = run("rev-parse", "--show-toplevel"); err != nil || top == "" {
		return "", "", "", "", notRepo(err)
	}
	if common, err = run("rev-parse", "--path-format=absolute", "--git-common-dir"); err != nil || common == "" {
		return "", "", "", "", notRepo(err)
	}
	if head, err = run("rev-parse", "--verify", "HEAD^{commit}"); err != nil || len(head) < 40 {
		return "", "", "", "", notRepo(err)
	}
	if branch, err = run("rev-parse", "--abbrev-ref", "HEAD"); err != nil || branch == "HEAD" {
		branch = ""
	}
	return resolved(top), resolved(common), head, aisession.SanitizeLine(branch, 256), nil
}

// notCarried lists the starting worktree's uncommitted paths: the runs
// start at HEAD and do not get them.
func notCarried(ctx context.Context, g Git, top string) ([]string, error) {
	out, err := g.SafeGit(ctx, top, "status", "--porcelain=v1", "-z", "--ignore-submodules=all")
	if err != nil {
		var sr *gitx.SafeRefusal
		if errors.As(err, &sr) {
			return nil, err
		}
		return nil, nil
	}
	var paths []string
	for _, e := range statusEntries(out) {
		if len(paths) == MaxNotCarried {
			break
		}
		paths = append(paths, aisession.Visible(e.path, 512))
	}
	return paths, nil
}

type statusEntry struct {
	code string // the two status letters
	path string
}

// statusEntries parses `status --porcelain=v1 -z`: a rename's source
// follows it as its own NUL field and is skipped.
func statusEntries(out string) []statusEntry {
	fields := strings.Split(out, "\x00")
	var es []statusEntry
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		e := statusEntry{code: f[:2], path: f[3:]}
		if e.code[0] == 'R' || e.code[0] == 'C' {
			i++
		}
		es = append(es, e)
	}
	return es
}

// testSettings is the test command and its time limit, from the person's
// layer only, agreeing with the account layer (R2): the same command, the
// lower time limit.
func testSettings(u, account *config.User) ([]string, time.Duration, error) {
	timeout := u.AI.Compare.EffectiveTestTimeout()
	if account != nil && account != noAccount {
		timeout = min(timeout, account.AI.Compare.EffectiveTestTimeout())
	}
	cmd := u.AI.Compare.TestCommand
	if strings.TrimSpace(cmd) == "" {
		return nil, timeout, nil
	}
	if account != nil && account.AI.Compare.TestCommand != cmd {
		return nil, 0, refuse(aisession.RefuseTestCommandAccount,
			"ai.compare.test_command in this agentflow home is not the one your account's own settings hold.",
			"Set the same ai.compare.test_command in ~/.agentflow/config.yml, or unset it here.")
	}
	words, err := TestWords(cmd)
	if err != nil {
		return nil, 0, refuse(CodeTestCommand, err.Error(), "Fix ai.compare.test_command with agentflow config.")
	}
	return words, timeout, nil
}

// TestWords splits a test command into the words that run: config's rule,
// and no quoting characters, since agentflow reads none (integration
// amendment 5), so the words shown are the words that run.
func TestWords(cmd string) ([]string, error) {
	if strings.ContainsAny(cmd, "\"'\\") {
		return nil, errors.New("ai.compare.test_command may not hold a quote or a backslash: agentflow reads no quoting")
	}
	return config.AICompareTestWords(cmd)
}

// worktreeRoot is where the runs' worktrees go: the session home's
// personal worktree.root, else ~/.worktrees (R6, R9). A repository's
// worktree.root is never read. A root inside a repository, the agentflow
// home, the account's ~/.agentflow or ~/.agentflow-ui is refused.
func worktreeRoot(d Deps, u *config.User) (string, error) {
	account := accountHome()
	root := strings.TrimSpace(u.Worktree.Root)
	switch {
	case root == "":
		if account == "" {
			return "", refuse(aisession.RefuseWorktreeRootUnsafe, "agentflow cannot find your account's home folder for ~/.worktrees.", "Set worktree.root in your own settings.")
		}
		root = filepath.Join(account, ".worktrees")
	case root == "~" || strings.HasPrefix(root, "~/"):
		if account == "" {
			return "", refuse(aisession.RefuseWorktreeRootUnsafe, "agentflow cannot find your account's home folder.", "")
		}
		root = filepath.Join(account, strings.TrimPrefix(root, "~"))
	}
	if !filepath.IsAbs(root) {
		return "", refuse(aisession.RefuseWorktreeRootUnsafe, "worktree.root must be an absolute folder.", "Set worktree.root to an absolute path.")
	}
	root = filepath.Clean(root)
	unsafe := func(why string) error {
		return refuse(aisession.RefuseWorktreeRootUnsafe, "worktree.root "+tildePath(root)+" "+why+", so agentflow does not put compare worktrees there.",
			"Set worktree.root in your own settings to a folder outside every repository and agentflow home.")
	}
	homes := []string{d.Home}
	if account != "" {
		homes = append(homes, filepath.Join(account, ".agentflow"), filepath.Join(account, ".agentflow-ui"))
	}
	if d.AccountHome != "" {
		homes = append(homes, d.AccountHome)
	}
	for _, h := range homes {
		if h != "" && inside(root, h) {
			return "", unsafe("is inside an agentflow home")
		}
	}
	existing := nearestExisting(root)
	if in, why := config.InsideRepository(existing); in {
		return "", unsafe(why)
	}
	// Records store resolved paths (integration amendment 6): resolve the
	// part that exists, and keep the rest as it is.
	rest, err := filepath.Rel(existing, root)
	if err != nil {
		return "", unsafe("cannot be resolved")
	}
	return filepath.Join(resolved(existing), rest), nil
}

// nearestExisting is p or its nearest parent that exists.
func nearestExisting(p string) string {
	for {
		if _, err := os.Lstat(p); err == nil {
			return p
		}
		parent := filepath.Dir(p)
		if parent == p {
			return p
		}
		p = parent
	}
}

// accountHome is the OS account's home folder (config.AccountHome: from
// os/user, never $HOME; tests override it there or here).
var accountHome = func() string {
	h, err := config.AccountHome()
	if err != nil || h == "" || !filepath.IsAbs(h) {
		return ""
	}
	return h
}

// tildePath shows a path under the account's home as "~/...".
func tildePath(p string) string {
	home := accountHome()
	if home == "" || p == "" {
		return p
	}
	for _, h := range []string{home, resolved(home)} {
		if p == h {
			return "~"
		}
		if strings.HasPrefix(p, h+string(os.PathSeparator)) {
			return "~" + p[len(h):]
		}
	}
	return p
}
