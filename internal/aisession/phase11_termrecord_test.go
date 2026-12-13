//go:build linux || darwin

package aisession_test

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/config"
)

// terminalEntries is how many terminals each terminals.json under home lists.
func terminalEntries(t *testing.T, home string) []int {
	t.Helper()
	var out []int
	_ = filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "terminals.json" {
			return nil
		}
		b, _ := os.ReadFile(p)
		var list []json.RawMessage
		if err := json.Unmarshal(b, &list); err != nil {
			t.Errorf("%s: %v", p, err)
		}
		out = append(out, len(list))
		return nil
	})
	return out
}

// P5.11: a terminal whose leader exited while its children run has its
// group killed, children included, when it is released and when the turn
// or session ends; only then is its entry dropped from terminals.json.
func TestPhase11TerminalListedUntilReleased(t *testing.T) {
	skipNotUnix(t)
	pidFile := filepath.Join(t.TempDir(), "child")
	bin := script(t, "leaver", "/bin/sleep 30 &\necho $! > \""+pidFile+"\"\nexit 0\n")
	set := aisessiontest.Settings{
		Rules: map[string]config.AIRule{"leaver": {Kind: config.AIRuleKindTerminal, Match: "leaver", Decision: config.AIDecisionAllow}},
	}
	for _, release := range []bool{false, true} {
		t.Run("release "+strconv.FormatBool(release), func(t *testing.T) {
			_ = os.Remove(pidFile)
			steps := []aisessiontest.Step{
				call(acp.MethodTerminalCreate, map[string]any{"sessionId": "$SESSION", "command": "leaver"}),
				call(acp.MethodTerminalWaitForExit, map[string]any{"sessionId": "$SESSION", "terminalId": "$TERMINAL"}),
			}
			if release {
				steps = append(steps, call(acp.MethodTerminalRelease, map[string]any{"sessionId": "$SESSION", "terminalId": "$TERMINAL"}))
			}
			r := newRig(t, aisessiontest.Script{Steps: steps}, set, bin)
			if s := r.run(t, person(context.Background()), "leave"); s.Code != aisession.CodeEndTurn {
				t.Fatalf("session ended %s", s.Code)
			}
			b, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatal(err)
			}
			child, _ := strconv.Atoi(strings.TrimSpace(string(b)))
			t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
			deadline := time.Now().Add(5 * time.Second)
			for syscall.Kill(child, 0) == nil && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			if syscall.Kill(child, 0) == nil {
				t.Error("the child of an exited leader still runs after the session")
			}
			if got := terminalEntries(t, r.home); len(got) != 1 || got[0] != 0 {
				t.Errorf("terminals.json lists %v, want [0]", got)
			}
		})
	}
}
