package webui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/aisession"
)

// The console receives a request's values whole, however long or many:
// the projection copies each one as the ask file holds it.
func TestAIAskOfKeepsVeryLongValues(t *testing.T) {
	pad := strings.Repeat("<U+0001>", 20000)
	a := aisession.AskRecord{ID: "ask_0123456789abcdef", Kind: aisession.KindTerminal, CanAllow: true,
		Line: "x " + pad + " LINE-TAIL", Program: "/" + pad + "PROGRAM-TAIL", Cwd: pad + "CWD-TAIL",
		Env: []aisession.AskEnv{{Name: "V", Value: pad + "VALUE-TAIL"}}, Title: "Run " + pad + "TITLE-TAIL",
		Options: []acp.PermissionOption{{OptionID: "allow-once", Name: "Allow " + pad + "OPTION-TAIL", Kind: acp.AllowOnce}}}
	for range 80 {
		a.Paths = append(a.Paths, "p")
	}
	a.Paths = append(a.Paths, pad+"PATH-TAIL")
	b, err := json.Marshal(aiAskOf(a))
	if err != nil {
		t.Fatal(err)
	}
	for _, tail := range []string{"LINE-TAIL", "PROGRAM-TAIL", "CWD-TAIL", "VALUE-TAIL", "PATH-TAIL", "TITLE-TAIL", "OPTION-TAIL"} {
		if !strings.Contains(string(b), tail) {
			t.Errorf("the projection leaves out %s", tail)
		}
	}
	if got := aiAskOf(a); len(got.Paths) != 81 || got.Line != a.Line {
		t.Errorf("paths %d, line kept %v", len(got.Paths), got.Line == a.Line)
	}
}
