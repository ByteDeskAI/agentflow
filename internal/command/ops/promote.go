package ops

import (
	"context"
	"errors"
	"flag"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/policy"
)

type promoteIn struct {
	From         string `json:"from,omitempty"`
	To           string `json:"to,omitempty"`
	DryRun       bool   `json:"dry_run,omitempty"`
	ConfirmToken string `json:"confirm_token,omitempty"`
	yes          bool
}

func init() {
	command.Register(command.Spec[promoteIn, any]{
		Name:    "promote",
		CLIPath: []string{"promote"},
		CLI: &command.CLI[promoteIn]{
			Flags: func(fs *flag.FlagSet, in *promoteIn) {
				fs.StringVar(&in.From, "from", "", "integration branch (default: origin's default branch, or develop)")
				fs.StringVar(&in.To, "to", "main", "release branch")
				fs.BoolVar(&in.DryRun, "dry-run", false, "show the PR without opening it")
				fs.BoolVar(&in.yes, "yes", false, "skip the prompt for a developer's own promotion")
				fs.StringVar(&in.ConfirmToken, "confirm-token", "", "confirmation for a developer promotion")
			},
			// The legacy command ignored positional arguments.
			Args:    func(*promoteIn, []string) error { return nil },
			Run:     runPromotion,
			Usage:   "  promote [--from develop] [--to main] [--dry-run] [--yes]\n                                 preview or open a release PR; agent requests require repository opt-in and GitHub approval",
			Section: command.SectionWork,
			Order:   2800,
		},
		Policy: command.Policy{Class: policy.Remote, Action: "promote"},
		// A promotion belongs to the repository, not to the worktree that ran it.
		Events: command.ScopeRepo,
		Token:  func(in *promoteIn) *string { return &in.ConfirmToken },
		DryRun: func(in promoteIn) bool { return in.DryRun },
		Describe: func(in promoteIn) command.Detail {
			return command.Detail{Subject: "promote to " + in.To, Branch: in.To}
		},
		Run: func(ctx context.Context, a *app.App, in promoteIn) (any, error) {
			return a.Promote(ctx, in.From, in.To, in.DryRun, in.ConfirmToken, nil)
		},
	})
}

func runPromotion(ctx context.Context, call command.CLICall[promoteIn], in promoteIn) error {
	if in.DryRun && in.ConfirmToken != "" {
		return errors.New("--confirm-token cannot be used with --dry-run")
	}
	if in.DryRun || app.AgentEnvironment() != "" {
		return call.Env.Print(call.Invoke(ctx, in))
	}
	return call.Env.Confirm(in.yes, func(token string) (any, error) {
		in.ConfirmToken = token
		return call.Invoke(ctx, in)
	})
}
