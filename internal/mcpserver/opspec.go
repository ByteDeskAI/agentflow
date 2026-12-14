package mcpserver

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Helms-AI/agentflow/internal/command"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// OperationSpecVersion is the canonical OperationSpec schema version.
const OperationSpecVersion = "1.0.0"

// OperationSpecDocument mirrors schemas/mcp-operation-spec.v1.json from
// Helms-AI/mcp-kit.
type OperationSpecDocument struct {
	SpecVersion string           `json:"specVersion"`
	Service     ServiceSpec      `json:"service"`
	Operations  []OperationEntry `json:"operations"`
}

// ServiceSpec identifies the dual-surface MCP + CLI service.
type ServiceSpec struct {
	Name        string `json:"name"`
	ToolPrefix  string `json:"toolPrefix"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
}

// OperationEntry declares one dual-surface MCP + CLI operation.
type OperationEntry struct {
	ID           string          `json:"id"`
	CLI          CLISpec         `json:"cli"`
	MCP          MCPSpec         `json:"mcp"`
	Policy       PolicySpec      `json:"policy"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	OutputSchema json.RawMessage `json:"outputSchema"`
	Compaction   *CompactionSpec `json:"compaction,omitempty"`
}

// CLISpec declares the CLI command path for an operation.
type CLISpec struct {
	Path    []string `json:"path"`
	Summary string   `json:"summary,omitempty"`
}

// MCPSpec declares the MCP tool contract for an operation.
type MCPSpec struct {
	Name                string `json:"name"`
	Title               string `json:"title"`
	Description         string `json:"description"`
	ReadOnlyDescription string `json:"readOnlyDescription,omitempty"`
}

// PolicySpec declares the access level and audit/idempotency metadata.
type PolicySpec struct {
	Access     string `json:"access"`
	Audit      *bool  `json:"audit,omitempty"`
	Idempotent *bool  `json:"idempotent,omitempty"`
}

// CompactionSpec declares optional response compaction bounds.
type CompactionSpec struct {
	ReturnsRecord *bool `json:"returnsRecord,omitempty"`
	MaxBytes      int   `json:"maxBytes,omitempty"`
}

var (
	opSpecServiceNameRe = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	opSpecToolPrefixRe  = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	opSpecIDRe          = regexp.MustCompile(`^[a-z][a-z0-9]*(?:\.[a-z][a-z0-9_-]*)*$`)
	opSpecCLIWordRe     = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	opSpecToolNameRe    = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

// BuildOperationSpec constructs an OperationSpec v1 document from the live MCP
// tool list and command.Default metadata.
func BuildOperationSpec(serviceVersion string, tools []*mcp.Tool) (OperationSpecDocument, error) {
	if strings.TrimSpace(serviceVersion) == "" {
		serviceVersion = "dev"
	}
	sorted := make([]*mcp.Tool, len(tools))
	copy(sorted, tools)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	defaultOutput := json.RawMessage(`{"type":"object"}`)
	ops := make([]OperationEntry, 0, len(sorted))
	for _, tool := range sorted {
		c, ok := command.Default.Tool(tool.Name)
		if !ok {
			return OperationSpecDocument{}, fmt.Errorf("tool %q is not registered in command.Default", tool.Name)
		}
		meta := c.Meta()
		id := normalizeOperationID(meta.Name)
		access := accessForTool(tool, meta)
		rawSchema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			return OperationSpecDocument{}, fmt.Errorf("tool %q input schema: %w", tool.Name, err)
		}
		var normalizedSchema any
		if err := json.Unmarshal(rawSchema, &normalizedSchema); err != nil {
			return OperationSpecDocument{}, fmt.Errorf("tool %q decode schema: %w", tool.Name, err)
		}
		canonicalSchema, err := json.Marshal(normalizedSchema)
		if err != nil {
			return OperationSpecDocument{}, fmt.Errorf("tool %q encode schema: %w", tool.Name, err)
		}

		auditFlag := access != "read"
		idempotent := tool.Annotations != nil && tool.Annotations.IdempotentHint
		ops = append(ops, OperationEntry{
			ID: id,
			CLI: CLISpec{
				Path:    append([]string(nil), meta.CLIPath...),
				Summary: firstSentence(tool.Description),
			},
			MCP: MCPSpec{
				Name:        tool.Name,
				Title:       titleForTool(tool.Name),
				Description: tool.Description,
			},
			Policy: PolicySpec{
				Access:     access,
				Audit:      &auditFlag,
				Idempotent: &idempotent,
			},
			InputSchema:  canonicalSchema,
			OutputSchema: defaultOutput,
		})
	}

	doc := OperationSpecDocument{
		SpecVersion: OperationSpecVersion,
		Service: ServiceSpec{
			Name:        "agentflow",
			ToolPrefix:  "agentflow",
			Version:     serviceVersion,
			Description: "Manage Agentflow in a project and use its dual-surface MCP + CLI delivery workflow tools.",
		},
		Operations: ops,
	}
	if err := ValidateOperationSpec(doc); err != nil {
		return OperationSpecDocument{}, err
	}
	return doc, nil
}

// ValidateOperationSpec checks OperationSpec v1 structural and pattern rules.
func ValidateOperationSpec(doc OperationSpecDocument) error {
	if doc.SpecVersion != OperationSpecVersion {
		return fmt.Errorf("specVersion %q != %q", doc.SpecVersion, OperationSpecVersion)
	}
	if !opSpecServiceNameRe.MatchString(doc.Service.Name) {
		return fmt.Errorf("invalid service.name %q", doc.Service.Name)
	}
	if !opSpecToolPrefixRe.MatchString(doc.Service.ToolPrefix) {
		return fmt.Errorf("invalid service.toolPrefix %q", doc.Service.ToolPrefix)
	}
	if strings.TrimSpace(doc.Service.Version) == "" {
		return fmt.Errorf("service.version is required")
	}
	if len(doc.Operations) == 0 {
		return fmt.Errorf("operations must not be empty")
	}
	seenIDs := make(map[string]struct{}, len(doc.Operations))
	seenTools := make(map[string]struct{}, len(doc.Operations))
	for _, op := range doc.Operations {
		if !opSpecIDRe.MatchString(op.ID) {
			return fmt.Errorf("operation %q: invalid id", op.ID)
		}
		if _, dup := seenIDs[op.ID]; dup {
			return fmt.Errorf("operation %q: duplicate id", op.ID)
		}
		seenIDs[op.ID] = struct{}{}

		if len(op.CLI.Path) == 0 {
			return fmt.Errorf("operation %q: cli.path is required", op.ID)
		}
		for _, w := range op.CLI.Path {
			if !opSpecCLIWordRe.MatchString(w) {
				return fmt.Errorf("operation %q: invalid cli.path segment %q", op.ID, w)
			}
		}

		if !opSpecToolNameRe.MatchString(op.MCP.Name) {
			return fmt.Errorf("operation %q: invalid mcp.name %q", op.ID, op.MCP.Name)
		}
		if _, dup := seenTools[op.MCP.Name]; dup {
			return fmt.Errorf("operation %q: duplicate mcp.name %q", op.ID, op.MCP.Name)
		}
		seenTools[op.MCP.Name] = struct{}{}

		if strings.TrimSpace(op.MCP.Title) == "" {
			return fmt.Errorf("operation %q: mcp.title is required", op.ID)
		}
		if strings.TrimSpace(op.MCP.Description) == "" {
			return fmt.Errorf("operation %q: mcp.description is required", op.ID)
		}
		switch op.Policy.Access {
		case "read", "write", "destructive":
		default:
			return fmt.Errorf("operation %q: invalid policy.access %q", op.ID, op.Policy.Access)
		}
		if err := validateJSONObject(op.InputSchema); err != nil {
			return fmt.Errorf("operation %q: inputSchema: %w", op.ID, err)
		}
		if err := validateJSONObject(op.OutputSchema); err != nil {
			return fmt.Errorf("operation %q: outputSchema: %w", op.ID, err)
		}
	}
	return nil
}

func validateJSONObject(raw json.RawMessage) error {
	if len(raw) == 0 {
		return fmt.Errorf("missing JSON object")
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return err
	}
	if obj == nil {
		return fmt.Errorf("must be a JSON object")
	}
	return nil
}

func normalizeOperationID(name string) string {
	parts := strings.Split(name, ".")
	if len(parts) > 0 && strings.Contains(parts[0], "-") {
		parts[0] = strings.ReplaceAll(parts[0], "-", ".")
	}
	return strings.Join(parts, ".")
}

func accessForTool(tool *mcp.Tool, meta command.Meta) string {
	if tool.Annotations != nil {
		if tool.Annotations.ReadOnlyHint {
			return "read"
		}
		if tool.Annotations.DestructiveHint != nil && *tool.Annotations.DestructiveHint {
			return "destructive"
		}
	}
	if meta.Class == policy.Read || meta.PrepareOnly {
		return "read"
	}
	return "write"
}

func titleForTool(name string) string {
	trimmed := strings.TrimPrefix(name, "agentflow_")
	words := strings.Split(trimmed, "_")
	for i, w := range words {
		if w == "" {
			continue
		}
		switch w {
		case "ac", "adr", "ai", "eod", "mcp", "pr", "ui":
			words[i] = strings.ToUpper(w)
		default:
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

func firstSentence(desc string) string {
	s := strings.TrimSpace(desc)
	if idx := strings.Index(s, ". "); idx > 0 {
		return s[:idx+1]
	}
	return s
}
