package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Helms-AI/mcp-kit-go/audit"
	"github.com/Helms-AI/mcp-kit-go/guards"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/policy"
)

const (
	// ReadOnlyEnvVar enables read-only execution mode when set to "true", "1", or "yes".
	ReadOnlyEnvVar = "AGENTFLOW_READ_ONLY"
	// AuditLogEnvVar optionally names a JSONL file path where mcp-kit-go audit
	// entries are appended for every MCP tool invocation.
	AuditLogEnvVar = "AGENTFLOW_AUDIT_LOG"
)

type requestHeadersKey struct{}

// ReadOnlyRefusal is the structured JSON payload returned when a mutating MCP
// tool is blocked by read-only mode.
type ReadOnlyRefusal struct {
	Status    string `json:"status"`
	Code      string `json:"code"`
	Tool      string `json:"tool"`
	RequestID string `json:"request_id"`
	Reason    string `json:"reason"`
}

// WithRequestHeaders attaches a defensive copy of h to ctx so mcp-kit-go
// guards (ReadOnlyHeader, RequestIDHeader) can be evaluated per request.
func WithRequestHeaders(ctx context.Context, h http.Header) context.Context {
	if h == nil {
		return ctx
	}
	return context.WithValue(ctx, requestHeadersKey{}, h.Clone())
}

// RequestHeadersFromContext returns a clone of the HTTP headers attached via
// WithRequestHeaders, or nil when none are present.
func RequestHeadersFromContext(ctx context.Context) http.Header {
	if ctx == nil {
		return nil
	}
	h, ok := ctx.Value(requestHeadersKey{}).(http.Header)
	if !ok || h == nil {
		return nil
	}
	return h.Clone()
}

// IsReadOnlyMode reports whether read-only mode is active via either the
// request headers in ctx (guards.ReadOnlyHeader) or the AGENTFLOW_READ_ONLY
// environment variable.
func IsReadOnlyMode(ctx context.Context) bool {
	if guards.IsReadOnlyRequest(RequestHeadersFromContext(ctx)) {
		return true
	}
	if envVal := strings.TrimSpace(os.Getenv(ReadOnlyEnvVar)); envVal != "" {
		h := make(http.Header, 1)
		h.Set(guards.ReadOnlyHeader, envVal)
		return guards.IsReadOnlyRequest(h)
	}
	return false
}

// RequestIDForContext extracts the correlation request ID from ctx headers
// when present, or generates a fresh 128-bit hex ID via guards.NewRequestID.
func RequestIDForContext(ctx context.Context) string {
	if id := guards.RequestIDFromHeader(RequestHeadersFromContext(ctx)); id != "" {
		return id
	}
	return guards.NewRequestID()
}

// SetReadOnly toggles programmatic read-only mode on the server. When enabled,
// mutating tools are refused before execution.
func (s *Server) SetReadOnly(readOnly bool) {
	s.readOnly.Store(readOnly)
}

// SetAuditWriter configures the mcp-kit-go audit.Writer invoked for every MCP
// tool call. Passing nil resets the writer to audit.NopWriter{}.
func (s *Server) SetAuditWriter(w audit.Writer) {
	s.auditMu.Lock()
	defer s.auditMu.Unlock()
	if w == nil {
		s.auditWriter = audit.NopWriter{}
		return
	}
	s.auditWriter = w
}

// AuditWriter returns the server's active audit.Writer (never nil).
func (s *Server) AuditWriter() audit.Writer {
	s.auditMu.RLock()
	w := s.auditWriter
	s.auditMu.RUnlock()
	if w == nil {
		return audit.NopWriter{}
	}
	return w
}

func (s *Server) initAuditFromEnv() {
	path := strings.TrimSpace(os.Getenv(AuditLogEnvVar))
	if path == "" {
		return
	}
	w, err := audit.NewJSONLFileWriter(path)
	if err != nil {
		return
	}
	s.auditMu.Lock()
	s.auditWriter = w
	s.auditCloser = w
	s.auditMu.Unlock()
}

func (s *Server) closeAudit() {
	s.auditMu.Lock()
	closer := s.auditCloser
	s.auditCloser = nil
	s.auditMu.Unlock()
	if closer != nil {
		_ = closer.Close()
	}
}

func (s *Server) isReadOnly(ctx context.Context) bool {
	return s.readOnly.Load() || IsReadOnlyMode(ctx)
}

func (s *Server) isWriteTool(name string) bool {
	if s.writeTools != nil {
		if write, ok := s.writeTools[name]; ok {
			return write
		}
	}
	if c, ok := command.Default.Tool(name); ok {
		m := c.Meta()
		return m.Class != policy.Read && !m.PrepareOnly
	}
	return true
}

func (s *Server) recordAudit(ctx context.Context, entry audit.Entry) {
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now().UTC()
	}
	_ = s.AuditWriter().Write(ctx, entry)
}

func operationNameForTool(tool string) string {
	if c, ok := command.Default.Tool(tool); ok {
		return c.Meta().Name
	}
	return tool
}

func callerForApp(a *app.App) string {
	if a == nil || strings.TrimSpace(a.Client) == "" {
		return "mcp"
	}
	return "mcp:" + a.Client
}

func readOnlyResult(tool, reqID string) *mcp.CallToolResult {
	payload := ReadOnlyRefusal{
		Status:    audit.StatusBlocked,
		Code:      "read_only_mode",
		Tool:      tool,
		RequestID: reqID,
		Reason:    fmt.Sprintf("tool %s is blocked in read-only mode (%s or %s)", tool, ReadOnlyEnvVar, guards.ReadOnlyHeader),
	}
	data, _ := json.Marshal(payload)
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: string(data)}},
	}
}
