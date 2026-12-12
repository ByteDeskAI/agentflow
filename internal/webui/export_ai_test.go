package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ryanhelms/agentflow/internal/aisession"
	"github.com/ryanhelms/agentflow/internal/bus"
)

// Test hooks for the external AI panel tests (package webui_test), which
// import internal/command/ops so the real ai.respond and ai.cancel Specs
// are registered. This package cannot import ops itself: ops imports it.

// AIConsoleForTest is a console for one worktree. Post sends a request as
// the page does, with a valid session, origin and request header.
type AIConsoleForTest struct{ s *server }

func NewAIConsoleForTest(dir string) AIConsoleForTest {
	aiLimits.mu.Lock()
	aiLimits.seen = nil
	aiLimits.mu.Unlock()
	return AIConsoleForTest{s: aiServer(dir)}
}

func (c AIConsoleForTest) Post(t *testing.T, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	return harnessRequest(t, c.s, path, body, headers)
}

// SetAINowForTest fixes the clock of the routes' rate limit.
func SetAINowForTest(t *testing.T, now *time.Time) {
	old := aiNow
	aiNow = func() time.Time { return *now }
	t.Cleanup(func() { aiNow = old })
}

// AIRuntimeForTest is a daemon event runtime serving one worktree, with the
// ai projection reading store.
type AIRuntimeForTest struct {
	WorktreeID string
	RepoID     string
	rt         *eventRuntime
	l          *listener
}

func StartAIRuntimeForTest(t *testing.T, st aisession.Store, dir string) *AIRuntimeForTest {
	t.Helper()
	oldOpts := newAIOptions
	newAIOptions = func() AIOptions { return AIOptions{Store: st} }
	t.Cleanup(func() { newAIOptions = oldOpts })
	ctx := context.Background()
	w, _, err := inspectWorktree(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	rt, stop, err := startEventRuntime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	repo, err := rt.attach(w)
	if err != nil {
		t.Fatal(err)
	}
	l, unlisten := repo.projector.listen()
	t.Cleanup(unlisten)
	return &AIRuntimeForTest{WorktreeID: w.ID, RepoID: string(repo.id), rt: rt, l: l}
}

// Emit publishes e on the runtime's bus, as the daemon's socket would.
func (r *AIRuntimeForTest) Emit(ctx context.Context, e bus.Event) error {
	_, err := r.rt.bus.Publish(ctx, e)
	return err
}

// WaitState waits up to 30 s for an ai state that satisfies ok.
func (r *AIRuntimeForTest) WaitState(t *testing.T, ok func(AIState) bool) AIState {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		select {
		case up := <-r.l.ch:
			for _, s := range up.states {
				var st AIState
				if s.Projection == ProjectionAI && json.Unmarshal(s.State, &st) == nil && ok(st) {
					return st
				}
			}
		case <-deadline:
			t.Fatal("the ai projection never showed the expected state")
			return AIState{}
		}
	}
}

// AIAskRule is the ask ID format the routes accept.
var AIAskRule = aiAskRule

// AssistantConsoleForTest is a console for one worktree behind a real
// listener, so a run's event stream can be read while other requests are
// sent. The Assistant's harness is demo.
type AssistantConsoleForTest struct {
	s      *server
	URL    string
	client *http.Client
}

func NewAssistantConsoleForTest(t *testing.T, dir string) *AssistantConsoleForTest {
	t.Helper()
	aiLimits.mu.Lock()
	aiLimits.seen = nil
	aiLimits.mu.Unlock()
	s := aiServer(dir)
	// Cleanups run in reverse order. Dispatch can outlive its HTTP request,
	// so keep the test harness until the console has drained and closed.
	oldHarness := assistantHarness
	assistantHarness = "demo"
	t.Cleanup(func() { assistantHarness = oldHarness })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.handler().ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	// Registered after the test's directories exist, so it runs before they are removed (cleanups run
	// last in, first out): a chat the test left open is ended and its session host has returned, so
	// nothing is still writing into the rig's home when t.TempDir removes it.
	t.Cleanup(func() {
		if err := s.drainAssistant(30 * time.Second); err != nil {
			t.Error(err)
		}
	})
	s.origin = srv.URL
	return &AssistantConsoleForTest{s: s, URL: srv.URL, client: srv.Client()}
}

// SetAssistantHeartbeatForTest shortens the stream's keep-alive.
func SetAssistantHeartbeatForTest(t *testing.T, d time.Duration) {
	old := assistantHeartbeat
	assistantHeartbeat = d
	t.Cleanup(func() { assistantHeartbeat = old })
}

// Post sends a request as the page does; headers override or, when empty,
// remove the defaults.
func (c *AssistantConsoleForTest) Post(t *testing.T, path, body string, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest("POST", c.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", c.s.origin)
	req.Header.Set("Authorization", "Bearer "+grantToken(c.s.session, "tab/v1", time.Now().Add(time.Hour)))
	req.Header.Set("X-Agentflow-Request", "console")
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := c.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// Get sends a GET as the page does, with a valid session.
func (c *AssistantConsoleForTest) Get(t *testing.T, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest("GET", c.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+grantToken(c.s.session, "tab/v1", time.Now().Add(time.Hour)))
	resp, err := c.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// Drain ends the chat's session and waits for its host, as the daemon does as it stops.
func (c *AssistantConsoleForTest) Drain(t *testing.T, timeout time.Duration) {
	t.Helper()
	if err := c.s.drainAssistant(timeout); err != nil {
		t.Error(err)
	}
}
