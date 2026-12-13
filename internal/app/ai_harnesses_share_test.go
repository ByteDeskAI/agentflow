package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/harness"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
	"github.com/Helms-AI/agentflow/internal/plugin/manifest"
)

func refusalCode(err error) string {
	var r *aisession.Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	return ""
}

// writeUser saves user as home's config.yml, which detection reads.
func writeUser(t *testing.T, home string, user *config.User) {
	t.Helper()
	b, err := yaml.Marshal(user)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yml"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// An export reads the layers as detection does: the person's overrides and
// enabled plugins, with a switched-off harness included.
func TestAIHarnessExportLayers(t *testing.T) {
	t.Setenv(SessionEnv, "")
	ctx := context.Background()
	user := &config.User{}
	user.AI.Harnesses.Overrides = map[string]harnessdef.Definition{
		"goose": {Name: "My goose"},
		"mine":  {Command: "mine-acp", Args: []string{"--acp"}, CredentialEnv: []string{"MINE_TOKEN"}, StatusFrom: "self"},
		"local": {Command: "/opt/tools/local-acp"},
	}
	user.AI.Harnesses.Disabled = []string{"mine"}
	a := &App{Home: t.TempDir()}
	for _, p := range []struct {
		plugin, harness string
		enabled         bool
	}{{"on", "from-on", true}, {"off", "from-off", false}} {
		err := manifest.UpdateRegistry(a.Home, func(r *manifest.Registry) error {
			in := manifest.Installed{ID: p.plugin, Version: "1.0.0", Tier: manifest.TierDeclarative}
			in.Manifest.Tier = manifest.TierDeclarative
			in.Manifest.Extensions.Harness = []manifest.HarnessEntry{{ID: p.harness, Definition: harnessdef.Definition{Command: p.harness + "-acp"}}}
			r.Plugins = append(r.Plugins, in)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if user.Plugins == nil {
			user.Plugins = map[string]config.UserPlugin{}
		}
		user.Plugins[p.plugin] = config.UserPlugin{Enabled: p.enabled}
	}
	writeUser(t, a.Home, user)

	got, err := a.AIHarnessExport(ctx, "goose")
	if err != nil || got.ID != "goose" || got.Name != "My goose" || got.Command == "" || got.Version != 1 {
		t.Errorf("a registry harness with an override: %+v, %v", got, err)
	}
	got, err = a.AIHarnessExport(ctx, "mine")
	if err != nil || got.Command != "mine-acp" || !slices.Equal(got.Args, []string{"--acp"}) || len(got.Warnings) != 0 {
		t.Errorf("a switched-off harness: %+v, %v", got, err)
	}
	if b, err := got.YAML(); err != nil || strings.Contains(string(b), "MINE_TOKEN") || strings.Contains(string(b), "status") {
		t.Errorf("the export holds a sign-in field: %s (%v)", b, err)
	}
	if got, err = a.AIHarnessExport(ctx, "from-on"); err != nil || got.Command != "from-on-acp" {
		t.Errorf("an enabled plugin's harness: %+v, %v", got, err)
	}
	for id, code := range map[string]string{"from-off": "not_found", "nothing": "not_found", "local": "export_absolute"} {
		_, err := a.AIHarnessExport(ctx, id)
		if refusalCode(err) != code {
			t.Errorf("%s: %v, want %s", id, err, code)
		}
		if err != nil && strings.Contains(err.Error(), "/opt/tools") {
			t.Errorf("the refusal names the path: %v", err)
		}
	}
}

// An export never hands over a path or a credential from an argument, and
// its refusal never repeats the value.
func TestAIHarnessExportLeaks(t *testing.T) {
	token := "ghp_" + strings.Repeat("A", 36)
	for _, c := range []struct {
		args []string
		code string
		at   string
	}{
		{[]string{"--api-key=sk-" + "abcdefghij0123456789ABCDEFGHIJ"}, "export_secret", "args item 1 (--api-key)"},
		{[]string{"--acp", "--token=" + token}, "export_secret", "args item 2 (--token)"},
		{[]string{"--token", "hunter2"}, "export_secret", "args item 1 (--token)"},
		{[]string{token}, "export_secret", "args item 1 holds"},
		{[]string{"password=hunter2"}, "export_secret", "args item 1 holds"},
		{[]string{"--set:client_secret:hunter2"}, "export_secret", "args item 1 (--set)"},
		{[]string{"--url=https://me:hunter2@example.com"}, "export_secret", "args item 1 (--url)"},
		{[]string{"--config=/Users/me/c.json"}, "export_path", "args item 1 (--config)"},
		{[]string{"--config", "/etc/agent.json"}, "export_path", "args item 2 holds"},
		{[]string{"-I/usr/include"}, "export_path", "args item 1 holds"},
		{[]string{"--home=~/agent"}, "export_path", "args item 1 (--home)"},
		{[]string{"--dir=C:/Users/me"}, "export_path", "args item 1 (--dir)"},
		{[]string{"--socket=unix:///var/run/a.sock"}, "export_path", "args item 1 (--socket)"},
		{[]string{"file:/Users/me/x"}, "export_path", "args item 1 holds"},
		{[]string{"--acp", "--max-tokens=4000", "--tokenizer=cl100k", "--no-auth", "--url=https://example.com/v1", "--model=a/b", "--log=../run.log", "serve"}, "", ""},
	} {
		got := exportLeak(harness.ShareFile{Command: "mine-acp", Args: c.args})
		switch {
		case c.code == "":
			if got != nil {
				t.Errorf("%q refused: %s", c.args, got.Message)
			}
		case got == nil || got.Code != c.code || !strings.Contains(got.Message, c.at):
			t.Errorf("%q: %+v, want %s at %q", c.args, got, c.code, c.at)
		case strings.Contains(got.Message+got.Fix, "hunter2") || strings.Contains(got.Message, "ghp_") || strings.Contains(got.Message, "sk-") || strings.Contains(got.Message, "/Users") || strings.Contains(got.Message, "/etc"):
			t.Errorf("%q: the refusal repeats the value: %s", c.args, got.Message)
		}
	}
	if got := exportLeak(harness.ShareFile{Name: "Mine " + token}); got == nil || got.Code != "export_secret" || strings.Contains(got.Message, "ghp_") {
		t.Errorf("a token in the name: %+v", got)
	}

	t.Setenv(SessionEnv, "")
	user := &config.User{}
	user.AI.Harnesses.Overrides = map[string]harnessdef.Definition{"mine": {Command: "mine-acp", VersionArgs: []string{"--token=" + token}}}
	a := &App{Home: t.TempDir()}
	writeUser(t, a.Home, user)
	_, err := a.AIHarnessExport(context.Background(), "mine")
	if refusalCode(err) != "export_secret" || !strings.Contains(err.Error(), "version_args item 1 (--token)") || strings.Contains(err.Error(), "ghp_") {
		t.Errorf("export: %v", err)
	}
}

// An export counts your overrides only when detection would, and says why
// when it does not.
func TestAIHarnessExportUnsafeHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes")
	}
	t.Setenv(SessionEnv, "")
	user := &config.User{}
	user.AI.Harnesses.Overrides = map[string]harnessdef.Definition{"goose": {Name: "My goose"}, "mine": {Command: "mine-acp"}}
	a := &App{Home: t.TempDir()}
	writeUser(t, a.Home, user)
	if err := os.Chmod(a.Home, 0o777); err != nil {
		t.Fatal(err)
	}
	got, err := a.AIHarnessExport(context.Background(), "goose")
	if err != nil || got.Name == "My goose" || len(got.Warnings) != 1 || got.Warnings[0].Code != harness.ProblemHomeUnsafe {
		t.Errorf("goose from an unsafe home: %+v, %v", got, err)
	}
	_, err = a.AIHarnessExport(context.Background(), "mine")
	if refusalCode(err) != "not_found" || !strings.Contains(err.Error(), "ignores personal harness overrides") {
		t.Errorf("mine from an unsafe home: %v", err)
	}
}

// A review says which harnesses run the same command or look to have the
// same name, and shows a hidden character of a refused name as its code.
func TestAIHarnessReviewMatches(t *testing.T) {
	t.Setenv(SessionEnv, "")
	user := &config.User{}
	user.AI.Harnesses.Overrides = map[string]harnessdef.Definition{"mine": {Command: "/opt/x/shared-acp", Name: "Sha\u200bred  agent"}}
	user.AI.Harnesses.Disabled = []string{"mine"}
	a := &App{Home: t.TempDir()}
	writeUser(t, a.Home, user)
	got, err := a.AIHarnessReview(context.Background(), "agentflow_harness: 1\nid: other\ncommand: shared-acp\nname: Shared agent\n", nil)
	if err != nil || len(got.Problems) != 0 || len(got.Matches) != 2 ||
		!strings.Contains(got.Matches[0], "mine already runs the command shared-acp: check") ||
		!strings.Contains(got.Matches[1], "mine already has the name Sha<U+200B>red") {
		t.Errorf("%+v, %v", got, err)
	}
	got, err = a.AIHarnessReview(context.Background(), "agentflow_harness: 1\nid: other\ncommand: goose\nname: \"Go\\u200Bose\"\n", nil)
	if err != nil || len(got.Problems) != 1 || got.Definition.Name != "Go<U+200B>ose" ||
		!slices.ContainsFunc(got.Matches, func(m string) bool { return strings.Contains(m, "takes the place of goose") }) {
		t.Errorf("a look-alike of goose: %+v, %v", got, err)
	}
}

// A review writes nothing and never runs for a session.
func TestAIHarnessReview(t *testing.T) {
	t.Setenv(SessionEnv, "")
	ctx := context.Background()
	a := &App{Home: t.TempDir()}
	const file = "agentflow_harness: 1\nid: shared\ncommand: shared-acp\n"
	got, err := a.AIHarnessReview(ctx, file, map[string]bool{"other": true})
	if err != nil || got.ID != "shared" || got.Definition.Command != "shared-acp" || len(got.Problems) != 0 {
		t.Fatalf("%+v, %v", got, err)
	}
	got, err = a.AIHarnessReview(ctx, file, map[string]bool{"shared": true})
	if err != nil || len(got.Problems) != 1 || got.Problems[0].Code != harnessdef.CodeIDTaken {
		t.Errorf("a defined ID: %+v, %v", got, err)
	}
	got, err = a.AIHarnessReview(ctx, "agentflow_harness: 1\nid: My Token\ncommand: shared-acp\n", nil)
	if err != nil || got.ID != "(invalid ID)" {
		t.Errorf("an invalid ID: %+v, %v", got, err)
	}
	if _, err := a.AIHarnessReview(ctx, "nope", nil); err == nil || !strings.Contains(err.Error(), "not a shared harness file") {
		t.Errorf("not a file: %v", err)
	}

	asSession := aisession.WithRequester(ctx, aisession.Requester{Kind: aisession.RequesterSession})
	for who, run := range map[string]func() error{
		"review": func() error { _, err := a.AIHarnessReview(asSession, file, nil); return err },
		"export": func() error { _, err := a.AIHarnessExport(asSession, "goose"); return err },
		"the environment": func() error {
			t.Setenv(SessionEnv, "ais_0123456789abcdef0123456789abcdef")
			_, err := a.AIHarnessReview(ctx, file, nil)
			return err
		},
	} {
		if err := run(); refusalCode(err) != aisession.RefuseNested {
			t.Errorf("%s in a session: %v", who, err)
		}
	}
}
