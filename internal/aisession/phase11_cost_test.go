package aisession_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/bus/store"
)

// Phase 11 B.15 (R25): a session whose harness reports a cost stores every
// event it publishes in the repository store, and no file of that store
// holds the cost.
func TestPhase11NoCostInTheRepositoryStore(t *testing.T) {
	usage := aisessiontest.Params(map[string]any{"sessionUpdate": "usage_update", "used": 1200, "size": 200000,
		"cost": map[string]any{"amount": 0.4242, "currency": "USD"}})
	r := newRigWith(t, aisessiontest.Script{Steps: []aisessiontest.Step{{Update: usage}}}, aisessiontest.Settings{AgentStart: true}, nil)
	s := r.run(t, person(context.Background()), "say hello")
	st, err := store.Open(t.Context(), s.Common, store.RoleAppender)
	if err != nil {
		t.Fatal(err)
	}
	events := r.drain()
	if len(events) == 0 {
		t.Fatal("no events")
	}
	stored := 0
	for _, e := range events {
		// The rig's events name the test's repository ID; delivery stores
		// each in the store of its repository.
		e.Repo = st.Repo()
		if e.Source == "" {
			e.Source = "cli" // as delivery sends them (source cli)
		}
		e = e.Normalize(time.Now())
		if info, ok := bus.Lookup(e.Type); ok && info.Transient {
			continue
		}
		if _, err := st.Append(t.Context(), e); err != nil {
			t.Fatalf("%s: %v", e.Type, err)
		}
		stored++
	}
	_ = st.Close()
	if stored == 0 {
		t.Fatal("no durable event")
	}
	files := 0
	err = filepath.WalkDir(store.Path(s.Common), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// The cost's value and keys, not "4242" alone: event IDs and
		// timestamps can hold those digits.
		for _, bad := range []string{"0.4242", "USD", `"cost`, `"amount"`} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s holds %q", path, bad)
			}
		}
		return nil
	})
	if err != nil || files == 0 {
		t.Fatalf("store files: %d, %v", files, err)
	}
}
