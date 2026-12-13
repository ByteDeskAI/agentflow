package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/delegate"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// Delegate hands a task to an agent session in another repository: a running
// tmux session there, the client's own session tools, or a new tmux session in
// that repository's checkout (worktree.checkouts in ~/.agentflow/config.yml).
// A session never changes another repository itself; see docs/repo-boundary.md.
func (a *App) Delegate(ctx context.Context, req delegate.Request, token string) (any, error) {
	name := delegate.RepoName(req.Repo)
	if name == "" {
		return nil, errors.New("delegate needs --repo NAME: the repository the work belongs to")
	}
	home, err := boundary.ResolveDir(ctx, a.Repo.Dir)
	if err != nil {
		return nil, err
	}
	if req.Harness != "" {
		return a.delegateSession(ctx, home, req, token)
	}
	checkout, err := a.WorktreeSettings().FindCheckout(ctx, req.Repo)
	if err != nil {
		return nil, err
	}
	target, err := boundary.ResolveDir(ctx, checkout)
	if err != nil {
		return nil, fmt.Errorf("no checkout of %s at %s: clone it there or set worktree.checkouts.%s in ~/.agentflow/config.yml", name, checkout, name)
	}
	if boundary.Same(home, target) {
		return nil, fmt.Errorf("%s is this session's own repository; do the work here", target.Label())
	}
	req.Agent = delegate.DefaultAgent(req.Agent, a.Client)
	plan, err := delegate.Build(ctx, home, target, checkout, req, delegate.NativeSessions(), boundary.GitResolver(ctx))
	if err != nil || req.DryRun || plan.Status == delegate.StatusNative {
		return plan, err
	}
	if p, err := a.gate(policy.Local, "delegate", plan, token, false, plan.Commands); p != nil || err != nil {
		return p, err
	}
	res, err := delegate.Apply(ctx, plan)
	a.audit(policy.Local, "delegate", plan, err)
	return res, err
}

// DelegateSession supplies what a delegation over ACP needs from the layers
// above: the ctx with the requester and the safe git runtime
// (gitx.WithSafeEnv), and the SessionDeps (the session Manager's Prepare
// and Start, the settings layers, and the ai.delegate.changed publisher).
// internal/command/ops sets it; while it is nil, --harness fails with
// ErrNoAISessions.
var DelegateSession func(ctx context.Context, a *App) (context.Context, delegate.SessionDeps, error)

// delegateSession is delegate --harness ("Phase 9 delegate over ACP"): the
// checks of delegate.BuildSession, then the gate (class local, action
// delegate.session, on the mandatory list, with Plan.Force for every
// requester), then delegate.ApplySession on the plan made again on the
// confirmed call. The gate refuses a plan that changed since the preview.
func (a *App) delegateSession(ctx context.Context, home boundary.Repo, req delegate.Request, token string) (any, error) {
	if DelegateSession == nil {
		return nil, ErrNoAISessions
	}
	ctx, deps, err := DelegateSession(ctx, a)
	if err != nil {
		return nil, refused(err)
	}
	plan, err := delegate.BuildSession(ctx, home, a.Repo.Dir, req, deps)
	if err != nil {
		return nil, refused(err)
	}
	if req.DryRun {
		return plan, nil
	}
	if p, err := a.gate(policy.Local, "delegate.session", plan, token, true, nil); p != nil || err != nil {
		return p, err
	}
	res, err := delegate.ApplySession(ctx, plan, deps)
	a.audit(policy.Local, "delegate.session", plan, err)
	return res, refused(err)
}
