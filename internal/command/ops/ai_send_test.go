package ops_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command/commandtest"
	"github.com/Helms-AI/agentflow/internal/command/ops"
)

// TestAgentSendAlwaysNeedsConfirmation: R30. An agent's agentflow_ai_send
// returns needs_confirmation first even with autonomy auto, queues only
// after the token, and is refused needs_person on a session a person
// started.
func TestAgentSendAlwaysNeedsConfirmation(t *testing.T) {
	f := newFixture(t)
	m := resetFake(t)
	if err := os.WriteFile(filepath.Join(f.app.Home, "config.yml"), []byte("autonomy: {local: auto, remote: auto}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := app.Open(t.Context(), f.dir, "claude")
	if err != nil {
		t.Fatal(err)
	}
	cs, _ := aiTool(t, a, "agentflow_ai_send")
	in := map[string]any{"session": string(testSession), "prompt": "Again"}
	text, isErr := callText(t, cs, "agentflow_ai_send", in)
	if isErr || !strings.Contains(text, "needs_confirmation") {
		t.Fatalf("first call: %s", text)
	}
	if len(m.follows) != 0 {
		t.Fatal("a turn was queued before the confirmation")
	}
	var pending struct {
		Token   string         `json:"confirm_token"`
		Summary app.AISendPlan `json:"summary"`
	}
	if err := json.Unmarshal([]byte(text), &pending); err != nil {
		t.Fatal(err)
	}
	if pending.Summary.Session != testSession || pending.Summary.Ceiling != aisession.CeilingConfirm || pending.Summary.Prompt != "Again" {
		t.Errorf("summary %+v", pending.Summary)
	}
	in["confirm_token"] = pending.Token
	text, isErr = callText(t, cs, "agentflow_ai_send", in)
	if isErr || !strings.Contains(text, `"queued"`) || len(m.follows) != 1 {
		t.Fatalf("confirmed call: %s (%d queued)", text, len(m.follows))
	}
	if r := m.last(); r.Kind != aisession.RequesterAgent || r.Surface != aisession.SurfaceMCP {
		t.Errorf("requester %+v", r)
	}

	m.mu.Lock()
	m.startedBy = aisession.RequesterPerson
	m.mu.Unlock()
	delete(in, "confirm_token")
	text, isErr = callText(t, cs, "agentflow_ai_send", in)
	if !isErr || !strings.Contains(text, aisession.AnswerNeedsPerson) {
		t.Errorf("agent on a person's session: %s", text)
	}
	if len(m.follows) != 1 {
		t.Errorf("queued %d", len(m.follows))
	}
}

// The CLI in an agent environment ignores --yes and refuses without the
// person's y; inside a session it refuses nested.
func TestAISendCLI(t *testing.T) {
	f := newFixture(t)
	m := resetFake(t)
	t.Setenv("CLAUDECODE", "1")
	env := &commandtest.Env{App: f.app}
	_, inv := recording()
	if err := dispatch(t, env, inv, "ai", "send", string(testSession), "--yes", "Again"); err == nil && len(m.follows) != 0 {
		t.Fatalf("an agent's --yes queued a turn: %v", err)
	}
	if len(m.follows) != 0 {
		t.Fatalf("queued %d", len(m.follows))
	}
	t.Setenv(app.SessionEnv, string(testSession))
	if err := dispatch(t, env, inv, "ai", "send", string(testSession), "Again"); err == nil || !strings.Contains(err.Error(), "nested") {
		t.Fatalf("inside a session: %v", err)
	}
	for _, bad := range [][]string{{"ai", "send", "nope", "x"}, {"ai", "send", string(testSession), strings.Repeat("x", aisession.MaxPrompt+1)}} {
		if err := dispatch(t, env, inv, bad...); err == nil {
			t.Errorf("%v accepted", bad[:3])
		}
	}
}

// F4: an approval survives the session moving between turns; the session,
// prompt, harness and ceiling stay bound, and a raised ceiling changes the
// summary the approval was given for.
func TestAISendApprovalBinding(t *testing.T) {
	f := newFixture(t)
	m := resetFake(t)
	if err := os.WriteFile(filepath.Join(f.app.Home, "config.yml"), []byte("autonomy: {local: auto, remote: auto}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := app.Open(t.Context(), f.dir, "claude")
	if err != nil {
		t.Fatal(err)
	}
	cs, _ := aiTool(t, a, "agentflow_ai_send")
	in := map[string]any{"session": string(testSession), "prompt": "Again"}
	text, _ := callText(t, cs, "agentflow_ai_send", in)
	var pending struct {
		Token string `json:"confirm_token"`
	}
	if err := json.Unmarshal([]byte(text), &pending); err != nil || pending.Token == "" {
		t.Fatalf("first call: %s", text)
	}
	m.mu.Lock()
	m.turns, m.state = 2, aisession.StateIdle
	m.mu.Unlock()
	in["confirm_token"] = pending.Token
	if text, isErr := callText(t, cs, "agentflow_ai_send", in); isErr || len(m.follows) != 1 {
		t.Fatalf("the approval failed after the session went idle: %s", text)
	}

	m.mu.Lock()
	m.startedBy, m.turns, m.state = aisession.RequesterPerson, 0, ""
	m.mu.Unlock()
	person := aisession.WithRequester(t.Context(), aisession.Requester{Kind: aisession.RequesterPerson, Surface: aisession.SurfaceTerminal, Client: "cli"})
	o := ops.AIOptions(f.app)
	before, err := f.app.AISendPrepare(person, o, testSession, "Again")
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.turns, m.state = 3, aisession.StateRunning
	m.mu.Unlock()
	same, err := f.app.AISendPrepare(person, o, testSession, "Again")
	if err != nil || same != before {
		t.Errorf("turn and state changed the summary: %+v, %+v, %v", before, same, err)
	}
	m.mu.Lock()
	m.ceiling = aisession.CeilingConfirm
	m.mu.Unlock()
	raised, err := f.app.AISendPrepare(person, o, testSession, "Again")
	if err != nil || raised == before || raised.Ceiling != aisession.CeilingConfirm {
		t.Errorf("a raised ceiling kept the summary: %+v, %+v, %v", before, raised, err)
	}
	if other, _ := f.app.AISendPrepare(person, o, testSession, "Something else"); other == before {
		t.Error("another prompt kept the summary")
	}
}
