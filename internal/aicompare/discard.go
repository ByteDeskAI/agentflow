package aicompare

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// The aic_ part of agentflow ai discard (ADR "Phase 9 discard"). The
// command layer applies the person rules (a terminal, no agent environment,
// --yes ignored) and asks y/N between PlanDiscard and Discard; Discard
// checks the requester again.

// DiscardPlan is what discarding a compare removes and loses.
type DiscardPlan struct {
	ID        ID                `json:"id"`
	Worktrees []DiscardWorktree `json:"worktrees"`
}

// DiscardWorktree is one worktree, its branch, the commands that remove
// them and what removing them loses.
type DiscardWorktree struct {
	Harness  string        `json:"harness"`
	Worktree string        `json:"worktree"` // "~/..."
	Branch   string        `json:"branch"`
	Git      gitx.SafePlan `json:"git"`
	Loss     gitx.Loss     `json:"loss"`
	path     string
}

// DiscardResult is what Discard did.
type DiscardResult struct {
	ID      ID          `json:"id"`
	Removed []string    `json:"removed"` // the worktrees, "~/..."
	Loss    []gitx.Loss `json:"loss"`
}

// PlanDiscard lists each worktree with its loss. It refuses while a run's
// session runs (running) or tests run, and removes nothing when SafeGit's
// listing refuses (git_include and the rest: the *gitx.SafeRefusal carries
// the keys for the manual fix).
func PlanDiscard(ctx context.Context, d Deps, id ID) (DiscardPlan, error) {
	if !mayRunTests(ctx) {
		return DiscardPlan{}, refuse(CodeNeedsPerson, "Only you, at your own terminal, discard a compare.", "Run agentflow ai discard "+string(id)+" in your own terminal.")
	}
	c, err := d.load(ctx, id)
	if err != nil {
		return DiscardPlan{}, err
	}
	c = d.reconcile(ctx, c)
	if c.State == StateCreating || c.State == StateTesting {
		return DiscardPlan{}, refuse(aisession.RefuseRunning, "Compare "+string(id)+" is "+string(c.State)+".", "Wait for it, or cancel it with agentflow ai cancel "+string(id)+".")
	}
	ss, err := d.sessionsOf(ctx, c)
	if err != nil {
		return DiscardPlan{}, err
	}
	for _, s := range ss {
		if s.State != aisession.StateEnded {
			return DiscardPlan{}, refuse(aisession.RefuseRunning, "A session of compare "+string(id)+" still runs ("+string(s.ID)+").",
				"Cancel it first with agentflow ai cancel "+string(id)+".")
		}
	}
	if ctx, err = d.safeCtx(ctx, c.From); err != nil {
		return DiscardPlan{}, err
	}
	checkout := filepath.Dir(c.Common)
	p := DiscardPlan{ID: id, Worktrees: []DiscardWorktree{}}
	for _, r := range c.Runs {
		if _, err := os.Lstat(r.Worktree); errors.Is(err, os.ErrNotExist) {
			continue // never created (a failed start), or already removed
		}
		gp, loss, err := d.git().PlanSafeRemove(ctx, checkout, r.Worktree, r.Branch)
		if err != nil {
			return DiscardPlan{}, err
		}
		p.Worktrees = append(p.Worktrees, DiscardWorktree{Harness: r.Harness, Worktree: tildePath(r.Worktree), Branch: r.Branch, Git: gp, Loss: loss, path: r.Worktree})
	}
	return p, nil
}

// Discard plans again, refuses changed when a worktree's removal differs
// from the plan the person saw, removes each worktree and its branch with
// gitx.ApplySafeRemove, then the record, and publishes ai.compare.changed
// with state discarded. A failure stops it, keeping the record and every
// worktree not yet removed.
func Discard(ctx context.Context, d Deps, id ID, seen DiscardPlan) (DiscardResult, error) {
	p, err := PlanDiscard(ctx, d, id)
	if err != nil {
		return DiscardResult{}, err
	}
	if len(p.Worktrees) != len(seen.Worktrees) {
		return DiscardResult{}, &gitx.SafeRefusal{Code: gitx.CodeChanged, Message: "What ai discard would remove changed since it was shown."}
	}
	c, err := d.load(ctx, id)
	if err != nil {
		return DiscardResult{}, err
	}
	if ctx, err = d.safeCtx(ctx, c.From); err != nil {
		return DiscardResult{}, err
	}
	// The testing lock is held while worktrees go, so no ai compare test
	// starts in one meanwhile.
	release, ok, err := holdTesting(d.Home, id)
	if err != nil {
		return DiscardResult{}, err
	}
	if !ok {
		return DiscardResult{}, refuse(aisession.RefuseRunning, "The tests of compare "+string(id)+" are running.", "Wait for them, then discard again.")
	}
	released := false
	defer func() {
		if !released {
			release()
		}
	}()
	checkout := filepath.Dir(c.Common)
	res := DiscardResult{ID: id, Removed: []string{}, Loss: []gitx.Loss{}}
	for i, w := range p.Worktrees {
		if seen.Worktrees[i].Worktree != w.Worktree || seen.Worktrees[i].Branch != w.Branch {
			return res, &gitx.SafeRefusal{Code: gitx.CodeChanged, Message: "What ai discard would remove changed since it was shown."}
		}
		if err := d.git().ApplySafeRemove(ctx, checkout, w.path, w.Branch, seen.Worktrees[i].Git); err != nil {
			return res, err
		}
		res.Removed = append(res.Removed, w.Worktree)
		res.Loss = append(res.Loss, w.Loss)
	}
	// Windows cannot remove the folder while the lock file is open.
	release()
	released = true
	err = withLock(d.Home, func() error { return os.RemoveAll(Dir(d.Home, id)) })
	if err != nil {
		return res, err
	}
	c.Code = ""
	d.emitFrom(ctx, c, StateDiscarded, c.From)
	return res, nil
}
