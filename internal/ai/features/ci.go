package features

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/config"
)

// The ci feature (ADR "Phase 10B CI triage"): why the head commit's checks
// failed, as findings read on phase 9's review rules. CI output is
// untrusted text, so every check, annotation and log goes into its own
// part, and ai.Filter cleans and caps each one before anything is sent.
//
// A draft explains; the work itself, fixing the failure in the worktree,
// is the receiving session's (ADR "Phase 10A delivery targets"): Fix is
// that task, which a follow-up turn and a work package carry instead of
// Task.

func init() { ai.Register(ciFeature{}) }

type ciFeature struct{}

const (
	ciBranchLabel = "changes on the branch"
	ciFilesLabel  = "changed files"
	ciDiffCap     = 64 << 10
)

// Gather reads HEAD's failed checks through app.CIDraftContext. Job log
// tails are asked for only when ci.logs is on in both layers (R12).
func (ciFeature) Gather(ctx context.Context, a *app.App, r ai.Request) (ai.Context, error) {
	d, err := a.CIDraftContext(ctx, gitDiff(a), app.CIOptions{Check: r.Check, Logs: ciLogs(a),
		MaxChecks: ai.MaxCIChecks, LogBytes: ai.MaxCILog})
	if err != nil {
		return ai.Context{}, err
	}
	return ciContext(d)
}

// ciLogs reports whether ci.logs is on in the person's layer and, when
// the OS account's own agentflow home is another folder, in that layer
// too. An account home that is absent or does not load sends no logs.
func ciLogs(a *app.App) bool {
	if a.User == nil || !a.User.AI.Features.CI.LogsOn() {
		return false
	}
	acct := ciAccountHome()
	if acct == "" || sameHome(acct, a.Home) {
		return true
	}
	if fi, err := os.Stat(acct); err != nil || !fi.IsDir() {
		return false
	}
	u, err := config.LoadUserAt(acct)
	return err == nil && u != nil && u.AI.Features.CI.LogsOn()
}

// ciAccountHome is the OS account's own agentflow home. A test binary
// reads none (it would be the person's real home) unless a test sets it.
var ciAccountHome = func() string {
	if testing.Testing() {
		return ""
	}
	h, err := config.AccountAgentflowHome()
	if err != nil {
		return ""
	}
	return h
}

func sameHome(a, b string) bool {
	if b == "" {
		return false
	}
	ra, erra := filepath.EvalSymlinks(a)
	rb, errb := filepath.EvalSymlinks(b)
	if erra == nil && errb == nil {
		return ra == rb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// ciContext turns the read method's material into parts and targets. It
// writes agentflow's own words around the data and nothing else.
func ciContext(d *app.CIDraft) (ai.Context, error) {
	var parts []ai.Part
	var targets []ai.Target
	if len(d.Files) > 0 {
		var files strings.Builder
		for i, f := range d.Files {
			// A file is named by its target label, which does not go through
			// the part filter: a secret-looking name stops the draft.
			if app.ContainsSecret(f.Path) || aisession.Redact(f.Path) != f.Path {
				return ai.Context{}, &aisession.Refusal{Code: ai.CodeSecretInContext,
					Message: "A changed file's name looks like a secret, so agentflow does not send the change.",
					Fix:     "Rename the file, then ask again."}
			}
			fmt.Fprintf(&files, "%d. %s %s\n", i+1, f.Status, f.Path)
			targets = append(targets, ai.Target{Index: i + 1, Kind: "file", ID: ai.ShownLine(f.Path, 1024), Label: f.Path})
		}
		parts = append(parts, ai.Part{Kind: ai.PartFiles, Label: ciFilesLabel, Source: "git", Text: files.String()})
	}
	for i, c := range d.Checks {
		n := i + 1
		text := ciCheckText(c, d)
		if i == len(d.Checks)-1 {
			if d.More > 0 {
				text += fmt.Sprintf("Left out: %d more failed checks.\n", d.More)
			}
			if d.Truncated {
				text += "Left out: GitHub's list of checks was longer than agentflow reads.\n"
			}
		}
		parts = append(parts, ai.Part{Kind: ai.PartChecks, Label: fmt.Sprintf("failed check %d", n), Source: "github", Text: text})
		if c.Log != "" {
			text := c.Log
			if c.LogCut {
				text = "[earlier lines of the log left out]\n" + text
			}
			parts = append(parts, ai.Part{Kind: ai.PartLog, Label: fmt.Sprintf("log of failed check %d", n), Source: "github", Text: text})
		}
	}
	if d.Branch.Diff != "" {
		parts = append(parts, ai.Part{Kind: ai.PartDiff, Label: ciBranchLabel, Source: "git", Text: d.Branch.Diff, Excluded: secretExclusions(d.Branch.Withheld)})
	}
	return ai.Context{Parts: parts, Targets: targets}, nil
}

// ciCheckText is one check run as data: GitHub's fields under agentflow's
// headings.
func ciCheckText(c app.CIDraftCheck, d *app.CIDraft) string {
	var b strings.Builder
	line := func(name, value string) {
		if value != "" {
			fmt.Fprintf(&b, "%s: %s\n", name, value)
		}
	}
	block := func(name, value string) {
		if value = strings.TrimSpace(value); value != "" {
			fmt.Fprintf(&b, "%s:\n%s\n", name, value)
		}
	}
	line("Name", c.Name)
	line("Conclusion", c.Conclusion)
	line("App", c.App)
	line("Title", c.Title)
	block("Summary", c.Summary)
	block("Details", c.Text)
	if len(c.Annotations) > 0 {
		b.WriteString("Annotations:\n")
		for _, a := range c.Annotations {
			place := a.Path
			if a.StartLine > 0 {
				place = fmt.Sprintf("%s:%d", a.Path, a.StartLine)
			}
			msg := a.Message
			if a.Title != "" {
				msg = a.Title + ": " + msg
			}
			fmt.Fprintf(&b, "- %s %s: %s\n", place, a.Level, msg)
		}
	}
	switch {
	case c.Log != "":
	case c.LogNote != "":
		line("Log", c.LogNote)
	case d.LogsAsked && c.App == "github-actions":
		line("Log", "not read")
	}
	return b.String()
}

func (ciFeature) ID() ai.FeatureID { return ai.FeatureCI }

// PartCap is the contract's: 8 KiB per check (title, summary and
// annotations together), 32 KiB per log and 64 KiB of the branch's
// changes. A log arrives already cut to its last ai.MaxCILog bytes.
func (ciFeature) PartCap(p ai.Part) (total, perFile int) {
	switch p.Kind {
	case ai.PartChecks:
		return ai.MaxCIOutput, 0
	case ai.PartLog:
		return ai.MaxCILog, 0
	case ai.PartDiff:
		return ciDiffCap, 0
	}
	return 0, 0
}

func (ciFeature) Task() string {
	return "The data blocks hold the failed CI checks of the branch's latest commit, their annotations, " +
		"perhaps the end of their job logs, and the branch's changes. Explain why each check failed and how to fix it. " +
		"Give each finding a severity (high, medium, low or note), a one-line title and a detail with the cause and the fix. " +
		`"file" is the number of a numbered target, a changed file, or 0 when the cause is not in one file; "line" is a line in that file's new version, or 0. ` +
		"summary says in a sentence or two what broke. Report only what the data shows; say so when it does not show the cause."
}

// FixTask is the work for the session doing it: explain, fix in this
// worktree, then answer as a draft does.
func (ciFeature) FixTask() string {
	return "The data blocks hold the failed CI checks of the branch's latest commit, their annotations, " +
		"perhaps the end of their job logs, and the branch's changes. Find why each check failed, then fix the cause in this worktree. " +
		"Do not change the CI configuration to hide a failure, and do not skip or delete tests. " +
		"Then answer: summary says what broke and what you changed; give one finding per failure with a severity (high, medium, low or note), " +
		`a one-line title and a detail with the cause and the change you made, or why you could not fix it. "file" is the number of a numbered target, a changed file, or 0; "line" is a line in that file's new version, or 0.`
}

func (ciFeature) Answer() any { return &reviewAnswer{} }

func (ciFeature) Example() string {
	return `{"summary": "TestQuota fails because Reserve now returns the remaining quota.", "findings": [{"file": 1, "line": 14, "severity": "high", "title": "Reserve returns the wrong count", "detail": "The test expects 2 and gets 3: Reserve adds before it checks. Check first, then add."}]}`
}

// Candidates makes none: triage posts nothing, and the fix is the
// receiving session's own edits.
func (ciFeature) Candidates(ai.Context, any) ([]ai.Candidate, []ai.Issue) { return nil, nil }

// Findings follows phase 9's review rules.
func (ciFeature) Findings(c ai.Context, answer any) (string, []ai.Finding, []ai.Issue) {
	return reviewFeature{}.Findings(c, answer)
}
