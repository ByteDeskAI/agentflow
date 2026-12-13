package ops

import (
	"bytes"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
)

// pasted is what a shell's own parser makes of line, a command printed for
// pasting: the arguments agentflow would get. POSIX sh checks the syntax
// first (sh -n); PowerShell parses it too, on Windows only.
func pasted(t *testing.T, line string) []string {
	t.Helper()
	if runtime.GOOS == "windows" {
		ps, err := exec.LookPath("powershell")
		if err != nil {
			t.Skip("no PowerShell")
		}
		script := "function agentflow { foreach ($a in $args) { [Console]::Out.Write($a + [char]0) } }; " + line
		out, err := exec.Command(ps, "-NoProfile", "-NonInteractive", "-Command", script).Output()
		if err != nil {
			t.Fatalf("PowerShell does not run %q: %v", line, err)
		}
		return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	}
	if out, err := exec.Command("/bin/sh", "-n", "-c", line).CombinedOutput(); err != nil {
		t.Fatalf("sh -n refuses %q: %v %s", line, err, out)
	}
	out, err := exec.Command("/bin/sh", "-c", `agentflow() { for a in "$@"; do printf '%s\0' "$a"; done; }; `+line).Output()
	if err != nil {
		t.Fatalf("sh does not run %q: %v", line, err)
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

// commandIn is the "agentflow ..." command in text, up to the end of its
// line or a closing parenthesis.
func commandIn(t *testing.T, text string) string {
	t.Helper()
	i := strings.Index(text, "agentflow ")
	if i < 0 {
		t.Fatalf("no command in %q", text)
	}
	line := text[i:]
	if j := strings.IndexAny(line, "\n("); j >= 0 {
		line = line[:j]
	}
	return strings.TrimSpace(line)
}

// Phase 11 P8.7: every command form the AI commands print for pasting
// gives the shell exactly the arguments it names.
func TestPhase11PrintedCommandsPasteAsTheirArguments(t *testing.T) {
	id := aisession.ID("ais_0123456789abcdef0123456789abcdef")
	ask := "ask_0123456789abcdef"
	var status bytes.Buffer
	printAIStatus(&status, app.AIStatusList{Sessions: []app.AISessionStatus{{
		Session: aisession.Session{ID: id, Harness: "drafter", State: aisession.StateWaiting, CreatedAt: time.Now()},
		Asks:    []app.AIAsk{{ID: ask, Kind: aisession.KindTerminal, Line: "echo 'a b'; rm -rf ~ $(x) `y`", CanAllow: true}},
	}}}, time.Now(), 80)
	var respond []string
	for _, l := range strings.Split(status.String(), "\n") {
		if strings.Contains(l, "agentflow ai respond") {
			respond = append(respond, strings.TrimSpace(l))
		}
	}
	for _, c := range []struct {
		name, line string
		want       []string
	}{
		{"ai respond --allow", respond[0], []string{"ai", "respond", string(id), ask, "--allow"}},
		{"ai respond --reject", respond[1], []string{"ai", "respond", string(id), ask, "--reject"}},
		{"ai status --follow (Next)", "agentflow ai status " + string(id) + " --follow", []string{"ai", "status", string(id), "--follow"}},
		{"read the findings", commandIn(t, "Read them all with: agentflow ai status "+string(id)+"\n"), []string{"ai", "status", string(id)}},
		{"ai compare status", "agentflow ai compare status aic_0123456789abcdef", []string{"ai", "compare", "status", "aic_0123456789abcdef"}},
		{"ai discard", "agentflow ai discard aic_0123456789abcdef", []string{"ai", "discard", "aic_0123456789abcdef"}},
		{"ai cancel", "agentflow ai cancel " + string(id), []string{"ai", "cancel", string(id)}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := pasted(t, c.line); !slices.Equal(got, c.want) {
				t.Errorf("%q pastes as %q, want %q", c.line, got, c.want)
			}
		})
	}
	// The harness's command line in the status line is shown, never as a
	// command to paste: no line holding it starts with "agentflow".
	for _, l := range strings.Split(status.String(), "\n") {
		if strings.Contains(l, "rm -rf") && strings.HasPrefix(strings.TrimSpace(l), "agentflow") {
			t.Errorf("the harness's text is printed as a command: %q", l)
		}
	}
}
