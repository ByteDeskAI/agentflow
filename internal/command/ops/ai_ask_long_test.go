package ops

import (
	"bytes"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
)

// longAsk is a request whose every value is far over the old limits (64
// KiB for the command line, 4 KiB for a path, the program and the folder,
// 256 bytes for an env name, 32 paths), each ending in a tail that names
// it.
func longAsk(id string) aisession.AskRecord { return sizedAsk(id, 20000, 20000, 20000) }

// sizedAsk is longAsk's request with its long values made of an 8-byte
// mark repeated line times in the command line, env times in the env value,
// and path times in each long path, the program and the folder.
func sizedAsk(id string, line, env, path int) aisession.AskRecord {
	pad := func(n int) string { return strings.Repeat("<U+0001>", n) }
	a := aisession.AskRecord{ID: id, Kind: aisession.KindTerminal, Reason: "terminal", CanAllow: true, ExpiresAt: time.Now().Add(time.Minute),
		Line: "runit '" + pad(line) + "; LINE-TAIL'", Program: "/bin/" + pad(path) + "PROGRAM-TAIL", Cwd: "sub/" + pad(path) + "CWD-TAIL"}
	for i := range 40 {
		a.Paths = append(a.Paths, "dir/"+strconv.Itoa(i))
	}
	a.Paths = append(a.Paths, "dir/"+pad(path)+"PATH-TAIL")
	a.ResolvedPaths = append(append([]string{}, a.Paths[:40]...), "moved/"+pad(path)+"RESOLVED-TAIL")
	name := "V" + strings.Repeat("N", 400) + "NAME-TAIL"
	a.EnvNames = []string{name}
	a.Env = []aisession.AskEnv{{Name: name, Value: pad(env) + "VALUE-TAIL"}}
	a.Title = "Run " + pad(path) + "TITLE-TAIL"
	a.Options = []acp.PermissionOption{{OptionID: "allow-once", Name: "Allow " + pad(path) + "OPTION-TAIL", Kind: acp.AllowOnce}}
	return a
}

// onLongAsk sends the prompt a long request. Each value is over its old
// limit: 68,000 bytes of command line (64 KiB), 37,600 of env value (36
// KiB), 4,800 of each path, the program and the folder (4 KiB). The prompt
// has 2 s to appear, and under -race on a loaded machine printing all of
// longAsk takes most of that or more. With AGENTFLOW_SOAK=1 the request is
// longAsk and the prompt has a minute; make soak runs only TestSoak, so set
// the variable by hand.
func (h *promptHarness) onLongAsk(id string) {
	a := sizedAsk(id, 8500, 4700, 600)
	if os.Getenv("AGENTFLOW_SOAK") == "1" {
		a, h.showWait = longAsk(id), time.Minute
	}
	h.p.onAsk(a)
}

var longTails = []string{"LINE-TAIL", "PROGRAM-TAIL", "CWD-TAIL", "PATH-TAIL", "RESOLVED-TAIL", "NAME-TAIL", "VALUE-TAIL", "dir/39", "TITLE-TAIL", "OPTION-TAIL"}

// ai status, ai respond and the foreground prompt print a request whole:
// every tail is there, and nothing says it was cut.
func TestPrintAskShowsVeryLongValuesWhole(t *testing.T) {
	var b bytes.Buffer
	printAsk(&b, longAsk("ask_0000000000000001"), 80)
	for _, tail := range longTails {
		if !strings.Contains(unwrapRows(b.String()), tail) {
			t.Errorf("printAsk leaves out %s", tail)
		}
	}
	if b.Len() < 5*20000*8 {
		t.Errorf("printAsk printed %d bytes", b.Len())
	}
	// The MCP tools return the request as JSON: every value is whole.
	raw, err := json.Marshal(longAsk("ask_0000000000000001"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tail := range longTails {
		if !bytes.Contains(raw, []byte(tail)) {
			t.Errorf("the JSON leaves out %s", tail)
		}
	}
}

// The foreground prompt shows the whole request and a yes allows it.
func TestPromptAllowsAVeryLongRequest(t *testing.T) {
	h := startPrompt(t)
	h.onLongAsk("ask_0000000000000002")
	h.waitShown(t, "ask_0000000000000002")
	out := unwrapRows(h.out.String())
	for _, tail := range longTails {
		if !strings.Contains(out, tail) {
			t.Errorf("the prompt leaves out %s", tail)
		}
	}
	h.typeLine("y\n")
	h.wantAnswer(t, "ask_0000000000000002", aisession.Allow)
}

// Before the prompt of a long request, a plain line gives each long value's
// length and says to read all of it; a short request has no such line, and
// nothing is cut.
func TestLongAskNoteBeforeThePrompt(t *testing.T) {
	var b bytes.Buffer
	a := longAsk("ask_0000000000000003")
	printAskToAnswer(&b, a, 80)
	out := unwrapRows(b.String())
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	note := lines[len(lines)-1]
	if !strings.HasPrefix(note, "This request is long: the command has ") || !strings.Contains(note, "path 41 has ") ||
		!strings.Contains(note, "the value of variable 1 has ") || !strings.Contains(note, "the harness's description has ") ||
		!strings.Contains(note, "the name of option 1 has ") || !strings.Contains(note, "Scroll up to its first line (Request ask_0000000000000003)") {
		t.Errorf("note %q", note)
	}
	for _, tail := range longTails {
		if !strings.Contains(out, tail) {
			t.Errorf("%s is left out", tail)
		}
	}
	// Many short lines are long too.
	many := testAsk("ask_0000000000000004", time.Minute)
	for i := range 50 {
		many.Paths = append(many.Paths, "p"+strconv.Itoa(i))
	}
	b.Reset()
	printAskToAnswer(&b, many, 80)
	if !strings.Contains(unwrapRows(b.String()), "This request is long. Scroll up") {
		t.Errorf("50 paths: %q", b.String())
	}
	b.Reset()
	printAskToAnswer(&b, testAsk("ask_0000000000000005", time.Minute), 80)
	if strings.Contains(b.String(), "This request is long") {
		t.Errorf("a short request: %q", b.String())
	}
	// The prompt prints the note right before its question.
	h := startPrompt(t)
	h.onLongAsk("ask_0000000000000006")
	h.waitShown(t, "ask_0000000000000006")
	if got := unwrapRows(h.out.String()); !strings.Contains(got, "before you allow it.\nAllow once? [y/N]") {
		t.Errorf("the note is not right before the prompt: %q", got[max(0, len(got)-300):])
	}
}

// The harness's description and option names are printed whole, each
// hidden character marked: a newline in them never starts a line that
// could pass for agentflow's own, and a zero-width character is shown.
func TestPrintAskMarksTheDescriptionAndOptionNames(t *testing.T) {
	a := testAsk("ask_0000000000000007", time.Minute)
	a.Title = "Read notes\n  command: true\u200b TITLE-TAIL"
	a.Options = []acp.PermissionOption{{OptionID: "allow-once", Name: "Allow\nonce\u200b OPTION-TAIL", Kind: acp.AllowOnce}}
	for name, show := range map[string]func(*bytes.Buffer){
		"printAsk":         func(b *bytes.Buffer) { printAsk(b, a, 80) },
		"printAskToAnswer": func(b *bytes.Buffer) { printAskToAnswer(b, a, 80) },
	} {
		var b bytes.Buffer
		show(&b)
		out := unwrapRows(b.String())
		for _, want := range []string{
			"  the harness says: Read notes<U+000A>  command: true<U+200B> TITLE-TAIL\n",
			"  option (the harness's words): Allow<U+000A>once<U+200B> OPTION-TAIL [allow_once]\n",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: %q is not in %q", name, want, out)
			}
		}
		for _, line := range strings.Split(b.String(), "\n") {
			if strings.HasPrefix(line, "  command: true") || strings.HasPrefix(line, "once") {
				t.Errorf("%s: the harness's words start a line of their own: %q", name, line)
			}
		}
	}
	// ai status's waiting line names a permission request by its
	// description, whole and marked.
	var status bytes.Buffer
	printAIStatus(&status, app.AIStatusList{Sessions: []app.AISessionStatus{{
		Session: aisession.Session{ID: "ais_0123456789abcdef0123456789abcdef", Harness: "h", State: aisession.StateWaiting, CreatedAt: time.Now()},
		Asks:    []app.AIAsk{{ID: a.ID, Kind: aisession.KindPermission, Title: a.Title, Reason: "kind", CanAllow: true}},
	}}}, time.Now(), 80)
	if want := "waiting: " + a.ID + " permission Read notes<U+000A>  command: true<U+200B> TITLE-TAIL (kind)\n"; !strings.Contains(unwrapRows(status.String()), want) {
		t.Errorf("ai status: %q is not in %q", want, status.String())
	}
}
