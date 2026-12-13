package ops

import (
	"context"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/webui"
)

// The console's Assistant hosts its session in the daemon's process, as ai
// run does in a terminal (hostForeground). This file hands the daemon the
// calls it cannot import: it is a console-only surface with no tool or
// command of its own (docs/design/ui/assistant.md). The chat calls here are
// the Manager's and the daemon sets the requester and the chat itself; no
// input names either.
func init() {
	webui.AssistantBackend.Host = func(ctx context.Context, a *app.App, id aisession.ID, h aisession.HostOptions) (aisession.Session, error) {
		return a.AIHost(ctx, AIOptions(a), id, h)
	}
	webui.AssistantBackend.State = func(ctx context.Context, a *app.App, id aisession.ID) (aisession.Session, error) {
		s, _, err := a.AISession(ctx, AIOptions(a), id)
		return s, err
	}
	webui.AssistantBackend.Items = func(ctx context.Context, a *app.App, id aisession.ID, since int64, max int) ([]aisession.Item, error) {
		return a.AIItems(ctx, AIOptions(a), id, since, max)
	}
	webui.AssistantBackend.Head = func(ctx context.Context, a *app.App, chat string) (aisession.Session, bool, error) {
		return a.AIChatHead(ctx, AIOptions(a), chat)
	}
	webui.AssistantBackend.Close = func(ctx context.Context, a *app.App, chat string) error {
		return a.AIChatClose(ctx, AIOptions(a), chat)
	}
}
