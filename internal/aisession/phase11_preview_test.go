package aisession_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
)

// Phase 11 P8.3 (owner answer Q8): a dry run's preview under a home whose
// account layer routes the feature elsewhere returns the plan with the
// refusal a real draft would get; a real start is still refused, and a
// preview request is never started.
func TestPhase11DryRunPreviewNamesTheAccountRefusal(t *testing.T) {
	r := newDraftRig(t, acptest.Draft(), aisessiontest.Settings{AgentStart: true})
	acct := t.TempDir()
	if err := os.WriteFile(filepath.Join(acct, "config.yml"), []byte("ai:\n  sessions:\n    agent_start: true\n  features:\n    commit:\n      harness: other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	detach, _ := aisessiontest.InProcessDetach(t)
	m := aisession.NewManager(aisession.Options{Home: r.home, Version: "test", AccountHome: acct, Detach: detach})
	req := aisession.StartRequest{Harness: "drafter", Dir: r.wt, Detach: true, Draft: &aisession.DraftStart{Feature: "commit", Prompt: draftPrompt, Record: "m", Targets: []byte("{}"), MaxDuration: 10 * time.Minute}}
	ctx := person(context.Background())
	if _, err := m.Prepare(ctx, req); refusal(t, err) != aisession.RefuseFeatureOffAccount {
		t.Fatalf("a real draft's Prepare: %v", err)
	}
	preview := req
	preview.Preview = true
	plan, err := m.Prepare(ctx, preview)
	if err != nil {
		t.Fatalf("the preview is refused: %v", err)
	}
	if plan.WouldRefuse == nil || plan.WouldRefuse.Code != aisession.RefuseFeatureOffAccount || plan.Harness != "drafter" {
		t.Errorf("preview plan %+v", plan)
	}
	if _, err := m.Start(ctx, preview); err == nil {
		t.Fatal("a preview request started a session")
	}
	if _, err := m.Start(ctx, req); refusal(t, err) != aisession.RefuseFeatureOffAccount {
		t.Errorf("a real start: %v", err)
	}
	if list, _ := m.List(ctx); len(list) != 0 {
		t.Errorf("sessions were created: %+v", list)
	}
	// Without an account mismatch a preview carries no refusal.
	plain, err := r.m.Prepare(ctx, preview)
	if err != nil || plain.WouldRefuse != nil {
		t.Errorf("plain preview: %+v, %v", plain.WouldRefuse, err)
	}
}
