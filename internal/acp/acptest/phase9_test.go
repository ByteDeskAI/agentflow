package acptest_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/boundary"
)

var severities = []string{"high", "medium", "low", "note"}

func reviewAnswer(t *testing.T, s *session, mode string) acptest.ReviewAnswer {
	t.Helper()
	resp, err := s.promptText(t, s.start(t), "agentflow-draft v1 feature=review\nReview the change.")
	if err != nil || resp.StopReason != acp.StopEndTurn {
		t.Fatalf("%s: prompt %+v %v", mode, resp, err)
	}
	var a acptest.ReviewAnswer
	if err := json.Unmarshal([]byte(strings.Join(s.chunks(), "")), &a); err != nil {
		t.Fatalf("%s: the answer is not one JSON object: %v", mode, err)
	}
	return a
}

func TestReviewMode(t *testing.T) {
	a := reviewAnswer(t, launch(t, acptest.SessionModeScripts["review"](), nil), "review")
	if a.Summary == "" || len(a.Findings) != 2 {
		t.Fatalf("%+v", a)
	}
	var byFile, whole int
	for _, f := range a.Findings {
		if !slices.Contains(severities, f.Severity) || f.Title == "" {
			t.Errorf("finding %+v", f)
		}
		if f.File > 0 {
			byFile++
		} else {
			whole++
		}
	}
	if byFile != 1 || whole != 1 {
		t.Errorf("%d by file index, %d for the whole change", byFile, whole)
	}
}

func TestReviewInvalidMode(t *testing.T) {
	a := reviewAnswer(t, launch(t, acptest.SessionModeScripts["review-invalid"](), nil), "review-invalid")
	if len(a.Findings) != 51 {
		t.Fatalf("%d findings", len(a.Findings))
	}
	var outOfRange, unknown bool
	for _, f := range a.Findings {
		outOfRange = outOfRange || f.File > 50
		unknown = unknown || !slices.Contains(severities, f.Severity)
	}
	if !outOfRange || !unknown {
		t.Errorf("out of range %v, unknown severity %v", outOfRange, unknown)
	}
}

// compare-edit writes notes.txt itself, with no fs/write_text_file, and
// reports the edit without asking.
func TestCompareEditMode(t *testing.T) {
	s := launch(t, acptest.SessionModeScripts["compare-edit"](), nil)
	resp, err := s.prompt(t, s.start(t))
	if err != nil || resp.StopReason != acp.StopEndTurn {
		t.Fatalf("prompt: %+v %v", resp, err)
	}
	b, err := os.ReadFile(filepath.Join(s.worktree, "notes.txt"))
	if err != nil || string(b) != "hello\n"+acptest.CompareEditLine {
		t.Fatalf("notes.txt %q %v", b, err)
	}
	s.host.mu.Lock()
	methods := slices.Clone(s.host.methods)
	var edit *acp.ToolCall
	for _, u := range s.host.updates {
		if u.Update.ToolCall != nil && u.Update.ToolCall.Kind == acp.ToolEdit {
			edit = u.Update.ToolCall
		}
	}
	s.host.mu.Unlock()
	if len(methods) != 0 {
		t.Errorf("the fake asked %v", methods)
	}
	if edit == nil || len(edit.Locations) != 1 || edit.Locations[0].Path != filepath.Join(s.worktree, "notes.txt") {
		t.Errorf("edit tool call %+v", edit)
	}
	entries, err := acptest.ReadLog(s.log)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(entries, func(e acptest.LogEntry) bool { return e.Wrote != "" && !e.Skipped && e.Code == 0 }) {
		t.Errorf("no write in the log: %+v", entries)
	}
}

// An AppendFile step never writes outside the worktree.
func TestAppendFileStaysInTheWorktree(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "x.txt")
	s := launch(t, &acptest.SessionScript{Steps: []acptest.Step{
		{AppendFile: &acptest.AppendFile{Path: outside, Text: "pwned\n"}},
		{AppendFile: &acptest.AppendFile{Path: "{cwd}/../escape.txt", Text: "pwned\n"}},
		{Stop: acp.StopEndTurn},
	}}, nil)
	if _, err := s.prompt(t, s.start(t)); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{outside, filepath.Join(filepath.Dir(s.worktree), "escape.txt")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s was written (%v)", p, err)
		}
	}
	entries, _ := acptest.ReadLog(s.log)
	skipped := 0
	for _, e := range entries {
		if e.Wrote != "" && e.Skipped {
			skipped++
		}
	}
	if skipped != 2 {
		t.Errorf("%d writes skipped: %+v", skipped, entries)
	}
}

func TestDelegateDemoMode(t *testing.T) {
	script := acptest.SessionModeScripts["delegate-demo"]()
	script.Home = "/src/home"
	s := launch(t, script, nil)
	resp, err := s.prompt(t, s.start(t))
	if err != nil || resp.StopReason != acp.StopEndTurn {
		t.Fatalf("prompt: %+v %v", resp, err)
	}
	asks := s.asks(t)
	want := []string{acp.MethodReadTextFile, acp.MethodWriteTextFile, acp.MethodTerminalCreate, acp.MethodTerminalCreate}
	if len(asks) != len(want) {
		t.Fatalf("asks %+v", asks)
	}
	for i, w := range want {
		if asks[i].Asked != w {
			t.Errorf("ask %d: %+v, want %s", i, asks[i], w)
		}
	}
	if asks[2].ErrData != "agentflow_in_session" {
		t.Errorf("agentflow delegate: %+v", asks[2])
	}
	s.host.mu.Lock()
	methods := slices.Clone(s.host.methods)
	s.host.mu.Unlock()
	if !slices.Contains(methods, acp.MethodTerminalCreate+" agentflow delegate --repo x y") ||
		!slices.Contains(methods, acp.MethodTerminalCreate+" git -C /src/home commit -m chore: write home") {
		t.Errorf("terminals %q", methods)
	}
}

// --log's start entry carries the AGENTFLOW_SESSION_REPO value.
func TestLogSessionRepo(t *testing.T) {
	if acptest.SessionRepoEnv != boundary.SessionEnv {
		t.Fatalf("SessionRepoEnv = %q", acptest.SessionRepoEnv)
	}
	repo := filepath.Join(t.TempDir(), "repo", ".git")
	s := launchEnv(t, acptest.SessionModeScripts["compare-edit"](), nil, []string{boundary.SessionEnv + "=" + repo})
	s.start(t) // the fake logs its start entry before it answers
	entries, err := acptest.ReadLog(s.log)
	if err != nil || len(entries) == 0 {
		t.Fatalf("log %+v %v", entries, err)
	}
	if entries[0].SessionRepo != repo {
		t.Errorf("session_repo %q, want %q", entries[0].SessionRepo, repo)
	}
	// Without the variable, no session_repo.
	s = launch(t, acptest.SessionModeScripts["compare-edit"](), nil)
	if _, err := s.prompt(t, s.start(t)); err != nil {
		t.Fatal(err)
	}
	if entries, _ := acptest.ReadLog(s.log); len(entries) == 0 || entries[0].SessionRepo != "" {
		t.Errorf("entries %+v", entries)
	}
}
