package aisession

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/gitx"
	"github.com/Helms-AI/agentflow/internal/harness"
)

// SafeGitEnv builds the runtime of gitx's safe commands from the phase 7
// rules ("Phase 9 safe worktree creation", "what runs"): git found on the
// session PATH (entries inside any worktree of the repositories containing
// workDirs dropped, then the system PATH), the account HOME from os/user,
// XDG_CONFIG_HOME only when it is outside every repository, LANG, LC_* and
// TZ, and an empty 0700 hooks folder and a private scratch folder under
// <home>/ai/git. delegate, aicompare and ai discard put it in their ctx
// with gitx.WithSafeEnv.
//
// In a test binary it sets gitx.SafeEnv.NoSystemConfig, so a runner's
// /etc/gitconfig cannot change what a test sees; it shows in env_names.
func SafeGitEnv(ctx context.Context, home string, workDirs []string) (gitx.SafeEnv, error) {
	if home == "" || !filepath.IsAbs(home) {
		return gitx.SafeEnv{}, errors.New("aisession: the agentflow home is not an absolute path")
	}
	acct, err := config.AccountHome()
	if err != nil || !filepath.IsAbs(acct) {
		return gitx.SafeEnv{}, errors.New("aisession: the account's home folder cannot be found")
	}
	if inside, _ := config.InsideRepository(acct); inside {
		return gitx.SafeEnv{}, errors.New("aisession: the account's home folder is inside a repository")
	}
	dirs, _, err := harness.SessionPATH(ctx, os.Getenv("PATH"), workDirs)
	if err != nil {
		return gitx.SafeEnv{}, errors.New("aisession: in a test binary, a PATH entry is outside the temporary directory")
	}
	path := append([]string{}, dirs...)
	for _, d := range systemPATH(isWindows()) {
		if !containsDir(path, d) {
			path = append(path, d)
		}
	}
	git := ""
	names := []string{"git"}
	if isWindows() {
		names = []string{"git.exe"}
	}
	for _, d := range path {
		for _, n := range names {
			p := filepath.Join(d, n)
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() && harness.SessionProgramOK(ctx, p, workDirs) {
				git = p
				break
			}
		}
		if git != "" {
			break
		}
	}
	if git == "" {
		return gitx.SafeEnv{}, errors.New("aisession: no git program on the session PATH")
	}
	e := gitx.SafeEnv{
		Git: git, Home: acct, PATH: path, NoSystemConfig: testing.Testing(),
		HooksDir: filepath.Join(home, storeDir, "git", "empty-hooks"),
		Scratch:  filepath.Join(home, storeDir, "git", "scratch"),
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" && filepath.IsAbs(x) {
		if inside, _ := config.InsideRepository(x); !inside {
			e.XDGConfigHome = x
		}
	}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k == "LANG" || k == "TZ" || strings.HasPrefix(k, "LC_") {
			e.Locale = append(e.Locale, kv)
		}
	}
	for _, d := range []string{e.HooksDir, e.Scratch} {
		if err := mkdirPrivate(d); err != nil {
			return gitx.SafeEnv{}, err
		}
	}
	return e, nil
}

func containsDir(list []string, d string) bool {
	for _, x := range list {
		if x == d {
			return true
		}
	}
	return false
}

// TerminalEnv is the phase 7 terminal environment of a process agentflow
// runs for a session's repository outside a session (lane 9.3's compare
// test command): the session environment without any credential_env
// value, with AGENTFLOW_SESSION_REPO set to sessionRepo, TMPDIR
// <tmpDir>/tmp (the caller creates it) and HOME the account's own.
// AGENTFLOW_ACP_SESSION is set (to "terminal"), so agentflow run by the
// command treats it as inside a session. It returns the NAME=value list and the
// PATH, for LookProgram. A refusal is unsafe_environment or test_guard.
func TerminalEnv(ctx context.Context, tmpDir, sessionRepo string, workDirs []string) ([]string, []string, error) {
	acct, _ := config.AccountHome()
	env, ref := buildEnv(ctx, envInput{
		Parent: os.Environ(), AccountHome: acct, SessionDir: tmpDir, HomeMode: config.AISessionHomeReal,
		WorkDirs: workDirs, Session: "terminal", Windows: isWindows(), SessionRepo: sessionRepo,
	})
	if ref != nil {
		return nil, nil, ref
	}
	return env.Terminal, env.PATH, nil
}

// LookProgram resolves a program as a session terminal does: a bare name
// on path, a path with a separator against cwd; the result is an absolute,
// regular, executable file.
func LookProgram(program, cwd string, path []string) (string, bool) {
	return lookProgram(program, cwd, path)
}
