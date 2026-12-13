package aisession_test

import (
	"context"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
)

func consolePerson(ctx context.Context) context.Context {
	return aisession.WithRequester(ctx, aisession.Requester{Kind: aisession.RequesterPerson, Surface: aisession.SurfaceConsole, Client: "console"})
}

// The console's Assistant may run in the primary checkout, on any branch
// (ADR "Assistant in the primary checkout"); nothing else may. The plan has
// the confirm ceiling and no agentflow tools, and it names the branch.
func TestPrimaryCheckoutOnlyForTheConsoleAssistant(t *testing.T) {
	r := newRig(t, aisessiontest.Script{}, aisessiontest.Settings{AgentStart: true})
	gitOut(t, r.primary, "checkout", "-q", "-b", "develop")
	req := aisession.StartRequest{Harness: "demo", Prompt: "hi", Dir: r.primary}

	p, err := r.m.Prepare(consolePerson(context.Background()), req)
	if err != nil {
		t.Fatalf("the console's Assistant in the primary checkout: %v", err)
	}
	if !p.Primary || p.Branch != "develop" || p.Ceiling != aisession.CeilingConfirm || p.MCP || p.MCPSkipped != aisession.KindPrimary {
		t.Errorf("plan: primary %v branch %q ceiling %q mcp %v skipped %q", p.Primary, p.Branch, p.Ceiling, p.MCP, p.MCPSkipped)
	}
	// A detached HEAD is fine too: the plan has no branch.
	gitOut(t, r.primary, "checkout", "-q", "--detach")
	if p, err = r.m.Prepare(consolePerson(context.Background()), req); err != nil || p.Branch != "" || !p.Primary {
		t.Errorf("detached HEAD: %+v %v", p, err)
	}

	// Everything else is still refused primary_checkout.
	for name, ctx := range map[string]context.Context{
		"a person's terminal": person(context.Background()),
		"an agent":            agentCtx(context.Background()),
		"no requester":        context.Background(),
	} {
		if _, err := r.m.Prepare(ctx, req); refusal(t, err) != aisession.RefusePrimaryCheckout {
			t.Errorf("%s: plan: %v", name, err)
		}
		if _, err := r.m.Start(ctx, req); refusal(t, err) != aisession.RefusePrimaryCheckout {
			t.Errorf("%s: start: %v", name, err)
		}
	}
	// Routed work from the console is refused as well.
	work := req
	work.Prompt = ""
	work.Work = &aisession.WorkStart{Feature: "ci", Prompt: "x", Record: "{}", Targets: []byte("{}")}
	if _, err := r.m.Prepare(consolePerson(context.Background()), work); refusal(t, err) != aisession.RefusePrimaryCheckout {
		t.Errorf("routed work from the console: %v", err)
	}
	// A linked worktree is unchanged: no primary flag, no ceiling.
	wt := req
	wt.Dir = r.wt
	if p, err = r.m.Prepare(consolePerson(context.Background()), wt); err != nil || p.Primary || p.Ceiling != "" {
		t.Errorf("linked worktree: %+v %v", p, err)
	}
}
