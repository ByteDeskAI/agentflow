package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// ai usage is scoped to the App's repository, looks 30 days back unless
// told otherwise, creates nothing, and is never read by a session.
func TestAIUsageScope(t *testing.T) {
	dir := newRepo(t)
	t.Setenv(SessionEnv, "")
	a, err := Open(context.Background(), dir, "cli")
	if err != nil {
		t.Fatal(err)
	}
	o := aisession.Options{Home: t.TempDir()}
	ctx := context.Background()

	res, err := a.AIUsage(ctx, o, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(res); !strings.Contains(string(raw), `"rows":[],"sessions":0`) || res.Note == "" {
		t.Errorf("no usage: %s", raw)
	}
	if _, err := os.Stat(filepath.Join(o.Home, "ai")); !os.IsNotExist(err) {
		t.Errorf("a read created the store: %v", err)
	}

	common, err := a.commonDir(ctx)
	if err != nil {
		t.Fatal(err)
	}
	add := func(common string, ago time.Duration) {
		end := time.Now().Add(-ago)
		if err := aisession.RecordUsage(o.Home, aisession.Session{ID: aisession.NewID(), State: aisession.StateEnded, Code: aisession.CodeEndTurn,
			Common: common, Harness: "fake", CreatedAt: end.Add(-time.Second), EndedAt: &end}); err != nil {
			t.Fatal(err)
		}
	}
	add(common, 60*24*time.Hour)
	add(common, time.Hour)
	add(t.TempDir(), time.Hour)

	for days, want := range map[int]int{0: 1, 90: 2, 100000: 2} {
		res, err := a.AIUsage(ctx, o, days, "")
		if err != nil {
			t.Fatal(err)
		}
		if res.Sessions != want || len(res.Rows) != 1 || res.Rows[0].Feature != "run" || res.Rows[0].Harness != "fake" || res.Rows[0].Sessions != want {
			t.Errorf("%d days: %+v", days, res)
		}
	}

	t.Setenv(SessionEnv, string(aisession.NewID()))
	var refusal *aisession.Refusal
	if _, err := a.AIUsage(ctx, o, 0, ""); !errors.As(err, &refusal) || refusal.Code != aisession.RefuseNested {
		t.Errorf("inside a session: %v", err)
	}
}
