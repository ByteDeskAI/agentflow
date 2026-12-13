//go:build !windows

package app

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// Phase 11 B.4: a named pipe, a link or a folder at a session's
// session.json makes ai history and ai status return within 2 s, listing
// the session as invalid; a readable session is still listed as before.
func TestAIPhase11InvalidSessionRecords(t *testing.T) {
	dir := newRepo(t)
	t.Setenv(SessionEnv, "")
	a, err := Open(context.Background(), dir, "cli")
	if err != nil {
		t.Fatal(err)
	}
	old := NewAIManager
	t.Cleanup(func() { NewAIManager = old })
	NewAIManager = aisession.NewManager
	o := aisession.Options{Home: t.TempDir()}
	ctx := context.Background()
	st, err := aisession.OpenStore(o.Home)
	if err != nil {
		t.Fatal(err)
	}
	common, err := a.commonDir(ctx)
	if err != nil {
		t.Fatal(err)
	}
	good, err := st.Create(aisession.Session{ID: aisession.NewID(), Common: common, Worktree: common, Harness: "fake"}, "Say hello", aisession.Caps{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Update(good.ID, func(s *aisession.Session) error { s.State = aisession.StateEnded; return nil }); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := map[aisession.ID]func(string) error{
		aisession.NewID(): func(p string) error { return syscall.Mkfifo(p, 0o600) },
		aisession.NewID(): func(p string) error { return os.Symlink(target, p) },
		aisession.NewID(): func(p string) error { return os.Mkdir(p, 0o700) },
	}
	for id, mk := range bad {
		d := st.Dir(id)
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := mk(filepath.Join(d, "session.json")); err != nil {
			t.Fatal(err)
		}
	}
	within := func(what string, fn func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { fn(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s did not return within 2 s", what)
		}
	}
	invalid := func(what string, got []aisession.InvalidSession) {
		t.Helper()
		if len(got) != len(bad) {
			t.Fatalf("%s: invalid %+v", what, got)
		}
		for _, v := range got {
			if bad[v.Session] == nil || v.State != aisession.StateInvalid {
				t.Errorf("%s: %+v", what, v)
			}
		}
	}
	within("ai status", func() {
		res, err := a.AIStatus(ctx, o, "", 0)
		if err != nil {
			t.Error(err)
			return
		}
		list := res.(AIStatusList)
		if len(list.Sessions) != 1 || list.Sessions[0].ID != good.ID {
			t.Errorf("sessions %+v", list.Sessions)
		}
		invalid("ai status", list.Invalid)
	})
	within("ai history", func() {
		res, err := a.AIHistory(ctx, o, aisession.Query{Text: "hello"})
		if err != nil {
			t.Error(err)
			return
		}
		if len(res.Sessions) != 1 || res.Sessions[0].Session != good.ID {
			t.Errorf("history %+v", res.Sessions)
		}
		invalid("ai history", res.Invalid)
	})
}
