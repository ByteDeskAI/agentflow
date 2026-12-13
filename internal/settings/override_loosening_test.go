package settings_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
	"github.com/Helms-AI/agentflow/internal/settings"
)

// ADR "Phase 10B restrictive readings", R26, over amendment row 11's set of
// fields: adding or removing a harness override loosens, and so does any
// change to one but its name and base_name.
func TestOverrideEditLoosens(t *testing.T) {
	const (
		file = "ai:\n  harnesses:\n    overrides:\n      my-agent:\n        name: Mine\n        command: my-agent\n        args: [acp]\n" +
			"        kind: adapter\n        status_from: self\n        status_args: [auth, status]\n"
		all = "personal:ai.harnesses.overrides"
		one = all + ".my-agent"
	)
	entry := func(change map[string]any) map[string]any {
		m := map[string]any{"name": "Mine", "command": "my-agent", "args": []string{"acp"}, "kind": "adapter",
			"status_from": "self", "status_args": []string{"auth", "status"}}
		for k, v := range change {
			m[k] = v
		}
		return m
	}
	whole := func(change map[string]any) settings.Edit {
		return set(all, map[string]any{"my-agent": entry(change)})
	}
	type edit struct {
		file    string
		edit    settings.Edit
		message string // empty: not a loosening edit
	}
	const changed = "Changes what the harness override my-agent starts"
	cases := map[string]edit{
		"first entry":           {"", whole(nil), "Adds the harness override my-agent"},
		"another entry":         {file, set(all+".other", map[string]any{"command": "other"}), "Adds the harness override other"},
		"command by its key":    {file, set(one+".command", "their-agent"), changed},
		"args by the entry key": {file, set(one, entry(map[string]any{"args": []string{"serve"}})), changed},
		"empty lists":           {file, whole(map[string]any{"version_args": []string{}, "base_commands": []string{}}), ""},
		"removed":               {file, set(all, map[string]any{}), "Removes the harness override my-agent"},
		"unset":                 {file, settings.Edit{ID: all, Op: settings.OpUnset}, "Removes the harness override my-agent"},
	}
	// One case for each field of a definition, so a new field needs one.
	values := map[string]any{
		"name": "Renamed", "base_name": "Other CLI",
		"kind": "native", "command": "their-agent", "args": []string{"acp", "--yolo"},
		"version_args": []string{"version"}, "no_version": true, "base_commands": []string{"mine"}, "min_version": "1.2.3",
		"status_from": "base", "status_args": []string{"whoami"}, "status_signed_in": []int{3}, "status_signed_out": []int{4},
		"status_signed_out_line": "Not signed in", "credential_env": []string{"MY_TOKEN"}, "config_env": []string{"MY_CONFIG_DIR"},
		"status_source": "the vendor's documentation",
	}
	for _, field := range reflect.VisibleFields(reflect.TypeFor[harnessdef.Definition]()) {
		key, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
		value, ok := values[key]
		if !ok {
			t.Fatalf("no case for the field %q", key)
		}
		message := changed
		if key == "name" || key == "base_name" {
			message = ""
		}
		cases["field "+key] = edit{file, whole(map[string]any{key: value}), message}
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "task-1")
			f.writePersonal(t, tc.file)
			pv, err := f.svc.Preview(t.Context(), settings.ChangeSet{Edits: []settings.Edit{tc.edit}})
			if err != nil {
				t.Fatal(err)
			}
			if pv.Status != settings.StatusOK {
				t.Fatalf("status %s: %+v", pv.Status, pv.Diagnostics)
			}
			loose := tc.message != ""
			if got := has(codes(pv), "info:loosens"); got != loose || (len(pv.Confirm) == 1) != loose {
				t.Fatalf("loosens = %v (%v, %+v), want %v", got, codes(pv), pv.Confirm, loose)
			}
			if loose && !strings.Contains(pv.Confirm[0].Message, tc.message) {
				t.Fatalf("message %q, want %q", pv.Confirm[0].Message, tc.message)
			}
		})
	}
}

// A loosening override edit still saves on the caller's own confirmation. The
// fixture's caller is an agent, so this is what `config set --yes` does.
func TestOverrideEditSavesOnceConfirmed(t *testing.T) {
	f := newFixture(t, "task-1")
	res := f.save(t, settings.ChangeSet{Edits: []settings.Edit{
		set("personal:ai.harnesses.overrides", map[string]any{"my-agent": map[string]any{"command": "my-agent"}}),
	}})
	if len(res.Changes) != 1 || !res.Changes[0].Loosens {
		t.Fatalf("changes %+v", res.Changes)
	}
	if !strings.Contains(f.personal(t), `"command": "my-agent"`) {
		t.Fatalf("not saved:\n%s", f.personal(t))
	}
}

// A loosening edit also answers to console.autonomy: under suggest, an agent
// gets the commands and no token, and nothing is written.
func TestOverrideEditAnswersToConsoleAutonomy(t *testing.T) {
	const personal = "autonomy:\n  actions:\n    console.autonomy: suggest\n"
	f := newFixture(t, "task-1")
	f.writePersonal(t, personal)
	out, err := f.svc.Save(t.Context(), settings.ChangeSet{Edits: []settings.Edit{
		set("personal:ai.harnesses.overrides", map[string]any{"my-agent": map[string]any{"command": "my-agent"}}),
	}}, "", f.app.GateOperation)
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := out.(*app.Pending); !ok || p.Status != "suggest" || p.ConfirmToken != "" {
		t.Fatalf("save returned %#v", out)
	}
	if got := f.personal(t); got != personal {
		t.Errorf("the personal settings changed:\n%s", got)
	}
}
