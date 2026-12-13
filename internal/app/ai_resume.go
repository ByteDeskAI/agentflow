package app

import (
	"context"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// ai resume (ADR "Phase 10A resume"): continue an ended ai run session of
// this worktree with a new prompt. The rules (owner decision 6, R17 to
// R20) are the Manager's; like ai run, no input names a directory, a
// harness, a ceiling or a requester.

// AIResumeRequest is one ai resume. The session runs in this App's
// worktree, which must be the old session's.
type AIResumeRequest struct {
	Session aisession.ID
	Prompt  string
	Detach  bool
}

func (a *App) resumeRequest(r AIResumeRequest) aisession.StartRequest {
	return aisession.StartRequest{Prompt: r.Prompt, Dir: a.Repo.Dir, Detach: r.Detach, Resume: &aisession.ResumeStart{From: r.Session}}
}

// AIResumePlan runs every ai resume check and returns the confirmation
// summary: the ai run summary with the session it continues.
func (a *App) AIResumePlan(ctx context.Context, o aisession.Options, r AIResumeRequest) (aisession.Plan, error) {
	if a.inSession(ctx) {
		return aisession.Plan{}, nested()
	}
	ctx, err := a.aiScope(ctx)
	if err != nil {
		return aisession.Plan{}, err
	}
	m, err := aiManager(o)
	if err != nil {
		return aisession.Plan{}, err
	}
	p, err := m.Prepare(ctx, a.resumeRequest(r))
	return p, refused(err)
}

// AIResume starts the resumed session, as AIRun starts one.
func (a *App) AIResume(ctx context.Context, o aisession.Options, r AIResumeRequest) (AIRunResult, error) {
	if a.inSession(ctx) {
		return AIRunResult{}, nested()
	}
	ctx, err := a.aiScope(ctx)
	if err != nil {
		return AIRunResult{}, err
	}
	m, err := aiManager(o)
	if err != nil {
		return AIRunResult{}, err
	}
	s, err := m.Start(ctx, a.resumeRequest(r))
	if err != nil {
		return AIRunResult{}, refused(err)
	}
	detached := s.Host.Mode != aisession.HostForeground
	return AIRunResult{Session: s.ID, State: s.State, Harness: s.Harness, Worktree: tildePath(s.Worktree), Detached: detached,
		Next: "agentflow ai status " + string(s.ID) + " --follow"}, nil
}
