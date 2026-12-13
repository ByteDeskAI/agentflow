package webui

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/assistant"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// The console's Assistant (docs/design/ui/assistant.md; ADR "Console
// assistant: AG-UI over an in-process ACP session", "Assistant in the primary
// checkout" and "Assistant keeps its memory"). A chat is one conversation for
// the checkout the console serves: its session of one harness is hosted in
// this process and takes a turn per message, and a chat whose session ended
// continues in a new one that remembers it. The routes below only speak HTTP.
// They sit behind the console's session, origin and request-header checks and
// start the session, send its turns, and answer and cancel it through the
// same commands as the rest of the console (ai.run, ai.resume, ai.send,
// ai.respond, ai.cancel), as a person at the console.
//
// The person typing and sending a message is the confirmation of the start:
// the route applies the confirmation ai.run and ai.send ask for as the person
// who sent it, and shows no card. Every write and command inside the session
// still asks the person.

const (
	// AssistantHarness is the one harness the Assistant runs.
	AssistantHarness = "claude-acp"
	// AIRunCommand is the Spec that starts the session.
	AIRunCommand = "ai.run"
	// AIResumeCommand continues the chat in a new session.
	AIResumeCommand = "ai.resume"
	// AISendCommand sends a turn to the chat's live session.
	AISendCommand = "ai.send"

	assistantMaxBody     = 256 << 10
	assistantCallTime    = 30 * time.Second
	assistantWriteTime   = 20 * time.Second
	assistantResetWait   = 8 * time.Second
	assistantFailedStart = "The assistant did not start."
)

// assistantHarness and assistantHeartbeat are variables for tests.
var (
	assistantHarness   = AssistantHarness
	assistantHeartbeat = 15 * time.Second
)

// AssistantBackend is what the daemon needs from the session layer and
// cannot import: internal/command/ops sets it (it imports this package).
type assistantBackend struct {
	// Host runs a started session until it ends.
	Host func(ctx context.Context, a *app.App, id aisession.ID, h aisession.HostOptions) (aisession.Session, error)
	// State reads a session.
	State func(ctx context.Context, a *app.App, id aisession.ID) (aisession.Session, error)
	// Items reads transcript items after since.
	Items func(ctx context.Context, a *app.App, id aisession.ID, since int64, max int) ([]aisession.Item, error)
	// Head is the newest session of the chat, false when there is none or
	// the chat was closed. Close closes it (a new chat).
	Head  func(ctx context.Context, a *app.App, chat string) (aisession.Session, bool, error)
	Close func(ctx context.Context, a *app.App, chat string) error
}

// AssistantBackend is set by internal/command/ops.
var AssistantBackend assistantBackend

var assistantRunIDRule = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// ---- hosts: the sessions this server runs, stopped when it exits ----

// assistantCount counts the hosted sessions and the starts on their way to
// one. It is a counter under a mutex, not a WaitGroup: a start may begin while
// a drain waits, which a WaitGroup does not allow.
type assistantCount struct {
	mu sync.Mutex
	n  int
}

func (c *assistantCount) add() func() {
	c.mu.Lock()
	c.n++
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		c.n--
		c.mu.Unlock()
	}
}

func (c *assistantCount) busy() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// drainAssistant ends every session this console hosts (a live session is
// cancelled with the server's context) and waits until each host and each
// start on its way has returned, so that nothing writes into the session home
// afterwards. It is what the daemon does as it stops with a live session, and
// what the tests' rig does before the test's directories are removed. It
// reports work that does not end within timeout.
func (s *server) drainAssistant(timeout time.Duration) error {
	s.chat()
	s.assistantStop()
	deadline := time.Now().Add(timeout)
	for s.assistantWork.busy() > 0 {
		if time.Now().After(deadline) {
			return fmt.Errorf("an Assistant chat did not end within %s", timeout)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

// drainAssistants drains every console of the daemon.
func (d *daemon) drainAssistants(timeout time.Duration) {
	d.mu.Lock()
	var servers []*server
	for _, ws := range d.live {
		servers = append(servers, ws.server)
	}
	d.mu.Unlock()
	for _, s := range servers {
		if err := s.drainAssistant(timeout); err != nil {
			fmt.Fprintln(os.Stderr, "agentflow:", err)
		}
	}
}

// startAssistantHost returns the context a hosted session runs under, a child
// of the server's, and what releases it.
func (s *server) startAssistantHost() (context.Context, func()) {
	ctx, cancel := context.WithCancel(s.assistantCtx)
	done := s.assistantWork.add()
	return ctx, func() { cancel(); done() }
}

// ---- the chat of this console ----

// chat is the console's one chat: the checkout it serves, whatever branch it
// is on.
func (s *server) chat() *assistant.Chat {
	s.assistantOnce.Do(func() {
		dir := s.repo.Dir
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			dir = r
		}
		s.assistantChat = assistant.NewChat(assistant.ThreadFor(dir))
		s.assistantCtx, s.assistantStop = context.WithCancel(context.Background())
	})
	return s.assistantChat
}

// assistantContext marks ctx as the Assistant's own call: a person at the
// console, for this chat. The chat ID is the daemon's, never the page's.
func (s *server) assistantContext(ctx context.Context) context.Context {
	return aisession.WithAssistant(consoleRequester(ctx), s.chat().ID)
}

// assistantRunInput is the part of AG-UI's RunAgentInput the console uses.
// Everything else (state, tools, context, forwardedProps) is ignored.
type assistantRunInput struct {
	ThreadID string `json:"threadId"`
	RunID    string `json:"runId"`
	// Since is the cursor of an attach: the sequence number of the last
	// transcript item the page has (the last agentflow.cursor event).
	Since int64 `json:"since"`
	// Session is the session the cursor belongs to (the last agentflow.session
	// event the page had).
	Session  string `json:"session"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
}

// prompt is the text of the last user message.
func (in assistantRunInput) prompt() string {
	for i := len(in.Messages) - 1; i >= 0; i-- {
		m := in.Messages[i]
		if m.Role != "user" {
			continue
		}
		var text string
		if json.Unmarshal(m.Content, &text) == nil {
			return strings.TrimSpace(text)
		}
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(m.Content, &parts) == nil {
			var b strings.Builder
			for _, p := range parts {
				if p.Type == "text" {
					b.WriteString(p.Text)
				}
			}
			return strings.TrimSpace(b.String())
		}
		return ""
	}
	return ""
}

func readAssistantBody(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != "application/json" {
		problem(w, http.StatusUnsupportedMediaType, "expected application/json")
		return false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		problem(w, http.StatusRequestEntityTooLarge, "request body too large")
		return false
	}
	// Unknown fields are fine: RunAgentInput carries more than the console uses.
	dec := json.NewDecoder(bytes.NewReader(raw))
	if dec.Decode(v) != nil {
		problem(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	if dec.Decode(&struct{}{}) != io.EOF {
		problem(w, http.StatusBadRequest, "expected a single request")
		return false
	}
	return true
}

func newRunID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "run_" + hex.EncodeToString(b)
}

// ---- the checkout ----

// assistantCheckout is where the console's checkout stands now, for the
// panel's context line: the branch, whether it is the primary checkout, and
// the harness. It sends no path.
func (s *server) assistantCheckout(ctx context.Context) assistant.CheckoutContext {
	c := assistant.CheckoutContext{Harness: assistantHarness}
	out, err := s.repo.Git(ctx, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	if f := strings.Fields(out); err == nil && len(f) == 2 {
		c.Primary = sameResolved(f[0], f[1])
	}
	c.Branch = aisession.SanitizeLine(s.repo.Branch(ctx), 100)
	c.Detached = c.Branch == ""
	if out, err := s.repo.Git(ctx, "rev-parse", "--short=7", "HEAD"); err == nil {
		c.Head = strings.TrimSpace(out)
	}
	return c
}

func sameResolved(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return ra == rb
}

// ---- calls as the person ----

// assistantCall runs command jc as the person at the console.
func (s *server) assistantCall(ctx context.Context, a *app.App, jc command.JSONCommand, input []byte, token string) command.JSONResult {
	ctx, cancel := context.WithTimeout(ctx, assistantCallTime)
	defer cancel()
	inv := command.NewInvoker(command.Options{Auditor: command.AuditLog{}})
	return jc.InvokeJSON(s.assistantContext(ctx), inv, a, input, token, command.Origin{Source: "daemon", Client: aiClient})
}

// assistantConfirmed runs a command whose gate asks the person to confirm it
// (ai.run, ai.resume, ai.send always do), as the person who sent the message:
// sending it is the confirmation. The command's gate, audit and refusals are
// unchanged; only the card is gone. A gate that did not ask, because the
// settings do not let the console do it, is a refusal.
func (s *server) assistantConfirmed(ctx context.Context, a *app.App, name string, input []byte) (any, error) {
	cmd, ok := aiCommands().Lookup(name)
	jc, isJSON := cmd.(command.JSONCommand)
	if !ok || !isJSON {
		return nil, errAssistantUnavailable
	}
	res := s.assistantCall(ctx, a, jc, input, "")
	if res.Err != nil {
		return nil, res.Err
	}
	p, pending := res.Value.(*app.Pending)
	if !pending {
		return res.Value, nil
	}
	if p.Status != "needs_confirmation" || p.ConfirmToken == "" {
		return nil, errAssistantRefused
	}
	// The person's own message is the confirmation. The token is applied at
	// once and never leaves this process.
	res = s.assistantCall(ctx, a, jc, input, p.ConfirmToken)
	if res.Err != nil {
		return nil, res.Err
	}
	return res.Value, nil
}

var (
	errAssistantUnavailable = errors.New("the assistant is not available in this build")
	errAssistantRefused     = errors.New("your autonomy settings do not let the console start the assistant")
)

// assistantFailure is the RUN_ERROR for an error of ai.run, ai.resume or
// ai.send: agentflow's own refusal code, message and fix.
func assistantFailure(err error) assistant.Event {
	var ref *aisession.Refusal
	switch {
	case errors.As(err, &ref):
		return assistant.Failed(ref.Code, ref.Message, ref.Fix)
	case errors.Is(err, errAssistantRefused):
		return assistant.Failed("refused", "Your autonomy settings do not let the console start the assistant.", "Run agentflow ai run in your own terminal.")
	case policy.ErrorCode(err) != "":
		return assistant.Failed("refused", "What the assistant would start changed since you sent the message, so nothing started.", "Send it again.")
	}
	fmt.Fprintln(os.Stderr, "agentflow: the console assistant failed to start a session")
	return assistant.Failed("error", assistantFailedStart, "Send it again.")
}

func refusalCode(err error) string {
	var ref *aisession.Refusal
	if errors.As(err, &ref) {
		return ref.Code
	}
	return ""
}

// ---- send a message ----

func (s *server) assistantRun(w http.ResponseWriter, r *http.Request) {
	var in assistantRunInput
	if !readAssistantBody(w, r, assistantMaxBody, &in) {
		return
	}
	prompt := in.prompt()
	if !assistant.ValidThread(in.ThreadID) || prompt == "" {
		problem(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(prompt) > aisession.MaxPrompt {
		// The Manager would cut it: the person sends exactly what runs.
		problem(w, http.StatusBadRequest, fmt.Sprintf("the message is longer than %d KiB", aisession.MaxPrompt>>10))
		return
	}
	runID := in.RunID
	if !assistantRunIDRule.MatchString(runID) {
		runID = newRunID()
	}
	if AssistantBackend.Host == nil {
		problem(w, http.StatusServiceUnavailable, "the Assistant is not available in this build")
		return
	}
	if !allowAI(s, aiNow()) {
		problem(w, http.StatusTooManyRequests, "too many requests: wait a minute")
		return
	}
	chat := s.chat()
	seq, err := chat.BeginTurn()
	if errors.Is(err, assistant.ErrBusy) {
		problem(w, http.StatusConflict, "this chat is already running a turn")
		return
	}
	sub, err := chat.Subscribe()
	if err != nil {
		chat.Finish(seq, assistant.Outcome{})
		problem(w, http.StatusTooManyRequests, "too many open streams on this chat")
		return
	}
	defer sub.Close()
	// The cursor before the message: the stream shows what comes after it.
	// It counts for the session that runs now: a message that starts a new
	// session is followed from that session's start.
	sinceSess, since := chat.Session(), chat.LastSeq()
	released := s.assistantWork.add()
	go func() { defer released(); s.assistantDispatch(chat, seq, prompt) }()
	st := &assistantStream{s: s, chat: chat, sub: sub, thread: in.ThreadID, runID: runID, seq: seq, since: since, pageSession: sinceSess}
	st.serve(w, r)
}

// assistantDispatch gets the message to a session: a turn on the live one, a
// new session that continues the chat, or a new chat. It runs beyond the
// request; a failure ends the run with the refusal.
func (s *server) assistantDispatch(chat *assistant.Chat, seq int, prompt string) {
	ctx := s.assistantContext(context.Background())
	fail := func(err error) {
		e := assistantFailure(err)
		chat.Finish(seq, assistant.Outcome{Err: &e})
	}
	a, err := app.Open(ctx, s.repo.Dir, aiClient)
	if err != nil {
		e := assistant.Failed("error", "The assistant could not open the repository.", "")
		chat.Finish(seq, assistant.Outcome{Err: &e})
		return
	}
	if live := chat.Session(); live != "" {
		in, _ := json.Marshal(map[string]string{"session": live, "prompt": prompt})
		_, err := s.assistantConfirmed(ctx, a, AISendCommand, in)
		switch {
		case err == nil:
			return // the host runs the turn and reports its end
		case refusalCode(err) == aisession.RefuseLimitTurns || refusalCode(err) == aisession.AnswerNotFound:
			// The session used its turns, or ended while the message was on
			// its way: the chat goes on in a new one that remembers it.
			s.assistantEnd(ctx, a, chat, live)
		default:
			fail(err)
			return
		}
	}
	head, ok, err := AssistantBackend.Head(ctx, a, chat.ID)
	if err != nil {
		fail(err)
		return
	}
	var (
		out  any
		name = AIRunCommand
		in   []byte
	)
	switch {
	case ok && head.State == aisession.StateEnded:
		name = AIResumeCommand
		in, _ = json.Marshal(map[string]string{"session": string(head.ID), "prompt": prompt})
	case ok:
		// A session of this chat that this process does not host: a daemon
		// that stopped keeps its heartbeat for a moment.
		e := assistant.Failed("limit_worktree", "The chat's earlier session is still ending.", "Send the message again in a moment.")
		chat.Finish(seq, assistant.Outcome{Err: &e})
		return
	default:
		in, _ = json.Marshal(map[string]string{"harness": assistantHarness, "prompt": prompt})
	}
	if out, err = s.assistantConfirmed(ctx, a, name, in); err != nil {
		fail(err)
		return
	}
	started, isRun := out.(app.AIRunResult)
	if !isRun {
		fail(errors.New("the assistant did not start"))
		return
	}
	chat.SetSession(string(started.Session))
	hostCtx, release := s.startAssistantHost() // registered before this call returns, so a shutdown waits for it
	go s.assistantHost(hostCtx, release, chat, a, started.Session)
}

// assistantEnd ends the chat's live session and waits for its host to leave.
func (s *server) assistantEnd(ctx context.Context, a *app.App, chat *assistant.Chat, session string) {
	if cmd, ok := aiCommands().Lookup(AICancelCommand); ok {
		if jc, isJSON := cmd.(command.JSONCommand); isJSON {
			in, _ := json.Marshal(aiCancelRequest{Session: session})
			_ = s.assistantCall(ctx, a, jc, in, "")
		}
	}
	deadline := time.Now().Add(assistantResetWait)
	for chat.Session() == session && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
}

// turnOutcome is how a turn's end code ends its run: the turn ended (the
// harness's stop reasons), or the run failed (cancelled, a limit, the
// harness went away).
func turnOutcome(turn int, code string, usage *assistant.Usage) assistant.Outcome {
	o := assistant.Outcome{Turn: turn, Code: code, Usage: usage}
	switch {
	case code == aisession.CodeEndTurn, code == string(acp.StopMaxTokens), code == string(acp.StopMaxTurnRequests), code == string(acp.StopRefusal):
	case code == aisession.CodeCancelled:
		e := assistant.Failed("cancelled", "The session was cancelled.", "")
		o.Err = &e
	case strings.HasPrefix(code, "limit_"):
		e := assistant.Failed(code, "The session reached a limit and ended.", "")
		o.Err = &e
	default:
		e := assistant.Failed(orCode(code), "The session ended before the turn did.", "")
		o.Err = &e
	}
	return o
}

func orCode(c string) string {
	if c == "" {
		return "error"
	}
	return c
}

func usageOf(u *aisession.Usage) *assistant.Usage {
	if u == nil {
		return nil
	}
	return &assistant.Usage{Used: u.Used, Size: u.Size, CostAmount: u.CostAmount, CostCurrency: u.CostCurrency}
}

// assistantHost hosts the session until it ends: the whole life of the chat's
// session, over many turns. It reports each turn's end and wakes the streams
// when the transcript grows.
func (s *server) assistantHost(ctx context.Context, release func(), chat *assistant.Chat, a *app.App, id aisession.ID) {
	defer release()
	// Streams that follow wait for outcome of the turn that runs; the host
	// gives it when the turn ends.
	sess, err := AssistantBackend.Host(ctx, a, id, aisession.HostOptions{
		Mode: aisession.HostForeground,
		OnItems: func(items []aisession.Item) {
			if n := len(items); n > 0 {
				chat.NoteSeq(items[n-1].Seq)
			}
			chat.Wake()
		},
		OnAsk: func(rec aisession.AskRecord) { chat.AddAsk(assistant.NewAsk(rec)) },
		OnTurn: func(turn int, code string) {
			var usage *assistant.Usage
			if AssistantBackend.State != nil {
				if st, err := AssistantBackend.State(context.WithoutCancel(ctx), a, id); err == nil {
					usage = usageOf(st.Usage)
				}
			}
			if running, seq := chat.Running(); running {
				chat.Finish(seq, turnOutcome(turn, code, usage))
			}
		},
	})
	chat.EndSession(string(id))
	if running, seq := chat.Running(); running {
		// The session ended before a turn did (it never got going).
		o := turnOutcome(0, orCode(sess.Code), nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, "agentflow: the console assistant's session failed")
			e := assistant.Failed("error", "The session stopped unexpectedly.", "")
			o.Err = &e
		}
		if o.Err == nil {
			e := assistant.Failed(orCode(sess.Code), "The session ended before the turn did.", "")
			o.Err = &e
		}
		chat.Finish(seq, o)
	}
}

// ---- the stream ----

// assistantStream writes one stream: a run (after a message) or an attach.
// It reads the transcript on each wake-up, so it never holds more than a
// batch, never blocks the host, and a reader that stops reading costs only
// its own connection.
type assistantStream struct {
	s      *server
	chat   *assistant.Chat
	sub    *assistant.Sub
	thread string
	runID  string
	// seq is the run whose end this stream waits for; 0 for an attach that
	// finds nothing running.
	seq int
	// since: a run starts after it (the cursor before the message); an
	// attach continues after it, or shows the history when it is 0 and
	// history is set.
	since int64
	// pageSession is the session that since belongs to: the one the page
	// was attached to, or the one that ran when the message was sent.
	pageSession string
	attach      bool

	w        http.ResponseWriter
	rc       *http.ResponseController
	tail     *assistant.Tail
	tailSess string
	sent     map[string]bool
	a        *app.App
	ctx      context.Context
}

func (st *assistantStream) serve(w http.ResponseWriter, r *http.Request) {
	st.w, st.ctx = w, r.Context()
	st.rc = http.NewResponseController(w)
	_ = st.rc.SetReadDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	st.sent = map[string]bool{}
	a, err := app.Open(st.ctx, st.s.repo.Dir, aiClient)
	if err != nil {
		_ = st.write(frame(0, assistant.Started(st.thread, st.runID)), frame(0, assistant.Failed("error", "The assistant could not open the repository.", "")))
		return
	}
	st.a = a
	if st.write(frame(0, assistant.Started(st.thread, st.runID)), frame(0, assistant.Context(st.s.assistantCheckout(st.ctx)))) != nil {
		return
	}
	ping := time.NewTicker(assistantHeartbeat)
	defer ping.Stop()
	for {
		done, err := st.step()
		if err != nil || done {
			return
		}
		for waiting := true; waiting; {
			select {
			case <-st.sub.C:
				waiting = false
			case <-ping.C:
				_ = st.rc.SetWriteDeadline(time.Now().Add(assistantWriteTime))
				if _, err := io.WriteString(w, ": ping\n\n"); err != nil || st.rc.Flush() != nil {
					return
				}
			case <-st.ctx.Done():
				return
			}
		}
	}
}

func frame(id int64, e assistant.Event) assistant.Frame { return assistant.Frame{ID: id, Event: e} }

// write sends frames and flushes them, under a deadline: a reader that does
// not read is dropped, and attaches again with its cursor.
func (st *assistantStream) write(fs ...assistant.Frame) error {
	if len(fs) == 0 {
		return nil
	}
	_ = st.rc.SetWriteDeadline(time.Now().Add(assistantWriteTime))
	var b bytes.Buffer
	for _, f := range fs {
		if f.ID > 0 {
			fmt.Fprintf(&b, "id: %d\n", f.ID)
		}
		fmt.Fprintf(&b, "data: %s\n\n", f.Event.JSON())
	}
	if _, err := st.w.Write(b.Bytes()); err != nil {
		return err
	}
	return st.rc.Flush()
}

// step brings the stream up to date: the items the transcript got, the
// requests that wait and, when the run it follows ended, its end. It reports
// whether the stream is over.
func (st *assistantStream) step() (bool, error) {
	// The outcome is read before the transcript, so every item of the turn
	// that ended is read before its end is told.
	var (
		o    assistant.Outcome
		done bool
	)
	if st.seq != 0 {
		o, done = st.chat.Outcome(st.seq)
	}
	if err := st.syncTail(); err != nil {
		return true, err
	}
	if st.tail != nil {
		fs, err := st.tail.Drain()
		if err != nil {
			_ = st.write(frame(st.tail.Cursor(), assistant.Failed("error", "The transcript could not be read.", "")))
			return true, err
		}
		if err := st.write(fs...); err != nil {
			return true, err
		}
		for _, ask := range st.chat.OpenAsks() {
			if st.sent[ask.ID] {
				continue
			}
			st.sent[ask.ID] = true
			if err := st.write(st.tail.Ask(ask)...); err != nil {
				return true, err
			}
		}
	}
	if st.seq == 0 || !done {
		if st.seq == 0 {
			return true, st.finish(assistant.Outcome{Code: "idle"})
		}
		return false, nil
	}
	return true, st.finish(o)
}

// syncTail follows the session the chat has now: the first tail starts where
// the stream does, one for a later session at its start.
func (st *assistantStream) syncTail() error {
	sess := st.chat.Session()
	if sess == "" && st.tail == nil && st.attach {
		// Nothing runs here: the history of the chat's last session.
		if head, ok, err := AssistantBackend.Head(st.ctx, st.a, st.chat.ID); err == nil && ok {
			sess = string(head.ID)
		}
	}
	if sess == "" || sess == st.tailSess {
		return nil
	}
	var fs []assistant.Frame
	if st.tail != nil {
		fs = append(fs, st.tail.Finish()...)
		fs = append(fs, frame(st.tail.Cursor(), assistant.Session(st.tailSess, "ended")))
	}
	first := st.tail == nil
	id := aisession.ID(sess)
	load := func(since int64, max int) ([]aisession.Item, error) {
		return AssistantBackend.Items(st.ctx, st.a, id, since, max)
	}
	st.tail = assistant.NewTail(shortSession(sess), st.attach, load)
	st.tailSess = sess
	if first {
		switch {
		case st.attach && st.since > 0 && st.pageSession == sess:
			more, err := st.tail.Start(st.since)
			if err != nil {
				return err
			}
			fs = append(fs, more...)
		case st.attach:
			if st.since > 0 {
				// The page's cursor belongs to another session: what it
				// has is replaced by this one's history.
				fs = append(fs, frame(0, assistant.ClearMessages()))
			}
			more, err := st.tail.StartHistory()
			if err != nil {
				return err
			}
			fs = append(fs, more...)
		case st.since > 0 && st.pageSession == sess:
			// A turn on the session that was already running: after the
			// cursor the message was sent at (nothing is shown before it,
			// and the page has closed every message).
			if err := st.tail.StartAfter(st.since); err != nil {
				return err
			}
		}
	}
	state := "ended"
	if st.chat.Session() == sess {
		state = "running"
	}
	fs = append(fs, frame(st.tail.Cursor(), assistant.Session(sess, state)))
	return st.write(fs...)
}

// shortSession prefixes the IDs of a session's messages: the same for every
// stream of the session, different from every other session's.
func shortSession(id string) string {
	id = strings.TrimPrefix(id, "ais_")
	if len(id) > 8 {
		id = id[:8]
	}
	return "s" + id
}

// finish ends the stream: the message that is open, the session when it
// ended, and the run's end.
func (st *assistantStream) finish(o assistant.Outcome) error {
	var fs []assistant.Frame
	var cursor int64
	if st.tail != nil {
		fs = append(fs, st.tail.Finish()...)
		cursor = st.tail.Cursor()
		if st.chat.Session() == "" && st.tailSess != "" && !st.attach {
			fs = append(fs, frame(cursor, assistant.Session(st.tailSess, "ended")))
		}
	}
	if o.Err != nil {
		fs = append(fs, frame(cursor, *o.Err))
	} else {
		fs = append(fs, frame(cursor, assistant.FinishedWith(st.thread, st.runID, assistant.TurnResult{Turn: o.Turn, StopReason: o.Code, Usage: o.Usage})))
	}
	return st.write(fs...)
}

// ---- attach ----

// assistantAttach attaches a page to the chat: it sends what the page missed
// (the whole recent history for a page that has nothing, the items after its
// cursor for one that lost the stream), then follows the turn that runs, and
// ends with that turn's end, or at once when nothing runs.
func (s *server) assistantAttach(w http.ResponseWriter, r *http.Request) {
	var in assistantRunInput
	if !readAssistantBody(w, r, 16<<10, &in) {
		return
	}
	if !assistant.ValidThread(in.ThreadID) || in.Since < 0 {
		problem(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if in.Since == 0 {
		if h := r.Header.Get("Last-Event-ID"); h != "" {
			var n int64
			if _, err := fmt.Sscanf(h, "%d", &n); err == nil && n > 0 {
				in.Since = n
			}
		}
	}
	runID := in.RunID
	if !assistantRunIDRule.MatchString(runID) {
		runID = newRunID()
	}
	if !allowAI(s, aiNow()) {
		problem(w, http.StatusTooManyRequests, "too many requests: wait a minute")
		return
	}
	chat := s.chat()
	sub, err := chat.Subscribe()
	if err != nil {
		problem(w, http.StatusTooManyRequests, "too many open streams on this chat")
		return
	}
	defer sub.Close()
	running, seq := chat.Running()
	if !running {
		seq = 0
	}
	st := &assistantStream{s: s, chat: chat, sub: sub, thread: in.ThreadID, runID: runID, seq: seq, since: in.Since, pageSession: in.Session, attach: true}
	st.serve(w, r)
}

// ---- the chat's state ----

type assistantChatInfo struct {
	ThreadID string `json:"threadId"`
	assistant.CheckoutContext
	// Session is the live session, "" when none runs.
	Session string `json:"session"`
	// Running says a turn is in progress.
	Running bool `json:"running"`
	// Ended says an earlier session of the chat exists: the next message
	// continues it in a new one.
	Continues bool `json:"continues"`
}

func (s *server) assistantInfo(w http.ResponseWriter, r *http.Request) {
	chat := s.chat()
	running, _ := chat.Running()
	info := assistantChatInfo{ThreadID: chat.ID, CheckoutContext: s.assistantCheckout(r.Context()), Session: chat.Session(), Running: running}
	if a, err := app.Open(r.Context(), s.repo.Dir, aiClient); err == nil && AssistantBackend.Head != nil {
		if _, ok, err := AssistantBackend.Head(s.assistantContext(r.Context()), a, chat.ID); err == nil {
			info.Continues = ok
		}
	}
	reply(w, http.StatusOK, info)
}

// ---- answers, cancel, new chat ----

type assistantAnswerRequest struct {
	ThreadID string `json:"threadId"`
	AskID    string `json:"askId"`
	Option   string `json:"option"`
}

func (s *server) assistantAnswer(w http.ResponseWriter, r *http.Request) {
	var in assistantAnswerRequest
	if !readHarnessBody(w, r, &in) {
		return
	}
	if !assistant.ValidThread(in.ThreadID) || !aiAskRule.MatchString(in.AskID) || in.Option == "" || len(in.Option) > 128 {
		problem(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !allowAI(s, aiNow()) {
		problem(w, http.StatusTooManyRequests, "too many requests: wait a minute")
		return
	}
	chat := s.chat()
	ask, ok := chat.Ask(in.AskID)
	session := chat.Session()
	if !ok || session == "" {
		problem(w, http.StatusConflict, "this request is no longer waiting")
		return
	}
	decision, ok := ask.Decide(in.Option)
	if !ok {
		problem(w, http.StatusBadRequest, "invalid request body")
		return
	}
	// The fingerprint never left this process: the page answers by option.
	input, _ := json.Marshal(aiRespondRequest{Session: session, Ask: ask.ID, Decision: decision, Fingerprint: ask.Fingerprint})
	if s.assistantSimple(w, r, AIRespondCommand, input) {
		chat.CloseAsk(ask.ID)
	}
}

type assistantCancelRequest struct {
	ThreadID string `json:"threadId"`
}

func (s *server) assistantCancel(w http.ResponseWriter, r *http.Request) {
	var in assistantCancelRequest
	if !readHarnessBody(w, r, &in) {
		return
	}
	if !assistant.ValidThread(in.ThreadID) {
		problem(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !allowAI(s, aiNow()) {
		problem(w, http.StatusTooManyRequests, "too many requests: wait a minute")
		return
	}
	chat := s.chat()
	session := chat.Session()
	if running, _ := chat.Running(); !running || session == "" {
		problem(w, http.StatusConflict, "nothing is running in this chat")
		return
	}
	input, _ := json.Marshal(aiCancelRequest{Session: session})
	s.assistantSimple(w, r, AICancelCommand, input)
}

// assistantReset is a new chat: the session ends and the next message starts
// one that remembers nothing.
func (s *server) assistantReset(w http.ResponseWriter, r *http.Request) {
	var in assistantCancelRequest
	if !readHarnessBody(w, r, &in) {
		return
	}
	if !assistant.ValidThread(in.ThreadID) {
		problem(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !allowAI(s, aiNow()) {
		problem(w, http.StatusTooManyRequests, "too many requests: wait a minute")
		return
	}
	if AssistantBackend.Close == nil {
		problem(w, http.StatusServiceUnavailable, "the Assistant is not available in this build")
		return
	}
	ctx := s.assistantContext(context.WithoutCancel(r.Context()))
	a, err := app.Open(ctx, s.repo.Dir, aiClient)
	if err != nil {
		problem(w, http.StatusServiceUnavailable, "cannot open the repository")
		return
	}
	chat := s.chat()
	if err := AssistantBackend.Close(ctx, a, chat.ID); err != nil {
		fmt.Fprintln(os.Stderr, "agentflow: the console assistant could not close its chat")
	}
	if session := chat.Session(); session != "" {
		s.assistantEnd(ctx, a, chat, session)
	}
	reply(w, http.StatusAccepted, struct{}{})
}

// assistantSimple runs an ai.respond or ai.cancel for the chat's session and
// answers 202: the result arrives over the stream. It reports whether the
// command ran without an error.
func (s *server) assistantSimple(w http.ResponseWriter, r *http.Request, name string, input []byte) bool {
	cmd, ok := aiCommands().Lookup(name)
	jc, isJSON := cmd.(command.JSONCommand)
	if !ok || !isJSON {
		problem(w, http.StatusServiceUnavailable, "the Assistant is not available in this build")
		return false
	}
	ctx := context.WithoutCancel(r.Context())
	a, err := app.Open(ctx, s.repo.Dir, aiClient)
	if err != nil {
		problem(w, http.StatusServiceUnavailable, "cannot open the repository")
		return false
	}
	failed := false
	if res := s.assistantCall(ctx, a, jc, input, ""); res.Err != nil && !errors.Is(res.Err, context.Canceled) {
		fmt.Fprintf(os.Stderr, "agentflow: %s from the console assistant failed\n", name)
		failed = true
	}
	reply(w, http.StatusAccepted, struct{}{})
	return !failed
}
