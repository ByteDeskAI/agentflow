package webui

import (
	"context"
	"fmt"
	"iter"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/bus/store"
)

// memoryStore is a store.Store of events in memory, Seq 1 onwards.
type memoryStore struct {
	repo   bus.RepoID
	events []bus.Event
	reads  int // events yielded, over all reads
}

func (m *memoryStore) Repo() bus.RepoID { return m.repo }
func (m *memoryStore) Close() error     { return nil }
func (m *memoryStore) Append(_ context.Context, e bus.Event) (bus.Event, error) {
	e.Seq = uint64(len(m.events) + 1)
	m.events = append(m.events, e)
	return e, nil
}
func (m *memoryStore) Head(context.Context) (bus.Cursor, error) {
	return bus.Cursor{m.repo: uint64(len(m.events))}, nil
}
func (m *memoryStore) ReadFrom(_ context.Context, from bus.Cursor) iter.Seq2[bus.Event, error] {
	return func(yield func(bus.Event, error) bool) {
		for _, e := range m.events[from[m.repo]:] {
			m.reads++
			if !yield(e, nil) {
				return
			}
		}
	}
}

var _ store.Store = (*memoryStore)(nil)

// P5.2 (ADR "Phase 11", decision D6): a plugin that publishes annotations at
// its full rate for the whole window keeps at most half of the timeline
// window, and the operations of other sources stay.
func TestTimelineWindowShare(t *testing.T) {
	m := &memoryStore{repo: repoA}
	at := timelineNow.Add(-time.Hour)
	add := func(e bus.Event) {
		t.Helper()
		e.ID, e.Repo, e.Time = fmt.Sprintf("ev-%05d", len(m.events)+1), repoA, at
		at = at.Add(time.Second)
		if _, err := m.Append(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	// Two operations, then a plugin's annotations for a whole window and more.
	ops := []string{fmt.Sprintf("op_%032x", 1), fmt.Sprintf("op_%032x", 2)}
	for _, id := range ops {
		add(bus.Event{Type: bus.TypeOpRequested, Source: "cli", Worktree: "main", CorrelationID: id,
			Payload: payload(t, bus.OpPayload{Operation: "commit", Client: "cli"})})
		add(bus.Event{Type: bus.TypeOpApplied, Source: "cli", Worktree: "main", CorrelationID: id,
			Payload: payload(t, bus.OpPayload{Operation: "commit", Client: "cli"})})
	}
	for range timelineWindow + 10 {
		add(bus.Event{Type: bus.TypePluginAnnotationAdded, Source: "plugin:chatty", CorrelationID: ops[1],
			Payload: payload(t, map[string]any{"text": "note", "level": "info"})})
	}
	p := &timelineProjection{repo: &repoEvents{id: repoA, store: m}, now: func() time.Time { return timelineNow }}
	events, cut, err := p.events(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	bySource := map[string]int{}
	for _, e := range events {
		bySource[e.Source]++
	}
	if bySource["plugin:chatty"] > timelineShare || bySource["cli"] != 4 || !cut {
		t.Fatalf("kept %v, cut %v", bySource, cut)
	}
	st := timelineOf(events, timelineNow)
	if len(st.Operations) != 2 {
		t.Fatalf("operations %+v", st.Operations)
	}
	// The scan is bounded.
	if m.reads > timelineScan*timelineWindow+len(ops)*2 {
		t.Errorf("read %d events", m.reads)
	}

	// Another source alone keeps the whole window, as before, and the scan
	// reads one window: only a plugin over its share makes it read further.
	alone := &memoryStore{repo: repoA}
	for i := range timelineWindow + 10 {
		e := bus.Event{ID: fmt.Sprintf("ev-%05d", i+1), Repo: repoA, Time: timelineNow, Type: bus.TypeOpRequested, Source: "cli", Worktree: "main",
			CorrelationID: fmt.Sprintf("op_%032x", i+10), Payload: payload(t, bus.OpPayload{Operation: "commit", Client: "cli"})}
		if _, err := alone.Append(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	p.repo.store = alone
	events, cut, err = p.events(t.Context())
	if err != nil || len(events) != timelineWindow || !cut || alone.reads > timelineWindow+1 {
		t.Fatalf("alone: %d events, cut %v, read %d, %v", len(events), cut, alone.reads, err)
	}
}

// #285 review: two plugins publishing alternately, each at exactly the
// share, count as one source, so they do not push another source's
// operation out of the window.
func TestTimelineWindowShareOfSeveralPlugins(t *testing.T) {
	m := &memoryStore{repo: repoA}
	at := timelineNow.Add(-time.Hour)
	add := func(e bus.Event) {
		t.Helper()
		e.ID, e.Repo, e.Time = fmt.Sprintf("ev-%05d", len(m.events)+1), repoA, at
		at = at.Add(time.Second)
		if _, err := m.Append(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	op := fmt.Sprintf("op_%032x", 1)
	add(bus.Event{Type: bus.TypeOpRequested, Source: "cli", Worktree: "main", CorrelationID: op,
		Payload: payload(t, bus.OpPayload{Operation: "commit", Client: "cli"})})
	add(bus.Event{Type: bus.TypeOpApplied, Source: "cli", Worktree: "main", CorrelationID: op,
		Payload: payload(t, bus.OpPayload{Operation: "commit", Client: "cli"})})
	for i := range timelineWindow {
		source := "plugin:one"
		if i%2 == 1 {
			source = "plugin:two"
		}
		add(bus.Event{Type: bus.TypePluginAnnotationAdded, Source: source, CorrelationID: op,
			Payload: payload(t, map[string]any{"text": "note", "level": "info"})})
	}
	p := &timelineProjection{repo: &repoEvents{id: repoA, store: m}, now: func() time.Time { return timelineNow }}
	events, cut, err := p.events(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	bySource := map[string]int{}
	for _, e := range events {
		bySource[e.Source]++
	}
	if bySource["cli"] != 2 || bySource["plugin:one"]+bySource["plugin:two"] > timelineShare || !cut {
		t.Fatalf("kept %v, cut %v", bySource, cut)
	}
	if st := timelineOf(events, timelineNow); len(st.Operations) != 1 {
		t.Fatalf("operations %+v", st.Operations)
	}
}
