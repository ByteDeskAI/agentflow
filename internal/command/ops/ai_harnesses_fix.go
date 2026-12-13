package ops

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/harness"
	"github.com/Helms-AI/agentflow/internal/hooks"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// ai harnesses fix (ADR "Harness fixes a person runs"): installs one
// harness with the package manager and the pinned package of its registry
// entry, into agentflow's own tools folder. Only a person starts it: this
// command at their own terminal, or Install on the console's Harnesses
// page, which invokes the same Spec. No tool exists, and the never-list
// keeps agents from running the command.

type aiHarnessFixIn struct {
	ID string `json:"id"`
	// Command is the command line the person was shown and agreed to. The
	// install is refused when it is not what would run now.
	Command string `json:"command"`
	// Kind is "" or harness.FixInstall to install, harness.FixSignIn to run
	// the harness's sign-in command. Method names an advertised sign-in
	// method; "" is agentflow's own login command.
	Kind   string `json:"kind,omitempty"`
	Method string `json:"method,omitempty"`
	// Command-line only.
	yes, asJSON bool
	signIn      *bool
}

var aiHarnessFixSpec = command.Spec[aiHarnessFixIn, app.HarnessFixResult]{
	Name:    "ai.harnesses.fix",
	CLIPath: []string{"ai", "harnesses", "fix"},
	CLI: &command.CLI[aiHarnessFixIn]{
		Flags: func(fs *flag.FlagSet, in *aiHarnessFixIn) {
			signIn := fs.Bool("sign-in", false, "run the harness's sign-in command instead of installing it")
			fs.StringVar(&in.Method, "method", "", "with --sign-in: the sign-in method's ID (default: agentflow's own login)")
			fs.BoolVar(&in.yes, "yes", false, "skip the question")
			in.signIn = signIn
			fs.BoolVar(&in.asJSON, "json", false, "print the result as JSON")
		},
		Args: func(in *aiHarnessFixIn, args []string) error {
			if len(args) != 1 {
				return errors.New("usage: agentflow ai harnesses fix ID [--sign-in [--method M]] [--yes] [--json]")
			}
			in.ID = args[0]
			if in.signIn != nil && *in.signIn {
				in.Kind = harness.FixSignIn
			}
			// Refused before the repository is opened.
			return harnessFixAtTerminal(in.ID)
		},
		Interspersed: true,
		Run:          runAIHarnessFix,
		Usage:        "  ai harnesses fix ID [--sign-in [--method M]] [--yes] [--json]\n                                 install a harness from its pinned registry package, or with\n                                 --sign-in run its sign-in command; only you, in your own terminal",
		Section:      command.SectionWork,
		Order:        4051,
	},
	// Person rules, not an autonomy action: the person's yes, or their
	// Install click in the console, is the confirmation, so the Invoker
	// gates nothing and writes the audit line.
	Policy: command.Policy{Class: policy.Local, Action: "ai.harnesses.fix", Gate: command.GateNone, AuditByInvoker: true},
	Events: command.ScopeWorktree,
	Validate: func(in aiHarnessFixIn) error {
		if !harnessIDRe.MatchString(in.ID) {
			return fmt.Errorf("invalid harness ID %q: use lowercase letters, digits and hyphens", in.ID)
		}
		if in.Kind != "" && in.Kind != harness.FixInstall && in.Kind != harness.FixSignIn {
			return fmt.Errorf("invalid kind %q: use %s or %s", in.Kind, harness.FixInstall, harness.FixSignIn)
		}
		if in.Method != "" && (in.Kind != harness.FixSignIn || !harnessMethodRe.MatchString(in.Method)) {
			return fmt.Errorf("invalid sign-in method %q", in.Method)
		}
		return nil
	},
	// The subject names the harness ID only.
	Describe: func(in aiHarnessFixIn) command.Detail {
		return command.Detail{Subject: "ai harnesses fix " + in.ID}
	},
	Run: func(ctx context.Context, a *app.App, in aiHarnessFixIn) (any, error) {
		if in.Kind == harness.FixSignIn {
			return a.HarnessSignIn(ctx, in.ID, in.Method, in.Command)
		}
		return a.HarnessFix(ctx, in.ID, in.Command)
	},
}

var harnessMethodRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

func init() { command.Register(aiHarnessFixSpec) }

// harnessFixAtTerminal refuses an agent environment, a session and a
// standard input that is not a terminal.
func harnessFixAtTerminal(id string) error {
	if app.AgentEnvironment() != "" || os.Getenv(app.SessionEnv) != "" || !StdinIsTerminal() {
		return &app.AIRefusal{Refusal: &aisession.Refusal{Code: aisession.AnswerNeedsPerson,
			Message: "Only you install a harness.",
			Fix:     "Press Install on the console's Harnesses page, or run agentflow ai harnesses fix " + id + " in your own terminal."}}
	}
	return nil
}

// runAIHarnessFix shows the exact command, asks, and prints the package
// manager's output as it arrives.
func runAIHarnessFix(ctx context.Context, call command.CLICall[aiHarnessFixIn], in aiHarnessFixIn) error {
	if err := harnessFixAtTerminal(in.ID); err != nil {
		return err
	}
	ctx = cliHarnessRequester(ctx)
	a := call.App
	var err error
	if a == nil {
		if a, err = call.Env.Open(ctx); err != nil {
			return err
		}
	}
	var display, verb string
	if in.Kind == harness.FixSignIn {
		plan, err := a.HarnessSignInPlan(ctx, in.ID, in.Method)
		if err != nil {
			return err
		}
		display, verb = plan.Display, "Signing in to"
	} else {
		plan, err := a.HarnessFixPlan(ctx, in.ID)
		if err != nil {
			return err
		}
		display, verb = plan.Display, "Installing"
	}
	fmt.Fprintf(os.Stderr, "%s %s runs:\n  %s\n", verb, printable(in.ID), printable(display))
	if !in.yes {
		fmt.Fprint(os.Stderr, "Run it? [y/N]: ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "y") {
			return errors.New("cancelled: nothing ran")
		}
	}
	in.Command = display
	ctx = app.WithHarnessFixOutput(ctx, func(line string) { fmt.Fprintln(os.Stderr, "  "+line) })
	out, err := call.Invoke(ctx, in)
	if err != nil {
		return err
	}
	res, ok := out.(app.HarnessFixResult)
	if !ok || in.asJSON {
		if err := printJSONTo(os.Stdout, out); err != nil {
			return err
		}
	} else {
		fmt.Println(printable(res.Message))
		if res.After != nil && res.After.State != harness.StateNotInstalled {
			printHarnessFix(os.Stdout, "", res.After.Fix)
		}
	}
	if ok && res.Status != app.HarnessFixInstalled {
		return &hooks.ExitError{Code: 1}
	}
	return nil
}
