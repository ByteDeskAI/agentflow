package aicompare

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// Git is every git command a compare runs: the safe commands of "Phase 9
// safe worktree creation" and nothing else. Production uses SafeGitx; tests
// pass a fake over temporary repositories.
type Git interface {
	PlanSafeAdd(ctx context.Context, a gitx.SafeAdd) (gitx.SafePlan, error)
	ApplySafeAdd(ctx context.Context, a gitx.SafeAdd, p gitx.SafePlan) error
	PlanSafeRemove(ctx context.Context, checkout, path, branch string) (gitx.SafePlan, gitx.Loss, error)
	ApplySafeRemove(ctx context.Context, checkout, path, branch string, p gitx.SafePlan) error
	SafeGit(ctx context.Context, dir string, args ...string) (string, error)
	// PrivateDiff stages every change in dir on a private index (never
	// the worktree's own), leaving out the exclude paths (gitlinks), and
	// returns `diff --cached --no-ext-diff --no-textconv
	// --ignore-submodules=all <base>` and its -z name list.
	PrivateDiff(ctx context.Context, dir, base string, exclude []string) (patch string, names []string, err error)
}

// SafeGitx is the production Git: the gitx safe commands.
type SafeGitx struct{}

func (SafeGitx) PlanSafeAdd(ctx context.Context, a gitx.SafeAdd) (gitx.SafePlan, error) {
	return gitx.PlanSafeAdd(ctx, a)
}

func (SafeGitx) ApplySafeAdd(ctx context.Context, a gitx.SafeAdd, p gitx.SafePlan) error {
	return gitx.ApplySafeAdd(ctx, a, p)
}

func (SafeGitx) PlanSafeRemove(ctx context.Context, checkout, path, branch string) (gitx.SafePlan, gitx.Loss, error) {
	return gitx.PlanSafeRemove(ctx, checkout, path, branch)
}

func (SafeGitx) ApplySafeRemove(ctx context.Context, checkout, path, branch string, p gitx.SafePlan) error {
	return gitx.ApplySafeRemove(ctx, checkout, path, branch, p)
}

func (SafeGitx) SafeGit(ctx context.Context, dir string, args ...string) (string, error) {
	return gitx.SafeGit(ctx, dir, args...)
}

func (SafeGitx) PrivateDiff(ctx context.Context, dir, base string, exclude []string) (string, []string, error) {
	return gitx.SafeDiff(ctx, dir, base, exclude)
}

// Deps is what this package needs from the layers above (ops builds it).
type Deps struct {
	// Home is the agentflow home the sessions run under; AccountHome is
	// the OS account's own home when AGENTFLOW_HOME names another, else ""
	// (R2: its layer must agree).
	Home, AccountHome string
	// Manager starts, reads and cancels the runs' sessions.
	Manager aisession.Manager
	// Git runs every git command; nil is SafeGitx.
	Git Git
	// Emit delivers ai.compare.changed; nil drops events.
	Emit func(ctx context.Context, e bus.Event) error
	// WorktreeID is the event store's ID for a worktree.
	WorktreeID func(ctx context.Context, dir string) (string, error)
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// Foreground: a person's ai compare at a terminal that waits for the
	// runs and then runs the tests (Plan.Tests).
	Foreground bool
	// Running counts the sessions that are not ended, for max_running at
	// plan time (Store.CreateGroup counts again at start). nil counts the
	// session stores.
	Running func(ctx context.Context) (int, error)
	// Forbidden checks a test command line against policy.ForbiddenWith
	// (a package this one may not import): a reason, or "".
	Forbidden func(line string) string
	// TestEnv is one run's test environment and PATH; nil is
	// aisession.TerminalEnv ("tests.go", testEnv).
	TestEnv func(ctx context.Context, id ID, harness, common string) (env, path []string, err error)
	// WorkDirs lists the repositories the console serves, for the session
	// PATH rules of the safe git and the test environment.
	WorkDirs func(ctx context.Context) ([]string, error)
}

func (d Deps) workDirs(ctx context.Context) ([]string, error) {
	if d.WorkDirs == nil {
		return nil, nil
	}
	return d.WorkDirs(ctx)
}

// safeCtx puts the safe git commands' runtime in ctx
// (aisession.SafeGitEnv), unless it is there already or a test Git runs
// them. Without it every safe command refuses git_config.
func (d Deps) safeCtx(ctx context.Context, dirs ...string) (context.Context, error) {
	if d.Git != nil {
		return ctx, nil
	}
	if _, ok := gitx.SafeEnvFrom(ctx); ok {
		return ctx, nil
	}
	served, err := d.workDirs(ctx)
	if err != nil {
		return ctx, err
	}
	env, err := aisession.SafeGitEnv(ctx, d.Home, append(dirs, served...))
	if err != nil {
		return ctx, refuse(gitx.CodeGitConfig, "agentflow cannot set up its safe git: "+err.Error(), "")
	}
	return gitx.WithSafeEnv(ctx, env), nil
}

func (d Deps) git() Git {
	if d.Git == nil {
		return SafeGitx{}
	}
	return d.Git
}

func (d Deps) now() time.Time {
	if d.Now == nil {
		return time.Now().UTC()
	}
	return d.Now().UTC()
}

// layers loads the person's layer and, when AGENTFLOW_HOME names another
// home, the account's.
// noAccount is the account layer when AGENTFLOW_HOME names another home
// and the account's own home does not exist yet. It holds no test command,
// so testSettings refuses one set in the session home alone; for every
// other setting it is no layer, as in the session layer (aisession's
// accountLayer), so max_running and test_timeout come from this home.
var noAccount = &config.User{}

func (d Deps) layers() (user, account *config.User, err error) {
	user, err = config.LoadUserAt(d.Home)
	if err != nil {
		return nil, nil, err
	}
	if d.AccountHome != "" && filepath.IsAbs(d.AccountHome) && !sameDir(d.AccountHome, d.Home) {
		st, err := os.Stat(d.AccountHome)
		switch {
		case err == nil && st.IsDir():
			if account, err = config.LoadUserAt(d.AccountHome); err != nil {
				return nil, nil, err
			}
		case errors.Is(err, fs.ErrNotExist):
			// No account home yet: noAccount, so a test command this home
			// alone sets is refused (test_command_account).
			account = noAccount
		case err != nil:
			return nil, nil, err
		default:
			return nil, nil, errors.New("aicompare: the account's agentflow home is not a folder")
		}
	}
	return user, account, nil
}

// running counts the sessions not ended in this home's store and, when
// AGENTFLOW_HOME names another home, in the account's own store. Store.List
// leaves out the account store's stubs of other homes' sessions, so no
// session is counted twice.
func (d Deps) running(ctx context.Context) (int, error) {
	if d.Running != nil {
		return d.Running(ctx)
	}
	homes := []string{d.Home}
	if d.AccountHome != "" && filepath.IsAbs(d.AccountHome) && !sameDir(d.AccountHome, d.Home) {
		homes = append(homes, d.AccountHome)
	}
	n := 0
	for _, home := range homes {
		if _, err := os.Stat(filepath.Join(home, "ai")); err != nil {
			continue
		}
		st, err := aisession.OpenStore(home)
		if err != nil {
			return 0, err
		}
		list, err := st.List()
		if err != nil {
			return 0, err
		}
		for _, s := range list {
			if s.State != aisession.StateEnded {
				n++
			}
		}
	}
	return n, nil
}

// emit publishes ai.compare.changed for c: IDs, codes and counts only.
func (d Deps) emit(ctx context.Context, c Compare, state State) {
	d.emitFrom(ctx, c, state, c.From)
}

// emitFrom is emit with the starting worktree given.
func (d Deps) emitFrom(ctx context.Context, c Compare, state State, from string) {
	if d.Emit == nil {
		return
	}
	p := bus.AICompareChanged{Compare: string(c.ID), State: string(state), Code: c.Code, Runs: len(c.Runs)}
	for _, r := range c.Runs {
		if r.Code != "" {
			p.Ended++
		}
		if r.Test != nil {
			switch r.Test.Code {
			case TestPassed:
				p.Passed++
			default:
				p.Failed++
			}
		}
	}
	b, err := json.Marshal(p)
	if err != nil {
		return
	}
	wt := ""
	if from != "" && d.WorktreeID != nil {
		wt, _ = d.WorktreeID(ctx, from)
	}
	e := bus.Event{Type: bus.TypeAICompareChanged, Repo: bus.RepoID(repoIDOf(c.Common)), Worktree: bus.WorktreeID(wt),
		Source: "cli", Time: d.now(), Payload: b}
	_ = d.Emit(context.WithoutCancel(ctx), e)
}

// repoIDOf is the event store's repository ID, from the common git
// directory (as the session layer reads it).
func repoIDOf(common string) string {
	b, err := os.ReadFile(filepath.Join(common, "agentflow", "events", "repo-id"))
	if err != nil {
		return ""
	}
	id := strings.TrimSpace(string(b))
	if len(id) > 64 || strings.ContainsAny(id, "/\\\x00 ") {
		return ""
	}
	return id
}
