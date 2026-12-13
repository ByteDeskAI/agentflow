package features_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
)

// Phase 11 P8.3 (owner answer Q8): under a temporary AGENTFLOW_HOME whose
// account home routes the feature to another harness, ai draft --dry-run
// returns the manifest with the refusal a real draft would get, and starts
// nothing; the draft itself is still refused.
func TestPhase11DryRunUnderATemporaryHome(t *testing.T) {
	r := newRig(t)
	write(t, r.wt, "notes.txt", "hello\n")
	git(t, r.wt, "add", "notes.txt")
	acct := t.TempDir()
	if err := os.WriteFile(filepath.Join(acct, "config.yml"), []byte("ai:\n  sessions:\n    agent_start: true\n  features:\n    commit:\n      harness: other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := r.o
	o.AccountHome = acct
	if _, err := ai.Prepare(person(), r.app(t), o, ai.Request{Feature: ai.FeatureCommit}); refusal(t, err) != ai.CodeFeatureOffAccount {
		t.Fatalf("a real draft: %v", err)
	}
	p, err := ai.Prepare(person(), r.app(t), o, ai.Request{Feature: ai.FeatureCommit, DryRun: true})
	if err != nil {
		t.Fatalf("the dry run is refused: %v", err)
	}
	m := p.Manifest
	if m.WouldRefuse == nil || m.WouldRefuse.Code != ai.CodeFeatureOffAccount || m.Harness != "drafter" || len(m.Parts) == 0 {
		t.Errorf("manifest %+v", m)
	}
	if _, err := ai.Start(person(), r.app(t), p, o, true); err == nil {
		t.Error("a dry run's manifest started a draft")
	}
	noSessions(t, r, "dry run")
	// Without an account mismatch the manifest names no refusal.
	if plain := r.mustPrepare(t, ai.Request{Feature: ai.FeatureCommit, DryRun: true}); plain.Manifest.WouldRefuse != nil {
		t.Errorf("plain dry run: %+v", plain.Manifest.WouldRefuse)
	}
}
