package assistant

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/aisession"
)

// Translator turns one session's transcript items into AG-UI events. Items of
// the same kind in a row are one message; any other item ends it. A Translator
// belongs to one stream and is not safe for concurrent use: the caller
// serialises Feed, Ask and Finish.
type Translator struct {
	run   string
	n     int    // message IDs issued, for items with no sequence number
	kind  string // the open message's item kind, or ""
	id    string // the open message's ID
	tools map[string]*toolSeen
	// Prompts shows the person's own messages (the prompt items) as user
	// messages: a page that reloads or attaches has none of its own. Meta
	// adds the events the console's panel uses beyond AG-UI's messages: the
	// turn each prompt starts, the checkout notes and tool progress.
	Prompts, Meta bool
	seq           int64 // the item being translated
}

// Tagged is an event with the sequence number of the transcript item that
// caused it.
type Tagged struct {
	Seq   int64
	Event Event
}

type toolSeen struct {
	status string // the last status sent
	done   bool   // its result was sent
}

// NewTranslator starts the translation of a session; run prefixes the IDs of
// its messages.
func NewTranslator(run string) *Translator {
	return &Translator{run: run, tools: map[string]*toolSeen{}}
}

// newID is the ID of a message or result. An item with a sequence number
// gives a stable one (the first item of the message), so a replay and the
// live stream agree on it; an item without one is numbered in order.
func (t *Translator) newID(kind string) string {
	if t.seq > 0 {
		return fmt.Sprintf("%s-%s%d", t.run, kind, t.seq)
	}
	t.n++
	return fmt.Sprintf("%s-%s%d", t.run, kind, t.n)
}

// Open reports the open message: its item kind and ID.
func (t *Translator) Open() (kind, id string) { return t.kind, t.id }

// Reopen is the event that opens the open message again, for a stream that
// starts in its middle: the page already has the message and appends to it.
func (t *Translator) Reopen() (Event, bool) {
	switch t.kind {
	case aisession.ItemMessage:
		return Event{Type: TextStart, MessageID: t.id, Role: "assistant"}, true
	case aisession.ItemThought:
		return Event{Type: ReasoningStart, MessageID: t.id, Role: "reasoning"}, true
	}
	return Event{}, false
}

// Forget drops the open message without ending it: the stream's page has
// already closed it.
func (t *Translator) Forget() { t.kind, t.id = "", "" }

// closeOpen ends the open message.
func (t *Translator) closeOpen(out []Event) []Event {
	switch t.kind {
	case aisession.ItemMessage:
		out = append(out, Event{Type: TextEnd, MessageID: t.id})
	case aisession.ItemThought:
		out = append(out, Event{Type: ReasoningEnd, MessageID: t.id})
	}
	t.kind, t.id = "", ""
	return out
}

// Finish ends the open message. Call it once, when the stream ends.
func (t *Translator) Finish() []Event { return t.closeOpen(nil) }

// Feed translates items in order.
func (t *Translator) Feed(items []aisession.Item) []Event {
	var out []Event
	for _, it := range items {
		out = t.feedOne(out, it)
	}
	return out
}

// FeedTagged is Feed with each event tagged by the item that caused it. The
// event that closes a message belongs to the item that follows it.
func (t *Translator) FeedTagged(items []aisession.Item) []Tagged {
	var out []Tagged
	for _, it := range items {
		for _, e := range t.feedOne(nil, it) {
			out = append(out, Tagged{Seq: it.Seq, Event: e})
		}
	}
	return out
}

func (t *Translator) feedOne(out []Event, it aisession.Item) []Event {
	t.seq = it.Seq
	switch it.Kind {
	case aisession.ItemMessage, aisession.ItemThought:
		if it.Text == "" {
			return out
		}
		if t.kind != it.Kind {
			out = t.closeOpen(out)
			t.kind, t.id = it.Kind, t.newID("m")
			if it.Kind == aisession.ItemMessage {
				out = append(out, Event{Type: TextStart, MessageID: t.id, Role: "assistant"})
			} else {
				out = append(out, Event{Type: ReasoningStart, MessageID: t.id, Role: "reasoning"})
			}
		}
		if it.Kind == aisession.ItemMessage {
			out = append(out, Event{Type: TextContent, MessageID: t.id, Delta: it.Text})
		} else {
			out = append(out, Event{Type: ReasoningContent, MessageID: t.id, Delta: it.Text})
		}
	case aisession.ItemTool:
		out = t.tool(out, it)
	case aisession.ItemPlan:
		out = t.plan(out, it)
	case aisession.ItemLimit:
		out = t.closeOpen(out)
		out = append(out, Event{Type: Custom, Name: CustomInfo, Value: map[string]string{"kind": "limit", "text": it.Text}})
	case aisession.ItemPrompt:
		if !t.Meta && !t.Prompts {
			break
		}
		out = t.closeOpen(out)
		if t.Meta {
			out = append(out, Event{Type: Custom, Name: CustomTurn, Value: map[string]any{"turn": max(it.Turn, 1), "state": "started", "by": it.Requester}})
		}
		if t.Prompts && it.Text != "" {
			id := t.newID("u")
			out = append(out,
				Event{Type: TextStart, MessageID: id, Role: "user"},
				Event{Type: TextContent, MessageID: id, Delta: it.Text},
				Event{Type: TextEnd, MessageID: id})
		}
	case aisession.ItemInfo:
		if !t.Meta {
			break
		}
		var d struct {
			Chat, Branch, Head string
		}
		if json.Unmarshal(it.Data, &d) == nil && d.Chat == "checkout" {
			out = t.closeOpen(out)
			out = append(out, Event{Type: Custom, Name: CustomContext, Value: map[string]any{"branch": d.Branch, "detached": d.Branch == "", "head": d.Head, "note": it.Text}})
		}
	}
	// Everything else (usage, mode, file and terminal records, asks,
	// answers, unasked and unknown updates) is not shown in the chat. An ask
	// arrives through Ask, with its options.
	return out
}

// toolData is the tool item's view (aisession's toolState).
type toolData struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Kind      string   `json:"kind"`
	Status    string   `json:"status"`
	Locations []string `json:"locations"`
	Diffs     []struct {
		Path    string `json:"path"`
		OldText string `json:"old_text,omitempty"`
		NewText string `json:"new_text"`
		Cut     bool   `json:"cut,omitempty"`
	} `json:"diffs"`
	Terminal string `json:"terminal"`
}

func (t *Translator) tool(out []Event, it aisession.Item) []Event {
	var d toolData
	if json.Unmarshal(it.Data, &d) != nil {
		return out
	}
	id := it.ToolCall
	if id == "" {
		id = d.ID
	}
	if id == "" {
		return out
	}
	seen, known := t.tools[id]
	if !known {
		out = t.closeOpen(out)
		seen = &toolSeen{status: d.Status}
		t.tools[id] = seen
		name := d.Kind
		if name == "" {
			name = string(acp.ToolOther)
		}
		args, _ := json.Marshal(struct {
			Title     string   `json:"title"`
			Locations []string `json:"locations,omitempty"`
		}{d.Title, d.Locations})
		out = append(out,
			Event{Type: ToolStart, ToolCallID: id, ToolCallName: name},
			Event{Type: ToolArgs, ToolCallID: id, Delta: string(args)},
			Event{Type: ToolEnd, ToolCallID: id})
	} else if t.Meta && !seen.done && d.Status != "" && d.Status != seen.status && d.Status != string(acp.ToolCompleted) && d.Status != string(acp.ToolFailed) {
		// Progress of a call that goes on: the status moved.
		seen.status = d.Status
		out = append(out, Event{Type: Custom, Name: CustomTool, Value: map[string]string{"toolCallId": id, "status": d.Status, "title": d.Title}})
	}
	if !seen.done && (d.Status == string(acp.ToolCompleted) || d.Status == string(acp.ToolFailed)) {
		seen.done = true
		out = t.closeOpen(out)
		type diff struct {
			Path    string `json:"path"`
			OldText string `json:"old_text,omitempty"`
			NewText string `json:"new_text"`
			Cut     bool   `json:"cut,omitempty"`
		}
		res := struct {
			Status   string `json:"status"`
			Title    string `json:"title,omitempty"`
			Diffs    []diff `json:"diffs,omitempty"`
			Terminal string `json:"terminal,omitempty"`
		}{Status: d.Status, Title: d.Title, Terminal: d.Terminal}
		for _, df := range d.Diffs {
			res.Diffs = append(res.Diffs, diff(df))
		}
		b, _ := json.Marshal(res)
		out = append(out, Event{Type: ToolResult, MessageID: t.newID("r"), ToolCallID: id, Role: "tool", Content: string(b)})
	}
	return out
}

// PlanEntry is one line of the agent's plan.
type PlanEntry struct {
	Content string `json:"content"`
	Status  string `json:"status"`
}

func (t *Translator) plan(out []Event, it aisession.Item) []Event {
	var d struct {
		Entries []struct {
			Content string `json:"content"`
			Status  string `json:"status"`
		} `json:"entries"`
	}
	if json.Unmarshal(it.Data, &d) != nil {
		return out
	}
	entries := make([]PlanEntry, 0, len(d.Entries))
	for _, e := range d.Entries {
		entries = append(entries, PlanEntry{Content: e.Content, Status: e.Status})
	}
	out = t.closeOpen(out)
	return append(out, Event{Type: StateSnapshot, Snapshot: map[string]any{"plan": entries}})
}

// AskOption is one choice of a waiting request.
type AskOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
}

// Ask is a request the agent holds for the person. The daemon keeps the
// fingerprint; the page sees ID, Title and Options only.
type Ask struct {
	ID          string
	Fingerprint string
	Title       string
	Options     []AskOption
	decisions   map[string]string
}

// NewAsk shows rec to the person. Only the options that allow once or reject
// are offered (agentflow never allows always). A request with none gets an
// Allow and a Reject.
func NewAsk(rec aisession.AskRecord) Ask {
	a := Ask{ID: rec.ID, Fingerprint: rec.Fingerprint, Title: askTitle(rec), decisions: map[string]string{}}
	for _, o := range rec.Options {
		var d string
		switch o.Kind {
		case acp.AllowOnce:
			d = "allow"
		case acp.RejectOnce, acp.RejectAlways:
			d = "reject"
		default:
			continue
		}
		if o.OptionID == "" || a.decisions[o.OptionID] != "" {
			continue
		}
		a.decisions[o.OptionID] = d
		a.Options = append(a.Options, AskOption{ID: o.OptionID, Label: o.Name, Kind: string(o.Kind)})
	}
	if len(a.Options) == 0 {
		a.Options = []AskOption{{ID: "allow", Label: "Allow", Kind: string(acp.AllowOnce)}, {ID: "reject", Label: "Reject", Kind: string(acp.RejectOnce)}}
		a.decisions = map[string]string{"allow": "allow", "reject": "reject"}
	}
	return a
}

func askTitle(rec aisession.AskRecord) string {
	switch {
	case rec.Title != "":
		return rec.Title
	case rec.Line != "":
		return rec.Line
	case len(rec.Paths) > 0:
		return string(rec.Kind) + " " + strings.Join(rec.Paths, ", ")
	}
	return string(rec.Kind)
}

// Decide maps the option the person chose to "allow" or "reject", the words
// ai.respond takes. Only an offered option is accepted.
func (a Ask) Decide(option string) (string, bool) {
	d, ok := a.decisions[option]
	return d, ok
}

// Event is the CUSTOM event that shows the request.
func (a Ask) Event() Event {
	return Event{Type: Custom, Name: CustomAsk, Value: struct {
		AskID   string      `json:"askId"`
		Title   string      `json:"title"`
		Options []AskOption `json:"options"`
	}{a.ID, a.Title, a.Options}}
}

// Ask ends the open message and shows the request.
func (t *Translator) Ask(a Ask) []Event {
	return append(t.closeOpen(nil), a.Event())
}
