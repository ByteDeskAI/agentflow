package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Helms-AI/agentflow/internal/config"
)

func TestPolicyExplainWorkingCopyPublicationOptIn(t *testing.T) {
	root := newRepo(t) // This feature branch has no target remote.
	if err := os.MkdirAll(filepath.Join(root, ".agentflow"), 0o755); err != nil {
		t.Fatal(err)
	}
	workingPolicy := "policy: {max_autonomy: {remote: confirm, actions: {notify: suggest}}}"
	if err := os.WriteFile(filepath.Join(root, ".agentflow", "config.yml"), []byte(workingPolicy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("AGENTFLOW_HOME"), "config.yml"), []byte("autonomy: {remote: auto}"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	a, err := Open(ctx, root, "test")
	if err != nil {
		t.Fatal(err)
	}
	// The same connection picks up the new repository opt-in and the new
	// personal preference. Its PR target is still unreviewed.
	workingPolicy = "policy: {allow_auto_pr_publication: true, max_autonomy: {remote: confirm, actions: {notify: suggest}}}"
	if err := os.WriteFile(filepath.Join(root, ".agentflow", "config.yml"), []byte(workingPolicy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("AGENTFLOW_HOME"), "config.yml"), []byte("autonomy: {remote: auto, actions: {pr_open_draft: suggest}}"), 0o600); err != nil {
		t.Fatal(err)
	}
	listed, err := a.PolicyExplain(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	listedRules := make(map[string][]config.AutonomyDecision)
	for _, row := range listed {
		listedRules[row.Action] = row.Rules
	}
	for action, want := range map[string]config.Level{
		"pr_open": config.Confirm, "pr_open_draft": config.Confirm,
		"push": config.Confirm, "notify": config.Suggest,
	} {
		single, err := a.PolicyExplain(ctx, action)
		if err != nil || len(single) != 1 || len(single[0].Rules) == 0 {
			t.Fatalf("%s: %v, %v", action, single, err)
		}
		if !slices.Equal(single[0].Rules, listedRules[action]) {
			t.Fatalf("%s: individual and full explanations differ", action)
		}
		for _, rule := range single[0].Rules {
			wantRule := want
			if rule.Action == "pr_open_draft" {
				wantRule = config.Suggest
			}
			if rule.Level != wantRule {
				t.Errorf("%s includes %s level %s, want %s", action, rule.Action, rule.Level, wantRule)
			}
		}
	}
	// Losing the config in an opted-in session retains its last class ceiling.
	enabledSession, err := Open(ctx, root, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, ".agentflow", "config.yml")); err != nil {
		t.Fatal(err)
	}
	missing, err := enabledSession.PolicyExplain(ctx, "pr_open")
	if err != nil || len(missing) != 1 || len(missing[0].Rules) != 2 {
		t.Fatal(missing, err)
	}
	for _, rule := range missing[0].Rules {
		if rule.Level != config.Confirm {
			t.Fatalf("missing config permitted %s at %s", rule.Action, rule.Level)
		}
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("AGENTFLOW_HOME"), "config.yml"), []byte("autonomy: private-invalid-value"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := enabledSession.PolicyExplain(ctx, "pr_open"); err == nil || err.Error() != "cannot read personal approval settings" {
		t.Fatalf("invalid personal settings: %v", err)
	}
}

func TestTicketCreatePolicy(t *testing.T) {
	const providerYAML = "task_management: {provider: github-issues, settings: {repository: example/widgets}}\n"
	const optIn = "allow_auto_ticket_create: true"
	for _, tc := range []struct {
		name, provider, repo, personal string
		want                           config.Level
		mandatory, unsupported         bool
	}{
		{"opted in", providerYAML, optIn, "remote: auto", config.Auto, false, false},
		{"default", providerYAML, "", "remote: auto", config.Confirm, true, false},
		{"no provider", "", optIn, "remote: auto", config.Confirm, true, true},
		{"disabled provider", "task_management: {provider: none}\n", optIn, "remote: auto", config.Confirm, true, true},
		{"personal default", providerYAML, optIn, "", config.Confirm, false, false},
		{"personal remote confirm", providerYAML, optIn, "remote: confirm", config.Confirm, false, false},
		{"personal action suggest", providerYAML, optIn, "remote: auto, actions: {ticket_create: suggest}", config.Suggest, false, false},
		{"repository remote confirm", providerYAML, optIn + ", max_autonomy: {remote: confirm}", "remote: auto", config.Confirm, false, false},
		{"repository action suggest", providerYAML, optIn + ", max_autonomy: {actions: {ticket_create: suggest}}", "remote: auto", config.Suggest, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := newRepo(t)
			if err := os.MkdirAll(filepath.Join(dir, ".agentflow"), 0o700); err != nil {
				t.Fatal(err)
			}
			repoYAML := tc.provider + "policy: {" + tc.repo + "}\n"
			if err := os.WriteFile(filepath.Join(dir, ".agentflow", "config.yml"), []byte(repoYAML), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(os.Getenv("AGENTFLOW_HOME"), "config.yml"), []byte("autonomy: {"+tc.personal+"}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			// The remote default branch carries the same reviewed file.
			reviewedRemote(t, dir, repoYAML)
			ctx := t.Context()
			a, err := Open(ctx, dir, "test")
			if err != nil {
				t.Fatal(err)
			}
			issues := &fakeIssues{}
			a.tasks = issues
			rows, err := a.PolicyExplain(ctx, "ticket_create")
			if err != nil || len(rows) != 1 || rows[0].Mandatory != tc.mandatory {
				t.Fatalf("explanation = %+v, %v", rows, err)
			}
			rules := rows[0].Rules
			remote := rules[len(rules)-1]
			if remote.Class != "remote" || remote.Level != tc.want || remote.ForceConfirm != tc.mandatory {
				t.Fatalf("remote rule = %+v", remote)
			}

			out, err := a.CreateTicket(ctx, "example/widgets", "", "Add quota", "", "", "")
			if tc.unsupported {
				if err == nil || len(issues.writes) != 0 {
					t.Fatalf("expected disabled provider, got %+v, %v; writes %v", out, err, issues.writes)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == config.Auto {
				if result, ok := out.(map[string]string); !ok || result["key"] != "example/widgets#100" || len(issues.writes) != 1 {
					t.Fatalf("automatic creation: %+v; writes %v", out, issues.writes)
				}
				return
			}
			p, ok := out.(*Pending)
			if !ok || p.Policy == nil || *p.Policy != remote || len(issues.writes) != 0 {
				t.Fatalf("gated creation: %+v; writes %v", out, issues.writes)
			}
			wantStatus := "needs_confirmation"
			if tc.want == config.Suggest {
				wantStatus = "suggest"
			}
			if p.Status != wantStatus {
				t.Fatalf("status = %q, want %q", p.Status, wantStatus)
			}
		})
	}
}
