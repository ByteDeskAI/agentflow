package features_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
)

// A secret split by a hidden character: each half passes the secret check.
var (
	hiddenSplit  = "pass\u200bword = \"abcdefghijklmnop\""
	hiddenJoined = "password = \"abcdefghijklmnop\""
	// hiddenJoinedJSON is hiddenJoined inside a JSON string.
	hiddenJoinedJSON = `password = \"abcdefghijklmnop\"`
)

// hiddenNotJoined fails when anything a prepared draft sends or stores holds
// the joined secret, and when the manifest does not show the hidden
// character as <U+200B>.
func hiddenNotJoined(t *testing.T, what string, p ai.Prepared) {
	t.Helper()
	m, _ := json.Marshal(p.Manifest)
	stored := map[string]string{"prompt": p.Prompt(), "manifest": string(m), "targets file": string(p.Targets()), "record": ai.Record(p.Manifest),
		// The transcript keeps the record as aisession.Sanitize leaves it.
		"stored record": aisession.Sanitize(ai.Record(p.Manifest), 0), "stored prompt": aisession.Sanitize(p.Prompt(), 0)}
	for name, s := range stored {
		if strings.Contains(s, hiddenJoined) || strings.Contains(s, hiddenJoinedJSON) || ai.SecretText(s) {
			t.Errorf("%s: the %s holds the joined secret", what, name)
		}
	}
	if !strings.Contains(string(m), "U+200B") {
		t.Errorf("%s: the manifest does not show the hidden character:\n%s", what, m)
	}
}

// The ac feature keeps a criterion's hidden character for the framework,
// which shows it.
func TestHiddenCharacterCriterion(t *testing.T) {
	r := newRig(t)
	r.ticket(t, "Acceptance criteria\n[ ] Keep "+hiddenSplit+" out\n")
	write(t, r.wt, "notes.txt", "hello\n")
	git(t, r.wt, "add", "notes.txt")
	p := r.mustPrepare(t, ai.Request{Feature: ai.FeatureAC})
	hiddenNotJoined(t, "ac", p)
	shownID(t, "ac", p, "Keep "+hiddenSplit+" out")
}

// shownID fails unless the manifest shows the first target's ID with its
// hidden character visible and the targets file, which Finish reads to
// apply the answer, keeps the exact ID.
func shownID(t *testing.T, what string, p ai.Prepared, exact string) {
	t.Helper()
	got := p.Manifest.Targets[0]
	if !strings.Contains(got.ID, "<U+200B>") || !strings.Contains(got.Label, "<U+200B>") {
		t.Errorf("%s: manifest target %+v does not show the hidden character", what, got)
	}
	var tf struct {
		Targets []ai.Target `json:"targets"`
	}
	if err := json.Unmarshal(p.Targets(), &tf); err != nil || len(tf.Targets) == 0 || tf.Targets[0].ID != exact {
		t.Errorf("%s: targets file %s (%v) does not keep the exact ID", what, p.Targets(), err)
	}
}

// A template heading with a hidden character is shown in the manifest and
// stored in the transcript without joining, and kept exact for Finish.
func TestHiddenCharacterTicketHeading(t *testing.T) {
	r := newRig(t)
	heading, _ := json.Marshal(hiddenSplit)
	write(t, r.wt, "catalog.json", `[{"name":"bug","revision":"1","sections":[{"heading":`+string(heading)+`}]}]`)
	write(t, r.wt, ".agentflow/config.yml", "commit: {require_key: false}\ntask_management:\n  provider: filesystem\n  templates: {catalog: catalog.json, default: {name: bug, revision: '1'}}\n")
	p := r.mustPrepare(t, ai.Request{Feature: ai.FeatureTicket, Text: "Greet people"})
	hiddenNotJoined(t, "ticket", p)
	shownID(t, "ticket", p, hiddenSplit)
}

// A changed file whose name holds a hidden character, left out of the
// commit and PR diffs as generated, is shown with it visible.
func TestHiddenCharacterFileName(t *testing.T) {
	r := newRig(t)
	dir := strings.ReplaceAll(hiddenSplit, " ", "_")
	dir = strings.ReplaceAll(dir, `"`, "")
	write(t, r.wt, filepath.Join(dir, "go.sum"), "example.com/m v1 h1:x\n")
	git(t, r.wt, "add", ".")
	check := func(what string, p ai.Prepared) {
		t.Helper()
		m, _ := json.Marshal(p.Manifest)
		joined := strings.ReplaceAll(dir, "\u200b", "")
		for _, s := range []string{p.Prompt(), string(m), ai.Record(p.Manifest)} {
			if strings.Contains(s, joined) {
				t.Errorf("%s: a name is sent or stored with its hidden character deleted", what)
			}
		}
		if !strings.Contains(string(m), "U+200B") {
			t.Errorf("%s: the manifest does not show the hidden character:\n%s", what, m)
		}
	}
	check("commit", r.mustPrepare(t, ai.Request{Feature: ai.FeatureCommit}))
	git(t, r.wt, "commit", "-q", "-m", "feat: add sums")
	check("pr", r.mustPrepare(t, ai.Request{Feature: ai.FeaturePR}))
}

// The ticket feature passes a template heading with its hidden character.
func TestHiddenCharacterTemplateHeading(t *testing.T) {
	f := ticketFeature(t, ai.FeatureTicket)
	a := ticketApp(t, "  provider: filesystem\n  templates: {catalog: catalog.json, default: {name: bug, revision: '1'}}\n")
	heading, _ := json.Marshal(hiddenSplit)
	catalog := `[{"name":"bug","revision":"1","sections":[{"heading":` + string(heading) + `}]}]`
	if err := os.WriteFile(filepath.Join(a.Repo.Dir, "catalog.json"), []byte(catalog), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := f.Gather(context.Background(), a, ai.Request{Feature: ai.FeatureTicket, Text: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Targets) != 1 || c.Targets[0].Label != hiddenSplit {
		t.Errorf("targets %+v: the feature changed the heading", c.Targets)
	}
}

// The reply feature passes a thread's author with its hidden character.
func TestHiddenCharacterThreadLabel(t *testing.T) {
	f := ticketFeature(t, ai.FeatureReply)
	a := replyRepo(t, replyThread("PRRT_one", "a.go", "al\u200bice", "Why?", 3, false))
	c, err := f.Gather(context.Background(), a, ai.Request{Feature: ai.FeatureReply})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Targets) != 1 || c.Targets[0].Label != "a.go:3, al\u200bice" {
		t.Errorf("targets %+v: the feature deleted the hidden character", c.Targets)
	}
}
