package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/delegate"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// The aid_ part of agentflow ai discard (ADR "Phase 9 discard"). The
// command layer applies the person rules (a terminal, no agent
// environment, --yes ignored) and asks y/N between the plan and the
// discard; both check the requester again. In the target it touches only
// the delegation's worktree and its delegate/<id> branch.

// DiscardWorktree is one worktree of a discard: its branch, the commands
// that remove them and what removing them loses.
type DiscardWorktree struct {
	Worktree string        `json:"worktree"` // "~/..."
	Branch   string        `json:"branch"`
	Git      gitx.SafePlan `json:"git"`
	Loss     gitx.Loss     `json:"loss"`
}

// DelegationDiscardPlan is what discarding a delegation removes and loses.
// Worktrees is empty when the worktree was never created or is gone.
type DelegationDiscardPlan struct {
	ID        string            `json:"id"`
	Target    string            `json:"target"`
	Worktrees []DiscardWorktree `json:"worktrees"`
}

// DiscardResult is what ai discard did: {id, removed, loss}.
type DiscardResult struct {
	ID      string      `json:"id"`
	Removed []string    `json:"removed"` // the worktrees, "~/..."
	Loss    []gitx.Loss `json:"loss"`
}

// needsPerson refuses ai discard to anyone but a person at a terminal.
func needsPerson(id string) error {
	return &AIRefusal{Refusal: &aisession.Refusal{Code: aisession.AnswerNeedsPerson,
		Message: "Only you, at your own terminal, discard a delegation.",
		Fix:     "Run agentflow ai discard " + id + " in your own terminal."}}
}

func isPersonRequester(ctx context.Context) bool {
	r, ok := aisession.RequesterFrom(ctx)
	return ok && r.Kind == aisession.RequesterPerson
}

// delegationOfHome reads delegation id and checks that this App's
// repository started it; another home's delegation is not_found.
func (a *App) delegationOfHome(ctx context.Context, o aisession.Options, id string) (aisession.DelegationRecord, error) {
	notFound := &AIRefusal{Refusal: &aisession.Refusal{Code: aisession.AnswerNotFound, Message: "No delegation " + id + " of this repository."}}
	rec, err := aisession.ReadDelegation(o.Home, id)
	if errors.Is(err, aisession.ErrNoDelegation) {
		return rec, notFound
	}
	if err != nil {
		return rec, err
	}
	home, err := boundary.ResolveDir(ctx, a.Repo.Dir)
	if err != nil {
		return rec, err
	}
	if !samePath(rec.Origin, home.CommonDir) {
		return rec, notFound
	}
	return rec, nil
}

// recordMatchesSettings refuses a delegation.json that does not name the
// place the person's own settings give it: the branch delegate/<id>, the
// worktree <worktree root>/<target>/delegate/<id> and the checkout listed
// for target. A record changed on disk can then never make ai discard
// remove another worktree, branch or repository (review 6).
func recordMatchesSettings(o aisession.Options, rec aisession.DelegationRecord) error {
	user, _, err := o.Layers()
	if err != nil {
		return err
	}
	acct, _ := config.AccountHome()
	wt, branch, checkout := delegate.DelegationPlace(user, acct, rec.Target, rec.ID)
	if wt == "" || checkout == "" || rec.Branch != branch || filepath.Clean(rec.Worktree) != wt || filepath.Clean(rec.Checkout) != checkout {
		return &gitx.SafeRefusal{Code: gitx.CodeChanged, Message: "Delegation " + rec.ID + "'s record does not match your settings (worktree.root and worktree.checkouts), so agentflow removes nothing. Remove the worktree with your own git if you want it gone."}
	}
	return nil
}

func samePath(a, b string) bool {
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		a = ra
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	return a != "" && filepath.Clean(a) == filepath.Clean(b)
}

// safeGitCtx puts the safe git runtime in ctx, with PATH entries inside
// the served repositories, this repository and dirs dropped.
func (a *App) safeGitCtx(ctx context.Context, o aisession.Options, dirs ...string) (context.Context, error) {
	if _, ok := gitx.SafeEnvFrom(ctx); ok {
		return ctx, nil
	}
	var work []string
	if o.WorkDirs != nil {
		work, _ = o.WorkDirs(ctx)
	}
	work = append(work, a.Repo.Dir)
	work = append(work, dirs...)
	env, err := aisession.SafeGitEnv(ctx, o.Home, work)
	if err != nil {
		return ctx, err
	}
	return gitx.WithSafeEnv(ctx, env), nil
}

// AIDelegationDiscardPlan lists what discarding delegation id removes and
// loses. It refuses anyone but a person (needs_person), a delegation whose
// session still runs or that is still being created (running), and
// removes nothing when the safe listing refuses (git_include and the rest:
// the *gitx.SafeRefusal carries the keys for the manual fix).
func (a *App) AIDelegationDiscardPlan(ctx context.Context, o aisession.Options, id string) (DelegationDiscardPlan, error) {
	if a.inSession(ctx) || !isPersonRequester(ctx) {
		return DelegationDiscardPlan{}, needsPerson(id)
	}
	rec, err := a.delegationOfHome(ctx, o, id)
	if err != nil {
		return DelegationDiscardPlan{}, err
	}
	if err := recordMatchesSettings(o, rec); err != nil {
		return DelegationDiscardPlan{}, err
	}
	if rec.State == aisession.DelegationCreating {
		return DelegationDiscardPlan{}, &AIRefusal{Refusal: &aisession.Refusal{Code: aisession.RefuseRunning,
			Message: "Delegation " + id + " is still being created.", Fix: "Wait for it, then try again."}}
	}
	if rec.Session != "" {
		m, err := aiManager(o)
		if err != nil {
			return DelegationDiscardPlan{}, err
		}
		if s, _, err := m.Get(ctx, rec.Session); err == nil && s.State != aisession.StateEnded {
			return DelegationDiscardPlan{}, &AIRefusal{Refusal: &aisession.Refusal{Code: aisession.RefuseRunning,
				Message: "The session of delegation " + id + " still runs (" + string(rec.Session) + ").",
				Fix:     "Cancel it first with agentflow ai cancel " + string(rec.Session) + "."}}
		}
	}
	p := DelegationDiscardPlan{ID: id, Target: rec.Target, Worktrees: []DiscardWorktree{}}
	if _, err := os.Lstat(rec.Worktree); errors.Is(err, os.ErrNotExist) {
		return p, nil // never created (a failed start), or already removed
	}
	ctx, err = a.safeGitCtx(ctx, o, rec.Checkout)
	if err != nil {
		return p, err
	}
	gp, loss, err := gitx.PlanSafeRemove(ctx, rec.Checkout, rec.Worktree, rec.Branch)
	if err != nil {
		return DelegationDiscardPlan{}, err
	}
	p.Worktrees = append(p.Worktrees, DiscardWorktree{Worktree: tildePath(rec.Worktree), Branch: rec.Branch, Git: gp, Loss: loss})
	return p, nil
}

// AIDelegationDiscard plans again, refuses changed when the removal
// differs from the plan the person saw, removes the worktree and its
// branch with gitx.ApplySafeRemove, then the record, and publishes
// ai.delegate.changed with state discarded to this repository. A failure
// keeps the record and whatever was not removed.
func (a *App) AIDelegationDiscard(ctx context.Context, o aisession.Options, id string, seen DelegationDiscardPlan) (DiscardResult, error) {
	p, err := a.AIDelegationDiscardPlan(ctx, o, id)
	if err != nil {
		return DiscardResult{}, err
	}
	changed := &gitx.SafeRefusal{Code: gitx.CodeChanged, Message: "What ai discard would remove changed since it was shown."}
	if len(p.Worktrees) != len(seen.Worktrees) {
		return DiscardResult{}, changed
	}
	rec, err := a.delegationOfHome(ctx, o, id)
	if err != nil {
		return DiscardResult{}, err
	}
	res := DiscardResult{ID: id, Removed: []string{}, Loss: []gitx.Loss{}}
	for i, w := range p.Worktrees {
		if seen.Worktrees[i].Worktree != w.Worktree || seen.Worktrees[i].Branch != w.Branch {
			return res, changed
		}
		gctx, err := a.safeGitCtx(ctx, o, rec.Checkout)
		if err != nil {
			return res, err
		}
		if err := gitx.ApplySafeRemove(gctx, rec.Checkout, rec.Worktree, rec.Branch, seen.Worktrees[i].Git); err != nil {
			return res, err
		}
		res.Removed = append(res.Removed, w.Worktree)
		res.Loss = append(res.Loss, w.Loss)
	}
	if err := aisession.RemoveDelegation(o.Home, id); err != nil {
		return res, err
	}
	if o.EmitDelegate != nil {
		if b, err := json.Marshal(bus.AIDelegateChanged{Delegation: id, Session: string(rec.Session), State: string(aisession.DelegationDiscarded)}); err == nil {
			_ = o.EmitDelegate(ctx, rec.Origin, bus.Event{Type: bus.TypeAIDelegateChanged, Source: "cli", Time: time.Now().UTC(), Payload: b})
		}
	}
	return res, nil
}
