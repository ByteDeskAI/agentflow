package features

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/gh"
)

func ciDraft() *app.CIDraft {
	return &app.CIDraft{
		Repo: "o/r", SHA: strings.Repeat("a", 40),
		Files:  []app.ReviewFile{{Status: "M", Path: "api/quota.go"}},
		Branch: app.DraftDiff{Diff: "diff --git a/api/quota.go b/api/quota.go\n--- a/api/quota.go\n+++ b/api/quota.go\n@@ -1 +1 @@\n-package api\n+package api // v2\n"},
		Checks: []app.CIDraftCheck{{
			ID: 77, Name: "test", App: "github-actions", Conclusion: "failure", Title: "1 test failed", Summary: "TestQuota",
			Annotations: []gh.Annotation{{Path: "api/quota.go", StartLine: 3, Level: "failure", Message: "expected 2"}},
		}},
	}
}

func partKinds(parts []ai.Part) []ai.PartKind {
	var out []ai.PartKind
	for _, p := range parts {
		out = append(out, p.Kind)
	}
	return out
}

// With no log in the material there is no log part, and the check part
// names what GitHub said under agentflow's headings.
func TestCIContextWithoutLogs(t *testing.T) {
	c, err := ciContext(ciDraft())
	if err != nil {
		t.Fatal(err)
	}
	got := partKinds(c.Parts)
	if len(got) != 3 || got[0] != ai.PartFiles || got[1] != ai.PartChecks || got[2] != ai.PartDiff {
		t.Fatalf("parts = %v", got)
	}
	if text := c.Parts[1].Text; !strings.Contains(text, "Name: test\n") || !strings.Contains(text, "- api/quota.go:3 failure: expected 2\n") ||
		strings.Contains(text, "Log:") {
		t.Fatalf("check text = %q", text)
	}
	if len(c.Targets) != 1 || c.Targets[0].Label != "api/quota.go" {
		t.Fatalf("targets = %+v", c.Targets)
	}
}

// A log is its own part, cut and redacted by ai.Filter like every other
// part; a secret the redaction does not replace refuses the draft.
func TestCIContextLogsFiltered(t *testing.T) {
	d := ciDraft()
	d.LogsAsked = true
	d.Checks[0].Log = "token ghp_" + strings.Repeat("A", 36) + "\n" + strings.Repeat("noise\n", 20000) + "FAIL TestQuota\n"
	d.Checks[0].LogCut = true
	d.More = 2
	c, err := ciContext(d)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := ai.Filter(c.Parts, ai.FilterOptions{Root: "/nowhere", Caps: ciFeature{}})
	if err != nil {
		t.Fatal(err)
	}
	var log *ai.Part
	for i := range parts {
		if parts[i].Kind == ai.PartLog {
			log = &parts[i]
		}
		if parts[i].Kind == ai.PartChecks && !strings.Contains(parts[i].Text, "Left out: 2 more failed checks.") {
			t.Fatalf("check text = %q", parts[i].Text)
		}
	}
	// The cap keeps the log's end, where the failure is.
	if log == nil || log.Redacted == 0 || log.Bytes > ai.MaxCILog || strings.Contains(log.Text, "ghp_") ||
		!strings.HasPrefix(log.Text, "[cut: ") || !strings.HasSuffix(log.Text, "FAIL TestQuota\n") {
		t.Fatalf("log part = %+v", log)
	}

	d = ciDraft()
	// A key shape the redaction does not replace refuses the draft.
	d.Checks[0].Summary = "key AIza" + strings.Repeat("B", 35)
	c, err = ciContext(d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ai.Filter(c.Parts, ai.FilterOptions{Root: "/nowhere", Caps: ciFeature{}}); !isRefusal(err, ai.CodeSecretInContext) {
		t.Fatalf("err = %v", err)
	}
}

func TestCIContextLogNote(t *testing.T) {
	d := ciDraft()
	d.LogsAsked = true
	d.Checks[0].LogNote = "agentflow could not read this job's log."
	c, err := ciContext(d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.Parts[1].Text, "Log: agentflow could not read this job's log.\n") {
		t.Fatalf("check text = %q", c.Parts[1].Text)
	}
}

func TestCIContextRefusesSecretFileNames(t *testing.T) {
	d := ciDraft()
	d.Files = []app.ReviewFile{{Status: "A", Path: "ghp_" + strings.Repeat("A", 36)}}
	if _, err := ciContext(d); !isRefusal(err, ai.CodeSecretInContext) {
		t.Fatalf("err = %v", err)
	}
}

func isRefusal(err error, code string) bool {
	var r *aisession.Refusal
	return errors.As(err, &r) && r.Code == code
}

// TestCILogsOffByDefault: logs are asked for only when ci.logs is on in
// the person's layer and, when the account's own home is another folder,
// in that layer too (R12). An absent account home sends none.
func TestCILogsOffByDefault(t *testing.T) {
	on := true
	personal := t.TempDir()
	withLogs := &config.User{}
	withLogs.AI.Features.CI.Logs = &on
	account := t.TempDir()
	writeUser := func(dir, yml string) {
		if err := os.WriteFile(filepath.Join(dir, "config.yml"), []byte(yml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	restore := ciAccountHome
	t.Cleanup(func() { ciAccountHome = restore })
	for _, c := range []struct {
		name    string
		user    *config.User
		account string // "" same home; "-" absent
		yml     string
		want    bool
	}{
		{"nothing set", &config.User{}, "", "", false},
		{"no user", nil, "", "", false},
		{"personal only, one home", withLogs, "", "", true},
		{"personal on, account off", withLogs, account, "ai:\n  features:\n    ci:\n      harness: h\n", false},
		{"both on", withLogs, account, "ai:\n  features:\n    ci:\n      logs: true\n", true},
		{"account home absent", withLogs, "-", "", false},
		{"account on, personal off", &config.User{}, account, "ai:\n  features:\n    ci:\n      logs: true\n", false},
	} {
		acct := c.account
		switch acct {
		case "":
			acct = personal
		case "-":
			acct = filepath.Join(t.TempDir(), "missing")
		default:
			writeUser(acct, c.yml)
		}
		ciAccountHome = func() string { return acct }
		if got := ciLogs(&app.App{User: c.user, Home: personal}); got != c.want {
			t.Errorf("%s: logs %v, want %v", c.name, got, c.want)
		}
	}
	// The test binary reads no account home of its own.
	ciAccountHome = restore
	if ciAccountHome() != "" {
		t.Fatal("a test read the account's own home")
	}
}

func ciTargets() ai.Context {
	return ai.Context{Targets: []ai.Target{{Index: 1, Kind: "file", ID: "api/quota.go", Label: "api/quota.go"}}}
}

// Findings follow phase 9's rules: an index out of range is dropped with
// an issue, file 0 is the change as a whole. Triage makes no candidate.
func TestCIFindings(t *testing.T) {
	c := ciTargets()
	f := ciFeature{}
	ans := f.Answer()
	if err := json.Unmarshal([]byte(f.Example()), ans); err != nil {
		t.Fatal(err)
	}
	summary, findings, issues := f.Findings(c, ans)
	if summary == "" || len(findings) != 1 || findings[0].Target == nil || findings[0].Target.Label != "api/quota.go" || len(issues) != 0 {
		t.Fatalf("%q %+v %+v", summary, findings, issues)
	}
	ans = f.Answer()
	if err := json.Unmarshal([]byte(`{"summary":"s","findings":[{"file":0,"severity":"note","title":"flaky"},{"file":9,"severity":"high","title":"x"}]}`), ans); err != nil {
		t.Fatal(err)
	}
	_, findings, issues = f.Findings(c, ans)
	if len(findings) != 1 || findings[0].Target != nil || len(issues) != 1 || issues[0].Code != "unknown_target" {
		t.Fatalf("%+v %+v", findings, issues)
	}
	if cands, _ := f.Candidates(c, ans); cands != nil {
		t.Fatal("ci makes no candidate")
	}
	if f.ID() != ai.FeatureCI || f.Task() == "" {
		t.Fatal("wrong feature")
	}
}

func TestCIPartCaps(t *testing.T) {
	f := ciFeature{}
	for kind, want := range map[ai.PartKind]int{ai.PartChecks: ai.MaxCIOutput, ai.PartLog: ai.MaxCILog, ai.PartDiff: 64 << 10, ai.PartFiles: 0} {
		if got, per := f.PartCap(ai.Part{Kind: kind}); got != want || per != 0 {
			t.Errorf("%s: cap %d/%d, want %d", kind, got, per, want)
		}
	}
}
