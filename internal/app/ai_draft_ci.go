package app

// The read method of CI triage (ADR "Phase 10B CI triage"). It returns the
// failed check runs of HEAD's exact commit in the branch's GitHub
// repository, their annotations, optionally the tails of their GitHub
// Actions job logs, and the branch's changes against its base. CI output is
// untrusted text: every GitHub read is bounded (internal/gh/raw.go), and the
// feature sends each part through ai.Filter. Nothing here writes, posts or
// starts anything.

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/Helms-AI/agentflow/internal/gh"
)

// CIOptions are what the ci feature asks for. The limits are ai's, which
// this package cannot import.
type CIOptions struct {
	Check string // one check run name; empty: every failed one
	// Logs asks for job log tails. The caller sets it only when ci.logs is
	// on in both layers (R12); off, no log is requested.
	Logs      bool
	MaxChecks int // ai.MaxCIChecks
	LogBytes  int // ai.MaxCILog
}

// CIDraftCheck is one failed check run and what was read about it.
type CIDraftCheck struct {
	ID          int64
	Name        string
	App         string
	Conclusion  string
	Title       string
	Summary     string
	Text        string
	Annotations []gh.Annotation
	// Log is the job log's tail, with terminal colour codes taken out; ""
	// when none was asked for or read. LogNote says why a log that was
	// asked for is missing, in agentflow's words.
	Log     string
	LogCut  bool
	LogNote string
}

// CIDraft is the material of a CI triage draft.
type CIDraft struct {
	Repo   string // owner/name
	SHA    string
	Branch DraftDiff
	Files  []ReviewFile
	Checks []CIDraftCheck
	// More is how many failed check runs were left out by MaxChecks, and
	// Truncated is true when GitHub's list went past what agentflow reads.
	More      int
	Truncated bool
	// LogsAsked is true when Logs was set: the manifest says so.
	LogsAsked bool
}

var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// noGitHubRefusal is no_github with a message for its cause (phase 11
// B.17, decision D11: the code stays no_github).
func noGitHubRefusal(cause string) error {
	msg, fix := "This repository has no remote named origin on GitHub, so there are no GitHub checks to read.",
		"Push the branch to a GitHub repository named origin, or carry on without CI triage."
	switch cause {
	case originProviderNotGitHub:
		msg = "This repository's code-hosting provider is not GitHub, so there are no GitHub checks to read."
		fix = "Set providers.code_hosting.provider to github (or auto) if the repository is on GitHub, or carry on without CI triage."
	case originDetectFailed:
		msg = "agentflow could not read or check this repository's remotes, so it cannot tell which GitHub repository's checks to read."
		fix = "Run agentflow doctor to see what the remote detection says, fix it, then ask again."
	case originNotGitHub:
		msg = "The remote named origin is not a GitHub.com repository, so there are no GitHub checks to read."
		fix = "Point origin at the GitHub.com repository, or carry on without CI triage."
	}
	return deliveryRefusal("no_github", msg, fix)
}

// CIDraftContext reads what a CI triage sends. Its refusals, in order:
// no_github (no GitHub origin, with a message per cause; checked before any client
// is made, so no gh is looked up or installed), not_pushed (HEAD is not the
// commit of the branch's remote-tracking ref) and no_failed_checks.
func (a *App) CIDraftContext(ctx context.Context, git DraftGit, o CIOptions) (*CIDraft, error) {
	// R15: the remote named origin, as the reports read it, never the pull
	// request target (upstream in a fork).
	repo, cause := a.reportOriginCause(ctx)
	if cause != "" {
		return nil, noGitHubRefusal(cause)
	}
	out, err := a.Repo.Git(ctx, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	head := strings.TrimSpace(out)
	if err != nil || !fullSHA.MatchString(head) {
		return nil, deliveryRefusal("not_pushed", "The branch has no commit, so there are no checks to read.", "Commit and push your work, then ask again.")
	}
	branch := a.Repo.Branch(ctx)
	tracking := ""
	if branch != "" {
		ref := "refs/remotes/origin/" + branch
		if out, err := a.Repo.Git(ctx, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
			tracking = strings.TrimSpace(out)
		}
	}
	if tracking != head {
		return nil, deliveryRefusal("not_pushed", "HEAD is not the commit the branch last pushed, so GitHub's checks are another commit's.",
			"Push the branch (or fetch it), wait for its checks, then ask again.")
	}

	c, err := a.GitHub(ctx)
	if err != nil {
		return nil, err
	}
	failed, truncated, err := c.FailedChecks(ctx, repo, head)
	if err != nil {
		return nil, fmt.Errorf("read the commit's checks: %w", err)
	}
	if o.Check != "" {
		var picked []gh.FailedCheck
		for _, f := range failed {
			if f.Name == o.Check {
				picked = append(picked, f)
			}
		}
		failed = picked
	}
	if len(failed) == 0 && truncated {
		// The list was cut, so a failed check may be in the part not read.
		return nil, fmt.Errorf("read the commit's checks: %w", gh.ErrTooLarge)
	}
	if len(failed) == 0 {
		msg := "None of HEAD's checks failed."
		if o.Check != "" {
			msg = "No failed check of HEAD has that name."
		}
		return nil, deliveryRefusal("no_failed_checks", msg, "Wait for the checks to finish, or name a failed one with --check.")
	}
	draft := &CIDraft{Repo: repo, SHA: head, Truncated: truncated, LogsAsked: o.Logs}
	if limit := max(1, o.MaxChecks); len(failed) > limit {
		draft.More = len(failed) - limit
		failed = failed[:limit]
	}
	for _, f := range failed {
		dc := CIDraftCheck{ID: f.ID, Name: f.Name, App: f.App, Conclusion: f.Conclusion, Title: f.Title, Summary: f.Summary, Text: f.Text}
		if dc.Annotations, err = c.Annotations(ctx, repo, f.ID); err != nil {
			return nil, fmt.Errorf("read the annotations of a check: %w", err)
		}
		if o.Logs && f.App == "github-actions" {
			tail, err := c.JobLogTail(ctx, repo, head, f, max(1, o.LogBytes))
			if err == nil {
				dc.Log, dc.LogCut = stripTerminalCodes(tail.Text), tail.Cut
			} else {
				dc.LogNote = "agentflow could not read this job's log."
			}
		}
		draft.Checks = append(draft.Checks, dc)
	}
	// The branch's changes, so a finding can name a file. A branch whose
	// base cannot be resolved is triaged without them.
	if _, from, err := a.draftBase(ctx); err == nil {
		if draft.Branch, err = draftRange(ctx, git, from, head); err != nil {
			return nil, err
		}
		for _, line := range strings.Split(draft.Branch.Files, "\n") {
			status, path, ok := strings.Cut(line, " ")
			if ok && path != "" {
				draft.Files = append(draft.Files, ReviewFile{Status: status, Path: path})
			}
		}
	}
	return draft, nil
}

// terminalCodes are ANSI CSI and OSC sequences, which job logs carry for
// colour. Taken out, they do not grow the log when the filter writes
// hidden characters as <U+XXXX>.
var terminalCodes = regexp.MustCompile("\x1b(?:\\[[0-9;?]*[ -/]*[@-~]|\\][^\x07\x1b]*(?:\x07|\x1b\\\\))")

// stripTerminalCodes removes ANSI CSI and OSC sequences from s.
func stripTerminalCodes(s string) string { return terminalCodes.ReplaceAllString(s, "") }
