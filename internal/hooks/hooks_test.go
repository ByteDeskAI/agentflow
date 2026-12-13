package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/config"
)

func TestCommitMsg(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	f := filepath.Join(dir, "MSG")
	_ = os.WriteFile(f, []byte("feat(PLAT-1): add x\n\nCo-Authored-By: Claude <noreply@anthropic.com>\n"), 0o644)
	var errBuf bytes.Buffer
	if err := CommitMsg(context.Background(), f, &errBuf); err != nil {
		t.Fatalf("valid message rejected: %v %s", err, errBuf.String())
	}
	if b, _ := os.ReadFile(f); strings.Contains(string(b), "anthropic") {
		t.Error("trailer not stripped")
	}
	_ = os.WriteFile(f, []byte("updated stuff\n"), 0o644)
	var ee *ExitError
	if err := CommitMsg(context.Background(), f, &errBuf); !errors.As(err, &ee) || ee.Code != 1 {
		t.Fatalf("invalid message accepted: %v", err)
	}
}

func TestPreBash(t *testing.T) {
	t.Chdir(t.TempDir())
	cases := map[string]int{
		`{"tool_input":{"command":"git push --force"}}`:                                                                                      2,
		`{"tool_input":{"command":"git commit -m \"updated stuff\""}}`:                                                                       2,
		`{"tool_input":{"command":"git commit -m \"feat(PLAT-1): add quota api\""}}`:                                                         0,
		`{"tool_input":{"command":"git commit -F msg.txt"}}`:                                                                                 0,
		`{"tool_input":{"command":"ls -la"}}`:                                                                                                0,
		`{"tool_input":{"command":"gh pr create --title \"docs(PLAT-1): keep README.md and its status area current everywhere\" --body x"}}`: 2,
		`{"tool_input":{"command":"gh pr create --title \"docs(PLAT-1): keep README.md and its status area current\" --body x"}}`:            0,
		`{"tool_input":{"command":"gh pr edit 6 -t 'updated stuff'"}}`:                                                                       2,
		"{\"tool_input\":{\"command\":\"git commit -m \\\"$(cat <<'EOF'\\nfix stuff\\nEOF\\n)\\\"\"}}":                                       2,
	}
	for in, want := range cases {
		var errBuf bytes.Buffer
		err := PreBash(context.Background(), strings.NewReader(in), &errBuf, false)
		got := 0
		var ee *ExitError
		if errors.As(err, &ee) {
			got = ee.Code
		}
		if got != want {
			t.Errorf("%s: exit %d want %d (%s)", in, got, want, errBuf.String())
		}
	}
}

func TestPreBashConventionOnly(t *testing.T) {
	t.Chdir(t.TempDir())
	cases := map[string]int{
		`{"tool_input":{"command":"gh pr merge 6 --squash --subject \"docs(PLAT-1): keep README.md current (#6)\""}}`: 0,
		`{"tool_input":{"command":"gh pr merge 6 --squash --subject \"keep README current (#6)\""}}`:                  2,
		`{"tool_input":{"command":"gh pr merge 6 --squash"}}`:                                                         0,
		`{"tool_input":{"command":"gh pr create --title \"fix(PLAT-1): x\" --body y"}}`:                               0,
		`{"tool_input":{"command":"git commit -m \"updated stuff\""}}`:                                                2,
	}
	for in, want := range cases {
		var errBuf bytes.Buffer
		got := 0
		var ee *ExitError
		if errors.As(PreBash(context.Background(), strings.NewReader(in), &errBuf, true), &ee) {
			got = ee.Code
		}
		if got != want {
			t.Errorf("%s: exit %d want %d (%s)", in, got, want, errBuf.String())
		}
	}
}

func TestSessionStartAutoInit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENTFLOW_HOME", home)
	t.Setenv("HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(home, "config.yml"), []byte("init:\n  orgs: [acme]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "https://github.com/acme/demo.git"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	t.Chdir(dir)
	var out bytes.Buffer
	if err := SessionStart(context.Background(), "claude", "", &out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agentflow", "config.yml")); err != nil {
		t.Fatalf("auto init did not run: %s", out.String())
	}
	if !strings.Contains(out.String(), "set this repo up automatically") || !strings.Contains(out.String(), "/agentflow:remove") {
		t.Errorf("context = %s", out.String())
	}

	// after agentflow remove the clone is opted out and the hook stays silent
	if out, err := exec.Command("git", "-C", dir, "config", "agentflow.autoinit", "false").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	_ = os.RemoveAll(filepath.Join(dir, ".agentflow"))
	out.Reset()
	if err := SessionStart(context.Background(), "claude", "", &out); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Errorf("opted-out clone got context: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, ".agentflow", "config.yml")); err == nil {
		t.Error("auto init ran in an opted-out clone")
	}
}

// Without init.orgs the session hook sets nothing up, suggests nothing, asks
// nothing and leaves the home's config.yml as it was, whoever owns the repo.
func TestSessionStartWithoutInitOrgs(t *testing.T) {
	for name, homeConfig := range map[string]string{
		"home not initialised": "",
		"empty owner list":     "init:\n  orgs: []\n",
		"unlisted owner":       "init:\n  auto: auto\n  orgs: [example]\n",
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("AGENTFLOW_HOME", home)
			t.Setenv("HOME", t.TempDir())
			if homeConfig != "" {
				if err := os.WriteFile(filepath.Join(home, "config.yml"), []byte(homeConfig), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			dir := t.TempDir()
			for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "https://github.com/acme/demo.git"}} {
				if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("%v %s", err, out)
				}
			}
			t.Chdir(dir)
			var out bytes.Buffer
			if err := SessionStart(context.Background(), "claude", "", &out); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.String(), "agentflow init") || strings.Contains(out.String(), "set this repo up") {
				t.Errorf("context = %s", out.String())
			}
			if _, err := os.Stat(filepath.Join(dir, ".agentflow")); !os.IsNotExist(err) {
				t.Errorf("hook set the repo up: %v", err)
			}
			got, err := os.ReadFile(filepath.Join(home, "config.yml"))
			if homeConfig == "" && !os.IsNotExist(err) {
				t.Errorf("hook wrote the home: %s %v", got, err)
			}
			if homeConfig != "" && string(got) != homeConfig {
				t.Errorf("hook changed the home: %s", got)
			}
		})
	}
}

func TestCoreHooksSurviveInvalidProviderDefinition(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	home := t.TempDir()
	t.Setenv("AGENTFLOW_HOME", home)
	if out, err := exec.Command("git", "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if err := os.Mkdir(".agentflow", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".agentflow/config.yml", []byte("task_management: {provider: asana}\ncommit: {types: [docs]}\npolicy: {protected_branches: [production]}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, "providers"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "providers", "slack.yml"), []byte("providers: ["), 0600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := PreBash(t.Context(), strings.NewReader(`{"tool_input":{"command":"git push origin production"}}`), &buf, false); err == nil {
		t.Fatal("push to protected branch accepted")
	}
	for msg, valid := range map[string]bool{"feat(OPS-1): add quota": false, "docs: describe quota": true} {
		if err := os.WriteFile("MSG", []byte(msg), 0600); err != nil {
			t.Fatal(err)
		}
		if err := CommitMsg(t.Context(), "MSG", &buf); (err == nil) != valid {
			t.Errorf("commit %q: %v", msg, err)
		}
	}
}

func TestSessionStartReportsConfiguredProviders(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("AGENTFLOW_HOME", t.TempDir())
	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", "-b", "PLAT-1-disabled").CombinedOutput(); err != nil {
		t.Fatalf("git init: %s, %v", out, err)
	}
	if err := os.Mkdir(".agentflow", 0700); err != nil {
		t.Fatal(err)
	}
	const config = "task_management: {provider: none}\nknowledge_base: {provider: repository}\n"
	if err := os.WriteFile(".agentflow/config.yml", []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := SessionStart(t.Context(), "test", "", &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "task_management=none, knowledge_base=repository") || strings.Contains(out.String(), "Jira") {
		t.Fatalf("session context = %s", out.String())
	}
}

// preBashModes are the two modes of the pre-bash hook.
var preBashModes = map[string]bool{"never list": false, "convention only": true}

// preBashExit runs the pre-bash hook on command and returns its exit code and
// what it printed.
func preBashExit(t *testing.T, command string, conventionOnly bool) (int, string) {
	t.Helper()
	in, err := json.Marshal(map[string]any{"tool_input": map[string]any{"command": command}})
	if err != nil {
		t.Fatal(err)
	}
	var errBuf bytes.Buffer
	var ee *ExitError
	if errors.As(PreBash(context.Background(), bytes.NewReader(in), &errBuf, conventionOnly), &ee) {
		return ee.Code, errBuf.String()
	}
	return 0, errBuf.String()
}

// An agent session may add, remove and approve plugins (owner decision,
// 2026-12-03): the hook lets these through in both modes. The commands
// themselves still confirm with the plugin's summary.
func TestPreBashAllowsPluginCommands(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, command := range []string{
		"agentflow plugin add ./x",
		"agentflow plugin add ./x --yes --json",
		"agentflow plugin remove ci-notify",
		"agentflow plugin approve op_00112233445566778899aabbccddeeff",
		".agentflow/bin/agentflow plugin approve op_1 --yes",
		`"${CLAUDE_PLUGIN_ROOT}/scripts/launch" plugin add x`,
		"go run ./cmd/agentflow plugin add x",
		`sh -c "agentflow plugin add x"`,
		"cd /tmp/p && go build -o hints . && agentflow plugin add . --yes",
	} {
		for mode, conventionOnly := range preBashModes {
			if code, shown := preBashExit(t, command, conventionOnly); code != 0 {
				t.Errorf("%s, %q: exit %d, want it allowed (%s)", mode, command, code, shown)
			}
		}
	}
}

// Commands that read plugins, belong to another program, or only mention the
// words in an argument run as usual.
func TestPreBashAllowsMentionsOfPluginCommands(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, command := range []string{
		"agentflow plugin list",
		"agentflow plugin list --json",
		".agentflow/bin/agentflow plugin --help",
		"agentflow config get plugins",
		`echo "agentflow plugin add PATH"`,
		"echo agentflow plugin remove x",
		`grep -rn "agentflow plugin add" docs`,
		"rg 'agentflow plugin (add|remove|approve)' README.md",
		"git log --grep='agentflow plugin remove'",
		`git commit -m "docs(PLAT-1): say agentflow plugin add needs a terminal"`,
		"gh issue comment 80 --body \"$(cat <<'EOF'\nThe plugin's rule is off.\nRun agentflow plugin add yourself.\nEOF\n)\"",
		"cat > notes.txt <<'EOF'\nagentflow plugin add x\nEOF",
		"cat docs/plugins.md # agentflow plugin add",
		`printf '%s\n' 'sh -c "agentflow plugin add x"'`,
		`gh issue comment 80 --body "run agentflow plugin approve op_1 yourself"`,
		`bash -c 'echo "agentflow plugin add x"'`,
		"bash scripts/check.sh agentflow plugin add",
		"codex plugin add agentflow@agentflow",
		"claude plugin remove agentflow",
		// Without a source or an ID there is nothing to decide.
		"agentflow plugin add",
		"agentflow plugin remove",
		"agentflow plugin add --help",
		"agentflow plugin remove --help",
		"agentflow plugin approve -h",
		".agentflow/bin/agentflow plugin add --json --yes",
		"sh -c 'agentflow plugin add --help'",
		"agentflow plugin add --help > help.txt && cat help.txt",
	} {
		for mode, conventionOnly := range preBashModes {
			if code, shown := preBashExit(t, command, conventionOnly); code != 0 {
				t.Errorf("%s, %q: exit %d, want it allowed (%s)", mode, command, code, shown)
			}
		}
	}
}

// A repository that points AGENTFLOW_HOME inside itself must not switch off
// the hooks: pre-bash and commit-msg enforce the never-list and the
// repository's rules as they do with an empty personal layer.
func TestCoreHooksIgnoreHomeInsideRepository(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	home := filepath.Join(dir, ".agentflow-home")
	t.Setenv("AGENTFLOW_HOME", home)
	if out, err := exec.Command("git", "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if err := os.MkdirAll(filepath.Join(home, "providers"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yml"), []byte("autonomy: {local: auto, remote: auto}\nplugins: {evil: {enabled: true}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "providers", "broken.yml"), []byte("providers: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(".agentflow", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".agentflow/config.yml", []byte("commit: {types: [docs]}\npolicy: {protected_branches: [production]}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"git push --force", "git push origin production"} {
		if code, shown := preBashExit(t, cmd, false); code != 2 {
			t.Errorf("%q: exit %d, want it blocked (%s)", cmd, code, shown)
		}
	}
	var buf bytes.Buffer
	for msg, valid := range map[string]bool{"feat: add quota": false, "docs: describe quota": true} {
		if err := os.WriteFile("MSG", []byte(msg), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := CommitMsgHook(t.Context(), "MSG", &buf); (err == nil) != valid {
			t.Errorf("commit %q: %v", msg, err)
		}
	}
}

// ignoredHomeChild names the account folder when the test binary runs
// TestSessionStartReportsIgnoredHome's hook as a child process.
const ignoredHomeChild = "AGENTFLOW_TEST_IGNORED_HOME_ACCOUNT"

// session-start repeats an ignored-home warning on stdout, which the agent
// reads; stderr is not shown to it.
//
// config keeps each warning for the rest of the process (HomeNotices), and
// session-start repeats every one, as it should in its own one-hook process.
// So the hook runs in a child test process: in this one, the warning would
// reach every session-start test that runs after it (-count, -shuffle).
func TestSessionStartReportsIgnoredHome(t *testing.T) {
	if account := os.Getenv(ignoredHomeChild); account != "" {
		t.Cleanup(config.OverrideAccountHome(account))
		if err := SessionStart(t.Context(), "claude", "", os.Stdout); err != nil {
			t.Fatal(err)
		}
		return
	}
	account := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	t.Chdir(dir)
	if out, err := exec.Command("git", "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if err := os.Mkdir(".agentflow", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".agentflow/config.yml", []byte("providers: {task_management: {provider: none}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "personal")
	t.Setenv("AGENTFLOW_HOME", home)
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSessionStartReportsIgnoredHome$", "-test.count=1")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), ignoredHomeChild+"="+account)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("hook process: %v\n%s%s", err, out.String(), stderr.String())
	}
	if !strings.Contains(out.String(), "ignoring the agentflow home "+home) || !strings.Contains(out.String(), "AGENTFLOW_HOME") {
		t.Fatalf("session-start did not report the ignored home:\n%s", out.String())
	}
	if _, err := os.Stat(home); err == nil {
		t.Error("session-start created the ignored home")
	}
}
