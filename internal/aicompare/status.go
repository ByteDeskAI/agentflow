package aicompare

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// load reads a compare of the caller's repository (aisession.WithScope on
// ctx). One of another repository is not found.
func (d Deps) load(ctx context.Context, id ID) (Compare, error) {
	notFound := refuse(CodeNotFound, "No compare "+string(id)+" in this repository.", "List them with agentflow ai compare status.")
	if !ValidID(string(id)) {
		return Compare{}, notFound
	}
	c, err := Load(d.Home, id)
	if errors.Is(err, ErrNotFound) || err == nil && !inScope(ctx, c) {
		return Compare{}, notFound
	}
	if err != nil {
		return Compare{}, err
	}
	if err := d.checkRoot(c); err != nil {
		return Compare{}, err
	}
	return d.settle(c), nil
}

// checkRoot refuses outside_worktree_root when a run's worktree is not the
// path a compare of this repository gets under the person's worktree.root
// as it is now: <root>/<repository>/compare/<id>/<harness>-<id> (phase 11
// P9.12). compare.json is in a folder a same-user process can write, and
// discard removes, and tests run in, what it names.
func (d Deps) checkRoot(c Compare) error {
	user, _, err := d.layers()
	if err != nil {
		return err
	}
	root, err := worktreeRoot(d, user)
	if err != nil {
		return err
	}
	repo := filepath.Base(filepath.Dir(c.Common))
	for _, r := range c.Runs {
		if r.Worktree != filepath.Join(root, repo, "compare", string(c.ID), runDir(c.ID, r.Harness)) {
			return refuse(CodeOutsideRoot, "Compare "+string(c.ID)+" names a worktree outside your worktree.root ("+tildePath(root)+"), so agentflow does not act on it.",
				"If you changed worktree.root, set it back to discard the compare, or remove its worktrees yourself with git worktree remove.")
		}
	}
	return nil
}

// settle ends a compare left testing by a crash: testing with no process
// holding its testing lock, and the testing process the record names gone
// or past its time limit, is ended again, so its tests can run and it can
// be discarded. A removed or replaced testing.lock alone does not end it
// (phase 11 P9.10).
func (d Deps) settle(c Compare) Compare {
	if c.State != StateTesting || d.stillTesting(c) {
		return c
	}
	fresh, err := update(d.Home, c.ID, func(x *Compare) error {
		if x.State == StateTesting && !d.stillTesting(*x) {
			x.State, x.TestingPID, x.TestingUntil = StateEnded, 0, nil
		}
		return nil
	})
	if err != nil {
		return c
	}
	return fresh
}

// stillTesting reports whether a process may still run c's tests: one
// holds its testing lock, or the process the record names is alive and
// within the tests' time limit. compare.json is in a folder a run's harness
// can write, so the limit counts only up to what RunTests could have set
// from now (testingSpan), and PIDs 0 and 1 (the kernel's and init's, alive
// for ever) never count.
func (d Deps) stillTesting(c Compare) bool {
	if testingHeld(d.Home, c.ID) {
		return true
	}
	if c.TestingPID <= 1 || c.TestingUntil == nil {
		return false
	}
	now := d.now()
	return now.Before(*c.TestingUntil) && !c.TestingUntil.After(now.Add(d.testingSpan(c))) && processAlive(c.TestingPID)
}

// testingSpan is the longest a compare's tests run: every run's time limit
// (the person's test_timeout as it is now, or the default), plus a minute
// each for the kills and the record writes. RunTests sets testing_until
// from it.
func (d Deps) testingSpan(c Compare) time.Duration {
	timeout := DefaultTestTimeout
	if u, account, err := d.layers(); err == nil {
		if _, t, err := testSettings(u, account); err == nil && t > 0 {
			timeout = t
		}
	}
	return time.Duration(len(c.Runs)) * (timeout + time.Minute)
}

// sessionsOf returns the sessions of compare c: each run's recorded
// session whose record names c, and every session the manager lists for
// c, which includes runs a failed group start launched but never recorded.
func (d Deps) sessionsOf(ctx context.Context, c Compare) ([]aisession.Session, error) {
	if d.Manager == nil {
		return nil, nil
	}
	seen := map[aisession.ID]bool{}
	var out []aisession.Session
	for _, r := range c.Runs {
		if r.Session == "" {
			continue
		}
		if s, _, err := d.Manager.Get(ctx, r.Session); err == nil && s.Compare == string(c.ID) && !seen[s.ID] {
			seen[s.ID] = true
			out = append(out, s)
		}
	}
	all, err := d.Manager.List(ctx)
	if err != nil {
		return out, err
	}
	for _, s := range all {
		if s.Compare == string(c.ID) && !seen[s.ID] {
			seen[s.ID] = true
			out = append(out, s)
		}
	}
	return out, nil
}

// View is one compare as status shows it: the record, each run's diff and
// test output tail (sanitized, capped for display) and the tests line.
type View struct {
	Compare
	Tests string    `json:"tests"` // done, testing, not_run: needs_person, not_run: no_test_command
	Shown []RunView `json:"shown"`
}

// RunView is one run's shown text.
type RunView struct {
	Harness    string `json:"harness"`
	Diff       string `json:"diff"`                  // at most MaxDiffShown
	DiffCut    bool   `json:"diff_cut,omitempty"`    // the shown diff is shorter than the stored one
	TestOutput string `json:"test_output,omitempty"` // the tail, at most MaxTestShown
}

// Status lists the caller's repository's compares, newest first. Each run
// whose session ended without the host finishing it (host_lost) is
// finished here first.
func Status(ctx context.Context, d Deps) ([]Compare, error) {
	scope, ok := aisession.ScopeFrom(ctx)
	if !ok {
		return nil, refuse(aisession.RefuseNotWorktree, "Compares are listed per repository, and this directory is not in one.", "")
	}
	list, err := Listed(d, scope)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].State != StateInvalid {
			list[i] = d.settle(d.reconcile(ctx, list[i]))
		}
	}
	return list, nil
}

// Listed is the read-only part of Status: the compares of the repository
// whose common git directory is common, newest first, with every record
// that is refused or names a worktree outside the person's worktree.root
// listed as invalid. It writes nothing; the console's AI projection reads
// compares through it.
func Listed(d Deps, common string) ([]Compare, error) {
	list, err := List(d.Home, common)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].State == StateInvalid {
			continue
		}
		if err := d.checkRoot(list[i]); err != nil {
			code := CodeOutsideRoot
			var ref *aisession.Refusal
			if errors.As(err, &ref) {
				code = ref.Code
			}
			list[i] = Invalid(list[i].ID, code)
		}
	}
	return list, nil
}

// Show returns one compare with its runs' diffs and test output.
func Show(ctx context.Context, d Deps, id ID) (View, error) {
	c, err := d.load(ctx, id)
	if err != nil {
		return View{}, err
	}
	c = d.reconcile(ctx, c)
	v := View{Compare: c, Tests: d.testsLine(c), Shown: []RunView{}}
	for _, r := range c.Runs {
		rv := RunView{Harness: r.Harness, Diff: readRunFile(d.Home, id, r.Harness, "diff", MaxDiffShown, false)}
		rv.DiffCut = r.Cut || r.DiffBytes > len(rv.Diff)
		if r.Test != nil {
			rv.TestOutput = readRunFile(d.Home, id, r.Harness, "test", MaxTestShown, true)
		}
		v.Shown = append(v.Shown, rv)
	}
	return v, nil
}

// testsLine says where the tests stand.
func (d Deps) testsLine(c Compare) string {
	switch c.State {
	case StateTesting:
		return string(StateTesting)
	case StateDone:
		return string(StateDone)
	}
	if u, account, err := d.layers(); err == nil {
		if words, _, err := testSettings(u, account); err == nil && len(words) == 0 {
			return TestsNoTestCommand
		}
	}
	return TestsNeedsPerson
}

// reconcile finishes runs whose session ended but whose host never
// finished them (host_lost, a crashed host).
func (d Deps) reconcile(ctx context.Context, c Compare) Compare {
	if d.Manager == nil || c.State != StateRunning && c.State != StateCancelled {
		return c
	}
	changed := false
	for _, r := range c.Runs {
		if r.Session == "" || r.Code != "" {
			continue
		}
		s, _, err := d.Manager.Get(ctx, r.Session)
		if err != nil || s.State != aisession.StateEnded || s.Compare != string(c.ID) {
			continue
		}
		Finish(ctx, d, s)
		changed = true
	}
	if !changed {
		return c
	}
	if fresh, err := Load(d.Home, c.ID); err == nil {
		return fresh
	}
	return c
}

// Wait polls the compare until no run is running, or ctx ends.
func Wait(ctx context.Context, d Deps, id ID, every time.Duration) (Compare, error) {
	if every <= 0 {
		every = time.Second
	}
	for {
		c, err := d.load(ctx, id)
		if err != nil {
			return Compare{}, err
		}
		c = d.reconcile(ctx, c)
		if c.State != StateCreating && c.State != StateRunning {
			return c, nil
		}
		select {
		case <-ctx.Done():
			return c, ctx.Err()
		case <-time.After(every):
		}
	}
}

// Cancel cancels every running run of a compare and sets it cancelled. The
// session layer's cancel rules apply to each run. Kept worktrees stay.
func Cancel(ctx context.Context, d Deps, id ID) (Compare, error) {
	req, _ := aisession.RequesterFrom(ctx)
	if req.Kind == aisession.RequesterSession {
		return Compare{}, refuse(aisession.RefuseNested, "An AI session cannot cancel a compare.", "")
	}
	c, err := d.load(ctx, id)
	if err != nil {
		return Compare{}, err
	}
	if d.Manager == nil {
		return Compare{}, errors.New("aicompare: no session manager")
	}
	ss, err := d.sessionsOf(ctx, c)
	errs := []error{err}
	for _, s := range ss {
		if s.State == aisession.StateEnded {
			continue
		}
		if _, err := d.Manager.Cancel(ctx, s.ID); err != nil {
			var ref *aisession.Refusal
			if !errors.As(err, &ref) || ref.Code != aisession.AnswerEnded {
				errs = append(errs, err)
			}
		}
	}
	c, err = update(d.Home, id, func(c *Compare) error {
		switch c.State {
		case StateCreating, StateRunning:
			c.State = StateCancelled
		}
		return nil
	})
	if err != nil {
		return Compare{}, err
	}
	d.emit(ctx, c, c.State)
	return c, errors.Join(errs...)
}
