package ops

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
)

// cells is how many columns a terminal gives r. It is the test's own measure,
// apart from the wrapper's.
func cells(r rune) int {
	switch {
	case unicode.Is(unicode.Mn, r):
		return 0
	case r >= 0x1100 && r <= 0x115f, r >= 0x2e80 && r <= 0xa4cf, r >= 0xac00 && r <= 0xd7a3,
		r >= 0xf900 && r <= 0xfaff, r >= 0xfe30 && r <= 0xfe4f, r >= 0xff00 && r <= 0xff60,
		r >= 0x1f300 && r <= 0x1faff:
		return 2
	}
	return 1
}

// terminalRows is what a terminal width columns wide shows of s: it wraps a
// longer line where the width ends, with no mark.
func terminalRows(s string, width int) []string {
	var rows []string
	for _, line := range strings.Split(strings.TrimSuffix(s, "\n"), "\n") {
		start, used := 0, 0
		for i, r := range line {
			w := cells(r)
			if r == '\t' {
				w = 8 - used%8
			}
			if used+w > width {
				rows = append(rows, line[start:i])
				start, used = i, 0
			}
			used += w
		}
		rows = append(rows, line[start:])
	}
	return rows
}

// wrapRows is text as the wrapper writes it, and whether it added a row.
func wrapRows(text string, columns int) (string, bool) {
	var b strings.Builder
	added := writeWrapped(&b, text, columns)
	return b.String(), added > 0
}

// unwrapRows is s without what the wrapper added: each newline and mark, and
// the legend lines.
func unwrapRows(s string) string {
	for _, mark := range []string{rowMore, rowOld, rowNew} {
		s = strings.ReplaceAll(s, "\n"+mark, "")
	}
	return strings.ReplaceAll(s, rowsLegend+"\n", "")
}

func marked(row string) bool {
	return strings.HasPrefix(row, rowMore) || strings.HasPrefix(row, rowOld) || strings.HasPrefix(row, rowNew)
}

// onScreen is what a person sees of s: a space at the end of a row looks like
// none.
func onScreen(s string) string {
	rows := strings.Split(s, "\n")
	for i := range rows {
		rows[i] = strings.TrimRight(rows[i], " ")
	}
	return strings.Join(rows, "\n")
}

// noHiddenBreakSpace fails where a row that is broken ends in a space and
// holds anything else: the space could not be seen.
func noHiddenBreakSpace(t *testing.T, out string, columns int) {
	t.Helper()
	rows := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	for i := 0; i+1 < len(rows); i++ {
		content := rows[i]
		for _, mark := range []string{rowMore, rowOld, rowNew} {
			content = strings.TrimPrefix(content, mark)
		}
		if marked(rows[i+1]) && strings.HasSuffix(content, " ") && strings.TrimRight(content, " ") != "" {
			t.Fatalf("%d columns: a broken row ends in a space: %q\n%s", columns, rows[i], out)
		}
	}
}

// wantWrapped checks out, what was printed for a screen columns wide, against
// lines, the same text unwrapped: the screen wraps nothing, every row without
// a mark begins one of agentflow's lines, and nothing is gone.
func wantWrapped(t *testing.T, out, lines string, columns int) {
	t.Helper()
	width := max(columns, minWrapColumns) - 1
	rows := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if shown := terminalRows(out, width); !slices.Equal(shown, rows) {
		t.Fatalf("%d columns: the terminal wraps a row itself:\n%s", columns, out)
	}
	noHiddenBreakSpace(t, out, columns)
	if got := unwrapRows(out); got != lines {
		t.Fatalf("%d columns: unwrapped is not what was printed:\n%q\nwant\n%q", columns, got, lines)
	}
	want := strings.Split(strings.TrimSuffix(lines, "\n"), "\n")
	var firsts []string
	for i := 0; i < len(rows); i++ {
		if strings.HasPrefix(rows[i], "  (rows") {
			for i+1 < len(rows) && marked(rows[i+1]) {
				i++
			}
			continue
		}
		if !marked(rows[i]) {
			firsts = append(firsts, rows[i])
		}
	}
	if len(firsts) != len(want) {
		t.Fatalf("%d columns: %d rows have no mark, want one for each of %d lines:\n%s", columns, len(firsts), len(want), out)
	}
	for i := range want {
		if !strings.HasPrefix(want[i], firsts[i]) {
			t.Fatalf("%d columns: row %q does not begin line %q", columns, firsts[i], want[i])
		}
	}
}

var hiddenMarkRe = regexp.MustCompile(`<(U\+[0-9A-F]{4,6}|0x[0-9A-F]{2})>`)

// Taking out each newline and mark the wrapper added gives the text back, no
// row is wider than the screen, no broken row hides a space at its end and, on
// a screen wide enough to allow on, no hidden-character mark is split.
func TestWrapRowsGivesTheTextBack(t *testing.T) {
	pieces := []string{"a", "b", "x", "U", " ", " ", " ", "-", "<", ">", "+", "0", "9", "A", "F", "\t", "\n", "\u2800", "\u754c", "\u00e9", "\u0301", "\U0001f600", "\xff",
		"<U+200B>", "<0xFF>", "<U+10FFFF>", "<U+", "<U+AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA>", "\n  old| ", "\n  new| ", "         ", strings.Repeat("y", 90), strings.Repeat(" ", 90)}
	r := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		var b strings.Builder
		for range r.IntN(200) {
			b.WriteString(pieces[r.IntN(len(pieces))])
		}
		for _, columns := range []int{0, 11, 14, 19, 20, 21, 40, 80, 120} {
			text := b.String()
			if columns < 17 {
				// A tab, which nothing agentflow prints holds, needs a wider row.
				text = strings.ReplaceAll(text, "\t", " ")
			}
			out, added := wrapRows(text, columns)
			if got := unwrapRows(out); got != text {
				t.Fatalf("%d columns: %q became %q", columns, text, got)
			}
			if added != (out != text) || added != wraps(text, columns) {
				t.Fatalf("%d columns: added is %v, wraps says %v for %q", columns, added, wraps(text, columns), text)
			}
			width := max(columns, minWrapColumns) - 1
			rows := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			if shown := terminalRows(out, width); !slices.Equal(shown, rows) {
				t.Fatalf("%d columns: the terminal wraps %q", columns, out)
			}
			noHiddenBreakSpace(t, out, columns)
			if got, want := len(hiddenMarkRe.FindAllString(out, -1)), len(hiddenMarkRe.FindAllString(text, -1)); columns >= minColumns && got != want {
				t.Fatalf("%d columns: a mark was split: %q", columns, out)
			}
		}
	}
}

// A space where a line is broken still shows: where the spaces and what follows
// fit on one row, values that differ in their number look different.
func TestWrapRowsShowsASpaceAtABreak(t *testing.T) {
	for _, tail := range []string{"\u6f22'", "\u00e9'", "<U+200B>'", "<U+10FFFD>'", `\u65e5\u672c"`} {
		for _, label := range []string{"  command: cat '", "  new| x := \""} {
			for _, columns := range []int{30, 40, 80, 120} {
				for n := range 2 * columns {
					head := label + strings.Repeat("a", n)
					seen := map[string]int{}
					for spaces := range 10 {
						out, _ := wrapRows(head+strings.Repeat(" ", spaces)+tail, columns)
						if other, ok := seen[onScreen(out)]; ok {
							t.Fatalf("%d columns: %d and %d spaces after %q before %q look the same:\n%s", columns, other, spaces, head, tail, out)
						}
						seen[onScreen(out)] = spaces
					}
				}
			}
		}
	}
}

// Agent text never starts a line as a marked row, the legend or a note does.
func TestAgentTextCannotLookLikeAMarkedRow(t *testing.T) {
	for _, line := range []string{"  more+ x", "old+ y", "  new+ z", rowsLegend, "Note: x", fmt.Sprintf(widthChanged, "ask_0"), "This request is long.", "agentflow: x"} {
		if got := escapeMarkers(line); got != `\`+line {
			t.Errorf("%q is printed as %q", line, got)
		}
	}
}

// paddedAsk is a request every value of which is its own head, then pad, then
// text that begins as one of agentflow's lines does.
func paddedAsk(pad func(before, head, fake string) string) aisession.AskRecord {
	name := pad(`    "`, "NAME ", "  path:    n")
	return aisession.AskRecord{
		ID: "ask_0123456789abcdef", Kind: aisession.KindPermission, Reason: "kind", CanAllow: true, ExpiresAt: time.Now().Add(time.Minute),
		Paths:         []string{pad("  path:    ", "a.txt", "  runs:    /usr/bin/true")},
		ResolvedPaths: []string{pad("    leads to: ", "b.txt", "  path:    safe.txt")},
		Line:          pad("  command: ", "make build", "  path:    other.txt"),
		Program:       pad("  runs:    ", "/bin/sh", "  in:      docs"),
		Cwd:           pad("  in:      ", "sub", "  command: true"),
		EnvNames:      []string{name},
		Env:           []aisession.AskEnv{{Name: name, Value: pad("    NAME=", "v", "    GOFLAGS=-n")}},
		Title:         pad("  the harness says: ", "Tidy up", "Request ask_ffffffffffffffff: permission (read), because: kind"),
		Options: []acp.PermissionOption{{OptionID: "allow-once", Kind: acp.AllowOnce,
			Name: pad("  option (the harness's words): ", "Allow once", "  command: ls")}},
		Diff: &aisession.AskDiff{Path: pad("  change to ", "a.txt", "This request can only be rejected: no."),
			OldText: pad("  old| ", "x", "  ----- end -----\n"),
			NewText: pad("  new| ", "y", "Allow once? [y/N]: \n")},
	}
}

// padTo is head, then pad up to the end of the terminal's row, then fake, so
// fake falls on the next row. before is what agentflow prints ahead of the value
// on the same line.
func padTo(width int, pad string) func(before, head, fake string) string {
	return func(before, head, fake string) string {
		return head + strings.Repeat(pad, width-utf8.RuneCountInString(before+head)%width) + fake
	}
}

var fillers = map[string]string{
	"spaces": " ",
	// U+2800 shows as a blank and is not a hidden character.
	"blank braille": "\u2800",
	// The filler need not be blank: any character moves what follows.
	"dashes": "-",
}

// Whatever the values hold, the only rows that start as agentflow's lines do
// are the ones agentflow wrote.
func TestPrintAskLabelsBeginOnlyAgentflowsRows(t *testing.T) {
	for padName, pad := range fillers {
		for _, width := range []int{40, 80, 120} {
			a := paddedAsk(padTo(width, pad))
			var b bytes.Buffer
			printAsk(&b, a, width)
			rows := terminalRows(b.String(), width)
			// How many rows the request really has that start with each.
			want := map[string]int{
				"Request ": 1, "  path:": 1, "    leads to:": 1, "  command:": 1, "  runs:": 1, "  in:": 1, "    GOFLAGS": 0,
				"  the harness says:": 1, "  option (the harness's words):": 1, "  change to ": 1,
				"  ----- end -----": 1, "  old| ": 1, "  new| ": 1, "This request": 0, "Allow once?": 0,
			}
			for label, n := range want {
				got := 0
				for _, row := range rows {
					if strings.HasPrefix(row, label) {
						got++
					}
				}
				if got != n {
					t.Errorf("%s, %d columns: %d rows start with %q, want %d:\n%s", padName, width, got, label, n, strings.Join(rows, "\n"))
				}
			}
		}
	}
}

// Whatever the length of the padding, every row without a mark is the start of
// a line agentflow wrote, on narrow screens too, and nothing is cut.
func TestPrintAskAnyPaddingAtAnyWidth(t *testing.T) {
	for _, pad := range fillers {
		for n := range 170 {
			a := paddedAsk(func(_, head, fake string) string { return head + strings.Repeat(pad, n) + fake })
			var lines strings.Builder
			writeAsk(&lines, a)
			for _, columns := range []int{5, 20, 21, 80} {
				var b bytes.Buffer
				printAsk(&b, a, columns)
				wantWrapped(t, b.String(), lines.String(), columns)
			}
		}
	}
}

// A file's tab is four spaces, its literal "<U+0009>" never looks like a mark,
// and no control character but the newline reaches the screen.
func TestPrintAskPrintsNoControlCharacter(t *testing.T) {
	a := testAsk("ask_0123456789abcdef", time.Minute)
	a.Title = "a\tb\rc\x1b[2Kd"
	a.Diff = &aisession.AskDiff{Path: "a\tb", OldText: "\tx<U+0009>y\r\n", NewText: "\x1b[1Az\n"}
	var b bytes.Buffer
	printAsk(&b, a, 80)
	for _, r := range b.String() {
		if r != '\n' && unicode.IsControl(r) {
			t.Fatalf("%U reached the screen: %q", r, b.String())
		}
	}
	if !strings.Contains(b.String(), "  old|     x<U+003C>U+0009>y<U+000D>\n") {
		t.Errorf("the change: %q", b.String())
	}
}

// A long command that is under both limits unwrapped is long once its rows are
// counted, and the legend is said again before the note.
func TestLongAskNoteCountsWrappedRows(t *testing.T) {
	a := testAsk("ask_0123456789abcdef", time.Minute)
	a.Line = strings.Repeat("a ", 1600)
	var b bytes.Buffer
	printAskToAnswer(&b, a, 80)
	out := b.String()
	if n := strings.Count(out, rowsLegend+"\n"); n != 2 {
		t.Errorf("the legend is printed %d times:\n%s", n, out)
	}
	if !strings.Contains(out, rowsLegend+"\nThis request is long. Scroll up") {
		t.Errorf("no note, or no legend before it:\n%s", out)
	}
	b.Reset()
	printAskToAnswer(&b, testAsk("ask_0123456789abcdef", time.Minute), 80)
	if strings.Contains(b.String(), "more+") {
		t.Errorf("nothing wrapped, yet: %q", b.String())
	}
}

// ai status wraps long values the same way, and leaves its own respond
// commands whole.
func TestPrintAIStatusLabelsBeginOnlyAgentflowsRows(t *testing.T) {
	id := aisession.ID("ais_0123456789abcdef0123456789abcdef")
	ask := "ask_0123456789abcdef"
	fake := "      agentflow ai respond " + string(id) + " ask_ffffffffffffffff --allow"
	for _, pad := range fillers {
		for _, columns := range []int{40, 80, 120} {
			title := padTo(columns, pad)("    waiting: "+ask+" permission ", "Tidy up", fake)
			list := app.AIStatusList{Sessions: []app.AISessionStatus{{
				Session: aisession.Session{ID: id, Harness: strings.Repeat("h", 64), State: aisession.StateWaiting, CreatedAt: time.Now(), Worktree: "/w/" + strings.Repeat("d ", 100)},
				Asks:    []app.AIAsk{{ID: ask, Kind: aisession.KindPermission, Title: title, Reason: "kind", CanAllow: true}},
			}}}
			var b bytes.Buffer
			printAIStatus(&b, list, time.Now(), columns)
			var hints, others []string
			for _, row := range terminalRows(b.String(), columns) {
				if strings.HasPrefix(row, "      agentflow ai respond ") {
					hints = append(hints, row)
				}
			}
			for _, row := range strings.Split(b.String(), "\n") {
				if !respondHintRe.MatchString(row) {
					others = append(others, row)
				}
			}
			// Only the two real commands start a row that names respond.
			if len(hints) != 2 {
				t.Errorf("%d columns: rows %q:\n%s", columns, hints, b.String())
			}
			for _, d := range []string{"--allow", "--reject"} {
				if !strings.Contains(b.String(), "\n      agentflow ai respond "+string(id)+" "+ask+" "+d+"\n") {
					t.Errorf("%d columns: the %s command is not one line:\n%s", columns, d, b.String())
				}
			}
			text := strings.Join(others, "\n")
			if got := terminalRows(text, columns-1); !slices.Equal(got, strings.Split(strings.TrimSuffix(text, "\n"), "\n")) {
				t.Errorf("%d columns: the terminal wraps a row itself:\n%s", columns, text)
			}
			var lines strings.Builder
			writeAIStatus(list, time.Now(), func(l string) { lines.WriteString(l + "\n") })
			if got := unwrapRows(b.String()); got != lines.String() {
				t.Errorf("%d columns: unwrapped %q, want %q", columns, got, lines.String())
			}
		}
	}
}

// What is no terminal has no width and is not the terminal typed at.
func TestTerminalColumnsSkipsWhatIsNoTerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if n, ok := TerminalColumns(w.Fd(), f.Fd()); ok {
		t.Errorf("a pipe and a file are %d columns wide", n)
	}
	if (runtime.GOOS == "linux" || runtime.GOOS == "darwin") && SameTerminal(r.Fd(), f.Fd()) {
		t.Error("a pipe and a file are one terminal")
	}
}

// Where the output is no terminal, under 20 columns or not the terminal typed
// at, the foreground prompt shows the request, says what to do and a yes
// rejects. Where the note may not be seen it says so on standard error too.
func TestPromptCannotAllowWithoutAWidth(t *testing.T) {
	for _, sc := range []struct {
		width     int32
		elsewhere bool
	}{{width: 0}, {width: minColumns - 1}, {width: 80, elsewhere: true}} {
		width := sc.width
		h := startPrompt(t)
		h.width.Store(width)
		h.elsewhere.Store(sc.elsewhere)
		h.p.onAsk(testAsk("ask_0000000000000001", time.Minute))
		h.waitShown(t, "ask_0000000000000001")
		out := unwrapRows(h.out.String())
		if strings.Contains(out, "Allow once?") || !strings.Contains(out, noAllow("standard output")) || !strings.Contains(out, "Press Enter to reject it: ") || !strings.Contains(out, "command: make") {
			t.Errorf("%d columns: %q", width, h.out.String())
		}
		if said := strings.Contains(h.errOut.String(), noAllow("standard output")); said != (width == 0 || sc.elsewhere) {
			t.Errorf("%d columns: on standard error %q", width, h.errOut.String())
		}
		h.typeLine("y\n")
		h.wantAnswer(t, "ask_0000000000000001", aisession.Deny)
	}
}

// A width that changed before the yes shows the request again, and only the
// answer to that one counts.
func TestPromptAsksAgainWhenTheWidthChanged(t *testing.T) {
	h := startPrompt(t)
	h.p.onAsk(testAsk("ask_0000000000000001", time.Minute))
	h.waitShown(t, "ask_0000000000000001")
	h.width.Store(60)
	h.typeLine("y\n")
	h.waitShown(t, "ask_0000000000000001")
	h.noAnswer(t, "a yes for a request shown at another width")
	out := h.out.String()
	if strings.Count(out, "Request ask_0000000000000001:") != 2 || !strings.Contains(out, fmt.Sprintf(widthChanged, "ask_0000000000000001")) {
		t.Fatalf("not shown again: %q", out)
	}
	h.typeLine("y\n")
	h.wantAnswer(t, "ask_0000000000000001", aisession.Allow)

	// A no needs no second look.
	h.p.onAsk(testAsk("ask_0000000000000002", time.Minute))
	h.waitShown(t, "ask_0000000000000002")
	h.width.Store(100)
	h.typeLine("n\n")
	h.wantAnswer(t, "ask_0000000000000002", aisession.Deny)
}

// Agent text that arrives while a prompt waits stays held when the request is
// shown again: nothing comes between the notice and the request.
func TestPromptHoldsItemsWhenItAsksAgain(t *testing.T) {
	h := startPrompt(t)
	h.p.onAsk(testAsk("ask_0000000000000001", time.Minute))
	h.waitShown(t, "ask_0000000000000001")
	h.p.onItems([]aisession.Item{{Kind: aisession.ItemMessage, Text: "held-message-text\n"}})
	h.width.Store(60)
	h.typeLine("y\n")
	h.waitShown(t, "ask_0000000000000001")
	out := h.out.String()
	if strings.Contains(out, "held-message-text") {
		t.Fatalf("an item printed before the prompt ended:\n%s", out)
	}
	if want := fmt.Sprintf(widthChanged, "ask_0000000000000001") + "\nRequest ask_0000000000000001:"; !strings.Contains(out, want) {
		t.Fatalf("%q is not in:\n%s", want, out)
	}
	h.typeLine("y\n")
	h.wantAnswer(t, "ask_0000000000000001", aisession.Allow)
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(h.out.String(), "held-message-text") {
		if time.Now().After(deadline) {
			t.Fatalf("the held item never printed:\n%s", h.out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A request that expires while the width is looked at again is said to be gone;
// the next one is shown as itself.
func TestPromptExpiryWhenItWouldAskAgain(t *testing.T) {
	h := startPrompt(t)
	h.p.onAsk(testAsk("ask_0000000000000001", time.Second))
	h.p.onAsk(testAsk("ask_0000000000000002", time.Minute))
	h.waitShown(t, "ask_0000000000000001")
	h.width.Store(60)
	h.slow.Store(int64(1100 * time.Millisecond))
	h.typeLine("y\n")
	h.waitShown(t, "ask_0000000000000002")
	h.noAnswer(t, "a yes for a request that expired")
	out := h.out.String()
	if !strings.Contains(out, "Request ask_0000000000000001 is no longer waiting.") || strings.Contains(out, "width changed") {
		t.Fatalf("%q", out)
	}
	h.typeLine("n\n")
	h.wantAnswer(t, "ask_0000000000000002", aisession.Deny)
}

// A variable's name starts its line, so one that is not an ordinary name is
// quoted and cannot start the line like one of agentflow's labels.
func TestPrintAskQuotesAnOddEnvironmentName(t *testing.T) {
	a := testAsk("ask_0123456789abcdef", time.Minute)
	for _, name := range []string{"leads to: x  ", "leads to: x" + strings.Repeat(" ", 63), "path", "PATH", "A_1"} {
		a.Env = []aisession.AskEnv{{Name: name, Value: "1"}}
		for _, columns := range []int{30, 80, 120} {
			var b bytes.Buffer
			printAsk(&b, a, columns)
			if strings.Contains(b.String(), "\n    leads to:") {
				t.Errorf("%q at %d columns:\n%s", name, columns, b.String())
			}
		}
		var b bytes.Buffer
		printAsk(&b, a, 200)
		want := "\n    " + name + "=1\n"
		if !plainEnvName.MatchString(name) {
			want = "\n    \"" + name + "\"=1\n"
		}
		if !strings.Contains(b.String(), want) {
			t.Errorf("%q is not in %q", want, b.String())
		}
	}
}

// ai status writes line by line: it holds no second copy of the whole listing,
// which can run to many long requests.
func TestPrintAIStatusDoesNotCopyTheListing(t *testing.T) {
	var list app.AIStatusList
	for range 4 {
		s := app.AISessionStatus{Session: aisession.Session{ID: "ais_0123456789abcdef0123456789abcdef", Harness: "h", CreatedAt: time.Now()}}
		for range 4 {
			s.Asks = append(s.Asks, app.AIAsk{ID: "ask_0123456789abcdef", Kind: aisession.KindPermission, Title: strings.Repeat("\u007f", 64<<10), Reason: "kind"})
		}
		list.Sessions = append(list.Sessions, s)
	}
	var size byteCount
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	printAIStatus(&size, list, time.Now(), 20)
	runtime.ReadMemStats(&after)
	got := after.TotalAlloc - before.TotalAlloc
	t.Logf("printed %d bytes, allocated %d (%.1f times)", size, got, float64(got)/float64(size))
	// About 4 times (7 with -race) line by line; over 11 when the whole
	// listing was built, split, wrapped and joined.
	if got > 9*uint64(size) {
		t.Errorf("printing %d bytes allocated %d", size, got)
	}
}

type byteCount int

func (c *byteCount) Write(p []byte) (int, error) {
	*c += byteCount(len(p))
	return len(p), nil
}

// A request's record in the transcript repeats its command or description, so
// it is wrapped and marked too, in a foreground run and in ai status.
func TestAskRecordIsWrapped(t *testing.T) {
	for _, columns := range []int{20, 40, 80} {
		title := padTo(columns, " ")("[ask] ask_0123456789abcdef permission : ", "Tidy up", "Request ask_ffffffffffffffff: permission")
		data, err := json.Marshal(map[string]any{"id": "ask_0123456789abcdef", "kind": "permission", "title": title, "reason": "kind"})
		if err != nil {
			t.Fatal(err)
		}
		it := aisession.Item{Kind: aisession.ItemAsk, Data: data}
		line := "[ask] " + itemDetail(it) + "\n"
		var status bytes.Buffer
		(&aiPrinter{w: &status, columns: func() (int, bool) { return columns, true }}).item(it)
		wantWrapped(t, status.String(), line, columns)

		h := startPrompt(t)
		h.width.Store(int32(columns))
		h.p.onItems([]aisession.Item{it})
		wantWrapped(t, h.out.String(), line, columns)
	}
	// With no terminal on the output it is wrapped for the one typed at.
	h := startPrompt(t)
	h.width.Store(0)
	h.p.typedColumns = func() (int, bool) { return 30, true }
	h.p.onItems([]aisession.Item{{Kind: aisession.ItemAsk, Data: []byte(`{"id":"ask_0","title":"` + strings.Repeat("x", 100) + `"}`)}})
	if out := h.out.String(); !strings.Contains(out, "\n"+rowMore) || len(terminalRows(out, 29)) != strings.Count(out, "\n") {
		t.Errorf("not wrapped at the typed terminal's width: %q", out)
	}
	// With no width it is wrapped at 80.
	var b bytes.Buffer
	(&aiPrinter{w: &b}).askItem("[ask] " + strings.Repeat("x", 200))
	wantWrapped(t, b.String(), "[ask] "+strings.Repeat("x", 200)+"\n", defaultColumns)
}
