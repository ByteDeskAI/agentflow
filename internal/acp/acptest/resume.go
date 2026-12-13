package acptest

import (
	"context"
	"encoding/json"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/jsonrpc"
)

// Phase 10A (lane 10A.3, ADR "Phase 10A resume" and "Phase 10A fake agent
// and test guard"): session/load and the scripts of cmd/fake-acp's resume
// modes.

func init() {
	SessionModeScripts["resume"] = Resume
	SessionModeScripts["resume-noload"] = ResumeNoLoad
}

// ResumeTurnText is the agent message of the prompt turn of the resume
// modes.
const ResumeTurnText = "Continuing where we left off."

// ResumeReplayedUpdates is how many session/update notifications
// --mode=resume sends while it answers session/load: a user message, an
// agent message and a tool call. The fs/read_text_file request between
// them is not an update.
const ResumeReplayedUpdates = 3

// Resume is --mode=resume: initialize with loadSession true. session/load
// replays a user message, an agent message, a completed tool call and an
// fs/read_text_file request (agentflow denies it with -32001), then
// answers. The prompt turn, after session/load or session/new alike, plays
// ResumeTurnText and end_turn. Set Modes on the script to have both
// answers report modes.
func Resume() *SessionScript {
	return &SessionScript{
		Load: []Step{
			update(map[string]any{
				"sessionUpdate": acp.UpdateUserMessageChunk,
				"content":       map[string]any{"type": "text", "text": "Add a greeting to notes.txt."},
			}),
			chunk("I added a greeting to notes.txt."),
			askRead("{cwd}/notes.txt"),
			update(map[string]any{
				"sessionUpdate": acp.UpdateToolCall,
				"toolCallId":    "replayed-edit", "title": "Edit notes.txt", "kind": acp.ToolEdit, "status": acp.ToolCompleted,
				"locations": []map[string]any{{"path": "{cwd}/notes.txt"}},
			}),
		},
		Steps: []Step{chunk(ResumeTurnText), {Stop: acp.StopEndTurn}},
	}
}

// ResumeNoLoad is --mode=resume-noload: initialize with loadSession false;
// session/load gets -32601. A session/new session plays the same turn as
// Resume.
func ResumeNoLoad() *SessionScript {
	return &SessionScript{
		NoLoadSession: true,
		Steps:         []Step{chunk(ResumeTurnText), {Stop: acp.StopEndTurn}},
	}
}

// load answers session/load: it takes the requested sessionId and cwd,
// plays the Load steps (updates, asks, unasked tool calls and sleeps;
// other steps are skipped). handle then answers with the script's Modes, as
// session/new does.
func (p *player) load(ctx context.Context, r *jsonrpc.Request) {
	var req struct {
		SessionID string `json:"sessionId"`
		Cwd       string `json:"cwd"`
	}
	_ = json.Unmarshal(r.Params, &req)
	p.mu.Lock()
	p.loaded, p.cwd = req.SessionID, req.Cwd
	p.mu.Unlock()
	for _, st := range p.s.Load {
		if ctx.Err() != nil {
			break
		}
		if st.ToolUnasked != nil {
			p.toolUnasked(ctx, p.fill(st.ToolUnasked))
			continue
		}
		p.playRequests(ctx, []Step{st}) // updates, asks (Async too) and sleeps
	}
}
