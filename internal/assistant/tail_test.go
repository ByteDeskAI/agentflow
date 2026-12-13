package assistant_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/assistant"
)

// transcript numbers items from 1, as the store does.
type transcript []aisession.Item

func (tr transcript) load(since int64, max int) ([]aisession.Item, error) {
	var out []aisession.Item
	for _, it := range tr {
		if it.Seq > since && len(out) < max {
			out = append(out, it)
		}
	}
	return out, nil
}

func numbered(items ...aisession.Item) transcript {
	for i := range items {
		items[i].Seq = int64(i + 1)
	}
	return items
}

func prompt(s string, turn int) aisession.Item {
	return aisession.Item{Kind: aisession.ItemPrompt, Text: s, Turn: turn, Requester: "console"}
}

// apply is what a page does with the frames: messages by ID, appended text.
type page struct {
	text   map[string]string
	order  []string
	open   map[string]bool
	cursor int64
}

func newPage() *page { return &page{text: map[string]string{}, open: map[string]bool{}} }

func (p *page) apply(t *testing.T, fs []assistant.Frame) {
	t.Helper()
	for _, f := range fs {
		e := f.Event
		switch e.Type {
		case assistant.TextStart, assistant.ReasoningStart:
			if p.open[e.MessageID] {
				t.Fatalf("message %s opened twice", e.MessageID)
			}
			p.open[e.MessageID] = true
			if _, ok := p.text[e.MessageID]; !ok {
				p.order = append(p.order, e.MessageID)
			}
		case assistant.TextContent, assistant.ReasoningContent:
			if !p.open[e.MessageID] {
				t.Fatalf("content for %s which is not open", e.MessageID)
			}
			p.text[e.MessageID] += e.Delta
		case assistant.TextEnd, assistant.ReasoningEnd:
			if !p.open[e.MessageID] {
				t.Fatalf("end of %s which is not open", e.MessageID)
			}
			delete(p.open, e.MessageID)
		case assistant.Custom:
			if e.Name == assistant.CustomCursor {
				p.cursor = e.Value.(map[string]int64)["seq"]
			}
		}
	}
}

func (p *page) flat() string {
	var b strings.Builder
	for _, id := range p.order {
		b.WriteString(p.text[id] + "|")
	}
	return b.String()
}

func chunks(n int) []aisession.Item {
	var out []aisession.Item
	for i := 0; i < n; i++ {
		out = append(out, aisession.Item{Kind: aisession.ItemMessage, Text: fmt.Sprintf("c%d ", i)})
	}
	return out
}

// A page that lost the stream in the middle of a message attaches with the
// cursor it saw: the frames it gets continue that message, with the ID it has,
// and nothing is repeated or missing.
func TestTailContinuesAMessageAfterTheCursor(t *testing.T) {
	items := append([]aisession.Item{prompt("hello", 1)}, chunks(6)...)
	items = append(items, aisession.Item{Kind: aisession.ItemTool, ToolCall: "t", Data: json.RawMessage(`{"id":"t","title":"Read","kind":"read","status":"completed"}`)})
	items = append(items, chunks(2)...)
	tr := numbered(items...)

	// The reference: one stream, start to end.
	whole := newPage()
	tl := assistant.NewTail("s1", false, tr.load)
	fs, err := tl.Drain()
	if err != nil {
		t.Fatal(err)
	}
	fs = append(fs, tl.Finish()...)
	whole.apply(t, fs)

	// Every possible cut: the first stream stops after item k, the second
	// attaches with the cursor the first reported.
	for cut := 1; cut <= len(tr); cut++ {
		first := newPage()
		t1 := assistant.NewTail("s1", false, tr[:cut].load)
		fs1, _ := t1.Drain()
		first.apply(t, fs1) // the stream dies here: no END for an open message
		first.open = map[string]bool{}
		if first.cursor == 0 && cut > 1 && len(fs1) > 0 {
			t.Fatalf("cut %d: no cursor", cut)
		}

		t2 := assistant.NewTail("s1", false, tr.load)
		start, err := t2.Start(first.cursor)
		if err != nil {
			t.Fatal(err)
		}
		rest, _ := t2.Drain()
		rest = append(append(start, rest...), t2.Finish()...)
		first.apply(t, rest)
		if first.flat() != whole.flat() {
			t.Fatalf("cut %d:\n got %q\nwant %q", cut, first.flat(), whole.flat())
		}
	}
	if !strings.Contains(whole.flat(), "c0 c1 c2 c3 c4 c5 |") || !strings.Contains(whole.flat(), "c0 c1 |") {
		t.Errorf("reference %q", whole.flat())
	}
}

// A page with nothing gets the newest turns, from a prompt, with the person's
// own messages; the translator is the live one, so the stream goes on from it.
func TestTailHistoryIsBoundedAndStartsAtATurn(t *testing.T) {
	var items []aisession.Item
	for turn := 1; turn <= 3; turn++ {
		items = append(items, prompt(fmt.Sprintf("question %d", turn), turn))
		items = append(items, chunks(3)...)
	}
	tr := numbered(items...)
	tl := assistant.NewTail("s1", true, tr.load)
	fs, err := tl.StartHistory()
	if err != nil {
		t.Fatal(err)
	}
	var users []string
	for _, f := range fs {
		if f.Event.Type == assistant.TextContent && strings.HasPrefix(f.Event.Delta, "question") {
			users = append(users, f.Event.Delta)
		}
	}
	if strings.Join(users, ",") != "question 1,question 2,question 3" {
		t.Errorf("user messages %v", users)
	}
	if tl.Cursor() != int64(len(tr)) {
		t.Errorf("cursor %d", tl.Cursor())
	}

	// Bounded: past HistoryItems the oldest turns are left out, and the
	// window starts at a prompt.
	var big []aisession.Item
	for turn := 1; turn <= 400; turn++ {
		big = append(big, prompt(fmt.Sprintf("question %d", turn), turn))
		big = append(big, chunks(8)...)
	}
	bt := numbered(big...)
	tl = assistant.NewTail("s1", true, bt.load)
	fs, err = tl.StartHistory()
	if err != nil {
		t.Fatal(err)
	}
	var first, count string
	n := 0
	for _, f := range fs {
		if f.Event.Type == assistant.TextContent && strings.HasPrefix(f.Event.Delta, "question") {
			if first == "" {
				first = f.Event.Delta
			}
			n++
		}
	}
	count = fmt.Sprint(n)
	if n >= 400 || n < 100 || first == "question 1" {
		t.Errorf("history held %s turns from %q", count, first)
	}
}

func TestTailShowsTurnsContextAndToolProgress(t *testing.T) {
	note := aisession.Item{Kind: aisession.ItemInfo, Text: "Note: the checkout is now on branch x (was main).", Data: json.RawMessage(`{"chat":"checkout","branch":"x","head":"abc1234"}`)}
	progress := func(status string) aisession.Item {
		b, _ := json.Marshal(map[string]any{"id": "t", "title": "Run tests", "kind": "execute", "status": status})
		return aisession.Item{Kind: aisession.ItemTool, ToolCall: "t", Data: b}
	}
	tr := numbered(prompt("go", 2), note, progress("pending"), progress("in_progress"), progress("completed"))
	fs, _ := assistant.NewTail("s1", false, tr.load).Drain()
	var names []string
	for _, f := range fs {
		if f.Event.Type == assistant.Custom && f.Event.Name != assistant.CustomCursor {
			names = append(names, f.Event.Name)
		}
		if f.Event.Type == assistant.TextStart && f.Event.Role == "user" {
			t.Error("the person's message was sent to the page that has it")
		}
	}
	if got := strings.Join(names, " "); got != "agentflow.turn agentflow.context agentflow.tool" {
		t.Errorf("custom events %s", got)
	}
}
