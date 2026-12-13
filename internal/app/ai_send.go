package app

import (
	"context"
	"errors"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// ai send (ADR "Phase 10A follow-up turns", "Phase 10A commands and
// tools"): queue a follow-up turn on an active ai run session of this
// repository. The rules (R30, the limits) are the Manager's.

// AISendResult is what ai send returns once the turn is queued.
type AISendResult struct {
	Session aisession.ID `json:"session"`
	Turn    int          `json:"turn"`
	State   string       `json:"state"` // queued
	// Next is the command to follow the session.
	Next string `json:"next"`
}

// AISendPlan is the confirmation summary of ai send, bound into the
// approval: which session gets the prompt, its harness and worktree, the
// ceiling the turn runs under, and the exact prompt that runs. The
// session's state and turn count are not in it (F4): they change between
// turns, and an approval must not fail for that. A raised ceiling changes
// it, so an approval given before the raise no longer applies.
type AISendPlan struct {
	Session  aisession.ID `json:"session"`
	Harness  string       `json:"harness"`
	Worktree string       `json:"worktree"`
	Ceiling  string       `json:"ceiling,omitempty"`
	// Asks says how the session's writes and commands are decided: "your
	// allow rules" for a session a person started, "every write asks" for
	// one at the confirm ceiling.
	Asks   string `json:"asks"`
	Prompt string `json:"prompt"` // sanitized: the bytes the session gets (M1)
	// Untrusted is set when the prompt carries data written by others
	// (ai review --send's findings), never from a tool input.
	Untrusted bool `json:"untrusted,omitempty"`
}

func sendRefusal(code, msg, fix string) error {
	return &AIRefusal{Refusal: &aisession.Refusal{Code: code, Message: msg, Fix: fix}}
}

// sendCheck refuses a session caller and the console, which has no free
// prompts.
//
// One exception, for the console's Assistant (ADR "Assistant keeps its
// memory"): a person at the console, with ctx marked by
// aisession.WithAssistant, may send a turn to the session of that chat, and
// to no other session.
func (a *App) sendCheck(ctx context.Context, o aisession.Options, id aisession.ID) error {
	if a.inSession(ctx) {
		return sendRefusal(aisession.RefuseNested, "an AI session cannot send a turn to a session", "")
	}
	if r, ok := aisession.RequesterFrom(ctx); ok && r.Surface == aisession.SurfaceConsole {
		if chat := aisession.AssistantFrom(ctx); chat != "" && r.Kind == aisession.RequesterPerson {
			if s, _, err := a.AISession(ctx, o, id); err == nil && s.Chat == chat && !s.ChatClosed {
				return nil
			}
		}
		return sendRefusal(aisession.RefuseNested, "the console sends no free prompts", "Run agentflow ai send in a terminal.")
	}
	return nil
}

// AISendPrepare runs every ai send check and returns the summary. Nothing
// is written.
func (a *App) AISendPrepare(ctx context.Context, o aisession.Options, id aisession.ID, prompt string) (AISendPlan, error) {
	if err := a.sendCheck(ctx, o, id); err != nil {
		return AISendPlan{}, err
	}
	s, _, err := a.AISession(ctx, o, id)
	if err != nil {
		return AISendPlan{}, notFound(err)
	}
	req, _ := aisession.RequesterFrom(ctx)
	if req.Kind == "" {
		req.Kind = aisession.RequesterAgent
	}
	// The Manager queues exactly this sanitized text (M1).
	prompt = aisession.Sanitize(prompt, aisession.MaxPrompt)
	if err := aisession.CheckFollowUp(s, req, aisession.FollowUp{}, len(prompt), maxTurns(o)); err != nil {
		return AISendPlan{}, refused(err)
	}
	ceiling, asks := s.Ceiling, "your allow rules, then a question for anything they do not allow"
	// An agent's session never allows (R1), and a turn from someone other
	// than the starter raises the ceiling (R28).
	if ceiling == aisession.CeilingConfirm || s.StartedBy.Kind != aisession.RequesterPerson || req.Kind != s.StartedBy.Kind {
		ceiling, asks = aisession.CeilingConfirm, "every write and command asks you"
	}
	return AISendPlan{Session: s.ID, Harness: s.Harness, Worktree: tildePath(s.Worktree), Ceiling: ceiling, Asks: asks, Prompt: prompt}, nil
}

// AISend queues the turn. untrusted marks a prompt that carries data
// written by others, in the turn's record and events; only agentflow's own
// callers set it (ai review --send), never a tool input.
func (a *App) AISend(ctx context.Context, o aisession.Options, id aisession.ID, prompt string, untrusted bool) (AISendResult, error) {
	if err := a.sendCheck(ctx, o, id); err != nil {
		return AISendResult{}, err
	}
	ctx, err := a.aiScope(ctx)
	if err != nil {
		return AISendResult{}, err
	}
	m, err := aiManager(o)
	if err != nil {
		return AISendResult{}, err
	}
	f, err := m.FollowUp(ctx, id, prompt, aisession.FollowUp{Untrusted: untrusted})
	if err != nil {
		return AISendResult{}, refused(err)
	}
	return AISendResult{Session: id, Turn: f.Turn, State: "queued", Next: "agentflow ai status " + string(id) + " --follow"}, nil
}

// notFound shows a missing session as the not_found refusal.
func notFound(err error) error {
	if !errors.Is(err, aisession.ErrNoSession) {
		return err
	}
	return sendRefusal(aisession.AnswerNotFound, "there is no such session", "List the sessions with agentflow ai status.")
}

// maxTurns is the effective ai.sessions.max_turns: the lower of the
// session home's and the account layer's. The Manager checks it again
// when it queues.
func maxTurns(o aisession.Options) int {
	user, account, err := o.Layers()
	if err != nil || user == nil {
		return aisession.DefaultMaxTurns
	}
	n := user.AI.Sessions.EffectiveMaxTurns()
	if account != nil {
		n = min(n, account.AI.Sessions.EffectiveMaxTurns())
	}
	return n
}
