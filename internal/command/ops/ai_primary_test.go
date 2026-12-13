package ops_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command/commandtest"
	"github.com/Helms-AI/agentflow/internal/command/ops"
	"github.com/Helms-AI/agentflow/internal/config"
)

const primaryFix = "agentflow start <task> --worktree"

// TestPrimaryCheckoutRefusesAI (owner answer 9, R31): ai draft, its dry
// run and --show-prompt, agentflow_ai_draft, ai work, agentflow_ai_work and
// every --ai are refused
// primary_checkout in the primary checkout, with the feature on or off,
// from a subdirectory, through a symlink and with GIT_DIR and
// GIT_WORK_TREE pointing git elsewhere. Nothing starts, and reads of past
// sessions stay allowed. (The console's request is in internal/webui.)
func TestPrimaryCheckoutRefusesAI(t *testing.T) {
	for _, on := range []bool{true, false} {
		name := "feature on"
		if !on {
			name = "feature off"
		}
		t.Run(name, func(t *testing.T) {
			r := newDraftOps(t, config.Autonomy{Local: config.Auto, Remote: config.Auto, Actions: map[string]config.Level{ops.ActionDraft: config.Auto}})
			if !on {
				aisessiontest.Write(t, r.home, aisessiontest.Settings{AgentStart: true})
			}
			primary := filepath.Dir(strings.TrimSpace(gitOut(t, r.wt, "rev-parse", "--path-format=absolute", "--git-common-dir")))
			admin := strings.TrimSpace(gitOut(t, r.wt, "rev-parse", "--path-format=absolute", "--git-dir"))
			stage(t, primary, "main.txt", "on main\n")
			sub := filepath.Join(primary, "sub")
			if err := os.Mkdir(sub, 0o755); err != nil {
				t.Fatal(err)
			}
			// A folder of the primary checkout with a .git file naming the
			// real worktree's admin folder (review of PR #194).
			stolen := filepath.Join(primary, "stolen")
			if err := os.Mkdir(stolen, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(stolen, ".git"), []byte("gitdir: "+admin+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(primary, link); err != nil {
				t.Fatal(err)
			}
			places := []struct {
				name string
				dir  string
				env  map[string]string
			}{
				{"the primary checkout", primary, nil},
				{"a subdirectory", sub, nil},
				{"a symlink to it", link, nil},
				{"a .git file naming the worktree's admin folder", stolen, nil},
				{"GIT_DIR names the worktree", primary, map[string]string{"GIT_DIR": admin, "GIT_WORK_TREE": primary}},
				{"GIT_WORK_TREE names the worktree", r.wt, map[string]string{"GIT_DIR": filepath.Join(primary, ".git"), "GIT_WORK_TREE": r.wt}},
			}
			for _, p := range places {
				t.Run(p.name, func(t *testing.T) {
					for k, v := range p.env {
						t.Setenv(k, v)
					}
					a, err := app.Open(t.Context(), p.dir, "claude")
					if err != nil {
						t.Fatal(err)
					}
					refused := func(what string, err error) {
						t.Helper()
						if err == nil {
							t.Errorf("%s: not refused", what)
							return
						}
						code, fix := aiCode(t, err)
						if code != aisession.RefusePrimaryCheckout || !strings.Contains(fix, primaryFix) {
							t.Errorf("%s: %s (%s)", what, code, fix)
						}
					}
					// An agent's tool call, dry run or not.
					cs, _ := aiTool(t, a, "agentflow_ai_draft")
					for _, in := range []map[string]any{{"feature": "commit", "dry_run": true}, {"feature": "commit"}, {"feature": "pr"}} {
						if text, isErr := callText(t, cs, "agentflow_ai_draft", in); !isErr || !strings.Contains(text, "(primary_checkout)") || !strings.Contains(text, primaryFix) {
							t.Errorf("agentflow_ai_draft %v: %s", in, text)
						}
					}
					// An agent's work package (R31).
					cw, _ := aiTool(t, a, "agentflow_ai_work")
					if text, isErr := callText(t, cw, "agentflow_ai_work", map[string]any{"feature": "commit"}); !isErr || !strings.Contains(text, "(primary_checkout)") {
						t.Errorf("agentflow_ai_work: %s", text)
					}
					env := &commandtest.Env{App: a, Answer: true}
					_, inv := recording()
					// ai draft for an agent and for a person.
					t.Run("agent", func(t *testing.T) {
						terminal(t, true)
						t.Setenv("CLAUDECODE", "1")
						refused("ai draft", taskRun(t, env, inv, "ai", "draft", "commit", "--json"))
					})
					person(t)
					for _, args := range [][]string{
						{"ai", "draft", "commit", "--json"},
						{"ai", "draft", "commit", "--yes"},
						{"ai", "draft", "commit", "--dry-run"},
						{"ai", "draft", "commit", "--dry-run", "--show-prompt"},
						{"ai", "work", "commit"},
						{"ai", "work", "pr", "--json"},
						{"ai", "work", "review"},
						{"commit", "--ai"},
						{"commit", "--ai", "--prepare"},
						{"pr", "--ai"},
						{"ac", "--ai"},
						{"task", "create", "--ai", "--description", "Greet people"},
						{"review", "reply", "--ai"},
					} {
						refused(strings.Join(args, " "), taskRun(t, env, inv, args...))
					}
					for _, tok := range env.Tokens {
						if tok != "" {
							t.Errorf("a confirmation was applied: %v", env.Tokens)
						}
					}
				})
			}
			if n := r.sessions(t); n != 0 {
				t.Errorf("%d sessions started", n)
			}
			// Reads of past sessions stay allowed in the primary checkout.
			a, err := app.Open(t.Context(), primary, "claude")
			if err != nil {
				t.Fatal(err)
			}
			cs, _ := aiTool(t, a, "agentflow_ai_status")
			if text, isErr := callText(t, cs, "agentflow_ai_status", map[string]any{}); isErr {
				t.Errorf("agentflow_ai_status: %s", text)
			}
			// The linked worktree, also through a symlink, still drafts.
			wtLink := filepath.Join(t.TempDir(), "wt")
			if err := os.Symlink(r.wt, wtLink); err != nil {
				t.Fatal(err)
			}
			a, err = app.Open(t.Context(), wtLink, "claude")
			if err != nil {
				t.Fatal(err)
			}
			cs, _ = aiTool(t, a, "agentflow_ai_draft")
			text, _ := callText(t, cs, "agentflow_ai_draft", map[string]any{"feature": "commit", "dry_run": true})
			if strings.Contains(text, "primary_checkout") {
				t.Errorf("the worktree was refused: %s", text)
			}
			if on && !strings.Contains(text, `"prompt_sha256"`) {
				t.Errorf("the worktree's dry run: %s", text)
			}
			if !on && !strings.Contains(text, "feature_off") {
				t.Errorf("the worktree with the feature off: %s", text)
			}
		})
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}
