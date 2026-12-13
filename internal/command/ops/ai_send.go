package ops

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// ai send (ADR "Phase 10A follow-up turns", "Phase 10A commands and
// tools"), with the tool agentflow_ai_send: queue a follow-up turn on an
// active ai run session of this repository. Like ai run, no input names a
// directory, a requester or a ceiling. A person may send to any session in
// scope; an agent only to one an agent started, always after
// needs_confirmation (R30); a session never.

type aiSendIn struct {
	Session      string `json:"session" jsonschema:"the session ID (ais_...), from agentflow_ai_status"`
	Prompt       string `json:"prompt" jsonschema:"the follow-up prompt, at most 4 KiB"`
	ConfirmToken string `json:"confirm_token,omitempty" jsonschema:"only after the user approved the summary agentflow returned"`
	// Command-line only.
	yes    bool
	asJSON bool
	// untrusted is set by ai review --send only: the prompt carries data
	// written by others. No flag or tool input sets it.
	untrusted bool
}

var aiSendSpec = command.Spec[aiSendIn, app.AISendResult]{
	Name:    "ai.send",
	CLIPath: []string{"ai", "send"},
	CLI: &command.CLI[aiSendIn]{
		Flags: func(fs *flag.FlagSet, in *aiSendIn) {
			fs.BoolVar(&in.yes, "yes", false, "skip the confirmation question (a person only; ignored for an agent)")
			fs.BoolVar(&in.asJSON, "json", false, "print JSON")
		},
		Args: func(in *aiSendIn, args []string) error {
			if len(args) != 2 {
				return errors.New("usage: agentflow ai send SESSION [--yes] [--json] PROMPT (- reads it from standard input)")
			}
			in.Session, in.Prompt = args[0], args[1]
			if in.Prompt == "-" {
				b, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
				if err != nil {
					return err
				}
				in.Prompt = strings.TrimSpace(string(b))
			}
			return nil
		},
		Interspersed: true,
		Run:          runAISend,
		Usage:        "  ai send SESSION [--yes] [--json] PROMPT\n                                 queue a follow-up turn on a running AI session of this repository; asks first",
		Section:      command.SectionWork,
		Order:        4075,
	},
	MCP: &command.MCP{Tool: "agentflow_ai_send", Annotations: command.LocalWrite,
		Description: "Queue a follow-up turn on an AI session an agent started, in this repository: the session runs the prompt on the same harness after its current turn. " +
			"It always returns needs_confirmation first: show the user the summary (session, harness, worktree, how its writes are decided, the prompt as it will run) and call again with confirm_token only after the user approves. " +
			"A session a person started is refused (needs_person): ask the person to run agentflow ai send. Refusals carry a code and a fix (not_found, limit_turns, limit_queue, nested): report them, do not work around them."},
	Policy: command.Policy{Class: policy.Local, Action: aisession.ActionRun, Gate: command.GateByInvoker, AuditByInvoker: true},
	Events: command.ScopeWorktree,
	Token:  func(in *aiSendIn) *string { return &in.ConfirmToken },
	Validate: func(in aiSendIn) error {
		if err := validSession(in.Session); err != nil {
			return err
		}
		switch {
		case strings.TrimSpace(in.Prompt) == "":
			return errors.New("the prompt is empty")
		case len(in.Prompt) > aisession.MaxPrompt:
			return fmt.Errorf("the prompt is longer than %d KiB", aisession.MaxPrompt>>10)
		}
		return nil
	},
	// The subject names the session only: the prompt would reach op.*
	// events, which plugins can read.
	Describe: func(in aiSendIn) command.Detail { return command.Detail{Subject: "ai send " + in.Session} },
	Plan: func(ctx context.Context, a *app.App, in aiSendIn) (command.Plan, error) {
		ctx = aiRequester(ctx, a)
		plan, err := a.AISendPrepare(ctx, AIOptions(a), aisession.ID(in.Session), in.Prompt)
		if err != nil {
			return command.Plan{}, err
		}
		plan.Untrusted = in.untrusted
		// R30: for anyone but a person, auto counts as confirm. Data
		// written by others going into a session under a person's allow
		// rules always asks, so the person sees the warning.
		force := !isPerson(ctx) || (in.untrusted && personRules(plan.Ceiling))
		return command.Plan{Summary: plan, Force: force}, nil
	},
	Run: func(ctx context.Context, a *app.App, in aiSendIn) (any, error) {
		ctx = aiRequester(ctx, a)
		return a.AISend(ctx, AIOptions(a), aisession.ID(in.Session), in.Prompt, in.untrusted)
	},
}

func runAISend(ctx context.Context, call command.CLICall[aiSendIn], in aiSendIn) error {
	ctx = cliAIRequester(ctx)
	if in.yes && !isPerson(ctx) {
		fmt.Fprintln(os.Stderr, "--yes is ignored for an agent: show the person the summary, and apply the confirmation only after they approve.")
		in.yes = false
	}
	return call.Env.Confirm(in.yes, func(token string) (any, error) {
		next := in
		next.ConfirmToken = token
		return call.Invoke(ctx, next)
	})
}

func init() {
	command.Register(aiSendSpec)
}
