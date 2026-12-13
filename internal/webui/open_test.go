package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/config"
)

// Every screen of the console is a destination: `agentflow ui --screen NAME`
// and the reconnect screen's command reach it. A provider role selects its
// group on the providers screen only.
func TestConsoleDestination(t *testing.T) {
	for _, d := range Screens {
		got, err := (Destination{Screen: d}).Normalize("overview")
		if err != nil || got.Screen != d || got.Fragment() != "screen="+d || got.command() != "agentflow ui --screen "+d || got.Note() != "" {
			t.Fatalf("%s: %+v, %v, note %q", d, got, err, got.Note())
		}
		if _, err := (Destination{Screen: d, Role: "secops"}).Normalize("overview"); (err == nil) != (d == "providers") {
			t.Errorf("a role on the %s screen: %v", d, err)
		}
	}
	for _, defaultScreen := range []string{"overview", "providers"} {
		got, err := (Destination{}).Normalize(defaultScreen)
		if err != nil || got.Screen != defaultScreen || got.Note() != "" {
			t.Fatalf("missing screen: %+v, %v", got, err)
		}
	}
	for _, role := range config.ProviderRoles {
		got, err := (Destination{Role: role}).Normalize("overview")
		if err != nil || got.Screen != "providers" || got.Role != role || got.command() != "agentflow ui --screen providers --role "+role {
			t.Fatalf("role-only: %+v, %v", got, err)
		}
		values, err := url.ParseQuery(got.Fragment())
		if err != nil || values.Get("screen") != "providers" || values.Get("role") != role {
			t.Fatalf("role fragment: %v, %v", values, err)
		}
	}
	// A name the console does not have, such as a screen of the original
	// console, is kept: the console opens its overview and says so.
	for _, unknown := range []string{"handoff", "dashboard", "old-screen_2"} {
		got, err := (Destination{Screen: unknown}).Normalize("overview")
		if err != nil || got.Screen != unknown || got.Fragment() != "screen="+unknown {
			t.Fatalf("%s: %+v, %v", unknown, got, err)
		}
		if note := got.Note(); !strings.Contains(note, strconv.Quote(unknown)) || !strings.Contains(note, "overview") {
			t.Errorf("%s: note = %q, want it to name the screen and the overview", unknown, note)
		}
	}
	for _, invalid := range []Destination{{Screen: "https://example.com"}, {Screen: "Overview"}, {Screen: "a b"}, {Screen: "x<script>"}, {Screen: strings.Repeat("a", 33)}, {Screen: "overview", Role: "devops.checks"}, {Screen: "handoff", Role: "secops"}, {Role: "unsupported"}} {
		if _, err := invalid.Normalize("providers"); err == nil {
			t.Errorf("accepted invalid destination: %+v", invalid)
		}
	}
}

// The console's page keeps the same list of screens as Screens: a name only
// one of them knows would open the overview with a note from the other.
func TestConsoleScreensMatchThePage(t *testing.T) {
	host, err := os.ReadFile("../../console/src/console/host.ts")
	if err != nil {
		t.Fatal(err)
	}
	table := regexp.MustCompile(`(?s)const SCREENS: Record<string, string> = \{(.*?)\};`).FindSubmatch(host)
	if table == nil {
		t.Fatal("console/src/console/host.ts has no SCREENS table this test can read")
	}
	var page []string
	for _, key := range regexp.MustCompile(`(\w+): '`).FindAllSubmatch(table[1], -1) {
		page = append(page, string(key[1]))
	}
	want := slices.Clone(Screens)
	slices.Sort(page)
	slices.Sort(want)
	if !slices.Equal(page, want) {
		t.Errorf("the page's screens are %v, Screens are %v", page, want)
	}
}

func TestConsoleStartupPipe(t *testing.T) {
	for _, tc := range []struct {
		name    string
		wantErr string
		reused  bool
	}{
		{name: "started"},
		{name: "concurrent", reused: true},
		{name: "failure", wantErr: "unable to listen"},
		{name: "invalid", wantErr: "console exited before reporting readiness"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(executable, "-test.run=^TestConsoleStartupChild$")
			cmd.Env = append(os.Environ(), "AGENTFLOW_TEST_UI_HANDSHAKE="+tc.name)
			ready, err := startAndWait(t.Context(), cmd)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || strings.Contains(err.Error(), "sample-launch") {
					t.Fatalf("startup error: %v", err)
				}
				return
			}
			if err != nil || !ready.Ready || ready.URL != "" || ready.Reused != tc.reused {
				t.Fatalf("startup returned ready=%v reused=%v, urlPresent=%v, err=%v", ready.Ready, ready.Reused, ready.URL != "", err)
			}
		})
	}
}

func TestConsoleStartupChild(t *testing.T) {
	mode := os.Getenv("AGENTFLOW_TEST_UI_HANDSHAKE")
	if mode == "" {
		return
	}
	switch mode {
	case "failure":
		_ = json.NewEncoder(os.Stdout).Encode(startup{Error: "unable to listen"})
	case "invalid":
		_, _ = os.Stdout.WriteString("unstructured output including sample-launch\n")
	default:
		_ = json.NewEncoder(os.Stdout).Encode(startup{Ready: true, Reused: mode == "concurrent"})
	}
	// Deliberately keep the child alive beyond the report. The parent should
	// only wait for the message, not process exit or EOF.
	time.Sleep(200 * time.Millisecond)
	os.Exit(0)
}

func TestCanceledConsoleCallDoesNotStartProcesses(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := startAndWait(ctx, exec.Command("unavailable-desktop-tool")); !errors.Is(err, context.Canceled) {
		t.Errorf("start after cancellation: %v", err)
	}
	if err := OpenBrowser(ctx, "unused"); !errors.Is(err, context.Canceled) {
		t.Errorf("open after cancellation: %v", err)
	}
}

func TestDetachedConsoleAfterLauncherExit(t *testing.T) {
	registry := os.Getenv("AGENTFLOW_TEST_DETACHED_REGISTRY")
	op := registration(os.Getenv("AGENTFLOW_TEST_DETACHED_WORKTREE"), "link", "overview")
	makeChild := func(mode string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestDetachedConsoleAfterLauncherExit$")
		cmd.Env = append(os.Environ(), "AGENTFLOW_TEST_DETACHED_MODE="+mode)
		return cmd
	}
	switch os.Getenv("AGENTFLOW_TEST_DETACHED_MODE") {
	case "daemon":
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		err := serveRegisteredAs(ctx, registry, -1, op, func(_ string, reused bool) {
			_ = json.NewEncoder(os.Stdout).Encode(startup{Ready: true, Reused: reused})
			_ = os.Stdout.Close()
		}, true)
		if err != nil {
			t.Fatal(err)
		}
		return
	case "launcher":
		if _, err := startAndWait(t.Context(), makeChild("daemon")); err != nil {
			t.Fatal(err)
		}
		return
	}
	registry = filepath.Join(t.TempDir(), "registry")
	root := testServer(t).repo.Dir
	t.Setenv("AGENTFLOW_TEST_DETACHED_REGISTRY", registry)
	t.Setenv("AGENTFLOW_TEST_DETACHED_WORKTREE", root)
	if output, err := makeChild("launcher").CombinedOutput(); err != nil {
		t.Fatalf("launcher: %v: %s", err, output)
	}
	prefix, err := daemonPrefix(registry)
	if err != nil {
		t.Fatal(err)
	}
	active, lock, err := discover(t.Context(), prefix)
	if lock != nil {
		_ = lock.Close()
	}
	if err != nil || active == nil {
		t.Fatalf("daemon exited with its launcher: %v", err)
	}
	defer func() { _, _ = active.control(t.Context(), daemonRequest{Action: "stop"}) }()
	op = registration(root, "link", "providers")
	if address, reused, err := findRegistered(t.Context(), registry, op, active.Port); err != nil || !reused || address == "" {
		t.Fatalf("cannot request a fresh link from detached daemon: %v", err)
	}
	if _, _, err := findRegistered(t.Context(), registry, op, active.Port%65535+1); err == nil {
		t.Fatal("ignored conflicting requested port")
	}
}
