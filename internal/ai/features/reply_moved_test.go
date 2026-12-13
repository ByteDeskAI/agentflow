package features_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
)

// TestReviewReplyMovedSecret: a thread on the file a secret was moved to
// gets none of its content, though the deletion is in a file no thread is
// on; the same for a copy of a secret file (TestReviewReplyCopiedSecret).
func TestReviewReplyMovedSecret(t *testing.T) { replySecretElsewhere(t, true) }

func TestReviewReplyCopiedSecret(t *testing.T) { replySecretElsewhere(t, false) }

func replySecretElsewhere(t *testing.T, move bool) {
	threads := []map[string]any{replyThread("T1", "config/app.txt", "mallory", "what is this?", 1, false)}
	a := replyRepo(t, threads...)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = a.Repo.Dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("switch", "-q", "main")
	if err := os.WriteFile(filepath.Join(a.Repo.Dir, ".env"), []byte("DB_PASSWORD=hunter2-plain-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "-f", ".env")
	git("commit", "-q", "-m", "chore: env")
	git("switch", "-q", "topic")
	git("merge", "-q", "--no-edit", "main")
	if err := os.MkdirAll(filepath.Join(a.Repo.Dir, "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	if move {
		git("mv", ".env", "config/app.txt")
	} else {
		if err := os.WriteFile(filepath.Join(a.Repo.Dir, "config", "app.txt"), []byte("DB_PASSWORD=hunter2-plain-value\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(a.Repo.Dir, ".env"), []byte("DB_PASSWORD=hunter2-plain-value\nX=1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", "-f", ".env", "config/app.txt")
	}
	git("commit", "-q", "-m", "chore: move")
	c, err := ticketFeature(t, ai.FeatureReply).Gather(context.Background(), a, ai.Request{Feature: ai.FeatureReply})
	if err != nil {
		t.Fatal(err)
	}
	parts, err := ai.Filter(c.Parts, ai.FilterOptions{Root: a.Repo.Dir})
	if err != nil {
		t.Fatalf("filter: %v", err)
	}
	for _, p := range parts {
		if strings.Contains(p.Text, "hunter2") {
			t.Errorf("SENT moved secret in %q:\n%s", p.Label, p.Text)
		}
	}
}
