package app

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/aicompare"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/gitx"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// AI compares (ADR "Phase 9 compare"): ai compare, ai compare status, ai
// compare test, and the aic_ part of ai cancel and ai discard. These
// methods are thin: the rules live in internal/aicompare. The requester is
// on ctx, set by the calling surface; without one every rule treats the
// caller as an agent.

// AICompareRequest is one ai compare. There is no directory field: the
// compare starts from this App's worktree, the starting process's own.
type AICompareRequest struct {
	Harnesses []string
	Prompt    string
	// Foreground: a person's ai compare at a terminal that waits for the
	// runs and then runs the tests.
	Foreground bool
}

// AICompareGit is the git the compares run; nil is aicompare.SafeGitx.
// Tests set a fake over temporary repositories.
var AICompareGit aicompare.Git

// compareDeps builds aicompare's Deps from the session Options.
func (a *App) compareDeps(o aisession.Options, foreground bool) (aicompare.Deps, error) {
	m, err := aiManager(o)
	if err != nil {
		return aicompare.Deps{}, err
	}
	d := aicompare.Deps{Home: o.Home, AccountHome: o.AccountHome, Manager: m, Git: AICompareGit, Emit: o.Emit,
		WorktreeID: o.WorktreeID, Now: o.Now, Foreground: foreground, WorkDirs: o.WorkDirs}
	if d.Home == "" {
		d.Home = a.Home
	}
	d.Forbidden = func(line string) string {
		return policy.ForbiddenWith(line, nil, "", policy.NeverOptions{})
	}
	return d, nil
}

// CompareDeps is compareDeps for the session host's FinishCompare: what
// aicompare.Finish needs, with no Manager.
func CompareDeps(o aisession.Options) aicompare.Deps {
	return aicompare.Deps{Home: o.Home, AccountHome: o.AccountHome, Git: AICompareGit, Emit: o.Emit, WorktreeID: o.WorktreeID, Now: o.Now, WorkDirs: o.WorkDirs}
}

func (a *App) compareRequest(r AICompareRequest) aicompare.Request {
	dir := ""
	if a.Repo != nil {
		dir = a.Repo.Dir
	}
	return aicompare.Request{Harnesses: r.Harnesses, Prompt: r.Prompt, Dir: dir}
}

// compareScope is aiScope for compares, with the session check.
func (a *App) compareScope(ctx context.Context) (context.Context, error) {
	if a.inSession(ctx) {
		return nil, &AIRefusal{Refusal: &aisession.Refusal{Code: aisession.RefuseNested, Message: "an AI session cannot start, test, cancel or discard a compare"}}
	}
	return a.aiScope(ctx)
}

// AIComparePlan runs every ai compare check and returns the confirmation
// summary. It writes nothing.
func (a *App) AIComparePlan(ctx context.Context, o aisession.Options, r AICompareRequest) (aicompare.Plan, error) {
	ctx, err := a.compareScope(ctx)
	if err != nil {
		return aicompare.Plan{}, err
	}
	d, err := a.compareDeps(o, r.Foreground)
	if err != nil {
		return aicompare.Plan{}, err
	}
	p, err := aicompare.PlanCompare(ctx, d, a.compareRequest(r))
	return p, compareRefused(err)
}

// AICompare starts the compare: every run's worktree and session, or none.
func (a *App) AICompare(ctx context.Context, o aisession.Options, r AICompareRequest) (aicompare.Compare, error) {
	ctx, err := a.compareScope(ctx)
	if err != nil {
		return aicompare.Compare{}, err
	}
	d, err := a.compareDeps(o, r.Foreground)
	if err != nil {
		return aicompare.Compare{}, err
	}
	c, err := aicompare.Start(ctx, d, a.compareRequest(r))
	return c, compareRefused(err)
}

// AICompareList is ai compare status without an ID.
type AICompareList struct {
	Compares []aicompare.Compare `json:"compares"`
}

// AICompareStatus lists this repository's compares, or shows one with its
// runs' diffs and test output.
func (a *App) AICompareStatus(ctx context.Context, o aisession.Options, id aicompare.ID) (any, error) {
	ctx, err := a.aiScope(ctx)
	if err != nil {
		return nil, err
	}
	d, err := a.compareDeps(o, false)
	if err != nil {
		return nil, err
	}
	if id == "" {
		list, err := aicompare.Status(ctx, d)
		if err != nil {
			return nil, compareRefused(err)
		}
		return AICompareList{Compares: list}, nil
	}
	v, err := aicompare.Show(ctx, d, id)
	if err != nil {
		return nil, compareRefused(err)
	}
	return v, nil
}

// AICompareWait waits until no run of the compare runs.
func (a *App) AICompareWait(ctx context.Context, o aisession.Options, id aicompare.ID, every time.Duration) (aicompare.Compare, error) {
	ctx, err := a.aiScope(ctx)
	if err != nil {
		return aicompare.Compare{}, err
	}
	d, err := a.compareDeps(o, false)
	if err != nil {
		return aicompare.Compare{}, err
	}
	c, err := aicompare.Wait(ctx, d, id, every)
	return c, compareRefused(err)
}

// AICompareTestPlan is what ai compare test would run. Only a person at a
// terminal gets one.
func (a *App) AICompareTestPlan(ctx context.Context, o aisession.Options, id aicompare.ID) (aicompare.TestPlan, error) {
	ctx, err := a.compareScope(ctx)
	if err != nil {
		return aicompare.TestPlan{}, err
	}
	d, err := a.compareDeps(o, true)
	if err != nil {
		return aicompare.TestPlan{}, err
	}
	p, err := aicompare.PlanTests(ctx, d, id)
	return p, compareRefused(err)
}

// AICompareTest runs the person's test command in each run's worktree.
func (a *App) AICompareTest(ctx context.Context, o aisession.Options, id aicompare.ID, progress io.Writer) (aicompare.Compare, error) {
	ctx, err := a.compareScope(ctx)
	if err != nil {
		return aicompare.Compare{}, err
	}
	d, err := a.compareDeps(o, true)
	if err != nil {
		return aicompare.Compare{}, err
	}
	c, err := aicompare.RunTests(ctx, d, id, progress)
	return c, compareRefused(err)
}

// AICompareCancel cancels every running run of a compare (ai cancel aic_...).
func (a *App) AICompareCancel(ctx context.Context, o aisession.Options, id aicompare.ID) (aicompare.Compare, error) {
	ctx, err := a.compareScope(ctx)
	if err != nil {
		return aicompare.Compare{}, err
	}
	d, err := a.compareDeps(o, false)
	if err != nil {
		return aicompare.Compare{}, err
	}
	c, err := aicompare.Cancel(ctx, d, id)
	return c, compareRefused(err)
}

// AICompareDiscardPlan lists what discarding a compare removes and loses
// (the aic_ part of ai discard). Only a person at a terminal gets one.
func (a *App) AICompareDiscardPlan(ctx context.Context, o aisession.Options, id aicompare.ID) (aicompare.DiscardPlan, error) {
	ctx, err := a.compareScope(ctx)
	if err != nil {
		return aicompare.DiscardPlan{}, err
	}
	d, err := a.compareDeps(o, false)
	if err != nil {
		return aicompare.DiscardPlan{}, err
	}
	p, err := aicompare.PlanDiscard(ctx, d, id)
	return p, compareRefused(err)
}

// AICompareDiscard removes the worktrees and branches the person saw in
// seen, then the record.
func (a *App) AICompareDiscard(ctx context.Context, o aisession.Options, id aicompare.ID, seen aicompare.DiscardPlan) (aicompare.DiscardResult, error) {
	ctx, err := a.compareScope(ctx)
	if err != nil {
		return aicompare.DiscardResult{}, err
	}
	d, err := a.compareDeps(o, false)
	if err != nil {
		return aicompare.DiscardResult{}, err
	}
	res, err := aicompare.Discard(ctx, d, id, seen)
	return res, compareRefused(err)
}

// compareRefused shows an aisession refusal or a gitx safe-command refusal
// with its code, and for a git refusal the offending keys and the manual
// fix (ADR "Phase 9 safe worktree creation", after a session).
func compareRefused(err error) error {
	var sr *gitx.SafeRefusal
	var done *AIRefusal
	if err == nil || errors.As(err, &done) || !errors.As(err, &sr) {
		return refused(err)
	}
	fix := ""
	if len(sr.Keys) > 0 {
		fix = "These git configuration keys stop it: " + strings.Join(sr.Keys, "; ") +
			". See them with git config --local --list --show-origin, drop them with git config --local --unset-all KEY (or --worktree), then try again."
	}
	return &AIRefusal{Refusal: &aisession.Refusal{Code: sr.Code, Message: sr.Message, Fix: fix}}
}
