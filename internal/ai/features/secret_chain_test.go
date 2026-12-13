package features_test

import (
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
)

const chainSecret = "A=1\nV=chain-plain-value\nW=2\nX=3\nY=4\nZ=5\n"

// chainRig is a worktree whose base commit holds a secret file.
func chainRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t)
	r.ticket(t, "Acceptance criteria\n[ ] Notes hold a greeting\n")
	write(t, r.wt, ".env", chainSecret)
	git(t, r.wt, "add", "-f", ".env")
	git(t, r.wt, "commit", "-q", "-m", "chore: add settings")
	git(t, r.wt, "update-ref", "refs/heads/main", "HEAD")
	return r
}

func noChainValue(t *testing.T, r *rig, what string, features ...ai.FeatureID) {
	t.Helper()
	for _, f := range features {
		p, err := r.prepare(t, ai.Request{Feature: f})
		if err != nil {
			t.Logf("%s/%s refused: %v", what, f, err)
			continue
		}
		if strings.Contains(p.Prompt(), "chain-plain-value") {
			t.Errorf("%s/%s: the secret's content is in the prompt", what, f)
		}
	}
}

// TestDraftSecretRenamedTwice: .env renamed on the branch, then renamed
// again (and edited) in the staged change. The second rename comes from a
// name the branch part withholds, so its content is left out too.
func TestDraftSecretRenamedTwice(t *testing.T) {
	r := chainRig(t)
	git(t, r.wt, "mv", ".env", "x.txt")
	git(t, r.wt, "commit", "-q", "-m", "chore: move")
	git(t, r.wt, "mv", "x.txt", "y.txt")
	write(t, r.wt, "y.txt", strings.Replace(chainSecret, "Z=5", "Z=6", 1))
	git(t, r.wt, "add", "y.txt")
	noChainValue(t, r, "renamed twice", ai.FeatureAC)
	// Editing the value line itself: the context still comes from x.txt.
	write(t, r.wt, "y.txt", strings.Replace(chainSecret, "chain-plain-value", "chain-plain-value-2", 1))
	git(t, r.wt, "add", "y.txt")
	noChainValue(t, r, "renamed twice, value edited", ai.FeatureAC)
}
