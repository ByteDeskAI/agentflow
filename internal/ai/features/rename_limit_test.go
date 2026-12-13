package features_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
)

// TestDraftCopyDetectionIgnoresRenameLimit: with a low diff.renameLimit git
// would skip copy detection and say so only on stderr; agentflow's own
// detection sets no limit, so an edited copy of a secret file is still
// found, staged and committed.
func TestDraftCopyDetectionIgnoresRenameLimit(t *testing.T) {
	r := chainRig(t)
	for i := range 30 {
		write(t, r.wt, fmt.Sprintf("f%02d.txt", i), fmt.Sprintf("file %d\nline\n", i))
	}
	git(t, r.wt, "add", ".")
	git(t, r.wt, "commit", "-q", "-m", "chore: files")
	git(t, r.wt, "update-ref", "refs/heads/main", "HEAD")
	git(t, r.wt, "config", "diff.renameLimit", "1")
	write(t, r.wt, "settings.txt", strings.Replace(chainSecret, "Z=5", "Z=6", 1))
	write(t, r.wt, "other.txt", "o\n")
	git(t, r.wt, "add", "settings.txt", "other.txt")
	noChainValue(t, r, "staged", ai.FeatureCommit, ai.FeatureAC)
	git(t, r.wt, "commit", "-q", "-m", "chore: settings")
	noChainValue(t, r, "committed", ai.FeaturePR, ai.FeatureAC)
}
