package aisession_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/aisession"
)

// Phase 11 B.10: a New session (routed work, the router's New target)
// whose harness asks for a terminal command: the ask is held for the
// person, an agent cannot allow it, and a denied command never runs.
func TestPhase11NewSessionTerminalAsk(t *testing.T) {
	script := acptest.MultiTurn()
	script.FeatureSteps = map[string][]acptest.Step{"ci": {
		{Ask: &acptest.Ask{Terminal: acptest.JSON(map[string]any{"command": "mark", "args": []string{"{cwd}/ran-by-agent.txt"}, "cwd": "{cwd}"})}},
	}}
	// The command is a program in the test's own folder (the test guard
	// refuses any other), on the session PATH.
	bin, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "mark"), []byte("#!/bin/sh\ntouch \"$1\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	r := newDraftRigWith(t, acptest.Script{Session: script}, ciFixSettings(), bin)
	ctx := person(context.Background())
	var s aisession.Session
	s, err = r.m.Start(ctx, aisession.StartRequest{Harness: "drafter", Dir: r.wt, Detach: true,
		Work: &aisession.WorkStart{Feature: "ci", Prompt: ciPrompt, Record: `{"feature":"ci"}`, Targets: []byte(`{"feature":"ci"}`)}})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	var ask aisession.AskRecord
	deadline := time.Now().Add(10 * time.Second)
	for ask.ID == "" && time.Now().Before(deadline) {
		if _, asks, err := r.m.Get(ctx, s.ID); err == nil && len(asks) > 0 {
			ask = asks[0]
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ask.ID == "" || ask.Kind != aisession.KindTerminal {
		for _, it := range r.itemsOf(t, s.ID) {
			t.Logf("item %s %q %s", it.Kind, it.Text, it.Data)
		}
		t.Fatalf("no terminal ask for the person: %+v", ask)
	}
	var ref *aisession.Refusal
	_, err = r.m.Answer(agentCtx(context.Background()), aisession.AnswerRequest{Session: s.ID, Ask: ask.ID, Decision: aisession.Allow, Fingerprint: ask.Fingerprint})
	if !errors.As(err, &ref) {
		t.Fatalf("an agent's allow: %v", err)
	}
	if _, err := r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: ask.ID, Decision: aisession.Deny, Fingerprint: ask.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, s.ID, "idle after turn 1", idleAfter(1))
	if _, err := os.Stat(filepath.Join(r.wt, "ran-by-agent.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the denied command ran: %v", err)
	}
	denied := false
	for _, e := range readLog(t, r.log) {
		if e.Asked == acp.MethodTerminalCreate {
			denied = e.Code != 0
		}
	}
	if !denied {
		t.Error("terminal/create was not answered with a denial")
	}
	_, _ = r.m.Cancel(ctx, s.ID)
	r.d.Wait(t, s.ID, 60*time.Second)
}
