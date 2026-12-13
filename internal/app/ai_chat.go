package app

import (
	"context"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// The console Assistant's chat (ADR "Assistant keeps its memory"). These are
// console-only: no tool and no command call them. The chat is the one the
// daemon derives from the checkout it serves, never a value from a request.

func (a *App) aiChatManager(o aisession.Options) (aisession.ChatManager, error) {
	m, err := aiManager(o)
	if err != nil {
		return nil, err
	}
	cm, ok := m.(aisession.ChatManager)
	if !ok {
		return nil, ErrNoAISessions
	}
	return cm, nil
}

// AIChatHead returns the newest session of chat in this repository, and
// false when there is none or the chat was closed.
func (a *App) AIChatHead(ctx context.Context, o aisession.Options, chat string) (aisession.Session, bool, error) {
	ctx, err := a.aiScope(ctx)
	if err != nil {
		return aisession.Session{}, false, err
	}
	cm, err := a.aiChatManager(o)
	if err != nil {
		return aisession.Session{}, false, err
	}
	s, ok, err := cm.ChatHead(ctx, chat)
	return s, ok, refused(err)
}

// AIChatClose closes chat: the next message starts a chat with no memory.
func (a *App) AIChatClose(ctx context.Context, o aisession.Options, chat string) error {
	ctx, err := a.aiScope(ctx)
	if err != nil {
		return err
	}
	cm, err := a.aiChatManager(o)
	if err != nil {
		return err
	}
	return refused(cm.ChatClose(ctx, chat))
}

// AIItems returns the transcript items of session id after since, at most
// max, with the scope rule of AISession.
func (a *App) AIItems(ctx context.Context, o aisession.Options, id aisession.ID, since int64, max int) ([]aisession.Item, error) {
	ctx, err := a.aiScope(ctx)
	if err != nil {
		return nil, err
	}
	m, err := aiManager(o)
	if err != nil {
		return nil, err
	}
	items, _, err := m.Items(ctx, id, since, max)
	return items, refused(err)
}
