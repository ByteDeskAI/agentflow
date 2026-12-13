package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/gh"
)

// standupGolden is agentflow standup's output for deliveryRepo, with the
// time-dependent "since" left out. Phase 11 B.15: phase 10B's standup
// draft feature did not change it.
const standupGolden = `{
  "commits": [
    "feat(PLAT-1): add quota",
    "chore(PLAT-1): init"
  ],
  "format": "Yesterday / Today / Blockers. Keep it to 3-5 bullets total.",
  "prs": [
    "Add the quota (open)"
  ],
  "reviewed": [
    "Fix the docs"
  ]
}`

func TestStandupUnchanged(t *testing.T) {
	a := deliveryRepo(t)
	a.ghc = gh.New("fixture-token")
	ciTransport(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/user":
			_, _ = w.Write([]byte(`{"id":1,"login":"dev"}`))
		case r.URL.Path == "/search/issues" && strings.Contains(r.URL.Query().Get("q"), "reviewed-by:dev"):
			_, _ = w.Write([]byte(`{"items":[{"number":2,"title":"Fix the docs","state":"closed"}]}`))
		case r.URL.Path == "/search/issues" && strings.Contains(r.URL.Query().Get("q"), "author:dev"):
			_, _ = w.Write([]byte(`{"items":[{"number":1,"title":"Add the quota","state":"open"}]}`))
		default:
			t.Errorf("request %s", r.URL)
			http.Error(w, "no", http.StatusNotFound)
		}
	})
	out, err := a.Standup(t.Context(), 48*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	since, _ := out["since"].(string)
	if _, err := time.Parse(time.RFC3339, since); err != nil {
		t.Errorf("since %q", since)
	}
	delete(out, "since")
	got, _ := json.MarshalIndent(out, "", "  ")
	if string(got) != standupGolden {
		t.Errorf("standup output changed:\n%s\nwant:\n%s", got, standupGolden)
	}
}
