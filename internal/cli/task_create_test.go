package cli

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/mcpserver"
	"github.com/Helms-AI/agentflow/internal/provider"
	"github.com/Helms-AI/agentflow/internal/provider/filesystem"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type taskTransport func(*http.Request) (*http.Response, error)

func (f taskTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func taskCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return captureCLI(t, "task", append([]string{"create"}, args...)...)
}

func captureCLI(t *testing.T, command string, args ...string) (string, error) {
	t.Helper()
	output, err := os.CreateTemp(t.TempDir(), "output")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	stdout := os.Stdout
	os.Stdout = output
	defer func() { os.Stdout = stdout }()
	err = run(t.Context(), command, args)
	if _, seekErr := output.Seek(0, 0); seekErr != nil {
		t.Fatal(seekErr)
	}
	b, readErr := io.ReadAll(output)
	if readErr != nil {
		t.Fatal(readErr)
	}
	return string(b), err
}

func TestTaskCreationCLIAndMCP(t *testing.T) {
	for _, name := range []string{"asana", "filesystem"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("AGENTFLOW_HOME", t.TempDir())
			t.Setenv("AGENTFLOW_OPERATION_ID", "")
			t.Setenv("ASANA_ACCESS_TOKEN", "fixture")
			if out, err := exec.CommandContext(ctx, "git", "init", "--quiet", "--template=", "-b", "main").CombinedOutput(); err != nil {
				t.Fatalf("git init: %s, %v", out, err)
			}
			if err := os.Mkdir(".agentflow", 0700); err != nil {
				t.Fatal(err)
			}
			settings := "project: '10'"
			if name == "filesystem" {
				settings = "scope: '10', root: tasks"
			}
			cfg := "task_management:\n  provider: " + name + "\n  settings: {" + settings + "}\n  templates: {catalog: catalog.json, default: {name: plan, revision: '01'}}\n"
			if err := os.WriteFile(".agentflow/config.yml", []byte(cfg), 0600); err != nil {
				t.Fatal(err)
			}
			const catalog = `[{"name":"plan","revision":"01","defaults":{"title":"Default title"},"required":["title"]},{"name":"plan","revision":"2","defaults":{"title":"Selected title"},"required":["title"],"sections":[{"heading":"Scope","body":"Fixture"}],"checklist":["Verify"]},{"name":"required","revision":"1","required":["description"]}]`
			if err := os.WriteFile("catalog.json", []byte(catalog), 0600); err != nil {
				t.Fatal(err)
			}
			// Capture the requests inside the process; the fake transport has no network fallback.
			var payloads []string
			oldTransport := http.DefaultTransport
			http.DefaultTransport = taskTransport(func(r *http.Request) (*http.Response, error) {
				if name != "asana" || r.Method != "POST" || r.URL.String() != "https://app.asana.com/api/1.0/tasks?opt_fields=gid%2Cpermalink_url" {
					return nil, errors.New("unexpected provider request")
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, err
				}
				payloads = append(payloads, string(body))
				rec := httptest.NewRecorder()
				_, _ = rec.WriteString(`{"data":{"gid":"100","permalink_url":"https://example.invalid/100"}}`)
				return rec.Result(), nil
			})
			defer func() { http.DefaultTransport = oldTransport }()

			if preview, err := taskCLI(t, "--dry-run"); err != nil || !strings.Contains(preview, "Default title") {
				t.Fatalf("default preview %s, %v", preview, err)
			}
			args := []string{"--template", "plan", "--template-revision", "2", "--summary", "Override"}
			preview, err := taskCLI(t, append(args, "--dry-run")...)
			if err != nil || !strings.Contains(preview, "Override") || !strings.Contains(preview, "Verify") {
				t.Fatalf("preview %s, %v", preview, err)
			}
			if _, err := taskCLI(t, "--template", "plan", "--yes"); err == nil {
				t.Fatal("accepted partial pin")
			}
			if _, err := taskCLI(t, "--template", "required", "--template-revision", "1", "--yes"); err == nil {
				t.Fatal("accepted missing field")
			}
			// Even a piped affirmative answer cannot authorize headless creation.
			pipe, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			_, _ = writer.WriteString("yes\n")
			writer.Close()
			oldStdin := os.Stdin
			os.Stdin = pipe
			_, err = taskCLI(t, args...)
			os.Stdin = oldStdin
			pipe.Close()
			if err == nil || !strings.Contains(err.Error(), "--yes") {
				t.Fatalf("headless approval: %v", err)
			}
			if err := os.WriteFile(filepath.Join(os.Getenv("AGENTFLOW_HOME"), "config.yml"), []byte("autonomy: {local: suggest, remote: suggest}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := taskCLI(t, append(args, "--yes")...); err == nil || !strings.Contains(err.Error(), "suggest") {
				t.Fatalf("suggest policy: %v", err)
			}
			if len(payloads) != 0 {
				t.Fatal("unexpected write before approval")
			}
			if _, err := os.Stat("tasks"); !os.IsNotExist(err) {
				t.Fatalf("task store before approval: %v", err)
			}
			if err := os.Remove(filepath.Join(os.Getenv("AGENTFLOW_HOME"), "config.yml")); err != nil {
				t.Fatal(err)
			}

			s, err := mcpserver.New(ctx, dir, "test")
			if err != nil {
				t.Fatal(err)
			}
			st, ct := mcp.NewInMemoryTransports()
			go func() { _ = s.MCP().Run(ctx, st) }()
			session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			fields := map[string]any{"template": "plan", "template_revision": "2", "summary": "Override"}
			call := func() string {
				t.Helper()
				out, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "agentflow_ticket_create", Arguments: fields})
				if err != nil {
					t.Fatal(err)
				}
				body := out.Content[0].(*mcp.TextContent).Text
				if out.IsError {
					t.Fatal(body)
				}
				return body
			}
			var cliSummary any
			var pending app.Pending
			if err := json.Unmarshal([]byte(preview), &cliSummary); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(call()), &pending); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(cliSummary, pending.Summary) || pending.Status != "needs_confirmation" {
				t.Fatalf("MCP %+v differs from CLI preview %s", pending, preview)
			}
			fields["confirm_token"] = pending.ConfirmToken
			mcpResult := call()
			cliResult, err := taskCLI(t, append(args, "--yes")...)
			if err != nil {
				t.Fatal(err)
			}
			for _, result := range []string{mcpResult, cliResult} {
				var created map[string]string
				if err := json.Unmarshal([]byte(result), &created); err != nil {
					t.Fatal(err)
				}
				ref, err := provider.ParseRef(created["key"])
				if err != nil || ref.Instance != name || ref.Scope != "10" {
					t.Fatalf("result %s, %v", result, err)
				}
				if name == "filesystem" {
					store, err := filesystem.NewTasks(name, "tasks")
					if err != nil {
						t.Fatal(err)
					}
					task, err := store.Get(ctx, ref)
					store.Close()
					if err != nil || task.Title != "Override" || task.Template == nil || task.Template.Revision != "2" || task.Description != "## Scope\nFixture\n\n- [ ] Verify" {
						t.Fatalf("stored %+v, %v", task, err)
					}
				}
			}
			if name == "asana" && (len(payloads) != 2 || payloads[0] != payloads[1] || !strings.Contains(payloads[0], "Override") || !strings.Contains(payloads[0], "Verify")) {
				t.Fatalf("Asana payloads %v", payloads)
			}
		})
	}
}

func TestNoninteractiveAutomaticTicketCreate(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("AGENTFLOW_HOME", t.TempDir())
	t.Setenv("GH_TOKEN", "fixture")
	t.Setenv("GITHUB_RUN_ID", "")
	t.Setenv("AGENTFLOW_OPERATION_ID", "")
	publicationGit(t, "init", "--quiet", "--template=", "-b", "main")
	if err := os.Mkdir(".agentflow", 0o700); err != nil {
		t.Fatal(err)
	}
	writePublicationFile(t, filepath.Join(os.Getenv("AGENTFLOW_HOME"), "config.yml"), "autonomy: {remote: auto}\n")

	pipe, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	oldStdin := os.Stdin
	os.Stdin = pipe
	defer func() { os.Stdin = oldStdin }()

	writes := 0
	oldTransport := http.DefaultTransport
	// The remote default branch serves the same file as the checkout, so
	// each case opts in, or not, on both sides.
	publicationGit(t, "remote", "add", "origin", "git@github.com:helms-ai/agent-commander.git")
	http.DefaultTransport = taskTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			rec := httptest.NewRecorder()
			switch r.URL.Path {
			case "/repos/helms-ai/agent-commander":
				_, _ = rec.WriteString(`{"full_name":"helms-ai/agent-commander","default_branch":"main","fork":false,"permissions":{"push":true}}`)
			case "/repos/helms-ai/agent-commander/commits/main":
				_, _ = rec.WriteString(`{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
			case "/repos/helms-ai/agent-commander/contents/.agentflow/config.yml":
				if r.URL.Query().Get("ref") != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
					rec.WriteHeader(http.StatusNotFound)
					break
				}
				raw, err := os.ReadFile(".agentflow/config.yml")
				if err != nil {
					t.Fatal(err)
				}
				_ = json.NewEncoder(rec).Encode(map[string]string{"content": base64.StdEncoding.EncodeToString(raw), "encoding": "base64"})
			default:
				rec.WriteHeader(http.StatusNotFound)
			}
			return rec.Result(), nil
		}
		if r.Method != "POST" || r.URL.String() != "https://api.github.com/repos/helms-ai/agent-commander/issues" {
			t.Fatalf("unexpected provider call: %s %s", r.Method, r.URL)
		}
		writes++
		rec := httptest.NewRecorder()
		_, _ = rec.WriteString(`{"number":42,"state":"open"}`)
		return rec.Result(), nil
	})
	defer func() { http.DefaultTransport = oldTransport }()

	const providerYAML = "task_management: {provider: github-issues, settings: {repository: helms-ai/agent-commander}}\n"
	const optIn = "allow_auto_ticket_create: true"
	for _, tc := range []struct {
		name, policy string
		flags        []string
		want         string
		wantError    string
		wantWrites   int
	}{
		{name: "default", want: "Add quota", wantError: "--yes"},
		{name: "repository confirm", policy: optIn + ", max_autonomy: {remote: confirm}", want: "Add quota", wantError: "--yes"},
		{name: "repository suggest", policy: optIn + ", max_autonomy: {actions: {ticket_create: suggest}}", want: "Add quota", wantError: "suggest"},
		{name: "dry run", policy: optIn, flags: []string{"--dry-run", "--yes"}, want: "Add quota"},
		{name: "automatic", policy: optIn, want: "helms-ai/agent-commander#42", wantWrites: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writePublicationFile(t, ".agentflow/config.yml", providerYAML+"policy: {"+tc.policy+"}\n")
			before := writes
			out, err := taskCLI(t, append([]string{"--summary", "Add quota"}, tc.flags...)...)
			if tc.wantError == "" && err != nil || tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError)) {
				t.Fatalf("CLI returned %s, %v, expected error containing %q", out, err, tc.wantError)
			}
			if !strings.Contains(out, tc.want) || writes-before != tc.wantWrites {
				t.Fatalf("CLI returned %s with %d writes", out, writes-before)
			}
		})
	}
}
