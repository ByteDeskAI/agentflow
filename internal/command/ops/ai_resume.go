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
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// ai resume (ADR "Phase 10A resume", "Phase 10A commands and tools"), with
// the tool agentflow_ai_resume: continue an ended ai run session of this
// worktree with a new prompt. A person may resume any session in scope; an
// agent only one an agent started, always after needs_confirmation, its
// --yes ignored, and always detached (owner decision 6); a session never.

type aiResumeIn struct {
	Session      string `json:"session" jsonschema:"the ended session ID (ais_...), from agentflow_ai_status"`
	Prompt       string `json:"prompt" jsonschema:"the prompt the resumed session runs, at most 4 KiB"`
	ConfirmToken string `json:"confirm_token,omitempty" jsonschema:"only after the user approved the summary agentflow returned"`
	// Command-line only.
	detach bool
	yes    bool
	asJSON bool
}

func (in aiResumeIn) request(ctx context.Context) app.AIResumeRequest {
	return app.AIResumeRequest{Session: aisession.ID(in.Session), Prompt: in.Prompt, Detach: in.detach || !isPerson(ctx)}
}

var aiResumeSpec = command.Spec[aiResumeIn, app.AIRunResult]{
	Name:    "ai.resume",
	CLIPath: []string{"ai", "resume"},
	CLI: &command.CLI[aiResumeIn]{
		Flags: func(fs *flag.FlagSet, in *aiResumeIn) {
			fs.BoolVar(&in.detach, "detach", false, "run the session in the background")
			fs.BoolVar(&in.yes, "yes", false, "skip the confirmation question (a person only; ignored for an agent)")
			fs.BoolVar(&in.asJSON, "json", false, "print JSON")
		},
		Args: func(in *aiResumeIn, args []string) error {
			if len(args) != 2 {
				return errors.New("usage: agentflow ai resume SESSION [--detach] [--yes] [--json] PROMPT (- reads it from standard input)")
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
		Run:          runAIResume,
		Usage:        "  ai resume SESSION [--detach] [--yes] [--json] PROMPT\n                                 continue an ended AI session of this worktree with a new prompt; always asks first",
		Section:      command.SectionWork,
		Order:        4076,
	},
	MCP: &command.MCP{Tool: "agentflow_ai_resume", Annotations: command.LocalWrite,
		Description: "Resume an ended AI session an agent started, in this worktree: the harness reloads that conversation and runs the new prompt. " +
			"It always returns needs_confirmation first: show the user the whole summary (the session it continues, harness, worktree, limits, prompt) and call again with confirm_token only after the user approves. " +
			"It runs in the background under the confirm ceiling; follow it with agentflow_ai_status. A session a person started is refused (needs_person): ask the person to run agentflow ai resume. " +
			"Refusals carry a code and a fix (not_found, running, resume_kind, resume_scope, harness_changed, resume_unavailable, nested): report them, do not work around them."},
	Policy: command.Policy{Class: policy.Local, Action: aisession.ActionRun, Gate: command.GateByInvoker, AuditByInvoker: true},
	Events: command.ScopeWorktree,
	Token:  func(in *aiResumeIn) *string { return &in.ConfirmToken },
	Validate: func(in aiResumeIn) error {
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
	Describe: func(in aiResumeIn) command.Detail { return command.Detail{Subject: "ai resume " + in.Session} },
	Plan: func(ctx context.Context, a *app.App, in aiResumeIn) (command.Plan, error) {
		ctx = aiRequester(ctx, a)
		plan, err := a.AIResumePlan(ctx, AIOptions(a), in.request(ctx))
		if err != nil {
			return command.Plan{}, err
		}
		// A resume is an ai run start: auto counts as confirm.
		return command.Plan{Summary: plan, Force: true}, nil
	},
	Run: func(ctx context.Context, a *app.App, in aiResumeIn) (any, error) {
		ctx = aiRequester(ctx, a)
		return a.AIResume(ctx, AIOptions(a), in.request(ctx))
	},
	Links: func(r app.AIRunResult) []bus.OpLink { return sessionLinks(r.Session) },
}

func runAIResume(ctx context.Context, call command.CLICall[aiResumeIn], in aiResumeIn) error {
	ctx = cliAIRequester(ctx)
	if in.yes && !isPerson(ctx) {
		fmt.Fprintln(os.Stderr, "--yes is ignored for an agent: show the person the summary, and apply the confirmation only after they approve.")
		in.yes = false
	}
	run := func(token string) (any, error) {
		next := in
		next.ConfirmToken = token
		return call.Invoke(ctx, next)
	}
	if in.asJSON || in.detach || !isPerson(ctx) {
		return call.Env.Confirm(in.yes, run)
	}
	out, err := confirmAIRun(in.yes, run)
	if err != nil || out == nil {
		return err
	}
	res, ok := out.(app.AIRunResult)
	if !ok || res.Detached {
		return call.Env.Print(out, nil)
	}
	a := call.App
	if a == nil {
		if a, err = call.Env.Open(ctx); err != nil {
			return err
		}
	}
	return hostForeground(ctx, a, res.Session)
}

func init() {
	command.Register(aiResumeSpec)
}
