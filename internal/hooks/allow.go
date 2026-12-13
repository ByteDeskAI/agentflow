package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/policy"
	"github.com/Helms-AI/agentflow/internal/worktree"
)

// LoadUser reads the personal configuration for the boundary allowances and
// the commit identity, from the account's own ~/.agentflow only, never from
// AGENTFLOW_HOME; tests replace it. When it fails no allowance applies,
// which is the default behaviour.
var LoadUser = config.LoadAccountUser

// now is the clock allowances expire by; tests replace it.
var now = time.Now

// auditHome is the folder of the audit log; tests replace it.
var auditHome = config.AccountAgentflowHome

// personal returns the personal configuration, or nil when it cannot be read.
func personal() *config.User {
	u, err := LoadUser()
	if err != nil {
		return nil
	}
	return u
}

// checkBoundary checks cmd against the session's home and the personal
// boundary.allow entries. It returns the home, the crossings an allowance let
// through, and a refusal.
func checkBoundary(ctx context.Context, cmd, cwd string, u *config.User) (boundary.Repo, []boundary.Crossing, *boundary.Refusal) {
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	home, ok := SessionHome(ctx, cwd)
	if !ok {
		return home, nil, nil
	}
	c := &boundary.Checker{Home: home, Cwd: cwd, Resolve: boundary.GitResolver(ctx)}
	if u != nil && len(u.Boundary.Allow) > 0 {
		at := now()
		c.Allow = func(x boundary.Crossing) bool {
			_, ok := config.BoundaryAllows(u, home.Slug, x.Target.Slug, at, x.Class)
			return ok
		}
	}
	if u != nil {
		c.FetchIsRead = u.Boundary.FetchIsRead
	}
	crossings, refusal := c.CheckAll(cmd)
	return home, crossings, refusal
}

// targetPolicy is the policy of a repository a crossing changes, read from
// the configuration committed on its default branch, never from a working
// tree the session may have edited.
type targetPolicy struct {
	dir       string // a checkout of the target, or ""
	protected []string
	merge     bool // policy.coordinator_merge
	rules     config.Commit
	branch    string // the current branch of the crossing's checkout, or ""
}

// loadTargetPolicy finds the target's checkout and reads its committed
// policy. Without a checkout or a committed configuration it falls back to
// the default protected branches with merging off.
func loadTargetPolicy(ctx context.Context, x boundary.Crossing, u *config.User) targetPolicy {
	tp := targetPolicy{protected: config.DefaultProtected, rules: config.Commit{Types: config.DefaultTypes, SubjectMax: 72}}
	dir := x.Target.Dir
	if dir == "" && x.Target.Slug != "" {
		if found, err := worktree.Resolve(nil, u).FindCheckout(ctx, x.Target.Slug); err == nil && worktree.OriginSlug(ctx, found) == x.Target.Slug {
			dir = found
		}
	}
	if dir == "" {
		return tp
	}
	tp.dir = dir
	if x.Target.Dir != "" {
		tp.branch = gitOut(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD")
	}
	if raw, ok := committedConfig(ctx, dir); ok {
		if cfg, _, err := config.ParseRepoCore(raw); err == nil {
			tp.protected, tp.merge, tp.rules = cfg.Policy.ProtectedBranches, cfg.Policy.CoordinatorMerge, cfg.Commit
		}
	}
	return tp
}

// committedConfig reads .agentflow/config.yml from the default branch of
// origin in the checkout at dir.
func committedConfig(ctx context.Context, dir string) ([]byte, bool) {
	for _, ref := range []string{"refs/remotes/origin/HEAD", "refs/remotes/origin/main", "refs/remotes/origin/master"} {
		if gitOut(ctx, dir, "rev-parse", "--verify", "--quiet", ref) == "" {
			continue
		}
		for _, name := range []string{".agentflow/config.yml", ".devflow/config.yml"} {
			cmd := gitCmd(ctx, dir, "show", ref+":"+name)
			if out, err := cmd.Output(); err == nil {
				return out, true
			}
		}
		return nil, false
	}
	return nil, false
}

func gitCmd(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "GIT_DIR=") || strings.HasPrefix(kv, "GIT_WORK_TREE=") ||
			strings.HasPrefix(kv, "GIT_COMMON_DIR=") || strings.HasPrefix(kv, "GIT_INDEX_FILE=")
	})
	return cmd
}

func gitOut(ctx context.Context, dir string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := gitCmd(ctx, dir, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// policyCommand is the crossing as the never-list reads it: git's global
// options (-C DIR and the like) dropped, so that `git -C x push` is read as
// `git push`. gh commands are the whole line, which is the crossing alone.
func policyCommand(x boundary.Crossing, line string) string {
	if len(x.Words) == 0 || boundary.ProgramName(x.Words[0]) != "git" {
		return line
	}
	args := x.Words[1:]
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env":
			args = args[min(2, len(args)):]
		default:
			args = args[1:]
		}
	}
	words := []string{"git"}
	for _, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\n'\"\\$`;&|<>()*?[]#~{}") {
			a = shellQuote(a)
		}
		words = append(words, a)
	}
	return strings.Join(words, " ")
}

// targetForbidden applies the target's never-list to a remote or release
// crossing, whatever mode the home runs in.
func targetForbidden(ctx context.Context, x boundary.Crossing, line string, tp targetPolicy) string {
	mergeDir := tp.dir
	if mergeDir == "" {
		mergeDir, _ = os.Getwd()
	}
	never := policy.NeverOptions{CoordinatorMerge: tp.merge, MergeBase: func(cmd string) (string, error) { return MergeBase(ctx, mergeDir, cmd) }}
	reason := policy.ForbiddenWith(policyCommand(x, line), tp.protected, tp.branch, never)
	if reason == "" {
		return ""
	}
	return reason + " (decided by the policy committed in " + x.Target.Label() + ", which boundary.allow does not change)"
}

// auditCrossing appends one line to ~/.agentflow/audit.log for a command an
// allowance let into another repository: the home, the target, the class and
// the command's name, never its arguments.
func auditCrossing(client string, home, target boundary.Repo, class, command, result string) {
	dir, err := auditHome()
	if err != nil || os.MkdirAll(dir, 0o700) != nil {
		return
	}
	entry := map[string]any{
		"time": now().UTC().Format(time.RFC3339), "client": client, "class": "boundary", "action": "boundary.allow",
		"home": home.Label(), "target": target.Label(), "allow_class": class, "command": commandName(command), "result": result,
	}
	line, _ := json.Marshal(entry)
	f, err := os.OpenFile(filepath.Join(dir, "audit.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}

// commandName is the program and its subcommands, without options or values:
// "git push", "gh pr merge".
func commandName(cmd string) string {
	words, _ := boundary.Words(cmd)
	if len(words) == 0 {
		words = strings.Fields(cmd)
	}
	var out []string
	for i := 0; i < len(words) && len(out) < 3; i++ {
		w := words[i]
		if strings.HasPrefix(w, "-") {
			if w == "-C" || w == "-R" || w == "--repo" || w == "-c" {
				i++
			}
			continue
		}
		if len(out) > 0 && (strings.ContainsAny(w, "/=:.") || strings.IndexFunc(w, func(r rune) bool { return r >= '0' && r <= '9' }) >= 0) {
			break
		}
		out = append(out, boundary.ProgramName(w))
	}
	return strings.Join(out, " ")
}

// sessionCrossing decides a git hook in dir for a session whose home
// (AGENTFLOW_SESSION_REPO) is another repository. It returns "" when the
// session is home, or when an allowance covers every class (and the hook
// audits it), otherwise the refusal.
func sessionCrossing(ctx context.Context, dir, hook string, classes ...string) (string, bool) {
	session := os.Getenv(boundary.SessionEnv)
	if session == "" {
		return "", false
	}
	home, err := boundary.ResolveDir(ctx, session)
	if err != nil {
		return "", false
	}
	here, err := boundary.ResolveDir(ctx, dir)
	if err != nil || boundary.Same(home, here) {
		return "", false
	}
	if _, ok := config.BoundaryAllows(personal(), home.Slug, here.Slug, now(), classes...); ok {
		auditCrossing("git", home, here, strings.Join(classes, ","), hook, "allowed")
		return "", true
	}
	r := boundary.Refusal{Command: hook, Home: home, Target: here}
	if home.Slug != "" && here.Slug != "" {
		r.Hint = fmt.Sprintf("To allow it deliberately, the owner can add a boundary.allow entry with from: %s, to: %s and actions: [%s] to ~/.agentflow/config.yml.",
			home.Slug, here.Slug, strings.Join(classes, ", "))
	}
	return r.Message() + " (If you are a person in a shell that inherited it, run `unset " + boundary.SessionEnv + "`.)", false
}
