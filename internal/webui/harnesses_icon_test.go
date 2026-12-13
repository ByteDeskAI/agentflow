package webui

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/harness"
	"github.com/Helms-AI/agentflow/internal/harness/acpregistry"
	"github.com/Helms-AI/agentflow/internal/harness/harnesstest"
)

// The icon route serves only the pinned registry's checked icons, as
// images that can do nothing, and needs no session.
func TestHarnessIconEndpoint(t *testing.T) {
	harnesstest.PATH(t)
	s := testServer(t)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, httptest.NewRequest("GET", s.origin+path, nil))
		return w
	}
	w := get("/harness-icons/claude-acp.svg")
	want, _ := acpregistry.Icon("claude-acp")
	if w.Code != 200 || w.Body.String() != string(want) || len(want) == 0 {
		t.Fatalf("icon: %d, %d bytes", w.Code, w.Body.Len())
	}
	for name, value := range map[string]string{
		"Content-Type":                 "image/svg+xml",
		"Content-Security-Policy":      "default-src 'none'; style-src 'unsafe-inline'; sandbox",
		"X-Content-Type-Options":       "nosniff",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Cache-Control":                "private, max-age=3600",
	} {
		if got := w.Header().Get(name); got != value {
			t.Errorf("%s: %q, want %q", name, got, value)
		}
	}
	for _, path := range []string{"/harness-icons/", "/harness-icons/claude-acp", "/harness-icons/claude-acp.png", "/harness-icons/no-such-agent.svg",
		"/harness-icons/Claude-ACP.svg", "/harness-icons/..%2Fagents%2Fclaude-acp.svg", "/harness-icons/claude-acp.svg/x", "/harness-icons/SOURCE.json"} {
		if w := get(path); w.Code == 200 && strings.Contains(w.Header().Get("Content-Type"), "svg") {
			t.Errorf("%s: served %d bytes", path, w.Body.Len())
		}
	}
	// Another host's page cannot read it through this daemon's name.
	w = httptest.NewRecorder()
	s.handler().ServeHTTP(w, httptest.NewRequest("GET", "http://evil.invalid/harness-icons/claude-acp.svg", nil))
	if w.Code != 403 {
		t.Errorf("another host: %d", w.Code)
	}
}

// The state names the harnesses that carry the registry's icon: found
// ones the registry describes, never one that only reuses an ID.
func TestHarnessesStateListsIcons(t *testing.T) {
	registry := func(id string, sources ...string) harness.Harness {
		h := testHarness(id, harness.StateNative, "/x/"+id)
		h.Sources = sources
		return h
	}
	det := &scriptedDetector{}
	det.set(registry("gemini", harness.SourceRegistry, harness.SourceAgentflow), registry("codex-acp", harness.SourcePersonal),
		registry("my-agent", harness.SourceRegistry), harness.Harness{ID: "claude-acp", State: harness.StateNotInstalled, Sources: []string{harness.SourceRegistry}})
	runSource(t, det)
	st := harnessesStateOf(currentHarnesses(), nil, "")
	if got := strings.Join(st.Icons, ","); got != "gemini" {
		t.Errorf("icons %q, want gemini only", got)
	}
}
