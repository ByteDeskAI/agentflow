package harness_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/harness"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
)

const goodShare = `agentflow_harness: 1
id: my-agent
name: My agent
kind: adapter
command: my-agent-acp
args: [--acp]
version_args: [--version]
no_version: false
base_name: My CLI
base_commands: [my-cli]
min_version: 1.2.0
`

func nothingTaken(string) bool { return false }

func shareCodes(problems []harness.ShareProblem) []string {
	out := []string{}
	for _, p := range problems {
		out = append(out, p.Code+":"+p.Field)
	}
	return out
}

// TestShareFileRules: every R23 refusal, the strict YAML and the size cap
// (ADR "Phase 10B harness sharing").
func TestShareFileRules(t *testing.T) {
	f, problems, err := harness.ParseShare([]byte(goodShare), nothingTaken)
	if err != nil || len(problems) != 0 {
		t.Fatalf("a good file: %v, %v", problems, err)
	}
	want := harnessdef.Definition{Name: "My agent", Kind: harnessdef.KindAdapter, Command: "my-agent-acp", Args: []string{"--acp"},
		VersionArgs: []string{"--version"}, BaseName: "My CLI", BaseCommands: []string{"my-cli"}, MinVersion: "1.2.0"}
	if f.ID != "my-agent" || !reflect.DeepEqual(f.Definition(), want) {
		t.Fatalf("parsed %q %+v", f.ID, f.Definition())
	}

	file := func(extra string) string { return "agentflow_harness: 1\nid: my-agent\ncommand: my-agent\n" + extra }
	for name, tc := range map[string]struct {
		file  string
		taken string
		want  []string
	}{
		"a taken ID":          {file(""), "my-agent", []string{"id_taken:id"}},
		"status_from":         {file("status_from: self\n"), "", []string{"share_field:status_from"}},
		"status_args":         {file("status_args: [status]\n"), "", []string{"share_field:status_args"}},
		"status_signed_in":    {file("status_signed_in: [0]\n"), "", []string{"share_field:status_signed_in"}},
		"status_signed_out":   {file("status_signed_out: [1]\n"), "", []string{"share_field:status_signed_out"}},
		"signed out line":     {file("status_signed_out_line: no\n"), "", []string{"share_field:status_signed_out_line"}},
		"status_source":       {file("status_source: here\n"), "", []string{"share_field:status_source"}},
		"a new status field":  {file("status_new: x\n"), "", []string{"share_field:status_new"}},
		"credential_env":      {file("credential_env: [ANTHROPIC_API_KEY]\n"), "", []string{"share_field:credential_env"}},
		"config_env":          {file("config_env: [CODEX_HOME]\n"), "", []string{"share_field:config_env"}},
		"no command":          {"agentflow_harness: 1\nid: my-agent\n", "", []string{"command:command"}},
		"an absolute command": {"agentflow_harness: 1\nid: my-agent\ncommand: /bin/my-agent\n", "", []string{"command:command"}},
		"a launcher":          {"agentflow_harness: 1\nid: my-agent\ncommand: python3.12\n", "", []string{"launcher:command"}},
		"a launcher as base":  {file("base_commands: [npx]\n"), "", []string{"launcher:base_commands"}},
		"a path argument":     {file("args: [--log=../run.log]\n"), "", []string{"args:args"}},
		"a host argument":     {file("version_args: [https://example.com]\n"), "", []string{"args:version_args"}},
		"a bad ID":            {"agentflow_harness: 1\nid: My Agent\ncommand: my-agent\n", "My Agent", []string{"id:"}},
		"an unknown kind":     {file("kind: plugin\n"), "", []string{"rule:kind"}},
		"a bad version":       {file("min_version: latest\n"), "", []string{"version:min_version"}},
		"a two-line name":     {file("name: \"a\\nb\"\n"), "", []string{"name:name"}},
		"binary in a name":    {file("name: !!binary /w==\n"), "", []string{"name:name"}},
		// The demo's bad file: each of the format's own problems, then
		// Validate's first.
		"everything at once": {"agentflow_harness: 1\nid: runner\ncommand: /bin/sh\ncredential_env: [ANTHROPIC_API_KEY]\n", "runner",
			[]string{"id_taken:id", "share_field:credential_env", "command:command"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, problems, err := harness.ParseShare([]byte(tc.file), func(id string) bool { return id == tc.taken })
			if err != nil {
				t.Fatal(err)
			}
			if got := shareCodes(problems); !slices.Equal(got, tc.want) {
				t.Errorf("problems %v, want %v", got, tc.want)
			}
		})
	}

	for name, tc := range map[string]struct{ file, want string }{
		"empty":               {"", "empty"},
		"not YAML":            {"a: [", "not YAML"},
		"a list":              {"- a\n", "keys and values"},
		"an empty document":   {"---\n", "keys and values"},
		"two documents":       {goodShare + "---\nid: other\n", "more than one"},
		"a broken second one": {goodShare + "---\n[", "more than one"},
		"an anchor":           {file("args: &a [--acp]\n"), "anchors and aliases"},
		"an alias":            {file("args: &a [--acp]\nversion_args: *a\n"), "anchors and aliases"},
		"a merge key":         {file("<<: {args: [--acp]}\n"), "not plain text"},
		"an unknown key":      {file("env: {A: b}\n"), `"env" is not a key`},
		"a number as a key":   {file("1: x\n"), "not plain text"},
		"a key twice":         {file("command: other\n"), "twice"},
		"a refused key twice": {file("config_env: [A]\nconfig_env: [B]\n"), "twice"},
		"a wrong type":        {file("args: acp\n"), "wrong type"},
		"no version":          {"id: my-agent\ncommand: my-agent\n", "agentflow_harness must be 1"},
		"a later version":     {"agentflow_harness: 2\nid: my-agent\ncommand: my-agent\n", "agentflow_harness must be 1"},
		"too large":           {goodShare + "#" + strings.Repeat("x", harness.MaxShareBytes), "larger than 16 KiB"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := harness.ParseShare([]byte(tc.file), nothingTaken)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %v, want %q", err, tc.want)
			}
		})
	}
	if _, _, err := harness.ParseShare([]byte(file("\"a\\x1b[2J\": 1\n")), nothingTaken); err == nil || strings.ContainsRune(err.Error(), 0x1b) {
		t.Errorf("the error carries a control character: %q", err)
	}
}

// TestExportNoSignIn: an export holds no sign-in, credential or
// configuration variable field, and no absolute command (R24).
func TestExportNoSignIn(t *testing.T) {
	d := harnessdef.Definition{Name: "Mine", Command: "mine", Args: []string{"acp", "--log=../run.log"},
		VersionArgs: []string{"version"}, MinVersion: "1.0.0", StatusFrom: "self", StatusArgs: []string{"status"},
		StatusSignedIn: []int{0}, StatusSignedOut: []int{1}, StatusSignedOutLine: "Signed out", StatusSource: "docs",
		CredentialEnv: []string{"MY_TOKEN"}, ConfigEnv: []string{"MY_DIR"}}
	f, warnings, err := harness.Export("mine", d)
	if err != nil {
		t.Fatal(err)
	}
	if got := shareCodes(warnings); !slices.Equal(got, []string{"share_args:args"}) || !strings.Contains(warnings[0].Message, "--log=../run.log") {
		t.Errorf("warnings %+v", warnings)
	}
	b, err := f.YAML()
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"status", "credential", "config_env", "MY_", "Signed out", "docs"} {
		if strings.Contains(string(b), gone) {
			t.Errorf("the export holds %q:\n%s", gone, b)
		}
	}

	d.Args = []string{"acp"}
	f, warnings, err = harness.Export("mine", d)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("%v, %v", warnings, err)
	}
	b, _ = f.YAML()
	back, problems, err := harness.ParseShare(b, nothingTaken)
	if err != nil || len(problems) != 0 || !reflect.DeepEqual(back, f) {
		t.Errorf("the export does not load again: %v, %v\n%s", problems, err, b)
	}

	for _, command := range []string{"/Users/someone/bin/mine", `C:\tools\mine.exe`, "./mine"} {
		if _, _, err := harness.Export("mine", harnessdef.Definition{Command: command}); !errors.Is(err, harness.ErrExportAbsolute) {
			t.Errorf("%s: %v, want ErrExportAbsolute", command, err)
		}
	}
}

// A name a person cannot read as it is gets refused, and an export of one
// says so.
func TestShareHiddenNames(t *testing.T) {
	for _, escape := range []string{`\u200B`, `\u00AD`, `\u202E`, `\U000E0041`, `\U000E0000`, `\uFE0F`, `\u3164`, `\u00A0`, `\u0007`} {
		for _, field := range []string{"name", "base_name"} {
			file := "agentflow_harness: 1\nid: shared\ncommand: shared-acp\nkind: adapter\n" + field + ": \"My" + escape + "agent\"\n"
			_, problems, err := harness.ParseShare([]byte(file), func(string) bool { return false })
			if err != nil || !slices.ContainsFunc(problems, func(p harness.ShareProblem) bool { return p.Field == field && p.Code == harnessdef.CodeName }) {
				t.Errorf("%s with %s: %+v, %v", field, escape, problems, err)
			}
		}
	}
	_, problems, err := harness.ParseShare([]byte("agentflow_harness: 1\nid: shared\ncommand: shared-acp\nname: Mi agente — ñ 助手 ✓\n"), func(string) bool { return false })
	if err != nil || len(problems) != 0 {
		t.Errorf("a readable name: %+v, %v", problems, err)
	}
	_, warnings, err := harness.Export("mine", harnessdef.Definition{Command: "mine-acp", Name: "My\u200bagent"})
	if err != nil || len(warnings) != 1 || warnings[0].Field != "name" {
		t.Errorf("export: %+v, %v", warnings, err)
	}
}
