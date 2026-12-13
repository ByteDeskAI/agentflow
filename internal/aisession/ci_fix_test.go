package aisession_test

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/config"
)

// The ci prompt as phase 10B's edit frame starts it: the fake's ci-fix
// mode asks to write on it.
var ciPrompt = acptest.DraftPromptPrefix + "ci\nExplain each failure and fix it in this worktree.\n<<<data abc kind=checks>>>\nName: test\n<<<end abc>>>\n" +
	strings.Repeat("x", aisession.MaxPrompt) // larger than an ai run prompt

// ciFixSettings: the ci feature routed to the fake in both layers, a stay
// for follow-ups, and the person's own rule that allows writing notes.txt.
func ciFixSettings() aisessiontest.Settings {
	s := staySettings(time.Minute, 0)
	s.Features = config.UserAIFeatures{CI: config.UserAICI{UserAIFeature: config.UserAIFeature{Harness: "drafter"}}}
	s.Rules = map[string]config.AIRule{"notes": {Kind: config.AIRuleKindFSWrite, Match: "notes.txt", Decision: config.AIDecisionAllow}}
	return s
}

// denyNextAsk waits for a waiting ask of session id other than seen, checks
// it is for a write of a path ending in want, and denies it.
func (r *draftRig) denyNextAsk(t *testing.T, id aisession.ID, seen map[string]bool, want string) {
	t.Helper()
	ctx := person(context.Background())
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		_, asks, err := r.m.Get(ctx, id)
		for _, a := range asks {
			if err != nil || seen[a.ID] {
				continue
			}
			seen[a.ID] = true
			if len(a.Paths) != 1 || a.Paths[0] != want {
				t.Fatalf("ask %+v, want a write of %s", a, want)
			}
			if _, err := r.m.Answer(ctx, aisession.AnswerRequest{Session: id, Ask: a.ID, Decision: aisession.Deny, Fingerprint: a.Fingerprint}); err != nil {
				t.Fatal(err)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("session %s did not ask to write %s", id, want)
}

// writes is how the harness's writes were answered, in order: the path's
// last element and the answer's code ("" when it was allowed).
func writes(t *testing.T, log string) []string {
	t.Helper()
	var out []string
	for _, e := range readLog(t, log) {
		if e.Asked == acp.MethodWriteTextFile {
			code := e.ErrData
			if e.Code == 0 {
				code = "allowed"
			}
			out = append(out, code)
		}
	}
	return out
}

// TestCIFixAsksBeforeWrites: a person's ci work with no session active
// starts a new ai run session at the confirm ceiling, its prompt larger than
// ai run's. Every write asks, the person's allow rule for notes.txt
// included; the git hook is denied unasked; the control file asks. Turn 1's
// answer is its draft. On a session the person started, the person's rule
// applies: notes.txt is written unasked and the hook is still denied. Only a
// person starts such a session, and never in the primary checkout.
func TestCIFixAsksBeforeWrites(t *testing.T) {
	r := newDraftRig(t, acptest.CIFix(), ciFixSettings())
	ctx := person(context.Background())
	work := func() *aisession.WorkStart {
		return &aisession.WorkStart{Feature: "ci", Prompt: ciPrompt, Record: `{"feature":"ci"}`, Targets: []byte(`{"feature":"ci"}`)}
	}

	// An agent never starts one, and nobody in the primary checkout.
	var ref *aisession.Refusal
	if _, err := r.m.Start(agentCtx(context.Background()), aisession.StartRequest{Harness: "drafter", Dir: r.wt, Detach: true, Work: work()}); !errors.As(err, &ref) || ref.Code != aisession.AnswerNeedsPerson {
		t.Fatalf("an agent's start: %v", err)
	}
	out, err := exec.Command("git", "-C", r.wt, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		t.Fatal(err)
	}
	primary := filepath.Dir(strings.TrimSpace(string(out)))
	if _, err := r.m.Start(ctx, aisession.StartRequest{Harness: "drafter", Dir: primary, Detach: true, Work: work()}); !errors.As(err, &ref) || ref.Code != aisession.RefusePrimaryCheckout {
		t.Fatalf("a start in the primary checkout: %v", err)
	}

	s, err := r.m.Start(ctx, aisession.StartRequest{Harness: "drafter", Dir: r.wt, Detach: true, Work: work()})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if s.Ceiling != aisession.CeilingConfirm || s.Kind != "" || s.Feature != "ci" || s.StartedBy.Kind != aisession.RequesterPerson {
		t.Fatalf("session %+v", s)
	}
	seen := map[string]bool{}
	r.denyNextAsk(t, s.ID, seen, "notes.txt")
	r.denyNextAsk(t, s.ID, seen, filepath.Join(".claude", "settings.json"))
	got := r.waitFor(t, s.ID, "idle after turn 1", idleAfter(1))
	if got.Ceiling != aisession.CeilingConfirm {
		t.Errorf("ceiling %q after turn 1", got.Ceiling)
	}
	if w := writes(t, r.log); len(w) != 3 || w[0] == "allowed" || w[1] == "allowed" || w[2] == "allowed" {
		t.Fatalf("writes in the new session: %q", w)
	}
	if p := prompts(t, r.log); len(p) != 1 || p[0] != ciPrompt {
		t.Errorf("the harness got %d prompts", len(p))
	}
	st, _ := aisession.OpenStore(r.home)
	if _, err := aisession.ReadTurnDraft(st, s.ID, 1); err != nil {
		t.Errorf("turn 1 draft: %v", err)
	}
	if n := aisession.TurnDrafts(st, s.ID); len(n) != 1 || n[0] != 1 {
		t.Errorf("turn drafts %v", n)
	}
	for _, it := range r.itemsOf(t, s.ID) {
		if strings.Contains(it.Text, "Name: test") {
			t.Errorf("the transcript holds the prompt's data: %+v", it)
		}
	}
	_, _ = r.m.Cancel(ctx, s.ID)
	r.d.Wait(t, s.ID, 60*time.Second)

	// A session the person started: the same work as a follow-up turn.
	own := r.run(t, ctx, "Say hello")
	r.waitFor(t, own.ID, "idle", idleAfter(1))
	if own.Ceiling != "" {
		t.Fatalf("a person's own session: ceiling %q", own.Ceiling)
	}
	before := len(writes(t, r.log))
	if _, err := r.m.FollowUp(ctx, own.ID, ciPrompt, aisession.FollowUp{Feature: "ci", Record: `{"feature":"ci"}`, Untrusted: true, Targets: []byte(`{"feature":"ci"}`)}); err != nil {
		t.Fatal(err)
	}
	r.denyNextAsk(t, own.ID, seen, filepath.Join(".claude", "settings.json"))
	r.waitFor(t, own.ID, "idle after turn 2", idleAfter(2))
	w := writes(t, r.log)[before:]
	if len(w) != 3 || w[0] != "allowed" || w[1] == "allowed" || w[2] == "allowed" {
		t.Fatalf("writes in the person's session: %q", w)
	}
	_, _ = r.m.Cancel(ctx, own.ID)
	r.d.Wait(t, own.ID, 60*time.Second)
}

func (r *draftRig) itemsOf(t *testing.T, id aisession.ID) []aisession.Item {
	t.Helper()
	items, _, err := r.m.Items(context.Background(), id, 0, 10000)
	if err != nil {
		t.Fatal(err)
	}
	return items
}
