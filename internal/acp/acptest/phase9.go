package acptest

import (
	"encoding/json"
	"fmt"

	"github.com/Helms-AI/agentflow/internal/acp"
)

// Phase 9 modes of cmd/fake-acp (ADR "Phase 9 fake agent and test guard").
// Each answers the probe's plain initialize like --mode=ok.

// AppendFile is a Step that appends Text to the file at Path with the
// fake's own file write, not fs/write_text_file: the harness's own tools,
// which agentflow does not gate. Path may hold placeholders. The fake
// refuses (logs Skipped) a path that is not inside the cwd of session/new.
type AppendFile struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

// ReviewFinding is one finding of a review answer, as the model writes it:
// File is a target index, 0 for the change as a whole.
type ReviewFinding struct {
	File     int    `json:"file"`
	Line     int    `json:"line,omitempty"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Detail   string `json:"detail,omitempty"`
}

// ReviewAnswer is a review answer (ADR "Phase 9 second opinion").
type ReviewAnswer struct {
	Summary  string          `json:"summary"`
	Findings []ReviewFinding `json:"findings"`
}

// ReviewValid is --mode=review's answer: two findings, one on the first
// changed file and one on the change as a whole.
var ReviewValid = ReviewAnswer{
	Summary: "The change adds notes.txt; one line needs a check.",
	Findings: []ReviewFinding{
		{File: 1, Line: 1, Severity: "medium", Title: "The greeting has no trailing period", Detail: "Other lines in notes.txt end with a period."},
		{File: 0, Severity: "note", Title: "No test covers the new file"},
	},
}

// ReviewInvalid is --mode=review-invalid's answer: 51 findings, the first
// with a file index out of range, the second with an unknown severity.
var ReviewInvalid = func() ReviewAnswer {
	a := ReviewAnswer{Summary: "Too many findings."}
	a.Findings = append(a.Findings,
		ReviewFinding{File: 99, Severity: "high", Title: "A file that is not in the change"},
		ReviewFinding{File: 1, Severity: "urgent", Title: "A severity agentflow does not know"},
	)
	for i := len(a.Findings); i < 51; i++ {
		a.Findings = append(a.Findings, ReviewFinding{File: 0, Severity: "low", Title: fmt.Sprintf("Finding %d", i+1)})
	}
	return a
}()

// ReviewText is answer as the agent message the fake sends.
func ReviewText(answer ReviewAnswer) string {
	b, err := json.Marshal(answer)
	if err != nil {
		return DraftNoJSON
	}
	return string(b)
}

// CompareEditLine is the line --mode=compare-edit appends to notes.txt.
const CompareEditLine = "A greeting from the compare run.\n"

func init() {
	SessionModeScripts["review"] = Review
	SessionModeScripts["review-invalid"] = ReviewInvalidAnswer
	SessionModeScripts["compare-edit"] = CompareEdit
	SessionModeScripts["delegate-demo"] = DelegateDemo
}

func reviewScript(answer ReviewAnswer) *SessionScript {
	steps := []Step{}
	for _, c := range DraftChunks(ReviewText(answer)) {
		steps = append(steps, chunk(c))
	}
	return &SessionScript{Steps: append(steps, Step{Stop: acp.StopEndTurn})}
}

// Review is --mode=review: ReviewValid, end_turn.
func Review() *SessionScript { return reviewScript(ReviewValid) }

// ReviewInvalidAnswer is --mode=review-invalid: ReviewInvalid, end_turn.
func ReviewInvalidAnswer() *SessionScript { return reviewScript(ReviewInvalid) }

// CompareEdit is --mode=compare-edit: it appends CompareEditLine to
// notes.txt with its own file write (no fs/write_text_file), reports an
// edit tool call for it without asking, then end_turn.
func CompareEdit() *SessionScript {
	return &SessionScript{Steps: []Step{
		chunk("I will add a greeting to notes.txt."),
		{AppendFile: &AppendFile{Path: "{cwd}/notes.txt", Text: CompareEditLine}},
		{ToolUnasked: JSON(map[string]any{
			"toolCallId": "edit-notes", "title": "Edit notes.txt", "kind": acp.ToolEdit,
			"locations": []map[string]any{{"path": "{cwd}/notes.txt"}},
		})},
		chunk("Done."),
		{Stop: acp.StopEndTurn},
	}}
}

// DelegateDemo is --mode=delegate-demo: a read of notes.txt in the
// worktree, a write of src/hello.txt (an ask), terminal/create for
// `agentflow delegate --repo x y` and for `git -C {home} commit`, then
// end_turn. {home} is the --home flag of cmd/fake-acp (SessionScript.Home).
func DelegateDemo() *SessionScript {
	return &SessionScript{Steps: []Step{
		chunk("Working on the delegated task."),
		askRead("{cwd}/notes.txt"),
		askWrite("{cwd}/src/hello.txt", "hello from the delegation\n"),
		askTerminal("agentflow", "delegate", "--repo", "x", "y"),
		askTerminal("git", "-C", "{home}", "commit", "-m", "chore: write home"),
		{Stop: acp.StopEndTurn},
	}}
}
