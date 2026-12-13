package aisession_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
)

// A command request's ask shows every character of its line: an escape
// character or a terminal sequence in it is marked <U+XXXX>, and nothing
// after it is hidden. The person allows what the ask shows, and that is
// what runs.
func TestAskShowsEveryCharacterOfACommand(t *testing.T) {
	skipNotUnix(t)
	for name, esc := range map[string]string{
		"ESC and one character": "\x1bX",
		"OSC":                   "\x1b]0",
		"DCS":                   "\x1bP",
		"CSI":                   "\x1b[",
		"8-bit CSI":             "\u009b",
		"8-bit OSC":             "\u009d",
		"ESC before a letter":   "\x1b",
	} {
		t.Run(name, func(t *testing.T) {
			bin := script(t, "runit", `/bin/sh -c "$1"`+"\n")
			mark := filepath.Join(t.TempDir(), "tail-ran")
			line := "echo ok " + esc + "; touch " + mark
			r := newRig(t, aisessiontest.Script{Steps: []aisessiontest.Step{
				call(acp.MethodTerminalCreate, map[string]any{"sessionId": "$SESSION", "command": "runit", "args": []string{line}}),
				call(acp.MethodTerminalWaitForExit, map[string]any{"sessionId": "$SESSION", "terminalId": "$TERMINAL"}),
			}}, aisessiontest.Settings{}, bin)
			ctx := person(context.Background())
			s := r.start(t, ctx, "run it")
			a := r.waitAsk(t, s.ID)
			if !strings.Contains(a.Line, "touch "+mark) || !strings.Contains(a.Line, "<U+") || strings.ContainsAny(a.Line, "\x1b\u009b\u009d") {
				t.Errorf("the ask shows %q, not every character of %q", a.Line, line)
				_, _ = r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: a.ID, Decision: aisession.Deny})
				r.d.Wait(t, s.ID, 60*time.Second)
				return
			}
			if _, err := r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: a.ID, Decision: aisession.Allow, Fingerprint: a.Fingerprint}); err != nil {
				t.Fatal(err)
			}
			r.d.Wait(t, s.ID, 60*time.Second)
			for _, it := range r.items(t, s.ID) {
				if it.Kind == aisession.ItemTerminal && (strings.ContainsAny(string(it.Data), "\x1b\u009b\u009d") || !strings.Contains(string(it.Data), "touch ")) {
					t.Errorf("terminal item %s", it.Data)
				}
			}
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(mark); err == nil {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Errorf("the allowed command did not run its tail: %+v", aisessiontest.Calls(aisessiontest.ReadLog(t, r.agent.Log), acp.MethodTerminalCreate))
		})
	}
}

// Every other value of an ask, and of its terminal items, shows every
// character too: the program, the folder, an environment value, a write's
// path and its diff header.
func TestAskShowsEveryCharacterOfItsValues(t *testing.T) {
	skipNotUnix(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(base, "b\x1bXin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Skipf("the file system refuses the name: %v", err)
	}
	if err := os.WriteFile(filepath.Join(bin, "runit"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, aisessiontest.Script{Steps: []aisessiontest.Step{
		call(acp.MethodTerminalCreate, map[string]any{"sessionId": "$SESSION", "command": "runit", "cwd": "$CWD/c\x1bXd",
			"env": []map[string]string{{"name": "V", "value": "x\x1bPy; hidden tail"}}}),
		call(acp.MethodWriteTextFile, map[string]any{"sessionId": "$SESSION", "path": "$CWD/n\x1b]o.txt", "content": "x"}),
	}}, aisessiontest.Settings{}, bin)
	if err := os.Mkdir(filepath.Join(r.wt, "c\x1bXd"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := person(context.Background())
	s := r.start(t, ctx, "run it")
	shown := func(what, v, want string) {
		t.Helper()
		if !strings.Contains(v, want) || strings.ContainsRune(v, 0x1b) {
			t.Errorf("%s shows %q, want it to hold %q", what, v, want)
		}
	}
	a := r.waitAsk(t, s.ID)
	shown("program", a.Program, "b<U+001B>Xin")
	shown("cwd", a.Cwd, "c<U+001B>Xd")
	if len(a.Env) != 1 {
		t.Fatalf("env %+v", a.Env)
	}
	shown("env value", a.Env[0].Value, "x<U+001B>Py; hidden tail")
	if _, err := r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: a.ID, Decision: aisession.Deny}); err != nil {
		t.Fatal(err)
	}
	w := r.waitAskOtherThan(t, s.ID, a.ID)
	if len(w.Paths) != 1 {
		t.Fatalf("write ask %+v", w)
	}
	shown("path", w.Paths[0], "n<U+001B>]o.txt")
	for _, p := range w.ResolvedPaths {
		shown("resolved path", p, "n<U+001B>]o.txt")
	}
	if w.Diff == nil {
		t.Fatal("no diff")
	}
	shown("diff header", w.Diff.Path, "n<U+001B>]o.txt")
	if _, err := r.m.Answer(ctx, aisession.AnswerRequest{Session: s.ID, Ask: w.ID, Decision: aisession.Deny}); err != nil {
		t.Fatal(err)
	}
	r.d.Wait(t, s.ID, 60*time.Second)
	for _, it := range r.items(t, s.ID) {
		if strings.ContainsRune(string(it.Data), 0x1b) || strings.Contains(string(it.Data), `\u001b`) {
			t.Errorf("item %s %s", it.Kind, it.Data)
		}
	}
}
