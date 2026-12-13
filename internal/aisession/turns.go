package aisession

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Helms-AI/agentflow/internal/bus"
)

// The host's side of follow-up turns (ADR "Phase 10A follow-up turns").

// turnPoll is how often an idle session looks for a queued turn.
var turnPoll = 100 * time.Millisecond

// assistantStay is AssistantStay, a variable for tests.
var assistantStay = AssistantStay

// SetAssistantStayForTest sets how long an idle Assistant session waits and
// returns what restores it. For tests of other packages only.
func SetAssistantStayForTest(d time.Duration) (restore func()) {
	old := assistantStay
	assistantStay = d
	return func() { assistantStay = old }
}

// followUps runs queued turns after a turn that ended with end_turn, on
// the same harness process and ACP session, and returns the session's end
// code. Only an ai run session takes follow-ups: a draft, a delegated
// session and a compare run end after their one turn, as before.
func (h *host) followUps(ctx context.Context, code string) string {
	h.mu.Lock()
	kind := h.sess.Kind
	h.mu.Unlock()
	if h.draft || kind != "" {
		return code
	}
	for code == CodeEndTurn {
		// F1: no terminal of a turn outlives it while the session waits.
		h.terms.killAll()
		f, text, stop := h.nextTurn(ctx)
		if stop != "" {
			return stop
		}
		code = h.runTurn(ctx, f, text)
	}
	return code
}

// nextTurn waits for the next queued turn: at once when one is queued,
// otherwise in state idle for up to ai.sessions.stay. It returns a stop
// code instead when the session ends: end_turn when the wait is over (the
// queue is then closed under the store lock), cancelled on ai cancel,
// exited when the harness went away.
func (h *host) nextTurn(ctx context.Context) (FollowUp, string, string) {
	stay, maxTurns := time.Duration(0), DefaultMaxTurns
	if h.user != nil {
		stay, maxTurns = h.user.AI.Sessions.EffectiveStay(), h.user.AI.Sessions.EffectiveMaxTurns()
	}
	if h.isChat() {
		// The console Assistant's chat waits for the next message on its own
		// bound, not the person's ai.sessions.stay (default 0, which would
		// end the session after every answer).
		stay = assistantStay
	}
	until := h.now().Add(stay)
	t := time.NewTicker(turnPoll)
	defer t.Stop()
	for {
		over := !h.now().Before(until)
		h.mu.Lock()
		expect := h.turn + 1
		h.mu.Unlock()
		// M3: the host keeps its own count; only turn expect, within
		// max_turns, with a valid MAC, runs.
		tk, err := h.st.dequeue(h.id, over, expect, maxTurns)
		switch {
		case errors.Is(err, errBadTurn):
			for _, f := range tk.dropped {
				h.ev.turn(ctx, h.id, f, bus.TurnDropped, tk.code)
			}
			h.record(ctx, Item{Kind: ItemInfo, Text: "A queued turn did not check out, so every queued turn was dropped.",
				Data: dataOf(map[string]any{"code": tk.code, "dropped": len(tk.dropped)})})
			h.record(ctx, droppedItems(tk.dropped, tk.code)...)
			continue
		case err != nil:
			return FollowUp{}, "", CodeHostLost
		case tk.found:
			h.took(ctx, tk)
			return tk.f, tk.prompt, ""
		case over:
			return FollowUp{}, "", CodeEndTurn
		}
		if h.state() == StateRunning {
			h.transition(ctx, StateIdle, "", nil)
		}
		if h.st.CancelRequested(h.id) {
			h.cancel(ctx, CodeCancelled)
			return FollowUp{}, "", CodeCancelled
		}
		select {
		case <-ctx.Done():
			return FollowUp{}, "", CodeHostLost
		case <-h.proc.Exited():
			return FollowUp{}, "", CodeExited
		case <-t.C:
		}
	}
}

// runTurn runs one follow-up turn and returns its end code.
func (h *host) runTurn(ctx context.Context, f FollowUp, text string) string {
	h.mu.Lock()
	h.turn, h.turnBy = f.Turn, TurnRequester(f.By)
	starter, ceiling := h.sess.StartedBy, h.sess.Ceiling
	h.mu.Unlock()
	// R28: a turn from someone other than the starter raises the ceiling
	// to the stricter of the two from this turn on. It is never lowered.
	if f.By.Kind != starter.Kind && ceiling != CeilingConfirm {
		h.raiseCeiling(ctx, f.Turn)
	}
	h.record(ctx, Item{Kind: ItemPrompt, Text: Sanitize(f.Record, MaxItemText), Data: dataOf(map[string]any{
		"turn": f.Turn, "by": requesterKind(f.By.Kind), "untrusted": f.Untrusted, "feature": SanitizeLine(f.Feature, 32),
	})})
	if f.Feature != "" {
		h.mu.Lock()
		turn := f
		h.turnDraft = &turn
		h.answer.Reset()
		h.overflow = false
		h.mu.Unlock()
	}
	if h.isChat() {
		// The person may have switched branches since the last turn: say so.
		if note, now := h.checkoutNote(ctx); note != "" {
			h.recordCheckout(ctx, note, now)
			text = joinPrompt(note, text)
		}
	}
	h.touch()
	h.ev.turn(ctx, h.id, f, bus.TurnStarted, "")
	code := h.prompt(ctx, h.now(), text)
	if f.Feature != "" {
		h.finishTurnDraft(ctx, f, code)
	}
	h.ev.turn(ctx, h.id, f, bus.TurnEnded, code)
	h.turnEnded(f.Turn, code)
	return code
}

// took records what dequeue wrote: the session record (counters kept as
// transition keeps them) and, when it moved idle to running, the change.
func (h *host) took(ctx context.Context, t taken) {
	h.mu.Lock()
	c, u := h.sess.Counters, h.sess.Usage
	h.sess = t.sess
	h.sess.Counters, h.sess.Usage = c, u
	h.mu.Unlock()
	if t.prev != t.sess.State {
		h.ev.changed(ctx, t.sess, t.prev)
	}
}

// raiseCeiling sets the confirm ceiling for the rest of the session: the
// chain is rebuilt with it and session.json records it.
func (h *host) raiseCeiling(ctx context.Context, turn int) {
	h.mu.Lock()
	h.chainCfg.Ceiling = CeilingConfirm
	h.chain = h.makeChain(h.chainCfg)
	h.mu.Unlock()
	h.transition(ctx, "", "", func(s *Session) { s.Ceiling = CeilingConfirm })
	h.record(ctx, Item{Kind: ItemInfo,
		Text: fmt.Sprintf("Turn %d came from someone other than the person or agent who started the session: from this turn on, every write and command asks.", turn),
		Data: dataOf(map[string]any{"ceiling": CeilingConfirm, "turn": turn})})
}

// isWork reports whether the session was started for routed work (phase
// 10B, the router's New target): an ai run session with a feature.
func (h *host) isWork() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.draft && h.sess.Kind == "" && h.sess.Feature != ""
}

// workTurn starts collecting turn 1's answer of a session started for
// routed work, as a routed follow-up's, and returns that turn; nil for
// every other session.
func (h *host) workTurn() *FollowUp {
	if !h.isWork() {
		return nil
	}
	targets, _ := readGuarded(h.st.path(h.id, draftTargetsFile), maxStoredFile)
	h.mu.Lock()
	defer h.mu.Unlock()
	f := FollowUp{Turn: 1, By: h.sess.StartedBy, Feature: h.sess.Feature, Untrusted: true, Targets: targets}
	turn := f
	h.turnDraft = &turn
	h.answer.Reset()
	h.overflow = false
	return &f
}

// collectingTurn reports whether a routed draft turn is running: its agent
// message text is collected for draft.json, not kept in the transcript.
func (h *host) collectingTurn() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.turnDraft != nil
}

// finishTurnDraft writes turns/<n>/draft.json from the turn's answer with
// the pure Options.FinishDraft, and publishes ai.draft.finished with the
// turn, before the next turn. It applies nothing. An answer past
// MaxDraftAnswer fails only this draft (answer_too_large, nothing of the
// answer used); the session goes on (ruling 4).
func (h *host) finishTurnDraft(ctx context.Context, f FollowUp, code string) {
	h.mu.Lock()
	answer, overflow := h.answer.String(), h.overflow
	h.turnDraft = nil
	h.answer.Reset()
	h.overflow = false
	h.mu.Unlock()
	if overflow {
		code, answer = CodeAnswerTooLarge, ""
	}
	if b, c, ok := h.draftDoc(f.Feature, f.Targets, code, answer, nil, f.Turn); ok {
		if err := h.st.writeTurnDraft(h.id, f.Turn, b); err == nil {
			h.draftFinished(ctx, c, f.Turn)
		}
	}
}
