package webui_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
	"github.com/Helms-AI/agentflow/internal/webui"
)

// The Assistant routes run the real ai.run, ai.resume, ai.send, ai.respond and
// ai.cancel Specs against the fake ACP agent (internal/acp/acptest): never a
// real harness. The person's message is the confirmation of the start (no
// card); every write and command inside the session still asks.

type assistantRig struct {
	c    *webui.AssistantConsoleForTest
	home string
	wt   string
	log  string
}

func newAssistantRig(t *testing.T, script *acptest.SessionScript, set aisessiontest.Settings) *assistantRig {
	t.Helper()
	return newAssistantRigIn(t, script, set, true, false)
}

// newAssistantRigIn: probed says whether the harness has a probe record;
// primary serves the primary checkout instead of a task worktree.
func newAssistantRigIn(t *testing.T, script *acptest.SessionScript, set aisessiontest.Settings, probed, primary bool) *assistantRig {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent is a /bin/sh wrapper")
	}
	bin, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "fake.log")
	args := acptest.Install(t, bin, "fake-claude", acptest.Script{Session: script, Log: log})
	set.Overrides = map[string]harnessdef.Definition{"demo": {Name: "Demo", Command: "fake-claude", Args: args}}
	home := aisessiontest.Home(t, set, bin)
	if probed {
		aisessiontest.Ready(t, home, "demo")
	}
	wt, main := aisessiontest.Worktree(t)
	if primary {
		wt = main
	}
	c := webui.NewAssistantConsoleForTest(t, wt)
	return &assistantRig{c: c, home: home, wt: wt, log: log}
}

const thread = "thread-0001-abcd"

func runBody(thread, text string) string {
	b, _ := json.Marshal(map[string]any{
		"threadId": thread, "runId": "run-1", "state": nil, "tools": []any{}, "context": []any{}, "forwardedProps": map[string]any{"x": 1},
		"messages": []map[string]any{{"id": "m1", "role": "user", "content": "an earlier message"}, {"id": "m2", "role": "assistant", "content": "ok"}, {"id": "m3", "role": "user", "content": text}},
	})
	return string(b)
}

func attachBody(thread, session string, since int64) string {
	b, _ := json.Marshal(map[string]any{"threadId": thread, "runId": "attach-1", "since": since, "session": session})
	return string(b)
}

// stream reads a run's data frames.
type stream struct {
	seen  []event // everything next returned, for a page that joins late
	t     *testing.T
	lines chan string
	resp  *http.Response
}

func (r *assistantRig) open(t *testing.T, path, body string) *stream {
	t.Helper()
	resp := r.c.Post(t, path, body, nil) //nolint:bodyclose // the stream is read by a goroutine and closed by t.Cleanup in Post
	if resp.StatusCode != 200 {
		t.Fatalf("%s: %d", path, resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("headers %v", resp.Header)
	}
	s := &stream{t: t, lines: make(chan string, 8192), resp: resp}
	go func() {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 8<<20)
		for sc.Scan() {
			s.lines <- sc.Text()
		}
		close(s.lines)
	}()
	return s
}

func (r *assistantRig) run(t *testing.T, thread, text string) *stream {
	t.Helper()
	return r.open(t, "/api/assistant/run", runBody(thread, text))
}

func (r *assistantRig) attach(t *testing.T, session string, since int64) *stream {
	t.Helper()
	return r.open(t, "/api/assistant/attach", attachBody(thread, session, since))
}

type event map[string]any

func (e event) str(k string) string { s, _ := e[k].(string); return s }

func (e event) value() map[string]any { v, _ := e["value"].(map[string]any); return v }

// next returns the next data frame, skipping comments.
func (s *stream) next() (event, bool) {
	s.t.Helper()
	for {
		select {
		case l, ok := <-s.lines:
			if !ok {
				return nil, false
			}
			if !strings.HasPrefix(l, "data: ") {
				continue
			}
			var e event
			if err := json.Unmarshal([]byte(strings.TrimPrefix(l, "data: ")), &e); err != nil {
				s.t.Fatalf("frame %q: %v", l, err)
			}
			s.seen = append(s.seen, e)
			return e, true
		case <-time.After(60 * time.Second):
			s.t.Fatal("no event in 60 s")
		}
	}
}

// until returns every event up to and including the first that ok accepts.
func (s *stream) until(ok func(event) bool) []event {
	s.t.Helper()
	var all []event
	for {
		e, more := s.next()
		if !more {
			s.t.Fatalf("the stream ended before the expected event; got %s", types(all))
		}
		all = append(all, e)
		if ok(e) {
			return all
		}
	}
}

// untilCustom reads up to the CUSTOM event name.
func (s *stream) untilCustom(name string) (event, []event) {
	all := s.until(func(e event) bool { return e.str("type") == "CUSTOM" && e.str("name") == name })
	return all[len(all)-1], all
}

// rest reads to the end of the stream.
func (s *stream) rest() []event {
	var all []event
	for {
		e, more := s.next()
		if !more {
			return all
		}
		all = append(all, e)
	}
}

// types lists the events' types; the cursor events that follow every item are
// left out.
func types(es []event) string {
	var out []string
	for _, e := range es {
		t := e.str("type")
		if t == "CUSTOM" {
			if e.str("name") == "agentflow.cursor" {
				continue
			}
			t += ":" + e.str("name")
		}
		out = append(out, t)
	}
	return strings.Join(out, " ")
}

// page is what the console's page builds from a stream, with the checks the
// AG-UI client makes: a message is opened before its text and closed before
// the run ends, and a run ends once.
type page struct {
	t        *testing.T
	text     map[string]string
	role     map[string]string
	order    []string
	open     map[string]bool
	cursor   int64
	session  string
	finished int
	failed   []event
	customs  []event
	// checkpoint is the messages as of the last cursor: a page whose stream
	// dropped goes back to it, because it has no way to know the item it was
	// in the middle of was whole.
	checkpoint *page
}

func newPage(t *testing.T) *page {
	return &page{t: t, text: map[string]string{}, role: map[string]string{}, open: map[string]bool{}}
}

func (p *page) apply(es []event) {
	p.t.Helper()
	for _, e := range es {
		id := e.str("messageId")
		switch e.str("type") {
		case "TEXT_MESSAGE_START", "REASONING_MESSAGE_START":
			if p.open[id] {
				p.t.Fatalf("message %s opened twice", id)
			}
			p.open[id] = true
			if _, ok := p.text[id]; !ok {
				p.order = append(p.order, id)
				p.role[id] = e.str("role")
			}
		case "TEXT_MESSAGE_CONTENT", "REASONING_MESSAGE_CONTENT":
			if !p.open[id] {
				p.t.Fatalf("text for %s, which is not open", id)
			}
			p.text[id] += e.str("delta")
		case "TEXT_MESSAGE_END", "REASONING_MESSAGE_END":
			if !p.open[id] {
				p.t.Fatalf("end of %s, which is not open", id)
			}
			delete(p.open, id)
		case "MESSAGES_SNAPSHOT":
			p.text, p.role, p.order = map[string]string{}, map[string]string{}, nil
		case "RUN_FINISHED":
			if len(p.open) > 0 {
				p.t.Fatalf("the run finished with messages open: %v", p.open)
			}
			p.finished++
		case "RUN_ERROR":
			p.failed = append(p.failed, e)
		case "CUSTOM":
			p.customs = append(p.customs, e)
			switch e.str("name") {
			case "agentflow.cursor":
				p.cursor = int64(e.value()["seq"].(float64))
				p.checkpoint = &page{text: copyMap(p.text), role: copyMap(p.role), order: append([]string(nil), p.order...)}
			case "agentflow.session":
				p.session, _ = e.value()["id"].(string)
			}
		}
	}
}

// dropped is what the page does when its stream died: nothing is open any
// more (the run failed), and the cursor and session it saw are what it keeps.
func (p *page) dropped() {
	p.open = map[string]bool{}
	if c := p.checkpoint; c != nil {
		p.text, p.role, p.order = copyMap(c.text), copyMap(c.role), append([]string(nil), c.order...)
	}
}

func copyMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// transcript is the conversation as the user reads it, one line per message.
func (p *page) transcript() string {
	var b strings.Builder
	for _, id := range p.order {
		who := "agent"
		if p.role[id] == "user" {
			who = "person"
		}
		b.WriteString(who + ": " + p.text[id] + "\n")
	}
	return b.String()
}

func (r *assistantRig) custom(t *testing.T, es []event, name string) []event {
	t.Helper()
	var out []event
	for _, e := range es {
		if e.str("type") == "CUSTOM" && e.str("name") == name {
			out = append(out, e)
		}
	}
	return out
}

func upd(kind acp.UpdateKind, rest map[string]any) json.RawMessage {
	m := map[string]any{"sessionUpdate": kind}
	for k, v := range rest {
		m[k] = v
	}
	return acptest.JSON(m)
}

func chunk(kind acp.UpdateKind, text string) acptest.Step {
	return acptest.Step{Update: upd(kind, map[string]any{"content": map[string]any{"type": "text", "text": text}})}
}

func happyScript() *acptest.SessionScript {
	return &acptest.SessionScript{Steps: []acptest.Step{
		chunk(acp.UpdateAgentThoughtChunk, "thinking"),
		chunk(acp.UpdateAgentMessageChunk, "Hello, "),
		chunk(acp.UpdateAgentMessageChunk, "world."),
		{Update: upd(acp.UpdateToolCall, map[string]any{"toolCallId": "t1", "title": "Read notes", "kind": "read", "status": "in_progress"})},
		{Update: upd(acp.UpdateToolCallUpdate, map[string]any{"toolCallId": "t1", "status": "completed"})},
		{Update: upd(acp.UpdatePlan, map[string]any{"entries": []map[string]any{{"content": "Say hi", "priority": "high", "status": "completed"}}})},
		chunk(acp.UpdateAgentMessageChunk, "Done."),
		{Stop: acp.StopEndTurn},
	}}
}

// prompts is what the fake agent was sent, in order.
func (r *assistantRig) prompts(t *testing.T) []string {
	t.Helper()
	entries, err := acptest.ReadLog(r.log)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.Method != acp.MethodSessionPrompt {
			continue
		}
		var p struct {
			Prompt []acp.ContentBlock `json:"prompt"`
		}
		_ = json.Unmarshal(e.Params, &p)
		if len(p.Prompt) > 0 {
			out = append(out, p.Prompt[0].Text)
		}
	}
	return out
}

// harnessStarts counts the harness processes started.
func (r *assistantRig) harnessStarts(t *testing.T) int {
	t.Helper()
	entries, _ := acptest.ReadLog(r.log)
	n := 0
	for _, e := range entries {
		if e.Dir != "" && e.Method == "" {
			n++
		}
	}
	return n
}

func (r *assistantRig) sessions(t *testing.T) []aisession.Session {
	t.Helper()
	st, err := aisession.OpenStore(r.home)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := st.List()
	return list
}

func (r *assistantRig) waitSession(t *testing.T, what string, ok func([]aisession.Session) bool) []aisession.Session {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if l := r.sessions(t); ok(l) {
			return l
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s did not happen: %+v", what, r.sessions(t))
	return nil
}

// A message starts the chat's session with no card: the stream goes from the
// start to the end of the turn, with where it runs, the text, the tool call,
// the plan and how the turn ended.
func TestAssistantStartsWithoutACardAndStreamsInOrder(t *testing.T) {
	r := newAssistantRig(t, happyScript(), aisessiontest.Settings{})
	rest := r.run(t, thread, "say hi").rest()
	for _, e := range rest {
		if strings.Contains(e.str("name"), "confirm") {
			t.Fatalf("the person was asked to confirm: %v", e)
		}
	}
	want := "RUN_STARTED CUSTOM:agentflow.context CUSTOM:agentflow.session " +
		"CUSTOM:agentflow.turn " +
		"REASONING_MESSAGE_START REASONING_MESSAGE_CONTENT REASONING_MESSAGE_END " +
		"TEXT_MESSAGE_START TEXT_MESSAGE_CONTENT TEXT_MESSAGE_CONTENT TEXT_MESSAGE_END " +
		"TOOL_CALL_START TOOL_CALL_ARGS TOOL_CALL_END TOOL_CALL_RESULT " +
		"STATE_SNAPSHOT " +
		"TEXT_MESSAGE_START TEXT_MESSAGE_CONTENT TEXT_MESSAGE_END " +
		"RUN_FINISHED"
	if got := types(rest); got != want {
		t.Fatalf("events\n got %s\nwant %s", got, want)
	}
	if rest[0].str("threadId") != thread || rest[0].str("runId") != "run-1" {
		t.Errorf("RUN_STARTED %v", rest[0])
	}
	ctxEv := rest[1].value()
	if ctxEv["harness"] != "demo" || ctxEv["branch"] != "task" || ctxEv["primary"] != false {
		t.Errorf("context %v", ctxEv)
	}
	if rest[2].value()["state"] != "running" {
		t.Errorf("session %v", rest[2])
	}
	fin := rest[len(rest)-1]
	res, _ := fin["result"].(map[string]any)
	if fin.str("runId") != "run-1" || res["stopReason"] != "end_turn" || res["turn"] != float64(1) {
		t.Errorf("RUN_FINISHED %v: the turn's end is told, with its stop reason", fin)
	}
	var text string
	for _, e := range rest {
		if e.str("type") == "TEXT_MESSAGE_CONTENT" {
			text += e.str("delta")
		}
	}
	if text != "Hello, world.Done." {
		t.Errorf("text %q", text)
	}
	for _, e := range rest {
		switch e.str("type") {
		case "TOOL_CALL_START":
			if e.str("toolCallId") != "t1" || e.str("toolCallName") != "read" {
				t.Errorf("tool start %v", e)
			}
		case "TOOL_CALL_RESULT":
			if !strings.Contains(e.str("content"), `"status":"completed"`) || e.str("toolCallId") != "t1" {
				t.Errorf("tool result %v", e)
			}
		case "STATE_SNAPSHOT":
			b, _ := json.Marshal(e["snapshot"])
			if string(b) != `{"plan":[{"content":"Say hi","status":"completed"}]}` {
				t.Errorf("plan %s", b)
			}
		}
	}
	// The session is still there for the next message.
	r.waitSession(t, "the session idle", func(l []aisession.Session) bool {
		return len(l) == 1 && l[0].State == aisession.StateIdle && l[0].Chat != ""
	})
}

// Messages of one chat go to one session: the fake sees both prompts on one
// ACP session and one harness process, and the follow-up is not a start.
func TestAssistantFollowUpKeepsMemory(t *testing.T) {
	r := newAssistantRig(t, acptest.MultiTurn(), aisessiontest.Settings{})
	first := newPage(t)
	first.apply(r.run(t, thread, "first question").rest())
	second := newPage(t)
	rest := r.run(t, thread, "second question").rest()
	second.apply(rest)
	if got := r.prompts(t); strings.Join(got, "|") != "first question|second question" {
		t.Errorf("the harness was sent %q", got)
	}
	if n := r.harnessStarts(t); n != 1 {
		t.Errorf("%d harness starts for one chat", n)
	}
	l := r.sessions(t)
	if len(l) != 1 || l[0].Turns != 2 {
		t.Errorf("sessions %+v", l)
	}
	if first.session != second.session || first.session == "" {
		t.Errorf("session %q then %q", first.session, second.session)
	}
	if !strings.Contains(types(rest), "RUN_FINISHED") || second.transcript() == "" {
		t.Errorf("second run %s", types(rest))
	}
	// The second stream holds the second turn only: the first turn's text is
	// not repeated, and it ends with the turn's number.
	if strings.Contains(second.transcript(), "Turn 1 done.") || !strings.Contains(second.transcript(), "Turn 2 done.") {
		t.Errorf("second turn transcript:\n%s", second.transcript())
	}
	res, _ := rest[len(rest)-1]["result"].(map[string]any)
	if res["turn"] != float64(2) {
		t.Errorf("result %v", res)
	}
}

// The person may switch branches between messages: the next turn carries a
// note, and the stream says where the checkout is now.
func TestAssistantNotesABranchSwitch(t *testing.T) {
	r := newAssistantRig(t, acptest.MultiTurn(), aisessiontest.Settings{})
	r.run(t, thread, "one").rest()
	if out, err := exec.Command("git", "-C", r.wt, "checkout", "-q", "-b", "elsewhere").CombinedOutput(); err != nil {
		t.Fatalf("git checkout: %v: %s", err, out)
	}
	rest := r.run(t, thread, "two").rest()
	if got := r.prompts(t); len(got) != 2 || !strings.HasPrefix(got[1], "Note: the checkout is now on branch elsewhere (was task).") || !strings.HasSuffix(got[1], "\n\ntwo") {
		t.Errorf("prompts %q", got)
	}
	ctxs := r.custom(t, rest, "agentflow.context")
	if len(ctxs) < 2 || ctxs[0].value()["branch"] != "elsewhere" || ctxs[len(ctxs)-1].value()["branch"] != "elsewhere" || !strings.HasPrefix(ctxs[len(ctxs)-1].value()["note"].(string), "Note: the checkout is now on branch elsewhere") {
		t.Errorf("context events %v", ctxs)
	}
	// The chat's thread is the checkout's, not the branch's.
	resp := r.c.Get(t, "/api/assistant/chat")
	defer resp.Body.Close()
	var info struct {
		ThreadID, Branch string
		Primary          bool
		Continues        bool
		Session          string
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil || info.Branch != "elsewhere" || !strings.HasPrefix(info.ThreadID, "chat_") || !info.Continues || info.Session == "" {
		t.Errorf("chat info %+v %v", info, err)
	}
}

// A session that ended (idle bound, restart, crash) is not the end of the
// chat: the next message starts a new session in the same checkout that
// continues it. With a harness that cannot load its record, the first prompt
// carries a bounded summary of the earlier turns, and no tool output.
func TestAssistantResumesAfterTheSessionEnded(t *testing.T) {
	defer aisession.SetAssistantStayForTest(300 * time.Millisecond)()
	script := acptest.MultiTurn()
	script.NoLoadSession = true
	r := newAssistantRig(t, script, aisessiontest.Settings{})
	p := newPage(t)
	p.apply(r.run(t, thread, "what is two plus two?").rest())
	first := p.session
	r.waitSession(t, "the idle session to end", func(l []aisession.Session) bool { return len(l) == 1 && l[0].State == aisession.StateEnded })

	p.dropped()
	p.apply(r.run(t, thread, "and times three?").rest())
	if p.session == first || p.session == "" {
		t.Fatalf("the second message did not start a new session: %q then %q", first, p.session)
	}
	got := r.prompts(t)
	if len(got) != 2 || !strings.Contains(got[1], "Person: what is two plus two?") || !strings.Contains(got[1], "You: Turn 1 done.") || !strings.HasSuffix(got[1], "\n\nand times three?") {
		t.Errorf("the new session's first prompt:\n%q", got)
	}
	l := r.sessions(t)
	if len(l) != 2 {
		t.Fatalf("sessions %+v", l)
	}
	if l[0].Resumes == "" && l[1].Resumes == "" {
		t.Error("neither session continues the other")
	}
	if l[0].Worktree != l[1].Worktree {
		t.Errorf("cwd %q then %q", l[1].Worktree, l[0].Worktree)
	}
}

// With a harness that does load its record (session/load), the new session
// loads it and no summary is sent.
func TestAssistantResumeLoadsTheHarnessRecord(t *testing.T) {
	defer aisession.SetAssistantStayForTest(300 * time.Millisecond)()
	r := newAssistantRig(t, acptest.MultiTurn(), aisessiontest.Settings{})
	r.run(t, thread, "remember seven").rest()
	r.waitSession(t, "the idle session to end", func(l []aisession.Session) bool { return len(l) == 1 && l[0].State == aisession.StateEnded })
	r.run(t, thread, "what was it?").rest()
	if got := r.prompts(t); len(got) != 2 || got[1] != "what was it?" {
		t.Errorf("prompts %q: the harness has its own record", got)
	}
	entries, _ := acptest.ReadLog(r.log)
	var loads int
	for _, e := range entries {
		if e.Method == "session/load" {
			loads++
		}
	}
	if loads != 1 {
		t.Errorf("%d session/load", loads)
	}
}

// A new chat forgets: the session ends and the next message starts a chat
// with no summary and no load.
func TestAssistantNewChatForgets(t *testing.T) {
	script := acptest.MultiTurn()
	script.NoLoadSession = true
	r := newAssistantRig(t, script, aisessiontest.Settings{})
	r.run(t, thread, "secret plan").rest()
	if code := r.status(t, "/api/assistant/reset", `{"threadId":"`+thread+`"}`, nil); code != 202 {
		t.Fatalf("reset: %d", code)
	}
	r.waitSession(t, "the session to end", func(l []aisession.Session) bool { return len(l) == 1 && l[0].State == aisession.StateEnded })
	r.run(t, thread, "fresh start").rest()
	if got := r.prompts(t); len(got) != 2 || got[1] != "fresh start" {
		t.Errorf("prompts %q: a new chat sends no summary", got)
	}
	// The history of the new chat has only its own messages.
	p := newPage(t)
	p.apply(r.attach(t, "", 0).rest())
	if strings.Contains(p.transcript(), "secret plan") || !strings.Contains(p.transcript(), "person: fresh start") {
		t.Errorf("history after a new chat:\n%s", p.transcript())
	}
}

func slowScript() *acptest.SessionScript {
	steps := []acptest.Step{chunk(acp.UpdateAgentMessageChunk, "one ")}
	for _, w := range []string{"two ", "three ", "four ", "five "} {
		steps = append(steps, acptest.Step{Sleep: "200ms"}, chunk(acp.UpdateAgentMessageChunk, w))
	}
	return &acptest.SessionScript{Steps: append(steps, acptest.Step{Stop: acp.StopEndTurn})}
}

// A page that reloads while a turn runs attaches again: it gets the recent
// history with its own message, then the rest of the turn live, and the text
// is exactly once whole. The thread no longer answers 409 to the page: the
// page that holds the turn is the one that sends.
func TestAssistantReloadReattachesToARunningTurn(t *testing.T) {
	r := newAssistantRig(t, slowScript(), aisessiontest.Settings{})
	live := r.run(t, thread, "count")
	live.until(func(e event) bool {
		return e.str("type") == "TEXT_MESSAGE_CONTENT" && strings.Contains(e.str("delta"), "one")
	})
	live.resp.Body.Close() // the page reloads

	reloaded := newPage(t)
	events := r.attach(t, "", 0).rest()
	reloaded.apply(events)
	if got := reloaded.transcript(); got != "person: count\nagent: one two three four five \n" {
		t.Errorf("after the reload:\n%s", got)
	}
	if reloaded.finished != 1 || len(reloaded.failed) != 0 {
		t.Errorf("finished %d failed %v", reloaded.finished, reloaded.failed)
	}
	if res, _ := events[len(events)-1]["result"].(map[string]any); res["stopReason"] != "end_turn" {
		t.Errorf("the attach ends with the turn's end: %v", events[len(events)-1])
	}
	// Nothing runs now: an attach is the history and an immediate end.
	again := newPage(t)
	again.apply(r.attach(t, "", 0).rest())
	if again.transcript() != reloaded.transcript() || again.finished != 1 {
		t.Errorf("history while idle:\n%s", again.transcript())
	}
}

// A page that lost the stream in the middle of a message attaches with the
// cursor and session it saw: it gets exactly what it missed, with the ID of
// the message it has, so the text is neither repeated nor cut.
func TestAssistantAttachWithACursorSendsOnlyWhatWasMissed(t *testing.T) {
	r := newAssistantRig(t, slowScript(), aisessiontest.Settings{})
	p := newPage(t)
	live := r.run(t, thread, "count")

	for len(p.text) == 0 || !strings.Contains(p.transcript(), "two") {
		e, ok := live.next()
		if !ok {
			t.Fatal("the stream ended")
		}

		p.apply([]event{e})
	}
	live.resp.Body.Close()
	p.dropped()
	if p.cursor == 0 || p.session == "" {
		t.Fatalf("no cursor or session: %d %q", p.cursor, p.session)
	}
	before := p.transcript()

	missed := r.attach(t, p.session, p.cursor).rest()
	p.apply(missed)
	if got := p.transcript(); got != "agent: one two three four five \n" {
		t.Errorf("before the drop:\n%swhole:\n%s", before, got)
	}
	// What it was sent holds no message it already had whole.
	for _, e := range missed {
		if e.str("type") == "TEXT_MESSAGE_CONTENT" && (strings.Contains(e.str("delta"), "one") || e.str("delta") == "count") {
			t.Errorf("the attach repeated %v", e)
		}
	}
	if p.finished != 1 {
		t.Errorf("finished %d", p.finished)
	}
}

// A second tab can watch the turn: it is a viewer that sees the same text,
// and cannot send while the turn runs (409). Streams per chat are bounded.
func TestAssistantSecondTabIsAViewer(t *testing.T) {
	r := newAssistantRig(t, slowScript(), aisessiontest.Settings{})
	live := r.run(t, thread, "count")
	live.until(func(e event) bool { return e.str("type") == "TEXT_MESSAGE_CONTENT" })

	viewer := r.attach(t, "", 0)
	if code := r.status(t, "/api/assistant/run", runBody(thread, "interrupt"), nil); code != 409 {
		t.Errorf("a message while the turn runs: %d", code)
	}
	watch, owner := newPage(t), newPage(t)
	watch.apply(viewer.rest())
	owner.apply(live.seen)
	owner.apply(live.rest())
	if !strings.Contains(watch.transcript(), "agent: one two three four five") || watch.finished != 1 || owner.finished != 1 {
		t.Errorf("the viewer saw:\n%s", watch.transcript())
	}
	// After the turn the second tab may send.
	if code := r.status(t, "/api/assistant/run", runBody(thread, "again"), nil); code != 200 {
		t.Errorf("a message after the turn: %d", code)
	}
}

// A reader that does not read costs the host nothing: the turn runs to its
// end, and the stream is read from the transcript when the reader comes back.
func TestAssistantSlowReaderDoesNotBlockTheSession(t *testing.T) {
	steps := []acptest.Step{}
	for i := 0; i < 300; i++ {
		steps = append(steps, chunk(acp.UpdateAgentMessageChunk, strings.Repeat("x", 512)+" "))
	}
	r := newAssistantRig(t, &acptest.SessionScript{Steps: append(steps, acptest.Step{Stop: acp.StopEndTurn})}, aisessiontest.Settings{})
	slow := r.run(t, thread, "lots") // never read until the turn is over
	r.waitSession(t, "the turn to end while nobody reads", func(l []aisession.Session) bool {
		return len(l) == 1 && l[0].State == aisession.StateIdle && l[0].Turns == 1
	})
	p := newPage(t)
	p.apply(slow.rest())
	if p.finished != 1 || len(p.text) != 1 {
		t.Fatalf("finished %d, %d messages", p.finished, len(p.text))
	}
	var total int
	for _, id := range p.order {
		{
			total = len(p.text[id])
		}
	}
	if total != 300*513 {
		t.Errorf("the reader got %d bytes of text, want %d", total, 300*513)
	}
}

// The daemon stopping ends the session it hosts: the stream ends with an
// error, and the session is not left running.
func TestAssistantShutdownEndsTheSession(t *testing.T) {
	r := newAssistantRig(t, &acptest.SessionScript{Steps: []acptest.Step{chunk(acp.UpdateAgentMessageChunk, "working"), {Sleep: "24h"}, {Stop: acp.StopEndTurn}}}, aisessiontest.Settings{})
	s := r.run(t, thread, "go")
	s.until(func(e event) bool { return e.str("type") == "TEXT_MESSAGE_CONTENT" })
	r.c.Drain(t, 15*time.Second)
	rest := s.rest()
	if last := rest[len(rest)-1]; last.str("type") != "RUN_ERROR" {
		t.Fatalf("events %s", types(rest))
	}
	l := r.waitSession(t, "the session to end", func(l []aisession.Session) bool { return len(l) == 1 && l[0].State == aisession.StateEnded })
	if l[0].Code == "" {
		t.Errorf("ended with no code: %+v", l[0])
	}
}

func TestAssistantPermissionAskAnsweredByOption(t *testing.T) {
	ask := acptest.Step{Ask: &acptest.Ask{Permission: acptest.JSON(map[string]any{
		"toolCall": map[string]any{"toolCallId": "e1", "title": "Write src/a.txt", "kind": "edit", "status": "pending",
			"locations": []map[string]any{{"path": "{cwd}/src/a.txt"}}},
		"options": []map[string]any{
			{"optionId": "allow-once", "name": "Allow once", "kind": "allow_once"},
			{"optionId": "allow-always", "name": "Always allow", "kind": "allow_always"},
			{"optionId": "reject-once", "name": "Reject", "kind": "reject_once"},
		},
	})}}
	r := newAssistantRig(t, &acptest.SessionScript{Steps: []acptest.Step{
		chunk(acp.UpdateAgentMessageChunk, "Asking."), ask, chunk(acp.UpdateAgentMessageChunk, "Thanks."), {Stop: acp.StopEndTurn},
	}}, aisessiontest.Settings{})
	s := r.run(t, thread, "write it")
	askEv, before := s.untilCustom("agentflow.ask")
	if got := types(before); !strings.HasSuffix(got, "TEXT_MESSAGE_START TEXT_MESSAGE_CONTENT TEXT_MESSAGE_END CUSTOM:agentflow.ask") {
		t.Errorf("the open message ends before the ask: %s", got)
	}
	raw, _ := json.Marshal(askEv["value"])
	var v struct {
		AskID   string `json:"askId"`
		Title   string `json:"title"`
		Options []struct{ ID, Label, Kind string }
	}
	if err := json.Unmarshal(raw, &v); err != nil || !webui.AIAskRule.MatchString(v.AskID) || !strings.Contains(v.Title, "Write src/a.txt") {
		t.Fatalf("ask %s", raw)
	}
	if len(v.Options) != 2 || v.Options[0].ID != "allow-once" || v.Options[1].ID != "reject-once" {
		t.Errorf("options %s (allow always is never offered)", raw)
	}
	if strings.Contains(string(raw), "fingerprint") {
		t.Errorf("the page got the fingerprint: %s", raw)
	}
	// A page that reloads while the ask waits gets it again.
	again := r.attach(t, "", 0)
	if ev, _ := again.untilCustom("agentflow.ask"); ev.value()["askId"] != v.AskID {
		t.Errorf("the ask after a reload: %v", ev)
	}
	answer := func(option string) int {
		b, _ := json.Marshal(map[string]any{"threadId": thread, "askId": v.AskID, "option": option})
		return r.status(t, "/api/assistant/answer", string(b), nil)
	}
	if code := answer("allow-always"); code != 400 {
		t.Errorf("an option that was not offered: %d", code)
	}
	if code := answer("allow-once"); code != 202 {
		t.Fatalf("answer: %d", code)
	}
	if got := types(s.rest()); !strings.HasSuffix(got, "RUN_FINISHED") || !strings.Contains(got, "TEXT_MESSAGE_START") {
		t.Errorf("after the answer: %s", got)
	}
	if code := answer("allow-once"); code != 409 {
		t.Errorf("an answered ask: %d", code)
	}
}

func TestAssistantCancel(t *testing.T) {
	r := newAssistantRig(t, &acptest.SessionScript{Steps: []acptest.Step{
		chunk(acp.UpdateAgentMessageChunk, "Working slowly."), {Sleep: "24h"}, {Stop: acp.StopEndTurn},
	}}, aisessiontest.Settings{})
	s := r.run(t, thread, "take your time")
	s.until(func(e event) bool { return e.str("type") == "TEXT_MESSAGE_CONTENT" })
	if code := r.status(t, "/api/assistant/cancel", `{"threadId":"`+thread+`"}`, nil); code != 202 {
		t.Fatalf("cancel: %d", code)
	}
	rest := s.rest()
	last := rest[len(rest)-1]
	if last.str("type") != "RUN_ERROR" || last.str("code") != "cancelled" {
		t.Fatalf("events %s", types(rest))
	}
	if code := r.status(t, "/api/assistant/cancel", `{"threadId":"`+thread+`"}`, nil); code != 409 {
		t.Errorf("cancel of a finished chat: %d", code)
	}
}

// A refusal arrives as RUN_ERROR with agentflow's own code and fix.
func TestAssistantRefusalIsARunError(t *testing.T) {
	for name, c := range map[string]struct {
		probed, primary bool
		code            string
	}{
		"harness not ready": {false, false, aisession.RefuseNotReady},
	} {
		t.Run(name, func(t *testing.T) {
			r := newAssistantRigIn(t, happyScript(), aisessiontest.Settings{}, c.probed, c.primary)
			rest := r.run(t, thread, "say hi").rest()
			last := rest[len(rest)-1]
			if rest[0].str("type") != "RUN_STARTED" || last.str("type") != "RUN_ERROR" || last.str("code") != c.code {
				t.Fatalf("events %s %v", types(rest), rest)
			}
			if last.str("message") == "" {
				t.Errorf("no message: %v", last)
			}
			// The failed run releases the turn.
			if code := r.status(t, "/api/assistant/run", runBody(thread, "again"), nil); code != 200 {
				t.Errorf("a message after a refusal: %d", code)
			}
		})
	}
}

// The Assistant runs in the primary checkout on any branch (ADR "Assistant in
// the primary checkout"), with no card. The panel's context line says it is
// the main checkout and names the branch; a write still asks even when the
// person's own settings would allow it.
func TestAssistantRunsInThePrimaryCheckoutOnDevelopWithoutACard(t *testing.T) {
	ask := acptest.Step{Ask: &acptest.Ask{Permission: acptest.JSON(map[string]any{
		"toolCall": map[string]any{"toolCallId": "e1", "title": "Write src/a.txt", "kind": "edit", "status": "pending",
			"locations": []map[string]any{{"path": "{cwd}/src/a.txt"}}},
		"options": []map[string]any{
			{"optionId": "allow-once", "name": "Allow once", "kind": "allow_once"},
			{"optionId": "allow-always", "name": "Always allow", "kind": "allow_always"},
			{"optionId": "reject-once", "name": "Reject", "kind": "reject_once"},
		},
	})}}
	set := aisessiontest.Settings{Autonomy: config.Autonomy{Local: config.Auto, Remote: config.Auto,
		Actions: map[string]config.Level{aisession.ActionFSWrite: config.Auto, aisession.ActionRun: config.Confirm}}}
	r := newAssistantRigIn(t, &acptest.SessionScript{Steps: []acptest.Step{
		chunk(acp.UpdateAgentMessageChunk, "Asking."), ask, chunk(acp.UpdateAgentMessageChunk, "Thanks."), {Stop: acp.StopEndTurn},
	}}, set, true, true)
	if out, err := exec.Command("git", "-C", r.wt, "checkout", "-q", "-b", "develop").CombinedOutput(); err != nil {
		t.Fatalf("git checkout: %v: %s", err, out)
	}
	s := r.run(t, thread, "write it")
	ctxEv, _ := s.untilCustom("agentflow.context")
	if v := ctxEv.value(); v["primary"] != true || v["branch"] != "develop" {
		t.Fatalf("context %v", v)
	}
	askEv, _ := s.untilCustom("agentflow.ask")
	raw, _ := json.Marshal(askEv["value"])
	var a struct {
		AskID   string `json:"askId"`
		Options []struct{ ID string }
	}
	if err := json.Unmarshal(raw, &a); err != nil || len(a.Options) != 2 || a.Options[0].ID != "allow-once" || a.Options[1].ID != "reject-once" {
		t.Fatalf("ask %s (the write asks, and allow always is never offered)", raw)
	}
	b, _ := json.Marshal(map[string]any{"threadId": thread, "askId": a.AskID, "option": "allow-once"})
	if code := r.status(t, "/api/assistant/answer", string(b), nil); code != 202 {
		t.Fatalf("answer: %d", code)
	}
	if got := types(s.rest()); !strings.HasSuffix(got, "RUN_FINISHED") {
		t.Errorf("after the answer: %s", got)
	}
	l := r.sessions(t)
	if len(l) != 1 || l[0].Ceiling != aisession.CeilingConfirm || l[0].MCP {
		t.Errorf("the primary checkout's session: ceiling %q, agentflow tools %v", l[0].Ceiling, l[0].MCP)
	}
}

// A linked worktree still runs the Assistant, and its context says it is not
// the main checkout.
func TestAssistantInALinkedWorktreeIsNotPrimary(t *testing.T) {
	r := newAssistantRig(t, happyScript(), aisessiontest.Settings{})
	ctxEv, _ := r.run(t, thread, "say hi").untilCustom("agentflow.context")
	if v := ctxEv.value(); v["primary"] != false || v["branch"] != "task" {
		t.Errorf("context %v", v)
	}
}

// The person's message is the confirmation, and only for the console's
// Assistant: ai.run and ai.send from an agent, the CLI or any other caller
// still ask, and the console cannot send to a session that is not the chat's.
func TestEveryOtherCallerStillAsks(t *testing.T) {
	r := newAssistantRig(t, acptest.MultiTurn(), aisessiontest.Settings{AgentStart: true})
	ctx := context.Background()
	a, err := app.Open(ctx, r.wt, "repository-console")
	if err != nil {
		t.Fatal(err)
	}
	call := func(ctx context.Context, name, input, token string) command.JSONResult {
		cmd, ok := command.Default.Lookup(name)
		if !ok {
			t.Fatalf("no %s", name)
		}
		return cmd.(command.JSONCommand).InvokeJSON(ctx, command.NewInvoker(command.Options{}), a, []byte(input), token, command.Origin{Source: "test"})
	}
	input := `{"harness":"demo","prompt":"hello"}`
	for name, who := range map[string]aisession.Requester{
		"the terminal":                      {Kind: aisession.RequesterPerson, Surface: aisession.SurfaceTerminal, Client: "cli"},
		"the console, not as the Assistant": {Kind: aisession.RequesterPerson, Surface: aisession.SurfaceConsole, Client: "repository-console"},
	} {
		res := call(aisession.WithRequester(ctx, who), "ai.run", input, "")
		if p, ok := res.Value.(*app.Pending); res.Err != nil || !ok || p.Status != "needs_confirmation" || p.ConfirmToken == "" {
			t.Errorf("%s: ai.run answered %#v %v, want needs_confirmation", name, res.Value, res.Err)
		}
	}
	if l := r.sessions(t); len(l) != 0 {
		t.Fatalf("nothing was confirmed, yet %d sessions exist", len(l))
	}
	// The Assistant's own session, started through the route.
	r.run(t, thread, "start").rest()
	l := r.sessions(t)
	if len(l) != 1 {
		t.Fatalf("sessions %+v", l)
	}
	// The console without the Assistant's mark cannot send to it, as before.
	console := aisession.WithRequester(ctx, aisession.Requester{Kind: aisession.RequesterPerson, Surface: aisession.SurfaceConsole, Client: "repository-console"})
	res := call(console, "ai.send", `{"session":"`+string(l[0].ID)+`","prompt":"sneak"}`, "")
	if res.Err == nil || !strings.Contains(res.Err.Error(), "the console sends no free prompts") {
		t.Errorf("a console send with no Assistant mark: %v %#v", res.Err, res.Value)
	}
	// The mark for another chat finds no session.
	other := aisession.WithAssistant(console, "chat_some_other_chat")
	if res := call(other, "ai.send", `{"session":"`+string(l[0].ID)+`","prompt":"sneak"}`, ""); res.Err == nil {
		t.Errorf("another chat's mark sent a turn: %#v", res.Value)
	}
	// An agent's send to the Assistant's session asks, then is refused: an
	// agent sends only to a session an agent started.
	agent := aisession.WithRequester(ctx, aisession.Requester{Kind: aisession.RequesterAgent, Surface: aisession.SurfaceMCP, Client: "claude"})
	res = call(agent, "ai.send", `{"session":"`+string(l[0].ID)+`","prompt":"x"}`, "")
	if p, ok := res.Value.(*app.Pending); res.Err == nil && (!ok || p.Status != "needs_confirmation") {
		t.Errorf("an agent's send: %#v", res.Value)
	}
	if got := r.prompts(t); len(got) != 1 {
		t.Errorf("the harness got %q", got)
	}
}

func TestAssistantRejectsBadRequests(t *testing.T) {
	r := newAssistantRig(t, happyScript(), aisessiontest.Settings{})
	post := func(path, body string, h map[string]string) int {
		return r.status(t, path, body, h)
	}
	for name, c := range map[string]struct {
		body string
		h    map[string]string
		want int
	}{
		"thread id with a slash": {runBody("../etc/passwd", "hi"), nil, 400},
		"thread id too short":    {runBody("abc", "hi"), nil, 400},
		"no user message":        {`{"threadId":"` + thread + `","messages":[{"role":"assistant","content":"x"}]}`, nil, 400},
		"prompt over 4 KiB":      {runBody(thread, strings.Repeat("a", 5<<10)), nil, 400},
		"empty prompt":           {runBody(thread, "   "), nil, 400},
		"not json":               {`nope`, nil, 400},
		"oversized body":         {runBody(thread, strings.Repeat("a", 300<<10)), nil, 413},
		"no request header":      {runBody(thread, "hi"), map[string]string{"X-Agentflow-Request": ""}, 403},
		"another origin":         {runBody(thread, "hi"), map[string]string{"Origin": "http://evil.invalid"}, 403},
		"no origin":              {runBody(thread, "hi"), map[string]string{"Origin": ""}, 403},
		"no session":             {runBody(thread, "hi"), map[string]string{"Authorization": ""}, 401},
		"wrong content type":     {runBody(thread, "hi"), map[string]string{"Content-Type": "text/plain"}, 415},
	} {
		if got := post("/api/assistant/run", c.body, c.h); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
	for path, body := range map[string]string{
		"/api/assistant/attach": attachBody("abc", "", 0),
		"/api/assistant/answer": `{"threadId":"bad/id","askId":"ask_0123456789abcdef","option":"x"}`,
		"/api/assistant/cancel": `{"threadId":"x"}`,
		"/api/assistant/reset":  `{"threadId":"x"}`,
	} {
		if got := post(path, body, nil); got != 400 {
			t.Errorf("%s: %d", path, got)
		}
		if got := post(path, body, map[string]string{"X-Agentflow-Request": ""}); got != 403 {
			t.Errorf("%s without the request header: %d", path, got)
		}
	}
	if got := post("/api/assistant/attach", attachBody(thread, "", -1), nil); got != 400 {
		t.Errorf("a negative cursor: %d", got)
	}
	// There is no confirmation route any more.
	if got := post("/api/assistant/confirm", `{"threadId":"`+thread+`","confirmId":"cf_00000000000000000000000000000000","approve":true}`, nil); got != 404 && got != 405 {
		t.Errorf("the confirm route answers %d", got)
	}
	if l := r.sessions(t); len(l) != 0 {
		t.Errorf("a bad request started %d sessions", len(l))
	}
}

func TestAssistantHeartbeat(t *testing.T) {
	webui.SetAssistantHeartbeatForTest(t, 50*time.Millisecond)
	r := newAssistantRig(t, slowScript(), aisessiontest.Settings{})
	s := r.run(t, thread, "count")
	deadline := time.After(20 * time.Second)
	for {
		select {
		case l := <-s.lines:
			if strings.HasPrefix(l, ": ping") {
				return
			}
		case <-deadline:
			t.Fatal("no heartbeat while the turn runs")
		}
	}
}

// The session outlives the page: a stream that is closed does not cancel it,
// and it is still there for the next message.
func TestAssistantPageLeavingKeepsTheSession(t *testing.T) {
	r := newAssistantRig(t, &acptest.SessionScript{Steps: []acptest.Step{
		chunk(acp.UpdateAgentMessageChunk, "Working."), {Sleep: "700ms"}, chunk(acp.UpdateAgentMessageChunk, "Finished."), {Stop: acp.StopEndTurn},
	}}, aisessiontest.Settings{})
	s := r.run(t, thread, "go")
	s.until(func(e event) bool { return e.str("type") == "TEXT_MESSAGE_CONTENT" })
	s.resp.Body.Close()
	l := r.waitSession(t, "the turn to end", func(l []aisession.Session) bool {
		return len(l) == 1 && l[0].State == aisession.StateIdle && l[0].Turns == 1
	})
	if l[0].Code == aisession.CodeCancelled {
		t.Fatalf("leaving cancelled the session: %+v", l[0])
	}
}

// status posts a request and returns the status of its answer.
func (r *assistantRig) status(t *testing.T, path, body string, h map[string]string) int {
	t.Helper()
	resp := r.c.Post(t, path, body, h)
	resp.Body.Close()
	return resp.StatusCode
}
