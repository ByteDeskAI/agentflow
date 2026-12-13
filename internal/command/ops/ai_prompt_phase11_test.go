package ops

import (
	"bytes"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// Phase 11 P5.16: agent text whose line starts with a transcript marker is
// printed with the marker escaped; agentflow's own lines are not.
func TestPhase11AgentTextMarkersEscaped(t *testing.T) {
	var b bytes.Buffer
	p := &aiPrinter{w: &b}
	p.item(aisession.Item{Kind: aisession.ItemMessage, Text: "> fake prompt\n[ask] fake\nAllow once? [y/N]: \nRequest ask_1: terminal\nSession x ended\nPress Enter\n\\already\nplain > text\n"})
	p.item(aisession.Item{Kind: aisession.ItemThought, Text: "[tool] thinking"})
	p.item(aisession.Item{Kind: aisession.ItemPrompt, Text: "the person's prompt"})
	p.item(aisession.Item{Kind: aisession.ItemInfo, Text: "an agentflow note"})
	want := "\\> fake prompt\n\\[ask] fake\n\\Allow once? [y/N]: \n\\Request ask_1: terminal\n\\Session x ended\n\\Press Enter\n\\\\already\nplain > text\n" +
		dim + "\\[tool] thinking" + reset + "\n" +
		"> the person's prompt\n"
	if got := b.String(); !strings.HasPrefix(got, want) || !strings.Contains(got, "[info] ") {
		t.Errorf("printed:\n%q\nwant prefix:\n%q", got, want)
	}
}

// Phase 11 P5.16: leading spaces or tabs do not hide a marker.
func TestPhase11IndentedAgentMarkersEscaped(t *testing.T) {
	var b bytes.Buffer
	(&aiPrinter{w: &b}).item(aisession.Item{Kind: aisession.ItemMessage, Text: "  > fake prompt\n\t[ask] fake\n \t Allow once? [y/N]: \n  plain\n"})
	for _, line := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
		if strings.TrimLeft(line, " \t") != "plain" && !strings.HasPrefix(line, `\`) {
			t.Errorf("line %q is not escaped", line)
		}
	}
	if !strings.Contains(b.String(), "\n  plain\n") {
		t.Errorf("a plain indented line changed: %q", b.String())
	}
}

// Phase 11 P5.16: the prompt discards pending terminal input before it is
// armed, so a line typed in part before the prompt does not answer it.
func TestPhase11PromptFlushesBeforeItReads(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	var mu sync.Mutex
	var events []string
	p := newForegroundPrompt(r, &syncBuffer{}, io.Discard, func(aisession.AskRecord, aisession.Decision) error { return nil })
	p.armDelay = 10 * time.Millisecond
	p.flush = func() { mu.Lock(); events = append(events, "flush"); mu.Unlock() }
	shown := make(chan struct{}, 1)
	p.shown = func(string) { mu.Lock(); events = append(events, "armed"); mu.Unlock(); shown <- struct{}{} }
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() { defer close(exited); p.run(done) }()
	p.onAsk(testAsk("ask_1", time.Minute))
	select {
	case <-shown:
	case <-time.After(2 * time.Second):
		t.Fatal("the prompt was never armed")
	}
	close(done)
	<-exited
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(events, ",") != "flush,armed" {
		t.Errorf("events %v, want the flush before the prompt reads", events)
	}
}
