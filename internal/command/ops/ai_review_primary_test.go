package ops_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aicompare"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command/commandtest"
	"github.com/Helms-AI/agentflow/internal/command/ops"
	"github.com/Helms-AI/agentflow/internal/config"
)

// Q1 (phase 11): in the primary checkout ai review, with --dry-run,
// --show-prompt and --send too, and agentflow_ai_review are refused
// primary_checkout before anything is sent. The worktree still reviews.
func TestPrimaryCheckoutRefusesReview(t *testing.T) {
	r := newReviewOps(t, config.Autonomy{Local: config.Auto, Remote: config.Auto, Actions: map[string]config.Level{ops.ActionReview: config.Auto}})
	primary := filepath.Dir(strings.TrimSpace(gitOut(t, r.wt, "rev-parse", "--path-format=absolute", "--git-common-dir")))
	stage(t, primary, "main.txt", "on main\n")
	a, err := app.Open(t.Context(), primary, "claude")
	if err != nil {
		t.Fatal(err)
	}
	cs, _ := aiTool(t, a, "agentflow_ai_review")
	for _, in := range []map[string]any{{"with": "reviewer", "dry_run": true}, {"with": "reviewer"}} {
		if text, isErr := callText(t, cs, "agentflow_ai_review", in); !isErr || !strings.Contains(text, "(primary_checkout)") || !strings.Contains(text, primaryFix) {
			t.Errorf("agentflow_ai_review %v: %s", in, text)
		}
	}
	env := &commandtest.Env{App: a, Answer: true}
	_, inv := recording()
	person(t)
	for _, args := range [][]string{
		{"ai", "review", "--with", "reviewer", "--dry-run"},
		{"ai", "review", "--with", "reviewer", "--dry-run", "--show-prompt"},
		{"ai", "review", "--with", "reviewer", "--yes"},
		{"ai", "review", "--with", "reviewer", "--send", "--yes"},
		{"ai", "review", "--with", "reviewer", "--json"},
	} {
		err := taskRun(t, env, inv, args...)
		if err == nil {
			t.Errorf("%v: not refused", args)
			continue
		}
		if code, fix := aiCode(t, err); code != aisession.RefusePrimaryCheckout || !strings.Contains(fix, primaryFix) {
			t.Errorf("%v: %s (%s)", args, code, fix)
		}
	}
	if n := r.prompts(t); n != 0 {
		t.Errorf("%d prompts were sent", n)
	}
	// The worktree is not refused.
	cw, _ := aiTool(t, r.a, "agentflow_ai_review")
	if text, _ := callText(t, cw, "agentflow_ai_review", map[string]any{"with": "reviewer", "dry_run": true}); strings.Contains(text, "primary_checkout") {
		t.Errorf("the worktree was refused: %s", text)
	}
}

// Q1 leaves ai compare as it is: its dry run in the primary checkout
// returns the plan.
func TestPrimaryCheckoutStillCompares(t *testing.T) {
	f, _ := compareFixture(t)
	if !ai.InPrimaryCheckout(t.Context(), f.dir) {
		t.Fatal("the fixture is not a primary checkout")
	}
	a, err := app.Open(t.Context(), f.dir, "claude")
	if err != nil {
		t.Fatal(err)
	}
	cs, _ := aiTool(t, a, "agentflow_ai_compare")
	text, isErr := callText(t, cs, "agentflow_ai_compare", map[string]any{"harnesses": []string{"editor", "editor2"}, "prompt": "Add a greeting", "dry_run": true})
	var plan aicompare.Plan
	if isErr || json.Unmarshal([]byte(text), &plan) != nil || len(plan.Runs) != 2 {
		t.Fatalf("compare dry run in the primary checkout: %s", text)
	}
}
