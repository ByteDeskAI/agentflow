package features_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/app"
)

const reportJira = "  provider: jira\n  settings: {site: https://tasks.example, projects: [PLAT]}\n"

// reportRepo is a branch with the configured author's commits on PLAT-1 and
// PLAT-2, and every HTTP request answered by serve.
func reportRepo(t *testing.T, config string, serve func(w http.ResponseWriter, r *http.Request)) *app.App {
	t.Helper()
	a := ticketApp(t, config)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = a.Repo.Dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("config", "user.name", "Dev")
	git("config", "user.email", "dev@example.com")
	git("commit", "-q", "--allow-empty", "-m", "chore: init")
	git("switch", "-q", "-c", "topic")
	git("commit", "-q", "--allow-empty", "-m", "feat(PLAT-2): add the limit")
	git("commit", "-q", "--allow-empty", "-m", "fix(PLAT-1): round the quota <dev@example.com>")
	transport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = transport })
	http.DefaultTransport = replyTransport{http.HandlerFunc(serve)}
	return a
}

// noRequests fails the test on any request: nothing is read or posted.
func noRequests(t *testing.T) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusNotFound)
	}
}

func reportPart(t *testing.T, c ai.Context, kind ai.PartKind, label string) ai.Part {
	t.Helper()
	for _, p := range c.Parts {
		if p.Kind == kind && (label == "" || p.Label == label) {
			return p
		}
	}
	t.Fatalf("no %s part %q: %+v", kind, label, c.Parts)
	return ai.Part{}
}

func TestStandupGatherAndReport(t *testing.T) {
	a := reportRepo(t, "  provider: none\n", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/user":
			fmt.Fprint(w, `{"login":"me"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/search/issues" && strings.Contains(r.URL.Query().Get("q"), " reviewed-by:me "):
			fmt.Fprint(w, `{"items":[{"number":3,"title":"feat: their change","state":"open"}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/search/issues":
			fmt.Fprint(w, `{"items":[{"number":2,"title":"fix: my change\ninjected line","state":"closed"}]}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
	})
	if out, err := exec.Command("git", "-C", a.Repo.Dir, "remote", "add", "origin", "git@github.com:team/app.git").CombinedOutput(); err != nil {
		t.Fatalf("git remote: %v %s", err, out)
	}
	t.Setenv("GH_TOKEN", "fixture")
	f := ticketFeature(t, ai.FeatureStandup)
	c, err := f.Gather(t.Context(), a, ai.Request{Feature: ai.FeatureStandup})
	if err != nil {
		t.Fatal(err)
	}
	commits := reportPart(t, c, ai.PartCommits, "").Text
	if commits != "- fix(PLAT-1): round the quota <address>\n- feat(PLAT-2): add the limit\n- chore: init\n" {
		t.Errorf("commits %q", commits)
	}
	if pulls := reportPart(t, c, ai.PartPRs, "").Text; pulls != "- fix: my change injected line (closed)\n- reviewed: feat: their change\n" {
		t.Errorf("pulls %q", pulls)
	}
	if len(c.Parts) != 2 || c.Targets != nil {
		t.Errorf("no task provider, so no task part and no target: %+v %+v", c.Parts, c.Targets)
	}

	d := ticketFinish(t, ai.FeatureStandup, c, acptest.DraftAnswers[acptest.DraftValid]["standup"])
	if d.State != ai.DraftReady || !strings.HasPrefix(d.Report, "Added notes.txt") || len(d.Candidates) != 0 || d.Answer != "" {
		t.Errorf("draft %+v", d)
	}
	d = ticketFinish(t, ai.FeatureStandup, c, acptest.DraftAnswers[acptest.DraftInvalid]["standup"])
	if d.State != ai.DraftInvalid || d.Report != "" || !slices.Contains(ticketCodes(d.Issues), "empty_report") || len(d.Candidates) != 0 {
		t.Errorf("invalid draft %+v", d)
	}
	long, _ := json.Marshal(map[string]string{"report": strings.Repeat("word\n", ai.MaxReport)})
	d = ticketFinish(t, ai.FeatureStandup, c, string(long))
	if d.State != ai.DraftReady || len(d.Report) > ai.MaxReport || !slices.Contains(ticketCodes(d.Warnings), ai.IssueCut) {
		t.Errorf("long report: %d bytes, %+v", len(d.Report), d.Warnings)
	}
	// Split so that agentflow's own secret scan does not read it as a key.
	pem := "-----BEGIN RSA PRIVATE" + " KEY-----"
	d = ticketFinish(t, ai.FeatureStandup, c, `{"report": "`+pem+`\nMIIBOgIBAAJBAKj34GkxFhD9\n"}`)
	if b, _ := json.Marshal(d); strings.Contains(string(b), "MIIBOgIBAAJ") || !slices.Contains(ticketCodes(d.Issues), ai.IssueSecretInDraft) {
		t.Errorf("a secret is shown: %s", b)
	}
}

// EOD gives one eod.post candidate and posts nothing (ADR "Phase 10B demo
// and gate").
func TestEODCandidateOnly(t *testing.T) {
	a := reportRepo(t, reportJira, noRequests(t))
	f := ticketFeature(t, ai.FeatureEOD)
	c, err := f.Gather(t.Context(), a, ai.Request{Feature: ai.FeatureEOD})
	if err != nil {
		t.Fatal(err)
	}
	want := []ai.Target{{Index: 1, Kind: "task", ID: "PLAT-1", Label: "PLAT-1"}, {Index: 2, Kind: "task", ID: "PLAT-2", Label: "PLAT-2"}}
	if !reflect.DeepEqual(c.Targets, want) || len(c.Parts) != 2 {
		t.Fatalf("targets %+v, parts %+v", c.Targets, c.Parts)
	}
	if text := reportPart(t, c, ai.PartCommits, "commits of task 2").Text; text != "- feat(PLAT-2): add the limit\n" {
		t.Errorf("task 2 commits %q", text)
	}

	answer := `{"notes": [
		{"task": 2, "note": "Added the limit.\nSee https://example.com = done"},
		{"task": 1, "note": "Rounded the quota."},
		{"task": 1, "note": "Another."},
		{"task": 3, "note": "Not a task."}
	]}`
	d := ticketFinish(t, ai.FeatureEOD, c, answer)
	if d.State != ai.DraftReady || len(d.Candidates) != 1 || d.Report != "" {
		t.Fatalf("draft %+v", d)
	}
	cand := d.Candidates[0]
	if cand.Operation != "eod.post" || cand.Tool != "agentflow_eod_post" || len(cand.Issues) != 0 {
		t.Errorf("candidate %+v", cand)
	}
	var input struct {
		Notes map[string]string `json:"notes"`
	}
	if err := json.Unmarshal(cand.Input, &input); err != nil {
		t.Fatal(err)
	}
	notes := map[string]string{"PLAT-1": "Rounded the quota.", "PLAT-2": "Added the limit. See https://example.com = done"}
	if !reflect.DeepEqual(input.Notes, notes) || strings.Contains(string(cand.Input), "confirm_token") {
		t.Errorf("input %s", cand.Input)
	}
	// eod post splits each word at its first "=".
	cli := []string{"agentflow", "eod", "post", "PLAT-1=" + notes["PLAT-1"], "PLAT-2=" + notes["PLAT-2"]}
	if !slices.Equal(cand.CLI, cli) {
		t.Errorf("cli %q", cand.CLI)
	}
	if got := ticketCodes(d.Issues); !slices.Equal(got, []string{"duplicate_target", "unknown_target"}) {
		t.Errorf("issues %v", got)
	}
	if got := ticketCodes(cand.Warnings); !slices.Equal(got, []string{ai.IssueLink}) {
		t.Errorf("warnings %v", got)
	}

	// A task is answered once, even when its first note is empty.
	d = ticketFinish(t, ai.FeatureEOD, c, `{"notes": [{"task": 1, "note": " "}, {"task": 1, "note": "Second try."}]}`)
	if d.State != ai.DraftInvalid || len(d.Candidates) != 0 || !slices.Equal(ticketCodes(d.Issues), []string{"duplicate_target", "empty_note", "no_notes"}) {
		t.Errorf("empty first note: %+v", d)
	}

	d = ticketFinish(t, ai.FeatureEOD, c, acptest.DraftAnswers[acptest.DraftValid]["eod"])
	if d.State != ai.DraftReady || len(d.Candidates) != 1 {
		t.Errorf("fake agent's answer: %+v", d)
	}
	d = ticketFinish(t, ai.FeatureEOD, c, acptest.DraftAnswers[acptest.DraftInvalid]["eod"])
	if d.State != ai.DraftInvalid || len(d.Candidates) != 0 {
		t.Errorf("fake agent's invalid answer: %+v", d)
	}
}
