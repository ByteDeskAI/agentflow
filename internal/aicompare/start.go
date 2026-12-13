package aicompare

import (
	"context"
	"errors"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// Start plans again (the confirmed summary must still hold: the command
// layer's token binds it), then, under the compare lock: writes
// compare.json (creating), adds each run's worktree with gitx.ApplySafeAdd
// at Base, and starts every run's session, detached, with one
// Manager.StartGroup: all start or none does. A failed worktree or start
// sets the compare failed, starts nothing more and keeps what it created:
// nothing here removes a worktree.
func Start(ctx context.Context, d Deps, r Request) (Compare, error) {
	ctx, err := d.safeCtx(ctx, r.Dir)
	if err != nil {
		return Compare{}, err
	}
	p, err := d.plan(ctx, r)
	if err != nil {
		return Compare{}, err
	}
	req, _ := aisession.RequesterFrom(ctx)
	c := Compare{ID: p.id, Common: p.common, From: p.top, Branch: p.branch, Base: p.plan.Base, State: StateCreating, StartedBy: req, CreatedAt: d.now()}
	for _, run := range p.runs {
		c.Runs = append(c.Runs, Run{Harness: run.harness, HarnessName: run.name, Worktree: run.add.Path, Branch: run.add.Branch, Files: []string{}})
	}
	var out Compare
	var startErr error
	err = withLock(d.Home, func() error {
		// R7: never reuse, overwrite or reset a compare.
		if exists(d.Home, c.ID) {
			return refuse(aisession.RefuseCompareExists, "This compare ("+string(c.ID)+") already exists.", "See it with agentflow ai compare status "+string(c.ID)+".")
		}
		if err := ensureDir(Dir(d.Home, c.ID)); err != nil {
			return err
		}
		if err := save(d.Home, c); err != nil {
			return err
		}
		d.emit(ctx, c, c.State)
		fail := func(err error) error {
			c.State, c.Code = StateFailed, failCode(err)
			t := d.now()
			c.EndedAt = &t
			if serr := save(d.Home, c); serr != nil {
				return errors.Join(err, serr)
			}
			d.emit(ctx, c, c.State)
			startErr = err
			out = c
			return nil
		}
		g := d.git()
		for _, run := range p.runs {
			if err := g.ApplySafeAdd(ctx, run.add, run.git); err != nil {
				return fail(err)
			}
		}
		reqs := make([]aisession.StartRequest, len(p.runs))
		for i, run := range p.runs {
			reqs[i] = startRequest(c.ID, run.harness, r.Prompt, run.add.Path, p.from)
		}
		ss, err := d.Manager.StartGroup(ctx, reqs)
		if err == nil && len(ss) != len(reqs) {
			err = errors.New("aicompare: the session group started a different number of sessions")
		}
		d.recordSessions(&c, ss)
		if err != nil {
			// A group that failed part way may return sessions it launched:
			// they are recorded above and cancelled here, whatever the
			// session layer did with them, so none runs on unseen.
			d.cancelStarted(ctx, ss)
			return fail(err)
		}
		c.State = StateRunning
		if err := save(d.Home, c); err != nil {
			return err
		}
		d.emit(ctx, c, c.State)
		out = c
		return nil
	})
	if err != nil {
		return Compare{}, err
	}
	return out, startErr
}

// recordSessions sets each run's session from the sessions a group start
// returned, matched by harness: a session of this compare only.
func (d Deps) recordSessions(c *Compare, ss []aisession.Session) {
	for _, s := range ss {
		if s.ID == "" || s.Compare != "" && s.Compare != string(c.ID) {
			continue
		}
		for i := range c.Runs {
			if c.Runs[i].Harness == s.Harness && c.Runs[i].Session == "" {
				c.Runs[i].Session = s.ID
				if s.HarnessName != "" {
					c.Runs[i].HarnessName = aisession.SanitizeLine(s.HarnessName, 64)
				}
				break
			}
		}
	}
}

// cancelStarted cancels every returned session that has not ended.
func (d Deps) cancelStarted(ctx context.Context, ss []aisession.Session) {
	for _, s := range ss {
		if s.ID != "" && s.State != aisession.StateEnded {
			_, _ = d.Manager.Cancel(ctx, s.ID)
		}
	}
}

// failCode is the code a failed start records: the refusal's, else launch.
func failCode(err error) string {
	var ar *aisession.Refusal
	var gr *gitx.SafeRefusal
	switch {
	case errors.As(err, &ar):
		return ar.Code
	case errors.As(err, &gr):
		return gr.Code
	}
	return aisession.CodeLaunch
}
