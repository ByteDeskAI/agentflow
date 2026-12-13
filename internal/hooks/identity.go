package hooks

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/worktree"
)

// PreCommitRefused is the exit code of `agentflow hook pre-commit` when it
// refuses a commit. The pre-commit script tells it from other failures, such
// as an older agentflow without this hook, and then runs its own check.
const PreCommitRefused = 3

// PreCommit is the git pre-commit hook's agentflow part (`agentflow hook
// pre-commit`): it refuses a commit from a session whose home is another
// repository, unless a boundary.allow entry with local covers it and the
// commit is in a linked worktree. The script keeps the primary-checkout check.
// It publishes hook.ran.
func PreCommit(ctx context.Context, stderr io.Writer) (err error) {
	defer func(start time.Time) { hookRan(ctx, "pre-commit", "git", start, err, false) }(time.Now())
	dir, _ := os.Getwd()
	msg, crossing := sessionCrossing(ctx, dir, "git commit", config.BoundaryLocal)
	if msg == "" && crossing && !boundary.LinkedWorktree(dir) {
		msg = "this commit is for another repository than this session's, and boundary.allow lets such commits happen only in a linked worktree of that repository, never in its primary checkout."
	}
	if msg != "" {
		fmt.Fprintln(stderr, "✖ agentflow: "+msg)
		return &ExitError{Code: PreCommitRefused, Msg: "commit from another repository", Reason: ReasonRepoBoundary}
	}
	return nil
}

// commitIdentity refuses a commit whose author or committer does not match
// the personal commit.authors entry for this repository: an e-mail in its
// forbid_emails, or a name or e-mail other than the one it sets.
func commitIdentity(ctx context.Context, dir string, stderr io.Writer) error {
	u := personal()
	if u == nil || len(u.Commit.Authors) == 0 {
		return nil
	}
	slug := worktree.OriginSlug(ctx, dir)
	want, ok := config.CommitAuthorFor(u, slug)
	if !ok {
		return nil
	}
	var problems []string
	for _, role := range []struct{ name, v string }{{"author", "GIT_AUTHOR_IDENT"}, {"committer", "GIT_COMMITTER_IDENT"}} {
		name, email, ok := parseIdent(gitOutEnv(ctx, dir, "var", role.v))
		if !ok {
			continue
		}
		if pattern, bad := want.Forbids(email); bad {
			problems = append(problems, fmt.Sprintf("the %s e-mail %s matches %q in forbid_emails", role.name, email, pattern))
			continue
		}
		if want.Email != "" && !strings.EqualFold(email, want.Email) {
			problems = append(problems, fmt.Sprintf("the %s e-mail is %s, not %s", role.name, email, want.Email))
		}
		if want.Name != "" && name != want.Name {
			problems = append(problems, fmt.Sprintf("the %s name is %q, not %q", role.name, name, want.Name))
		}
	}
	if len(problems) == 0 {
		return nil
	}
	fmt.Fprintf(stderr, "✖ agentflow: this commit's identity does not match commit.authors (match %q) in ~/.agentflow/config.yml for %s:\n", want.Match, slug)
	for _, p := range problems {
		fmt.Fprintln(stderr, "  - "+p)
	}
	if want.Email != "" || want.Name != "" {
		var set, once []string
		if want.Name != "" {
			set = append(set, fmt.Sprintf("git config user.name %s", shellQuote(want.Name)))
			once = append(once, fmt.Sprintf("-c user.name=%s", shellQuote(want.Name)))
		}
		if want.Email != "" {
			set = append(set, fmt.Sprintf("git config user.email %s", shellQuote(want.Email)))
			once = append(once, fmt.Sprintf("-c user.email=%s", shellQuote(want.Email)))
		}
		fmt.Fprintf(stderr, "  fix for this repository: %s\n", strings.Join(set, " && "))
		fmt.Fprintf(stderr, "  or for one commit: git %s commit ...\n", strings.Join(once, " "))
	} else {
		fmt.Fprintln(stderr, "  set user.email for this repository: git config user.email you@example.com")
	}
	return &ExitError{Code: 1, Msg: "commit identity", Reason: ReasonConvention}
}

// gitOutEnv runs git in dir with the hook's environment, so that -c options
// and GIT_AUTHOR_* variables of the commit apply.
func gitOutEnv(ctx context.Context, dir string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := gitCmd(ctx, dir, args...)
	cmd.Env = os.Environ()
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// parseIdent reads "Name <email> 1700000000 +0000".
func parseIdent(s string) (name, email string, ok bool) {
	i, j := strings.LastIndex(s, "<"), strings.LastIndex(s, ">")
	if i < 0 || j < i {
		return "", "", false
	}
	return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1 : j]), true
}
