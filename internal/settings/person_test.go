package settings_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/configconsole"
	"github.com/Helms-AI/agentflow/internal/gitx"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
	"github.com/Helms-AI/agentflow/internal/plugin/manifest"
	"github.com/Helms-AI/agentflow/internal/policy"
	"github.com/Helms-AI/agentflow/internal/settings"
)

// R32 (ADR "Phase 10B harness sharing"): only a person takes a harness off
// personal:ai.harnesses.disabled.

const disabledID = "personal:ai.harnesses.disabled"

func asPerson(t *testing.T) context.Context {
	return aisession.WithRequester(t.Context(), aisession.Requester{Kind: aisession.RequesterPerson, Surface: aisession.SurfaceTerminal})
}

// notPersons are the callers that are not a person. A context without a
// requester is what an MCP tool call has.
func notPersons(t *testing.T) map[string]context.Context {
	with := func(kind string) context.Context {
		return aisession.WithRequester(t.Context(), aisession.Requester{Kind: kind, Surface: aisession.SurfaceCLI})
	}
	return map[string]context.Context{
		"no requester": t.Context(),
		"an agent":     with(aisession.RequesterAgent),
		"a session":    with(aisession.RequesterSession),
	}
}

// noGate fails the test when it runs: a refusal comes before the gate, so no
// token or approval gets past it.
func noGate(t *testing.T) settings.Gate {
	return func(app.OperationGate) (*app.Pending, error) {
		t.Helper()
		t.Error("the gate ran")
		return nil, errors.New("the gate ran")
	}
}

func (f *fixture) journal(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.svc.JournalPath(t.Context()))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(b)
}

// refusedNeedsPerson runs call, which must be refused needs_person and write
// neither the personal file nor the journal.
func (f *fixture) refusedNeedsPerson(t *testing.T, who string, call func() (any, error)) {
	t.Helper()
	file, journal := f.personal(t), f.journal(t)
	out, err := call()
	var r *app.AIRefusal
	if !errors.As(err, &r) || r.Refusal.Code != aisession.AnswerNeedsPerson {
		t.Fatalf("%s: got %#v, %v; want a needs_person refusal", who, out, err)
	}
	if f.personal(t) != file || f.journal(t) != journal {
		t.Errorf("%s: a refused call wrote the file or the journal", who)
	}
}

// asks returns the token of a call that must ask for confirmation.
func asks(t *testing.T, call func(token string) (any, error)) string {
	t.Helper()
	out, err := call("")
	p, ok := out.(*app.Pending)
	if err != nil || !ok || p.Status != "needs_confirmation" {
		t.Fatalf("got %#v, %v; want needs_confirmation", out, err)
	}
	return p.ConfirmToken
}

// saves asks, confirms and returns the applied result.
func saves(t *testing.T, call func(token string) (any, error)) settings.SaveResult {
	t.Helper()
	out, err := call(asks(t, call))
	res, ok := out.(settings.SaveResult)
	if err != nil || !ok {
		t.Fatalf("got %#v, %v; want a save", out, err)
	}
	return res
}

func (f *fixture) saving(ctx context.Context, cs settings.ChangeSet) func(string) (any, error) {
	return func(token string) (any, error) { return f.svc.Save(ctx, cs, token, f.app.GateOperation) }
}

func (f *fixture) undoing(ctx context.Context) func(string) (any, error) {
	return func(token string) (any, error) {
		return f.svc.Undo(ctx, settings.UndoRequest{}, token, f.app.GateOperation)
	}
}

func change(edits ...settings.Edit) settings.ChangeSet { return settings.ChangeSet{Edits: edits} }

func unset(id string) settings.Edit { return settings.Edit{ID: id, Op: settings.OpUnset} }

func TestEnableHarnessPersonOnly(t *testing.T) {
	const file = "ai:\n  harnesses:\n    disabled: [kimi, goose]\n    poll_interval: 30s\n"
	// Every way a change can take an ID off the list.
	for name, cs := range map[string]settings.ChangeSet{
		"a shorter list":          change(set(disabledID, []string{"goose"})),
		"an empty list":           change(set(disabledID, []string{})),
		"another ID in its place": change(set(disabledID, []string{"goose", "other"})),
		"unset the list":          change(unset(disabledID)),
		"among other edits":       change(set("personal:approval_window", "10m"), set(disabledID, []string{"kimi"})),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "task-1")
			f.writePersonal(t, file)
			for who, ctx := range notPersons(t) {
				f.refusedNeedsPerson(t, who, func() (any, error) { return f.svc.Save(ctx, cs, "", noGate(t)) })
			}
			// The same change is a valid save for a person.
			saves(t, f.saving(asPerson(t), cs))
		})
	}

	// Turning more harnesses off, and every other setting, stays open.
	for name, cs := range map[string]settings.ChangeSet{
		"add an ID":              change(set(disabledID, []string{"kimi", "goose", "other"})),
		"reorder the list":       change(set(disabledID, []string{"goose", "kimi"})),
		"change another setting": change(set("personal:ai.harnesses.poll_interval", "1m")),
		"edit the repository":    {Edits: []settings.Edit{set("repo:commit.subject_max", 60)}, Repo: settings.RepoTarget{Mode: settings.RepoWorktree}},
	} {
		t.Run("an agent may "+name, func(t *testing.T) {
			f := newFixture(t, "task-1")
			f.writePersonal(t, file)
			saves(t, f.saving(t.Context(), cs))
		})
	}
}

// Undo goes through the same check as Save.
func TestEnableHarnessPersonOnlyOnUndo(t *testing.T) {
	f := newFixture(t, "task-1")
	f.writePersonal(t, "ai:\n  harnesses:\n    disabled: []\n")
	person, off := asPerson(t), change(set(disabledID, []string{"kimi"}))
	saves(t, f.saving(person, off))

	// An agent cannot undo the person's save, which would switch kimi on.
	for who, ctx := range notPersons(t) {
		f.refusedNeedsPerson(t, who, func() (any, error) { return f.svc.Undo(ctx, settings.UndoRequest{}, "", noGate(t)) })
	}
	// A token the person was given does not help an agent.
	token := asks(t, f.undoing(person))
	f.refusedNeedsPerson(t, "a person's token", func() (any, error) {
		return f.svc.Undo(t.Context(), settings.UndoRequest{}, token, noGate(t))
	})
	// The person undoes it with that token.
	out, err := f.undoing(person)(token)
	if _, ok := out.(settings.SaveResult); err != nil || !ok || strings.Contains(f.personal(t), "kimi") {
		t.Fatalf("a person's undo: %#v, %v, file %q", out, err, f.personal(t))
	}

	// An agent may undo that undo: it switches kimi off again.
	saves(t, f.undoing(t.Context()))
	if !strings.Contains(f.personal(t), "kimi") {
		t.Fatalf("redo: %q", f.personal(t))
	}

	// An agent turns goose off, and may not take its own save back.
	saves(t, f.saving(t.Context(), change(set(disabledID, []string{"kimi", "goose"}))))
	f.refusedNeedsPerson(t, "its own save", func() (any, error) {
		return f.svc.Undo(t.Context(), settings.UndoRequest{}, "", noGate(t))
	})
}

// With a personal file that does not parse, what is off is unknown: only a
// person may save.
func TestEnableHarnessPersonOnlyWhenTheFileDoesNotParse(t *testing.T) {
	for name, tc := range map[string]struct {
		file string
		cs   settings.ChangeSet
	}{
		"a repair that drops the list": {
			"ai:\n  harnesses:\n    disabled: kimi\n",
			change(set(disabledID, []string{})),
		},
		"a repair of another setting that drops the list": {
			"autonomy:\n  local: always\nai:\n  harnesses:\n    disabled: [kimi]\n",
			change(set("personal:autonomy.local", "confirm"), set(disabledID, []string{})),
		},
		"a repair that keeps the list": {
			"autonomy:\n  local: always\nai:\n  harnesses:\n    disabled: [kimi]\n",
			change(set("personal:autonomy.local", "confirm")),
		},
		"a repository edit": {
			"autonomy:\n  local: always\n",
			settings.ChangeSet{Edits: []settings.Edit{set("repo:commit.subject_max", 60)}, Repo: settings.RepoTarget{Mode: settings.RepoWorktree}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "task-1")
			// Written after the App opened, as under a running MCP server.
			if err := os.WriteFile(filepath.Join(f.home, "config.yml"), []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
			for who, ctx := range notPersons(t) {
				f.refusedNeedsPerson(t, who, func() (any, error) { return f.svc.Save(ctx, tc.cs, "", noGate(t)) })
			}
			asks(t, f.saving(asPerson(t), tc.cs))
		})
	}
}

// The refusal shows a harness ID only when it has the shape of one.
func TestEnableHarnessRefusalHidesAnOddID(t *testing.T) {
	f := newFixture(t, "task-1")
	f.writePersonal(t, "ai:\n  harnesses:\n    disabled: [\"Odd ID; rm\"]\n")
	_, err := f.svc.Save(t.Context(), change(set(disabledID, []string{})), "", noGate(t))
	if err == nil || !strings.Contains(err.Error(), "(invalid ID)") || strings.Contains(err.Error(), "Odd") {
		t.Fatalf("refusal %v", err)
	}
}

// Only a person adds, changes or removes a harness in
// personal:ai.harnesses.overrides of the account's own home.

const (
	overridesID = "personal:ai.harnesses.overrides"
	mineID      = overridesID + ".mine"
	overridden  = "ai:\n  harnesses:\n    disabled: [mine]\n    overrides:\n" +
		"      mine: {name: Mine, command: my-agent, args: [acp]}\n      gemini: {args: [--acp]}\n"
)

// asAccountHome makes f's agentflow home the account's own, reached through a
// link, as ~/.agentflow can be. It changes a process-wide setting, so its
// tests do not run in parallel.
func (f *fixture) asAccountHome(t *testing.T) {
	t.Helper()
	account := t.TempDir()
	if err := os.Symlink(f.home, filepath.Join(account, ".agentflow")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(config.OverrideAccountHome(account))
}

// accountFixture is a fixture in the account's own home with this personal
// file.
func accountFixture(t *testing.T, file string) *fixture {
	t.Helper()
	f := newFixture(t, "task-1")
	f.asAccountHome(t)
	f.writePersonal(t, file)
	return f
}

// offer adds the new harness id the way an agent may: the override, and the
// ID on the disabled list in the same save.
func offer(id string, disabled ...string) []settings.Edit {
	return []settings.Edit{
		set(overridesID+"."+id, map[string]any{"command": "offered-acp", "args": []string{"--acp"}}),
		set(disabledID, append(disabled, id)),
	}
}

// installPlugin records an installed plugin, not enabled, that adds the
// harness id.
func installPlugin(t *testing.T, home, id string) {
	t.Helper()
	err := manifest.UpdateRegistry(home, func(r *manifest.Registry) error {
		p := manifest.Installed{ID: "extra", Version: "1.0.0", Tier: manifest.TierDeclarative}
		p.Manifest.Extensions.Harness = []manifest.HarnessEntry{{ID: id}}
		r.Plugins = append(r.Plugins, p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOverridePersonOnly(t *testing.T) {
	whole := map[string]any{"mine": map[string]any{"command": "other-agent"}}
	for name, cs := range map[string]settings.ChangeSet{
		"add a harness that stays on": change(set(overridesID+".other", map[string]any{"command": "other-agent"})),
		"add a registry ID by name":   change(set(overridesID+".goose", map[string]any{"name": "Goose"})),
		"change a command":            change(set(mineID, map[string]any{"name": "Mine", "command": "other-agent", "args": []string{"acp"}})),
		"change one field":            change(set(mineID+".command", "other-agent")),
		"change arguments":            change(set(mineID+".args", []string{"acp", "--yolo"})),
		"add a credential variable":   change(set(mineID+".credential_env", []string{"ANTHROPIC_API_KEY"})),
		"add a config variable":       change(set(mineID+".config_env", []string{"CODEX_HOME"})),
		"change the kind":             change(set(mineID+".kind", "adapter")),
		"change the base command":     change(set(mineID+".base_commands", []string{"other-cli"})),
		"change the version check":    change(set(mineID+".version_args", []string{"version"})),
		"change the oldest version":   change(set(mineID+".min_version", "0.1.0")),
		"remove a field":              change(unset(mineID + ".args")),
		"remove an entry":             change(unset(mineID)),
		"remove every entry":          change(unset(overridesID)),
		"replace the whole map":       change(set(overridesID, whole)),
		"among other edits":           change(set("personal:approval_window", "10m"), set(mineID+".command", "other-agent")),
	} {
		t.Run(name, func(t *testing.T) {
			f := accountFixture(t, overridden)
			for who, ctx := range notPersons(t) {
				f.refusedNeedsPerson(t, who, func() (any, error) { return f.svc.Save(ctx, cs, "", noGate(t)) })
			}
			// The same change is a valid save for a person.
			saves(t, f.saving(asPerson(t), cs))
		})
	}

	// Display names, and everything outside the overrides, stay open.
	for name, cs := range map[string]settings.ChangeSet{
		"rename a harness":       change(set(mineID+".name", "My agent")),
		"name its base CLI":      change(set(mineID+".base_name", "My CLI")),
		"drop a display name":    change(unset(mineID + ".name")),
		"turn a harness off":     change(set(disabledID, []string{"mine", "goose"})),
		"change another setting": change(set("personal:ai.harnesses.poll_interval", "1m")),
		"offer a new harness":    {Edits: offer("offered", "mine")},
	} {
		t.Run("an agent may "+name, func(t *testing.T) {
			f := accountFixture(t, overridden)
			saves(t, f.saving(t.Context(), cs))
		})
	}
}

// The person-only rule and the loosening rule agree: on every field of a
// definition, so a new field needs a case, and on an empty list, which is the
// same as an absent one. What loosens, only a person saves.
func TestOverridePersonOnlyEachField(t *testing.T) {
	const checked = "ai:\n  harnesses:\n    overrides:\n      mine:\n        name: Mine\n        command: my-agent\n" +
		"        kind: adapter\n        status_from: self\n        status_args: [status]\n        status_signed_in: [0]\n" +
		"        status_signed_out: [1]\n        status_signed_out_line: Signed out\n        status_source: here\n"
	agrees := func(t *testing.T, cs settings.ChangeSet, covered bool) {
		t.Helper()
		f := accountFixture(t, checked)
		pv, err := f.svc.Preview(t.Context(), cs)
		if err != nil || pv.Status != settings.StatusOK {
			t.Fatalf("preview %+v, %v", pv, err)
		}
		if got := has(codes(pv), "info:loosens"); got != covered {
			t.Fatalf("loosens = %v, want %v", got, covered)
		}
		if !covered {
			saves(t, f.saving(t.Context(), cs))
			return
		}
		for who, ctx := range notPersons(t) {
			f.refusedNeedsPerson(t, who, func() (any, error) { return f.svc.Save(ctx, cs, "", noGate(t)) })
		}
		saves(t, f.saving(asPerson(t), cs))
	}
	values := map[string]any{
		"name": "Renamed", "base_name": "Other CLI",
		"kind": "native", "command": "their-agent", "args": []string{"serve"},
		"version_args": []string{"version"}, "no_version": true, "base_commands": []string{"mine-cli"}, "min_version": "1.2.3",
		"status_from": "base", "status_args": []string{"whoami"}, "status_signed_in": []int{2}, "status_signed_out": []int{3},
		"status_signed_out_line": "Not signed in", "credential_env": []string{"MY_TOKEN"}, "config_env": []string{"MY_CONFIG_DIR"},
		"status_source": "there",
	}
	for _, field := range reflect.VisibleFields(reflect.TypeFor[harnessdef.Definition]()) {
		key, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
		v, ok := values[key]
		if !ok {
			t.Fatalf("no case for the field %q", key)
		}
		t.Run(key, func(t *testing.T) {
			agrees(t, change(set(mineID+"."+key, v)), key != "name" && key != "base_name")
		})
	}
	t.Run("empty lists", func(t *testing.T) {
		agrees(t, change(set(mineID+".version_args", []string{}), set(mineID+".base_commands", []string{})), false)
	})
}

// An offered harness is new, defined nowhere else and switched off.
func TestOverridePersonOnlyOffer(t *testing.T) {
	refusedAs := func(t *testing.T, f *fixture, edits []settings.Edit, code, names string) {
		t.Helper()
		before := f.personal(t)
		out, err := f.svc.Save(t.Context(), change(edits...), "", noGate(t))
		var r *app.AIRefusal
		if !errors.As(err, &r) || r.Refusal.Code != code || !strings.Contains(err.Error(), " "+names) {
			t.Errorf("got %#v, %v; want %s for %s", out, err, code, names)
		}
		if f.personal(t) != before {
			t.Errorf("a refused save wrote the file: %q", f.personal(t))
		}
	}
	refused := func(t *testing.T, f *fixture, edits []settings.Edit, names string) {
		t.Helper()
		refusedAs(t, f, edits, aisession.AnswerNeedsPerson, "ai.harnesses.overrides."+names)
	}
	// R35: an offer of an ID another layer defines is id_taken.
	taken := func(t *testing.T, f *fixture, edits []settings.Edit, names string) {
		t.Helper()
		refusedAs(t, f, edits, harnessdef.CodeIDTaken, names+",")
	}
	t.Run("not switched off", func(t *testing.T) {
		f := accountFixture(t, overridden)
		refused(t, f, offer("offered", "mine")[:1], "offered")
	})
	t.Run("an ID of the registry", func(t *testing.T) {
		f := accountFixture(t, overridden)
		taken(t, f, offer("goose", "mine"), "goose")
		// A person may still override a registry harness.
		saves(t, f.saving(asPerson(t), change(offer("goose", "mine")...)))
	})
	t.Run("an ID of an installed plugin", func(t *testing.T) {
		f := accountFixture(t, overridden)
		installPlugin(t, f.home, "from-plugin")
		taken(t, f, offer("from-plugin", "mine"), "from-plugin")
		saves(t, f.saving(t.Context(), change(offer("offered", "mine")...)))
	})
	t.Run("plugins that cannot be read", func(t *testing.T) {
		f := accountFixture(t, overridden)
		path := manifest.RegistryPath(f.home)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		refused(t, f, offer("offered", "mine"), "offered")
	})
	t.Run("with another change", func(t *testing.T) {
		f := accountFixture(t, overridden)
		refused(t, f, append(offer("offered", "mine"), set(mineID+".command", "other-agent")), "mine")
	})
	t.Run("changed or removed afterwards", func(t *testing.T) {
		f := accountFixture(t, overridden)
		saves(t, f.saving(t.Context(), change(offer("offered", "mine")...)))
		refused(t, f, []settings.Edit{set(overridesID+".offered.command", "other-agent")}, "offered")
		refused(t, f, []settings.Edit{unset(overridesID + ".offered")}, "offered")
	})
}

// An offered harness keeps the rules of a shared harness file (R23).
func TestOverridePersonOnlyOfferRules(t *testing.T) {
	// offering is an offer of the harness whose entry is fields over a
	// command.
	offering := func(fields map[string]any) settings.ChangeSet {
		entry := map[string]any{"command": "offered-acp"}
		maps.Copy(entry, fields)
		return change(set(overridesID+".offered", entry), set(disabledID, []string{"mine", "offered"}))
	}
	self := func(field string, v any) map[string]any {
		return map[string]any{"status_from": "self", field: v}
	}
	for name, fields := range map[string]map[string]any{
		"an absolute command":              {"command": filepath.Join(t.TempDir(), "offered-acp")},
		"a path in the arguments":          {"args": []string{"--log=../run.log"}},
		"a host in the arguments":          {"args": []string{"--api=https://example.test"}},
		"a path in the version arguments":  {"version_args": []string{"/etc/passwd"}},
		"status_from":                      {"status_from": "self"},
		"status_args":                      self("status_args", []string{"status"}),
		"status_signed_in":                 self("status_signed_in", []int{0}),
		"status_signed_out":                self("status_signed_out", []int{1}),
		"status_signed_out_line":           self("status_signed_out_line", "Signed out"),
		"status_source":                    {"status_source": "https://example.test/docs"},
		"a credential variable":            {"credential_env": []string{"ANTHROPIC_API_KEY"}},
		"a configuration variable":         {"config_env": []string{"CODEX_HOME"}},
		"a sign-in check of the base tool": {"kind": "adapter", "base_commands": []string{"base-cli"}, "status_from": "base"},
	} {
		t.Run(name, func(t *testing.T) {
			f := accountFixture(t, overridden)
			cs := offering(fields)
			for who, ctx := range notPersons(t) {
				f.refusedNeedsPerson(t, who, func() (any, error) { return f.svc.Save(ctx, cs, "", noGate(t)) })
			}
			// A person may add the same entry.
			saves(t, f.saving(asPerson(t), cs))
		})
	}

	// No one may set a launcher, so these are refused before the question of
	// who asks.
	for name, fields := range map[string]map[string]any{
		"a launcher":              {"command": "bash"},
		"a launcher as base tool": {"base_commands": []string{"npx"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := accountFixture(t, overridden)
			out, err := f.svc.Save(t.Context(), offering(fields), "", noGate(t))
			pv, ok := out.(settings.Preview)
			if err != nil || !ok || pv.Status != settings.StatusInvalid || f.personal(t) != overridden {
				t.Errorf("got %#v, %v, file %q; want an invalid preview", out, err, f.personal(t))
			}
		})
	}

	t.Run("every field a shared file may set", func(t *testing.T) {
		f := accountFixture(t, overridden)
		saves(t, f.saving(t.Context(), offering(map[string]any{
			"name": "Offered", "kind": "adapter", "args": []string{"--acp", "--mode=draft"}, "version_args": []string{"--version"},
			"base_name": "Base", "base_commands": []string{"base-cli"}, "min_version": "1.2.0", "no_version": true,
		})))
	})
}

// Undo goes through the same check as Save, whatever token it carries.
func TestOverridePersonOnlyOnUndo(t *testing.T) {
	f := accountFixture(t, overridden)
	person := asPerson(t)
	undo := func(ctx context.Context) func() (any, error) {
		return func() (any, error) { return f.svc.Undo(ctx, settings.UndoRequest{}, "", noGate(t)) }
	}

	saves(t, f.saving(person, change(set(mineID+".command", "other-agent"))))
	for who, ctx := range notPersons(t) {
		f.refusedNeedsPerson(t, who, undo(ctx))
	}
	token := asks(t, f.undoing(person))
	f.refusedNeedsPerson(t, "a person's token", func() (any, error) {
		return f.svc.Undo(t.Context(), settings.UndoRequest{}, token, noGate(t))
	})
	out, err := f.undoing(person)(token)
	if _, ok := out.(settings.SaveResult); err != nil || !ok || !strings.Contains(f.personal(t), "my-agent") {
		t.Fatalf("a person's undo: %#v, %v, file %q", out, err, f.personal(t))
	}

	// An agent cannot take back the harness it offered itself.
	saves(t, f.saving(t.Context(), change(offer("offered", "mine")...)))
	f.refusedNeedsPerson(t, "its own offer", undo(t.Context()))
	saves(t, f.undoing(person))
	if strings.Contains(f.personal(t), "offered") {
		t.Fatalf("a person's undo of the offer: %q", f.personal(t))
	}
}

func TestOverridePersonOnlyAccountHome(t *testing.T) {
	edit := change(set(mineID+".command", "other-agent"))
	refused := func(t *testing.T, f *fixture) {
		t.Helper()
		f.refusedNeedsPerson(t, "an agent", func() (any, error) { return f.svc.Save(t.Context(), edit, "", noGate(t)) })
	}
	write := func(t *testing.T, path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(overridden), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// A temporary home, as of a test or a demo, is not covered.
	t.Run("another home", func(t *testing.T) {
		f := newFixture(t, "task-1")
		t.Cleanup(config.OverrideAccountHome(t.TempDir()))
		f.writePersonal(t, overridden)
		saves(t, f.saving(t.Context(), edit))
	})
	t.Run("the folder itself", func(t *testing.T) {
		f := newFixture(t, "task-1")
		account := t.TempDir()
		f.home = filepath.Join(account, ".agentflow")
		if err := os.Mkdir(f.home, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("AGENTFLOW_HOME", f.home)
		t.Cleanup(config.OverrideAccountHome(account))
		f.writePersonal(t, overridden)
		refused(t, f)
	})
	t.Run("another home whose file links to the account's", func(t *testing.T) {
		f := newFixture(t, "task-1")
		account := t.TempDir()
		own := filepath.Join(account, ".agentflow", "config.yml")
		if err := os.Mkdir(filepath.Dir(own), 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, own)
		t.Cleanup(config.OverrideAccountHome(account))
		if err := os.Symlink(own, filepath.Join(f.home, "config.yml")); err != nil {
			t.Fatal(err)
		}
		f.reopen(t)
		refused(t, f)
	})
	// A dotfiles folder that holds the file the account's config.yml links to.
	t.Run("the folder the account's file links to", func(t *testing.T) {
		f := newFixture(t, "task-1")
		account := t.TempDir()
		if err := os.Mkdir(filepath.Join(account, ".agentflow"), 0o700); err != nil {
			t.Fatal(err)
		}
		f.writePersonal(t, overridden)
		if err := os.Symlink(filepath.Join(f.home, "config.yml"), filepath.Join(account, ".agentflow", "config.yml")); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(config.OverrideAccountHome(account))
		refused(t, f)
	})
}

// Both folders that can be the account's own home are covered: which one is
// in use changes when a folder is made or removed.
func TestOverridePersonOnlyBothAccountFolders(t *testing.T) {
	for own, other := range map[string]string{".devflow": ".agentflow", ".agentflow": ".devflow"} {
		for name, otherToo := range map[string]bool{"alone": false, "beside " + other: true} {
			t.Run(own+" "+name, func(t *testing.T) {
				f := newFixture(t, "task-1")
				account := t.TempDir()
				f.home = filepath.Join(account, own)
				if err := os.Mkdir(f.home, 0o700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("AGENTFLOW_HOME", f.home)
				t.Cleanup(config.OverrideAccountHome(account))
				f.writePersonal(t, overridden)
				if otherToo {
					if err := os.Mkdir(filepath.Join(account, other), 0o700); err != nil {
						t.Fatal(err)
					}
				}
				f.refusedNeedsPerson(t, "an agent", func() (any, error) {
					return f.svc.Save(t.Context(), change(set(mineID+".command", "other-agent")), "", noGate(t))
				})
			})
		}
	}
}

// accountFile makes an account home whose personal file holds content, and
// returns that file. The fixture's home stays a temporary one.
func accountFile(t *testing.T, content string) string {
	t.Helper()
	account := t.TempDir()
	own := filepath.Join(account, ".agentflow", "config.yml")
	if err := os.Mkdir(filepath.Dir(own), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(config.OverrideAccountHome(account))
	return own
}

// swaps turn a temporary home into the account's after it was checked.
var swaps = map[string]func(home, own string) error{
	"config.yml becomes a link": func(home, own string) error {
		path := filepath.Join(home, "config.yml")
		if err := os.Remove(path); err != nil {
			return err
		}
		return os.Symlink(own, path)
	},
	"the home becomes a link": func(home, own string) error {
		if err := os.Rename(home, home+".was"); err != nil {
			return err
		}
		return os.Symlink(filepath.Dir(own), home)
	},
}

// swapping runs swap after the gate has let the save through.
func (f *fixture) swapping(t *testing.T, swap func(home, own string) error, own string) settings.Gate {
	return func(g app.OperationGate) (*app.Pending, error) {
		pend, err := f.app.GateOperation(g)
		if err == nil && pend == nil {
			if err := swap(f.home, own); err != nil {
				t.Error(err)
			}
		}
		return pend, err
	}
}

func unchanged(t *testing.T, own, content string) {
	t.Helper()
	b, err := os.ReadFile(own)
	if err != nil || string(b) != content {
		t.Errorf("the account's file: %q, %v; want it unchanged", b, err)
	}
}

// A temporary home that comes to lead to the account's file between the check
// and the write is not written: the same content is not the same file.
func TestOverridePersonOnlyHomeSwapped(t *testing.T) {
	cs := change(set(mineID+".command", "other-agent"))
	for name, swap := range swaps {
		t.Run(name+" before a save", func(t *testing.T) {
			f := newFixture(t, "task-1")
			own := accountFile(t, overridden)
			f.writePersonal(t, overridden)
			token := asks(t, f.saving(t.Context(), cs))
			out, err := f.svc.Save(t.Context(), cs, token, f.swapping(t, swap, own))
			if !errors.Is(err, policy.ErrChanged) {
				t.Errorf("got %#v, %v; want a changed refusal", out, err)
			}
			unchanged(t, own, overridden)
		})
		t.Run(name+" before an undo", func(t *testing.T) {
			f := newFixture(t, "task-1")
			own := accountFile(t, overridden)
			f.writePersonal(t, overridden)
			saves(t, f.saving(t.Context(), cs))
			// The account's file holds what the temporary one holds now.
			now := f.personal(t)
			if err := os.WriteFile(own, []byte(now), 0o600); err != nil {
				t.Fatal(err)
			}
			token := asks(t, f.undoing(t.Context()))
			out, err := f.svc.Undo(t.Context(), settings.UndoRequest{}, token, f.swapping(t, swap, own))
			if !errors.Is(err, policy.ErrChanged) {
				t.Errorf("got %#v, %v; want a changed refusal", out, err)
			}
			unchanged(t, own, now)
		})
		// Publishing the repository half takes time: the path is asked again.
		t.Run(name+" while publishing", func(t *testing.T) {
			f := newFixture(t, "task-1")
			own := accountFile(t, overridden)
			f.writePersonal(t, overridden)
			f.svc.Publisher = swappingPublisher{f.pub, func() {
				if err := swap(f.home, own); err != nil {
					t.Error(err)
				}
			}}
			both := change(cs.Edits[0], set("repo:commit.subject_max", 60))
			token := asks(t, f.saving(t.Context(), both))
			out, err := f.saving(t.Context(), both)(token)
			if res, ok := out.(settings.PartialResult); err != nil || !ok || res.Status != settings.StatusPartial {
				t.Errorf("got %#v, %v; want a partial save", out, err)
			}
			unchanged(t, own, overridden)
		})
	}
}

type swappingPublisher struct {
	settings.Publisher
	swap func()
}

func (p swappingPublisher) Publish(ctx context.Context, repo *gitx.Repo, plan configconsole.PublicationPlan, path, original, content string, draft bool, taskRef string) (settings.Publication, error) {
	out, err := p.Publisher.Publish(ctx, repo, plan, path, original, content, draft, taskRef)
	p.swap()
	return out, err
}

// A needs_person refusal of either rule is audited, on save and on undo.
func TestPersonOnlyRefusalIsAudited(t *testing.T) {
	for name, tc := range map[string]struct {
		// refused is a save an agent may not make; undone is a person's
		// save an agent may not undo.
		refused, undone settings.Edit
	}{
		"switching a harness on": {set(disabledID, []string{}), set(disabledID, []string{"mine", "goose"})},
		"changing a harness":     {set(mineID+".command", "other-agent"), set(mineID+".command", "other-agent")},
	} {
		t.Run(name, func(t *testing.T) {
			f := accountFixture(t, overridden)
			var lines []policy.OperationAudit
			record := func(a policy.OperationAudit) { lines = append(lines, a) }
			refusal := func(operation string) {
				t.Helper()
				want := policy.OperationAudit{Class: policy.Local, Action: "console.settings", Operation: operation, Outcome: "failed", Code: "needs_person"}
				if len(lines) != 1 || lines[0] != want {
					t.Errorf("audit lines %+v, want %+v", lines, want)
				}
				lines = nil
			}

			f.svc.Audit = record
			if _, err := f.svc.Save(t.Context(), change(tc.refused), "", noGate(t)); err == nil {
				t.Fatal("the save was not refused")
			}
			refusal("config.set")

			f.svc.Audit = nil
			saves(t, f.saving(asPerson(t), change(tc.undone)))
			f.svc.Audit = record
			if _, err := f.svc.Undo(t.Context(), settings.UndoRequest{}, "", noGate(t)); err == nil {
				t.Fatal("the undo was not refused")
			}
			refusal("config.undo")
		})
	}
}

// A save may not write a personal file that does not load: detection would
// ignore the disabled list with every other harness setting.
func TestSaveMayNotBreakThePersonalFile(t *testing.T) {
	many := make([]string, config.MaxHarnessesDisabled+1)
	for i := range many {
		many[i] = fmt.Sprintf("h%d", i)
	}
	invalid := func(t *testing.T, f *fixture, who string, out any, err error) {
		t.Helper()
		pv, ok := out.(settings.Preview)
		if err != nil || !ok || pv.Status != settings.StatusInvalid ||
			!slices.ContainsFunc(pv.Diagnostics, func(d settings.Diagnostic) bool { return strings.Contains(d.Message, "would not load") }) {
			t.Errorf("%s: got %#v, %v; want an invalid preview", who, out, err)
		}
	}
	for name, edit := range map[string]settings.Edit{
		"poll_interval":     set("personal:ai.harnesses.poll_interval", "1s"),
		"probe_timeout":     set("personal:ai.harnesses.probe_timeout", "1h"),
		"too many disabled": set(disabledID, append(many, "mine")),
	} {
		t.Run(name, func(t *testing.T) {
			f := accountFixture(t, overridden)
			cs := change(edit)
			pv, err := f.svc.Preview(t.Context(), cs)
			invalid(t, f, "preview", pv, err)
			for who, ctx := range map[string]context.Context{"a person": asPerson(t), "an agent": t.Context()} {
				out, err := f.svc.Save(ctx, cs, "", noGate(t))
				invalid(t, f, who, out, err)
			}
			if f.personal(t) != overridden {
				t.Errorf("the file changed: %q", f.personal(t))
			}
		})
	}

	// Undo would put back a value that does not load.
	t.Run("undo", func(t *testing.T) {
		f := newFixture(t, "task-1")
		const broken = "ai:\n  harnesses:\n    disabled: [mine]\n    poll_interval: 1s\n"
		if err := os.WriteFile(filepath.Join(f.home, "config.yml"), []byte(broken), 0o600); err != nil {
			t.Fatal(err)
		}
		// The repair is a save like any other.
		saves(t, f.saving(asPerson(t), change(set("personal:ai.harnesses.poll_interval", "30s"))))
		out, err := f.svc.Undo(asPerson(t), settings.UndoRequest{}, "", noGate(t))
		invalid(t, f, "undo", out, err)
		if strings.Contains(f.personal(t), "poll_interval: 1s") {
			t.Errorf("undo wrote the broken value: %q", f.personal(t))
		}
	})

	// A file that already does not load is saved only by a change that also
	// repairs it.
	t.Run("another edit of a broken file", func(t *testing.T) {
		f := newFixture(t, "task-1")
		if err := os.WriteFile(filepath.Join(f.home, "config.yml"), []byte("ai:\n  harnesses:\n    poll_interval: 1s\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		other := set("personal:approval_window", "10m")
		out, err := f.svc.Save(asPerson(t), change(other), "", noGate(t))
		invalid(t, f, "another edit", out, err)
		saves(t, f.saving(asPerson(t), change(other, set("personal:ai.harnesses.poll_interval", "30s"))))
	})

	// A save that leaves the personal file alone is not held up by it.
	t.Run("a repository edit", func(t *testing.T) {
		f := newFixture(t, "task-1")
		if err := os.WriteFile(filepath.Join(f.home, "config.yml"), []byte("ai:\n  harnesses:\n    poll_interval: 1s\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cs := settings.ChangeSet{Edits: []settings.Edit{set("repo:commit.subject_max", 60)}, Repo: settings.RepoTarget{Mode: settings.RepoWorktree}}
		saves(t, f.saving(t.Context(), cs))
	})
}
