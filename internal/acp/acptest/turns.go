package acptest

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
)

// Phase 10A follow-up turns (ADR "Phase 10A fake agent and test guard").

// MultiTurnPrefix starts the message a multi-turn session sends for a
// prompt that is not a draft: "Turn <n> done." with n counted from 1.
const MultiTurnPrefix = "Turn "

// MultiTurnOversize is a draft feature the multi-turn mode answers with
// MultiTurnOversizeBytes of text: past the 256 KiB a draft answer may hold.
const (
	MultiTurnOversize      = "oversize"
	MultiTurnOversizeBytes = 300 << 10
)

// MultiTurn is --mode=multi-turn: it answers every session/prompt on the
// same session with one agent message naming the turn, then end_turn. On a
// prompt that holds a draft line ("agentflow-draft v1 feature=<id>") it
// plays the phase 8 valid draft answer for that feature instead. Each
// prompt is logged, as every request is.
//
// Its session/load part (lane 10A.3): initialize says loadSession true, and
// session/load replays MultiTurnReplayed updates (a user message and an
// agent message) and an fs/read_text_file request, which agentflow denies
// (-32001, resume_replay), then answers. Each load is logged.
func MultiTurn() *SessionScript {
	return &SessionScript{MultiTurn: true, Load: []Step{
		update(map[string]any{
			"sessionUpdate": acp.UpdateUserMessageChunk,
			"content":       map[string]any{"type": "text", "text": "Say hello"},
		}),
		askRead("{cwd}/README.md"),
		chunk(MultiTurnPrefix + "1 done."),
	}}
}

// MultiTurnReplayed is how many updates the multi-turn mode replays on
// session/load.
const MultiTurnReplayed = 2

// MultiTurnAnswer is the message the multi-turn mode sends for turn n and
// prompt.
func MultiTurnAnswer(n int, prompt string) string {
	if i := strings.Index(prompt, DraftPromptPrefix); i >= 0 {
		if DraftFeature(prompt[i:]) == MultiTurnOversize {
			return strings.Repeat("x", MultiTurnOversizeBytes)
		}
		return DraftAnswer(DraftValid, prompt[i:])
	}
	return fmt.Sprintf("%s%d done.", MultiTurnPrefix, n)
}

// multiTurn plays one turn of a MultiTurn script. Steps' Ask (Async
// included), Update and Sleep steps are played on the first turn only,
// before its message.
func (p *player) multiTurn(ctx context.Context) acp.PromptResponse {
	p.mu.Lock()
	p.turns++
	n, prompt := p.turns, p.prompt
	p.mu.Unlock()
	if n == 1 {
		p.playRequests(ctx, p.s.Steps)
		if len(p.s.AfterFirst) > 0 {
			go func() {
				time.Sleep(200 * time.Millisecond) // after the answer is written
				p.playRequests(context.WithoutCancel(ctx), p.s.AfterFirst)
			}()
		}
	} else {
		p.playRequests(ctx, p.s.LaterSteps)
	}
	if i := strings.Index(prompt, DraftPromptPrefix); i >= 0 {
		p.playRequests(ctx, p.s.FeatureSteps[DraftFeature(prompt[i:])])
	}
	for _, c := range DraftChunks(MultiTurnAnswer(n, prompt)) {
		p.notifyUpdate(ctx, chunk(c).Update)
	}
	if p.isCancelled() {
		return acp.PromptResponse{StopReason: acp.StopCancelled}
	}
	return acp.PromptResponse{StopReason: acp.StopEndTurn}
}

// playRequests plays the Ask, Update and Sleep steps of steps, in order.
func (p *player) playRequests(ctx context.Context, steps []Step) {
	for _, st := range steps {
		switch {
		case st.Ask != nil && st.Async:
			go p.ask(context.WithoutCancel(ctx), st.Ask)
		case st.Ask != nil:
			p.ask(ctx, st.Ask)
		case st.Update != nil:
			p.notifyUpdate(ctx, p.fill(st.Update))
		case st.Sleep != "":
			if d, err := time.ParseDuration(st.Sleep); err == nil {
				t := time.NewTimer(d)
				select {
				case <-t.C:
				case <-p.cancelled:
				case <-ctx.Done():
				}
				t.Stop()
			}
		}
	}
}

// afterDelay is how long after its answer the After steps start.
const afterDelay = 200 * time.Millisecond

// playAfter plays the script's After steps once no turn runs.
func (p *player) playAfter() {
	time.Sleep(afterDelay)
	p.playRequests(context.Background(), p.s.After)
}

func init() {
	SessionModeScripts["multi-turn"] = MultiTurn
}
