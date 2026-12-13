package features

import (
	"context"
	"fmt"
	"strings"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
)

// The review feature (ADR "Phase 9 second opinion"): a harness the person
// listed gives findings on the branch's changes. It is a draft with
// findings in place of candidates: Candidates makes none, so a review
// posts nothing. The harness names a file only by the number agentflow
// gave it.

func init() { ai.Register(reviewFeature{}) }

type reviewFeature struct{}

type reviewAnswer struct {
	Summary  string          `json:"summary" draft:"max=2048"`
	Findings []reviewFinding `json:"findings"`
}

type reviewFinding struct {
	File     int    `json:"file"`
	Line     int    `json:"line"`
	Severity string `json:"severity" draft:"max=16,line"`
	Title    string `json:"title" draft:"max=200,line"`
	Detail   string `json:"detail" draft:"max=4096"`
}

// Severities a finding may have, most serious first.
var severities = []string{"high", "medium", "low", "note"}

const (
	reviewBranchLabel  = "changes on the branch"
	reviewStagedLabel  = "staged changes"
	reviewCommitsLabel = "commits on the branch"
)

func (reviewFeature) ID() ai.FeatureID { return ai.FeatureReview }

func (reviewFeature) Gather(ctx context.Context, a *app.App, _ ai.Request) (ai.Context, error) {
	d, err := a.ReviewDraftContext(ctx, gitDiff(a))
	if err != nil {
		return ai.Context{}, err
	}
	var files strings.Builder
	var targets []ai.Target
	for i, f := range d.Files {
		// A file is named in the prompt by its target label, which does not
		// go through the part filter: a name that looks like a secret
		// stops the review before anything is sent.
		if app.ContainsSecret(f.Path) || aisession.Redact(f.Path) != f.Path {
			return ai.Context{}, &aisession.Refusal{Code: ai.CodeSecretInContext,
				Message: "A changed file's name looks like a secret, so agentflow does not send the change.",
				Fix:     "Rename the file, then ask again."}
		}
		fmt.Fprintf(&files, "%d. %s %s\n", i+1, f.Status, f.Path)
		// The ID is only shown (a review acts on no file), so it is the
		// name as the person sees it: hidden characters as <U+XXXX>.
		targets = append(targets, ai.Target{Index: i + 1, Kind: "file", ID: ai.ShownLine(f.Path, 1024), Label: f.Path})
	}
	stat := ""
	if d.Branch.Stat != "" {
		stat += "Changes on the branch:\n" + d.Branch.Stat
	}
	if d.Staged.Stat != "" {
		if stat != "" {
			stat += "\n"
		}
		stat += "Staged changes:\n" + d.Staged.Stat
	}
	parts := []ai.Part{
		{Kind: ai.PartFiles, Label: "changed files", Source: "git", Text: files.String()},
		{Kind: ai.PartDiffStat, Label: "diff statistics", Source: "git", Text: stat},
	}
	if d.Branch.Diff != "" {
		parts = append(parts, ai.Part{Kind: ai.PartDiff, Label: reviewBranchLabel, Source: "git", Text: d.Branch.Diff, Excluded: secretExclusions(d.Branch.Withheld)})
	}
	if d.Staged.Diff != "" {
		parts = append(parts, ai.Part{Kind: ai.PartDiff, Label: reviewStagedLabel, Source: "git", Text: d.Staged.Diff, Excluded: secretExclusions(d.Staged.Withheld)})
	}
	if d.Commits != "" {
		parts = append(parts, ai.Part{Kind: ai.PartCommits, Label: reviewCommitsLabel, Source: "git", Text: d.Commits})
	}
	if text := taskText(d.Task.Key, d.Task.Title, d.Task.Type, ""); text != "" {
		parts = append(parts, ai.Part{Kind: ai.PartTask, Label: "the branch's task", Source: d.Source, Text: text})
	}
	return ai.Context{Parts: parts, Targets: targets}, nil
}

// PartCap is the contract's: 64 KiB of the branch's changes, 32 KiB of the
// staged ones, 16 KiB of commits and 4 KiB of task.
func (reviewFeature) PartCap(p ai.Part) (total, perFile int) {
	switch p.Kind {
	case ai.PartDiff:
		if p.Label == reviewStagedLabel {
			return 32 << 10, 0
		}
		return 64 << 10, 0
	case ai.PartCommits:
		return 16 << 10, 0
	case ai.PartTask:
		return 4 << 10, 0
	}
	return 0, 0
}

func (reviewFeature) Task() string {
	return "Review the changes in the data blocks as a second reviewer: find bugs, security problems, missing tests and unclear code. " +
		"Give each finding a severity (high, medium, low or note), a one-line title and, when it helps, a detail that says why. " +
		`"file" is the number of a numbered target, a changed file, or 0 for the change as a whole; "line" is a line in that file's new version, or 0. ` +
		"summary is a short overall judgement. Report only what the changes show. An empty findings list is a valid answer."
}

func (reviewFeature) Answer() any { return &reviewAnswer{} }

func (reviewFeature) Example() string {
	return `{"summary": "The quota check is right; one error path is not tested.", "findings": [{"file": 1, "line": 14, "severity": "medium", "title": "The error from Reserve is ignored", "detail": "A failed reservation still schedules the request."}]}`
}

// Candidates makes none: a review posts nothing.
func (reviewFeature) Candidates(ai.Context, any) ([]ai.Candidate, []ai.Issue) { return nil, nil }

// Findings maps each finding's file index to its target. A finding with
// an index out of range, an unknown severity or a place past the 50th is
// dropped with one issue in agentflow's own words.
func (reviewFeature) Findings(c ai.Context, answer any) (string, []ai.Finding, []ai.Issue) {
	ans, ok := answer.(*reviewAnswer)
	if !ok {
		return "", nil, nil
	}
	var out []ai.Finding
	var issues []ai.Issue
	issue := func(code, message string, args ...any) {
		issues = append(issues, ai.Issue{Code: code, Field: "findings", Message: fmt.Sprintf(message, args...)})
	}
	for i, f := range ans.Findings {
		n := i + 1
		if i >= ai.MaxFindings {
			issue("too_many_findings", "Finding %d is past the %d agentflow keeps, so it is not shown.", n, ai.MaxFindings)
			continue
		}
		if f.File < 0 || f.File > len(c.Targets) {
			issue("unknown_target", "Finding %d named a file agentflow did not give, so it is not shown.", n)
			continue
		}
		severity := strings.ToLower(f.Severity)
		known := false
		for _, s := range severities {
			known = known || s == severity
		}
		if !known {
			issue("unknown_severity", "Finding %d has a severity that is not high, medium, low or note, so it is not shown.", n)
			continue
		}
		if f.Title == "" {
			issue("no_title", "Finding %d has no title, so it is not shown.", n)
			continue
		}
		out = append(out, ai.Finding{Severity: severity, Title: f.Title, Detail: f.Detail})
		if f.File > 0 {
			t := c.Targets[f.File-1]
			out[len(out)-1].Target = &t
			out[len(out)-1].Line = max(0, f.Line)
		}
	}
	return ans.Summary, out, issues
}
