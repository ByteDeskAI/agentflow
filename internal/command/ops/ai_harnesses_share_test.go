package ops_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/command/commandtest"
	"github.com/Helms-AI/agentflow/internal/command/ops"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/goldentest"
)

const (
	sharedFile  = "agentflow_harness: 1\nid: shared-one\nname: Shared\ncommand: shared-acp\nargs: [--acp]\n"
	sharedOff   = "ai:\n  harnesses:\n    disabled: [kimi]\n"
	shareWarned = "This file chooses a program on your PATH and its arguments."
)

// shareFixture is a fixture whose personal file switches kimi off, with an
// account home of its own, so no plugin of the machine's takes an ID. It
// changes a process-wide setting, so its tests do not run in parallel.
func shareFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	t.Cleanup(config.OverrideAccountHome(t.TempDir()))
	if err := os.WriteFile(filepath.Join(f.app.Home, "config.yml"), []byte(sharedOff), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func shareAt(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "share.yml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func addCLI(t *testing.T, f *fixture, env *commandtest.Env, args ...string) error {
	t.Helper()
	_, inv := recording()
	env.App = f.app
	return dispatch(t, env, inv, append([]string{"ai", "harnesses", "add"}, args...)...)
}

// added reports that the personal file holds the shared harness, switched
// off beside kimi.
func added(t *testing.T, f *fixture) bool {
	t.Helper()
	var file struct {
		AI struct {
			Harnesses struct {
				Disabled  []string                  `yaml:"disabled"`
				Overrides map[string]map[string]any `yaml:"overrides"`
			} `yaml:"harnesses"`
		} `yaml:"ai"`
	}
	content := personalFile(t, f)
	if content == sharedOff {
		return false
	}
	if err := yaml.Unmarshal([]byte(content), &file); err != nil {
		t.Fatalf("%v:\n%s", err, content)
	}
	h := file.AI.Harnesses
	if h.Overrides["shared-one"]["command"] != "shared-acp" || !slices.Equal(h.Disabled, []string{"kimi", "shared-one"}) {
		t.Fatalf("the save wrote:\n%s", content)
	}
	return true
}

// TestHarnessAddConfirmed (ADR "Phase 10B harness sharing"): an agent
// always gets needs_confirmation, its --yes is ignored, --dry-run writes
// nothing, the save adds the override and the disabled entry, and undo
// removes both.
func TestHarnessAddConfirmed(t *testing.T) {
	t.Run("an agent over MCP", func(t *testing.T) {
		f := shareFixture(t)
		em, inv := recording()
		cs, tool := connectTool(t, lookup(t, "ai.harnesses.add"), f.app, inv)
		call := func(args map[string]any) map[string]any {
			t.Helper()
			text, isErr := callText(t, cs, tool.Name, args)
			if isErr {
				t.Fatalf("%v: %s", args, text)
			}
			var out map[string]any
			if err := json.Unmarshal([]byte(text), &out); err != nil {
				t.Fatalf("%v: %s", err, text)
			}
			return out
		}

		preview := call(map[string]any{"share": sharedFile, "dry_run": true})
		if preview["status"] != "preview" || preview["id"] != "shared-one" || preview["saved"] != nil {
			t.Errorf("dry run: %v", preview)
		}
		if edits := preview["change_set"].(map[string]any)["edits"].([]any); len(edits) != 2 {
			t.Errorf("change set: %v", edits)
		}
		if len(em.Events()) != 0 || added(t, f) {
			t.Fatalf("a dry run wrote: %v", em.Types())
		}

		ask := call(map[string]any{"share": sharedFile})
		token, _ := ask["confirm_token"].(string)
		summary, _ := json.Marshal(ask["summary"])
		if ask["status"] != "needs_confirmation" || token == "" || added(t, f) {
			t.Fatalf("first call: %v", ask)
		}
		for _, want := range []string{shareWarned, `"command":"shared-acp"`, `"harness":"shared-one"`, "Adds the harness override shared-one"} {
			if !strings.Contains(string(summary), want) {
				t.Errorf("the summary lacks %q: %s", want, summary)
			}
		}
		// The token is for this file only.
		other := strings.Replace(sharedFile, "shared-acp", "other-acp", 1)
		if text, isErr := callText(t, cs, tool.Name, map[string]any{"share": other, "confirm_token": token}); !isErr || added(t, f) {
			t.Fatalf("a token applied another file: %s", text)
		}

		token, _ = call(map[string]any{"share": sharedFile})["confirm_token"].(string)
		res := call(map[string]any{"share": sharedFile, "confirm_token": token})
		if res["status"] != "saved" || res["saved"] == nil || !added(t, f) {
			t.Fatalf("confirmed: %v", res)
		}
		if types := em.Types(); types[len(types)-1] != bus.TypeOpApplied {
			t.Errorf("events %v", types)
		}
		for _, ev := range em.Events() {
			if p := payloadOf(t, ev); p.Operation != "ai.harnesses.add" || p.Subject != "ai harnesses add shared-one" {
				t.Errorf("payload %+v", p)
			}
		}
		noLeak(t, em.Events(), "shared-acp", shareWarned)
	})

	t.Run("an agent on the command line", func(t *testing.T) {
		f := shareFixture(t)
		atTerminal(t)
		t.Setenv("CLAUDECODE", "1")
		file := shareAt(t, sharedFile)
		stderr := stderrText(t)

		stdinText(t, "")
		err := addCLI(t, f, &commandtest.Env{}, file, "--yes")
		if err == nil || !strings.Contains(err.Error(), "cancelled") || added(t, f) {
			t.Fatalf("--yes with no answer: %v", err)
		}
		for _, want := range []string{"--yes is ignored for an agent", shareWarned, `"command": "shared-acp"`} {
			if !strings.Contains(stderr(), want) {
				t.Errorf("standard error lacks %q:\n%s", want, stderr())
			}
		}
		env := &commandtest.Env{}
		if err := addCLI(t, f, env, "--json", "--yes", file); err == nil || added(t, f) {
			t.Fatalf("--json --yes with no answer: %v", err)
		}
		// The answer to the question applies it.
		stdinText(t, "y\n")
		if err := addCLI(t, f, &commandtest.Env{}, file, "--yes"); err != nil || !added(t, f) {
			t.Fatalf("answered: %v", err)
		}
		// An agent never takes it back: the undo removes a disabled ID.
		refusedOnCLI(t, f, "undo", "--yes")
		if !added(t, f) {
			t.Fatal("an agent's undo changed the file")
		}
	})

	t.Run("a person, and the undo", func(t *testing.T) {
		f := shareFixture(t)
		atTerminal(t)
		if err := addCLI(t, f, &commandtest.Env{}, "--yes", shareAt(t, sharedFile)); err != nil || !added(t, f) {
			t.Fatalf("add: %v", err)
		}
		if err := configCLI(t, f, "undo", "--yes"); err != nil {
			t.Fatal(err)
		}
		if got := personalFile(t, f); strings.Contains(got, "shared") || !strings.Contains(got, "kimi") {
			t.Errorf("the undo left:\n%s", got)
		}
	})

	t.Run("dry run on the command line", func(t *testing.T) {
		f := shareFixture(t)
		env := &commandtest.Env{}
		if err := addCLI(t, f, env, "--dry-run", "--json", shareAt(t, sharedFile)); err != nil || added(t, f) {
			t.Fatalf("%v", err)
		}
		var res ops.AIHarnessAddResult
		if err := json.Unmarshal(env.Out.Bytes(), &res); err != nil || res.Status != "preview" || res.ChangeSet == nil {
			t.Fatalf("%s (%v)", env.Out.String(), err)
		}
		stdinText(t, sharedFile)
		var err error
		out := captureStdout(t, func() { err = addCLI(t, f, &commandtest.Env{}, "--dry-run", "-") })
		for _, want := range []string{shareWarned, `| `, "personal:ai.harnesses.disabled", "status: preview"} {
			if err != nil || !strings.Contains(out, want) {
				t.Errorf("the text lacks %q (%v):\n%s", want, err, out)
			}
		}
		if added(t, f) {
			t.Fatal("a dry run wrote")
		}
	})

	t.Run("a refused file", func(t *testing.T) {
		f := shareFixture(t)
		const bad = "agentflow_harness: 1\nid: goose\ncommand: /bin/sh\ncredential_env: [ANTHROPIC_API_KEY]\n"
		em, inv := recording()
		cs, tool := connectTool(t, lookup(t, "ai.harnesses.add"), f.app, inv)
		text, isErr := callText(t, cs, tool.Name, map[string]any{"share": bad})
		var res ops.AIHarnessAddResult
		if err := json.Unmarshal([]byte(text), &res); isErr || err != nil || res.Status != "refused" || res.ChangeSet != nil || res.Saved != nil {
			t.Fatalf("%v: %s", err, text)
		}
		var codes []string
		for _, p := range res.Problems {
			codes = append(codes, p.Code)
		}
		if !slices.Equal(codes, []string{"id_taken", "share_field", "command"}) {
			t.Errorf("problems %v", codes)
		}
		wantTypes(t, em, bus.TypeOpRequested, bus.TypeOpFailed)
		if code := payloadOf(t, em.Events()[1]).Code; code != "refused" {
			t.Errorf("code %q", code)
		}
		var refused error
		out := captureStdout(t, func() { refused = addCLI(t, f, &commandtest.Env{}, "--yes", shareAt(t, bad)) })
		if refused == nil || refused.Error() != "not added: refused" || !strings.Contains(out, "share_field credential_env") || added(t, f) {
			t.Errorf("the command line: %v\n%s", refused, out)
		}
		// An ID the personal file already defines is taken too.
		atTerminal(t)
		if err := addCLI(t, f, &commandtest.Env{}, "--yes", shareAt(t, sharedFile)); err != nil {
			t.Fatal(err)
		}
		text, _ = callText(t, cs, tool.Name, map[string]any{"share": sharedFile})
		if !strings.Contains(text, `"id_taken"`) {
			t.Errorf("a second add: %s", text)
		}
	})

	// An agent's add is the one thing it may do to a harness's program in
	// the account's own home: a new harness that starts switched off.
	t.Run("an agent in the account's own home", func(t *testing.T) {
		f := accountHarness(t)
		_, inv := recording()
		cs, tool := connectTool(t, lookup(t, "ai.harnesses.add"), f.app, inv)
		text, _ := callText(t, cs, tool.Name, map[string]any{"share": sharedFile})
		var ask app.Pending
		if err := json.Unmarshal([]byte(text), &ask); err != nil || ask.Status != "needs_confirmation" {
			t.Fatalf("%v: %s", err, text)
		}
		text, isErr := callText(t, cs, tool.Name, map[string]any{"share": sharedFile, "confirm_token": ask.ConfirmToken})
		if got := personalFile(t, f); isErr || !strings.Contains(got, "shared-acp") || !strings.Contains(got, "my-agent") {
			t.Fatalf("%s\n%s", text, got)
		}
	})

	t.Run("under console.autonomy suggest", func(t *testing.T) {
		f := shareFixture(t)
		const suggest = "autonomy:\n  actions:\n    console.autonomy: suggest\n"
		if err := os.WriteFile(filepath.Join(f.app.Home, "config.yml"), []byte(suggest), 0o600); err != nil {
			t.Fatal(err)
		}
		a, err := app.Open(t.Context(), f.dir, "cli")
		if err != nil {
			t.Fatal(err)
		}
		_, inv := recording()
		cs, tool := connectTool(t, lookup(t, "ai.harnesses.add"), a, inv)
		text, _ := callText(t, cs, tool.Name, map[string]any{"share": sharedFile})
		if !strings.Contains(text, `"suggest"`) || strings.Contains(text, "confirm_token") || personalFile(t, f) != suggest {
			t.Errorf("%s\n%s", text, personalFile(t, f))
		}
	})

	t.Run("an AI session", func(t *testing.T) {
		f := shareFixture(t)
		atTerminal(t)
		t.Setenv(app.SessionEnv, "ais_0123456789abcdef0123456789abcdef")
		stdinText(t, "y\n")
		err := addCLI(t, f, &commandtest.Env{}, "--yes", shareAt(t, sharedFile))
		if err == nil || !strings.Contains(err.Error(), "(nested)") || added(t, f) {
			t.Errorf("a session's add: %v", err)
		}
	})
}

// A character a person cannot see never reaches them as itself: a shared
// name that has one is refused, and an existing harness's shows as its code,
// on the command line and over MCP.
func TestHarnessAddHiddenCharacters(t *testing.T) {
	const zero = "\u200b"
	raw := []string{zero, "\U000E0041", "\U000E0000"}
	const hidden = "agentflow_harness: 1\nid: shared-one\nname: \"Sha\\u200Bred\"\ncommand: \"shared\\u200B-acp\"\nargs: [\"--a\\U000E0041cp\"]\nbase_commands: [\"c\\U000E0000li\"]\n\"status_\\U000E0000\": x\n"
	clean := func(where, text string) {
		t.Helper()
		if slices.ContainsFunc(raw, func(r string) bool { return strings.Contains(text, r) }) || !strings.Contains(strings.ReplaceAll(strings.ReplaceAll(text, `\u003c`, "<"), `\u003e`, ">"), "<U+200B>") {
			t.Errorf("%s: %q", where, text)
		}
	}
	f := shareFixture(t)
	_, inv := recording()
	cs, tool := connectTool(t, lookup(t, "ai.harnesses.add"), f.app, inv)
	text, isErr := callText(t, cs, tool.Name, map[string]any{"share": hidden})
	if isErr || !strings.Contains(text, `"refused"`) || strings.Contains(text, "confirm_token") {
		t.Fatalf("MCP: %s", text)
	}
	clean("MCP, a refused file", text)
	var err error
	out := captureStdout(t, func() { err = addCLI(t, f, &commandtest.Env{}, "--dry-run", shareAt(t, hidden)) })
	if err != nil || !strings.Contains(out, "name name: may hold no hidden") {
		t.Errorf("dry run: %v\n%s", err, out)
	}
	clean("CLI, a refused file", out)

	// An existing harness with the same command and a look-alike name.
	mine := "ai:\n  harnesses:\n    disabled: [kimi]\n    overrides:\n      other: {name: \"Sha\\u200Bred\", command: shared-acp}\n"
	if err := os.WriteFile(filepath.Join(f.app.Home, "config.yml"), []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := app.Open(t.Context(), f.dir, "claude")
	if err != nil {
		t.Fatal(err)
	}
	cs, tool = connectTool(t, lookup(t, "ai.harnesses.add"), a, inv)
	text, _ = callText(t, cs, tool.Name, map[string]any{"share": sharedFile})
	for _, want := range []string{"needs_confirmation", "other already runs the command shared-acp", "other already has the name"} {
		if !strings.Contains(text, want) {
			t.Errorf("the MCP confirmation lacks %q: %s", want, text)
		}
	}
	clean("MCP, the confirmation", text)

	atTerminal(t)
	f.app = a
	stderr := stderrText(t)
	stdinText(t, "n\n")
	if err := addCLI(t, f, &commandtest.Env{}, shareAt(t, sharedFile)); err == nil {
		t.Fatal("a no added it")
	}
	if got := stderr(); !strings.Contains(got, "other already has the name Sha<U+200B>red") || strings.Contains(got, zero) {
		t.Errorf("the confirmation: %q", got)
	}
}

func indented(t *testing.T, raw string) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Indent(&b, []byte(raw), "", "  "); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return b.String()
}

// The golden files pin what the tool returns and what the command prints.
func TestHarnessAddGolden(t *testing.T) {
	f := shareFixture(t)
	n := goldentest.New().Path("<repo>", f.dir).Path("<home>", f.app.Home)
	file := shareAt(t, sharedFile)
	n.Path("<share>", filepath.Dir(file))
	run := func(stdin string, args ...string) string {
		t.Helper()
		stdinText(t, stdin)
		stderr := stderrText(t)
		var err error
		env := &commandtest.Env{}
		out := captureStdout(t, func() { err = addCLI(t, f, env, args...) })
		return n.Transcript(goldentest.Run{Command: "agentflow ai harnesses add " + strings.Join(args, " "), Stdin: stdin,
			Stdout: out + env.Out.String(), Stderr: stderr(), Err: err})
	}
	atTerminal(t)
	goldentest.Check(t, "ai/harness_add_dry_run.txt", run("", "--dry-run", file))
	bad := filepath.Join(filepath.Dir(file), "bad.yml")
	if err := os.WriteFile(bad, []byte("agentflow_harness: 1\nid: goose\ncommand: /bin/sh\ncredential_env: [A_KEY]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	goldentest.Check(t, "ai/harness_add_refused.txt", run("", bad))
	goldentest.Check(t, "ai/harness_add_declined.txt", run("n\n", file))

	_, inv := recording()
	cs, tool := connectTool(t, lookup(t, "ai.harnesses.add"), f.app, inv)
	pending, _ := callText(t, cs, tool.Name, map[string]any{"share": sharedFile})
	goldentest.Check(t, "ai/harness_add_pending.json", n.Text(indented(t, pending)))
	var ask app.Pending
	if err := json.Unmarshal([]byte(pending), &ask); err != nil {
		t.Fatal(err)
	}
	result, _ := callText(t, cs, tool.Name, map[string]any{"share": sharedFile, "confirm_token": ask.ConfirmToken})
	goldentest.Check(t, "ai/harness_add_result.json", n.Text(indented(t, result)))

	// A person's add, from the same starting file.
	if err := os.WriteFile(filepath.Join(f.app.Home, "config.yml"), []byte(sharedOff), 0o600); err != nil {
		t.Fatal(err)
	}
	goldentest.Check(t, "ai/harness_add.txt", run("y\n", file))
}

// The export is a file that add takes with a new ID.
func TestHarnessExportCLI(t *testing.T) {
	f := shareFixture(t)
	f.app.User.AI.Harnesses.Overrides = nil
	run := func(args ...string) (string, string, error) {
		t.Helper()
		stderr := stderrText(t)
		_, inv := recording()
		var err error
		env := &commandtest.Env{App: f.app}
		out := captureStdout(t, func() { err = dispatch(t, env, inv, append([]string{"ai", "harnesses", "export"}, args...)...) })
		return out + env.Out.String(), stderr(), err
	}
	atTerminal(t)
	if err := addCLI(t, f, &commandtest.Env{}, "--yes", shareAt(t, sharedFile)); err != nil {
		t.Fatal(err)
	}
	a, err := app.Open(t.Context(), f.dir, "cli")
	if err != nil {
		t.Fatal(err)
	}
	f.app = a

	out, warnings, err := run("shared-one")
	if err != nil || warnings != "" || !strings.HasPrefix(out, "agentflow_harness: 1\nid: shared-one\n") {
		t.Fatalf("%v %q:\n%s", err, warnings, out)
	}
	again := strings.Replace(out, "shared-one", "shared-two", 1)
	env := &commandtest.Env{}
	if err := addCLI(t, f, env, "--dry-run", "--json", shareAt(t, again)); err != nil || !strings.Contains(env.Out.String(), `"preview"`) {
		t.Errorf("the export does not add again: %v\n%s", err, env.Out.String())
	}
	out, _, err = run("shared-one", "--json")
	if err != nil || !strings.Contains(out, `"command": "shared-acp"`) {
		t.Errorf("%v:\n%s", err, out)
	}
	if _, _, err := run("nothing-here"); err == nil || !strings.Contains(err.Error(), "(not_found)") {
		t.Errorf("an unknown ID: %v", err)
	}
}
