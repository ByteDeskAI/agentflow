package harness

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/harness/acpregistry"
)

func entryWith(d acpregistry.Distribution) *acpregistry.Entry {
	return &acpregistry.Entry{Agent: acpregistry.Agent{ID: "demo", Distribution: d}}
}

// A plan exists only for a pinned npm or uv package, with a usable home,
// off Windows. It installs into agentflow's tools folder.
func TestPlanInstall(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "me", ".agentflow")
	npm := entryWith(acpregistry.Distribution{NPX: &acpregistry.Package{Package: "@scope/demo-acp@1.2.3"}})
	p, ok := planInstall("demo", npm, home, false)
	prefix := filepath.Join(home, "tools", "npm")
	if !ok || p.Program != "npm" || !slices.Equal(p.Args, []string{"install", "-g", "--prefix", prefix, "@scope/demo-acp@1.2.3"}) ||
		p.BinDir != filepath.Join(prefix, "bin") || !slices.Equal(p.Needs, []string{"node"}) || len(p.Env) != 0 {
		t.Fatalf("npm plan %+v %v", p, ok)
	}
	if !slices.Contains(ToolDirs(home), p.BinDir) {
		t.Errorf("detection does not look in %s: %v", p.BinDir, ToolDirs(home))
	}
	uv := entryWith(acpregistry.Distribution{UVX: &acpregistry.Package{Package: "demo-acp@0.4.1"}})
	p, ok = planInstall("demo", uv, home, false)
	if !ok || p.Program != "uv" || !slices.Equal(p.Args, []string{"tool", "install", "demo-acp==0.4.1"}) || len(p.Needs) != 0 ||
		!slices.Contains(p.Env, "UV_TOOL_BIN_DIR="+p.BinDir) || !slices.Contains(ToolDirs(home), p.BinDir) ||
		!strings.HasSuffix(p.Display, "uv tool install demo-acp==0.4.1") || !strings.HasPrefix(p.Display, "UV_TOOL_BIN_DIR=") {
		t.Fatalf("uv plan %+v %v", p, ok)
	}
	for name, c := range map[string]struct {
		entry   *acpregistry.Entry
		home    string
		windows bool
	}{
		"no entry":           {nil, home, false},
		"windows":            {npm, home, true},
		"no home":            {npm, "", false},
		"relative home":      {npm, "agentflow", false},
		"unpinned npm":       {entryWith(acpregistry.Distribution{NPX: &acpregistry.Package{Package: "demo-acp"}}), home, false},
		"npm tag":            {entryWith(acpregistry.Distribution{NPX: &acpregistry.Package{Package: "demo-acp@latest"}}), home, false},
		"npm option":         {entryWith(acpregistry.Distribution{NPX: &acpregistry.Package{Package: "--registry=x@1.0.0"}}), home, false},
		"npm address":        {entryWith(acpregistry.Distribution{NPX: &acpregistry.Package{Package: "https://x.invalid/p.tgz"}}), home, false},
		"unpinned uv":        {entryWith(acpregistry.Distribution{UVX: &acpregistry.Package{Package: "demo-acp"}}), home, false},
		"uv range":           {entryWith(acpregistry.Distribution{UVX: &acpregistry.Package{Package: "demo-acp>=1.0"}}), home, false},
		"binary only":        {entryWith(acpregistry.Distribution{Binary: map[string]acpregistry.BinaryTarget{"darwin-aarch64": {Archive: "https://x.invalid/a.zip", Cmd: "./demo"}}}), home, false},
		"empty distribution": {entryWith(acpregistry.Distribution{}), home, false},
	} {
		if p, ok := planInstall("demo", c.entry, c.home, c.windows); ok {
			t.Errorf("%s: a plan %+v", name, p)
		}
	}
}

// The fix of a harness that is not installed carries the plan, and its
// text names the two ways to start it.
func TestFixCarriesTheInstall(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "me", ".agentflow")
	entry := entryWith(acpregistry.Distribution{NPX: &acpregistry.Package{Package: "demo-acp@1.2.3"}})
	in := FixInput{Harness: Harness{ID: "demo", Name: "Demo", State: StateNotInstalled}, Entry: entry, Home: home}
	f := FixFor(in)
	plan, _ := planInstall("demo", entry, home, false)
	if f == nil || f.Runs != plan.Display || f.Command != "npm install -g demo-acp@1.2.3" || !strings.Contains(f.Text, "`agentflow ai harnesses fix demo`") || strings.Contains(f.Text, "never installs") {
		t.Fatalf("fix %+v", f)
	}
	// Where agentflow cannot install, the command to run by hand is all there is.
	in.Home = ""
	if f := FixFor(in); f == nil || f.Runs != "" || f.Command == "" || !strings.Contains(f.Text, "Install it yourself") {
		t.Fatalf("fix without a home %+v", f)
	}
	// A harness that is too old is updated the same way.
	in.Home = home
	in.Harness.State, in.Harness.Code, in.Harness.Version = StateIncompatible, CodeVersionTooOld, "1.0.0"
	if f := FixFor(in); f == nil || f.Runs != plan.Display {
		t.Fatalf("update fix %+v", f)
	}
	// Signing in is not an install.
	in.Harness.State, in.Harness.Code = StateNeedsAuth, CodeSignedOut
	if f := FixFor(in); f == nil || f.Runs != "" {
		t.Fatalf("sign-in fix %+v", f)
	}
}

func TestShowArg(t *testing.T) {
	for in, want := range map[string]string{
		"npm":                         "npm",
		"~/.agentflow/tools/npm":      "~/.agentflow/tools/npm",
		"UV_TOOL_DIR=~/.agentflow/uv": "UV_TOOL_DIR=~/.agentflow/uv",
		"/home/my name/tools":         "'/home/my name/tools'",
		"~/my name/tools":             "'~/my name/tools'",
		"X=~/a b":                     "'X=~/a b'",
		"$(id)":                       "'$(id)'",
	} {
		if got := showArg(in); got != want {
			t.Errorf("showArg(%q) = %q, want %q", in, got, want)
		}
	}
}

// Output is data: nothing in it may drive a terminal or reorder text.
func TestCleanInstallLine(t *testing.T) {
	for in, want := range map[string]string{
		"added 108 packages in 6s\n":                        "added 108 packages in 6s",
		"\x1b[32mgreen\x1b[0m text\r\n":                     "green text",
		"progress 10%\rprogress 90%\rdone\n":                "done",
		"\x1b]0;window title\x07visible":                    "visible",
		"\x1b]8;;https://x.invalid\x1b\\link\x1b]8;;\x1b\\": "link",
		"tab\there":                  "tab here",
		"bell\x07 and \u202egnp.exe": "bell and gnp.exe",
		"   indented stays   ":       "   indented stays",
		"bad \xff utf8":              "bad  utf8",
		"":                           "",
	} {
		if got := CleanInstallLine(in); got != want {
			t.Errorf("CleanInstallLine(%q) = %q, want %q", in, got, want)
		}
	}
	long := CleanInstallLine(strings.Repeat("é", MaxInstallLine))
	if len(long) > MaxInstallLine+8 || !strings.HasSuffix(long, " […]") || !strings.HasPrefix(long, "éé") {
		t.Errorf("a long line is not cut cleanly: %d bytes", len(long))
	}
}

func TestInstallLinesStopAtTheLimit(t *testing.T) {
	var got []string
	line := strings.Repeat("x", 1000) + "\n"
	installLines(strings.NewReader(strings.Repeat(line, MaxInstallOutput/1000+50)+"last without newline"), func(s string) { got = append(got, s) })
	if len(got) != MaxInstallOutput/1001+1 || got[len(got)-1] != "[output truncated]" {
		t.Errorf("%d lines, last %q", len(got), got[len(got)-1])
	}
	got = nil
	installLines(strings.NewReader("one\n\ntwo"), func(s string) { got = append(got, s) })
	if strings.Join(got, "|") != "one|two" {
		t.Errorf("lines %q", got)
	}
}

// The install's environment is built from a list: credentials and
// agentflow's own variables never pass, and the plan's values win.
func TestInstallEnv(t *testing.T) {
	parent := []string{"HOME=/home/me", "PATH=/evil", "GITHUB_TOKEN=secret", "NPM_TOKEN=secret", "AGENTFLOW_HOME=/x", "LC_ALL=C", "NO_COLOR=", "TERM=xterm",
		"HTTPS_PROXY=http://proxy.invalid", "NODE_OPTIONS=--require /evil.js", "npm_config_registry=https://r.invalid/", "UV_TOOL_DIR=/elsewhere", "BAD", "=x"}
	env := installEnv(parent, []string{"/checked/a", "/checked/b"}, []string{"UV_TOOL_DIR=/plan"})
	want := []string{"HOME=/home/me", "HTTPS_PROXY=http://proxy.invalid", "LC_ALL=C", "NO_COLOR=1", "PATH=/checked/a" + string(filepath.ListSeparator) + "/checked/b",
		"TERM=dumb", "UV_NO_PROGRESS=1", "UV_TOOL_DIR=/plan", "npm_config_audit=false", "npm_config_color=false", "npm_config_fund=false",
		"npm_config_progress=false", "npm_config_registry=https://r.invalid/", "npm_config_update_notifier=false"}
	if !slices.Equal(env, want) {
		t.Errorf("env\n got %q\nwant %q", env, want)
	}
}

// A sign-in runs only a plain word list that starts with the harness's own
// command: no environment prefix, quotes, shell syntax or other program.
func TestLoginWords(t *testing.T) {
	for display, want := range map[string]string{
		"claude-agent-acp --cli auth login --claudeai": "claude-agent-acp|--cli|auth|login|--claudeai",
		"codex login": "codex|login",
	} {
		cmd := strings.Fields(display)[0]
		if got, ok := loginWords(display, cmd); !ok || strings.Join(got, "|") != want {
			t.Errorf("%q: %v %v", display, got, ok)
		}
	}
	for _, c := range [][2]string{
		{"codex login", "claude"}, {"", "codex"}, {"codex login; rm -rf ~", "codex"}, {"codex 'login'", "codex"}, {"codex $(id)", "codex"},
		{"codex login | sh", "codex"}, {"codex login > f", "codex"}, {"FOO=1 codex login", "codex"}, {"codex login `id`", "codex"}, {"codex ~/x", "codex"},
		{"codex \"login\"", "codex"}, {"codex login\\n", "codex"},
	} {
		if got, ok := loginWords(c[0], c[1]); ok {
			t.Errorf("%q (command %q) was accepted: %v", c[0], c[1], got)
		}
	}
}

func TestMarkSignInRuns(t *testing.T) {
	h := func() Harness {
		return Harness{ID: "claude-acp", Command: "claude-agent-acp", Path: "/x/bin/claude-agent-acp", State: StateNeedsAuth,
			Base: &Base{Command: "claude", Path: "/y/claude"}, Fix: &Fix{Text: "Sign in.", Command: "claude auth login"},
			SignIn: []SignIn{
				{Method: "a", Type: MethodTerminal, Command: "claude-agent-acp --cli auth login"},
				{Method: "b", Type: MethodAgent},
				{Method: "c", Type: MethodTerminal, Unsafe: true},
				{Method: "d", Type: MethodTerminal, Command: "other-program login"},
			}}
	}
	x := h()
	markSignInRuns(&x, false)
	if x.SignIn[0].Runs != x.SignIn[0].Command || x.SignIn[1].Runs != "" || x.SignIn[2].Runs != "" || x.SignIn[3].Runs != "" {
		t.Errorf("methods %+v", x.SignIn)
	}
	if x.Fix.Runs != "claude auth login" || x.Fix.Kind != FixSignIn {
		t.Errorf("fix %+v", x.Fix)
	}
	// Nothing on Windows, for a relative path, or when it is not the needs_auth fix.
	w := h()
	markSignInRuns(&w, true)
	r := h()
	r.Path, r.Base.Path = "claude-agent-acp", "claude"
	markSignInRuns(&r, false)
	n := h()
	n.State = StateAdapterInstalled
	markSignInRuns(&n, false)
	if w.Fix.Runs != "" || w.SignIn[0].Runs != "" || r.Fix.Runs != "" || r.SignIn[0].Runs != "" || n.Fix.Runs != "" {
		t.Errorf("windows %+v / relative %+v / ready %+v", w.Fix, r.Fix, n.Fix)
	}
	// An install fix keeps its own kind.
	i := Harness{ID: "claude-acp", State: StateAdapterAvailable, Fix: &Fix{Runs: "npm install -g x"}}
	markSignInRuns(&i, false)
	if i.Fix.Kind != FixInstall {
		t.Errorf("install kind %q", i.Fix.Kind)
	}
}
