package aisession_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
)

// The console Assistant's chat (ADR "Assistant keeps its memory"), with the
// fake agent's multi-turn mode.

const testChat = "chat_0123456789abcdef"

func assistantCtx(ctx context.Context) context.Context {
	return aisession.WithAssistant(consolePerson(ctx), testChat)
}

func (r *draftRig) assistantStart(t *testing.T, prompt string) aisession.Session {
	t.Helper()
	s, err := r.m.Start(assistantCtx(context.Background()), aisession.StartRequest{Harness: "drafter", Prompt: prompt, Dir: r.wt, Detach: true})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return s
}

func (r *draftRig) assistantResume(ctx context.Context, from aisession.ID, prompt string) (aisession.Session, error) {
	return r.m.Start(ctx, aisession.StartRequest{Prompt: prompt, Dir: r.wt, Detach: true, Resume: &aisession.ResumeStart{From: from}})
}

// TestAssistantChatKeepsOneSession: with ai.sessions.stay at its default 0,
// an Assistant session still waits for the next message; the follow-up runs
// on the same ACP session and the same harness process; it is not a start;
// max_turns still applies.
func TestAssistantChatKeepsOneSession(t *testing.T) {
	r := newDraftRig(t, acptest.MultiTurn(), staySettings(0, 3))
	s := r.assistantStart(t, "Say hello")
	if s.Chat != testChat {
		t.Fatalf("the record does not carry the chat: %+v", s)
	}
	first := r.waitFor(t, s.ID, "idle after turn 1", idleAfter(1))
	ctx := assistantCtx(context.Background())
	if _, err := r.m.FollowUp(ctx, s.ID, "Again", aisession.FollowUp{}); err != nil {
		t.Fatalf("follow-up: %v", err)
	}
	second := r.waitFor(t, s.ID, "idle after turn 2", idleAfter(2))
	if second.Host.HarnessPID != first.Host.HarnessPID {
		t.Errorf("harness PID %d, then %d", first.Host.HarnessPID, second.Host.HarnessPID)
	}
	if _, err := r.m.FollowUp(ctx, s.ID, "Third", aisession.FollowUp{}); err != nil {
		t.Fatalf("turn 3: %v", err)
	}
	r.waitFor(t, s.ID, "idle after turn 3", idleAfter(3))
	if _, err := r.m.FollowUp(ctx, s.ID, "Fourth", aisession.FollowUp{}); refusal(t, err) != aisession.RefuseLimitTurns {
		t.Errorf("max_turns still applies: %v", err)
	}
	if got := strings.Join(prompts(t, r.log), "|"); got != "Say hello|Again|Third" {
		t.Errorf("the harness saw %q", got)
	}
	if n := starts(t, r.log); n != 1 {
		t.Errorf("%d harness starts for one chat", n)
	}
	all, _ := r.m.List(person(context.Background()))
	if len(all) != 1 {
		t.Errorf("%d sessions: follow-ups are not starts", len(all))
	}
	if _, err := r.m.Cancel(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	r.d.Wait(t, s.ID, 60*time.Second)
}

// TestAssistantStayExpires: an idle Assistant session ends after its own
// bound, end_turn, and the chat can continue in a new session.
func TestAssistantStayExpires(t *testing.T) {
	defer aisession.SetAssistantStayForTest(300 * time.Millisecond)()
	r := newDraftRig(t, acptest.MultiTurn(), staySettings(0, 0))
	s := r.assistantStart(t, "Say hello")
	end := r.d.Wait(t, s.ID, 60*time.Second)
	if end.Code != aisession.CodeEndTurn || end.Turns != 1 {
		t.Errorf("ended %q after %d turns", end.Code, end.Turns)
	}
}

// TestPlainSessionStillEndsWithStayZero: only the Assistant's sessions get
// the bound; a person's ai run session with stay 0 ends after its turn.
func TestPlainSessionStillEndsWithStayZero(t *testing.T) {
	r := newDraftRig(t, acptest.MultiTurn(), staySettings(0, 0))
	s := r.run(t, person(context.Background()), "Say hello")
	if end := r.d.Wait(t, s.ID, 60*time.Second); end.Code != aisession.CodeEndTurn || end.Chat != "" {
		t.Errorf("ended %q chat %q", end.Code, end.Chat)
	}
}

// TestAssistantMarkOnlyForTheConsolePerson: the marker is honoured for a
// person at the console and ignored for everyone else, so a follow-up from
// the app layer can never reach another session.
func TestAssistantMarkOnlyForTheConsolePerson(t *testing.T) {
	r := newDraftRig(t, acptest.MultiTurn(), staySettings(0, 0))
	for name, ctx := range map[string]context.Context{
		"a terminal": aisession.WithAssistant(person(context.Background()), testChat),
		"an agent":   aisession.WithAssistant(agentCtx(context.Background()), testChat),
	} {
		s, err := r.m.Start(ctx, aisession.StartRequest{Harness: "drafter", Prompt: "hi", Dir: r.wt, Detach: true})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if s.Chat != "" {
			t.Errorf("%s: the record carries chat %q", name, s.Chat)
		}
		r.d.Wait(t, s.ID, 60*time.Second)
	}
}

// TestAssistantNotedBranchChange: a turn after the person switched branches
// carries a one-line note, the transcript records it and the record's branch
// follows.
func TestAssistantNotedBranchChange(t *testing.T) {
	r := newDraftRig(t, acptest.MultiTurn(), staySettings(0, 0))
	s := r.assistantStart(t, "Say hello")
	r.waitFor(t, s.ID, "idle after turn 1", idleAfter(1))
	gitOut(t, r.wt, "checkout", "-q", "-b", "other-work")
	ctx := assistantCtx(context.Background())
	if _, err := r.m.FollowUp(ctx, s.ID, "Where am I?", aisession.FollowUp{}); err != nil {
		t.Fatal(err)
	}
	got := r.waitFor(t, s.ID, "idle after turn 2", idleAfter(2))
	sent := prompts(t, r.log)
	if len(sent) != 2 || sent[0] != "Say hello" || !strings.HasPrefix(sent[1], "Note: the checkout is now on branch other-work (was ") || !strings.HasSuffix(sent[1], "\n\nWhere am I?") {
		t.Errorf("prompts %q", sent)
	}
	if got.Branch != "other-work" {
		t.Errorf("branch %q", got.Branch)
	}
	items, _, err := r.m.Items(person(context.Background()), s.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var note bool
	for _, it := range items {
		if it.Kind == aisession.ItemInfo && strings.HasPrefix(it.Text, "Note: the checkout is now on branch other-work") && strings.Contains(string(it.Data), `"chat":"checkout"`) {
			note = true
		}
		if it.Kind == aisession.ItemPrompt && strings.Contains(it.Text, "Note:") {
			t.Errorf("the person's prompt item carries the note: %q", it.Text)
		}
	}
	if !note {
		t.Error("no checkout item in the transcript")
	}
	// The same branch again says nothing.
	if _, err := r.m.FollowUp(ctx, s.ID, "And now?", aisession.FollowUp{}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, s.ID, "idle after turn 3", idleAfter(3))
	if sent = prompts(t, r.log); sent[2] != "And now?" {
		t.Errorf("third prompt %q", sent[2])
	}
	if _, err := r.m.Cancel(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	r.d.Wait(t, s.ID, 60*time.Second)
}

func (r *draftRig) endChat(t *testing.T, id aisession.ID) aisession.Session {
	t.Helper()
	if _, err := r.m.Cancel(assistantCtx(context.Background()), id); err != nil {
		t.Fatal(err)
	}
	return r.d.Wait(t, id, 60*time.Second)
}

// TestAssistantResumeLoadsTheHarnessRecord: when the harness advertises
// session/load, the chat's next session loads it and no summary is sent.
func TestAssistantResumeLoadsTheHarnessRecord(t *testing.T) {
	r := newDraftRig(t, acptest.MultiTurn(), staySettings(0, 0))
	old := r.assistantStart(t, "Say hello")
	r.waitFor(t, old.ID, "idle", idleAfter(1))
	r.endChat(t, old.ID)

	s, err := r.assistantResume(assistantCtx(context.Background()), old.ID, "Continue")
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if s.Chat != testChat || s.Resumes != old.ID {
		t.Fatalf("record %+v", s)
	}
	r.waitFor(t, s.ID, "idle", idleAfter(1))
	if sent := prompts(t, r.log); len(sent) != 2 || sent[1] != "Continue" {
		t.Errorf("prompts %q: the harness has its own record, so no summary goes", sent)
	}
	var loaded bool
	for _, e := range methodsAfterStart(t, r.log, 2) {
		loaded = loaded || e.Method == "session/load"
	}
	if !loaded {
		t.Error("no session/load")
	}
	r.endChat(t, s.ID)
}

// TestAssistantResumeSummarisesWithoutLoadSession: a harness that does not
// advertise session/load gets a new session with a bounded, sanitized
// summary of the earlier turns in the first prompt, and the branch note.
func TestAssistantResumeSummarisesWithoutLoadSession(t *testing.T) {
	script := acptest.MultiTurn()
	script.NoLoadSession = true
	r := newDraftRig(t, script, staySettings(0, 0))
	old := r.assistantStart(t, "Say hello")
	r.waitFor(t, old.ID, "idle", idleAfter(1))
	ctx := assistantCtx(context.Background())
	if _, err := r.m.FollowUp(ctx, old.ID, "What is two plus two?\x1b[31m", aisession.FollowUp{}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, old.ID, "idle", idleAfter(2))
	r.endChat(t, old.ID)
	gitOut(t, r.wt, "checkout", "-q", "-b", "next-branch")

	s, err := r.assistantResume(ctx, old.ID, "Continue")
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	r.waitFor(t, s.ID, "idle", idleAfter(1))
	sent := prompts(t, r.log)
	if len(sent) != 3 {
		t.Fatalf("prompts %q", sent)
	}
	first := sent[2]
	for _, want := range []string{"Person: Say hello", "You: Turn 1 done.", "Person: What is two plus two?", "You: Turn 2 done.", "Note: the checkout is now on branch next-branch"} {
		if !strings.Contains(first, want) {
			t.Errorf("the first prompt lacks %q:\n%s", want, first)
		}
	}
	if !strings.HasSuffix(first, "\n\nContinue") || strings.Contains(first, "\x1b") {
		t.Errorf("prompt ends %q", first[max(0, len(first)-40):])
	}
	// A new ACP session of its own, no load.
	for _, e := range methodsAfterStart(t, r.log, 2) {
		if e.Method == "session/load" {
			t.Error("session/load was sent to a harness that did not advertise it")
		}
	}
	r.endChat(t, s.ID)
}

// TestAssistantSummaryIsBounded: a long chat's summary keeps the newest
// turns within SummaryBytes and leaves the oldest out.
func TestAssistantSummaryIsBounded(t *testing.T) {
	script := acptest.MultiTurn()
	script.NoLoadSession = true
	r := newDraftRig(t, script, staySettings(0, 30))
	old := r.assistantStart(t, "first-marker")
	r.waitFor(t, old.ID, "idle", idleAfter(1))
	ctx := assistantCtx(context.Background())
	long := strings.Repeat("x", 3000)
	for i := 2; i <= 22; i++ {
		if _, err := r.m.FollowUp(ctx, old.ID, "turn "+long, aisession.FollowUp{}); err != nil {
			t.Fatal(err)
		}
		r.waitFor(t, old.ID, "idle", idleAfter(i))
	}
	r.endChat(t, old.ID)
	s, err := r.assistantResume(ctx, old.ID, "last-marker")
	if err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, s.ID, "idle", idleAfter(1))
	sent := prompts(t, r.log)
	first := sent[len(sent)-1]
	if len(first) > aisession.SummaryBytes+2*aisession.SummaryTurnBytes {
		t.Errorf("the prompt is %d bytes, the bound %d", len(first), aisession.SummaryBytes)
	}
	if strings.Contains(first, "first-marker") || !strings.Contains(first, "(Older turns are left out.)") || !strings.HasSuffix(first, "last-marker") {
		t.Errorf("unexpected summary (%d bytes)", len(first))
	}
	r.endChat(t, s.ID)
}

// TestAssistantResumeOnlyForTheChat: a resume is refused for everyone but
// the Assistant's own chat, and a chat that was closed is not continued.
func TestAssistantResumeOnlyForTheChat(t *testing.T) {
	r := newDraftRig(t, acptest.MultiTurn(), staySettings(0, 0))
	old := r.assistantStart(t, "Say hello")
	r.waitFor(t, old.ID, "idle", idleAfter(1))
	r.endChat(t, old.ID)

	// A terminal's ai resume of it is allowed as before (a person's session),
	// but the Assistant's marker from a terminal is not honoured.
	if _, err := r.assistantResume(aisession.WithAssistant(person(context.Background()), testChat), old.ID, "x"); refusal(t, err) != aisession.AnswerNotFound {
		t.Errorf("a terminal with the marker: %v", err)
	}
	// Another chat's marker finds nothing.
	if _, err := r.assistantResume(aisession.WithAssistant(consolePerson(context.Background()), "chat_other_other"), old.ID, "x"); refusal(t, err) != aisession.AnswerNotFound {
		t.Errorf("another chat: %v", err)
	}
	// Closed: the chat has no head, and cannot be resumed.
	cm := r.m.(aisession.ChatManager)
	head, ok, err := cm.ChatHead(assistantCtx(context.Background()), testChat)
	if err != nil || !ok || head.ID != old.ID {
		t.Fatalf("head %v %v %v", head.ID, ok, err)
	}
	if err := cm.ChatClose(person(context.Background()), testChat); err == nil {
		t.Error("a terminal closed the chat")
	}
	if err := cm.ChatClose(assistantCtx(context.Background()), testChat); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cm.ChatHead(assistantCtx(context.Background()), testChat); ok {
		t.Error("a closed chat still has a head")
	}
	if _, err := r.assistantResume(assistantCtx(context.Background()), old.ID, "x"); refusal(t, err) != aisession.AnswerNotFound {
		t.Errorf("a closed chat: %v", err)
	}
}

// TestResumeInThePrimaryCheckoutOnlyForTheAssistant: ai resume is still
// refused in the primary checkout for everyone but the Assistant's own chat.
func TestResumeInThePrimaryCheckoutOnlyForTheAssistant(t *testing.T) {
	r := newRig(t, aisessiontest.Script{}, aisessiontest.Settings{AgentStart: true})
	old := r.start(t, person(context.Background()), "hi")
	r.d.Wait(t, old.ID, 60*time.Second)
	req := aisession.StartRequest{Prompt: "x", Dir: r.primary, Resume: &aisession.ResumeStart{From: old.ID}}
	if _, err := r.m.Prepare(consolePerson(context.Background()), req); refusal(t, err) != aisession.RefusePrimaryCheckout {
		t.Errorf("a console person's resume in the primary checkout: %v", err)
	}
}
