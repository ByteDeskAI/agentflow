package ops_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command/commandtest"
	"github.com/Helms-AI/agentflow/internal/command/ops"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/settings"
	"github.com/Helms-AI/agentflow/internal/webui"
)

// Only a person takes a harness off personal:ai.harnesses.disabled (R32):
// each surface must tell settings who asks.

const kimiOff = "ai:\n  harnesses:\n    disabled: [kimi]\n"

// harnessOff is a fixture whose personal file turns the harness kimi off.
func harnessOff(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	if err := os.WriteFile(filepath.Join(f.app.Home, "config.yml"), []byte(kimiOff), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

// atTerminal makes the test process a person's at a terminal. person() would
// skip here: goldentest.Isolate sets CODEX_THREAD_ID, and any CODEX_
// variable, even empty, counts as an agent. A skip would hide a broken
// person route, so this one fails instead.
func atTerminal(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "CODEX_") && name != "CODEX_HOME" {
			t.Setenv(name, "") // restores it after the test
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, name := range []string{"CLAUDECODE", "CLAUDE_CODE_SESSION_ID", "AGENTFLOW_CODEX_HOST_ACTIVE", app.SessionEnv} {
		t.Setenv(name, "")
	}
	if name := app.AgentEnvironment(); name != "" {
		t.Fatalf("the environment still looks like an agent's (%s)", name)
	}
	terminal(t, true)
}

func configCLI(t *testing.T, f *fixture, args ...string) error {
	t.Helper()
	_, inv := recording()
	return dispatch(t, &commandtest.Env{App: f.app, Answer: true}, inv, append([]string{"config"}, args...)...)
}

// refusedOnCLI runs a config command that must be refused needs_person and
// leave the personal file alone.
func refusedOnCLI(t *testing.T, f *fixture, args ...string) {
	t.Helper()
	before := personalFile(t, f)
	err := configCLI(t, f, args...)
	if err == nil || !strings.Contains(err.Error(), "(needs_person)") {
		t.Errorf("config %v: %v, want a needs_person refusal", args, err)
	}
	if got := personalFile(t, f); got != before {
		t.Errorf("config %v changed the personal file: %q", args, got)
	}
}

func TestConfigEnableHarnessCLI(t *testing.T) {
	for who, as := range map[string]func(t *testing.T){
		"an agent":      func(t *testing.T) { t.Setenv("CLAUDECODE", "1") },
		"no terminal":   func(t *testing.T) { terminal(t, false) },
		"an AI session": func(t *testing.T) { t.Setenv(app.SessionEnv, "ais_0123456789abcdef0123456789abcdef") },
	} {
		t.Run(who, func(t *testing.T) {
			f := harnessOff(t)
			atTerminal(t)
			// The person turns goose off too, so the last save is one that
			// an undo would take back by switching goose on.
			if err := configCLI(t, f, "set", "--yes", `ai.harnesses.disabled=["kimi","goose"]`); err != nil {
				t.Fatal(err)
			}
			as(t)
			refusedOnCLI(t, f, "set", "--yes", "ai.harnesses.disabled=[]")
			refusedOnCLI(t, f, "set", "--json", "--yes", "ai.harnesses.disabled=[]")
			refusedOnCLI(t, f, "set", "--yes", "--unset", "ai.harnesses.disabled")
			refusedOnCLI(t, f, "undo", "--yes")
			refusedOnCLI(t, f, "undo", "--json", "--yes")
		})
	}

	t.Run("a person", func(t *testing.T) {
		for _, form := range [][]string{{"--yes"}, {"--json"}} {
			f := harnessOff(t)
			atTerminal(t)
			if err := configCLI(t, f, append(append([]string{"set"}, form...), "ai.harnesses.disabled=[]")...); err != nil {
				t.Fatalf("set %v: %v", form, err)
			}
			if got := personalFile(t, f); strings.Contains(got, "kimi") {
				t.Fatalf("set %v left %q", form, got)
			}
			// Turn goose off, then undo: the undo switches it on.
			if err := configCLI(t, f, "set", "--yes", `ai.harnesses.disabled=["goose"]`); err != nil {
				t.Fatal(err)
			}
			if err := configCLI(t, f, append([]string{"undo"}, form...)...); err != nil {
				t.Fatalf("undo %v: %v", form, err)
			}
			if got := personalFile(t, f); strings.Contains(got, "goose") {
				t.Fatalf("undo %v left %q", form, got)
			}
		}
	})
}

// Every MCP call is an agent, even where the server's own process looks like
// a person's.
func TestConfigEnableHarnessMCP(t *testing.T) {
	f := harnessOff(t)
	atTerminal(t)
	if err := configCLI(t, f, "set", "--yes", `ai.harnesses.disabled=["kimi","goose"]`); err != nil {
		t.Fatal(err)
	}
	before := personalFile(t, f)
	for name, args := range map[string]map[string]any{
		"config.set":  {"edits": []any{map[string]any{"id": "personal:ai.harnesses.disabled", "op": "set", "value": []any{}}}},
		"config.undo": {},
	} {
		_, inv := recording()
		cs, tool := connectTool(t, lookup(t, name), f.app, inv)
		text, isErr := callText(t, cs, tool.Name, args)
		if !isErr || !strings.Contains(text, "(needs_person)") {
			t.Errorf("%s: error %v, %s", tool.Name, isErr, text)
		}
	}
	if got := personalFile(t, f); got != before {
		t.Errorf("an MCP call changed the personal file: %q", got)
	}
}

// A console request is a person's, whatever the daemon's process looks like.
func TestConfigEnableHarnessConsole(t *testing.T) {
	f := harnessOff(t)
	t.Setenv("CLAUDECODE", "1")
	terminal(t, false)
	call := webui.SettingsCall{Dir: f.dir}
	confirm := func(run func(token string) (any, error)) {
		t.Helper()
		out, err := run("")
		p, ok := out.(*app.Pending)
		if err != nil || !ok || p.Status != "needs_confirmation" {
			t.Fatalf("got %#v, %v; want needs_confirmation", out, err)
		}
		out, err = run(p.ConfirmToken)
		if _, ok := out.(settings.SaveResult); err != nil || !ok {
			t.Fatalf("got %#v, %v; want a save", out, err)
		}
	}
	save := func(value string) func(string) (any, error) {
		return func(token string) (any, error) {
			cs := settings.ChangeSet{Edits: []settings.Edit{{ID: "personal:ai.harnesses.disabled", Op: settings.OpSet, Value: []byte(value)}}}
			return ops.ConsoleSettingsForTest.Save(t.Context(), call, cs, token)
		}
	}

	confirm(save(`[]`))
	if got := personalFile(t, f); strings.Contains(got, "kimi") {
		t.Fatalf("save left %q", got)
	}
	confirm(save(`["goose"]`))
	confirm(func(token string) (any, error) {
		return ops.ConsoleSettingsForTest.Undo(t.Context(), call, settings.UndoRequest{}, token)
	})
	if got := personalFile(t, f); strings.Contains(got, "goose") {
		t.Fatalf("undo left %q", got)
	}
}

// Only a person adds or changes a harness override in the account's own home:
// each surface must keep that.

const (
	mineOverride  = "ai:\n  harnesses:\n    overrides:\n      mine:\n        command: my-agent\n"
	otherCommand  = `ai.harnesses.overrides={"mine":{"command":"other-agent"}}`
	otherOverride = `{"mine":{"command":"other-agent"}}`
)

// accountHarness is a fixture in the account's own home, reached through a
// link, whose personal file sets the harness mine. It changes a process-wide
// setting, so its tests do not run in parallel.
func accountHarness(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	account := t.TempDir()
	if err := os.Symlink(f.app.Home, filepath.Join(account, ".agentflow")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(config.OverrideAccountHome(account))
	if err := os.WriteFile(filepath.Join(f.app.Home, "config.yml"), []byte(mineOverride), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestConfigOverrideHarnessCLI(t *testing.T) {
	t.Run("an agent", func(t *testing.T) {
		f := accountHarness(t)
		atTerminal(t)
		// The person's own save, which an undo would take back.
		if err := configCLI(t, f, "set", "--yes", `ai.harnesses.overrides={"mine":{"command":"my-agent","args":["acp"]}}`); err != nil {
			t.Fatal(err)
		}
		t.Setenv("CLAUDECODE", "1")
		refusedOnCLI(t, f, "set", "--yes", otherCommand)
		refusedOnCLI(t, f, "set", "--json", "--yes", otherCommand)
		refusedOnCLI(t, f, "set", "--yes", "--unset", "ai.harnesses.overrides")
		refusedOnCLI(t, f, "undo", "--yes")

		// It may still offer a new harness that stays off.
		offer := `ai.harnesses.overrides={"mine":{"command":"my-agent","args":["acp"]},"offered":{"command":"offered-acp"}}`
		refusedOnCLI(t, f, "set", "--yes", offer)
		if err := configCLI(t, f, "set", "--yes", offer, `ai.harnesses.disabled=["offered"]`); err != nil {
			t.Fatalf("offer: %v", err)
		}
		if got := personalFile(t, f); !strings.Contains(got, "offered-acp") {
			t.Fatalf("offer left %q", got)
		}
		refusedOnCLI(t, f, "undo", "--yes")
	})

	t.Run("a person", func(t *testing.T) {
		f := accountHarness(t)
		atTerminal(t)
		if err := configCLI(t, f, "set", "--yes", otherCommand); err != nil {
			t.Fatal(err)
		}
		if err := configCLI(t, f, "undo", "--yes"); err != nil {
			t.Fatal(err)
		}
		if got := personalFile(t, f); !strings.Contains(got, "my-agent") {
			t.Fatalf("undo left %q", got)
		}
	})

	// A temporary home, as the demos use, is not covered.
	t.Run("another home", func(t *testing.T) {
		f := newFixture(t)
		t.Cleanup(config.OverrideAccountHome(t.TempDir()))
		t.Setenv("CLAUDECODE", "1")
		if err := configCLI(t, f, "set", "--yes", otherCommand); err != nil {
			t.Fatal(err)
		}
	})
}

func TestConfigOverrideHarnessMCP(t *testing.T) {
	f := accountHarness(t)
	atTerminal(t)
	before := personalFile(t, f)
	_, inv := recording()
	cs, tool := connectTool(t, lookup(t, "config.set"), f.app, inv)
	text, isErr := callText(t, cs, tool.Name, map[string]any{"edits": []any{map[string]any{
		"id": "personal:ai.harnesses.overrides", "op": "set", "value": map[string]any{"mine": map[string]any{"command": "other-agent"}},
	}}})
	if !isErr || !strings.Contains(text, "(needs_person)") {
		t.Errorf("error %v, %s", isErr, text)
	}
	if got := personalFile(t, f); got != before {
		t.Errorf("an MCP call changed the personal file: %q", got)
	}
}

func TestConfigOverrideHarnessConsole(t *testing.T) {
	f := accountHarness(t)
	t.Setenv("CLAUDECODE", "1")
	terminal(t, false)
	cs := settings.ChangeSet{Edits: []settings.Edit{{ID: "personal:ai.harnesses.overrides", Op: settings.OpSet, Value: []byte(otherOverride)}}}
	call := webui.SettingsCall{Dir: f.dir}
	out, err := ops.ConsoleSettingsForTest.Save(t.Context(), call, cs, "")
	p, ok := out.(*app.Pending)
	if err != nil || !ok {
		t.Fatalf("got %#v, %v; want needs_confirmation", out, err)
	}
	if _, err := ops.ConsoleSettingsForTest.Save(t.Context(), call, cs, p.ConfirmToken); err != nil {
		t.Fatal(err)
	}
	if got := personalFile(t, f); !strings.Contains(got, "other-agent") {
		t.Fatalf("save left %q", got)
	}
}
