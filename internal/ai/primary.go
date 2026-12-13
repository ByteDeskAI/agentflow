package ai

import (
	"context"
	"strings"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// RefusePrimary is the refusal of every draft in the primary checkout
// (owner answer 9, ADR "Phase 10A compatibility"), with the code phase 7
// already defines for sessions there.
func RefusePrimary() error {
	return refuse(aisession.RefusePrimaryCheckout, "Drafts run only in a task worktree, never in the primary checkout.",
		"Run agentflow start <task> --worktree and draft in the worktree it prints.")
}

// InPrimaryCheckout reports whether dir is not in a linked worktree. It
// takes git's own answer, as ai run does (the git directory is the common
// one), and the files on disk as gitx verifies them for its safe commands
// (gitx.PinnedDirs): the nearest .git above dir must be a file, not a link,
// naming an admin folder <common>/worktrees/<name> whose commondir names
// <common> and whose gitdir names that .git file back. Git must name the
// same two folders. GIT_DIR, GIT_WORK_TREE or GIT_COMMON_DIR in the
// environment can make git alone call the primary checkout linked, and a
// .git file alone can point anywhere. Anything it cannot read counts as
// the primary checkout.
func InPrimaryCheckout(ctx context.Context, dir string) bool {
	out, err := (&gitx.Repo{Dir: dir}).Git(ctx, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	if err != nil {
		return true
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		return true
	}
	gitDir, common := resolved(strings.TrimSpace(lines[0])), resolved(strings.TrimSpace(lines[1]))
	if gitDir == "" || gitDir == common {
		return true
	}
	start := resolved(dir)
	if start == "" {
		return true
	}
	admin, diskCommon, err := gitx.PinnedDirs(start)
	return err != nil || admin == diskCommon || resolved(admin) != gitDir || resolved(diskCommon) != common
}
