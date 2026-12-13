package settings_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/settings"
)

const issuesConfig = `# repository settings
task_management:
  provider: github-issues
  settings:
    repository: acme/widgets
    transitions: {pr.merged: closed, "#done": none}
  templates:
    catalog: .agentflow/task-templates.json
    default: {name: engineering-task, revision: "1"}
`

const jiraSite = "https://acme.atlassian.net"

func (f *fixture) config(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.dir, ".agentflow", "config.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// write replaces the repository file, with the template catalog beside it.
func (f *fixture) write(t *testing.T, content string) {
	t.Helper()
	for name, body := range map[string]string{
		"config.yml":          content,
		"task-templates.json": `[{"name":"engineering-task","revision":"1","required":["title"],"sections":[{"heading":"Objective"}]}]`,
	} {
		if err := os.WriteFile(filepath.Join(f.dir, ".agentflow", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *fixture) fields(t *testing.T, req settings.FieldsRequest) []string {
	t.Helper()
	view, err := f.svc.Fields(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, field := range view.Fields {
		name := field.ID
		if field.Provider != "" {
			name += " [" + field.Provider + "]"
		}
		out = append(out, name)
	}
	return out
}

func removed(pv settings.Preview) []string {
	var out []string
	for _, c := range pv.Changes {
		if c.Implied && !c.After.Set {
			out = append(out, c.ID)
		}
	}
	slices.Sort(out)
	return out
}

func switchTo(t *testing.T, f *fixture, edits ...settings.Edit) settings.Preview {
	t.Helper()
	pv, err := f.svc.Preview(t.Context(), settings.ChangeSet{Edits: edits, Repo: settings.RepoTarget{Mode: settings.RepoWorktree}})
	if err != nil {
		t.Fatal(err)
	}
	return pv
}

func TestFieldsListsWhatTheSelectedProvidersUse(t *testing.T) {
	f := newFixture(t, "task-1")
	f.write(t, issuesConfig)
	got := f.fields(t, settings.FieldsRequest{})
	for _, want := range []string{
		"repo:task_management.provider",
		"repo:knowledge_base.provider",
		"repo:task_management.settings.repository [github-issues]",
		"repo:task_management.settings.labels [github-issues]",
		"repo:task_management.templates.catalog",
		"repo:commit.types",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, hidden := range []string{
		// A shared path counts only for the selected provider.
		"repo:task_management.settings.repository [repository]",
		"repo:task_management.settings.transitions [asana]",
		"repo:task_management.settings.site [jira]",
		"repo:knowledge_base.settings.directory [repository]",
		"repo:jira.site", "repo:jira.projects", "repo:confluence.site", "repo:flow_map", "personal:atlassian.email",
	} {
		if slices.Contains(got, hidden) {
			t.Errorf("lists %s", hidden)
		}
	}
	all := f.fields(t, settings.FieldsRequest{All: true})
	if !slices.Contains(all, "repo:task_management.settings.site [jira]") || !slices.Contains(all, "repo:flow_map") {
		t.Error("All leaves settings out")
	}
	// A named setting nothing reads is still described.
	named := f.fields(t, settings.FieldsRequest{IDs: []string{"repo:task_management.settings.site", "repo:task_management.settings.repository"}})
	if !slices.Equal(named, []string{"repo:task_management.settings.repository [github-issues]", "repo:task_management.settings.site [jira]"}) &&
		!slices.Equal(named, []string{"repo:task_management.settings.site [jira]", "repo:task_management.settings.repository [github-issues]"}) {
		t.Errorf("named %v", named)
	}
}

func TestFieldsKeepsAStoredValueNothingReads(t *testing.T) {
	f := newFixture(t, "task-1")
	f.write(t, "task_management:\n  provider: github-issues\njira:\n  site: "+jiraSite+"\n")
	view, err := f.svc.Fields(t.Context(), settings.FieldsRequest{Modified: true})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(view.Values, func(v settings.FieldValue) bool { return v.ID == "repo:jira.site" })
	if i < 0 || view.Values[i].Active || !view.Values[i].Layer.Set {
		t.Fatalf("values %+v", view.Values)
	}
}

func TestAtlassianSettingsApplyToJiraOrConfluence(t *testing.T) {
	f := newFixture(t, "task-1")
	f.write(t, "knowledge_base:\n  provider: confluence\n")
	got := f.fields(t, settings.FieldsRequest{})
	for _, want := range []string{"repo:jira.site", "repo:confluence.site", "personal:atlassian.email"} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %s", want)
		}
	}
	if slices.Contains(got, "repo:jira.projects") || slices.Contains(got, "repo:flow_map") {
		t.Errorf("Confluence alone lists Jira's settings")
	}
}

func TestSwitchRemovesWhatTheNewProviderDoesNotUse(t *testing.T) {
	f := newFixture(t, "task-1")
	f.write(t, issuesConfig)
	cs := []settings.Edit{set("repo:task_management.provider", "jira"), set("repo:task_management.settings.site", jiraSite)}
	pv := switchTo(t, f, cs...)
	if pv.Status != settings.StatusOK {
		t.Fatalf("status %s %+v", pv.Status, pv.Diagnostics)
	}
	want := []string{
		"repo:task_management.settings.repository",
		"repo:task_management.settings.transitions",
		"repo:task_management.templates.catalog",
		"repo:task_management.templates.default.name",
		"repo:task_management.templates.default.revision",
	}
	if got := removed(pv); !slices.Equal(got, want) {
		t.Fatalf("removed %v, want %v", got, want)
	}
	if len(pv.Switches) != 1 || pv.Switches[0].From != "github-issues" || pv.Switches[0].To != "jira" {
		t.Errorf("switches %+v", pv.Switches)
	}
	if len(pv.Confirm) != 0 {
		t.Errorf("a removal needs no extra confirmation: %+v", pv.Confirm)
	}

	// The confirmation lists the removals beside the changes.
	out, err := f.svc.Save(t.Context(), settings.ChangeSet{Edits: cs, Repo: settings.RepoTarget{Mode: settings.RepoWorktree}}, "", f.app.GateOperation)
	if err != nil {
		t.Fatal(err)
	}
	var pending struct {
		Summary struct {
			Changes []struct{ ID string }
			Removes []struct{ ID string }
		}
	}
	raw, _ := json.Marshal(out)
	if err := json.Unmarshal(raw, &pending); err != nil {
		t.Fatal(err)
	}
	if len(pending.Summary.Changes) != 2 || len(pending.Summary.Removes) != len(want) {
		t.Errorf("summary %s", raw)
	}
	if got := f.config(t); got != issuesConfig {
		t.Fatalf("the file changed before the confirmation:\n%s", got)
	}

	f.save(t, settings.ChangeSet{Edits: cs, Repo: settings.RepoTarget{Mode: settings.RepoWorktree}})
	state, err := f.svc.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if state.LastSave == nil || state.LastSave.Removed != len(want) {
		t.Errorf("the last save does not count its removals: %+v", state.LastSave)
	}
	got := f.config(t)
	for _, gone := range []string{"repository: acme", "transitions", "templates", "engineering-task"} {
		if strings.Contains(got, gone) {
			t.Errorf("the file still holds %q:\n%s", gone, got)
		}
	}
	if !strings.Contains(got, `provider: "jira"`) || !strings.Contains(got, jiraSite) || !strings.Contains(got, "# repository settings") {
		t.Errorf("file:\n%s", got)
	}

	// Undo puts everything back, a second undo removes it again, and
	// neither asks for anything or warns about the provider order.
	for _, round := range []struct {
		name string
		want []string
		gone []string
	}{
		{"undo", []string{`provider: "github-issues"`, "acme/widgets", "pr.merged", "engineering-task", "task-templates.json"}, []string{jiraSite}},
		{"redo", []string{`provider: "jira"`, jiraSite}, []string{"acme/widgets", "templates"}},
		{"undo again", []string{`provider: "github-issues"`, "acme/widgets", "engineering-task"}, []string{jiraSite}},
	} {
		preview, err := f.svc.PreviewUndo(t.Context(), settings.UndoRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range preview.Diagnostics {
			if d.Severity != settings.SeverityInfo {
				t.Errorf("%s: %+v", round.name, d)
			}
		}
		if _, ok := f.undo(t, settings.UndoRequest{}).(settings.SaveResult); !ok {
			t.Fatalf("%s did not save", round.name)
		}
		got := f.config(t)
		for _, s := range round.want {
			if !strings.Contains(got, s) {
				t.Errorf("%s: missing %q:\n%s", round.name, s, got)
			}
		}
		for _, s := range round.gone {
			if strings.Contains(got, s) {
				t.Errorf("%s: still holds %q:\n%s", round.name, s, got)
			}
		}
	}
}

func TestSwitchKeepsWhatTheNewProviderAccepts(t *testing.T) {
	f := newFixture(t, "task-1")
	f.write(t, "task_management:\n  provider: repository\n  settings:\n    repository: acme/tasks\n    directory: work\n    scope: team\n    transitions: {pr.merged: closed}\n")
	pv := switchTo(t, f, set("repo:task_management.provider", "filesystem"))
	want := []string{"repo:task_management.settings.directory", "repo:task_management.settings.repository"}
	if got := removed(pv); !slices.Equal(got, want) {
		t.Fatalf("removed %v, want %v (%+v)", got, want, pv.Diagnostics)
	}
	kept := slices.Sorted(slices.Values(pv.Switches[0].Kept))
	if !slices.Equal(kept, []string{"repo:task_management.settings.scope", "repo:task_management.settings.transitions"}) {
		t.Errorf("kept %v", kept)
	}
	// The confirmation lists them with their values.
	out, err := f.svc.Save(t.Context(), settings.ChangeSet{Edits: []settings.Edit{set("repo:task_management.provider", "filesystem")}, Repo: settings.RepoTarget{Mode: settings.RepoWorktree}}, "", f.app.GateOperation)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	var pending struct {
		Summary struct {
			Keeps []struct {
				ID    string
				Value settings.Value
			}
		}
	}
	if err := json.Unmarshal(raw, &pending); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, k := range pending.Summary.Keeps {
		got[k.ID] = string(k.Value.JSON)
	}
	if got["repo:task_management.settings.scope"] != `"team"` || got["repo:task_management.settings.transitions"] != `{"pr.merged":"closed"}` {
		t.Errorf("keeps %v: %s", got, raw)
	}
}

// A required setting that only the person's own provider definitions give is
// accepted with a warning: the committed file would not carry it.
func TestSwitchWarnsWhenARequiredSettingIsOnlyPersonal(t *testing.T) {
	f := newFixture(t, "task-1")
	f.write(t, issuesConfig)
	if err := os.MkdirAll(filepath.Join(f.home, "providers"), 0o700); err != nil {
		t.Fatal(err)
	}
	definition := "version: 1\nproviders:\n  jira:\n    task_management:\n      settings: {site: " + jiraSite + "}\n"
	if err := os.WriteFile(filepath.Join(f.home, "providers", "jira.yml"), []byte(definition), 0o600); err != nil {
		t.Fatal(err)
	}
	warned := func(pv settings.Preview) bool {
		return slices.ContainsFunc(pv.Diagnostics, func(d settings.Diagnostic) bool {
			return d.Severity == settings.SeverityWarning && d.ID == "repo:task_management.settings.site" && strings.Contains(d.Message, "your own provider definitions")
		})
	}
	pv := switchTo(t, f, set("repo:task_management.provider", "jira"))
	if pv.Status != settings.StatusOK || !warned(pv) {
		t.Fatalf("%s %+v", pv.Status, pv.Diagnostics)
	}
	pv = switchTo(t, f, set("repo:task_management.provider", "jira"), set("repo:task_management.settings.site", jiraSite))
	if pv.Status != settings.StatusOK || warned(pv) {
		t.Fatalf("a value in the repository still warns: %s %+v", pv.Status, pv.Diagnostics)
	}
}

// A value at a shared path that the new provider has but rejects is removed.
func TestSwitchRemovesARejectedValue(t *testing.T) {
	f := newFixture(t, "task-1")
	f.write(t, "task_management:\n  provider: github-issues\n  settings:\n    transitions: {pr.merged: closed}\n")
	pv := switchTo(t, f, set("repo:task_management.provider", "asana"), set("repo:task_management.settings.project", "120"))
	if got := removed(pv); !slices.Equal(got, []string{"repo:task_management.settings.transitions"}) || pv.Status != settings.StatusOK {
		t.Fatalf("removed %v, %s %+v", got, pv.Status, pv.Diagnostics)
	}
}

func TestSwitchNeedsTheRequiredSettings(t *testing.T) {
	f := newFixture(t, "task-1")
	f.write(t, issuesConfig)
	pv := switchTo(t, f, set("repo:task_management.provider", "jira"))
	if pv.Status != settings.StatusInvalid || !has(codes(pv), "error:required") {
		t.Fatalf("%s %+v", pv.Status, pv.Diagnostics)
	}
	i := slices.IndexFunc(pv.Diagnostics, func(d settings.Diagnostic) bool { return d.Code == settings.CodeRequired })
	if d := pv.Diagnostics[i]; d.ID != "repo:task_management.settings.site" || d.Edit != 0 {
		t.Errorf("diagnostic %+v", d)
	}
	// A value the file already has counts, and so does a clearing edit.
	f.write(t, issuesConfig+"jira:\n  site: "+jiraSite+"\n")
	if pv := switchTo(t, f, set("repo:task_management.provider", "jira")); pv.Status != settings.StatusOK {
		t.Errorf("the legacy Jira site does not count: %+v", pv.Diagnostics)
	}
	if pv := switchTo(t, f, set("repo:knowledge_base.provider", "confluence")); pv.Status != settings.StatusOK {
		t.Errorf("Confluence does not take the Jira site: %+v", pv.Diagnostics)
	}
}

// Turning a role off removes its settings; a core setting another selected
// provider reads stays, and personal settings are never removed.
func TestSwitchLeavesSharedAndPersonalSettings(t *testing.T) {
	f := newFixture(t, "task-1")
	if err := os.WriteFile(filepath.Join(f.home, "config.yml"), []byte("atlassian:\n  email: me@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.reopen(t)
	const both = "task_management:\n  provider: jira\nknowledge_base:\n  provider: confluence\njira:\n  site: " + jiraSite + "\n  projects: [PLAT]\n"
	f.write(t, both)
	pv := switchTo(t, f, set("repo:task_management.provider", "none"))
	if got := removed(pv); !slices.Equal(got, []string{"repo:jira.projects"}) || pv.Status != settings.StatusOK {
		t.Fatalf("removed %v, %s %+v", got, pv.Status, pv.Diagnostics)
	}
	pv = switchTo(t, f, set("repo:task_management.provider", "none"), set("repo:knowledge_base.provider", "none"))
	if got := removed(pv); !slices.Equal(got, []string{"repo:jira.projects", "repo:jira.site"}) {
		t.Fatalf("removed %v (%+v)", got, pv.Diagnostics)
	}
}

func TestSelectingTheSameProviderRemovesNothing(t *testing.T) {
	f := newFixture(t, "task-1")
	f.write(t, issuesConfig)
	pv := switchTo(t, f, set("repo:task_management.provider", "github-issues"))
	if len(pv.Changes) != 0 || len(pv.Switches) != 0 {
		t.Fatalf("preview %+v", pv)
	}
}

// Leaving Jira removes a local flow map; the built-in one is remote, so the
// removal needs no file, and undo restores the path.
func TestSwitchRemovesALocalFlowMap(t *testing.T) {
	f := newFixture(t, "task-1")
	f.write(t, "task_management:\n  provider: jira\nflow_map: .agentflow/flow-map.yml\n")
	if err := os.WriteFile(filepath.Join(f.dir, ".agentflow", "flow-map.yml"), []byte("projects: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cs := settings.ChangeSet{Edits: []settings.Edit{set("repo:task_management.provider", "none")}, Repo: settings.RepoTarget{Mode: settings.RepoWorktree}}
	pv := switchTo(t, f, cs.Edits...)
	if got := removed(pv); pv.Status != settings.StatusOK || !slices.Equal(got, []string{"repo:flow_map"}) {
		t.Fatalf("removed %v, %s %+v", got, pv.Status, pv.Diagnostics)
	}
	f.save(t, cs)
	if got := f.config(t); strings.Contains(got, "flow_map") {
		t.Fatalf("file:\n%s", got)
	}
	if _, ok := f.undo(t, settings.UndoRequest{}).(settings.SaveResult); !ok || !strings.Contains(f.config(t), ".agentflow/flow-map.yml") {
		t.Fatalf("undo did not restore the flow map:\n%s", f.config(t))
	}
}

// Undo with skip_conflicts leaves a value changed since the save. The switch
// back must not remove it as something the restored provider does not use:
// the undo refuses instead.
func TestUndoSkippingConflictsNeverRemovesTheChangedValue(t *testing.T) {
	f := newFixture(t, "task-1")
	f.write(t, issuesConfig)
	f.save(t, settings.ChangeSet{Edits: []settings.Edit{set("repo:task_management.provider", "jira"), set("repo:task_management.settings.site", jiraSite)}, Repo: settings.RepoTarget{Mode: settings.RepoWorktree}})
	const newer = "https://newer.atlassian.net"
	f.write(t, strings.Replace(f.config(t), jiraSite, newer, 1))
	before := f.config(t)

	req := settings.UndoRequest{SkipConflicts: true}
	pv, err := f.svc.PreviewUndo(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if pv.Status != settings.StatusConflict {
		t.Errorf("status %s %+v", pv.Status, pv.Diagnostics)
	}
	if !slices.ContainsFunc(pv.Diagnostics, func(d settings.Diagnostic) bool {
		return d.Code == settings.CodeConflict && d.Edit < 0 && d.ID == "repo:task_management.settings.site"
	}) {
		t.Errorf("the refusal does not name the value: %+v", pv.Diagnostics)
	}
	if got := removed(pv); slices.Contains(got, "repo:task_management.settings.site") {
		t.Errorf("the preview removes the newer value: %v", got)
	}
	if _, ok := f.undo(t, req).(settings.SaveResult); ok {
		t.Error("the undo saved")
	}
	if got := f.config(t); got != before {
		t.Errorf("the file changed:\n%s", got)
	}
}
