package policy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/config"
)

// P5.6 in the approvals projection: ListJournal marks a plugin's pending
// request daemon_restarted by the same rule as plugin approve, read-only.
func TestListJournalMarksARestartedPluginRequest(t *testing.T) {
	dir := t.TempDir()
	host := runningHost(t, dir)
	plug := pluginGate(t, dir)
	ask := func(signal, requestHost string) string {
		t.Helper()
		d, err := plug.Check(Remote, "notify", map[string]any{"signal": signal}, "", false)
		if err != nil || d.Approval == nil {
			t.Fatal(d, err)
		}
		id := d.Approval.OperationID
		if err := plug.DescribePluginRequest(id, PluginRequest{Host: requestHost, Command: "notify", Summary: json.RawMessage(`{}`)}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	held := ask("held", host)
	other := ask("other", NewPluginHostID())
	none := ask("none", "")
	// A person's own pending record is never marked.
	person, err := NewGate(dir, config.Autonomy{Local: config.Confirm, Remote: config.Confirm}, "cli")
	if err != nil {
		t.Fatal(err)
	}
	d, err := person.Check(Remote, "notify", map[string]any{"signal": "person"}, "", false)
	if err != nil || d.Approval == nil {
		t.Fatal(d, err)
	}
	mine := d.Approval.OperationID

	approvals := ApprovalsDir(dir)
	list := func() map[string]bool {
		t.Helper()
		before := modTimes(t, approvals)
		recs, err := ListJournal(approvals, ScopeKey(plug.scope), time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		if after := modTimes(t, approvals); len(after) != len(before) {
			t.Fatalf("ListJournal changed the folder: %v -> %v", before, after)
		} else {
			for k, v := range before {
				if !after[k].Equal(v) {
					t.Fatalf("ListJournal changed %s", k)
				}
			}
		}
		out := map[string]bool{}
		for _, r := range recs {
			out[r.OperationID] = r.DaemonRestarted
		}
		return out
	}
	got := list()
	want := map[string]bool{held: false, other: true, none: true, mine: false}
	for id, w := range want {
		if v, ok := got[id]; !ok || v != w {
			t.Errorf("%s: daemon_restarted %v (listed %v), want %v", id, v, ok, w)
		}
	}
	// The same answer as plugin approve shows.
	for _, id := range []string{held, other, none} {
		if p, err := person.PluginRequestOf(id); err != nil || p.DaemonRestarted != got[id] {
			t.Errorf("%s: plugin approve says %v (%v), ListJournal %v", id, p.DaemonRestarted, err, got[id])
		}
	}

	// With no host running, every pending plugin request is marked.
	if err := os.Remove(filepath.Join(approvals, pluginHostFile)); err != nil {
		t.Fatal(err)
	}
	if got := list(); !got[held] || !got[other] || !got[none] || got[mine] {
		t.Errorf("no host: %v", got)
	}
}

func modTimes(t *testing.T, dir string) map[string]time.Time {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]time.Time{}
	for _, e := range list {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = info.ModTime()
	}
	return out
}
