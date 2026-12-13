package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/gitx"
	"github.com/Helms-AI/agentflow/internal/harness"
	"github.com/Helms-AI/agentflow/internal/harness/harnesstest"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// recordingPublisher keeps the harness.fix.* events a test's source
// publishes.
type recordingPublisher struct {
	mu     sync.Mutex
	events []bus.Event
}

func (p *recordingPublisher) Publish(_ context.Context, e bus.Event) (bus.Event, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, e)
	return e, nil
}

// fixes lists the harness.fix.changed statuses seen so far, in order.
func (p *recordingPublisher) fixes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, e := range p.events {
		if e.Type != bus.TypeHarnessFixChanged {
			continue
		}
		var c bus.HarnessFixChanged
		_ = json.Unmarshal(e.Payload, &c)
		out = append(out, c.Harness+":"+c.Status)
	}
	return out
}

func (p *recordingPublisher) outputs() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, e := range p.events {
		if e.Type == bus.TypeHarnessFixOutput {
			n++
		}
	}
	return n
}

type fakeFixIn struct {
	ID      string `json:"id"`
	Command string `json:"command"`
}

type fakeFixCall struct {
	in     fakeFixIn
	client string
	person bool
	line   func(string)
	ctx    context.Context
}

// fakeFixSpec registers a stand-in for ai.harnesses.fix in a test registry.
// It hands each call to the test and returns what the test sends back.
func fakeFixSpec(t *testing.T) (calls chan fakeFixCall, results chan any) {
	t.Helper()
	reg := command.NewRegistry()
	calls, results = make(chan fakeFixCall, 4), make(chan any, 4)
	err := reg.Add(command.Spec[fakeFixIn, app.HarnessFixResult]{Name: HarnessFixCommand, Policy: command.Policy{Class: policy.Read},
		Run: func(ctx context.Context, a *app.App, in fakeFixIn) (any, error) {
			// The handler marks the call as a person's: the real command
			// reads that from the context. A read through the app's own
			// operation shows it.
			_, planErr := a.HarnessFixPlan(app.WithHarnessDetector(ctx, noInstaller{}), in.ID)
			var refusal *app.AIRefusal
			person := !errors.As(planErr, &refusal) || refusal.Refusal.Code != aisession.AnswerNeedsPerson
			line := func(string) {}
			calls <- fakeFixCall{in: in, client: a.Client, person: person, line: fixOutput(ctx, line), ctx: ctx}
			switch r := (<-results).(type) {
			case error:
				return nil, r
			case app.HarnessFixResult:
				return r, nil
			}
			return nil, errors.New("no result")
		}})
	if err != nil {
		t.Fatal(err)
	}
	old := harnessCommands
	harnessCommands = func() *command.Registry { return reg }
	t.Cleanup(func() { harnessCommands = old })
	return calls, results
}

// noInstaller is a Detector that cannot install: HarnessFixPlan under it
// fails only after the person check passed.
type noInstaller struct{}

func (noInstaller) Detect(context.Context, harness.DetectOptions) (harness.Report, error) {
	return harness.Report{}, nil
}

// fixOutput reads the output function the handler put on the context
// through the app's own key, by running a plan-less install path: the fake
// cannot reach the key, so it asks app for a line writer.
func fixOutput(ctx context.Context, fallback func(string)) func(string) {
	if f := app.HarnessFixOutput(ctx); f != nil {
		return f
	}
	return fallback
}

func TestHarnessFixEndpoint(t *testing.T) {
	harnesstest.PATH(t)
	t.Cleanup(resetHarnessFix)
	s := testServer(t)
	const body = `{"id":"claude-acp","command":"npm install -g x@1.0.0"}`
	if w := harnessRequest(t, s, "/api/harnesses/fix", body, nil); w.Code != 503 {
		t.Errorf("without a source: %d %s", w.Code, w.Body)
	}
	det := &scriptedDetector{}
	det.set(testHarness("claude-acp", harness.StateAdapterAvailable, ""))
	pub := &recordingPublisher{}
	src := runSource(t, det)
	src.Bus = pub
	calls, results := fakeFixSpec(t)
	for _, bad := range []string{`{}`, `{"id":"Bad","command":"x"}`, `{"id":"claude-acp"}`, `{"id":"claude-acp","command":"x","program":"sh"}`, `{"id":"claude-acp","command":"x","kind":"shell"}`,
		`{"id":"claude-acp","command":"x","method":"login"}`, `{"id":"claude-acp","command":"x","kind":"sign_in","method":"a b"}`, `[]`,
		`{"id":"claude-acp","command":"` + strings.Repeat("x", 5000) + `"}`} {
		if w := harnessRequest(t, s, "/api/harnesses/fix", bad, nil); w.Code != 400 {
			t.Errorf("%.60s: %d", bad, w.Code)
		}
	}
	if st := currentHarnessFix(); st != nil {
		t.Fatalf("a refused request left an install: %+v", st)
	}

	w := harnessRequest(t, s, "/api/harnesses/fix", body, nil)
	if w.Code != 202 || w.Body.String() != "{}\n" {
		t.Fatalf("fix: %d %q", w.Code, w.Body.String())
	}
	var call fakeFixCall
	select {
	case call = <-calls:
	case <-time.After(10 * time.Second):
		t.Fatal("the command did not run")
	}
	if call.in.ID != "claude-acp" || call.in.Command != "npm install -g x@1.0.0" || call.client != harnessesClient || !call.person {
		t.Errorf("call %+v", call)
	}
	st := currentHarnessFix()
	if st == nil || st.Status != bus.HarnessFixRunning || st.Harness != "claude-acp" || st.Command != "npm install -g x@1.0.0" || st.EndedAt != nil {
		t.Fatalf("running state %+v", st)
	}
	// One install at a time.
	if w := harnessRequest(t, s, "/api/harnesses/fix", `{"id":"codex-acp","command":"npm install -g y@1.0.0"}`, nil); w.Code != 409 {
		t.Errorf("a second install: %d %s", w.Code, w.Body)
	}
	// A running install's report cannot be dismissed.
	if w := harnessRequest(t, s, "/api/harnesses/fix/dismiss", "{}", nil); w.Code != 202 || currentHarnessFix() == nil {
		t.Errorf("dismiss while running: %d", w.Code)
	}
	// Output is kept, the newest lines only, and announced without its text.
	for i := range harnessFixLines + 5 {
		call.line(fmt.Sprintf("line %d", i))
	}
	st = currentHarnessFix()
	if len(st.Lines) != harnessFixLines || st.LinesTotal != harnessFixLines+5 || st.Lines[0] != "line 5" || st.Lines[len(st.Lines)-1] != fmt.Sprintf("line %d", harnessFixLines+4) {
		t.Errorf("lines kept %d of %d, first %q", len(st.Lines), st.LinesTotal, st.Lines[0])
	}
	waitUntil(t, func() bool { return pub.outputs() >= 2 })
	if n := pub.outputs(); n > 4 {
		t.Errorf("%d output events for one burst: they are not coalesced", n)
	}
	pub.mu.Lock()
	for _, e := range pub.events {
		if strings.Contains(string(e.Payload), "line ") || strings.Contains(string(e.Payload), "npm") {
			t.Errorf("event %s carries output or the command: %s", e.Type, e.Payload)
		}
	}
	pub.mu.Unlock()
	// The projection sends the install with the harness state.
	p := &harnessesProjection{repo: &repoEvents{id: "0123456789abcdef"}, runtime: currentHarnesses, probing: probingIDs}
	raw, err := p.State(context.Background(), ProjectionKey{Repo: "0123456789abcdef"})
	if err != nil || !strings.Contains(string(raw), `"fix":{"harness":"claude-acp"`) || !strings.Contains(string(raw), `"status":"running"`) {
		t.Errorf("projection state: %v %s", err, raw)
	}

	passes := src.Passes()
	results <- app.HarnessFixResult{Harness: "claude-acp", Status: app.HarnessFixInstalled, Code: harness.InstallOK, Message: "Installed."}
	waitUntil(t, func() bool {
		st := currentHarnessFix()
		return st != nil && st.Status == bus.HarnessFixInstalled && src.Passes() > passes
	})
	st = currentHarnessFix()
	if st.Message != "Installed." || st.EndedAt == nil || st.ExitCode != 0 || st.LinesTotal != harnessFixLines+5 {
		t.Errorf("ended state %+v", st)
	}
	if got := strings.Join(pub.fixes(), " "); got != "claude-acp:running claude-acp:installed" {
		t.Errorf("events %q", got)
	}
	// Dismissing forgets the report.
	if w := harnessRequest(t, s, "/api/harnesses/fix/dismiss", "{}", nil); w.Code != 202 || currentHarnessFix() != nil {
		t.Errorf("dismiss: %d %+v", w.Code, currentHarnessFix())
	}
	if got := pub.fixes(); got[len(got)-1] != "claude-acp:dismissed" {
		t.Errorf("events %q", got)
	}

	// A refusal ends the install with the refusal's own words.
	if w := harnessRequest(t, s, "/api/harnesses/fix", body, nil); w.Code != 202 {
		t.Fatalf("fix again: %d", w.Code)
	}
	<-calls
	results <- &app.AIRefusal{Refusal: &aisession.Refusal{Code: "plan_changed", Message: "The install is no longer the command you were shown."}}
	waitUntil(t, func() bool { st := currentHarnessFix(); return st != nil && st.Status == bus.HarnessFixFailed })
	if st = currentHarnessFix(); st.Code != "plan_changed" || st.Message != "The install is no longer the command you were shown." {
		t.Errorf("refused state %+v", st)
	}

	// Stop cancels the running install's context; a new install replaces an ended one.
	if w := harnessRequest(t, s, "/api/harnesses/fix", body, nil); w.Code != 202 {
		t.Fatalf("fix a third time: %d", w.Code)
	}
	call = <-calls
	if w := harnessRequest(t, s, "/api/harnesses/fix/cancel", "{}", nil); w.Code != 202 {
		t.Errorf("cancel: %d", w.Code)
	}
	select {
	case <-call.ctx.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("cancel did not reach the install")
	}
	results <- app.HarnessFixResult{Harness: "claude-acp", Status: app.HarnessFixCancelled, Code: harness.InstallCancelled, ExitCode: -1, Message: "The install was stopped."}
	waitUntil(t, func() bool { st := currentHarnessFix(); return st != nil && st.Status == bus.HarnessFixCancelled })
}

// TestHarnessFixProductionWiring installs a harness end to end with the
// production Detector, as the command line and the console daemon build
// it, over a fake npm and a fake agent in temporary directories: who may
// install, the exact command, the scrubbed environment, the output, and
// that detection then finds and probes what was installed.
func TestHarnessFixProductionWiring(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake npm is a /bin/sh script")
	}
	bin := t.TempDir()
	home := harnesstest.PATH(t, bin)
	t.Setenv("GITHUB_TOKEN", "never-passed-to-an-install")
	t.Setenv("NPM_CONFIG_REGISTRY", "https://registry.invalid/")
	agents := t.TempDir()
	acptest.Install(t, agents, "claude-agent-acp", acptest.Script{})
	logs := t.TempDir()
	script := func(body string) {
		t.Helper()
		text := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + shellQuote(filepath.Join(logs, "args")) + "\nenv > " + shellQuote(filepath.Join(logs, "env")) + "\npwd > " + shellQuote(filepath.Join(logs, "dir")) + "\n" + body
		if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	install := "prefix=; prev=; for a in \"$@\"; do [ \"$prev\" = --prefix ] && prefix=\"$a\"; prev=\"$a\"; done\n" +
		"echo 'fetching the package'\nprintf '\\033[32mdrawing\\033[0m a bar\\rdone with the bar\\n'\necho 'a warning' >&2\n" +
		"mkdir -p \"$prefix/bin\" && cp " + shellQuote(filepath.Join(agents, "claude-agent-acp")) + " \"$prefix/bin/claude-agent-acp\" && echo 'added 1 package'\n"
	script(install)
	ran := func() bool { _, err := os.Stat(filepath.Join(logs, "args")); return err == nil }
	a := &app.App{Home: home, Repo: &gitx.Repo{Dir: t.TempDir()}}
	person := app.WithHarnessRequester(context.Background(), harness.RequesterPerson)
	var refusal *app.AIRefusal

	// Only a person: an agent and the daemon get no plan and start nothing.
	for _, requester := range []string{harness.RequesterAgent, harness.RequesterDaemon} {
		ctx := app.WithHarnessRequester(context.Background(), requester)
		if _, err := a.HarnessFixPlan(ctx, "claude-acp"); !errors.As(err, &refusal) || refusal.Refusal.Code != aisession.AnswerNeedsPerson {
			t.Fatalf("%s plan: %v", requester, err)
		}
		if _, err := a.HarnessFix(ctx, "claude-acp", "npm"); !errors.As(err, &refusal) || refusal.Refusal.Code != aisession.AnswerNeedsPerson {
			t.Fatalf("%s install: %v", requester, err)
		}
	}
	// The plan is the pinned package into agentflow's tools folder.
	plan, err := a.HarnessFixPlan(person, "claude-acp")
	prefix := filepath.Join(home, "tools", "npm")
	if err != nil || plan.Program != "npm" || !slices.Equal(plan.Args, []string{"install", "-g", "--prefix", prefix, "@agentclientprotocol/claude-agent-acp@0.113.0"}) {
		t.Fatalf("plan %+v, %v", plan, err)
	}
	if !strings.HasPrefix(plan.Display, "npm install -g --prefix ") || !strings.HasSuffix(plan.Display, " @agentclientprotocol/claude-agent-acp@0.113.0") {
		t.Fatalf("display %q", plan.Display)
	}
	rep, err := a.Harnesses(person, app.HarnessQuery{All: true, IDs: []string{"claude-acp"}})
	if err != nil || len(rep.Harnesses) != 1 || rep.Harnesses[0].Fix == nil || rep.Harnesses[0].Fix.Runs != plan.Display ||
		rep.Harnesses[0].Fix.Command != "npm install -g @agentclientprotocol/claude-agent-acp@0.113.0" {
		t.Fatalf("the report's fix is not the plan: %+v %v", rep.Harnesses, err)
	}
	// A harness with no install, and one that does not exist.
	for _, id := range []string{"cursor", "no-such-harness"} {
		if _, err := a.HarnessFixPlan(person, id); !errors.As(err, &refusal) || refusal.Refusal.Code != "no_install" {
			t.Errorf("%s plan: %v", id, err)
		}
	}
	// Another command than the one shown is refused before anything runs.
	if _, err := a.HarnessFix(person, "claude-acp", plan.Display+" --extra"); !errors.As(err, &refusal) || refusal.Refusal.Code != "plan_changed" {
		t.Fatalf("a changed command: %v", err)
	}
	if ran() {
		t.Fatal("a refused install started npm")
	}

	// npm needs node on the PATH: without it nothing runs.
	res, err := a.HarnessFix(person, "claude-acp", plan.Display)
	if err != nil || res.Status != app.HarnessFixFailed || res.Code != harness.InstallNoProgram || !strings.Contains(res.Message, "node is not on") || ran() {
		t.Fatalf("without node: %+v %v", res, err)
	}
	if err := os.Rename(filepath.Join(harnesstest.Bin(t, "node", "22.0.0"), "node"), filepath.Join(bin, "node")); err != nil {
		t.Fatal(err)
	}

	// A failing install reports npm's exit code and installs nothing.
	script("echo 'npm error code E404' >&2\nexit 3\n")
	res, err = a.HarnessFix(person, "claude-acp", plan.Display)
	if err != nil || res.Status != app.HarnessFixFailed || res.Code != harness.InstallFailed || res.ExitCode != 3 || res.After != nil {
		t.Fatalf("failing npm: %+v %v", res, err)
	}

	// Stopping ends npm and what it started.
	script("echo started\nsleep 60 &\nwait\n")
	ctx, cancel := context.WithCancel(person)
	started := make(chan struct{}, 1)
	done := make(chan app.HarnessFixResult, 1)
	go func() {
		r, _ := a.HarnessFix(app.WithHarnessFixOutput(ctx, func(string) {
			select {
			case started <- struct{}{}:
			default:
			}
		}), "claude-acp", plan.Display)
		done <- r
	}()
	select {
	case <-started:
	case <-time.After(20 * time.Second):
		t.Fatal("npm did not start")
	}
	cancel()
	select {
	case res = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("a stopped install did not end")
	}
	if res.Status != app.HarnessFixCancelled || res.Code != harness.InstallCancelled {
		t.Fatalf("stopped install: %+v", res)
	}

	// The install: its output arrives line by line, cleaned.
	script(install)
	var mu sync.Mutex
	var lines []string
	res, err = a.HarnessFix(app.WithHarnessFixOutput(person, func(l string) { mu.Lock(); lines = append(lines, l); mu.Unlock() }), "claude-acp", plan.Display)
	if err != nil || res.Status != app.HarnessFixInstalled || res.Code != harness.InstallOK || res.ExitCode != 0 {
		t.Fatalf("install: %+v %v", res, err)
	}
	slices.Sort(lines)
	if got := strings.Join(lines, "|"); got != "a warning|added 1 package|done with the bar|fetching the package" {
		t.Errorf("output %q", got)
	}
	args, _ := os.ReadFile(filepath.Join(logs, "args"))
	if got := strings.TrimSpace(string(args)); got != strings.Join(plan.Args, "\n") {
		t.Errorf("npm ran with %q", got)
	}
	env, _ := os.ReadFile(filepath.Join(logs, "env"))
	for _, want := range []string{"NPM_CONFIG_REGISTRY=https://registry.invalid/", "npm_config_progress=false", "NO_COLOR=1", "HOME="} {
		if !strings.Contains(string(env), want) {
			t.Errorf("the install's environment lacks %s", want)
		}
	}
	for _, never := range []string{"GITHUB_TOKEN", "AGENTFLOW_HOME", "never-passed"} {
		if strings.Contains(string(env), never) {
			t.Errorf("the install's environment has %s", never)
		}
	}
	dir, _ := os.ReadFile(filepath.Join(logs, "dir"))
	if got := strings.TrimSpace(string(dir)); strings.HasPrefix(got, a.Repo.Dir) || !strings.Contains(got, "agentflow-install-") {
		t.Errorf("npm ran in %q", got)
	}
	if _, err := os.Stat(strings.TrimSpace(string(dir))); !os.IsNotExist(err) {
		t.Errorf("the install's working folder was left behind: %v", err)
	}
	// The harness is found in the tools folder, with node beside it, and answered a probe.
	realBin, _ := filepath.EvalSymlinks(bin)
	if link, err := os.Readlink(filepath.Join(prefix, "bin", "node")); err != nil || link != filepath.Join(realBin, "node") {
		t.Errorf("node link %q %v", link, err)
	}
	h := res.After
	if h == nil || h.State != harness.StateAdapterInstalled || h.Probe.Status != harness.ProbeOK || !strings.HasSuffix(h.Path, filepath.Join("tools", "npm", "bin", "claude-agent-acp")) {
		t.Fatalf("after the install: %+v", h)
	}
	if !strings.Contains(res.Message, "ready") {
		t.Errorf("message %q", res.Message)
	}
	// Installed now: there is nothing left to install.
	if _, err := a.HarnessFixPlan(person, "claude-acp"); !errors.As(err, &refusal) || refusal.Refusal.Code != "no_install" {
		t.Errorf("plan after the install: %v", err)
	}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// TestHarnessSignInProductionWiring signs in to a harness end to end with the
// production Detector over a fake adapter in a temporary directory: only a
// person, only the method the harness advertised, the exact command, closed
// stdin, a scrubbed environment, the output, and an honest end.
func TestHarnessSignInProductionWiring(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake adapter is a /bin/sh script")
	}
	bin := t.TempDir()
	home := harnesstest.PATH(t, bin)
	t.Setenv("ANTHROPIC_API_KEY", "never-passed-to-a-sign-in")
	t.Setenv("CLAUDE_CONFIG_DIR", "/somewhere/claude")
	logs := t.TempDir()
	agents := t.TempDir()
	acptest.Install(t, agents, "claude-agent-acp", acptest.Script{})
	// The adapter answers ACP like the fake agent, and runs a login when asked to.
	script := "#!/bin/sh\nif [ \"$1\" = login ]; then\n" +
		"  env > " + shellQuote(filepath.Join(logs, "env")) + "\n  if read -r line; then echo stdin-was-open > " + shellQuote(filepath.Join(logs, "stdin")) + "; fi\n" +
		"  echo 'Open https://example.invalid/sign-in?code=abc123 to continue'\n  printf '\\033[32mwaiting\\033[0m\\n'\n  " + "exit 0\nfi\n" +
		"exec " + shellQuote(filepath.Join(agents, "claude-agent-acp")) + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "claude-agent-acp"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	a := &app.App{Home: home, Repo: &gitx.Repo{Dir: t.TempDir()}}
	person := app.WithHarnessRequester(context.Background(), harness.RequesterPerson)
	var refusal *app.AIRefusal

	// A probe stores what the adapter advertises; the plan reads it.
	if _, err := a.Harnesses(person, app.HarnessQuery{All: true, Probe: true, IDs: []string{"claude-acp"}}); err != nil {
		t.Fatal(err)
	}
	rep, err := a.Harnesses(person, app.HarnessQuery{All: true, IDs: []string{"claude-acp"}})
	if err != nil || len(rep.Harnesses) != 1 {
		t.Fatalf("report %v %v", rep.Harnesses, err)
	}
	var runs string
	for _, m := range rep.Harnesses[0].SignIn {
		if m.Method == "login" {
			runs = m.Runs
		}
	}
	if runs != "claude-agent-acp login" {
		t.Fatalf("the terminal method is not runnable: %+v", rep.Harnesses[0].SignIn)
	}
	// Only a person.
	for _, requester := range []string{harness.RequesterAgent, harness.RequesterDaemon} {
		ctx := app.WithHarnessRequester(context.Background(), requester)
		if _, err := a.HarnessSignInPlan(ctx, "claude-acp", "login"); !errors.As(err, &refusal) || refusal.Refusal.Code != aisession.AnswerNeedsPerson {
			t.Fatalf("%s plan: %v", requester, err)
		}
		if _, err := a.HarnessSignIn(ctx, "claude-acp", "login", runs); !errors.As(err, &refusal) || refusal.Refusal.Code != aisession.AnswerNeedsPerson {
			t.Fatalf("%s sign-in: %v", requester, err)
		}
	}
	// Nothing the harness did not advertise, and nothing but the line that was shown.
	for _, method := range []string{"", "no-such-method", "../x"} {
		if _, err := a.HarnessSignInPlan(person, "claude-acp", method); !errors.As(err, &refusal) || refusal.Refusal.Code != "no_sign_in" {
			t.Errorf("method %q: %v", method, err)
		}
	}
	if _, err := a.HarnessSignIn(person, "claude-acp", "login", runs+" --extra"); !errors.As(err, &refusal) || refusal.Refusal.Code != "plan_changed" {
		t.Fatalf("a changed command: %v", err)
	}
	if _, err := os.Stat(filepath.Join(logs, "env")); err == nil {
		t.Fatal("a refused sign-in started the program")
	}

	var mu sync.Mutex
	var lines []string
	res, err := a.HarnessSignIn(app.WithHarnessFixOutput(person, func(l string) { mu.Lock(); lines = append(lines, l); mu.Unlock() }), "claude-acp", "login", runs)
	if err != nil || res.Kind != harness.FixSignIn || res.Command != runs || res.Code != harness.InstallOK {
		t.Fatalf("sign-in: %+v %v", res, err)
	}
	// With the sign-in check off agentflow cannot tell, and says so instead of claiming success.
	if res.Status != app.HarnessFixInstalled || !strings.Contains(res.Message, "cannot check") || strings.Contains(res.Message, "Signed in") {
		t.Errorf("an unchecked sign-in is reported as %q (%s)", res.Message, res.Status)
	}
	if got := strings.Join(lines, "|"); got != "Open https://example.invalid/sign-in?code=abc123 to continue|waiting" {
		t.Errorf("output %q", got)
	}
	env, _ := os.ReadFile(filepath.Join(logs, "env"))
	for _, want := range []string{"CLAUDE_CONFIG_DIR=/somewhere/claude", "HOME=", "NO_COLOR=1"} {
		if !strings.Contains(string(env), want) {
			t.Errorf("the sign-in's environment lacks %s", want)
		}
	}
	for _, never := range []string{"ANTHROPIC_API_KEY", "AGENTFLOW_HOME", "never-passed"} {
		if strings.Contains(string(env), never) {
			t.Errorf("the sign-in's environment has %s", never)
		}
	}
	if _, err := os.Stat(filepath.Join(logs, "stdin")); err == nil {
		t.Error("the sign-in's standard input was open: it could wait for typing")
	}
}
