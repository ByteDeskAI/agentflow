package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command/ops"
	"github.com/Helms-AI/agentflow/internal/delegate"
	"github.com/Helms-AI/agentflow/internal/worktree"
)

func runFinish(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("finish", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "show what would be removed")
	yes := fs.Bool("yes", false, "skip the confirmation prompt")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return errors.New("usage: agentflow finish [BRANCH] [--dry-run] [--yes]")
	}
	a, err := open(ctx)
	if err != nil {
		return err
	}
	var last any
	err = confirmLoop(*yes, func(token string) (any, error) {
		out, err := a.Finish(ctx, fs.Arg(0), *dryRun, token)
		last = out
		return out, err
	})
	var refused *worktree.RefusedError
	if errors.As(err, &refused) {
		_ = printJSON(refused.Outcome)
	}
	if res, ok := last.(app.FinishResult); ok && err == nil && res.State == worktree.StateFinished {
		fmt.Fprintf(os.Stderr, "Primary checkout: %s\n", res.Primary)
	}
	return err
}

func runSweep(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("sweep", flag.ContinueOnError)
	allRepos := fs.Bool("all-repos", false, "every repository under worktree.root and in worktree.checkouts")
	dryRun := fs.Bool("dry-run", false, "report only; finish nothing")
	stale := fs.Int("stale-days", 7, "report worktrees with no commits for longer than this")
	asJSON := fs.Bool("json", false, "print JSON")
	yes := fs.Bool("yes", false, "skip the confirmation prompt")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: agentflow sweep [--all-repos] [--dry-run] [--stale-days N] [--json] [--yes]")
	}
	a, err := open(ctx)
	if err != nil {
		return err
	}
	req := app.SweepRequest{AllRepos: *allRepos, DryRun: *dryRun, StaleDays: *stale}
	var res *worktree.SweepResult
	_, done, err := confirmed(*yes, func(token string) (any, error) {
		r, pending, err := a.Sweep(ctx, req, token)
		res = r
		if pending != nil {
			return pending, err
		}
		return r, err
	})
	if done || res == nil {
		return err
	}
	if *asJSON {
		if perr := printJSON(res); perr != nil {
			return perr
		}
	} else {
		printSweep(os.Stdout, res)
	}
	return err
}

func printSweep(w io.Writer, res *worktree.SweepResult) {
	if len(res.Worktrees) == 0 {
		fmt.Fprintln(w, "No linked worktrees.")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "REPO\tBRANCH\tSTATE\tDETAIL\tPATH")
	for _, o := range res.Worktrees {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", o.Repo, o.Branch, o.State, o.Detail, o.Path)
	}
	_ = tw.Flush()
}

func runDelegate(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("delegate", flag.ContinueOnError)
	repo := fs.String("repo", "", "repository the work belongs to: NAME or OWNER/NAME")
	harness := fs.String("harness", "", "delegate over ACP: start a session of this harness in a new worktree there")
	agent := fs.String("agent", "", "client for a new session: claude or codex")
	start := fs.Bool("start", false, "start a new tmux session even when one is running there")
	dryRun := fs.Bool("dry-run", false, "show what would be sent or started")
	asJSON := fs.Bool("json", false, "print JSON")
	yes := fs.Bool("yes", false, "skip the confirmation prompt")
	var words []string
	for rest := args; ; {
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			break
		}
		words, rest = append(words, fs.Arg(0)), fs.Args()[1:]
	}
	task := strings.Join(words, " ")
	if *repo == "" || strings.TrimSpace(task) == "" {
		return errors.New("usage: agentflow delegate --repo NAME [--harness H] [--agent claude|codex] [--start] [--dry-run] [--json] [--yes] TASK")
	}
	a, err := open(ctx)
	if err != nil {
		return err
	}
	req := delegate.Request{Repo: *repo, Task: task, Agent: *agent, Start: *start, DryRun: *dryRun, Harness: *harness}
	if req.Harness != "" {
		// A person only at a terminal with no agent or session around.
		ctx = ops.CLIRequester(ctx)
	}
	out, done, err := confirmed(*yes, func(token string) (any, error) { return a.Delegate(ctx, req, token) })
	if done || err != nil {
		return err
	}
	p, ok := out.(*delegate.Plan)
	if *asJSON || !ok {
		return printJSON(out)
	}
	fmt.Printf("%s: %s\n", p.Status, p.Repo)
	if p.ACP != nil {
		fmt.Printf("  delegation %s, worktree %s on %s from %s (%s)\n", p.ACP.Delegation, p.ACP.Worktree, p.ACP.Branch, p.ACP.StartRef, shortSHA(p.ACP.Start))
		fmt.Println("  " + p.ACP.Keep)
	}
	for _, c := range p.Commands {
		fmt.Println("  " + c)
	}
	if p.Status == delegate.StatusNative {
		fmt.Println("Message: " + p.Message)
	}
	if p.Next != "" {
		fmt.Println(p.Next)
	}
	return nil
}

func runWorktree(ctx context.Context, args []string) error {
	if len(args) != 1 || args[0] != "go-work" {
		return errors.New("usage: agentflow worktree go-work")
	}
	a, err := open(ctx)
	if err != nil {
		return err
	}
	out, err := a.WorktreeGoWork(ctx)
	if err != nil {
		return err
	}
	return printJSON(out)
}

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}
