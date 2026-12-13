package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/policy"
)

type commanderRun struct {
	ID, Title string
	Workers   []struct{ ID, Name string }
	Requests  []struct {
		ID, Question, Status string
		WorkerID             string `json:"worker_id"`
	}
}

var errCommanderDenied = errors.New("request denied by Agent Commander for the current identity")

func commanderSocket() string {
	socket := os.Getenv("AGENT_COMMANDER_SOCKET")
	if socket == "" {
		state := os.Getenv("AGENT_COMMANDER_HOME")
		if state == "" {
			base, err := os.UserConfigDir()
			if err != nil {
				return ""
			}
			state = filepath.Join(base, "Agent Commander")
		}
		socket = filepath.Join(state, "service.sock")
	}
	absolute, _ := filepath.Abs(socket)
	return absolute
}

// commanderStall bounds each wait on the Agent Commander service: to
// connect, for the response headers, and for each read or write of a
// body. It is not a bound on the whole exchange: the run list carries
// every worktree's transcripts and can take long to stream on a busy
// machine, though it keeps arriving (#193). Callers bound the whole
// exchange with ctx where a person waits on it. Tests shorten it.
var commanderStall = 15 * time.Second

// commanderExchange bounds a console request's whole exchange with Agent
// Commander: the activity list, or a reply with the list it checks first.
const commanderExchange = 20 * time.Second

// stallConn gives every read and write its own commanderStall deadline,
// so a service that stops sending ends the request, and one that keeps
// sending does not.
type stallConn struct {
	net.Conn
	stall time.Duration
}

func (c stallConn) Read(p []byte) (int, error) {
	if err := c.SetReadDeadline(time.Now().Add(c.stall)); err != nil {
		return 0, err
	}
	return c.Conn.Read(p)
}

func (c stallConn) Write(p []byte) (int, error) {
	if err := c.SetWriteDeadline(time.Now().Add(c.stall)); err != nil {
		return 0, err
	}
	return c.Conn.Write(p)
}

func (caller commanderBinding) request(ctx context.Context, method, path string, input any, readResponse func(*json.Decoder) error) error {
	socket := caller.Socket
	if !filepath.IsAbs(socket) {
		return errors.New("expected an absolute Agent Commander socket path")
	}
	stall := commanderStall
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := (&net.Dialer{Timeout: stall}).DialContext(ctx, "unix", socket)
			if err != nil {
				return nil, err
			}
			return stallConn{Conn: conn, stall: stall}, nil
		},
		ResponseHeaderTimeout: stall,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://commander"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if caller.Token != "" {
		req.Header.Set("Authorization", "Bearer "+caller.Token)
	}
	resp, err := client.Do(req)
	if err != nil {
		// net.OpError includes the private socket path. Keep it out of activity
		// responses and preserve the normal absent-service state.
		if errors.Is(err, os.ErrNotExist) {
			return os.ErrNotExist
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("could not connect to the Agent Commander service")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("%w (HTTP %d)", errCommanderDenied, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected Agent Commander response: HTTP %d", resp.StatusCode)
	}
	decoder := json.NewDecoder(resp.Body)
	if err := readResponse(decoder); err != nil {
		return commanderReadError(ctx, err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("unexpected trailing data in Agent Commander response")
	}
	return nil
}

// commanderReadError replaces an error from reading the response body
// that came from the connection: a net.OpError includes the private socket
// path, which must stay out of activity responses.
func commanderReadError(ctx context.Context, err error) error {
	var op *net.OpError
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, os.ErrDeadlineExceeded):
		return errors.New("the Agent Commander service stopped sending its response")
	case errors.As(err, &op):
		return errors.New("lost the connection to the Agent Commander service")
	}
	return err
}

// Agent Commander includes historical transcripts for every worktree in the
// run list. Decode one run at a time and only allocate worker and question
// records for a matching worktree. The order of fields within a run can vary.
type commanderInbox struct {
	root  os.FileInfo
	items []item
}

func (inbox *commanderInbox) UnmarshalJSON(data []byte) error {
	var scope struct{ Path string }
	if err := json.Unmarshal(data, &scope); err != nil {
		return err
	}
	if !filepath.IsAbs(scope.Path) {
		return nil
	}
	ri, err := os.Stat(scope.Path)
	if err != nil || !os.SameFile(inbox.root, ri) {
		return nil
	}
	var run commanderRun
	if err := json.Unmarshal(data, &run); err != nil {
		return err
	}
	for _, q := range run.Requests {
		if q.Status != "pending" {
			continue
		}
		name := run.Title
		for _, w := range run.Workers {
			if w.ID == q.WorkerID {
				name = w.Name
				break
			}
		}
		inbox.items = append(inbox.items, item{Title: "Waiting for your reply · " + name, Detail: q.Question, Run: run.ID, Request: q.ID})
	}
	return nil
}

func (inbox *commanderInbox) read(decoder *json.Decoder) error {
	// Stream the runs array and tolerate additional envelope metadata.
	expect := func(want json.Delim) error {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		if token != want {
			return errors.New("unexpected Agent Commander run-list format")
		}
		return nil
	}
	if err := expect('{'); err != nil {
		return err
	}
	found := false
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return err
		}
		if key != "runs" {
			var ignored json.RawMessage
			if err := decoder.Decode(&ignored); err != nil {
				return err
			}
			continue
		}
		if found {
			return errors.New("duplicate Agent Commander run list")
		}
		found = true
		if err := expect('['); err != nil {
			return err
		}
		for decoder.More() {
			if err := decoder.Decode(inbox); err != nil {
				return err
			}
		}
		if err := expect(']'); err != nil {
			return err
		}
	}
	if !found {
		return errors.New("missing Agent Commander run list")
	}
	return expect('}')
}

func (caller commanderBinding) activity(ctx context.Context, root string) ([]item, bool, error) {
	active, err := os.Stat(root)
	if err != nil {
		return nil, false, err
	}
	inbox := commanderInbox{root: active, items: []item{}}
	err = caller.request(ctx, http.MethodGet, "/v1/runs", nil, inbox.read)
	if errors.Is(err, os.ErrNotExist) {
		return []item{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return inbox.items, true, nil
}

func (s *server) replyToWorker(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Run      string `json:"run_id"`
		Request  string `json:"request_id"`
		Answer   string `json:"answer"`
		Approval string `json:"approval,omitempty"`
	}
	if !read(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Answer) == "" || len(in.Answer) > 65536 {
		problem(w, 422, "enter an answer of up to 64 KB")
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	caller, scope := s.commanderFor(r)
	if scope == "" {
		reply(w, http.StatusForbidden, map[string]any{"error": commanderReconnect, "commander_reconnect": true})
		return
	}
	// A person waits on this, and other writes wait on writeMu: bound the
	// whole exchange with Agent Commander, as the activity handler does.
	ctx, cancel := context.WithTimeout(r.Context(), commanderExchange)
	defer cancel()
	items, _, err := caller.activity(ctx, s.repo.Dir)
	if errors.Is(err, errCommanderDenied) {
		problem(w, 403, err.Error())
		return
	}
	if err != nil {
		problem(w, 503, "Agent Commander is unavailable")
		return
	}
	var selected *item
	for i := range items {
		if items[i].Request != "" && items[i].Request == in.Request && items[i].Run == in.Run {
			selected = &items[i]
			break
		}
	}
	if selected == nil {
		problem(w, 409, "this request is no longer pending in the current worktree")
		return
	}
	payload := struct{ Root, Socket, Scope, Run, Request, Question, Answer string }{s.repo.Dir, caller.Socket, scope, in.Run, in.Request, selected.Detail, in.Answer}
	d, err := s.checkGate(r.Context(), policy.Local, "console.reply", payload, in.Approval)
	if err != nil {
		problem(w, 409, err.Error())
		return
	}
	if d.Outcome == policy.SuggestOnly {
		problem(w, 403, d.Reason)
		return
	}
	if d.Outcome != policy.Proceed {
		reply(w, 200, map[string]any{"approval": d.Token, "reason": d.Reason, "policy": d.Policy, "request": d.Approval})
		return
	}
	var result struct{ ID, Status, Answer string }
	err = caller.request(ctx, http.MethodPost, "/v1/requests/"+url.PathEscape(in.Request)+"/reply", map[string]string{"answer": in.Answer}, func(decoder *json.Decoder) error {
		return decoder.Decode(&result)
	})
	if errors.Is(err, errCommanderDenied) {
		s.gate.Audit(policy.Local, "console.reply", payload, "denied")
		problem(w, 403, err.Error())
		return
	}
	if err != nil || result.ID != in.Request || result.Status != "answered" || result.Answer != in.Answer {
		s.gate.Audit(policy.Local, "console.reply", payload, "unverified")
		problem(w, 409, "reply outcome is unverified; refresh activity before retrying")
		return
	}
	s.gate.Audit(policy.Local, "console.reply", payload, "answered")
	reply(w, 200, map[string]string{"state": "answered"})
}
