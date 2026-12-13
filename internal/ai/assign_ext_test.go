package ai_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/ai/aitest"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/config"
)

// An answer that is not JSON is shown without an assignment's value.
func TestShownAnswerRedactsAssignments(t *testing.T) {
	aitest.Use(t, &aitest.Feature{})
	tf := targetsFile(t, nil, map[string]any{"paths": []string{"a.go"}})
	d := finish(t, tf, "end_turn", "not json: pass\u200bword=hunter2zz && deploy")
	if strings.Contains(d.Answer, "hunter2zz") || !strings.Contains(d.Answer, "&& deploy") {
		t.Errorf("shown %q", d.Answer)
	}
}

// Prose in a target label or a part's name never refuses a draft: it is
// redacted, and the prepared prompt passes the last check. A quoted
// secret in a label still refuses (TestSecretLabelsRefuse).
func TestProseTargetLabelsPrepare(t *testing.T) {
	r := newRig(t, acptest.Draft(), commitOn())
	diff := "diff --git a/n.txt b/n.txt\n--- a/n.txt\n+++ b/n.txt\n@@ -1 +1 @@\n-a\n+b\n"
	for _, label := range []string{"API key: stored in vault", "Rotate the password: done"} {
		t.Run(label, func(t *testing.T) {
			aitest.Use(t, &aitest.Feature{
				Targets: []ai.Target{{Index: 1, Kind: "section", ID: label, Label: label}},
				Parts:   []ai.Part{{Kind: ai.PartDiff, Label: label, Source: "git", Text: diff}},
			})
			p, err := ai.Prepare(person(), r.a, r.o, ai.Request{Feature: ai.FeatureCommit})
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if strings.Contains(p.Prompt(), "stored in") || strings.Contains(p.Prompt(), "password: done") {
				t.Errorf("the label's value is sent")
			}
			if p.Manifest.Targets[0].ID != label {
				t.Errorf("target ID changed to %q", p.Manifest.Targets[0].ID)
			}
		})
	}
}

// A ticket's description that no part carries is still shown in the
// manifest without an assignment's value; the hint, a part, is redacted
// as it is sent.
func TestManifestTextRedactsAssignments(t *testing.T) {
	r := newRig(t, acptest.Draft(), config.UserAIFeatures{Ticket: config.UserAIFeature{Harness: "drafter"}})
	aitest.Use(t, &aitest.Feature{FeatureID: ai.FeatureTicket, GatherFn: func(context.Context, *app.App, ai.Request) ([]ai.Part, error) {
		return nil, nil
	}})
	p, err := ai.Prepare(person(), r.a, r.o, ai.Request{Feature: ai.FeatureTicket, Text: "set pass\u200bword=hunter2zz then deploy", Hint: "API_TOKEN=\x1b[0mhunter3zz"})
	if err != nil {
		t.Fatal(err)
	}
	if m := p.Manifest; strings.Contains(m.Text, "hunter2zz") || !strings.Contains(m.Text, "then deploy") || strings.Contains(m.Hint, "hunter3zz") {
		t.Errorf("manifest text %q, hint %q", m.Text, m.Hint)
	}
	if strings.Contains(p.Prompt(), "hunter3zz") {
		t.Error("the hint's value is sent")
	}
}

// taskFeature is a feature whose own task holds an assignment, which no
// filter step touches: the last check on the built prompt refuses it.
type taskFeature struct{ *aitest.Feature }

func (taskFeature) Task() string { return "Write it. TOKEN=abc123xyz" }

func TestLastCheckRefusesUnredactedPrompt(t *testing.T) {
	r := newRig(t, acptest.Draft(), commitOn())
	restore := ai.Replace(taskFeature{&aitest.Feature{}})
	t.Cleanup(restore)
	_, err := ai.Prepare(person(), r.a, r.o, ai.Request{Feature: ai.FeatureCommit})
	if code(t, err) != ai.CodeSecretInContext {
		t.Fatalf("prepared: %v", err)
	}
}

// An escape right before a token shape does not hide it from the shown
// answer: Redact runs before Sanitize strips the escape.
func TestShownAnswerRedactsTokenAfterEscape(t *testing.T) {
	aitest.Use(t, &aitest.Feature{})
	tf := targetsFile(t, nil, map[string]any{"paths": []string{"a.go"}})
	tok := "gh" + "p_" + strings.Repeat("Q", 24)
	d := finish(t, tf, "end_turn", "not json \x1b"+tok+" end")
	if strings.Contains(d.Answer, strings.Repeat("Q", 24)) || !strings.Contains(d.Answer, "end") {
		t.Errorf("shown %q", d.Answer)
	}
}
