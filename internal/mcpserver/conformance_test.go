package mcpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/mcp-kit-go/audit"
	"github.com/Helms-AI/mcp-kit-go/guards"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/goldentest"
)

func repoRootDir(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

// TestConformanceLayer3BlackBoxTCK verifies initialize, tools/list, read-only
// gating (AGENTFLOW_READ_ONLY and x-mcp-read-only), audit.Writer recording,
// and CLI <-> MCP parity against a live mcpserver.
func TestConformanceLayer3BlackBoxTCK(t *testing.T) {
	goldentest.Isolate(t)
	t.Setenv("AGENTFLOW_HOME", t.TempDir())
	dir := gitRepo(t)
	ctx := context.Background()

	s, err := New(ctx, dir, "tck")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	mw := audit.NewMemoryWriter()
	s.SetAuditWriter(mw)
	if s.AuditWriter() != mw {
		t.Fatal("AuditWriter did not return configured MemoryWriter")
	}

	st, ct := mcp.NewInMemoryTransports()
	go func() { _ = s.MCP().Run(ctx, st) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "mcp-kit-tck", Version: "1.0.0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer cs.Close()

	// 1. Verify initialize handshake metadata.
	initRes := cs.InitializeResult()
	if initRes == nil || initRes.ServerInfo == nil || initRes.ServerInfo.Name != "agentflow" {
		t.Fatalf("unexpected initialize result: %+v", initRes)
	}

	// 2. Verify tools/list and CLI <-> MCP parity.
	listRes, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(listRes.Tools) == 0 {
		t.Fatal("tools/list returned zero tools")
	}
	parity := command.Default.ParityRows()
	for _, tool := range listRes.Tools {
		if !strings.HasPrefix(tool.Name, "agentflow_") {
			t.Errorf("tool %q missing agentflow_ prefix", tool.Name)
		}
		if strings.TrimSpace(tool.Description) == "" {
			t.Errorf("tool %q has empty description", tool.Name)
		}
		if cliPath, ok := parity[tool.Name]; !ok || strings.TrimSpace(cliPath) == "" {
			t.Errorf("tool %q missing CLI parity mapping in command.Default", tool.Name)
		}
	}

	// 3. Verify read-only gating via AGENTFLOW_READ_ONLY=true.
	t.Setenv(ReadOnlyEnvVar, "true")
	readRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "agentflow_commit_validate",
		Arguments: map[string]any{"message": "feat(PLAT-123): add guard test"},
	})
	if err != nil || readRes.IsError {
		t.Fatalf("read-only tool failed under %s=true: res=%+v err=%v", ReadOnlyEnvVar, readRes, err)
	}

	writeRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "agentflow_commit",
		Arguments: map[string]any{"message": "feat(PLAT-123): blocked commit"},
	})
	if err != nil {
		t.Fatalf("CallTool transport error: %v", err)
	}
	if !writeRes.IsError {
		t.Fatalf("expected agentflow_commit to be blocked under %s=true", ReadOnlyEnvVar)
	}
	if len(writeRes.Content) == 0 {
		t.Fatal("blocked response missing content")
	}
	var refusal ReadOnlyRefusal
	rawText := writeRes.Content[0].(*mcp.TextContent).Text
	if err := json.Unmarshal([]byte(rawText), &refusal); err != nil {
		t.Fatalf("unmarshal refusal %q: %v", rawText, err)
	}
	if refusal.Status != audit.StatusBlocked || refusal.Code != "read_only_mode" || refusal.Tool != "agentflow_commit" {
		t.Fatalf("unexpected refusal payload: %+v", refusal)
	}
	if len(refusal.RequestID) != 32 {
		t.Fatalf("expected 32-char hex request_id, got %q", refusal.RequestID)
	}

	// 4. Verify audit.Writer recorded both calls with accurate metadata.
	entries := mw.Entries()
	if len(entries) < 2 {
		t.Fatalf("expected at least 2 audit entries, got %d", len(entries))
	}
	if entries[0].Tool != "agentflow_commit_validate" || entries[0].Status != audit.StatusOK || entries[0].Write {
		t.Errorf("unexpected read audit entry: %+v", entries[0])
	}
	blocked := entries[1]
	if blocked.Tool != "agentflow_commit" || blocked.Status != audit.StatusBlocked || !blocked.ReadOnly || !blocked.Write {
		t.Errorf("unexpected blocked audit entry: %+v", blocked)
	}
	if blocked.RequestID != refusal.RequestID {
		t.Errorf("audit request_id %q != refusal request_id %q", blocked.RequestID, refusal.RequestID)
	}
	if blocked.Operation != "commit" {
		t.Errorf("expected operation %q, got %q", "commit", blocked.Operation)
	}

	// 5. Verify programmatic SetReadOnly and error audit path.
	t.Setenv(ReadOnlyEnvVar, "")
	s.SetReadOnly(true)
	if !s.isReadOnly(ctx) {
		t.Fatal("SetReadOnly(true) did not enable read-only mode")
	}
	s.SetReadOnly(false)
	if s.isReadOnly(ctx) {
		t.Fatal("SetReadOnly(false) did not disable read-only mode")
	}

	// Resetting audit writer to nil falls back to NopWriter cleanly.
	s.SetAuditWriter(nil)
	if _, ok := s.AuditWriter().(audit.NopWriter); !ok {
		t.Fatalf("expected NopWriter after SetAuditWriter(nil), got %T", s.AuditWriter())
	}
}

// TestGuardsContextAndAuditEnv verifies mcp-kit-go/guards context header
// propagation, AGENTFLOW_AUDIT_LOG JSONL output, and blocked-updater auditing.
func TestGuardsContextAndAuditEnv(t *testing.T) {
	goldentest.Isolate(t)
	t.Setenv("AGENTFLOW_HOME", t.TempDir())
	t.Setenv(ReadOnlyEnvVar, "")

	// Context headers: ReadOnlyHeader and RequestIDHeader.
	if IsReadOnlyMode(context.Background()) {
		t.Fatal("expected IsReadOnlyMode=false with empty env and context")
	}
	if got := RequestHeadersFromContext(context.Background()); got != nil {
		t.Fatalf("expected nil headers, got %v", got)
	}
	h := make(http.Header)
	h.Set(guards.ReadOnlyHeader, "true")
	h.Set(guards.RequestIDHeader, "req-test-123")
	reqCtx := WithRequestHeaders(context.Background(), h)
	if !IsReadOnlyMode(reqCtx) {
		t.Fatal("expected IsReadOnlyMode=true with x-mcp-read-only: true")
	}
	if got := RequestIDForContext(reqCtx); got != "req-test-123" {
		t.Fatalf("expected req-test-123, got %q", got)
	}
	if gen := RequestIDForContext(context.Background()); len(gen) != 32 {
		t.Fatalf("expected 32-char generated request ID, got %q", gen)
	}
	if WithRequestHeaders(context.Background(), nil) == nil {
		t.Fatal("WithRequestHeaders(nil) returned nil context")
	}

	// AGENTFLOW_AUDIT_LOG writes JSONL audit entries.
	auditPath := filepath.Join(t.TempDir(), "audit.jsonl")
	t.Setenv(AuditLogEnvVar, auditPath)
	dir := gitRepo(t)
	s, err := New(context.Background(), dir, "audit-test")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer s.closeAudit()

	res := s.callTool(reqCtx, "agentflow_commit", func(context.Context, *app.App) (any, error) {
		t.Fatal("fn should not run when blocked by read-only header")
		return nil, nil
	})
	if !res.IsError {
		t.Fatal("expected read-only header to block agentflow_commit")
	}

	// Blocked server also records audit entry.
	s.blocked = errors.New("restart required")
	blockedRes := s.callTool(context.Background(), "agentflow_commit_plan", func(context.Context, *app.App) (any, error) {
		return nil, nil
	})
	if !blockedRes.IsError {
		t.Fatal("expected blocked server to return error")
	}
	s.closeAudit()

	data, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSONL audit lines, got %d:\n%s", len(lines), string(data))
	}
	var first audit.Entry
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("unmarshal audit line: %v", err)
	}
	if first.RequestID != "req-test-123" || first.Status != audit.StatusBlocked {
		t.Fatalf("unexpected JSONL entry: %+v", first)
	}
}

// TestConformanceLayer4OperationSpecParity verifies golden tool-schema parity
// between operations.spec.json (OperationSpec v1) and the live mcpserver
// tools/list output. Set UPDATE_OPERATIONS_SPEC=1 to regenerate.
func TestConformanceLayer4OperationSpecParity(t *testing.T) {
	goldentest.Isolate(t)
	t.Setenv("AGENTFLOW_HOME", t.TempDir())
	dir := gitRepo(t)
	ctx := context.Background()

	s, err := New(ctx, dir, "spec-check")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	st, ct := mcp.NewInMemoryTransports()
	go func() { _ = s.MCP().Run(ctx, st) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "spec-check", Version: "1.0.0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer cs.Close()

	listRes, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	specPath := filepath.Join(repoRootDir(t), "operations.spec.json")
	if os.Getenv("UPDATE_OPERATIONS_SPEC") == "1" {
		pluginBytes, err := os.ReadFile(filepath.Join(repoRootDir(t), "plugin.json"))
		if err != nil {
			t.Fatalf("read plugin.json: %v", err)
		}
		var meta struct {
			Version string `json:"version"`
		}
		if err := json.Unmarshal(pluginBytes, &meta); err != nil {
			t.Fatalf("parse plugin.json: %v", err)
		}
		built, err := BuildOperationSpec(meta.Version, listRes.Tools)
		if err != nil {
			t.Fatalf("BuildOperationSpec: %v", err)
		}
		out, err := json.MarshalIndent(built, "", "  ")
		if err != nil {
			t.Fatalf("marshal operations.spec.json: %v", err)
		}
		out = append(out, '\n')
		if err := os.WriteFile(specPath, out, 0o644); err != nil {
			t.Fatalf("write operations.spec.json: %v", err)
		}
	}

	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("read %s: %v (run with UPDATE_OPERATIONS_SPEC=1 to generate)", specPath, err)
	}
	var specDoc OperationSpecDocument
	if err := json.Unmarshal(raw, &specDoc); err != nil {
		t.Fatalf("unmarshal operations.spec.json: %v", err)
	}
	if err := ValidateOperationSpec(specDoc); err != nil {
		t.Fatalf("ValidateOperationSpec: %v", err)
	}

	liveDoc, err := BuildOperationSpec(specDoc.Service.Version, listRes.Tools)
	if err != nil {
		t.Fatalf("BuildOperationSpec: %v", err)
	}

	if len(specDoc.Operations) != len(liveDoc.Operations) {
		t.Fatalf("operations.spec.json has %d operations, live server exposes %d", len(specDoc.Operations), len(liveDoc.Operations))
	}

	byTool := make(map[string]OperationEntry, len(specDoc.Operations))
	for _, op := range specDoc.Operations {
		byTool[op.MCP.Name] = op
	}
	for _, live := range liveDoc.Operations {
		got, ok := byTool[live.MCP.Name]
		if !ok {
			t.Errorf("operations.spec.json missing tool %q", live.MCP.Name)
			continue
		}
		if got.ID != live.ID {
			t.Errorf("%s: id %q != live %q", live.MCP.Name, got.ID, live.ID)
		}
		if !reflect.DeepEqual(got.CLI.Path, live.CLI.Path) {
			t.Errorf("%s: cli.path %v != live %v", live.MCP.Name, got.CLI.Path, live.CLI.Path)
		}
		if got.MCP.Description != live.MCP.Description {
			t.Errorf("%s: description mismatch", live.MCP.Name)
		}
		if got.Policy.Access != live.Policy.Access {
			t.Errorf("%s: policy.access %q != live %q", live.MCP.Name, got.Policy.Access, live.Policy.Access)
		}
		var gotSchema, liveSchema any
		if err := json.Unmarshal(got.InputSchema, &gotSchema); err != nil {
			t.Errorf("%s: unmarshal spec inputSchema: %v", live.MCP.Name, err)
			continue
		}
		if err := json.Unmarshal(live.InputSchema, &liveSchema); err != nil {
			t.Errorf("%s: unmarshal live inputSchema: %v", live.MCP.Name, err)
			continue
		}
		if !reflect.DeepEqual(gotSchema, liveSchema) {
			t.Errorf("%s: inputSchema drift between operations.spec.json and live mcpserver", live.MCP.Name)
		}
	}
}

// TestValidateOperationSpecRejectsInvalid checks OperationSpec v1 validation
// branches cleanly.
func TestValidateOperationSpecRejectsInvalid(t *testing.T) {
	validOp := OperationEntry{
		ID:           "commit.validate",
		CLI:          CLISpec{Path: []string{"lint-msg"}},
		MCP:          MCPSpec{Name: "agentflow_commit_validate", Title: "Commit Validate", Description: "Validate message."},
		Policy:       PolicySpec{Access: "read"},
		InputSchema:  json.RawMessage(`{"type":"object"}`),
		OutputSchema: json.RawMessage(`{"type":"object"}`),
	}
	valid := OperationSpecDocument{
		SpecVersion: OperationSpecVersion,
		Service:     ServiceSpec{Name: "agentflow", ToolPrefix: "agentflow", Version: "0.74.2"},
		Operations:  []OperationEntry{validOp},
	}
	if err := ValidateOperationSpec(valid); err != nil {
		t.Fatalf("expected valid spec, got %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*OperationSpecDocument)
	}{
		{"bad specVersion", func(d *OperationSpecDocument) { d.SpecVersion = "2.0.0" }},
		{"bad service name", func(d *OperationSpecDocument) { d.Service.Name = "Agent_Flow" }},
		{"bad toolPrefix", func(d *OperationSpecDocument) { d.Service.ToolPrefix = "Agent-Flow" }},
		{"empty version", func(d *OperationSpecDocument) { d.Service.Version = "" }},
		{"empty operations", func(d *OperationSpecDocument) { d.Operations = nil }},
		{"bad op id", func(d *OperationSpecDocument) { d.Operations[0].ID = "bad-id" }},
		{"duplicate op id", func(d *OperationSpecDocument) { d.Operations = append(d.Operations, validOp) }},
		{"empty cli path", func(d *OperationSpecDocument) { d.Operations[0].CLI.Path = nil }},
		{"bad cli segment", func(d *OperationSpecDocument) { d.Operations[0].CLI.Path = []string{"Bad_Cmd"} }},
		{"bad mcp name", func(d *OperationSpecDocument) { d.Operations[0].MCP.Name = "AgentFlow" }},
		{"empty title", func(d *OperationSpecDocument) { d.Operations[0].MCP.Title = "" }},
		{"empty description", func(d *OperationSpecDocument) { d.Operations[0].MCP.Description = "" }},
		{"bad policy access", func(d *OperationSpecDocument) { d.Operations[0].Policy.Access = "admin" }},
		{"bad inputSchema", func(d *OperationSpecDocument) { d.Operations[0].InputSchema = json.RawMessage(`[]`) }},
		{"bad outputSchema", func(d *OperationSpecDocument) { d.Operations[0].OutputSchema = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := valid
			doc.Operations = append([]OperationEntry(nil), valid.Operations...)
			tc.mutate(&doc)
			if err := ValidateOperationSpec(doc); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

// TestConformanceLayer5RealBinaryMCPSmoke builds the real agentflow binary,
// runs `agentflow mcp` over stdio JSON-RPC, exercises initialize, tools/list,
// and read-only gating, and verifies clean EOF shutdown.
func TestConformanceLayer5RealBinaryMCPSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real binary smoke test in -short mode")
	}
	goldentest.Isolate(t)
	root := repoRootDir(t)
	binPath := filepath.Join(t.TempDir(), "agentflow")
	build := exec.Command("go", "build", "-o", binPath, "./cmd/agentflow")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/agentflow: %v\n%s", err, out)
	}

	repoDir := gitRepo(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, binPath, "mcp")
	cmd.Dir = repoDir
	cmd.Env = append(os.Environ(),
		"AGENTFLOW_HOME="+t.TempDir(),
		"AGENTFLOW_NO_UPDATE=1",
		ReadOnlyEnvVar+"=true",
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("StdinPipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start agentflow mcp: %v", err)
	}

	reader := bufio.NewReader(stdout)
	send := func(msg any) {
		t.Helper()
		b, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if _, err := stdin.Write(append(b, '\n')); err != nil {
			t.Fatalf("write stdin: %v", err)
		}
	}
	recv := func() map[string]any {
		t.Helper()
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read stdout: %v", err)
		}
		var out map[string]any
		if err := json.Unmarshal(line, &out); err != nil {
			t.Fatalf("unmarshal stdout %q: %v", string(line), err)
		}
		return out
	}

	// 1. initialize
	send(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "smoke", "version": "1.0.0"},
		},
	})
	initResp := recv()
	result, _ := initResp["result"].(map[string]any)
	serverInfo, _ := result["serverInfo"].(map[string]any)
	if serverInfo["name"] != "agentflow" {
		t.Fatalf("unexpected initialize response: %+v", initResp)
	}

	// 2. notifications/initialized
	send(map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/initialized",
	})

	// 3. tools/list
	send(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/list",
	})
	listResp := recv()
	listResult, _ := listResp["result"].(map[string]any)
	tools, _ := listResult["tools"].([]any)
	if len(tools) < 50 {
		t.Fatalf("expected >=50 tools from real binary, got %d", len(tools))
	}

	// 4. tools/call on mutating tool under AGENTFLOW_READ_ONLY=true
	send(map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "agentflow_commit",
			"arguments": map[string]any{"message": "feat(PLAT-123): blocked smoke commit"},
		},
	})
	callResp := recv()
	callResult, _ := callResp["result"].(map[string]any)
	if isErr, _ := callResult["isError"].(bool); !isErr {
		t.Fatalf("expected read-only refusal from real binary, got %+v", callResp)
	}

	// 5. Clean EOF shutdown
	if err := stdin.Close(); err != nil {
		t.Fatalf("close stdin: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("agentflow mcp did not exit cleanly on EOF: %v", err)
	}
}
