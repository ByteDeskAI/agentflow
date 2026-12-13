package ops

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/bus/store"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/delegate"
	"github.com/Helms-AI/agentflow/internal/gitx"
	"github.com/Helms-AI/agentflow/internal/notifysock"
	"github.com/Helms-AI/agentflow/internal/policy"
	"github.com/Helms-AI/agentflow/internal/webui"
)

type delegateIn struct {
	Repo         string `json:"repo" jsonschema:"repository the work belongs to: NAME or OWNER/NAME"`
	Task         string `json:"task" jsonschema:"the work, in words the receiving session can act on"`
	Harness      string `json:"harness,omitempty" jsonschema:"delegate over ACP: start a session of this harness ID in a new worktree of the repository; it must be listed in worktree.checkouts"`
	Agent        string `json:"agent,omitempty" jsonschema:"client for a new tmux session: claude or codex (default: this client); not with harness"`
	Start        bool   `json:"start,omitempty" jsonschema:"start a new tmux session even when one is running there"`
	DryRun       bool   `json:"dry_run,omitempty" jsonschema:"show what would be sent or started"`
	ConfirmToken string `json:"confirm_token,omitempty" jsonschema:"token from a needs_confirmation response, after the user agreed"`
}

// delegate's CLI stays in internal/cli for now: by default it prints the plan
// as text after the confirmation, and the CLI environment's confirmation flow
// prints the final result as JSON itself.
func init() {
	app.DelegateSession = delegateSessionDeps
	command.Register(command.Spec[delegateIn, any]{
		Name:    "delegate",
		CLIPath: []string{"delegate"},
		MCP: &command.MCP{Tool: "agentflow_delegate", Description: "Hand a task to an agent session in another repository. A session never changes another repository itself. " +
			"Sends the task to a running tmux session there, returns status native when your client should message or start a session itself, " +
			"or starts a new tmux session in that repository's checkout. With harness it starts an AI session over ACP in a new worktree of that repository " +
			"(always asks; the worktree stays until the person runs agentflow ai discard).",
			Annotations: command.LocalWrite},
		// The ACP path gates delegate.session inside app.Delegate.
		Policy: command.Policy{Class: policy.Local, Action: "delegate"},
		Token:  func(in *delegateIn) *string { return &in.ConfirmToken },
		DryRun: func(in delegateIn) bool { return in.DryRun },
		// The task text is a message body: only the repository goes on the timeline.
		Describe: func(in delegateIn) command.Detail {
			return command.Detail{Subject: "delegate to " + delegate.RepoName(in.Repo)}
		},
		Run: func(ctx context.Context, a *app.App, in delegateIn) (any, error) {
			return a.Delegate(ctx, delegate.Request{Repo: in.Repo, Task: in.Task, Agent: in.Agent, Start: in.Start, DryRun: in.DryRun, Harness: in.Harness}, in.ConfirmToken)
		},
	})
}

// delegateSessionDeps is app.DelegateSession: the production session
// Manager and its Options, the requester (an agent unless the surface set
// one), and the safe git runtime. The PATH filter drops every entry inside
// the served repositories, the home and every listed checkout, so a git
// planted in a target is never the one that runs.
func delegateSessionDeps(ctx context.Context, a *app.App) (context.Context, delegate.SessionDeps, error) {
	if app.NewAIManager == nil {
		return ctx, delegate.SessionDeps{}, app.ErrNoAISessions
	}
	ctx = aiRequester(ctx, a)
	o := AIOptions(a)
	user, account, err := o.Layers()
	if err != nil {
		return ctx, delegate.SessionDeps{}, err
	}
	acct, err := config.AccountHome()
	if err != nil {
		return ctx, delegate.SessionDeps{}, errors.New("delegate: the account's home folder cannot be found")
	}
	var dirs []string
	if o.WorkDirs != nil {
		dirs, _ = o.WorkDirs(ctx)
	}
	if a.Repo != nil {
		dirs = append(dirs, a.Repo.Dir)
	}
	for _, u := range []*config.User{user, account} {
		if u == nil {
			continue
		}
		for _, p := range u.Worktree.Checkouts {
			dirs = append(dirs, p)
		}
	}
	env, err := aisession.SafeGitEnv(ctx, o.Home, dirs)
	if err != nil {
		return ctx, delegate.SessionDeps{}, err
	}
	ctx = gitx.WithSafeEnv(ctx, env)
	m := app.NewAIManager(o)
	deps := delegate.SessionDeps{
		Home: o.Home, User: user, Account: account, AccountHome: acct,
		Prepare: m.Prepare, Start: m.Start,
		Notify: func(ctx context.Context, rec aisession.DelegationRecord) {
			if o.EmitDelegate == nil {
				return
			}
			b, err := json.Marshal(bus.AIDelegateChanged{Delegation: rec.ID, Session: string(rec.Session), State: rec.State, Code: rec.Code})
			if err == nil {
				_ = o.EmitDelegate(ctx, rec.Origin, bus.Event{Type: bus.TypeAIDelegateChanged, Source: "cli", Time: time.Now().UTC(), Payload: b})
			}
		},
	}
	return ctx, deps, nil
}

// emitDelegate is aisession.Options.EmitDelegate: it hands e to the event
// store of the repository whose common git directory is origin, by the
// single-writer rule (notifysock.Deliver). A repository without a store
// gets nothing: only the daemon creates one.
func emitDelegate(ctx context.Context, origin string, e bus.Event) error {
	if origin == "" || !store.Exists(origin) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 500*time.Millisecond)
	defer cancel()
	s, err := store.Open(ctx, origin, store.RoleAppender)
	if err != nil {
		return err
	}
	defer s.Close()
	e.Repo = s.Repo()
	e.Worktree = ""
	send := &lazySender{}
	defer send.close()
	if notifysock.Deliver(ctx, e, s, send, nil) == notifysock.Dropped {
		return errors.New("event dropped")
	}
	return nil
}

// lazySender dials the console daemon on the first Send only.
type lazySender struct{ c *notifysock.Client }

func (l *lazySender) Send(ctx context.Context, e bus.Event) error {
	if l.c == nil {
		c, err := notifysock.Dial(ctx, webui.NotifyEndpoint)
		if err != nil {
			return err
		}
		l.c = c
	}
	return l.c.Send(ctx, e)
}

func (l *lazySender) close() {
	if l.c != nil {
		_ = l.c.Close()
	}
}

// CLIRequester is the command line's requester for delegate --harness: a
// person only with a terminal on standard input and no AI agent or session
// in the environment.
func CLIRequester(ctx context.Context) context.Context { return cliAIRequester(ctx) }
