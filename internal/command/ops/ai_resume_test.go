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
)

// TestResumeParity: owner decision 6 through both surfaces. An agent's
// agentflow_ai_resume returns needs_confirmation first even with autonomy
// auto, starts only after the token, and always detached; the CLI in an
// agent environment ignores --yes; inside a session it refuses nested. The
// rule that an agent resumes only an agent-started session is the
// Manager's (aisession TestResumeChecks); its refusal reaches the tool.
func TestResumeParity(t *testing.T) {
	f := newFixture(t)
	m := resetFake(t)
	if err := os.WriteFile(filepath.Join(f.app.Home, "config.yml"), []byte("autonomy: {local: auto, remote: auto}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := app.Open(t.Context(), f.dir, "claude")
	if err != nil {
		t.Fatal(err)
	}
	cs, _ := aiTool(t, a, "agentflow_ai_resume")
	in := map[string]any{"session": string(testSession), "prompt": "Continue"}
	text, isErr := callText(t, cs, "agentflow_ai_resume", in)
	if isErr || !strings.Contains(text, "needs_confirmation") {
		t.Fatalf("first call: %s", text)
	}
	if len(m.starts) != 0 {
		t.Fatal("a session started before the confirmation")
	}
	var pending struct {
		Token string `json:"confirm_token"`
	}
	if err := json.Unmarshal([]byte(text), &pending); err != nil || pending.Token == "" {
		t.Fatalf("pending %s", text)
	}
	in["confirm_token"] = pending.Token
	text, isErr = callText(t, cs, "agentflow_ai_resume", in)
	if isErr || len(m.starts) != 1 {
		t.Fatalf("confirmed call: %s (%d started)", text, len(m.starts))
	}
	r := m.starts[0]
	if r.Resume == nil || r.Resume.From != testSession || !r.Detach || r.Harness != "" || r.Prompt != "Continue" {
		t.Errorf("start %+v", r)
	}
	if by := m.last(); by.Kind != aisession.RequesterAgent || by.Surface != aisession.SurfaceMCP {
		t.Errorf("requester %+v", by)
	}

	m.mu.Lock()
	m.refuse = &aisession.Refusal{Code: aisession.AnswerNeedsPerson, Message: "An agent may resume only a session an agent started."}
	m.mu.Unlock()
	delete(in, "confirm_token")
	if text, isErr := callText(t, cs, "agentflow_ai_resume", in); !isErr || !strings.Contains(text, aisession.AnswerNeedsPerson) {
		t.Errorf("agent on a person's session: %s", text)
	}
	m.mu.Lock()
	m.refuse = nil
	m.mu.Unlock()

	t.Setenv("CLAUDECODE", "1")
	env := &commandtest.Env{App: f.app}
	_, inv := recording()
	_ = dispatch(t, env, inv, "ai", "resume", string(testSession), "--yes", "Continue")
	if len(m.starts) != 1 {
		t.Fatalf("an agent's --yes started a session (%d)", len(m.starts))
	}
	t.Setenv(app.SessionEnv, string(testSession))
	if err := dispatch(t, env, inv, "ai", "resume", string(testSession), "Continue"); err == nil || !strings.Contains(err.Error(), "nested") {
		t.Fatalf("inside a session: %v", err)
	}
	for _, bad := range [][]string{{"ai", "resume", "nope", "x"}, {"ai", "resume", string(testSession), strings.Repeat("x", aisession.MaxPrompt+1)}, {"ai", "resume", string(testSession)}} {
		if err := dispatch(t, env, inv, bad...); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
