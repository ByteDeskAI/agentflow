package ops_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/command/ops"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
)

// newReviewOps is a worktree with a staged change, a home whose
// ai.features.review.harnesses lists the fake agent "reviewer" (playing
// --mode=review), and the real Manager hosting detached sessions in the
// test process. No draft feature is on.
func newReviewOps(t *testing.T, autonomy config.Autonomy) *draftOps {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent is a /bin/sh wrapper")
	}
	resetFake(t)
	bin, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "fake.log")
	args := acptest.Install(t, bin, "fake-review", acptest.Script{Session: acptest.Review(), Log: log})
	home := aisessiontest.Home(t, aisessiontest.Settings{AgentStart: true, Autonomy: autonomy,
		Features:  config.UserAIFeatures{Review: config.UserAIReview{Harnesses: []string{"reviewer"}}},
		Overrides: map[string]harnessdef.Definition{"reviewer": {Name: "Reviewer", Command: "fake-review", Args: args}}}, bin)
	aisessiontest.Ready(t, home, "reviewer")
	wt, _ := aisessiontest.Worktree(t)
	detach, d := aisessiontest.InProcessDetach(t)
	oldOptions := ops.AIOptions
	ops.AIOptions = func(a *app.App) aisession.Options {
		o := ops.AISessionOptions(a)
		o.Detach = detach
		return o
	}
	t.Cleanup(func() { ops.AIOptions = oldOptions })
	old := app.NewAIManager
	app.NewAIManager = aisession.NewManager
	t.Cleanup(func() { app.NewAIManager = old })
	stage(t, wt, "notes.txt", "hello\n")
	a, err := app.Open(t.Context(), wt, "claude")
	if err != nil {
		t.Fatal(err)
	}
	d.Use(aisession.NewManager(ops.AIOptions(a)))
	return &draftOps{home: home, wt: wt, log: log, a: a, d: d}
}

func (r *draftOps) prompts(t *testing.T) int {
	t.Helper()
	entries, err := acptest.ReadLog(r.log)
	if err != nil {
		return 0
	}
	return len(acptest.Prompts(entries))
}

// An agent's review always needs the person's confirmation, under every
// autonomy level; the dry run and the first call send nothing; the
// confirmed call returns findings and no candidate, and the worktree is
// unchanged.
func TestReviewToolNeedsConfirmation(t *testing.T) {
	r := newReviewOps(t, config.Autonomy{Local: config.Auto, Remote: config.Auto, Actions: map[string]config.Level{ops.ActionReview: config.Auto}})
	before := status(t, r.wt)
	cs, _ := aiTool(t, r.a, "agentflow_ai_review")

	text, isErr := callText(t, cs, "agentflow_ai_review", map[string]any{"with": "reviewer", "dry_run": true})
	var m ai.Manifest
	if isErr || json.Unmarshal([]byte(text), &m) != nil || m.Feature != ai.FeatureReview || m.Harness != "reviewer" || m.PromptSHA256 == "" {
		t.Fatalf("dry run: %s", text)
	}
	if strings.Contains(text, "hello") {
		t.Errorf("the manifest holds the diff: %s", text)
	}
	text, isErr = callText(t, cs, "agentflow_ai_review", map[string]any{"with": "reviewer"})
	if isErr || !strings.Contains(text, `"needs_confirmation"`) {
		t.Fatalf("first call: %s", text)
	}
	var pending struct {
		Token   string      `json:"confirm_token"`
		Summary ai.Manifest `json:"summary"`
	}
	if err := json.Unmarshal([]byte(text), &pending); err != nil || pending.Token == "" || pending.Summary.PromptSHA256 != m.PromptSHA256 {
		t.Fatalf("pending: %s", text)
	}
	if n := r.sessions(t); n != 0 || r.prompts(t) != 0 {
		t.Fatalf("%d sessions before the confirmation", n)
	}
	text, isErr = callText(t, cs, "agentflow_ai_review", map[string]any{"with": "reviewer", "confirm_token": pending.Token})
	var d ai.Draft
	if isErr || json.Unmarshal([]byte(text), &d) != nil || d.State != ai.DraftReady || len(d.Findings) != 2 || len(d.Candidates) != 0 {
		t.Fatalf("confirmed call: %s", text)
	}
	if got := status(t, r.wt); got != before {
		t.Errorf("the review changed the worktree:\n%s", got)
	}
}

// The tool's input names the harness and nothing else that chooses where
// data goes or what runs; a harness that is not listed, or an empty list,
// is refused before anything is gathered or sent.
func TestReviewToolInputsAndRefusals(t *testing.T) {
	r := newReviewOps(t, config.Autonomy{})
	_, spec := aiTool(t, r.a, "agentflow_ai_review")
	raw, _ := json.Marshal(spec.InputSchema)
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	var got []string
	for k := range schema.Properties {
		got = append(got, k)
	}
	slices.Sort(got)
	if want := []string{"confirm_token", "dry_run", "hint", "with"}; !slices.Equal(got, want) {
		t.Errorf("properties %v, want %v", got, want)
	}
	cs, _ := aiTool(t, r.a, "agentflow_ai_review")
	if text, isErr := callText(t, cs, "agentflow_ai_review", map[string]any{"with": "claude-acp"}); !isErr || !strings.Contains(text, "review_harness_off") {
		t.Errorf("a harness not listed: %s", text)
	}
	// ai draft review is refused: only ai review names a harness.
	cs2, _ := aiTool(t, r.a, "agentflow_ai_draft")
	if text, isErr := callText(t, cs2, "agentflow_ai_draft", map[string]any{"feature": "review"}); !isErr || !strings.Contains(text, "usage") || !strings.Contains(text, "ai review --with") {
		t.Errorf("ai draft review: %s", text)
	}
	aisessiontest.Write(t, r.home, aisessiontest.Settings{AgentStart: true,
		Overrides: map[string]harnessdef.Definition{"reviewer": {Name: "Reviewer", Command: "fake-review"}}})
	a, err := app.Open(t.Context(), r.wt, "claude")
	if err != nil {
		t.Fatal(err)
	}
	cs, _ = aiTool(t, a, "agentflow_ai_review")
	if text, isErr := callText(t, cs, "agentflow_ai_review", map[string]any{"with": "reviewer"}); !isErr || !strings.Contains(text, "review_off") {
		t.Errorf("an empty list: %s", text)
	}
	if n := r.sessions(t); n != 0 || r.prompts(t) != 0 {
		t.Errorf("%d sessions, %d prompts", n, r.prompts(t))
	}
}

// confirmEnv records what the command passes to the confirmation flow and
// runs nothing.
type confirmEnv struct {
	a   *app.App
	yes []bool
}

func (e *confirmEnv) Open(context.Context) (*app.App, error) { return e.a, nil }
func (e *confirmEnv) Origin(*app.App) command.Origin         { return command.Origin{Source: "cli"} }
func (e *confirmEnv) Confirm(yes bool, _ func(string) (any, error)) error {
	e.yes = append(e.yes, yes)
	return nil
}
func (e *confirmEnv) Print(any, error) error { return nil }

// An agent's --yes is ignored: the confirmation flow gets no yes, and the
// agent is told so on standard error.
func TestReviewAgentYesIgnored(t *testing.T) {
	r := newReviewOps(t, config.Autonomy{})
	terminal(t, true)
	t.Setenv(app.SessionEnv, "")
	t.Setenv("CLAUDECODE", "1")
	env := &confirmEnv{a: r.a}
	inv := command.InvokerFunc(func(context.Context, *command.Call) (any, error) {
		t.Error("the command ran the operation outside the confirmation flow")
		return nil, nil
	})
	stderr := captureStderr(t, func() {
		if err := taskRun(t, env, inv, "ai", "review", "--with", "reviewer", "--yes", "--json"); err != nil {
			t.Error(err)
		}
	})
	if !slices.Equal(env.yes, []bool{false}) {
		t.Errorf("confirmation got yes %v", env.yes)
	}
	if !strings.Contains(stderr, "--yes is ignored for an agent") {
		t.Errorf("stderr %q", stderr)
	}
}

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	old := os.Stderr
	os.Stderr = f
	defer func() { os.Stderr = old }()
	fn()
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	return string(b)
}

// The console cannot ask for a review (R5): no console route names it.
func TestReviewNotFromConsole(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "webui", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("webui sources: %v", err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), `"ai.review"`) || strings.Contains(string(b), "agentflow_ai_review") {
			t.Errorf("%s names the review command", f)
		}
	}
}
