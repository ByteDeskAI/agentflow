package harness

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Helms-AI/agentflow/internal/harness/acpregistry"
)

// Installing a harness (ADR "Harness fixes a person runs"). agentflow
// installs a harness only when a person asks for that harness: Run on the
// Harnesses page, or `agentflow ai harnesses fix ID` in their own terminal.
// Detection, probes, agents and the daemon on its own never install.
//
// What runs is fixed by the pinned registry copy: the package manager of
// the entry's distribution (npm or uv) and the entry's package at its
// pinned version. Nothing in it comes from a request, a plugin, a personal
// override or a harness. The package goes into agentflow's own tools
// folder under the agentflow home, never into the package manager's global
// folder, so it needs no administrator rights, is found whatever the
// person's PATH holds, and is removed by deleting that folder.

// Install result codes.
const (
	InstallOK        = "ok"
	InstallFailed    = "failed"     // the package manager exited with an error
	InstallTimeout   = "timeout"    // it ran longer than InstallTimeout allows
	InstallCancelled = "cancelled"  // the person stopped it
	InstallNoProgram = "no_program" // npm, node or uv is not on the PATH
	InstallLaunch    = "launch"     // it could not be started
	InstallBusy      = "busy"       // another install is running
)

// Install limits.
const (
	DefaultInstallTimeout = 10 * time.Minute
	// MaxInstallLine and MaxInstallOutput bound what an install may print:
	// a longer line is cut, and after the total one "[output truncated]"
	// line ends the output.
	MaxInstallLine   = 2 << 10
	MaxInstallOutput = 256 << 10
)

// Tools folders, under the agentflow home.
const (
	toolsDir    = "tools"
	toolsNPM    = "npm"
	toolsUV     = "uv"
	toolsBinDir = "bin"
)

// ToolDirs are the folders agentflow installs harness programs into, as
// PATH entries: detection looks there before the person's PATH. They hold
// nothing until a person installs a harness.
func ToolDirs(home string) []string {
	if home == "" || !filepath.IsAbs(home) {
		return nil
	}
	return []string{
		filepath.Join(home, toolsDir, toolsNPM, toolsBinDir),
		filepath.Join(home, toolsDir, toolsUV, toolsBinDir),
	}
}

var (
	// pinnedNPM and pinnedUV are stricter than the registry's own package
	// rules: a version is required, so an install is the same every time.
	pinnedNPM = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*@[0-9]+\.[0-9]+\.[0-9]+[0-9A-Za-z.+-]*$`)
	pinnedUV  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*==[0-9]+(\.[0-9A-Za-z*+-]+)*$`)
)

// InstallPlan is what installing one harness runs.
type InstallPlan struct {
	// Harness is the definition ID.
	Harness string `json:"harness"`
	// Program is the package manager's name, looked up on the checked PATH
	// when the install runs: "npm" or "uv".
	Program string   `json:"program"`
	Args    []string `json:"args"`
	// Env are variables set for the run, NAME=value.
	Env []string `json:"env,omitempty"`
	// BinDir is where the harness's command lands. Needs are programs the
	// installed command starts through its PATH ("node"): a link to each is
	// put into BinDir, where a probe and a session look first.
	BinDir string   `json:"-"`
	Needs  []string `json:"-"`
	// Display is the whole command as one line, the home shown as ~.
	Display string `json:"display"`
}

// planInstall builds the plan for a registry entry, or reports false when
// agentflow cannot install it: no entry, no pinned npm or uv package, no
// usable home, or Windows (npm is a command script there, which agentflow
// never starts).
func planInstall(id string, entry *acpregistry.Entry, home string, windows bool) (InstallPlan, bool) {
	if entry == nil || windows || home == "" || !filepath.IsAbs(home) {
		return InstallPlan{}, false
	}
	d := entry.Distribution
	p := InstallPlan{Harness: id}
	var shown []string
	switch {
	case d.NPX != nil:
		if !pinnedNPM.MatchString(d.NPX.Package) {
			return InstallPlan{}, false
		}
		prefix := filepath.Join(home, toolsDir, toolsNPM)
		p.Program, p.Args = "npm", []string{"install", "-g", "--prefix", prefix, d.NPX.Package}
		p.BinDir, p.Needs = filepath.Join(prefix, toolsBinDir), []string{"node"}
		shown = []string{"npm", "install", "-g", "--prefix", Tilde(prefix), d.NPX.Package}
	case d.UVX != nil:
		spec := uvSpec(d.UVX.Package)
		if !pinnedUV.MatchString(spec) {
			return InstallPlan{}, false
		}
		root := filepath.Join(home, toolsDir, toolsUV)
		p.Program, p.Args = "uv", []string{"tool", "install", spec}
		p.BinDir = filepath.Join(root, toolsBinDir)
		p.Env = []string{"UV_TOOL_BIN_DIR=" + p.BinDir, "UV_TOOL_DIR=" + filepath.Join(root, "tools")}
		shown = []string{"UV_TOOL_BIN_DIR=" + Tilde(p.BinDir), "UV_TOOL_DIR=" + Tilde(filepath.Join(root, "tools")), "uv", "tool", "install", spec}
	default:
		return InstallPlan{}, false
	}
	for i, s := range shown {
		shown[i] = showArg(s)
	}
	p.Display = strings.Join(shown, " ")
	return p, true
}

// showArg quotes one word of a displayed command. A path under the home
// keeps its leading ~ unquoted, as a shell would need it.
func showArg(s string) string {
	head, rest := "", s
	if i := strings.Index(s, "=~/"); i > 0 && plainArg.MatchString(s[:i]) {
		head, rest = s[:i+1], s[i+1:]
	}
	if tail, ok := strings.CutPrefix(rest, "~/"); ok && plainArg.MatchString(tail) {
		return head + rest
	}
	return quoteArg(s, false)
}

// InstallResult is how an install ended.
type InstallResult struct {
	Code     string `json:"code"`
	ExitCode int    `json:"exit_code"`
	// Missing names the program InstallNoProgram did not find.
	Missing string `json:"missing,omitempty"`
}

// Installer is implemented by the production Detector: it plans and runs
// the install of one harness under the Detector's own PATH rules.
type Installer interface {
	// PlanInstall says what installing id runs. It fails when the harness
	// is unknown or its state has no install agentflow can run.
	PlanInstall(ctx context.Context, id string) (InstallPlan, error)
	// RunInstall runs plan. line receives each line the package manager
	// prints, cleaned of control characters; it may be nil.
	RunInstall(ctx context.Context, plan InstallPlan, line func(string)) InstallResult
}

// ErrNoInstall is PlanInstall's error for a harness agentflow cannot
// install.
var ErrNoInstall = errors.New("agentflow has no install for this harness")

// installMu allows one install at a time in a process.
var installMu sync.Mutex

func (d *detector) PlanInstall(ctx context.Context, id string) (InstallPlan, error) {
	rep, err := d.Detect(ctx, DetectOptions{All: true, IDs: []string{id}, Requester: RequesterPerson})
	if err != nil {
		return InstallPlan{}, err
	}
	if len(rep.Harnesses) != 1 || rep.Harnesses[0].Fix == nil || rep.Harnesses[0].Fix.Runs == "" {
		return InstallPlan{}, ErrNoInstall
	}
	st, _ := d.settings()
	cat, err := acpregistry.Load()
	if err != nil {
		return InstallPlan{}, err
	}
	entry, ok := cat.Get(id)
	if !ok || !st.homeOK {
		return InstallPlan{}, ErrNoInstall
	}
	plan, ok := planInstall(id, &entry, st.home, isWindows())
	if !ok || plan.Display != rep.Harnesses[0].Fix.Runs {
		return InstallPlan{}, ErrNoInstall
	}
	return plan, nil
}

func (d *detector) RunInstall(ctx context.Context, plan InstallPlan, line func(string)) InstallResult {
	if line == nil {
		line = func(string) {}
	}
	if !installMu.TryLock() {
		return InstallResult{Code: InstallBusy, ExitCode: -1}
	}
	defer installMu.Unlock()

	var dirs []string
	if d.o.WorkDirs != nil {
		dirs = d.o.WorkDirs()
	}
	repos, known := RepositoryWorktrees(ctx, dirs...)
	fd := newFinder(d.o.Getenv("PATH"), repos)
	fd.reposUnknown = !known
	skip := func(string, string) {}
	entries, err := fd.entries(skip)
	if err != nil {
		return InstallResult{Code: InstallLaunch, ExitCode: -1}
	}
	look := func(name string) (*found, bool) {
		hit, err := fd.lookup(entries, name, skip)
		return hit, err == nil && hit != nil && !hit.shim
	}
	program, ok := look(plan.Program)
	if !ok {
		return InstallResult{Code: InstallNoProgram, ExitCode: -1, Missing: plan.Program}
	}
	if err := os.MkdirAll(plan.BinDir, 0o700); err != nil {
		return InstallResult{Code: InstallLaunch, ExitCode: -1}
	}
	for _, name := range plan.Needs {
		need, ok := look(name)
		if !ok {
			return InstallResult{Code: InstallNoProgram, ExitCode: -1, Missing: name}
		}
		// The link names the file in its PATH entry, not what that file
		// resolves to, so it follows the person's own upgrades of the program.
		link := filepath.Join(plan.BinDir, name)
		_ = os.Remove(link)
		if err := os.Symlink(need.Path, link); err != nil {
			return InstallResult{Code: InstallLaunch, ExitCode: -1}
		}
	}
	checked := make([]string, 0, len(entries))
	for _, e := range entries {
		checked = append(checked, e.dir)
	}
	// The fixed system PATH ends it, as in a session, for the tools a
	// package manager's own scripts start.
	checked = append(checked, filepath.SplitList(signInSystemPath(d.environ()))...)
	env := installEnv(d.environ(), checked, plan.Env)
	return runProcess(ctx, program.Path, program.Target, plan.Program, plan.Args, env, line)
}

// runProcess runs path with argv0 and args in a fresh temporary folder with
// exactly env, one process group, stdin closed, and its output sent to line
// within the install limits. It ends after DefaultInstallTimeout, when ctx
// ends, or when the program does. guard names the file the test guard also
// checks.
func runProcess(ctx context.Context, path, guard, argv0 string, args, env []string, line func(string)) InstallResult {
	work, err := os.MkdirTemp("", "agentflow-install-")
	if err != nil {
		return InstallResult{Code: InstallLaunch, ExitCode: -1}
	}
	defer os.RemoveAll(work)
	runCtx, cancel := context.WithTimeout(ctx, DefaultInstallTimeout)
	defer cancel()
	// The test guard runs again right before the start.
	if testGuard(path) != nil || testGuard(guard) != nil {
		return InstallResult{Code: InstallLaunch, ExitCode: -1}
	}
	cmd := &exec.Cmd{
		Path: path,
		Args: append([]string{argv0}, args...),
		Dir:  work,
		Env:  env,
	}
	setInstallGroup(cmd)
	pr, pw, err := os.Pipe()
	if err != nil {
		return InstallResult{Code: InstallLaunch, ExitCode: -1}
	}
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		return InstallResult{Code: InstallLaunch, ExitCode: -1}
	}
	_ = pw.Close()
	read := make(chan struct{})
	go func() { defer close(read); installLines(pr, line) }()
	waited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-runCtx.Done():
		killInstall(cmd)
		<-waited
	}
	// Whatever the package manager started goes with it; its output is read
	// for a short moment more, in case a child still holds the pipe.
	killInstallGroup(cmd)
	select {
	case <-read:
	case <-time.After(2 * time.Second):
	}
	_ = pr.Close()
	switch {
	case ctx.Err() != nil:
		return InstallResult{Code: InstallCancelled, ExitCode: -1}
	case runCtx.Err() != nil:
		return InstallResult{Code: InstallTimeout, ExitCode: -1}
	}
	if code := cmd.ProcessState.ExitCode(); code != 0 {
		return InstallResult{Code: InstallFailed, ExitCode: code}
	}
	return InstallResult{Code: InstallOK}
}

// installPass are the parent's variables an install keeps: who and where
// the person is, their language, proxies and certificates, and where npm
// and uv read their own configuration. Credentials are not among them.
var installPass = []string{
	"HOME", "USER", "LOGNAME", "SHELL", "LANG", "TZ", "TMPDIR",
	"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "ALL_PROXY", "all_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS",
	"NPM_CONFIG_REGISTRY", "npm_config_registry", "NPM_CONFIG_USERCONFIG", "npm_config_userconfig", "NPM_CONFIG_CAFILE", "npm_config_cafile",
	"UV_INDEX_URL", "UV_DEFAULT_INDEX", "UV_CACHE_DIR", "UV_PYTHON",
}

// installSet quiets the package managers: plain lines, no progress bar, no
// colour, no questions about funding, audits or updates.
var installSet = []string{
	"NO_COLOR=1", "TERM=dumb",
	"npm_config_progress=false", "npm_config_color=false", "npm_config_fund=false",
	"npm_config_audit=false", "npm_config_update_notifier=false",
	"UV_NO_PROGRESS=1",
}

// installEnv is the complete environment of an install: the listed parent
// variables and LC_*, PATH as the checked entries and the fixed system
// PATH, then the plan's and
// agentflow's own values.
func installEnv(parent, path, extra []string) []string {
	return installEnvWith(parent, path, nil, append(append([]string{}, installSet...), extra...))
}

// installEnvWith is installEnv with more parent variables to keep and the
// values to set in place of installSet.
func installEnvWith(parent, path, pass, set []string) []string {
	byName := map[string]string{}
	for _, kv := range parent {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || name == "" || strings.ContainsRune(value, 0) {
			continue
		}
		if slices.Contains(installPass, name) || slices.Contains(pass, name) || strings.HasPrefix(name, "LC_") {
			byName[name] = value
		}
	}
	byName["PATH"] = strings.Join(path, string(filepath.ListSeparator))
	for _, kv := range set {
		name, value, _ := strings.Cut(kv, "=")
		byName[name] = value
	}
	out := make([]string, 0, len(byName))
	for name, value := range byName {
		out = append(out, name+"="+value)
	}
	slices.Sort(out)
	return out
}

// installLines sends r to line, one cleaned line at a time, within the
// output limits. It reads r to its end either way, so the writer never
// blocks.
func installLines(r io.Reader, line func(string)) {
	br := bufio.NewReaderSize(r, 64<<10)
	total, done := 0, false
	for {
		raw, err := br.ReadBytes('\n')
		if len(raw) > 0 && !done {
			text := CleanInstallLine(string(raw))
			total += len(text) + 1
			if total > MaxInstallOutput {
				done = true
				line("[output truncated]")
			} else if text != "" {
				line(text)
			}
		}
		if err != nil {
			return
		}
	}
}

var ansiSequence = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(\x07|\x1b\\\\)|\x1b[@-Z\\\\-_]")

// CleanInstallLine makes one line of package manager output safe to show:
// terminal escape sequences, control and bidirectional formatting
// characters are removed, a carriage return keeps only what follows it (a
// redrawn line), and the line is cut at MaxInstallLine bytes.
func CleanInstallLine(s string) string {
	s = strings.TrimRight(strings.ToValidUTF8(s, ""), "\r\n")
	if i := strings.LastIndexByte(s, '\r'); i >= 0 {
		s = s[i+1:]
	}
	s = ansiSequence.ReplaceAllString(s, "")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
	s = strings.TrimRight(s, " ")
	if len(s) > MaxInstallLine {
		cut := MaxInstallLine
		for cut > 0 && s[cut]&0xC0 == 0x80 {
			cut--
		}
		s = s[:cut] + " […]"
	}
	return s
}

// installFixText is the adapter_available and not_installed sentence for a
// harness agentflow can install.
func installFixText(subject, id string) string {
	return fmt.Sprintf("%s agentflow installs it when you ask: press Install on the Harnesses page, or run `agentflow ai harnesses fix %s` in your own terminal.", subject, id)
}
