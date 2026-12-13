package policy

import (
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/boundary"
)

// A line the never-list cannot read in full is refused in every mode, so a
// rule cannot be skipped by making the line too long or too deep.
func TestForbiddenAlwaysRefusesUnreadableLines(t *testing.T) {
	deep := "agentflow plugin add x"
	for range 6 {
		deep = "bash -c '" + strings.ReplaceAll(deep, "'", `'\''`) + "'"
	}
	for name, cmd := range map[string]string{
		"too long":    strings.Repeat("true; ", boundary.MaxLine/6+1) + "agentflow plugin add x",
		"too deep":    deep,
		"too split":   strings.Repeat("env -S ", 6) + "agentflow plugin add x",
		"too many -C": strings.Repeat("env -C x ", 9) + "agentflow plugin add x",
	} {
		if got := ForbiddenAlways(cmd); !strings.Contains(got, "cannot check this command line") {
			t.Errorf("%s: %q", name, got)
		}
		if got := ForbiddenWith(cmd, nil, "", NeverOptions{}); !strings.Contains(got, "cannot check this command line") {
			t.Errorf("%s, ForbiddenWith: %q", name, got)
		}
	}
	if got := ForbiddenAlways("cd $(dirname $(dirname $(dirname $(dirname $(dirname .))))) && git status"); got != "" {
		t.Errorf("nested substitutions: %q", got)
	}
}
