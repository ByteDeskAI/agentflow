package features

import (
	"context"
	"fmt"
	"strings"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/app"
)

// The eod feature: one progress note per task with commits in the window,
// as the input of one eod.post. The harness names a task only by the number
// agentflow gave it, and the candidate posts nothing until someone runs it.

func init() { ai.Register(eodFeature{}) }

type eodFeature struct{}

type eodAnswer struct {
	Notes []eodNote `json:"notes"`
}

type eodNote struct {
	Task int    `json:"task"`
	Note string `json:"note" draft:"max=200,line"` // ai.MaxNote
}

func (eodFeature) ID() ai.FeatureID { return ai.FeatureEOD }

func (eodFeature) Gather(ctx context.Context, a *app.App, r ai.Request) (ai.Context, error) {
	d, err := a.EODDraftContext(ctx, r.Since)
	if err != nil {
		return ai.Context{}, err
	}
	c := ai.Context{Feature: ai.FeatureEOD}
	for i, t := range d.Tasks {
		n := i + 1
		c.Targets = append(c.Targets, ai.Target{Index: n, Kind: "task", ID: t.Key, Label: t.Key})
		c.Parts = append(c.Parts, ai.Part{Kind: ai.PartCommits, Label: fmt.Sprintf("commits of task %d", n), Source: "git", Text: reportList("", t.Subjects)})
	}
	return c, nil
}

// PartCap is the feature table's: 8 KiB of commits per task.
func (eodFeature) PartCap(p ai.Part) (total, perFile int) {
	if p.Kind == ai.PartCommits {
		return 8 << 10, 0
	}
	return 0, 0
}

func (eodFeature) Task() string {
	return `Write one end-of-day progress note for each numbered target, a task, from the commit subjects in its data block.
Answer {"notes": [{"task": 1, "note": "..."}]}: at most one note per task, by its number. Leave out a task you cannot say anything about.
A note is one line of at most 200 characters for the task's watchers. Say only what the commits show. Mention nobody with @ and add no links.`
}

func (eodFeature) Answer() any { return &eodAnswer{} }

func (eodFeature) Example() string {
	return `{"notes": [{"task": 1, "note": "Added the quota limit and its tests."}]}`
}

func (eodFeature) Candidates(c ai.Context, answer any) ([]ai.Candidate, []ai.Issue) {
	ans, ok := answer.(*eodAnswer)
	if !ok {
		return nil, nil
	}
	var issues []ai.Issue
	notes, seen := map[int]string{}, map[int]bool{}
	for _, n := range ans.Notes {
		// Issues hold agentflow's words and numbers, never the model's.
		switch {
		case n.Task < 1 || n.Task > len(c.Targets):
			issues = append(issues, ai.Issue{Code: "unknown_target", Field: "task", Message: "The answer has a note for a task number agentflow did not give."})
		case seen[n.Task]:
			issues = append(issues, ai.Issue{Code: "duplicate_target", Field: "task", Message: fmt.Sprintf("The answer has two notes for task %d; only the first counts.", n.Task)})
		case strings.TrimSpace(n.Note) == "":
			seen[n.Task] = true
			issues = append(issues, ai.Issue{Code: "empty_note", Field: "note", Message: fmt.Sprintf("The note for task %d is empty.", n.Task)})
		default:
			seen[n.Task], notes[n.Task] = true, strings.TrimSpace(n.Note)
		}
	}
	if len(notes) == 0 {
		return nil, append(issues, ai.Issue{Code: "no_notes", Message: "The answer had no note to post."})
	}
	input := map[string]string{}
	cli := []string{"agentflow", "eod", "post"}
	var fields []ai.Field
	// In target order, so the command and the review list the tasks alike.
	for _, t := range c.Targets {
		note, ok := notes[t.Index]
		if !ok {
			continue
		}
		input[t.ID] = note
		cli = append(cli, t.ID+"="+note)
		fields = append(fields, ai.Field{Name: "note", Label: "Note for " + t.ID, Value: note})
	}
	return []ai.Candidate{{
		Operation: "eod.post", Tool: "agentflow_eod_post", Input: inputJSON(map[string]any{"notes": input}),
		CLI: cli, Fields: fields,
	}}, issues
}
