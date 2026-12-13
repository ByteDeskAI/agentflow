//go:build windows

package harness

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp"
)

// psElements parses cmd with PowerShell's own parser and prints, one per
// line, each assignment as NAME=value and each command element's value.
const psElements = `
$tokens = $null; $errors = $null
$ast = [System.Management.Automation.Language.Parser]::ParseInput($env:AGENTFLOW_PS_INPUT, [ref]$tokens, [ref]$errors)
if ($errors.Count -gt 0) { exit 2 }
$out = @()
foreach ($a in $ast.FindAll({ $args[0] -is [System.Management.Automation.Language.AssignmentStatementAst] }, $true)) {
  $out += ($a.Left.Extent.Text + '=' + $a.Right.Expression.Value)
}
foreach ($c in $ast.FindAll({ $args[0] -is [System.Management.Automation.Language.CommandAst] }, $true)) {
  foreach ($e in $c.CommandElements) { $out += $e.Value }
}
[Console]::Out.Write(($out -join "` + "`n" + `"))
`

// #119.4: the PowerShell form of a copied sign-in command parses, with
// PowerShell's own parser, into exactly the variables and words agentflow
// meant.
func TestSignInPowerShellRoundTrips(t *testing.T) {
	ps, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Skip("no powershell.exe")
	}
	s := signInGuidance([]acp.AuthMethod{{ID: "v", Name: "v", Type: "terminal", Args: []string{"login", "a@b,c", "--mode=x"},
		Env: map[string]string{"AGENT_CONFIG_DIR": "C:/Users/me/agent-dir"}}}, "agent.exe", []string{"--acp"}, []string{"AGENT_CONFIG_DIR"})
	if len(s) != 1 || s[0].PowerShell == "" {
		t.Fatalf("no PowerShell form: %+v", s)
	}
	cmd := exec.Command(ps, "-NoProfile", "-NonInteractive", "-Command", psElements)
	cmd.Env = append(os.Environ(), "AGENTFLOW_PS_INPUT="+s[0].PowerShell)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v", s[0].PowerShell, err)
	}
	want := []string{"$env:AGENT_CONFIG_DIR=C:/Users/me/agent-dir", "agent", "--acp", "login", "a@b,c", "--mode=x"}
	if got := strings.Split(strings.ReplaceAll(string(out), "\r", ""), "\n"); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%s parsed as %q, want %q", s[0].PowerShell, got, want)
	}
}
