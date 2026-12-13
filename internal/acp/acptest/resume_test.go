package acptest_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/jsonrpc"
)

func (s *session) initialize(t *testing.T) acp.InitializeResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	init, err := acp.Initialize(ctx, s.proc.Conn(), acp.SessionInitialize("1.0.0"))
	if err != nil {
		t.Fatalf("initialize: %v", err)
	}
	return init
}

func (s *session) load(t *testing.T, id, cwd string) (acp.LoadSessionResponse, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return acp.LoadSession(ctx, s.proc.Conn(), acp.LoadSessionRequest{SessionID: id, Cwd: cwd})
}

func (s *session) updates() []acp.SessionNotification {
	s.host.mu.Lock()
	defer s.host.mu.Unlock()
	return append([]acp.SessionNotification(nil), s.host.updates...)
}

func TestResumeModeReplaysThenPrompts(t *testing.T) {
	s := launch(t, acptest.SessionModeScripts["resume"](), nil)
	if init := s.initialize(t); !init.AgentCapabilities.LoadSession {
		t.Fatal("initialize: loadSession false")
	}
	// The cwd is outside the test host's worktree, so it denies the
	// replayed read with -32001, as agentflow's replay mode does.
	cwd := filepath.Join(filepath.Dir(s.worktree), "elsewhere")
	const id = "sess_earlier"
	if resp, err := s.load(t, id, cwd); err != nil || resp.Modes != nil {
		t.Fatalf("session/load: %+v %v", resp, err)
	}
	replayed := s.updates()
	if len(replayed) != acptest.ResumeReplayedUpdates {
		t.Fatalf("replayed %+v", replayed)
	}
	kinds := []acp.UpdateKind{acp.UpdateUserMessageChunk, acp.UpdateAgentMessageChunk, acp.UpdateToolCall}
	for i, u := range replayed {
		if u.SessionID != id || u.Update.Kind != kinds[i] {
			t.Errorf("update %d: %s %s", i, u.SessionID, u.Update.Kind)
		}
	}
	if tc := replayed[2].Update.ToolCall; tc == nil || tc.Status != acp.ToolCompleted || tc.Locations[0].Path != cwd+"/notes.txt" {
		t.Errorf("tool call %+v", tc)
	}
	asks := s.asks(t)
	if len(asks) != 1 || asks[0].Asked != acp.MethodReadTextFile || asks[0].Code != acp.CodeDenied {
		t.Fatalf("asks %+v", asks)
	}

	resp, err := s.prompt(t, id)
	if err != nil || resp.StopReason != acp.StopEndTurn {
		t.Fatalf("prompt: %+v %v", resp, err)
	}
	all := s.updates()
	last := all[len(all)-1]
	if len(all) != acptest.ResumeReplayedUpdates+1 || last.SessionID != id || last.Update.Content == nil || last.Update.Content.Text != acptest.ResumeTurnText {
		t.Fatalf("turn %+v", all[acptest.ResumeReplayedUpdates:])
	}

	// The log records session/load and its sessionId.
	entries, err := acptest.ReadLog(s.log)
	if err != nil {
		t.Fatal(err)
	}
	var loads []string
	for _, e := range entries {
		if e.Method == acp.MethodSessionLoad {
			loads = append(loads, string(e.Params))
		}
	}
	if len(loads) != 1 || loads[0] != `{"sessionId":"sess_earlier","cwd":"`+jsonEscape(cwd)+`","mcpServers":[]}` {
		t.Errorf("logged loads %v", loads)
	}
}

func TestResumeModeReportsModes(t *testing.T) {
	script := acptest.SessionModeScripts["resume"]()
	script.Modes = &acp.SessionModeState{CurrentModeID: "ask", AvailableModes: []acp.SessionMode{{ID: "ask", Name: "Ask"}, {ID: "code", Name: "Code"}}}
	s := launch(t, script, nil)
	s.initialize(t)
	resp, err := s.load(t, "sess_earlier", s.worktree)
	if err != nil {
		t.Fatal(err)
	}
	if m := resp.Modes; m == nil || m.CurrentModeID != "ask" || len(m.AvailableModes) != 2 || m.AvailableModes[1].ID != "code" {
		t.Fatalf("modes %+v", resp.Modes)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := acp.SetMode(ctx, s.proc.Conn(), acp.SetSessionModeRequest{SessionID: "sess_earlier", ModeID: "code"}); err != nil {
		t.Fatal(err)
	}
	entries, err := acptest.ReadLog(s.log)
	if err != nil {
		t.Fatal(err)
	}
	var set []string
	for _, e := range entries {
		if e.Method == acp.MethodSessionSetMode {
			set = append(set, string(e.Params))
		}
	}
	if len(set) != 1 || set[0] != `{"sessionId":"sess_earlier","modeId":"code"}` {
		t.Errorf("set_mode %v", set)
	}
}

func TestResumeModePlainSession(t *testing.T) {
	s := launch(t, acptest.SessionModeScripts["resume"](), nil)
	id := s.start(t)
	resp, err := s.prompt(t, id)
	if err != nil || resp.StopReason != acp.StopEndTurn {
		t.Fatalf("prompt: %+v %v", resp, err)
	}
	u := s.updates()
	if len(u) != 1 || u[0].SessionID != acptest.DefaultSessionID || u[0].Update.Content.Text != acptest.ResumeTurnText {
		t.Fatalf("updates %+v", u)
	}
}

func TestResumeNoLoadMode(t *testing.T) {
	s := launch(t, acptest.SessionModeScripts["resume-noload"](), nil)
	if init := s.initialize(t); init.AgentCapabilities.LoadSession {
		t.Fatal("initialize: loadSession true")
	}
	_, err := s.load(t, "sess_earlier", s.worktree)
	var rerr *jsonrpc.Error
	if !errors.As(err, &rerr) || rerr.Code != jsonrpc.CodeMethodNotFound {
		t.Fatalf("session/load: %v, want -32601", err)
	}
	if u := s.updates(); len(u) != 0 {
		t.Fatalf("updates %+v", u)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ns, err := acp.NewSession(ctx, s.proc.Conn(), acp.NewSessionRequest{Cwd: s.worktree})
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := s.prompt(t, ns.SessionID); err != nil || resp.StopReason != acp.StopEndTurn {
		t.Fatalf("prompt: %+v %v", resp, err)
	}
}

// jsonEscape is v escaped for use inside a JSON string.
func jsonEscape(v string) string {
	b, _ := json.Marshal(v)
	return string(b[1 : len(b)-1])
}
