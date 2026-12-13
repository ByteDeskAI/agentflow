package ops

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/gitx"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// ai discard (ADR "Phase 9 discard"): a CLI-only command, as ai respond
// --allow is, that only a person runs. It takes an aid_ (delegation) or
// aic_ (compare) ID of this repository, shows each worktree, its branch
// and what removing them loses, asks y/N (--yes is ignored), and then
// removes them. No tool exists, and the never-list keeps agents from
// running it.

type aiDiscardIn struct {
	ID string `json:"id"`
	// Command-line only: the plan the person said yes to. No tool call can
	// set it.
	seen   json.RawMessage
	yes    bool
	asJSON bool
}

var (
	delegationIDRe = regexp.MustCompile(`^aid_[0-9a-f]{16}$`)
	compareIDRe    = regexp.MustCompile(`^aic_[0-9a-f]{16}$`)
)

// CompareDiscard is the aic_ part of ai discard (lane 9.3): Plan lists the
// worktrees and their loss as JSON for the question, Apply removes what
// the person saw. Both are nil until lane 9.3 sets them, and an aic_ ID
// is then refused.
var CompareDiscard struct {
	Plan  func(ctx context.Context, a *app.App, o aisession.Options, id string) (json.RawMessage, error)
	Apply func(ctx context.Context, a *app.App, o aisession.Options, id string, seen json.RawMessage) (any, error)
}

var aiDiscardSpec = command.Spec[aiDiscardIn, any]{
	Name:    "ai.discard",
	CLIPath: []string{"ai", "discard"},
	CLI: &command.CLI[aiDiscardIn]{
		Flags: func(fs *flag.FlagSet, in *aiDiscardIn) {
			fs.BoolVar(&in.yes, "yes", false, "ignored: ai discard always asks you")
			fs.BoolVar(&in.asJSON, "json", false, "print JSON")
		},
		Args: func(in *aiDiscardIn, args []string) error {
			if len(args) != 1 {
				return errors.New("usage: agentflow ai discard ID [--json]")
			}
			in.ID = args[0]
			// Refused before the repository is opened.
			return personAtTerminal(in.ID)
		},
		Interspersed: true,
		Run:          runAIDiscard,
		Usage:        "  ai discard ID [--json]\n                                 remove a delegation's (aid_) or compare's (aic_) worktrees and branches;\n                                 only you, in your own terminal: it lists what is lost and always asks",
		Section:      command.SectionWork,
		Order:        4095,
	},
	// Person rules, not an autonomy action: the person's y/N is the
	// confirmation, so the Invoker gates nothing and writes the audit line.
	Policy: command.Policy{Class: policy.Local, Action: "ai.discard", Gate: command.GateNone, AuditByInvoker: true},
	Events: command.ScopeWorktree,
	Validate: func(in aiDiscardIn) error {
		if !delegationIDRe.MatchString(in.ID) && !compareIDRe.MatchString(in.ID) {
			return fmt.Errorf("invalid ID %q: it is aid_ or aic_ and 16 hex characters", in.ID)
		}
		return nil
	},
	Describe: func(in aiDiscardIn) command.Detail { return command.Detail{Subject: "ai discard " + in.ID} },
	Run: func(ctx context.Context, a *app.App, in aiDiscardIn) (any, error) {
		ctx = cliAIRequester(ctx)
		if in.seen == nil || !isPerson(ctx) {
			return nil, discardNeedsPerson(in.ID)
		}
		o := AIOptions(a)
		if compareIDRe.MatchString(in.ID) {
			if CompareDiscard.Apply == nil {
				return nil, errors.New("ai discard of a compare is not available in this build of agentflow")
			}
			return CompareDiscard.Apply(ctx, a, o, in.ID, in.seen)
		}
		var seen app.DelegationDiscardPlan
		if err := json.Unmarshal(in.seen, &seen); err != nil {
			return nil, err
		}
		return a.AIDelegationDiscard(ctx, o, in.ID, seen)
	},
}

func init() { command.Register(aiDiscardSpec) }

// personAtTerminal refuses an agent environment, a session and a standard
// input that is not a terminal.
func personAtTerminal(id string) error {
	if app.AgentEnvironment() != "" || os.Getenv(app.SessionEnv) != "" || !StdinIsTerminal() {
		return discardNeedsPerson(id)
	}
	return nil
}

func discardNeedsPerson(id string) error {
	return &app.AIRefusal{Refusal: &aisession.Refusal{Code: aisession.AnswerNeedsPerson,
		Message: "Only you, at your own terminal, run ai discard.",
		Fix:     "Run agentflow ai discard " + id + " in your own terminal."}}
}

// runAIDiscard follows the plugin approve rules: a person at a terminal,
// the whole loss shown, y/N asked, --yes ignored.
func runAIDiscard(ctx context.Context, call command.CLICall[aiDiscardIn], in aiDiscardIn) error {
	if err := personAtTerminal(in.ID); err != nil {
		return err
	}
	ctx = cliAIRequester(ctx)
	if !isPerson(ctx) {
		return discardNeedsPerson(in.ID)
	}
	ignoredYes(in.yes, "ai discard")
	a := call.App
	var err error
	if a == nil {
		if a, err = call.Env.Open(ctx); err != nil {
			return err
		}
	}
	o := AIOptions(a)
	var raw json.RawMessage
	if compareIDRe.MatchString(in.ID) {
		if CompareDiscard.Plan == nil {
			return errors.New("ai discard of a compare is not available in this build of agentflow")
		}
		raw, err = CompareDiscard.Plan(ctx, a, o, in.ID)
		if err != nil {
			return discardRefused(in.ID, err)
		}
		var p struct {
			Worktrees []app.DiscardWorktree `json:"worktrees"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		printDiscard(os.Stderr, in.ID, p.Worktrees)
	} else {
		p, err := a.AIDelegationDiscardPlan(ctx, o, in.ID)
		if err != nil {
			return discardRefused(in.ID, err)
		}
		printDiscard(os.Stderr, in.ID, p.Worktrees)
		if raw, err = json.Marshal(p); err != nil {
			return err
		}
	}
	fmt.Fprint(os.Stderr, "Discard? [y/N]: ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "y") {
		return errors.New("cancelled: nothing was removed")
	}
	in.seen = raw
	out, err := call.Invoke(ctx, in)
	if err != nil {
		return discardRefused(in.ID, err)
	}
	if in.asJSON {
		return printJSONTo(os.Stdout, out)
	}
	if r, ok := out.(app.DiscardResult); ok {
		for _, w := range r.Removed {
			fmt.Printf("removed %s\n", w)
		}
		if len(r.Removed) == 0 {
			fmt.Println("no worktree was left; the record is removed")
		}
		return nil
	}
	return printJSONTo(os.Stdout, out)
}

// printDiscard shows each worktree, its branch, the commands and the loss.
// Every entry is shown with gitx.Visible: a hidden character is written as
// <U+XXXX>, never deleted and never sent to the terminal (review 3). The
// compare's plan (lane 9.3) prints through here too.
func printDiscard(w io.Writer, id string, wts []app.DiscardWorktree) {
	v := gitx.Visible
	if len(wts) == 0 {
		fmt.Fprintf(w, "%s has no worktree left; discarding removes its record only.\n", v(id))
		return
	}
	fmt.Fprintf(w, "Discarding %s removes:\n", v(id))
	for _, wt := range wts {
		fmt.Fprintf(w, "  %s (branch %s)\n", v(wt.Worktree), v(wt.Branch))
		fmt.Fprintf(w, "    runs: %s\n", v(strings.Join(wt.Git.Argv, " ")))
		if len(wt.Git.Then) > 0 {
			fmt.Fprintf(w, "    then: %s\n", v(strings.Join(wt.Git.Then, " ")))
		}
		for _, x := range wt.Git.Writes {
			fmt.Fprintf(w, "    writes: %s\n", v(x))
		}
		l := wt.Loss
		if len(l.Changed)+len(l.Untracked)+len(l.Ignored)+len(l.Commits) == 0 {
			fmt.Fprintln(w, "    loses nothing: no changed, untracked or ignored files, no commit on no other branch")
			continue
		}
		for _, p := range l.Changed {
			fmt.Fprintf(w, "    loses changed: %s\n", v(p))
		}
		for _, p := range l.Untracked {
			fmt.Fprintf(w, "    loses untracked: %s\n", v(p))
		}
		for _, p := range l.Ignored {
			fmt.Fprintf(w, "    loses ignored: %s\n", v(p))
		}
		for _, c := range l.Commits {
			fmt.Fprintf(w, "    loses commit: %s\n", v(c))
		}
		if l.More > 0 {
			fmt.Fprintf(w, "    and %d more\n", l.More)
		}
	}
}

// discardRefused adds the manual fix of "Phase 9 safe worktree creation"
// to a git refusal: the keys, how to see and drop them, and how to try
// again. Nothing was removed.
func discardRefused(id string, err error) error {
	var sr *gitx.SafeRefusal
	if !errors.As(err, &sr) {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s). Nothing was removed.", gitx.Visible(sr.Message), sr.Code)
	if len(sr.Keys) > 0 {
		b.WriteString("\nThe repository's configuration has:")
		for _, k := range sr.Keys {
			b.WriteString("\n  " + gitx.Visible(k))
		}
		b.WriteString("\nIn that repository, see them with:\n  git config --local --list --show-origin\n" +
			"drop each with:\n  git config --local --unset-all <key>   (or --worktree for a worktree's config)\n" +
			"then run again:\n  agentflow ai discard " + id +
			"\nOr remove the worktree with your own git.")
	}
	return &discardError{text: b.String(), err: err}
}

// discardError is a git refusal with its manual fix; errors.As still finds
// the *gitx.SafeRefusal.
type discardError struct {
	text string
	err  error
}

func (e *discardError) Error() string { return e.text }
func (e *discardError) Unwrap() error { return e.err }

func printJSONTo(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
