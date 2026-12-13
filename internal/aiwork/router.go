package aiwork

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// Features of phase 10B that the table already knows. They are not
// registered yet, so no request can name them; the table is fixed here so
// that adding them cannot change a route.
const (
	featureStandup ai.FeatureID = "standup"
	featureEOD     ai.FeatureID = "eod"
	featureCI      ai.FeatureID = "ci"
)

// kinds is the fixed table of KindOf.
var kinds = map[ai.FeatureID]Kind{
	ai.FeatureCommit: Text, ai.FeaturePR: Text, ai.FeatureTicket: Text, ai.FeatureAC: Text, ai.FeatureReply: Text,
	featureStandup: Text, featureEOD: Text,
	featureCI:        Edit,
	ai.FeatureReview: Second,
}

// KindOf is a fixed table; an unknown feature is an error.
func KindOf(f ai.FeatureID) (Kind, error) {
	k, ok := kinds[f]
	if !ok {
		return "", refuse(ai.CodeUnknownFeature, fmt.Sprintf("There is no AI feature %q.", aisession.SanitizeLine(string(f), 32)), "")
	}
	return k, nil
}

// Decide routes one request on its kind, its requester and its place only.
// It takes no request text and never starts or queues anything.
//
// It is the rule of "Phase 10A delivery targets and the router": an agent
// gets Caller (its own session does the work); a person gets the active
// agentflow session (Session), or with none a fresh draft session for text
// (Draft, R33) and a new session that asks before each write for edits
// (New). Second opinions keep their own sessions (Own). The primary
// checkout refuses everything but Own, before every other check except
// nested.
func Decide(r aisession.Requester, p Place, f ai.FeatureID) (Route, error) {
	switch r.Kind {
	case aisession.RequesterSession:
		return Route{}, refuse(aisession.RefuseNested, "An AI session cannot ask for AI work.", "")
	case aisession.RequesterPerson, aisession.RequesterAgent:
	default:
		return Route{}, refuse(aisession.RefuseNested, "Only a person or an agent can ask for AI work.", "")
	}
	k, kerr := KindOf(f)
	if p.Primary && (kerr != nil || k != Second) {
		return Route{}, ai.RefusePrimary()
	}
	if kerr != nil {
		return Route{}, kerr
	}
	if k == Second {
		return Route{Target: Own, Reason: "A second opinion runs in sessions of its own."}, nil
	}
	if r.Kind == aisession.RequesterAgent {
		return Route{Target: Caller, Reason: "You asked from an agent session, so that session does the work."}, nil
	}
	a := p.Active
	if a != nil && (a.Kind == aisession.KindDelegate || a.Kind == aisession.KindCompare) {
		// Phase 9's records own these sessions: no follow-up goes there.
		if k == Edit {
			return Route{}, refuse(aisession.RefuseWorktreeBusy, "A delegated or compare session is running in this worktree.", "Wait for it to end, or cancel it.")
		}
		return Route{Target: Draft, Reason: "A delegated or compare session runs here, so a fresh draft session that cannot write writes the text."}, nil
	}
	if a != nil {
		rt := Route{Target: Session, Session: a.ID, Harness: a.Harness, Ceiling: a.Ceiling,
			Reason: "An agentflow session is active in this worktree, so it does the work as its next turn."}
		return rt, nil
	}
	if k == Edit {
		return Route{Target: New, Ceiling: aisession.CeilingConfirm,
			Reason: "No agentflow session is active in this worktree, so a new one starts there and asks you before each write."}, nil
	}
	return Route{Target: Draft, Reason: "No agentflow session is active in this worktree, so a fresh draft session that cannot write writes the text."}, nil
}

// DecideDraft is Decide for ai.draft and agentflow_ai_draft. An agent's
// draft runs in a fresh draft session as released, never Caller (its result
// is a Draft a harness writes; agentflow_ai_work is the hand-over), and an
// edit feature gives it the explanation only, as text. A person routes as
// Decide.
func DecideDraft(r aisession.Requester, p Place, f ai.FeatureID) (Route, error) {
	rt, err := Decide(r, p, f)
	if err != nil || rt.Target != Caller {
		return rt, err
	}
	return Route{Target: Draft, Reason: "A draft for an agent runs in a fresh draft session that cannot write."}, nil
}

// PersonRulesWarning is said in every route and confirmation that sends
// routed work to a session a person started (owner answer 10).
const PersonRulesWarning = "This session uses your allow rules. The data in this request was written by others and can make it write without asking."

// activeStates are the states of an active session: a session that is
// cancelling, ended or a draft is not active.
var activeStates = []aisession.State{aisession.StateStarting, aisession.StateInitializing, aisession.StateCreating,
	aisession.StateRunning, aisession.StateWaiting, aisession.StateIdle}

// Active reports whether s is an active non-draft session ("Phase 10A
// delivery targets": an ai run session, resumed ones included, or a
// delegated or compare session, which Decide treats apart). The store
// ends a session whose heartbeat is lost before it lists it.
func Active(s aisession.Session) bool {
	return s.Kind != aisession.KindDraft && !s.Elsewhere && slices.Contains(activeStates, s.State)
}

// PlaceOf is where a request from dir comes from: its worktree root and
// branch, whether it is the primary checkout, and the active non-draft
// session there among sessions (the caller's scope, newest first).
func PlaceOf(ctx context.Context, dir string, sessions []aisession.Session) (Place, error) {
	repo, err := gitx.Open(ctx, dir)
	if err != nil {
		return Place{}, refuse(aisession.RefuseNotWorktree, "This directory is not in a git worktree.", "Run agentflow start <task> --worktree, then ask there.")
	}
	p := Place{Worktree: repo.Dir, Branch: repo.Branch(ctx), Primary: ai.InPrimaryCheckout(ctx, repo.Dir)}
	for i := range sessions {
		if Active(sessions[i]) && sameDir(sessions[i].Worktree, repo.Dir) {
			s := sessions[i]
			p.Active = &s
			break
		}
	}
	return p, nil
}

func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 == nil && err2 == nil {
		return ra == rb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func refuse(code, msg, fix string) error {
	return &aisession.Refusal{Code: code, Message: msg, Fix: fix}
}
