package assistant

import (
	"github.com/Helms-AI/agentflow/internal/aisession"
)

// Limits of what one stream reads and holds.
const (
	// batchItems is how many items one read takes from the transcript.
	batchItems = 200
	// RewindItems is how far back a stream that attaches in the middle of a
	// message looks for the message's first item.
	RewindItems = 2000
	// HistoryItems and HistoryBytes bound what a page that attaches with
	// nothing gets: the newest turns of the transcript, from a prompt.
	HistoryItems = 1500
	HistoryBytes = 2 << 20
)

// Loader reads the transcript items with Seq > since, at most max.
type Loader func(since int64, max int) ([]aisession.Item, error)

// Frame is one event with the sequence number of the transcript item it
// belongs to (the SSE id).
type Frame struct {
	ID    int64
	Event Event
}

// Tail follows one session's transcript for one stream: it reads the items
// the stream has not sent, translates them and tags each frame with its
// item's sequence number. The host never waits for a Tail: it only wakes it,
// and the Tail reads the store at its own pace, so a slow reader costs the
// daemon nothing but the reader's own position, and memory stays at one
// batch. A Tail is for one goroutine.
type Tail struct {
	tr     *Translator
	load   Loader
	cursor int64
}

// NewTail follows a session whose messages are prefixed prefix. prompts shows
// the person's messages (a page that attaches has none of its own); meta
// adds the turn, context and tool-progress events.
func NewTail(prefix string, prompts bool, load Loader) *Tail {
	tr := NewTranslator(prefix)
	tr.Prompts, tr.Meta = prompts, true
	return &Tail{tr: tr, load: load}
}

// Cursor is the sequence number of the last item the tail read.
func (t *Tail) Cursor() int64 { return t.cursor }

// frames turns items into frames, with a cursor frame after each item that
// showed something.
func (t *Tail) frames(items []aisession.Item, keep bool) []Frame {
	var out []Frame
	for _, it := range items {
		es := t.tr.Feed([]aisession.Item{it})
		t.cursor = it.Seq
		if !keep || len(es) == 0 {
			continue
		}
		for _, e := range es {
			out = append(out, Frame{ID: it.Seq, Event: e})
		}
		out = append(out, Frame{ID: it.Seq, Event: Cursor(it.Seq)})
	}
	return out
}

// Start positions the tail after item since, for a stream that continues
// one: the items up to since are read (back to RewindItems before it) to
// carry the translator's state, and send nothing; when since falls inside a
// message, the first frame opens that message again with the ID the page
// already has, so the rest appends to it.
func (t *Tail) Start(since int64) ([]Frame, error) {
	if since <= 0 {
		return nil, nil
	}
	from := max(0, since-RewindItems)
	for from < since {
		items, err := t.load(from, batchItems)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			break
		}
		var keep []aisession.Item
		for _, it := range items {
			if it.Seq > since {
				break
			}
			keep = append(keep, it)
		}
		t.frames(keep, false)
		if len(keep) < len(items) {
			break
		}
		from = items[len(items)-1].Seq
	}
	t.cursor = since
	if e, ok := t.tr.Reopen(); ok {
		return []Frame{{ID: since, Event: e}}, nil
	}
	return nil, nil
}

// StartAfter positions the tail after item since for a stream whose page
// already closed everything up to there: nothing is reopened.
func (t *Tail) StartAfter(since int64) error {
	if _, err := t.Start(since); err != nil {
		return err
	}
	t.tr.Forget()
	return nil
}

// StartHistory positions the tail for a page that has nothing: the newest
// turns of the transcript (at most HistoryItems items and HistoryBytes of
// text, from a prompt) are translated, with the person's messages.
func (t *Tail) StartHistory() ([]Frame, error) {
	var ring []aisession.Item
	size := 0
	var since int64
	for {
		items, err := t.load(since, batchItems)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			break
		}
		for _, it := range items {
			ring = append(ring, it)
			size += len(it.Text) + len(it.Data)
		}
		since = items[len(items)-1].Seq
		for len(ring) > HistoryItems || size > HistoryBytes {
			size -= len(ring[0].Text) + len(ring[0].Data)
			ring = ring[1:]
		}
	}
	// Start at a turn: the first prompt that is left, unless nothing was cut.
	if len(ring) > 0 && ring[0].Seq > 1 {
		for i, it := range ring {
			if it.Kind == aisession.ItemPrompt {
				ring = ring[i:]
				break
			}
		}
	}
	fs := t.frames(ring, true)
	t.cursor = since
	return fs, nil
}

// Drain reads every item the tail has not read and returns their frames.
func (t *Tail) Drain() ([]Frame, error) {
	var out []Frame
	for {
		items, err := t.load(t.cursor, batchItems)
		if err != nil {
			return out, err
		}
		if len(items) == 0 {
			return out, nil
		}
		out = append(out, t.frames(items, true)...)
	}
}

// Ask shows an ask after the items read so far.
func (t *Tail) Ask(a Ask) []Frame {
	var out []Frame
	for _, e := range t.tr.Ask(a) {
		out = append(out, Frame{ID: t.cursor, Event: e})
	}
	return out
}

// Finish closes the message that is open, at the end of a stream.
func (t *Tail) Finish() []Frame {
	var out []Frame
	for _, e := range t.tr.Finish() {
		out = append(out, Frame{ID: t.cursor, Event: e})
	}
	return out
}
