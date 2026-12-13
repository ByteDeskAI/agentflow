package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sync"
	"time"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/harness"
	"github.com/Helms-AI/agentflow/internal/watch"
)

// Installing a harness from the Harnesses page (ADR "Harness fixes a
// person runs"). Three requests, behind the console's session, origin and
// request-header checks (server.handler), each answered without harness
// data: what happens arrives over the stream, in the harnesses state.
//
//   - POST /api/harnesses/fix {id, command} starts the install of one
//     harness. command is the line the page showed; the ai.harnesses.fix
//     command refuses when it is not what would run. The request chooses
//     nothing else: the program and the package come from the pinned
//     registry copy. One install runs at a time in the daemon (409).
//   - POST /api/harnesses/fix/cancel stops the running install.
//   - POST /api/harnesses/fix/dismiss forgets an ended install's report.
//
// The install runs as the person who pressed Install (personProbeContext)
// under the daemon's Detector, through an Invoker, so it is audited like
// the command line's. Its output is kept in the daemon's memory only, the
// newest harnessFixLines lines, and never enters an event.

const (
	// HarnessFixCommand is the Spec the install endpoint invokes.
	HarnessFixCommand = "ai.harnesses.fix"
	harnessFixLines   = 400
	// harnessFixOutputEvery spaces the harness.fix.output events.
	harnessFixOutputEvery = 250 * time.Millisecond
)

// HarnessFixState is the install the Harnesses page shows: the running
// one, or the last that ended until the person dismisses it.
type HarnessFixState struct {
	Harness string `json:"harness"`
	// Kind is harness.FixInstall or harness.FixSignIn.
	Kind string `json:"kind"`
	// Command is the command line that runs, as the person saw it.
	Command string `json:"command"`
	// Status is running, installed, failed or cancelled.
	Status   string `json:"status"`
	Code     string `json:"code,omitempty"`
	ExitCode int    `json:"exit_code"`
	// Message is agentflow's own sentence about how it ended.
	Message string `json:"message,omitempty"`
	// Lines are the newest lines the package manager printed, cleaned of
	// control characters: data, never instructions. LinesTotal counts every
	// line, also those no longer kept.
	Lines      []string   `json:"lines"`
	LinesTotal int        `json:"lines_total"`
	StartedAt  time.Time  `json:"started_at"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
}

// harnessFix is the daemon's one install slot.
var harnessFix struct {
	mu     sync.Mutex
	state  *HarnessFixState
	cancel context.CancelFunc
	// said is when the last output event went out; pending a scheduled one.
	said    time.Time
	pending bool
}

// currentHarnessFix is a copy of the slot for the projection.
func currentHarnessFix() *HarnessFixState {
	harnessFix.mu.Lock()
	defer harnessFix.mu.Unlock()
	if harnessFix.state == nil {
		return nil
	}
	st := *harnessFix.state
	st.Lines = append([]string{}, st.Lines...)
	return &st
}

// resetHarnessFix empties the slot and stops a running install. The
// harness source's stop calls it; so do tests.
func resetHarnessFix() {
	harnessFix.mu.Lock()
	cancel := harnessFix.cancel
	harnessFix.state, harnessFix.cancel, harnessFix.pending = nil, nil, false
	harnessFix.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func publishHarnessFix(ctx context.Context, src *watch.HarnessSource, t bus.Type, payload any) {
	if src == nil || src.Bus == nil {
		return
	}
	b, _ := json.Marshal(payload)
	_, _ = src.Bus.Publish(ctx, bus.Event{Type: t, Source: watch.HarnessEventSource, Repo: bus.GlobalRepo, Payload: b, Time: time.Now().UTC()})
}

type harnessFixRequest struct {
	ID      string `json:"id"`
	Command string `json:"command"`
	// Kind is "" (an install) or harness.FixSignIn; Method the sign-in
	// method's ID, "" for agentflow's own login command.
	Kind   string `json:"kind,omitempty"`
	Method string `json:"method,omitempty"`
}

var harnessMethodRule = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

func (s *server) harnessesFix(w http.ResponseWriter, r *http.Request) {
	var in harnessFixRequest
	if !readHarnessBody(w, r, &in) {
		return
	}
	signIn := in.Kind == harness.FixSignIn
	if !harnessIDRule.MatchString(in.ID) || in.Command == "" || len(in.Command) > 4<<10 || (in.Kind != "" && !signIn) ||
		(in.Method != "" && (!signIn || !harnessMethodRule.MatchString(in.Method))) {
		problem(w, http.StatusBadRequest, "invalid harness install request")
		return
	}
	rt := currentHarnesses()
	if rt.source == nil {
		problem(w, http.StatusServiceUnavailable, "harness detection is not running in this console")
		return
	}
	cmd, ok := harnessCommands().Lookup(HarnessFixCommand)
	jc, isJSON := cmd.(command.JSONCommand)
	if !ok || !isJSON {
		problem(w, http.StatusServiceUnavailable, "harness installs are not available in this build")
		return
	}
	base := rt.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	harnessFix.mu.Lock()
	if harnessFix.state != nil && harnessFix.state.Status == bus.HarnessFixRunning {
		harnessFix.mu.Unlock()
		cancel()
		problem(w, http.StatusConflict, "another install or sign-in is running")
		return
	}
	kind := harness.FixInstall
	if signIn {
		kind = harness.FixSignIn
	}
	run := &HarnessFixState{Harness: in.ID, Kind: kind, Command: in.Command, Status: bus.HarnessFixRunning, Lines: []string{}, StartedAt: harnessNow().UTC()}
	harnessFix.state, harnessFix.cancel, harnessFix.pending, harnessFix.said = run, cancel, false, time.Time{}
	harnessFix.mu.Unlock()
	publishHarnessFix(ctx, rt.source, bus.TypeHarnessFixChanged, bus.HarnessFixChanged{Harness: in.ID, Status: bus.HarnessFixRunning})

	line := func(text string) {
		harnessFix.mu.Lock()
		if harnessFix.state != run {
			harnessFix.mu.Unlock()
			return
		}
		run.Lines = append(run.Lines, text)
		if len(run.Lines) > harnessFixLines {
			run.Lines = append([]string{}, run.Lines[len(run.Lines)-harnessFixLines:]...)
		}
		run.LinesTotal++
		wait := harnessFixOutputEvery - time.Since(harnessFix.said)
		if harnessFix.pending {
			harnessFix.mu.Unlock()
			return
		}
		if wait > 0 {
			// Coalesced: one event after the pause says how far the output is.
			harnessFix.pending = true
			harnessFix.mu.Unlock()
			time.AfterFunc(wait, func() {
				harnessFix.mu.Lock()
				if harnessFix.state != run {
					harnessFix.mu.Unlock()
					return
				}
				harnessFix.pending, harnessFix.said = false, time.Now()
				total := run.LinesTotal
				harnessFix.mu.Unlock()
				publishHarnessFix(ctx, rt.source, bus.TypeHarnessFixOutput, bus.HarnessFixOutput{Harness: in.ID, Lines: total})
			})
			return
		}
		harnessFix.said = time.Now()
		total := run.LinesTotal
		harnessFix.mu.Unlock()
		publishHarnessFix(ctx, rt.source, bus.TypeHarnessFixOutput, bus.HarnessFixOutput{Harness: in.ID, Lines: total})
	}

	input, _ := json.Marshal(in)
	dir := s.repo.Dir
	go func() {
		defer cancel()
		verb := "install"
		if signIn {
			verb = "sign-in"
		}
		status, code, exit, message := bus.HarnessFixFailed, "error", -1, ""
		a, err := app.Open(ctx, dir, harnessesClient)
		if err != nil {
			message = "agentflow could not open the repository of this console."
			fmt.Fprintln(os.Stderr, "agentflow: harness install: cannot open the repository")
		} else {
			inv := command.NewInvoker(command.Options{Auditor: command.AuditLog{}})
			runCtx := app.WithHarnessFixOutput(personProbeContext(ctx, rt.detector), line)
			res := jc.InvokeJSON(runCtx, inv, a, input, "", command.Origin{Source: "daemon", Client: harnessesClient})
			var refusal *app.AIRefusal
			switch out, ok := res.Value.(app.HarnessFixResult); {
			case res.Err == nil && ok:
				status, code, exit, message = out.Status, out.Code, out.ExitCode, out.Message
			case errors.As(res.Err, &refusal):
				code, message = refusal.Refusal.Code, refusal.Refusal.Message
			case errors.Is(res.Err, context.Canceled):
				status, code, message = bus.HarnessFixCancelled, "cancelled", "The "+verb+" was stopped."
			default:
				message = "The " + verb + " could not start."
				fmt.Fprintln(os.Stderr, "agentflow: harness install failed")
			}
		}
		ended := harnessNow().UTC()
		harnessFix.mu.Lock()
		if harnessFix.state == run {
			run.Status, run.Code, run.ExitCode, run.Message, run.EndedAt = status, code, exit, message, &ended
			if signIn && status == bus.HarnessFixInstalled {
				// Sign-in output holds links and codes meant for this one
				// attempt; once it worked there is no reason to keep them.
				run.Lines, run.LinesTotal = []string{}, 0
			}
			harnessFix.cancel = nil
		}
		harnessFix.mu.Unlock()
		// The event outlives the install's own context, which a cancel ended.
		publishHarnessFix(base, rt.source, bus.TypeHarnessFixChanged, bus.HarnessFixChanged{Harness: in.ID, Status: status, Code: code})
		// The daemon's next pass shows the harness's new state on every page.
		rt.source.TriggerProbed([]string{in.ID})
	}()
	reply(w, http.StatusAccepted, struct{}{})
}

func (s *server) harnessesFixCancel(w http.ResponseWriter, r *http.Request) {
	if !readHarnessBody(w, r, nil) {
		return
	}
	harnessFix.mu.Lock()
	cancel := harnessFix.cancel
	harnessFix.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	reply(w, http.StatusAccepted, struct{}{})
}

func (s *server) harnessesFixDismiss(w http.ResponseWriter, r *http.Request) {
	if !readHarnessBody(w, r, nil) {
		return
	}
	harnessFix.mu.Lock()
	st := harnessFix.state
	if st == nil || st.Status == bus.HarnessFixRunning {
		harnessFix.mu.Unlock()
		reply(w, http.StatusAccepted, struct{}{})
		return
	}
	harnessFix.state = nil
	harnessFix.mu.Unlock()
	rt := currentHarnesses()
	base := rt.ctx
	if base == nil {
		base = context.Background()
	}
	publishHarnessFix(base, rt.source, bus.TypeHarnessFixChanged, bus.HarnessFixChanged{Harness: st.Harness, Status: bus.HarnessFixDismissed})
	reply(w, http.StatusAccepted, struct{}{})
}
