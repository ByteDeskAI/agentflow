package ops

import (
	"context"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command"
)

// SendFindingsForTest runs ai review --send's step for a person at a
// terminal in a's worktree, through inv.
func SendFindingsForTest(ctx context.Context, a *app.App, env command.CLIEnv, inv command.Invoker, d ai.Draft) error {
	old := reviewSendInvoker
	reviewSendInvoker = func() command.Invoker { return inv }
	defer func() { reviewSendInvoker = old }()
	ctx = aisession.WithRequester(ctx, aisession.Requester{Kind: aisession.RequesterPerson, Surface: aisession.SurfaceTerminal})
	return sendFindings(ctx, command.CLICall[aiReviewIn]{App: a, Env: env}, d)
}
