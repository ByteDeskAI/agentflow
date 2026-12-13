// Package boundary keeps an agent session inside its own repository. A session
// may read other repositories but never changes them: it hands that work to a
// session in the other repository (see agentflow delegate). Check finds the
// repository each simple command in a shell command line acts on and refuses
// writes to any repository other than the session's home. See docs/repo-boundary.md.
package boundary

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/gitx"
)

// SessionEnv names the variable that carries the session's home repository (its
// common Git directory) to commands and git hooks.
const SessionEnv = "AGENTFLOW_SESSION_REPO"

// Repo identifies a repository.
type Repo struct {
	// CommonDir is the resolved common Git directory, shared by all worktrees.
	CommonDir string `json:"common_dir"`
	// Dir is the top level of the working tree, when there is one.
	Dir string `json:"dir,omitempty"`
	// Slug is the lower-case GitHub owner/name of origin, or "".
	Slug string `json:"slug,omitempty"`
}

// Name is the repository name: the name part of the slug, or the folder that
// holds the common Git directory.
func (r Repo) Name() string {
	if _, name, ok := strings.Cut(r.Slug, "/"); ok {
		return name
	}
	if filepath.Base(r.CommonDir) == ".git" {
		return filepath.Base(filepath.Dir(r.CommonDir))
	}
	if r.Dir != "" {
		return filepath.Base(r.Dir)
	}
	return strings.TrimSuffix(filepath.Base(r.CommonDir), ".git")
}

// Label names the repository for a person: its slug, or its folder.
func (r Repo) Label() string {
	if r.Slug != "" {
		return r.Slug
	}
	if filepath.Base(r.CommonDir) == ".git" {
		return filepath.Dir(r.CommonDir)
	}
	return r.CommonDir
}

// Same reports whether a and b are the same repository: the same common Git
// directory, or two checkouts of the same GitHub repository.
func Same(a, b Repo) bool {
	if a.CommonDir != "" && a.CommonDir == b.CommonDir {
		return true
	}
	return a.Slug != "" && a.Slug == b.Slug
}

// SessionHome returns a session's home repository: CLAUDE_PROJECT_DIR, then
// AGENTFLOW_SESSION_REPO, then fallback. ok is false outside a repository.
func SessionHome(ctx context.Context, fallback string) (Repo, bool) {
	for _, dir := range []string{os.Getenv("CLAUDE_PROJECT_DIR"), os.Getenv(SessionEnv), fallback} {
		if dir == "" {
			continue
		}
		if r, err := ResolveDir(ctx, dir); err == nil {
			return r, true
		}
	}
	return Repo{}, false
}

// Resolver finds the repository that contains dir; ok is false outside one.
type Resolver func(dir string) (Repo, bool)

// GitResolver resolves folders with the git CLI and caches the answers.
func GitResolver(ctx context.Context) Resolver {
	cache := map[string]Repo{}
	miss := map[string]bool{}
	return func(dir string) (Repo, bool) {
		if r, ok := cache[dir]; ok {
			return r, true
		}
		if miss[dir] {
			return Repo{}, false
		}
		r, err := ResolveDir(ctx, dir)
		if err != nil {
			miss[dir] = true
			return Repo{}, false
		}
		cache[dir] = r
		return r, true
	}
}

// ResolveDir returns the repository that contains dir.
func ResolveDir(ctx context.Context, dir string) (Repo, error) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return Repo{}, fmt.Errorf("%s is not a folder", dir)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // G702: dir is one argv element after -C, never run through a shell
		cmd.Env = cleanGitEnv()
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	common, err := git("rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || common == "" {
		return Repo{}, fmt.Errorf("%s is not in a Git repository", dir)
	}
	r := Repo{CommonDir: realPath(common)}
	if top, err := git("rev-parse", "--show-toplevel"); err == nil {
		r.Dir = realPath(top)
	}
	if url, err := git("remote", "get-url", "origin"); err == nil {
		r.Slug = strings.ToLower(gitx.ParseGitHubRemote(url))
	}
	return r, nil
}

// cleanGitEnv drops variables that would make git ignore -C.
func cleanGitEnv() []string {
	env := os.Environ()
	return slices.DeleteFunc(env, func(kv string) bool {
		return strings.HasPrefix(kv, "GIT_DIR=") || strings.HasPrefix(kv, "GIT_WORK_TREE=") || strings.HasPrefix(kv, "GIT_COMMON_DIR=")
	})
}

func realPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// Action classes of a command that changes another repository. A personal
// boundary.allow entry lists the classes it allows (config.BoundaryClasses).
const (
	ClassLocal   = "local"   // git writes to the target's checkout
	ClassRemote  = "remote"  // git push and gh writes
	ClassRelease = "release" // gh release, tag pushes, the releases API
	// ClassAdmin is repository administration: settings, secrets, branch
	// protection, git configuration, direct ref and content writes, merges
	// through the API or with --admin. No allowance covers it.
	ClassAdmin = "admin"
)

// Crossing is a command that changes a repository other than the home one,
// let through by Checker.Allow.
type Crossing struct {
	// Command is the simple command.
	Command string `json:"command"`
	// Words are its words, after environment assignments and wrappers.
	Words  []string `json:"-"`
	Target Repo     `json:"target"`
	Class  string   `json:"class"`
}

// Refusal explains why a command was refused.
type Refusal struct {
	// Command is the simple command that acts on another repository.
	Command string `json:"command"`
	Home    Repo   `json:"home"`
	Target  Repo   `json:"target"`
	// Unparsed is set when the line is refused because it goes past a limit
	// that keeps the checker's work linear: too long, nested too deeply, too
	// many env -S lines or folder changes, a folder too long, or too many
	// folders to look up. Target is then empty.
	Unparsed string `json:"unparsed,omitempty"`
	// Class is the action class of the command, when known.
	Class string `json:"class,omitempty"`
	// Detail says why no allowance can cover the command, when none can.
	Detail string `json:"detail,omitempty"`
	// Hint names the setting that would allow the command, when one can.
	Hint string `json:"hint,omitempty"`
}

func (r *Refusal) Error() string { return r.Message() }

// Message says what was refused and how to hand the work off instead.
func (r *Refusal) Message() string {
	if r.Unparsed != "" {
		return fmt.Sprintf("agentflow cannot check this command line (%s), so it is refused: it may change a repository "+
			"other than %s. Run a shorter, flatter command, or a script file. See docs/repo-boundary.md in agentflow.",
			r.Unparsed, r.Home.Label())
	}
	name := r.Target.Name()
	msg := fmt.Sprintf("`%s` changes %s, but this session belongs to %s. "+
		"A session changes only its own repository; reading others is allowed. "+
		"Hand the work to a session in %s instead: `agentflow delegate --repo %s \"<task>\"` "+
		"(MCP: agentflow_delegate) sends it to a session already working there or starts one in its checkout. "+
		"You can also message such a session through your client. See docs/repo-boundary.md in agentflow.",
		r.Command, r.Target.Label(), r.Home.Label(), r.Target.Label(), name)
	if r.Detail != "" {
		msg += " " + r.Detail
	}
	if r.Hint != "" {
		msg += " " + r.Hint
	}
	return msg
}

// Checker checks command lines against the home repository.
type Checker struct {
	Home Repo
	// Cwd is the folder the command line starts in.
	Cwd string
	// Resolve finds the repository of a folder.
	Resolve Resolver
	// Getenv reads the environment the command runs in (default os.Getenv).
	Getenv func(string) string
	// UserHome expands ~ and a bare cd (default os.UserHomeDir).
	UserHome string
	// Allow decides whether a command that changes another repository may run
	// (personal boundary.allow). nil allows none: the default.
	Allow func(Crossing) bool
	// FetchIsRead treats `git fetch` into another repository as a read when it
	// writes no local branch (personal boundary.fetch_is_read).
	FetchIsRead bool
	// Linked reports whether dir is in a linked worktree (default: ask git).
	// Only consulted for local writes an allowance may cover.
	Linked func(dir string) bool
}

// Check returns a refusal when cmd changes a repository other than the home one.
func (c *Checker) Check(cmd string) *Refusal {
	_, r := c.CheckAll(cmd)
	return r
}

// CheckAll is Check that also returns the crossings Allow let through. A
// remote or release crossing must be the only command on its line, so that
// the target's policy judges the whole line.
func (c *Checker) CheckAll(cmd string) ([]Crossing, *Refusal) {
	if c.Home.CommonDir == "" || c.Resolve == nil {
		return nil, nil
	}
	if c.Linked == nil {
		c.Linked = LinkedWorktree
	}
	out, r := c.check(cmd)
	if r != nil {
		return nil, r
	}
	for _, x := range out {
		if (x.Class == ClassRemote || x.Class == ClassRelease) && len(SimpleCommands(cmd)) > 1 {
			return nil, &Refusal{Command: x.Command, Home: c.Home, Target: x.Target, Class: x.Class,
				Detail: "boundary.allow lets a " + x.Class + " command into another repository run only on its own, as the single command of the line: run it alone."}
		}
	}
	return out, nil
}

// LinkedWorktree reports whether dir is inside a linked worktree, not a
// primary checkout.
func LinkedWorktree(dir string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--path-format=absolute", "--absolute-git-dir", "--git-common-dir")
	cmd.Env = cleanGitEnv()
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	lines := strings.Fields(string(out))
	return len(lines) == 2 && realPath(lines[0]) != realPath(lines[1])
}

func (c *Checker) check(cmd string) ([]Crossing, *Refusal) {
	c.defaults()
	if len(cmd) > MaxLine {
		return nil, &Refusal{Command: "", Home: c.Home, Unparsed: fmt.Sprintf("longer than %d bytes", MaxLine)}
	}
	st := &state{c: c, cwd: c.Cwd, env: &scope{vars: map[string]string{}}, b: &budget{resolved: map[string]bool{}}}
	if r := st.line(cmd, level{}); r != nil {
		return nil, r
	}
	if r := st.over(cmd); r != nil {
		return nil, r
	}
	return st.b.crossings, nil
}

func (c *Checker) defaults() {
	if c.Getenv == nil {
		c.Getenv = os.Getenv
	}
	if c.UserHome == "" {
		c.UserHome, _ = os.UserHomeDir()
	}
}

// CommandDir returns the folder the command line's first real command runs
// in: Cwd after the leading cd, pushd and popd commands joined by && or ;, as
// in `cd ../other && git commit -m ...`. Folders resolve as Check resolves
// them ($VAR, ~ and relative paths). It returns Cwd for a line it does not
// follow, such as one longer than MaxLine.
func (c *Checker) CommandDir(cmd string) string {
	c.defaults()
	if len(cmd) > MaxLine {
		return c.Cwd
	}
	st := &state{c: c, cwd: c.Cwd, env: &scope{vars: map[string]string{}}, b: &budget{resolved: map[string]bool{}}}
	var words []string
	// step applies one simple command; it reports false at the first one that
	// does not change folder.
	step := func() bool {
		w := words
		words = nil
		if len(w) == 0 {
			return true
		}
		switch filepath.Base(w[0]) {
		case "cd", "pushd", "popd":
			_ = st.run(w, nil, "", false, level{})
			return st.b.unparsed == ""
		}
		return false
	}
	for _, t := range lex(cmd).tokens {
		switch t.op {
		case "":
			words = append(words, t.word)
		case "&&", ";":
			if !step() {
				return st.cwd
			}
		default:
			return st.cwd
		}
	}
	step()
	return st.cwd
}

// The limits below keep the work for one command line linear in its
// length, so that the hooks answer well within their time limit. A line
// past any of them is refused, not passed.
const (
	// MaxLine is the longest command line Check reads.
	MaxLine = 256 << 10
	// maxSplits is how many env -S command lines one simple command may hold.
	maxSplits = 4
	// maxChdirs is how many folder changes (env -C, sudo -D) one simple
	// command may hold.
	maxChdirs = 8
	// maxPath is the longest folder the checker follows, as PATH_MAX.
	maxPath = 4096
	// maxLineChdirs is how many folder changes (cd, pushd, env -C, git -C)
	// one line may hold.
	maxLineChdirs = 1024
	// maxResolves is how many different folders one line may make the
	// checker look up with git.
	maxResolves = 64
	// maxDepth is how deeply shells (bash -c, eval) may nest.
	maxDepth = 4
	// maxSubDepth is how deeply command substitutions may nest.
	maxSubDepth = 8
)

// level is how deeply the text being read is nested in shells and in
// command substitutions.
type level struct{ shells, subs int }

func (l level) shell() level { return level{l.shells + 1, l.subs} }
func (l level) sub() level   { return level{l.shells, l.subs + 1} }

// tooDeep says which nesting limit l is past, or "".
func (l level) tooDeep() string {
	switch {
	case l.shells > maxDepth:
		return fmt.Sprintf("shells nested more than %d deep", maxDepth)
	case l.subs > maxSubDepth:
		return fmt.Sprintf("command substitutions nested more than %d deep", maxSubDepth)
	}
	return ""
}

// budget is shared by everything that reads one line: the first limit the
// line goes past, and the folders looked up so far.
type budget struct {
	unparsed string
	resolved map[string]bool
	chdirs   int
	// crossings are the commands into other repositories Allow let through.
	crossings []Crossing
}

// chdir counts one folder change and reports whether the line is still
// within maxLineChdirs.
func (st *state) chdir() bool {
	if st.b.chdirs++; st.b.chdirs > maxLineChdirs {
		st.limit(fmt.Sprintf("more than %d folder changes", maxLineChdirs))
		return false
	}
	return true
}

// scope holds the variables exported in a shell; a subshell sees its
// parent's through up, so starting one copies nothing.
type scope struct {
	vars map[string]string
	up   *scope
}

func (s *scope) get(k string) (string, bool) {
	for ; s != nil; s = s.up {
		if v, ok := s.vars[k]; ok {
			return v, true
		}
	}
	return "", false
}

type state struct {
	c     *Checker
	cwd   string
	stack []string
	env   *scope // exported in this command line
	b     *budget
}

// limit records the first limit the line goes past.
func (st *state) limit(why string) {
	if st.b.unparsed == "" {
		st.b.unparsed = why
	}
}

// over refuses cmd when the line went past a limit.
func (st *state) over(cmd string) *Refusal {
	if st.b.unparsed == "" {
		return nil
	}
	return &Refusal{Command: cmd, Home: st.c.Home, Unparsed: st.b.unparsed}
}

// resolve looks up the repository of dir, at most maxResolves different
// folders per line.
func (st *state) resolve(dir string) (Repo, bool) {
	if !st.b.resolved[dir] {
		if len(st.b.resolved) >= maxResolves {
			st.limit(fmt.Sprintf("more than %d folders to look up", maxResolves))
			return Repo{}, false
		}
		st.b.resolved[dir] = true
	}
	return st.c.Resolve(dir)
}

func (st *state) line(cmd string, d level) *Refusal {
	if why := d.tooDeep(); why != "" {
		st.limit(why)
		return st.over(cmd)
	}
	lx := lex(cmd)
	for _, sub := range lx.subs {
		if r := st.fork().line(sub, d.sub()); r != nil {
			return r
		}
	}
	var words []string
	skipNext := false
	flush := func() *Refusal {
		w := words
		words = nil
		if len(w) == 0 {
			return nil
		}
		if r := st.simple(w, d); r != nil || st.b.unparsed == "" {
			return r
		}
		return st.over(strings.Join(w, " "))
	}
	for _, t := range lx.tokens {
		if t.op == "" {
			if skipNext {
				skipNext = false
				continue
			}
			words = append(words, t.word)
			continue
		}
		if t.op == "redir" {
			skipNext = true
			continue
		}
		if r := flush(); r != nil {
			return r
		}
		switch t.op {
		case "(":
			st.stack = append(st.stack, st.cwd)
		case ")":
			if n := len(st.stack); n > 0 {
				st.cwd, st.stack = st.stack[n-1], st.stack[:n-1]
			}
		}
	}
	return flush()
}

// fork starts a subshell: what it exports and where it goes stay in it.
func (st *state) fork() *state {
	return &state{c: st.c, cwd: st.cwd, env: &scope{vars: map[string]string{}, up: st.env}, b: st.b}
}

var assignRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// simple checks one simple command.
func (st *state) simple(words []string, d level) *Refusal {
	u := unwrap(words)
	if u.unparsed != "" {
		st.limit(u.unparsed)
		return st.over(strings.Join(words, " "))
	}
	// The reading before phase 11 dropped every option word of a prefix. Where
	// it sees another program, that one is checked too, so that no command it
	// refused is allowed now (sudo -h git ..., exec -a git ...).
	legacyEnv := map[string]string{}
	if legacy := legacyStrip(words, legacyEnv); len(legacy) > 0 && !slices.Equal(legacy, u.words) {
		if r := st.fork().run(legacy, legacyEnv, "", false, d); r != nil {
			return r
		}
	}
	return st.run(u.words, u.env, u.chdir, u.xargs, d)
}

// run checks one simple command after its prefixes: words[0] is the
// program, env its assignments and chdir the folder a prefix runs it in.
func (st *state) run(words []string, env map[string]string, chdir string, xargs bool, depth level) *Refusal {
	if len(words) == 0 {
		return nil
	}
	lookup := func(k string) string {
		if v, ok := env[k]; ok {
			return v
		}
		if v, ok := st.env.get(k); ok {
			return v
		}
		return st.c.Getenv(k)
	}
	if chdir != "" {
		// env -C and sudo -D run the command in another folder; the shell
		// itself stays where it is.
		saved := st.cwd
		st.cwd = st.dir(chdir, lookup)
		defer func() { st.cwd = saved }()
	}
	if args, ok := AgentflowArgs(words); ok {
		if xargs {
			args = append(slices.Clone(args), InputArgs) // xargs adds words from its input
		}
		return st.agentflow(args, strings.Join(words, " "))
	}
	// zsh runs =gh as the gh on PATH.
	name, args := filepath.Base(strings.TrimPrefix(words[0], "=")), words[1:]
	switch name {
	case "cd", "pushd":
		if name == "pushd" {
			st.stack = append(st.stack, st.cwd)
		}
		st.cwd = st.dir(firstArg(args), lookup)
	case "popd":
		if n := len(st.stack); n > 0 {
			st.cwd, st.stack = st.stack[n-1], st.stack[:n-1]
		}
	case "export":
		for _, a := range args {
			if k, v, ok := strings.Cut(a, "="); ok {
				st.env.vars[k] = v
			}
		}
	case "bash", "sh", "zsh", "dash", "ksh", "fish":
		commands, _ := shellArgs(name, args)
		for _, c := range commands {
			if r := st.fork().line(c, depth.shell()); r != nil {
				return r
			}
		}
	case "eval":
		return st.fork().line(strings.Join(args, " "), depth.shell())
	case "git":
		return st.git(args, lookup, strings.Join(words, " "), words)
	case "gh":
		return st.gh(args, lookup, strings.Join(words, " "), words)
	}
	return nil
}

// legacyStrip is the prefix reading of phases 7 to 10: assignments, then
// env, sudo, timeout and the like with every word that starts with a dash.
func legacyStrip(words []string, env map[string]string) []string {
	for len(words) > 0 && assignRe.MatchString(words[0]) {
		k, v, _ := strings.Cut(words[0], "=")
		env[k] = v
		words = words[1:]
	}
	for len(words) > 0 {
		switch filepath.Base(words[0]) {
		case "env":
			words = words[1:]
		options:
			for len(words) > 0 {
				switch {
				case words[0] == "-u" || words[0] == "-C" || words[0] == "-S":
					words = words[min(2, len(words)):]
				case strings.HasPrefix(words[0], "-"):
					words = words[1:]
				case assignRe.MatchString(words[0]):
					k, v, _ := strings.Cut(words[0], "=")
					env[k] = v
					words = words[1:]
				default:
					break options
				}
			}
		case "command", "builtin", "exec", "time", "nohup", "nice", "sudo", "xargs", "timeout":
			timeout := filepath.Base(words[0]) == "timeout"
			words = words[1:]
			for len(words) > 0 && strings.HasPrefix(words[0], "-") {
				words = words[1:]
			}
			if timeout && len(words) > 0 {
				words = words[1:] // the duration
			}
		default:
			return words
		}
	}
	return words
}

// wrapper describes a command prefix that runs the command after its options.
type wrapper struct {
	short   string   // short options that take a value, attached or as the next word
	attach  string   // short options whose value can only be attached (xargs -i{})
	long    []string // long options that take a value (--user x or --user=x)
	chdir   []string // options whose value is the folder the command runs in
	split   []string // options whose value is itself a command line (env -S)
	assigns bool     // NAME=value words may sit among the options
	skip    int      // operands before the command (timeout's duration)
}

// wrappers are the command prefixes the boundary sees through, with the
// options of the GNU, BSD and macOS forms that take a value. An option that
// takes a value must be listed, or its value would be read as the program.
var wrappers = map[string]wrapper{
	"env": {short: "uCSPa", long: []string{"unset", "chdir", "split-string", "argv0"},
		chdir: []string{"C", "chdir"}, split: []string{"S", "split-string"}, assigns: true},
	"sudo": {short: "CDcgpRrTtUu", attach: "h", long: []string{"close-from", "chdir", "group", "host", "prompt", "chroot",
		"role", "command-timeout", "type", "other-user", "user", "login-class"}, chdir: []string{"D", "chdir"}, assigns: true},
	"doas":    {short: "uCa"},
	"nice":    {short: "n", long: []string{"adjustment"}},
	"timeout": {short: "ks", long: []string{"kill-after", "signal"}, skip: 1},
	"xargs": {short: "adEILnPsJRS", attach: "eil", long: []string{"arg-file", "delimiter", "max-args",
		"max-procs", "max-chars", "process-slot-var"}},
	"exec":       {short: "a"},
	"time":       {short: "fo", long: []string{"format", "output"}},
	"command":    {},
	"builtin":    {},
	"nohup":      {},
	"setsid":     {},
	"unbuffer":   {},
	"stdbuf":     {short: "ioe", long: []string{"input", "output", "error"}},
	"caffeinate": {short: "tw"},
}

// unwrapped is a simple command with its prefixes read: the program and
// its arguments, the assignments, the folder a prefix runs it in (env -C,
// sudo -D) relative to the current one or "", whether xargs adds words, and
// the limit the prefixes go past, if any (too many env -S or folder
// changes, or a folder that is too long).
type unwrapped struct {
	words    []string
	env      map[string]string
	chdir    string
	xargs    bool
	unparsed string
}

// unwrap drops everything before the program: assignments, shell keywords
// and prefixes such as env, sudo and timeout with their options and option
// values, however they are combined.
func unwrap(words []string) unwrapped {
	u := unwrapped{env: map[string]string{}}
	splits, chdirs := 0, 0
	for len(words) > 0 {
		w := words[0]
		if shellKeywords[w] {
			words = words[1:]
			continue
		}
		if assignRe.MatchString(w) {
			k, v, _ := strings.Cut(w, "=")
			u.env[k] = v
			words = words[1:]
			continue
		}
		name := ProgramName(w)
		spec, ok := wrappers[name]
		if !ok {
			break
		}
		u.xargs = u.xargs || name == "xargs"
		words = words[1:]
		set := func(names []string, value string) {
			switch {
			case slices.ContainsFunc(names, func(n string) bool { return slices.Contains(spec.chdir, n) }):
				if chdirs++; chdirs > maxChdirs {
					u.unparsed = fmt.Sprintf("more than %d folder changes in one command", maxChdirs)
					words = nil
					return
				}
				if u.chdir = joinDir(u.chdir, value); len(u.chdir) > maxPath {
					u.unparsed = fmt.Sprintf("a folder longer than %d bytes", maxPath)
					words = nil
					return
				}
			case slices.ContainsFunc(names, func(n string) bool { return slices.Contains(spec.split, n) }):
				if splits++; splits > maxSplits {
					u.unparsed = fmt.Sprintf("more than %d env -S command lines", maxSplits)
					words = nil
					return
				}
				// env -S reads \_ as a space.
				words = append(lex(strings.ReplaceAll(value, `\_`, " ")).words(), words...)
			}
		}
	options:
		for len(words) > 0 {
			w := words[0]
			switch {
			case w == "--":
				words = words[1:]
				break options
			case spec.assigns && assignRe.MatchString(w):
				k, v, _ := strings.Cut(w, "=")
				u.env[k] = v
				words = words[1:]
				continue
			case !strings.HasPrefix(w, "-"):
				break options
			}
			words = words[1:]
			if long, ok := strings.CutPrefix(w, "--"); ok {
				name, value, has := strings.Cut(long, "=")
				// GNU programs take any unique prefix of a long option, so
				// every value option name starts with counts (--c=DIR, --sp=).
				names := longMatches(spec.long, name)
				if !has && len(names) > 0 && len(words) > 0 {
					value, words, has = words[0], words[1:], true
				}
				if has {
					set(names, value)
				}
				continue
			}
			for j := 1; j < len(w); j++ {
				c := w[j : j+1]
				if strings.Contains(spec.attach, c) {
					break
				}
				if !strings.Contains(spec.short, c) {
					continue
				}
				value := w[j+1:]
				if value == "" && len(words) > 0 {
					value, words = words[0], words[1:]
				}
				set([]string{c}, value)
				break
			}
		}
		words = words[min(spec.skip, len(words)):]
	}
	if u.unparsed != "" {
		words = nil
	}
	u.words = words
	return u
}

// longMatches are the names in long that name abbreviates: itself, or each
// one it is a prefix of.
func longMatches(long []string, name string) []string {
	if name == "" {
		return nil
	}
	if slices.Contains(long, name) {
		return []string{name}
	}
	var out []string
	for _, l := range long {
		if strings.HasPrefix(l, name) {
			out = append(out, l)
		}
	}
	return out
}

// joinDir resolves folder p against base, where both may be relative.
func joinDir(base, p string) string {
	if base == "" || filepath.IsAbs(p) || strings.HasPrefix(p, "~") {
		return p
	}
	return filepath.Join(base, p)
}

// AgentflowArgs reports whether words run agentflow, and returns its
// arguments after the program and an optional --native-client NAME. It finds
// the program by name, by the path of the Claude Code plugin's launcher
// (scripts/launch) or of a cached build, or through go run.
func AgentflowArgs(words []string) ([]string, bool) {
	if len(words) == 0 {
		return nil, false
	}
	program, args := words[0], words[1:]
	switch name := ProgramName(program); {
	case name == "agentflow":
	case name == "launch" && (strings.Contains(strings.ToLower(program), "agentflow") || strings.Contains(program, "CLAUDE_PLUGIN_ROOT")):
	case name == "go" && len(args) > 1 && args[0] == "run" && ProgramName(args[1]) == "agentflow":
		args = args[2:]
	default:
		return nil, false
	}
	if len(args) > 1 && args[0] == "--native-client" {
		args = args[2:]
	}
	return args, true
}

// aiReads are the agentflow ai commands that change no session or worktree.
var aiReads = map[string]bool{"status": true, "harnesses": true, "doctor": true, "history": true, "usage": true}

// agentflowAIWrite reports whether args (after the program) run an ai
// command that is not a read. Words xargs adds (InputArgs) where the
// command is named count as a write: they could name any command.
func agentflowAIWrite(args []string) bool {
	switch {
	case len(args) == 0:
		return false
	case args[0] == InputArgs:
		return true
	case args[0] != "ai" || len(args) < 2 || strings.HasPrefix(args[1], "-"):
		return false
	case args[1] == InputArgs:
		return true
	case aiReads[args[1]]:
		return false
	case args[1] == "compare" && len(args) > 2 && args[2] == "status":
		return false
	}
	return true
}

// agentflow refuses an agentflow ai command that acts on another repository
// because it runs in that repository's folder: ai cancel, ai respond, ai
// send and ai resume reach that repository's sessions (they act on the
// sessions of the folder they run in), and ai run, ai draft and the like
// start sessions there. Other agentflow commands are left to the git hooks
// and the never-list.
func (st *state) agentflow(args []string, cmd string) *Refusal {
	if !agentflowAIWrite(args) {
		return nil
	}
	repo, ok := st.resolve(filepath.Clean(st.cwd))
	if !ok || Same(repo, st.c.Home) {
		return nil
	}
	return st.refuse(cmd, repo)
}

func firstArg(args []string) string {
	for _, a := range args {
		if a == "--" || (strings.HasPrefix(a, "-") && a != "-") {
			continue
		}
		return a
	}
	return ""
}

var envRefRe = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?`)

// dir resolves a folder argument against the current folder.
func (st *state) dir(p string, lookup func(string) string) string {
	if p == "" || p == "~" {
		return st.c.UserHome
	}
	if p == "-" || !st.chdir() {
		return st.cwd
	}
	p = st.refs(p, lookup)
	if strings.HasPrefix(p, "~/") {
		p = filepath.Join(st.c.UserHome, p[2:])
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(st.cwd, p)
	}
	if p = filepath.Clean(p); len(p) > maxPath {
		st.limit(fmt.Sprintf("a folder longer than %d bytes", maxPath))
		return st.cwd
	}
	return p
}

// refs replaces each $NAME and ${NAME} in p with its value. A result
// longer than maxPath is refused (the line goes past a limit) rather than
// built, so that repeated references cannot grow without bound.
func (st *state) refs(p string, lookup func(string) string) string {
	if !strings.Contains(p, "$") {
		return p
	}
	var b strings.Builder
	last := 0
	for _, m := range envRefRe.FindAllStringSubmatchIndex(p, -1) {
		b.WriteString(p[last:m[0]])
		b.WriteString(lookup(p[m[2]:m[3]]))
		last = m[1]
		if b.Len() > maxPath {
			st.limit(fmt.Sprintf("a folder longer than %d bytes", maxPath))
			return ""
		}
	}
	b.WriteString(p[last:])
	return b.String()
}

func (st *state) refuse(cmd string, target Repo) *Refusal {
	return &Refusal{Command: cmd, Home: st.c.Home, Target: target}
}

// cross handles a command that changes another repository: Allow may let it
// through, otherwise it is refused, naming the setting that would allow it.
func (st *state) cross(cmd string, words []string, target Repo, class, detail string) *Refusal {
	r := &Refusal{Command: cmd, Home: st.c.Home, Target: target, Class: class, Detail: detail}
	if class == ClassAdmin || detail != "" {
		return r
	}
	x := Crossing{Command: cmd, Words: words, Target: target, Class: class}
	if st.c.Allow != nil && st.c.Allow(x) {
		st.b.crossings = append(st.b.crossings, x)
		return nil
	}
	if st.c.Home.Slug != "" && target.Slug != "" {
		r.Hint = fmt.Sprintf("To allow it deliberately, the owner can add a boundary.allow entry with from: %s, to: %s and actions: [%s] to ~/.agentflow/config.yml; the target's own policy still applies.",
			st.c.Home.Slug, target.Slug, class)
	}
	return r
}

// ---- git ----

// gitReads are subcommands that never change the repository.
var gitReads = map[string]bool{
	"status": true, "log": true, "show": true, "diff": true, "rev-parse": true, "ls-files": true,
	"ls-tree": true, "ls-remote": true, "blame": true, "annotate": true, "grep": true, "describe": true,
	"cat-file": true, "shortlog": true, "rev-list": true, "merge-base": true, "show-ref": true,
	"for-each-ref": true, "name-rev": true, "show-branch": true, "whatchanged": true, "range-diff": true,
	"diff-tree": true, "diff-files": true, "diff-index": true, "count-objects": true, "check-ignore": true,
	"check-attr": true, "check-ref-format": true, "var": true, "help": true, "version": true,
	"verify-commit": true, "verify-tag": true, "cherry": true, "archive": true,
}

// gitAnywhere are subcommands that do not act on an existing repository.
var gitAnywhere = map[string]bool{"clone": true, "init": true, "help": true, "version": true}

func (st *state) git(args []string, lookup func(string) string, cmd string, words []string) *Refusal {
	dir := st.cwd
	gitDir, workTree := lookup("GIT_DIR"), lookup("GIT_WORK_TREE")
	i := 0
	for ; i < len(args) && strings.HasPrefix(args[i], "-"); i++ {
		a := args[i]
		switch {
		case a == "-C" && i+1 < len(args):
			i++
			if !st.chdir() {
				return st.over(cmd)
			}
			if dir = filepath.Clean(resolveAgainst(dir, st.expand(args[i], lookup))); len(dir) > maxPath {
				st.limit(fmt.Sprintf("a folder longer than %d bytes", maxPath))
				return st.over(cmd)
			}
		case (a == "--git-dir" || a == "--work-tree" || a == "-c" || a == "--namespace" || a == "--config-env") && i+1 < len(args):
			i++
			switch a {
			case "--git-dir":
				gitDir = args[i]
			case "--work-tree":
				workTree = args[i]
			}
		case strings.HasPrefix(a, "--git-dir="):
			gitDir = strings.TrimPrefix(a, "--git-dir=")
		case strings.HasPrefix(a, "--work-tree="):
			workTree = strings.TrimPrefix(a, "--work-tree=")
		case a == "--version" || a == "--help" || a == "-h":
			return nil
		}
	}
	if i >= len(args) {
		return nil
	}
	sub, rest := args[i], args[i+1:]
	if gitAnywhere[sub] {
		return nil
	}
	target := dir
	switch {
	case gitDir != "":
		target = resolveAgainst(dir, st.expand(gitDir, lookup))
	case workTree != "":
		target = resolveAgainst(dir, st.expand(workTree, lookup))
	}
	repo, ok := st.resolve(filepath.Clean(target))
	if !ok {
		return nil
	}
	if !Same(repo, st.c.Home) {
		if gitRead(sub, rest) || (st.c.FetchIsRead && sub == "fetch" && fetchKeepsBranches(rest)) {
			return nil
		}
		class := gitClass(sub, rest)
		detail := ""
		if class == ClassLocal && st.c.Allow != nil && sub != "fetch" && sub != "worktree" {
			where := filepath.Clean(target)
			if !st.c.Linked(where) {
				detail = "boundary.allow lets local writes into another repository run only in one of its linked worktrees, never in its primary checkout: create one with `git -C " + where + " worktree add ...` and work there."
			}
		}
		return st.cross(cmd, words, repo, class, detail)
	}
	if sub == "push" {
		if slug := pushURLSlug(rest); slug != "" && st.c.Home.Slug != "" && slug != st.c.Home.Slug {
			return st.refuse(cmd, Repo{Slug: slug})
		}
	}
	return nil
}

func (st *state) expand(p string, lookup func(string) string) string {
	p = st.refs(p, lookup)
	if p == "~" {
		return st.c.UserHome
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(st.c.UserHome, p[2:])
	}
	return p
}

func resolveAgainst(base, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(base, p)
}

// gitAdmin are git subcommands that change a repository's configuration or
// rewrite refs or history directly: no allowance covers them in another
// repository.
var gitAdmin = map[string]bool{
	"config": true, "remote": true, "update-ref": true, "symbolic-ref": true, "replace": true,
	"filter-branch": true, "filter-repo": true, "hook": true, "gc": true, "prune": true,
	"reflog": true, "maintenance": true, "submodule": true,
}

// gitClass returns the action class of a git write to another repository.
// A fetch, pull or push that names a path or URL instead of a remote, or a
// refspec that writes a ref outside the branches and tags, is admin: with it
// a session could rewrite the target's remote-tracking refs, such as
// origin/HEAD, from which the target's committed policy is read.
func gitClass(sub string, args []string) string {
	if gitAdmin[sub] {
		return ClassAdmin
	}
	switch sub {
	case "fetch", "pull":
		if !fetchPlain(args) {
			return ClassAdmin
		}
		return ClassLocal
	case "push":
	default:
		return ClassLocal
	}
	release := false
	for _, a := range args {
		switch {
		case a == "--mirror" || a == "--all" || a == "--branches" || a == "--prune" || strings.HasPrefix(a, "--receive-pack") || strings.HasPrefix(a, "--exec"):
			return ClassAdmin
		case a == "--tags" || a == "--follow-tags":
			release = true
		}
	}
	remote, refspecs := remoteAndRefspecs(args)
	if remote != "" && !plainRemote(remote) {
		return ClassAdmin // a push to a path or URL rather than to a remote
	}
	for _, r := range refspecs {
		dst := strings.TrimPrefix(r, "+")
		if _, d, ok := strings.Cut(dst, ":"); ok {
			dst = d
		}
		switch {
		case strings.HasPrefix(dst, "refs/tags/"):
			release = true
		case strings.HasPrefix(dst, "refs/") && !strings.HasPrefix(dst, "refs/heads/"):
			return ClassAdmin
		}
	}
	if release {
		return ClassRelease
	}
	return ClassRemote
}

// gitValued are options of fetch, pull and push whose value is a separate word.
var gitValued = map[string]bool{"-o": true, "--push-option": true, "--depth": true, "--deepen": true,
	"--shallow-since": true, "--shallow-exclude": true, "-j": true, "--jobs": true, "--negotiation-tip": true,
	"--server-option": true, "--filter": true, "--refmap": true, "--upload-pack": true, "--receive-pack": true,
	"--exec": true, "--repo": true, "-s": true, "--strategy": true, "-X": true, "--strategy-option": true}

// remoteAndRefspecs returns the first positional of a fetch, pull or push
// (the remote) and the rest (the refspecs).
func remoteAndRefspecs(args []string) (string, []string) {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") {
			if gitValued[a] {
				i++
			}
			continue
		}
		pos = append(pos, a)
	}
	if len(pos) == 0 {
		return "", nil
	}
	return pos[0], pos[1:]
}

// plainRemote reports whether s names a configured remote rather than a
// path or URL: a plain name, not "." or "..".
func plainRemote(s string) bool {
	if s == "." || s == ".." || strings.ContainsAny(s, "/:\\@~$") {
		return false
	}
	return s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-") == ""
}

// fetchPlain reports whether a fetch or pull only updates what a configured
// remote's own refspecs name: a plain remote, refspecs without a destination
// or a +, and none of the options that change where refs go or what runs.
func fetchPlain(args []string) bool {
	for _, a := range args {
		if a == "--update-head-ok" || a == "-u" || a == "--multiple" || strings.HasPrefix(a, "--refmap") || strings.HasPrefix(a, "--recurse-submodules") ||
			strings.HasPrefix(a, "--upload-pack") || strings.HasPrefix(a, "--update-shallow") || a == "--stdin" {
			return false
		}
	}
	remote, refspecs := remoteAndRefspecs(args)
	if remote != "" && !plainRemote(remote) {
		return false
	}
	for _, r := range refspecs {
		if strings.HasPrefix(r, "+") || strings.Contains(r, ":") {
			return false
		}
	}
	return true
}

// fetchKeepsBranches reports whether `git fetch` with these arguments writes
// no local branch and no ref its remote's own refspecs do not name (see
// fetchPlain). Remote-tracking refs, tags and FETCH_HEAD still change.
func fetchKeepsBranches(args []string) bool {
	return fetchPlain(args)
}

// gitRead reports whether a git subcommand with these arguments only reads.
func gitRead(sub string, args []string) bool {
	if gitReads[sub] {
		return true
	}
	has := func(flags ...string) bool {
		for _, a := range args {
			for _, f := range flags {
				if a == f || strings.HasPrefix(a, f+"=") {
					return true
				}
			}
		}
		return false
	}
	positional := 0
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			positional++
		}
	}
	switch sub {
	case "branch":
		if has("-d", "-D", "--delete", "-m", "-M", "--move", "-c", "-C", "--copy", "-u", "--set-upstream-to", "--unset-upstream", "-f", "--force", "--edit-description", "-t", "--track") {
			return false
		}
		return positional == 0 || has("-l", "--list", "-a", "--all", "-r", "--remotes", "--contains", "--merged", "--no-merged", "--points-at")
	case "tag":
		if has("-d", "--delete", "-a", "--annotate", "-s", "--sign", "-f", "--force", "-m", "--message", "-F", "--file", "-u") {
			return false
		}
		return positional == 0 || has("-l", "--list", "--contains", "--points-at", "--merged", "--no-merged", "-v", "--verify")
	case "remote":
		return len(args) == 0 || args[0] == "-v" || args[0] == "--verbose" || args[0] == "show" || args[0] == "get-url"
	case "config":
		if has("--get", "--get-all", "--get-regexp", "--get-urlmatch", "--list", "-l", "--show-origin", "--show-scope") {
			return !has("--unset", "--unset-all", "--add", "--replace-all", "--rename-section", "--remove-section", "-e", "--edit")
		}
		if len(args) > 0 && (args[0] == "get" || args[0] == "list") {
			return true
		}
		return positional == 1 && !has("--unset", "--unset-all", "--add", "--replace-all", "--rename-section", "--remove-section", "-e", "--edit")
	case "stash":
		return len(args) > 0 && (args[0] == "list" || args[0] == "show")
	case "worktree":
		return len(args) > 0 && args[0] == "list"
	case "notes":
		return len(args) > 0 && (args[0] == "list" || args[0] == "show")
	case "submodule":
		return len(args) > 0 && (args[0] == "status" || args[0] == "summary")
	case "reflog":
		return len(args) == 0 || args[0] == "show" || args[0] == "exists" || !slices.Contains([]string{"expire", "delete"}, args[0])
	case "symbolic-ref":
		return positional <= 1 && !has("-d", "--delete")
	case "fsck":
		return true
	}
	return false
}

var githubURLRe = regexp.MustCompile(`(?i)(?:^|[/@:])github\.com[:/]+([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?(?:[/#?]|$)`)

// slugFromURL returns the lower-case owner/name of a GitHub URL in s, or "".
func slugFromURL(s string) string {
	m := githubURLRe.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return strings.ToLower(m[1] + "/" + m[2])
}

// pushURLSlug returns the GitHub repository a `git push URL` names, or "".
func pushURLSlug(args []string) string {
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		return slugFromURL(a) // only the first positional is the repository
	}
	return ""
}

// ---- gh ----

// ghReadVerbs are gh subcommand verbs that only read.
var ghReadVerbs = map[string]bool{
	"view": true, "list": true, "ls": true, "diff": true, "checks": true, "status": true,
	"clone": true, "download": true, "watch": true, "verify": true, "check": true,
}

// ghUnscoped are gh command groups that do not act on a repository.
var ghUnscoped = map[string]bool{
	"auth": true, "config": true, "alias": true, "completion": true, "extension": true, "ext": true,
	"gist": true, "gpg-key": true, "ssh-key": true, "help": true, "version": true, "codespace": true,
	"org": true, "status": true, "search": true, "browse": true, "copilot": true, "attestation": true,
	"licenses": true, "preview": true,
}

// ghValued are gh flags that take a separate value, so their value is not a positional.
var ghValued = map[string]bool{
	"-R": true, "--repo": true, "-X": true, "--method": true, "-f": true, "-F": true, "--field": true,
	"--raw-field": true, "-H": true, "--header": true, "--input": true, "-q": true, "--jq": true,
	"-t": true, "--template": true, "--hostname": true, "-b": true, "--body": true, "--body-file": true,
	"--title": true, "-B": true, "--base": true, "--head": true, "-l": true, "--label": true,
	"-a": true, "--assignee": true, "-m": true, "--milestone": true, "--json": true, "-s": true,
	"--state": true, "-L": true, "--limit": true, "--subject": true, "-A": true, "--author-email": true,
	"--match-head-commit": true, "-c": true, "--comment": true, "-r": true, "--reason": true,
	"--cache": true, "-p": true, "--project": true, "--author": true, "--search": true,
}

// ghBooleans are short flags that ghValued lists as taking a value but that are
// booleans in the subcommand named first, so the word after them is a positional,
// such as the PR URL in `gh pr merge -s URL`.
var ghBooleans = map[string]map[string]bool{
	"pr merge":  {"-s": true, "-m": true, "-r": true},
	"pr review": {"-a": true, "-r": true, "-c": true},
}

// ghBoolean reports whether flag takes no value in the subcommand that
// positional names so far.
func ghBoolean(positional []string, flag string) bool {
	return len(positional) >= 2 && ghBooleans[positional[0]+" "+positional[1]][flag]
}

var apiRepoRe = regexp.MustCompile(`^/?repos/([^/?#]+)/([^/?#]+)`)

func (st *state) gh(args []string, lookup func(string) string, cmd string, words []string) *Refusal {
	explicit := ""
	method := ""
	fields := false
	var positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-R" || a == "--repo":
			if i+1 < len(args) {
				i++
				explicit = args[i]
			}
			continue
		case strings.HasPrefix(a, "--repo="):
			explicit = strings.TrimPrefix(a, "--repo=")
			continue
		case strings.HasPrefix(a, "-R") && len(a) > 2:
			explicit = a[2:]
			continue
		case a == "-X" || a == "--method":
			if i+1 < len(args) {
				i++
				method = strings.ToUpper(args[i])
			}
			continue
		case strings.HasPrefix(a, "--method="):
			method = strings.ToUpper(strings.TrimPrefix(a, "--method="))
			continue
		case strings.HasPrefix(a, "-X") && len(a) > 2:
			method = strings.ToUpper(a[2:])
			continue
		case a == "-f" || a == "-F" || a == "--field" || a == "--raw-field" || a == "--input" ||
			strings.HasPrefix(a, "--field=") || strings.HasPrefix(a, "--raw-field=") || strings.HasPrefix(a, "--input="):
			fields = true
		}
		if strings.HasPrefix(a, "-") {
			if ghValued[a] && !ghBoolean(positional, a) && i+1 < len(args) {
				i++
			}
			continue
		}
		positional = append(positional, a)
	}
	if len(positional) == 0 || ghUnscoped[positional[0]] {
		return nil
	}
	group := positional[0]
	write := false
	var target Repo
	targetKnown := false
	if group == "api" {
		write = (method != "" && method != "GET" && method != "HEAD") || (method == "" && fields)
		if len(positional) > 1 {
			if m := apiRepoRe.FindStringSubmatch(positional[1]); m != nil && !strings.HasPrefix(m[1], "{") {
				target, targetKnown = Repo{Slug: strings.ToLower(m[1] + "/" + strings.TrimSuffix(m[2], ".git"))}, true
			} else if m == nil {
				return nil // not repository-scoped (graphql, /user, /orgs/...)
			}
		}
	} else {
		verb := ""
		if len(positional) > 1 {
			verb = positional[1]
		}
		write = !ghReadVerbs[verb]
		// gh repo create|fork|delete|rename|edit NAME acts on the repository it names.
		if group == "repo" && len(positional) > 2 && write {
			target, targetKnown = Repo{Slug: ghSlug(positional[2])}, true
		}
	}
	if !write {
		return nil
	}
	if !targetKnown {
		switch {
		case explicit != "":
			target, targetKnown = Repo{Slug: ghSlug(explicit)}, true
		case lookup("GH_REPO") != "":
			target, targetKnown = Repo{Slug: ghSlug(lookup("GH_REPO"))}, true
		default:
			for _, p := range positional[1:] {
				if slug := slugFromURL(p); slug != "" {
					target, targetKnown = Repo{Slug: slug}, true
					break
				}
			}
		}
	}
	if !targetKnown {
		repo, ok := st.resolve(st.cwd)
		if !ok {
			return nil
		}
		target = repo
	}
	if !st.sameAsHome(target) {
		// gh takes the repository from a URL argument even when -R or GH_REPO
		// names another one, so every URL must name the same target.
		for _, p := range positional[1:] {
			if slug := slugFromURL(p); slug != "" && slug != target.Slug {
				return st.refuse(cmd, Repo{Slug: slug})
			}
		}
		return st.cross(cmd, words, target, ghClass(positional, args), "")
	}
	// gh takes the repository from a URL argument even when -R or GH_REPO names
	// another one, so every URL must name home too.
	for _, p := range positional[1:] {
		if slug := slugFromURL(p); slug != "" && !st.sameAsHome(Repo{Slug: slug}) {
			return st.refuse(cmd, Repo{Slug: slug})
		}
	}
	return nil
}

// ghAdminGroups are gh command groups that administer a repository.
var ghAdminGroups = map[string]bool{"repo": true, "secret": true, "variable": true, "ruleset": true}

// ghRemoteAPI are the repository API paths (after repos/OWNER/NAME/) whose
// writes count as remote. Writes to any other repository path, such as
// settings, branch protection, hooks, refs, contents or merges, are admin.
var ghRemoteAPI = []string{"issues", "pulls", "labels", "milestones", "statuses", "check-runs", "check-suites",
	"comments", "deployments", "dispatches", "actions/runs", "actions/workflows"}

// ghClass returns the action class of a gh write to another repository.
func ghClass(positional, args []string) string {
	group, verb := positional[0], ""
	if len(positional) > 1 {
		verb = positional[1]
	}
	if slices.ContainsFunc(args, func(a string) bool { return a == "--admin" || strings.HasPrefix(a, "--admin=") }) || ghAdminGroups[group] {
		return ClassAdmin
	}
	switch group {
	case "release":
		return ClassRelease
	case "workflow":
		if verb == "enable" || verb == "disable" {
			return ClassAdmin
		}
	case "api":
		if len(positional) < 2 {
			return ClassAdmin
		}
		p := strings.TrimLeft(positional[1], "/")
		m := apiRepoRe.FindStringSubmatch(p)
		if m == nil {
			return ClassAdmin
		}
		rest := strings.Trim(strings.TrimPrefix(p, strings.TrimLeft(m[0], "/")), "/")
		if i := strings.IndexAny(rest, "?#"); i >= 0 {
			rest = rest[:i]
		}
		switch {
		case rest == "releases" || strings.HasPrefix(rest, "releases/") || strings.HasPrefix(rest, "git/refs/tags") || rest == "git/tags" || strings.HasPrefix(rest, "git/tags/"):
			return ClassRelease
		case strings.HasPrefix(rest, "pulls/") && (strings.HasSuffix(rest, "/merge") || strings.HasSuffix(rest, "/update-branch")):
			return ClassAdmin
		case strings.HasPrefix(rest, "actions/workflows/") && !strings.HasSuffix(rest, "/dispatches"):
			return ClassAdmin
		}
		for _, prefix := range ghRemoteAPI {
			if rest == prefix || strings.HasPrefix(rest, prefix+"/") {
				return ClassRemote
			}
		}
		return ClassAdmin
	}
	return ClassRemote
}

// ghSlug normalises [HOST/]OWNER/REPO or a URL to lower-case owner/name.
func ghSlug(s string) string {
	if slug := slugFromURL(s); slug != "" {
		return slug
	}
	s = strings.TrimSuffix(strings.Trim(strings.ToLower(s), "/"), ".git")
	parts := strings.Split(s, "/")
	if len(parts) > 2 {
		parts = parts[len(parts)-2:]
	}
	return strings.Join(parts, "/")
}

// sameAsHome compares a target given by slug with the home repository.
func (st *state) sameAsHome(t Repo) bool {
	home := st.c.Home
	if t.CommonDir != "" {
		return Same(t, home)
	}
	if home.Slug == "" {
		_, name, ok := strings.Cut(t.Slug, "/")
		if !ok {
			name = t.Slug
		}
		return strings.EqualFold(name, home.Name())
	}
	if !strings.Contains(t.Slug, "/") {
		return strings.EqualFold(t.Slug, home.Name())
	}
	return t.Slug == home.Slug
}
