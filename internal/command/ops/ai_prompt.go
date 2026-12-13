package ops

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// The terminal side of a foreground session. Agent text is printed with its
// own line breaks, so it can look like a prompt. Two rules keep a person's
// answer on the request they saw:
//
//   - A prompt is armed promptArmDelay after it is printed, and only a line
//     read after that answers it. Input entered earlier, still on its way
//     to the reader as the prompt prints, or meant for an earlier prompt,
//     is dropped. The reader cannot tell when a line was typed, only when
//     it read it, so the delay covers the time between the two.
//   - While a prompt waits, transcript items are held and printed when it
//     ends, so nothing appears below the real prompt.
//
// A request and its prompt print to the same stream, and the request is wrapped
// for the width of that stream's terminal (ai_wrap.go). It cannot be allowed
// where the stream is no terminal or too narrow, and when the width changed
// before a yes it is shown again and asked again, with the items still held.
//
// A prompt ends when it is answered, when its request is resolved another
// way (an answer item, its expiry), or when the session ends.

// promptArmDelay is how long a printed prompt ignores input. Nobody reads
// a request and answers it faster.
const promptArmDelay = 250 * time.Millisecond

// maxAnswerLine bounds what one input line keeps.
const maxAnswerLine = 4096

type lineResult struct {
	text string
	eof  bool
}

// lineSource reads its input all the time and hands a line only to the
// prompt that was on screen when the line's first byte was read. It never
// queues lines.
type lineSource struct {
	mu     sync.Mutex
	epoch  uint64
	want   uint64
	waiter chan lineResult
	eof    bool
}

func newLineSource(r io.Reader) *lineSource {
	l := &lineSource{}
	go l.read(r)
	return l
}

func (l *lineSource) read(r io.Reader) {
	buf := make([]byte, 4096)
	var line []byte
	var first uint64
	started := false
	for {
		n, err := r.Read(buf)
		l.mu.Lock()
		stamp := l.epoch
		l.mu.Unlock()
		for _, b := range buf[:n] {
			if !started {
				first, started = stamp, true
			}
			if b == '\n' {
				l.deliver(string(line), first)
				line, started = line[:0], false
				continue
			}
			if len(line) < maxAnswerLine {
				line = append(line, b)
			}
		}
		if err != nil {
			// A line without its newline at the end of input is not an answer.
			l.mu.Lock()
			l.eof = true
			if l.waiter != nil {
				l.waiter <- lineResult{eof: true}
				l.waiter = nil
			}
			l.mu.Unlock()
			return
		}
	}
}

func (l *lineSource) deliver(text string, stamp uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.waiter != nil && stamp == l.want {
		l.waiter <- lineResult{text: strings.TrimSpace(text)}
		l.waiter = nil
	}
}

// next starts a prompt: only a line begun from now on answers it. stop
// withdraws the prompt.
func (l *lineSource) next() (lines <-chan lineResult, stop func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.epoch++
	ch := make(chan lineResult, 1)
	if l.eof {
		ch <- lineResult{eof: true}
		return ch, func() {}
	}
	l.want, l.waiter = l.epoch, ch
	return ch, func() {
		l.mu.Lock()
		if l.waiter == ch {
			l.waiter = nil
		}
		l.mu.Unlock()
	}
}

// foregroundPrompt prints a foreground session's items and prompts for its
// requests one at a time.
type foregroundPrompt struct {
	lines   *lineSource
	out     io.Writer
	errOut  io.Writer
	respond func(aisession.AskRecord, aisession.Decision) error
	printer *aiPrinter
	// shown, for tests, is called once a prompt is armed.
	shown func(id string)
	// printed, for tests, is called once a prompt is on screen.
	printed  func(id string)
	armDelay time.Duration
	// flush discards input typed but not yet read, just before a prompt
	// is armed (phase 11 P5.16): the terminal holds a partly typed line
	// until its newline, so without it a line begun before the prompt
	// would be read after it and answer it.
	flush func()
	// columns is the width of the terminal the requests print to,
	// typedColumns that of the one answers are typed at, and same whether
	// they are one terminal.
	columns      func() (int, bool)
	typedColumns func() (int, bool)
	same         func() bool

	mu       sync.Mutex
	queue    []aisession.AskRecord
	resolved map[string]bool
	active   string
	asked    int           // the width the active request may be allowed at, or 0
	gone     chan struct{} // closed when the active request is resolved
	held     []aisession.Item
	wake     chan struct{}
}

func newForegroundPrompt(in io.Reader, out, errOut io.Writer, respond func(aisession.AskRecord, aisession.Decision) error) *foregroundPrompt {
	// The descriptors are taken before the reader starts.
	var screen, keys []uintptr
	if f, ok := out.(*os.File); ok {
		screen = append(screen, f.Fd())
	}
	flush := func() {}
	if f, ok := in.(*os.File); ok {
		fd := f.Fd()
		keys = append(keys, fd)
		flush = func() { flushInput(fd) }
	}
	p := &foregroundPrompt{
		lines: newLineSource(in), out: out, errOut: errOut, respond: respond,
		resolved: map[string]bool{}, wake: make(chan struct{}, 1), armDelay: promptArmDelay,
		flush: flush, columns: func() (int, bool) { return TerminalColumns(screen...) },
		typedColumns: func() (int, bool) { return TerminalColumns(keys...) },
		same: func() bool {
			return len(screen) == 1 && len(keys) == 1 && SameTerminal(keys[0], screen[0])
		},
	}
	p.printer = &aiPrinter{w: out, columns: func() (int, bool) { return either(p.columns, p.typedColumns) }}
	return p
}

// onItems is HostOptions.OnItems. It never waits for input.
func (p *foregroundPrompt) onItems(items []aisession.Item) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, it := range items {
		if id := answeredAsk(it); id != "" {
			p.resolved[id] = true
			if id == p.active && p.gone != nil {
				close(p.gone)
				p.gone = nil
			}
		}
		if p.active != "" {
			p.held = append(p.held, it)
			continue
		}
		p.printer.item(it)
	}
}

// onAsk is HostOptions.OnAsk.
func (p *foregroundPrompt) onAsk(r aisession.AskRecord) {
	p.mu.Lock()
	if !p.resolved[r.ID] && len(p.queue) < aisession.MaxAsksWaiting {
		p.queue = append(p.queue, r)
	}
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// run prompts until done is closed, then prints what is held.
func (p *foregroundPrompt) run(done <-chan struct{}) {
	defer p.finish()
	for {
		ask, gone, ok := p.show(done)
		if !ok {
			return
		}
		p.wait(ask, gone, done)
	}
}

// show takes the next unresolved request and prints it with its prompt.
func (p *foregroundPrompt) show(done <-chan struct{}) (aisession.AskRecord, <-chan struct{}, bool) {
	for {
		select {
		case <-done:
			return aisession.AskRecord{}, nil, false
		default:
		}
		p.mu.Lock()
		for len(p.queue) > 0 {
			ask := p.queue[0]
			p.queue = p.queue[1:]
			if p.resolved[ask.ID] || !time.Now().Before(ask.ExpiresAt) {
				continue
			}
			p.active, p.gone = ask.ID, make(chan struct{})
			gone := p.gone
			p.present(ask)
			p.mu.Unlock()
			if p.printed != nil {
				p.printed(ask.ID)
			}
			return ask, gone, true
		}
		p.mu.Unlock()
		select {
		case <-p.wake:
		case <-done:
			return aisession.AskRecord{}, nil, false
		}
	}
}

// present prints the request and its prompt for the screen as it is now. The
// caller holds p.mu.
func (p *foregroundPrompt) present(ask aisession.AskRecord) {
	width, allow := lookAt(p.columns, p.typedColumns, p.same)
	p.asked = 0
	if ask.CanAllow {
		p.asked = allow
	}
	printAskToAnswer(p.out, ask, width)
	switch {
	case p.asked > 0:
		fmt.Fprintf(p.out, "Allow once? [y/N] (denied at %s): ", ask.ExpiresAt.Local().Format("15:04:05"))
	case ask.CanAllow:
		why := fmt.Sprintf("%s. Or allow it in the console, or with agentflow ai respond %s %s --allow in another terminal, or reject it here.", noAllow("standard output"), ask.Session, ask.ID)
		printRows(p.out, "Note: "+why, width)
		// With standard output elsewhere the note may not be seen.
		if _, ok := p.columns(); !ok || !p.same() {
			fmt.Fprintln(p.errOut, "agentflow: "+why+" Press Enter to reject it.")
		}
		fmt.Fprint(p.out, "Press Enter to reject it: ")
	default:
		fmt.Fprint(p.out, "Press Enter to reject it: ")
	}
}

// read arms the prompt after armDelay and waits for what ends it: its line
// (got), the request being resolved, its expiry or the end of the session
// (ended). It holds no lock while it waits.
func (p *foregroundPrompt) read(id string, gone, done <-chan struct{}, expiry <-chan time.Time) (line lineResult, got, ended bool) {
	arm := time.NewTimer(p.armDelay)
	defer arm.Stop()
	var lines <-chan lineResult // nil, so never ready, until armed
	stop := func() {}
	defer func() { stop() }()
	for {
		select {
		case <-arm.C:
			p.flush()
			lines, stop = p.lines.next()
			if p.shown != nil {
				p.shown(id)
			}
		case line = <-lines:
			return line, true, false
		case <-gone:
			return line, false, false
		case <-expiry:
			return line, false, false
		case <-done:
			return line, false, true
		}
	}
}

// wait ends the active prompt, and answers only when its line did. A yes read
// after the screen's width changed answers nothing: the same request is printed
// again, still the active one, so nothing comes between, and asked again.
func (p *foregroundPrompt) wait(ask aisession.AskRecord, gone <-chan struct{}, done <-chan struct{}) {
	expiry := time.NewTimer(time.Until(ask.ExpiresAt))
	defer expiry.Stop()
	var line lineResult
	var answer, yes, ended bool
	for {
		var got bool
		line, got, ended = p.read(ask.ID, gone, done, expiry.C)
		p.mu.Lock()
		answer = got && !p.resolved[ask.ID]
		yes = answer && p.asked > 0 && !line.eof && strings.HasPrefix(strings.ToLower(line.text), "y")
		if !yes {
			break
		}
		if _, now := lookAt(p.columns, p.typedColumns, p.same); now == p.asked {
			break
		}
		if !time.Now().Before(ask.ExpiresAt) {
			answer, yes = false, false
			break
		}
		// The rows were marked for another width.
		fmt.Fprintf(p.out, widthChanged+"\n", ask.ID)
		p.present(ask)
		p.mu.Unlock()
		if p.printed != nil {
			p.printed(ask.ID)
		}
	}
	p.resolved[ask.ID] = true
	if !answer && !ended {
		fmt.Fprintf(p.out, "\nRequest %s is no longer waiting.\n", ask.ID)
	}
	if ended {
		fmt.Fprintln(p.out)
	}
	p.active, p.gone = "", nil
	p.flushLocked()
	p.mu.Unlock()
	if !answer {
		return
	}
	d := aisession.Deny
	if yes {
		d = aisession.Allow
	}
	if err := p.respond(ask, d); err != nil {
		fmt.Fprintf(p.errOut, "agentflow: %v\n", err)
	}
}

func (p *foregroundPrompt) finish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.active = ""
	p.flushLocked()
}

func (p *foregroundPrompt) flushLocked() {
	for _, it := range p.held {
		p.printer.item(it)
	}
	p.held = nil
}

// answeredAsk is the request an answer item resolves, or "".
func answeredAsk(it aisession.Item) string {
	if it.Kind != aisession.ItemAnswer {
		return ""
	}
	var v struct {
		Ask string `json:"ask"`
	}
	if json.Unmarshal(it.Data, &v) != nil {
		return ""
	}
	return v.Ask
}
