package ops_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/command/commandtest"
	"github.com/Helms-AI/agentflow/internal/command/ops"
)

// ai respond --allow prints the request and its question to standard error. It
// is allowed only by that stream's own width, on the terminal typed at.
// Otherwise the request is shown, wrapped for the terminal typed at where
// standard error says none, nothing is allowed and it says what to do; a width
// that changed before the yes shows it again.
func TestAIRespondAllowNeedsTheScreensWidth(t *testing.T) {
	type size struct {
		columns int
		known   bool
	}
	for name, sc := range map[string]struct {
		// sizes is what the screen says each time it is asked.
		sizes []size
		// typed is the width of the terminal typed at, or 0.
		typed int
		// elsewhere is standard error on another terminal than that.
		elsewhere bool
		answers   int // lines typed
		shown     int // times the request is printed
		allowed   bool
	}{
		"no width":                               {sizes: []size{{0, false}}, answers: 1, shown: 1},
		"narrower than the floor":                {sizes: []size{{19, true}}, answers: 1, shown: 1},
		"redirected, typed at a narrow terminal": {sizes: []size{{0, false}}, typed: 40, answers: 1, shown: 1},
		"another terminal than typed at":         {sizes: []size{{80, true}}, elsewhere: true, answers: 1, shown: 1},
		"the same width":                         {sizes: []size{{80, true}, {80, true}}, answers: 1, shown: 1, allowed: true},
		"changed, then asked again": {
			sizes: []size{{80, true}, {60, true}, {60, true}, {60, true}}, answers: 2, shown: 2, allowed: true,
		},
		"changed to unknown": {sizes: []size{{80, true}, {0, false}, {0, false}}, answers: 1, shown: 2},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			m := resetFake(t)
			ops.StdinIsTerminal = func() bool { return true }
			t.Cleanup(func() { ops.StdinIsTerminal = func() bool { return false } })
			in, typed, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			previous := os.Stdin
			os.Stdin = in
			t.Cleanup(func() { os.Stdin = previous; _ = in.Close(); _ = typed.Close() })
			stderr := stderrText(t)
			typeYes := func() {
				if _, err := typed.WriteString("y\n"); err != nil {
					t.Fatal(err)
				}
			}
			typeYes()
			sent, calls := 1, 0
			real := ops.TerminalColumns
			t.Cleanup(func() { ops.TerminalColumns = real })
			// onStdout is whether standard output is a terminal, asked only to
			// say a refusal somewhere it is seen.
			onStdout := 0
			ops.TerminalColumns = func(fds ...uintptr) (int, bool) {
				if slices.Equal(fds, []uintptr{os.Stdout.Fd()}) {
					onStdout++
					return 80, true
				}
				if slices.Equal(fds, []uintptr{os.Stdin.Fd()}) {
					return sc.typed, sc.typed > 0
				}
				if want := []uintptr{os.Stderr.Fd()}; !slices.Equal(fds, want) {
					t.Errorf("asked the width of %v, want standard error %v", fds, want)
				}
				if calls >= len(sc.sizes) {
					t.Fatalf("the width was asked %d times", calls+1)
				}
				s := sc.sizes[calls]
				calls++
				// The next line is typed only once the first was read.
				if calls == 2 && sent < sc.answers {
					typeYes()
					sent++
				}
				return s.columns, s.known
			}
			realSame := ops.SameTerminal
			t.Cleanup(func() { ops.SameTerminal = realSame })
			ops.SameTerminal = func(input, report uintptr) bool {
				if input != os.Stdin.Fd() || report != os.Stderr.Fd() {
					t.Errorf("compared %d and %d, want standard input and standard error", input, report)
				}
				return !sc.elsewhere
			}
			env := &commandtest.Env{App: f.app, Answer: true}
			_, inv := recording()
			stdout := captureStdout(t, func() {
				err = dispatch(t, env, inv, "ai", "respond", string(testSession), testAsk, "--allow")
			})
			allowed := slices.ContainsFunc(m.answers, func(a aisession.AnswerRequest) bool { return a.Decision == aisession.Allow })
			if allowed != sc.allowed || (err == nil) != sc.allowed {
				t.Fatalf("allowed %v, err %v", allowed, err)
			}
			if !sc.allowed && !strings.Contains(err.Error(), "run agentflow without redirecting or piping standard input or standard error") {
				t.Errorf("err %v", err)
			}
			// The question never leaves the request's stream.
			if strings.Contains(stdout, "Allow once?") {
				t.Errorf("the question is on standard output: %q", stdout)
			}
			if got := strings.Contains(stderr(), "Allow once? [y/N]: "); got != (sc.shown == 2 || sc.allowed) {
				t.Errorf("asked %v on standard error:\n%s", got, stderr())
			}
			// Where standard error may not be seen the refusal is also said on
			// standard output's terminal.
			elsewhere := !sc.allowed && (sc.elsewhere || !sc.sizes[len(sc.sizes)-1].known)
			if got := strings.Contains(stdout, "standard input or standard error"); got != elsewhere || (onStdout > 0) != elsewhere {
				t.Errorf("said on standard output %v (asked %d times): %q", got, onStdout, stdout)
			}
			// Only the first row of a request starts with "Request ", however
			// narrow the screen.
			if got := strings.Count("\n"+stderr(), "\nRequest "); got != sc.shown {
				t.Errorf("the request was shown %d times, want %d:\n%s", got, sc.shown, stderr())
			}
			if sc.typed > 0 && !strings.Contains(stderr(), "\n  more+ ") {
				t.Errorf("not wrapped for the terminal typed at:\n%s", stderr())
			}
			if calls != len(sc.sizes) {
				t.Errorf("the width was asked %d times, want %d", calls, len(sc.sizes))
			}
		})
	}
}

// Every question is asked only after the request is on screen and what was
// typed until then is dropped: ArmAnswer runs after each print.
func TestAIRespondDropsInputTypedWhileItPrinted(t *testing.T) {
	f := newFixture(t)
	resetFake(t)
	ops.StdinIsTerminal = func() bool { return true }
	t.Cleanup(func() { ops.StdinIsTerminal = func() bool { return false } })
	stdinText(t, "")
	stderr := stderrText(t)
	realColumns, realArm := ops.TerminalColumns, ops.ArmAnswer
	t.Cleanup(func() { ops.TerminalColumns, ops.ArmAnswer = realColumns, realArm })
	ops.TerminalColumns = func(...uintptr) (int, bool) { return 80, true }
	realSame := ops.SameTerminal
	t.Cleanup(func() { ops.SameTerminal = realSame })
	ops.SameTerminal = func(uintptr, uintptr) bool { return true }
	var armed []int
	ops.ArmAnswer = func(input uintptr) {
		if input != os.Stdin.Fd() {
			t.Errorf("armed on %d, want standard input", input)
		}
		armed = append(armed, strings.Count("\n"+stderr(), "\nRequest "))
	}
	env := &commandtest.Env{App: f.app, Answer: true}
	_, inv := recording()
	err := dispatch(t, env, inv, "ai", "respond", string(testSession), testAsk, "--allow")
	if err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("err %v", err)
	}
	if !slices.Equal(armed, []int{1}) {
		t.Errorf("requests on screen at each arming %v, want [1]", armed)
	}
}
