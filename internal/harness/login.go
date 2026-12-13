package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
)

// Signing in for a person who asked (ADR "Harness fixes a person runs").
// What runs is a sign-in command agentflow already shows for the harness:
// its own login command for Claude Code and Codex, or a terminal method the
// harness advertised that passed the sign-in command rules. The program is
// the file detection found, never a name looked up again, there is no shell,
// and nothing from a request becomes an argument.

// LoginPlan is what signing in to a harness runs.
type LoginPlan struct {
	Harness string
	// Method is the advertised method's ID, "" for agentflow's own login.
	Method string
	Name   string
	// Path is the program, as detection found it; Argv0 its name.
	Path  string
	Argv0 string
	Args  []string
	// Display is the command as the person sees it.
	Display string
}

// SignInRunner is implemented by the production Detector.
type SignInRunner interface {
	// PlanLogin says what signing in to id runs: method "" is agentflow's own
	// login command. It fails with ErrNoSignIn when there is none to run.
	PlanLogin(ctx context.Context, id, method string) (LoginPlan, error)
	// RunLogin runs plan like RunInstall runs an install: one at a time,
	// stdin closed, output to line, the same limits.
	RunLogin(ctx context.Context, plan LoginPlan, line func(string)) InstallResult
}

// ErrNoSignIn is PlanLogin's error for a harness with no sign-in to run.
var ErrNoSignIn = errors.New("agentflow has no sign-in to run for this harness")

// loginWords splits a displayed sign-in command into words. It accepts only
// what the sign-in command rules produce without an environment prefix or
// quoting: a plain word list whose first word is the harness's command.
func loginWords(display, command string) ([]string, bool) {
	words := strings.Fields(display)
	if len(words) == 0 || strings.TrimSuffix(words[0], ".exe") != strings.TrimSuffix(command, ".exe") {
		return nil, false
	}
	for _, w := range words {
		if !harnessdef.ValidArg(w) || strings.ContainsAny(w, "'\"$`\\;&|<>()*?!#~{}[]") {
			return nil, false
		}
	}
	return words, true
}

// markSignInRuns sets Runs on what agentflow can run for a person: the
// advertised terminal methods and the needs_auth fix. It never runs on
// Windows, for a harness that is not at an absolute path, or for a command
// that is not a plain word list.
func markSignInRuns(h *Harness, windows bool) {
	if h.Fix != nil && h.Fix.Runs != "" && h.Fix.Kind == "" {
		h.Fix.Kind = FixInstall
	}
	if windows {
		return
	}
	for i := range h.SignIn {
		m := &h.SignIn[i]
		if m.Type != MethodTerminal || m.Unsafe || m.Command == "" || !filepath.IsAbs(h.Path) {
			continue
		}
		if _, ok := loginWords(m.Command, h.Command); ok {
			m.Runs = m.Command
		}
	}
	if h.Fix != nil && h.State == StateNeedsAuth && h.Fix.Command != "" && h.Fix.Command == loginCommands[h.ID] && h.Base != nil && filepath.IsAbs(h.Base.Path) {
		if _, ok := loginWords(h.Fix.Command, h.Base.Command); ok {
			h.Fix.Runs, h.Fix.Kind = h.Fix.Command, FixSignIn
		}
	}
}

func (d *detector) PlanLogin(ctx context.Context, id, method string) (LoginPlan, error) {
	rep, err := d.Detect(ctx, DetectOptions{All: true, IDs: []string{id}, Requester: RequesterPerson})
	if err != nil {
		return LoginPlan{}, err
	}
	if len(rep.Harnesses) != 1 {
		return LoginPlan{}, ErrNoSignIn
	}
	h := rep.Harnesses[0]
	plan := LoginPlan{Harness: id, Method: method, Name: h.Name}
	var display, command, path string
	if method == "" {
		if h.Fix == nil || h.Fix.Kind != FixSignIn || h.Base == nil {
			return LoginPlan{}, ErrNoSignIn
		}
		display, command, path = h.Fix.Runs, h.Base.Command, h.Base.Path
	} else {
		for _, m := range h.SignIn {
			if m.Method == method && m.Runs != "" {
				display, command, path = m.Runs, h.Command, h.Path
				plan.Name = m.Name
			}
		}
	}
	words, ok := loginWords(display, command)
	if display == "" || !ok || !filepath.IsAbs(path) {
		return LoginPlan{}, ErrNoSignIn
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return LoginPlan{}, ErrNoSignIn
	}
	plan.Path, plan.Argv0, plan.Args, plan.Display = path, words[0], words[1:], display
	return plan, nil
}

// loginPass are the variables a sign-in keeps besides installPass: where the
// harness keeps its sign-in, and what a browser needs to open. A credential
// is not among them: a token in the environment is not a sign-in.
var loginPass = []string{
	"CLAUDE_CONFIG_DIR", "CODEX_HOME", "BROWSER", "DISPLAY", "WAYLAND_DISPLAY",
	"XDG_RUNTIME_DIR", "XDG_SESSION_TYPE", "DBUS_SESSION_BUS_ADDRESS", "TERM_PROGRAM",
}

func (d *detector) RunLogin(ctx context.Context, plan LoginPlan, line func(string)) InstallResult {
	if line == nil {
		line = func(string) {}
	}
	if !installMu.TryLock() {
		return InstallResult{Code: InstallBusy, ExitCode: -1}
	}
	defer installMu.Unlock()
	// The program's own folder first, as in a probe: an adapter installed by
	// agentflow finds its node link there. Then the checked PATH.
	var dirs []string
	if d.o.WorkDirs != nil {
		dirs = d.o.WorkDirs()
	}
	repos, known := RepositoryWorktrees(ctx, dirs...)
	fd := newFinder(d.o.Getenv("PATH"), repos)
	fd.reposUnknown = !known
	entries, err := fd.entries(func(string, string) {})
	if err != nil {
		return InstallResult{Code: InstallLaunch, ExitCode: -1}
	}
	path := []string{filepath.Dir(plan.Path)}
	for _, e := range entries {
		path = append(path, e.dir)
	}
	path = append(path, filepath.SplitList(signInSystemPath(d.environ()))...)
	parent := d.environ()
	env := installEnvWith(parent, path, loginPass, []string{"NO_COLOR=1", "TERM=dumb"})
	return runProcess(ctx, plan.Path, plan.Path, plan.Argv0, plan.Args, env, line)
}
