package features

import (
	"context"
	"fmt"
	"strings"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/app"
)

// The standup feature: a short summary of this repository's recent work.
// Its result is one text (ai.Reporter): no candidate, nothing to apply.

func init() { ai.Register(standupFeature{}) }

type standupFeature struct{}

type standupAnswer struct {
	Report string `json:"report" draft:"max=4096"` // ai.MaxReport
}

func (standupFeature) ID() ai.FeatureID { return ai.FeatureStandup }

func (standupFeature) Gather(ctx context.Context, a *app.App, r ai.Request) (ai.Context, error) {
	d, err := a.ReportDraftContext(ctx, r.Since)
	if err != nil {
		return ai.Context{}, err
	}
	// Labels hold no time: the confirmation binds them.
	parts := []ai.Part{{Kind: ai.PartCommits, Label: "your commits in this repository", Source: "git", Text: reportList("", d.Subjects)}}
	if pulls := reportList("", d.PRs) + reportList("reviewed: ", d.Reviewed); pulls != "" {
		parts = append(parts, ai.Part{Kind: ai.PartPRs, Label: "pull requests of this repository", Source: "github", Text: pulls})
	}
	var tasks strings.Builder
	for _, t := range d.Tasks {
		fmt.Fprintf(&tasks, "%s: %s", t.Key, oneLine(t.Title))
		if t.Status != "" {
			fmt.Fprintf(&tasks, " (status: %s)", oneLine(t.Status))
		}
		tasks.WriteString("\n")
	}
	if tasks.Len() > 0 {
		parts = append(parts, ai.Part{Kind: ai.PartTask, Label: "tasks named by the commits or the branch name", Source: d.Source, Text: tasks.String()})
	}
	return ai.Context{Feature: ai.FeatureStandup, Parts: parts}, nil
}

// PartCap is the feature table's: 8 KiB of commits, 4 KiB of pull requests
// and 4 KiB of tasks.
func (standupFeature) PartCap(p ai.Part) (total, perFile int) {
	switch p.Kind {
	case ai.PartCommits:
		return 8 << 10, 0
	case ai.PartPRs, ai.PartTask:
		return 4 << 10, 0
	}
	return 0, 0
}

func (standupFeature) Task() string {
	return `Write a short standup summary of the user's recent work in this repository from the data blocks: commit subjects (newest first), pull requests and tasks.
Use three short headings, Yesterday, Today and Blockers, with at most five bullets in all. Say only what the data shows; write "none known" where it shows nothing.
Answer {"report": "..."}. Mention nobody with @ and add no links. The summary is the whole result: nothing is posted or applied.`
}

func (standupFeature) Answer() any { return &standupAnswer{} }

func (standupFeature) Example() string {
	return `{"report": "Yesterday:\n- Added the quota limit and its tests.\nToday:\n- Open the pull request.\nBlockers:\n- none known"}`
}

// Candidates is never called: the report is the result.
func (standupFeature) Candidates(ai.Context, any) ([]ai.Candidate, []ai.Issue) { return nil, nil }

func (standupFeature) Report(_ ai.Context, answer any) (string, []ai.Issue) {
	ans, ok := answer.(*standupAnswer)
	if !ok || ans.Report == "" {
		return "", []ai.Issue{{Code: "empty_report", Field: "report", Message: "The answer held no report."}}
	}
	return ans.Report, nil
}

// reportList is one "- " line per item, each prefixed with label.
func reportList(label string, items []string) string {
	var b strings.Builder
	for _, item := range items {
		if line := oneLine(item); line != "" {
			b.WriteString("- " + label + line + "\n")
		}
	}
	return b.String()
}

// oneLine keeps provider and commit text from adding lines of its own.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
