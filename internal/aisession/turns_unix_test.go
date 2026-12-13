//go:build !windows

package aisession_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/config"
)

// Phase 10A F1 tests that run shell scripts and signal processes.

// F1: between turns every file, terminal and permission request is
// refused between_turns, and the turn's terminals are killed when it ends.
func TestRequestsBetweenTurnsAreRefused(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	bin := script(t, "sleeper", "echo $$ > \"$1\"\nexec /bin/sleep 30\n")
	script := acptest.MultiTurn()
	script.Steps = []acptest.Step{{Ask: &acptest.Ask{Terminal: acptest.JSON(map[string]any{"command": "sleeper", "args": []string{pidFile}, "cwd": "{cwd}"})}}, {Sleep: "1s"}}
	script.After = []acptest.Step{
		{Ask: &acptest.Ask{Read: acptest.JSON(map[string]any{"path": "{cwd}/notes.txt"})}},
		{Ask: &acptest.Ask{Terminal: acptest.JSON(map[string]any{"command": "sleeper", "args": []string{pidFile}, "cwd": "{cwd}"})}},
		{Ask: &acptest.Ask{Permission: acptest.JSON(map[string]any{
			"toolCall": map[string]any{"toolCallId": "late", "title": "Late edit", "kind": acp.ToolEdit, "status": acp.ToolPending},
			"options":  []map[string]any{{"optionId": "allow-once", "name": "Allow once", "kind": acp.AllowOnce}, {"optionId": "reject-once", "name": "Reject", "kind": acp.RejectOnce}},
		})}},
	}
	set := staySettings(time.Minute, 0)
	set.Rules = map[string]config.AIRule{"sleeper": {Kind: config.AIRuleKindTerminal, Match: "sleeper", Decision: config.AIDecisionAllow}}
	r := newDraftRigWith(t, acptest.Script{Session: script}, set, bin)
	writeFile(t, filepath.Join(r.wt, "notes.txt"), "hello\n")
	ctx := person(context.Background())
	s := r.run(t, ctx, "Start a sleeper")
	r.waitFor(t, s.ID, "idle", idleAfter(1))

	var pid int
	deadline := time.Now().Add(10 * time.Second)
	for pid == 0 && time.Now().Before(deadline) {
		if b, err := os.ReadFile(pidFile); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatalf("the turn's terminal never started: %+v", readLog(t, r.log))
	}
	for alive(pid) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if alive(pid) {
		t.Error("the turn's terminal outlived the turn")
	}

	var after []acptest.LogEntry
	for time.Now().Before(deadline) {
		after = after[:0]
		for _, e := range readLog(t, r.log) {
			if e.Asked != "" {
				after = append(after, e)
			}
		}
		if len(after) >= 4 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(after) != 4 {
		t.Fatalf("asks logged: %+v", after)
	}
	for _, e := range after[1:3] {
		if e.ErrData != aisession.VerdictBetweenTurns {
			t.Errorf("%s between turns: code %d, %q", e.Asked, e.Code, e.ErrData)
		}
	}
	if !strings.Contains(string(after[3].Answer), "reject-once") {
		t.Errorf("permission between turns answered %s", after[3].Answer)
	}
	_, _ = r.m.Cancel(ctx, s.ID)
	r.d.Wait(t, s.ID, 60*time.Second)
	got, _, _ := r.m.Get(ctx, s.ID)
	if got.Counters.Denied < 3 || got.Counters.Asks != 0 {
		t.Errorf("counters %+v", got.Counters)
	}
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// Ruling 4: a routed draft turn whose answer passes MaxDraftAnswer fails
// only that draft (answer_too_large, nothing of the answer used); the
// session goes on and takes the next turn.
func TestRoutedDraftTurnTooLargeKeepsTheSession(t *testing.T) {
	r := newDraftRig(t, acptest.MultiTurn(), staySettings(time.Minute, 0))
	ctx := person(context.Background())
	s := r.run(t, ctx, "Say hello")
	r.waitFor(t, s.ID, "idle", idleAfter(1))
	prompt := acptest.DraftPromptPrefix + acptest.MultiTurnOversize + "\nthe frame\n"
	if _, err := r.m.FollowUp(ctx, s.ID, prompt, aisession.FollowUp{Feature: acptest.MultiTurnOversize, Record: "manifest", Targets: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, s.ID, "turn 2", idleAfter(2))
	r.mu.Lock()
	calls := r.finished
	r.mu.Unlock()
	if len(calls) != 1 || calls[0].stopReason != aisession.CodeAnswerTooLarge || calls[0].answer != "" {
		t.Errorf("FinishDraft calls: %d, stop %q, answer %d bytes", len(calls), calls[0].stopReason, len(calls[0].answer))
	}
	if _, err := r.m.FollowUp(ctx, s.ID, "Again", aisession.FollowUp{}); err != nil {
		t.Fatal(err)
	}
	got := r.waitFor(t, s.ID, "turn 3", idleAfter(3))
	if got.State != aisession.StateIdle || got.Code != "" {
		t.Errorf("the session after the oversize draft: %s %q", got.State, got.Code)
	}
	_, _ = r.m.Cancel(ctx, s.ID)
	r.d.Wait(t, s.ID, 60*time.Second)
}

// waitPid returns the pid a test script wrote to path, 0 if none within d.
func waitPid(path string, d time.Duration) int {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(path); err == nil {
			if n, _ := strconv.Atoi(strings.TrimSpace(string(b))); n > 0 {
				return n
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	return 0
}

// F1: an ask still waiting when its turn ends is denied then, as on
// cancel, and an allow sent afterwards does nothing: no terminal starts and
// no file is written. The session goes running, then idle, and the next
// turn runs.
func TestAskWaitingAtTurnEndIsDenied(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	bin := script(t, "sleeper", "echo $$ > \"$1\"\nexec /bin/sleep 30\n")
	for _, c := range []struct {
		name string
		ask  *acptest.Ask
	}{
		{"terminal", &acptest.Ask{Terminal: acptest.JSON(map[string]any{"command": "sleeper", "args": []string{pidFile}, "cwd": "{cwd}"})}},
		{"write", &acptest.Ask{Write: acptest.JSON(map[string]any{"path": "{cwd}/late.txt", "content": "late\n"})}},
	} {
		t.Run(c.name, func(t *testing.T) {
			sc := acptest.MultiTurn()
			sc.Steps = []acptest.Step{{Async: true, Ask: c.ask}, {Sleep: "1s"}}
			r := newDraftRigWith(t, acptest.Script{Session: sc}, staySettings(time.Minute, 0), bin)
			ctx := person(context.Background())
			s := r.run(t, ctx, "Ask and end the turn")
			var a aisession.AskRecord
			deadline := time.Now().Add(10 * time.Second)
			for a.ID == "" && time.Now().Before(deadline) {
				if _, asks, err := r.m.Get(ctx, s.ID); err == nil && len(asks) > 0 {
					a = asks[0]
				}
				time.Sleep(10 * time.Millisecond)
			}
			if a.ID == "" {
				t.Fatal("no ask was held")
			}
			got := r.waitFor(t, s.ID, "idle after turn 1", idleAfter(1))
			if _, asks, _ := r.m.Get(ctx, s.ID); len(asks) != 0 {
				t.Errorf("asks still held while idle: %d", len(asks))
			}
			_, _ = r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: a.ID, Decision: aisession.Allow, Fingerprint: a.Fingerprint})
			if pid := waitPid(pidFile, time.Second); pid != 0 {
				t.Errorf("the terminal started after its turn ended (pid %d)", pid)
			}
			if _, err := os.Stat(filepath.Join(r.wt, "late.txt")); err == nil {
				t.Error("the file was written after its turn ended")
			}
			var answered bool
			for _, e := range readLog(t, r.log) {
				if e.Asked != "" && e.Asked != acp.MethodRequestPermission {
					answered = true
					if e.Code != acp.CodeRequestCancelled {
						t.Errorf("%s answered code %d, want cancelled", e.Asked, e.Code)
					}
				}
			}
			if !answered {
				t.Error("the ask was never answered")
			}
			if _, err := r.m.FollowUp(ctx, s.ID, "Again", aisession.FollowUp{}); err != nil {
				t.Fatal(err)
			}
			got = r.waitFor(t, s.ID, "turn 2", idleAfter(2))
			if got.State != aisession.StateIdle {
				t.Errorf("after turn 2: %s", got.State)
			}
			_, _ = r.m.Cancel(ctx, s.ID)
			r.d.Wait(t, s.ID, 60*time.Second)
		})
	}
}

// F1: an allowed terminal asked for in the turn's last instant either
// starts inside the turn, and is killed with it, or is refused; it never
// runs while the session is idle.
func TestLastInstantTerminalDoesNotOutliveTheTurn(t *testing.T) {
	for i := range 4 {
		pidFile := filepath.Join(t.TempDir(), "pid")
		bin := script(t, "sleeper", "echo $$ > \"$1\"\nexec /bin/sleep 30\n")
		sc := acptest.MultiTurn()
		sc.Steps = []acptest.Step{{Async: true, Ask: &acptest.Ask{Terminal: acptest.JSON(map[string]any{"command": "sleeper", "args": []string{pidFile}, "cwd": "{cwd}"})}}}
		set := staySettings(time.Minute, 0)
		set.Rules = map[string]config.AIRule{"sleeper": {Kind: config.AIRuleKindTerminal, Match: "sleeper", Decision: config.AIDecisionAllow}}
		r := newDraftRigWith(t, acptest.Script{Session: sc}, set, bin)
		ctx := person(context.Background())
		s := r.run(t, ctx, "Start")
		r.waitFor(t, s.ID, "idle", idleAfter(1))
		if pid := waitPid(pidFile, time.Second); pid != 0 {
			deadline := time.Now().Add(3 * time.Second)
			for alive(pid) && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			if alive(pid) {
				t.Errorf("run %d: the terminal runs while the session is idle (pid %d)", i, pid)
			}
		}
		_, _ = r.m.Cancel(ctx, s.ID)
		r.d.Wait(t, s.ID, 60*time.Second)
	}
}

// F1: a file the harness swaps for a FIFO while its read is asked about
// never blocks the host: the read is refused, the turn ends, the session
// goes idle and ai cancel ends it.
func TestFIFOReadDoesNotBlockTheTurn(t *testing.T) {
	sc := acptest.MultiTurn()
	sc.Steps = []acptest.Step{{Async: true, Ask: &acptest.Ask{Read: acptest.JSON(map[string]any{"path": "{cwd}/.env"})}}, {Sleep: "3s"}}
	r := newDraftRigWith(t, acptest.Script{Session: sc}, staySettings(time.Minute, 0))
	p := filepath.Join(r.wt, ".env")
	writeFile(t, p, "A=1\n")
	// Whatever happens, the test never leaves a reader waiting.
	t.Cleanup(func() {
		if f, err := os.OpenFile(p, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
	})
	ctx := person(context.Background())
	s := r.run(t, ctx, "Read the env file")
	var a aisession.AskRecord
	deadline := time.Now().Add(10 * time.Second)
	for a.ID == "" && time.Now().Before(deadline) {
		if _, asks, err := r.m.Get(ctx, s.ID); err == nil && len(asks) > 0 {
			a = asks[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	if a.ID == "" {
		t.Fatal("the read was not held as an ask")
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: a.ID, Decision: aisession.Allow, Fingerprint: a.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, s.ID, "idle after turn 1", idleAfter(1))
	for _, e := range readLog(t, r.log) {
		if e.Asked == acp.MethodReadTextFile && e.Code == 0 {
			t.Errorf("the FIFO read was answered: %s", e.Answer)
		}
	}
	if _, err := r.m.Cancel(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if end := r.d.Wait(t, s.ID, 20*time.Second); end.State != aisession.StateEnded {
		t.Errorf("after ai cancel: %s", end.State)
	}
}
