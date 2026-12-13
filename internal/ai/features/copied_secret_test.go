package features_test

import (
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
)

func TestReviewCopiedSecret(t *testing.T) {
	for _, cfg := range []string{"true", "copies"} {
		t.Run(cfg, func(t *testing.T) {
			r := newRig(t)
			r.ticket(t, "Acceptance criteria\n[ ] Notes hold a greeting\n")
			write(t, r.wt, ".env", "A=1\nV=copied-plain-value\nW=2\nX=3\n")
			git(t, r.wt, "add", "-f", ".env")
			git(t, r.wt, "commit", "-q", "-m", "chore: add settings")
			git(t, r.wt, "update-ref", "refs/heads/main", "HEAD")
			git(t, r.wt, "config", "diff.renames", cfg)
			write(t, r.wt, ".env", "A=1\nV=copied-plain-value\nW=2\nX=4\n")
			write(t, r.wt, "settings.txt", "A=1\nV=copied-plain-value\nW=2\nX=3\n")
			git(t, r.wt, "add", "-f", ".env", "settings.txt")
			for _, f := range []ai.FeatureID{ai.FeatureCommit, ai.FeatureAC} {
				p, err := r.prepare(t, ai.Request{Feature: f})
				if err != nil {
					t.Logf("%s refused: %v", f, err)
					continue
				}
				if strings.Contains(p.Prompt(), "copied-plain-value") {
					t.Errorf("%s/%s: SENT copied secret", cfg, f)
				}
			}
		})
	}
}
