package ops_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/command/commandtest"
	"github.com/Helms-AI/agentflow/internal/command/ops"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/plugin"
	"github.com/Helms-AI/agentflow/internal/plugin/manifest"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// unsetAgentEnvironment removes every variable that tells agentflow an AI
// agent runs it. goldentest.Isolate gives each test a fixed agent session.
func unsetAgentEnvironment(t *testing.T) {
	t.Helper()
	names := []string{"CLAUDECODE", "CLAUDE_CODE_SESSION_ID", "AGENTFLOW_CODEX_HOST_ACTIVE", app.SessionEnv}
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "CODEX_") && name != "CODEX_HOME" {
			names = append(names, name)
		}
	}
	for _, name := range names {
		// Setenv registers the restore; the unset leaves the variable absent.
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	if name := app.AgentEnvironment(); name != "" {
		t.Fatalf("%s is still set", name)
	}
}

// setTerminal makes ops see (or not see) a terminal on standard input. A test
// run has none, so a test that runs plugin add or plugin remove sets it.
func setTerminal(t *testing.T, isTerminal bool) {
	t.Helper()
	previous := ops.StdinIsTerminal
	ops.StdinIsTerminal = func() bool { return isTerminal }
	t.Cleanup(func() { ops.StdinIsTerminal = previous })
}

// asPerson makes the rest of the test a person at a terminal: no agent in the
// environment and a terminal on standard input.
func asPerson(t *testing.T) {
	t.Helper()
	unsetAgentEnvironment(t)
	setTerminal(t, true)
}

// newPluginRepo is newOpsRepo for a person at a terminal.
func newPluginRepo(t *testing.T, repoConfig, userConfig string) *opsRepo {
	t.Helper()
	r := newOpsRepo(t, repoConfig, userConfig)
	asPerson(t)
	return r
}

// stdinText makes text the standard input for the rest of the test.
func stdinText(t *testing.T, text string) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	previous := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = previous; f.Close() })
}

// stderrText sends standard error to a file for the rest of the test and
// returns what was written so far.
func stderrText(t *testing.T) func() string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stderr
	os.Stderr = f
	t.Cleanup(func() { os.Stderr = previous; f.Close() })
	return func() string {
		b, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

const pluginYAML = `schema: 1
id: ci-notify
name: CI failure notifications
version: 0.1.0
tier: declarative
permissions:
  subscribe: [gh.ci.updated]
  invoke: [notify]
extensions:
  handler:
    - name: ci-failed
      on: [gh.ci.updated]
      when:
        - {field: payload.state, equals: failure}
      actions:
        - invoke:
            command: notify
            input:
              signal: "{{settings.signal}}"
settings:
  - key: signal
    type: string
    default: ci.failed
    label: Notification signal
    description: The notification signal to send.
`

// autoEverything turns every autonomy level and the plugin action to auto:
// plugin add and remove must still ask.
const autoEverything = "# my settings\nautonomy: {local: auto, remote: auto, actions: {plugin.install: auto}}\n"

// pluginSource writes a declarative plugin directory and returns it.
func pluginSource(t *testing.T, extra map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	writeOpsFile(t, filepath.Join(dir, manifest.FileName), pluginYAML)
	for name, text := range extra {
		writeOpsFile(t, filepath.Join(dir, name), text)
	}
	return dir
}

func cleanPluginHome(t *testing.T, home string) {
	t.Helper()
	t.Cleanup(func() {
		_ = filepath.WalkDir(home, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0o700)
			}
			return nil
		})
	})
}

func installedPlugins(t *testing.T, home string) []manifest.Installed {
	t.Helper()
	reg, err := manifest.ReadRegistry(home)
	if err != nil {
		t.Fatal(err)
	}
	return reg.Plugins
}

func lastAudit(t *testing.T, r *opsRepo, n int) []map[string]any {
	t.Helper()
	lines := r.auditLines(t)
	if len(lines) < n {
		t.Fatalf("%d audit lines, want at least %d", len(lines), n)
	}
	return lines[len(lines)-n:]
}

func TestPluginAddAlwaysAsksInstallsTurnedOffAndAuditsOnce(t *testing.T) {
	r := newPluginRepo(t, "agentflow: 1\n", autoEverything)
	cleanPluginHome(t, r.home)
	src := pluginSource(t, map[string]string{"README.md": "notes\n"})
	personal := func() string { b, _ := os.ReadFile(filepath.Join(r.home, "config.yml")); return string(b) }
	before := personal()

	// Declined: auto autonomy did not skip the question, and nothing was written.
	em, _, err := r.cli(t, false, "plugin", "add", src, "--json")
	if err == nil || err.Error() != "cancelled" {
		t.Fatalf("a declined add returned %v", err)
	}
	wantOpTypes(t, em)
	if got := installedPlugins(t, r.home); len(got) != 0 {
		t.Fatalf("a declined add installed %+v", got)
	}
	if _, err := os.Stat(manifest.PluginsPath(r.home)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a declined add wrote under the plugins directory: %v", err)
	}
	if lines := lastAudit(t, r, 1); lines[0]["result"] != "awaiting_approval" || lines[0]["operation"] != "plugin.add" ||
		lines[0]["action"] != "plugin.install" || lines[0]["class"] != "local" {
		t.Fatalf("audit line of the question: %v", lines[0])
	}

	// Confirmed: installed, turned off, one question and one answer in the audit log.
	auditBefore := len(r.auditLines(t))
	em, env, err := r.cli(t, true, "plugin", "add", src, "--json")
	if err != nil {
		t.Fatal(err)
	}
	wantOpTypes(t, em)
	var added app.PluginAdded
	if err := json.Unmarshal(env.Out.Bytes(), &added); err != nil {
		t.Fatalf("output %q: %v", env.Out.String(), err)
	}
	if added.ID != "ci-notify" || added.Result != "installed" || added.Enabled || !manifest.ValidHash(added.Hash) ||
		!strings.Contains(added.Next, "plugins.ci-notify.enabled=true") {
		t.Fatalf("result = %+v", added)
	}
	got := installedPlugins(t, r.home)
	if len(got) != 1 || got[0].Hash != added.Hash {
		t.Fatalf("registry = %+v", got)
	}
	if dirHash, err := manifest.HashDir(got[0].Dir); err != nil || dirHash != added.Hash {
		t.Fatalf("installed copy hashes to %s (%v), want %s", dirHash, err, added.Hash)
	}
	if personal() != before {
		t.Errorf("plugin add changed the personal settings:\n%s", personal())
	}
	lines := r.auditLines(t)[auditBefore:]
	if len(lines) != 2 || lines[0]["result"] != "awaiting_approval" || lines[1]["result"] != "applied" ||
		lines[1]["operation"] != "plugin.add" || lines[1]["action"] != "plugin.install" {
		t.Fatalf("audit lines of the confirmed add: %v", lines)
	}

	// The same version again changes nothing and asks nothing.
	auditBefore = len(r.auditLines(t))
	_, env, err = r.cli(t, false, "plugin", "add", src, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(env.Out.Bytes(), &added); err != nil || added.Result != "unchanged" {
		t.Fatalf("second add = %+v (%v)", added, err)
	}
	if lines := r.auditLines(t)[auditBefore:]; len(lines) != 1 || lines[0]["result"] != "applied" {
		t.Fatalf("audit lines of the unchanged add: %v", lines)
	}
}

func TestPluginAddTextOutputAsksOnStandardInput(t *testing.T) {
	r := newPluginRepo(t, "agentflow: 1\n", confirmEverything)
	cleanPluginHome(t, r.home)
	out := quietStdout(t)
	errOut := stderrText(t)
	stdinText(t, "y\n")
	if _, _, err := r.cli(t, false, "plugin", "add", pluginSource(t, nil)); err != nil {
		t.Fatal(err)
	}
	if shown := errOut(); !strings.Contains(shown, "Add plugin ci-notify 0.1.0") || !strings.Contains(shown, "Proceed? [y/N]: ") {
		t.Fatalf("question:\n%s", shown)
	}
	text := out()
	if !strings.Contains(text, "Added ci-notify 0.1.0 (sha256:") || !strings.Contains(text, "plugins.ci-notify.enabled=true") {
		t.Fatalf("output:\n%s", text)
	}
	if _, _, err := r.cli(t, false, "plugin", "add"); err == nil || !strings.Contains(err.Error(), "usage: agentflow plugin add PATH") {
		t.Errorf("no path: %v", err)
	}
}

// --yes skips the question, never the summary: the permissions and the hash
// are printed before the plugin is installed or removed.
func TestPluginYesSkipsTheQuestionAndStillShowsTheSummary(t *testing.T) {
	r := newPluginRepo(t, "agentflow: 1\n", confirmEverything)
	cleanPluginHome(t, r.home)
	src := pluginSource(t, nil)
	out := quietStdout(t)
	errOut := stderrText(t)

	// Without --yes the answer decides.
	stdinText(t, "n\n")
	if _, _, err := r.cli(t, false, "plugin", "add", src); err == nil || err.Error() != "cancelled" {
		t.Fatalf("the answer no: %v", err)
	}
	if got := installedPlugins(t, r.home); len(got) != 0 {
		t.Fatalf("a declined add installed %+v", got)
	}

	stdinText(t, "")
	before := len(errOut())
	if _, _, err := r.cli(t, false, "plugin", "add", src, "--yes"); err != nil {
		t.Fatalf("--yes: %v", err)
	}
	shown := errOut()[before:]
	for _, want := range []string{"Add plugin ci-notify 0.1.0", "hash      sha256:", "receives  gh.ci.updated", "runs      notify"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the summary lacks %q:\n%s", want, shown)
		}
	}
	if strings.Contains(shown, "Proceed?") {
		t.Errorf("--yes still asked:\n%s", shown)
	}
	if got := installedPlugins(t, r.home); len(got) != 1 {
		t.Fatalf("--yes installed %+v", got)
	}
	if text := out(); !strings.Contains(text, "Added ci-notify 0.1.0 (sha256:") {
		t.Fatalf("output:\n%s", text)
	}

	r.reopen(t, "agentflow: 1\n")
	before = len(errOut())
	if _, _, err := r.cli(t, false, "plugin", "remove", "ci-notify", "--yes"); err != nil {
		t.Fatalf("remove --yes: %v", err)
	}
	if shown := errOut()[before:]; !strings.Contains(shown, "Remove plugin ci-notify 0.1.0") || strings.Contains(shown, "Proceed?") {
		t.Errorf("remove summary:\n%s", shown)
	}
	if got := installedPlugins(t, r.home); len(got) != 0 {
		t.Fatalf("--yes left %+v", got)
	}
}

// installedForAgent installs ci-notify as a person and returns a source of a
// newer version, so an add and a remove both change something.
func installedForAgent(t *testing.T) (*opsRepo, string) {
	t.Helper()
	r := newPluginRepo(t, "agentflow: 1\n", autoEverything+"plugins:\n  ci-notify: {enabled: true}\n")
	cleanPluginHome(t, r.home)
	src := pluginSource(t, nil)
	if _, _, err := r.cli(t, true, "plugin", "add", src, "--json"); err != nil {
		t.Fatal(err)
	}
	r.reopen(t, "agentflow: 1\n")
	writeOpsFile(t, filepath.Join(src, manifest.FileName), strings.Replace(pluginYAML, "version: 0.1.0", "version: 0.2.0", 1))
	quietStdout(t)
	quietStderr(t)
	return r, src
}

// An agent session without a terminal adds and removes plugins (owner
// decision, 2026-12-03). The confirmation stays: nothing changes without
// --yes or an answer, and each applied command is audited once.
func TestPluginAddAndRemoveRunInAnAgentSessionWithoutATerminal(t *testing.T) {
	for _, name := range []string{"CLAUDECODE", "CLAUDE_CODE_SESSION_ID", "CODEX_THREAD_ID", "AGENTFLOW_CODEX_HOST_ACTIVE"} {
		t.Run(name, func(t *testing.T) {
			r, src := installedForAgent(t)
			t.Setenv(name, "1")
			setTerminal(t, false)
			stdinText(t, "")

			// No --yes and no answer: cancelled, nothing changes.
			for _, args := range [][]string{{"plugin", "add", src, "--json"}, {"plugin", "remove", "ci-notify", "--json"}, {"plugin", "add", src}, {"plugin", "remove", "ci-notify"}} {
				if _, _, err := r.cli(t, false, args...); err == nil || err.Error() != "cancelled" {
					t.Errorf("%v without --yes: %v, want cancelled", args, err)
				}
			}
			if got := installedPlugins(t, r.home); len(got) != 1 || got[0].Version != "0.1.0" {
				t.Fatalf("an unconfirmed command changed the registry: %+v", got)
			}

			audit := len(r.auditLines(t))
			em, _, err := r.cli(t, false, "plugin", "add", src, "--yes", "--json")
			if err != nil {
				t.Fatalf("add --yes: %v", err)
			}
			wantOpTypes(t, em)
			if got := installedPlugins(t, r.home); len(got) != 1 || got[0].Version != "0.2.0" {
				t.Fatalf("registry after add --yes: %+v", got)
			}
			if lines := r.auditLines(t)[audit:]; len(lines) != 2 || lines[1]["result"] != "applied" || lines[1]["action"] != "plugin.install" {
				t.Errorf("audit lines of add --yes: %v", lines)
			}

			r.reopen(t, "agentflow: 1\n")
			if _, _, err := r.cli(t, false, "plugin", "remove", "ci-notify", "--yes", "--json"); err != nil {
				t.Fatalf("remove --yes: %v", err)
			}
			if got := installedPlugins(t, r.home); len(got) != 0 {
				t.Fatalf("registry after remove --yes: %+v", got)
			}
		})
	}
}

const harnessPluginYAML = `schema: 1
id: acme-harness
name: Acme harness
version: 1.0.0
tier: declarative
extensions:
  harness:
    - id: acme-agent
      name: Acme agent
      command: acme
      args: [acp]
`

// Turning on a harness stays a person's act: an agent session may add a
// plugin that adds a harness while it is turned off, but not a new version
// of one that is already turned on, whose harness would be available at once.
func TestAgentCannotAddAHarnessToAPluginThatIsTurnedOn(t *testing.T) {
	r := newPluginRepo(t, "agentflow: 1\n", autoEverything+"plugins:\n  acme-harness: {enabled: true}\n")
	cleanPluginHome(t, r.home)
	src := t.TempDir()
	writeOpsFile(t, filepath.Join(src, manifest.FileName), harnessPluginYAML)
	quietStdout(t)
	quietStderr(t)
	t.Setenv("CLAUDECODE", "1")
	_, _, err := r.cli(t, false, "plugin", "add", src, "--yes", "--json")
	if !errors.Is(err, policy.ErrNeedsPerson) || !strings.Contains(err.Error(), "turns on the harness acme-agent") {
		t.Fatalf("agent add of an enabled harness plugin: %v", err)
	}
	if _, text, isErr := r.tool(t, "plugin.add", map[string]any{"path": src}); !isErr || !strings.Contains(text, "turns on the harness acme-agent") {
		t.Fatalf("tool add of an enabled harness plugin: %s", text)
	}
	if got := installedPlugins(t, r.home); len(got) != 0 {
		t.Fatalf("a refused add installed %+v", got)
	}

	// Turned off, the same plugin installs: nothing of it runs until a
	// person turns it on.
	r.reopen(t, "agentflow: 1\n")
	off := newPluginRepo(t, "agentflow: 1\n", autoEverything)
	cleanPluginHome(t, off.home)
	t.Setenv("CLAUDECODE", "1")
	setTerminal(t, false)
	if _, _, err := off.cli(t, false, "plugin", "add", src, "--yes", "--json"); err != nil {
		t.Fatalf("agent add of a turned-off harness plugin: %v", err)
	}
	if got := installedPlugins(t, off.home); len(got) != 1 {
		t.Fatalf("registry = %+v", got)
	}
}

// The tools take the same two steps: the first call returns the summary and
// a token and writes nothing, and only the call with that token applies it,
// even when every autonomy level is auto.
func TestPluginAddAndRemoveToolsConfirmWithATokenBoundToTheSummary(t *testing.T) {
	r := newPluginRepo(t, "agentflow: 1\n", autoEverything)
	cleanPluginHome(t, r.home)
	t.Setenv("CLAUDECODE", "1")
	setTerminal(t, false)
	src := pluginSource(t, nil)

	pending := func(name string, in map[string]any) map[string]any {
		t.Helper()
		_, text, isErr := r.tool(t, name, in)
		var p map[string]any
		if isErr || json.Unmarshal([]byte(text), &p) != nil || p["status"] != "needs_confirmation" || p["confirm_token"] == "" {
			t.Fatalf("%s first call: %s", name, text)
		}
		return p
	}
	p := pending("plugin.add", map[string]any{"path": src})
	summary, _ := json.Marshal(p["summary"])
	for _, want := range []string{`"id":"ci-notify"`, `"hash":"sha256:`, `"subscribe":["gh.ci.updated"]`, `"invoke":["notify"]`} {
		if !strings.Contains(string(summary), want) {
			t.Errorf("the summary lacks %s: %s", want, summary)
		}
	}
	if got := installedPlugins(t, r.home); len(got) != 0 {
		t.Fatalf("the first call installed %+v", got)
	}
	// A file that changes after the preview spends the token for nothing.
	writeOpsFile(t, filepath.Join(src, "README.md"), "changed after review\n")
	if _, text, isErr := r.tool(t, "plugin.add", map[string]any{"path": src, "confirm_token": p["confirm_token"]}); !isErr || !strings.Contains(text, "request changed") {
		t.Fatalf("a changed file: %s", text)
	}
	if got := installedPlugins(t, r.home); len(got) != 0 {
		t.Fatalf("installed after a failed token: %+v", got)
	}
	p = pending("plugin.add", map[string]any{"path": src})
	if _, text, isErr := r.tool(t, "plugin.add", map[string]any{"path": src, "confirm_token": p["confirm_token"]}); isErr || !strings.Contains(text, `"result":"installed"`) {
		t.Fatalf("add with its token: %s", text)
	}
	if got := installedPlugins(t, r.home); len(got) != 1 {
		t.Fatalf("registry = %+v", got)
	}

	r.reopen(t, "agentflow: 1\n")
	p = pending("plugin.remove", map[string]any{"id": "ci-notify"})
	if got := installedPlugins(t, r.home); len(got) != 1 {
		t.Fatalf("the first call removed the plugin: %+v", got)
	}
	if _, text, isErr := r.tool(t, "plugin.remove", map[string]any{"id": "ci-notify", "confirm_token": p["confirm_token"]}); isErr || !strings.Contains(text, `"removed":true`) {
		t.Fatalf("remove with its token: %s", text)
	}
	if got := installedPlugins(t, r.home); len(got) != 0 {
		t.Fatalf("registry after remove = %+v", got)
	}
}

func TestPluginAddTokenIsBoundToTheFilesThatWereReviewed(t *testing.T) {
	r := newPluginRepo(t, "agentflow: 1\n", confirmEverything)
	cleanPluginHome(t, r.home)
	src := pluginSource(t, map[string]string{"README.md": "reviewed\n"})
	out, err := r.app.PluginAdd(t.Context(), src, "")
	if err != nil {
		t.Fatal(err)
	}
	pend, ok := out.(*app.Pending)
	if !ok || pend.Status != "needs_confirmation" || pend.ConfirmToken == "" {
		t.Fatalf("first call = %#v", out)
	}
	// A file changes between the preview and the apply.
	writeOpsFile(t, filepath.Join(src, "README.md"), "changed after review\n")
	if _, err := r.app.PluginAdd(t.Context(), src, pend.ConfirmToken); policy.ErrorCode(err) != "operation_changed" {
		t.Fatalf("a changed file: %v", err)
	}
	if got := installedPlugins(t, r.home); len(got) != 0 {
		t.Fatalf("installed after a failed token: %+v", got)
	}
	// A new preview of the changed files confirms.
	out, err = r.app.PluginAdd(t.Context(), src, "")
	pend, _ = out.(*app.Pending)
	if err != nil || pend == nil {
		t.Fatalf("second preview = %#v, %v", out, err)
	}
	if _, err := r.app.PluginAdd(t.Context(), src, pend.ConfirmToken); err != nil {
		t.Fatal(err)
	}
	if got := installedPlugins(t, r.home); len(got) != 1 {
		t.Fatalf("registry = %+v", got)
	}
}

func TestPluginAddSuggestOnlyInstallsNothing(t *testing.T) {
	r := newPluginRepo(t, "agentflow: 1\n", "autonomy: {local: suggest, remote: suggest}\n")
	src := pluginSource(t, nil)
	out, err := r.app.PluginAdd(t.Context(), src, "")
	pend, ok := out.(*app.Pending)
	if err != nil || !ok || pend.Status != "suggest" || len(pend.Commands) != 1 || !strings.HasPrefix(pend.Commands[0], "agentflow plugin add ") {
		t.Fatalf("suggest = %#v, %v", out, err)
	}
	if _, err := os.Stat(manifest.PluginsPath(r.home)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("suggest wrote under the plugins directory: %v", err)
	}
}

func TestPluginAddRefusesWhatItMustAndWritesNothing(t *testing.T) {
	r := newPluginRepo(t, "agentflow: 1\n", confirmEverything)
	outside := t.TempDir()
	writeOpsFile(t, filepath.Join(outside, "secret.txt"), "private\n")
	linked := pluginSource(t, nil)
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(linked, "link.txt")); err != nil {
		t.Skip("symlinks are not available:", err)
	}
	dirLinked := pluginSource(t, nil)
	if err := os.Symlink(outside, filepath.Join(dirLinked, "sub")); err != nil {
		t.Skip("symlinks are not available:", err)
	}
	noExec := t.TempDir()
	writeOpsFile(t, filepath.Join(noExec, manifest.FileName), "schema: 1\nid: needs-exec\nname: Needs exec\nversion: 0.1.0\ntier: process\nexec: {command: run}\npermissions: {subscribe: [op.failed]}\nextensions: {handler: [{name: h, on: [op.failed]}]}\n")
	cases := []struct {
		name string
		path string
		want string
	}{
		{"https address", "https://example.com/plugin.yml", "never an address"},
		{"git address", "git@github.com:owner/plugin.git", "never an address"},
		{"file address", "file:///tmp/plugin", "never an address"},
		{"missing path", filepath.Join(outside, "nope"), "no such file"},
		{"symlink to a file outside", linked, "is a symbolic link"},
		{"symlink to a directory outside", dirLinked, "is a symbolic link"},
		{"process plugin without its program", noExec, "build the plugin before you add it"},
		{"directory without a manifest", outside, manifest.FileName},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := len(r.auditLines(t))
			em, _, err := r.cli(t, true, "plugin", "add", c.path)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want it to contain %q", err, c.want)
			}
			wantOpTypes(t, em)
			if _, err := os.Stat(manifest.PluginsPath(r.home)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a refused add wrote under the plugins directory: %v", err)
			}
			if lines := r.auditLines(t)[before:]; len(lines) != 1 || lines[0]["result"] != "failed" || lines[0]["operation"] != "plugin.add" {
				t.Errorf("audit lines %v", lines)
			}
		})
	}
	if runtime.GOOS != "windows" {
		if b, _ := os.ReadFile(filepath.Join(outside, "secret.txt")); string(b) != "private\n" {
			t.Error("the file outside the plugin changed")
		}
	}
}

func TestPluginUpgradeThenRemoveClearsEverythingAndKeepsTheRestOfTheSettings(t *testing.T) {
	personalText := "# my settings\nautonomy: {local: confirm, remote: confirm}\nplugins:\n  ci-notify:\n    enabled: true\n    settings:\n      signal: ci.failed\nupdate:\n  auto: false\n"
	r := newPluginRepo(t, "agentflow: 1\n", personalText)
	cleanPluginHome(t, r.home)
	src := pluginSource(t, nil)
	if _, _, err := r.cli(t, true, "plugin", "add", src, "--json"); err != nil {
		t.Fatal(err)
	}
	first := installedPlugins(t, r.home)[0]

	// An upgrade asks again, keeps the data directory and replaces the copy.
	writeOpsFile(t, filepath.Join(src, manifest.FileName), strings.Replace(pluginYAML, "version: 0.1.0", "version: 0.2.0", 1))
	if err := os.WriteFile(filepath.Join(manifest.DataPath(r.home, "ci-notify"), "state.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.cli(t, false, "plugin", "add", src, "--json"); err == nil || err.Error() != "cancelled" {
		t.Fatalf("an upgrade without an answer: %v", err)
	}
	_, env, err := r.cli(t, true, "plugin", "add", src, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var added app.PluginAdded
	if err := json.Unmarshal(env.Out.Bytes(), &added); err != nil {
		t.Fatal(err)
	}
	if added.Result != "upgraded" || added.Replaced == nil || added.Replaced.Version != "0.1.0" || added.Replaced.Hash != first.Hash || !added.Enabled {
		t.Fatalf("upgrade = %+v", added)
	}
	if _, err := os.Stat(first.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the replaced copy is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(manifest.DataPath(r.home, "ci-notify"), "state.json")); err != nil {
		t.Errorf("the upgrade lost plugin data: %v", err)
	}

	// Remove: declined, then confirmed.
	r.reopen(t, "agentflow: 1\n")
	if _, _, err := r.cli(t, false, "plugin", "remove", "ci-notify", "--json"); err == nil || err.Error() != "cancelled" {
		t.Fatalf("a declined remove: %v", err)
	}
	if got := installedPlugins(t, r.home); len(got) != 1 {
		t.Fatalf("a declined remove changed the registry: %+v", got)
	}
	auditBefore := len(r.auditLines(t))
	em, env, err := r.cli(t, true, "plugin", "remove", "ci-notify", "--json")
	if err != nil {
		t.Fatal(err)
	}
	wantOpTypes(t, em)
	var removed app.PluginRemoved
	if err := json.Unmarshal(env.Out.Bytes(), &removed); err != nil {
		t.Fatal(err)
	}
	if !removed.Removed || removed.ID != "ci-notify" || removed.Version != "0.2.0" || !removed.SettingsCleared {
		t.Fatalf("removed = %+v", removed)
	}
	if got := installedPlugins(t, r.home); len(got) != 0 {
		t.Fatalf("registry after remove = %+v", got)
	}
	if _, err := os.Stat(manifest.RootPath(r.home, "ci-notify")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the plugin's directory is still there: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(r.home, "config.yml"))
	if want := "# my settings\nautonomy: {local: confirm, remote: confirm}\nupdate:\n  auto: false\n"; string(b) != want {
		t.Fatalf("personal settings after remove:\n%s\nwant:\n%s", b, want)
	}
	if lines := r.auditLines(t)[auditBefore:]; len(lines) != 2 || lines[1]["result"] != "applied" || lines[1]["operation"] != "plugin.remove" {
		t.Fatalf("audit lines of the confirmed remove: %v", lines)
	}

	// Removing it again, or something that was never there, is an error.
	for _, id := range []string{"ci-notify", "never-added", "../etc"} {
		if _, _, err := r.cli(t, true, "plugin", "remove", id); err == nil {
			t.Errorf("plugin remove %s succeeded", id)
		}
	}
}

func TestPluginRemoveNeverTouchesAPathFromTheRegistry(t *testing.T) {
	r := newPluginRepo(t, "agentflow: 1\n", confirmEverything)
	cleanPluginHome(t, r.home)
	if _, _, err := r.cli(t, true, "plugin", "add", pluginSource(t, nil), "--json"); err != nil {
		t.Fatal(err)
	}
	victim := t.TempDir()
	writeOpsFile(t, filepath.Join(victim, "precious"), "keep\n")
	if err := manifest.UpdateRegistry(r.home, func(reg *manifest.Registry) error {
		reg.Plugins[0].Dir = victim
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.cli(t, true, "plugin", "remove", "ci-notify", "--json"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(victim, "precious")); err != nil {
		t.Fatalf("remove deleted a path it read from the registry: %v", err)
	}
}

func TestPluginListTextJSONAndToolAgree(t *testing.T) {
	r := newPluginRepo(t, "agentflow: 1\nplugins: {disabled: [ci-notify]}\n", "autonomy: {local: confirm, remote: confirm}\nplugins:\n  ci-notify: {enabled: true}\n")
	cleanPluginHome(t, r.home)
	out := quietStdout(t)
	if _, _, err := r.cli(t, false, "plugin", "list"); err != nil {
		t.Fatal(err)
	}
	if text := out(); !strings.Contains(text, "No plugins are installed") {
		t.Fatalf("empty list:\n%s", text)
	}
	if _, _, err := r.cli(t, true, "plugin", "add", pluginSource(t, nil), "--json"); err != nil {
		t.Fatal(err)
	}
	r.reopen(t, "agentflow: 1\nplugins: {disabled: [ci-notify]}\n")

	before := len(out())
	if _, _, err := r.cli(t, false, "plugin", "list"); err != nil {
		t.Fatal(err)
	}
	if text := out()[before:]; text != "ci-notify 0.1.0  declarative  turned on, turned off in this repository\n" {
		t.Fatalf("list text = %q", text)
	}

	_, env, err := r.cli(t, false, "plugin", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var viaCLI, viaTool app.PluginList
	if err := json.Unmarshal(env.Out.Bytes(), &viaCLI); err != nil {
		t.Fatal(err)
	}
	em, text, isErr := r.tool(t, "plugin.list", map[string]any{})
	if isErr {
		t.Fatalf("tool: %s", text)
	}
	wantOpTypes(t, em)
	if err := json.Unmarshal([]byte(text), &viaTool); err != nil {
		t.Fatal(err)
	}
	if len(viaCLI.Plugins) != 1 || len(viaTool.Plugins) != 1 || viaCLI.Plugins[0].Hash != viaTool.Plugins[0].Hash ||
		!viaCLI.Plugins[0].Enabled || !viaCLI.Plugins[0].DisabledInRepo || !viaCLI.Plugins[0].HashOK {
		t.Fatalf("cli %+v, tool %+v", viaCLI, viaTool)
	}
	if strings.Contains(text, r.home) || strings.Contains(text, "source") {
		t.Errorf("the tool output has a path: %s", text)
	}
}

// Every plugin command has its tool, so an agent session can do through MCP
// what the command line does.
func TestPluginCommandsHaveTheirTools(t *testing.T) {
	want := map[string]string{"plugin.list": "agentflow_plugin_list", "plugin.add": "agentflow_plugin_add",
		"plugin.remove": "agentflow_plugin_remove", "plugin.approve": "agentflow_plugin_approve"}
	for _, c := range command.Default.Commands() {
		m := c.Meta()
		if !strings.HasPrefix(m.Name, "plugin.") {
			continue
		}
		if tool, ok := want[m.Name]; !ok || m.Tool != tool {
			t.Errorf("%s has the tool %q, want %q", m.Name, m.Tool, tool)
		}
		delete(want, m.Name)
	}
	if len(want) != 0 {
		t.Errorf("not registered: %v", want)
	}
}

func TestPluginListTextCountsUndeliveredEvents(t *testing.T) {
	r := newPluginRepo(t, "agentflow: 1\n", confirmEverything)
	cleanPluginHome(t, r.home)
	if _, _, err := r.cli(t, true, "plugin", "add", pluginSource(t, nil), "--json"); err != nil {
		t.Fatal(err)
	}
	letter := `{"event":{"id":"evt-1","type":"gh.ci.updated","repo":"repo-1","payload":{}},"consumer":"plugin:ci-notify","reason":"timeout","time":"2026-11-26T09:00:00Z"}` + "\n"
	writeOpsFile(t, filepath.Join(manifest.PluginsPath(r.home), manifest.DeadLetterFile), letter+letter)
	out := quietStdout(t)
	if _, _, err := r.cli(t, false, "plugin", "list"); err != nil {
		t.Fatal(err)
	}
	if text := out(); text != "ci-notify 0.1.0  declarative  turned off, 2 events not delivered\n" {
		t.Fatalf("list text = %q", text)
	}
}

const denyPushYAML = `schema: 1
id: no-push
name: No pushes
version: 0.1.0
tier: declarative
extensions:
  permission_rule:
    - name: no-push
      match: {operation: [push]}
      deny: Pushes are paused.
`

// config.set does not let an agent turn a deny rule off while
// console.autonomy says suggest: it gets the suggestion and no token.
func TestAgentCannotTurnOffADenyRuleThroughConfigSet(t *testing.T) {
	personal := "autonomy:\n  actions:\n    console.autonomy: suggest\nplugins:\n  no-push: {enabled: true}\n"
	r := newOpsRepo(t, "agentflow: 1\n", personal) // an agent session, as goldentest.Isolate sets it
	m, err := manifest.Load([]byte(denyPushYAML))
	if err != nil {
		t.Fatal(err)
	}
	if err := manifest.UpdateRegistry(r.home, func(reg *manifest.Registry) error {
		reg.Plugins = append(reg.Plugins, manifest.Installed{ID: m.ID, Version: m.Version, Tier: m.Tier, Manifest: m})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	const id = "personal:plugins.no-push.enabled"
	for _, edit := range []map[string]any{{"id": id, "op": "set", "value": false}, {"id": id, "op": "unset"}} {
		_, text, isErr := r.tool(t, "config.set", map[string]any{"edits": []any{edit}})
		var p app.Pending
		if err := json.Unmarshal([]byte(text), &p); isErr || err != nil || p.Status != "suggest" || p.ConfirmToken != "" {
			t.Fatalf("config.set %v = %s", edit, text)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(r.home, "config.yml")); string(b) != personal {
		t.Errorf("the personal settings changed:\n%s", b)
	}
}

func TestPluginApproveApprovesOnlyAPluginRequestAndAuditsOnce(t *testing.T) {
	r := newPluginRepo(t, "agentflow: 1\n", confirmEverything)
	plug := *r.app.Gate
	plug.Client = "plugin:ci-notify"
	pg := plug.WithCeiling(config.Confirm)
	d, err := pg.Check(policy.Remote, "notify", map[string]string{"signal": "ci.failed"}, "", false)
	if err != nil || d.Approval == nil {
		t.Fatalf("plugin request: %+v %v", d, err)
	}
	id := d.Approval.OperationID
	host := policy.NewPluginHostID()
	stop, err := policy.RegisterPluginHost(pg.Dir(), host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	if err := pg.DescribePluginRequest(id, policy.PluginRequest{Command: "notify", Subject: "notify ci.failed", Summary: json.RawMessage(`{"signal":"ci.failed"}`), Host: host}); err != nil {
		t.Fatal(err)
	}
	// An agent's own approval is refused.
	agent, err := r.app.Gate.Check(policy.Remote, "push", map[string]string{"b": "x"}, "", false)
	if err != nil || agent.Approval == nil {
		t.Fatal(agent, err)
	}
	if _, _, err := r.cli(t, true, "plugin", "approve", agent.Approval.OperationID, "--json"); !errors.Is(err, policy.ErrNotPluginRequest) {
		t.Fatalf("approved an agent's record: %v", err)
	}
	auditBefore := len(r.auditLines(t))
	em, env, err := r.cli(t, true, "plugin", "approve", id, "--json")
	if err != nil {
		t.Fatal(err)
	}
	wantOpTypes(t, em)
	var out app.PluginApproved
	if err := json.Unmarshal(env.Out.Bytes(), &out); err != nil || out.State != "approved" || out.Plugin != "ci-notify" || out.Command != "notify" {
		t.Fatalf("approved = %s %v", env.Out.Bytes(), err)
	}
	if lines := r.auditLines(t)[auditBefore:]; len(lines) != 2 || lines[1]["result"] != "applied" || lines[1]["operation"] != "plugin.approve" {
		t.Fatalf("audit lines of the confirmed approve: %v", lines)
	}
	if ap, err := pg.Status(id); err != nil || ap.State != "approved" {
		t.Fatalf("record after approve: %+v %v", ap, err)
	}
	// An agent session may approve too: a second request from the plugin.
	d, err = pg.Check(policy.Remote, "notify", map[string]string{"signal": "ci.fixed"}, "", false)
	if err != nil || d.Approval == nil {
		t.Fatalf("second plugin request: %+v %v", d, err)
	}
	second := d.Approval.OperationID
	if err := pg.DescribePluginRequest(second, policy.PluginRequest{Command: "notify", Subject: "notify ci.fixed", Summary: json.RawMessage(`{"signal":"ci.fixed"}`), Host: host}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDECODE", "1")
	setTerminal(t, false)
	if _, _, err := r.cli(t, false, "plugin", "approve", second, "--json"); err == nil || err.Error() != "cancelled" {
		t.Fatalf("agent session without --yes: %v", err)
	}
	if _, _, err := r.cli(t, false, "plugin", "approve", second, "--yes", "--json"); err != nil {
		t.Fatalf("agent session with --yes: %v", err)
	}
	if ap, err := pg.Status(second); err != nil || ap.State != "approved" {
		t.Fatalf("record after the agent's approve: %+v %v", ap, err)
	}
}

// heldByPlugin runs command with input as the plugin host runs ci-notify's
// call on the repository in dir: under plugin:ci-notify with the confirm
// ceiling, through the real command. The write waits for a person, and the
// host's DescribeHeld stores what it would do. It returns the approval ID.
func heldByPlugin(t *testing.T, dir, name, input string) string {
	t.Helper()
	a, err := app.OpenPlugin(t.Context(), dir, "ci-notify")
	if err != nil {
		t.Fatal(err)
	}
	a = a.WithAutonomyCeiling(config.Confirm)
	c, ok := command.Default.Lookup(name)
	if !ok {
		t.Fatalf("%s is not registered", name)
	}
	_, inv := recording()
	res := c.(command.JSONCommand).InvokeJSON(t.Context(), inv, a, json.RawMessage(input), "",
		command.Origin{Source: "plugin:ci-notify", Client: "plugin:ci-notify"})
	id := res.Outcome.ApprovalID
	if res.Err != nil || id == "" {
		t.Fatalf("%s did not wait for a person: %+v", name, res)
	}
	host := policy.NewPluginHostID()
	stop, err := policy.RegisterPluginHost(a.Gate.Dir(), host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	if err := plugin.DescribeHeld(a.Gate, id, name, res, host); err != nil {
		t.Fatal(err)
	}
	return id
}

// approvePrompt runs plugin approve ID as a person at a terminal who answers
// no, and returns what it showed before it asked.
func approvePrompt(t *testing.T, a *app.App, id string) string {
	t.Helper()
	asPerson(t)
	quietStdout(t)
	errOut := stderrText(t)
	stdinText(t, "n\n")
	_, inv := recording()
	run, rest, ok := command.Default.Dispatch([]string{"plugin", "approve", id})
	if !ok {
		t.Fatal("plugin approve is not registered")
	}
	if err := run(t.Context(), &commandtest.Env{App: a}, inv, rest); err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("a no: %v", err)
	}
	return errOut()
}

// plugin approve shows the whole comment a plugin would post, as the
// comment's own confirmation shows it: the ticket and every line of the body.
func TestPluginApproveShowsTheFullCommentBody(t *testing.T) {
	f := newFixture(t)
	body := "CI failed on this branch.\n\nFailed checks:\n- lint\n- test (race)\n" + strings.Repeat("Last line of a long body. ", 400) + "The end."
	in, _ := json.Marshal(map[string]string{"text": body})
	id := heldByPlugin(t, f.dir, "comment", string(in))
	shown := approvePrompt(t, f.app, id)
	for _, want := range []string{`"key": "PLAT-7"`, "CI failed on this branch.", "Failed checks:", "- test (race)", "The end.", "Proceed? [y/N]: "} {
		if !strings.Contains(shown, want) {
			t.Fatalf("the prompt does not show %q:\n%s", want, shown)
		}
	}
	if strings.Count(shown, "Last line of a long body.") != 400 {
		t.Fatalf("the body was cut:\n%.400s", shown)
	}
	if f.posts != 0 {
		t.Fatalf("a no posted %d comments", f.posts)
	}
}

// plugin approve shows the notification a plugin would send: its title,
// its whole message and where it goes, never the webhook URL.
func TestPluginApproveShowsTheNotifyMessage(t *testing.T) {
	r := newOpsRepo(t, notifyConfig, confirmEverything)
	posts := webhook(t)
	in := `{"signal":"ci.failed","operation_id":"ci-notify-abc","title":"CI failed on feat","body":"Failed checks: lint\nSee the run for details."}`
	id := heldByPlugin(t, r.dir, "notify", in)
	shown := approvePrompt(t, r.app, id)
	for _, want := range []string{"CI failed on feat", "Failed checks: lint", "See the run for details.", "audit", "Proceed? [y/N]: "} {
		if !strings.Contains(shown, want) {
			t.Fatalf("the prompt does not show %q:\n%s", want, shown)
		}
	}
	if strings.Contains(shown, "hooks.example.invalid") {
		t.Fatalf("the prompt shows the webhook URL:\n%s", shown)
	}
	if *posts != 0 {
		t.Fatalf("a no sent %d notifications", *posts)
	}
}
