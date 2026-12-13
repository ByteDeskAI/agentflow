package aisession_test

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/bus"
)

// One record per session, there before ai.session.ended, 0600, and no cost
// in audit.log or any event (R25). Stubs and running sessions add nothing.
func TestUsageLedger(t *testing.T) {
	usage := aisessiontest.Params(map[string]any{"sessionUpdate": "usage_update", "used": 1200, "size": 200000,
		"cost": map[string]any{"amount": 0.4242, "currency": "USD"}})
	var ledger string
	var atEnd []byte
	r := newRigWith(t, aisessiontest.Script{Steps: []aisessiontest.Step{{Update: usage}}}, aisessiontest.Settings{AgentStart: true},
		func(o *aisession.Options) {
			emit := o.Emit
			o.Emit = func(ctx context.Context, e bus.Event) error {
				if e.Type == bus.TypeAISessionEnded {
					atEnd, _ = os.ReadFile(ledger)
				}
				return emit(ctx, e)
			}
		})
	ledger = filepath.Join(r.home, "ai", "usage.jsonl")
	s := r.run(t, person(context.Background()), "say hello")

	if !strings.Contains(string(atEnd), string(s.ID)) {
		t.Errorf("no record when ai.session.ended was published: %q", atEnd)
	}
	read := func(common string) []aisession.UsageRecord {
		t.Helper()
		records, err := aisession.ReadUsage(r.home, common, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		return records
	}
	records := read(s.Common)
	if len(records) != 1 {
		t.Fatalf("records = %+v", records)
	}
	got := records[0]
	if got.DurationMS < 0 || !got.Time.Equal(*s.EndedAt) {
		t.Errorf("time %v, duration %d", got.Time, got.DurationMS)
	}
	got.Time, got.DurationMS = time.Time{}, 0
	want := aisession.UsageRecord{Session: s.ID, Common: s.Common, Harness: "demo", HarnessName: "Demo", StartedBy: "person",
		Code: aisession.CodeEndTurn, ContextUsed: 1200, ContextSize: 200000, CostReported: true, CostAmount: 0.4242, CostCurrency: "USD", Turns: 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("record %+v, want %+v", got, want)
	}
	for path, mode := range map[string]os.FileMode{ledger: 0o600, filepath.Dir(ledger): 0o700} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Errorf("%s is %o, want %o", path, info.Mode().Perm(), mode)
		}
	}

	audit, err := os.ReadFile(filepath.Join(r.home, "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, line := range strings.Split(string(audit), "\n") {
		if strings.Contains(line, `"ai.usage"`) {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 || !strings.Contains(lines[0], string(s.ID)) || !strings.Contains(lines[0], `"subject":"demo"`) || !strings.Contains(lines[0], `"code":"end_turn"`) {
		t.Errorf("ai.usage audit lines: %q", lines)
	}
	// The cost as a JSON value or string. The bare digits would also match a
	// timestamp (".084242Z") or an ID.
	carriesCost := func(s string) bool {
		return strings.Contains(s, ":0.4242") || strings.Contains(s, `"0.4242`) || strings.Contains(s, "USD")
	}
	if carriesCost(string(audit)) {
		t.Errorf("cost reached audit.log: %s", audit)
	}
	for _, e := range r.drain() {
		if b, _ := json.Marshal(e); carriesCost(string(b)) {
			t.Errorf("cost reached an event: %s", b)
		}
	}

	stub, running := s, s
	stub.ID, stub.Elsewhere = aisession.NewID(), true
	running.ID, running.State = aisession.NewID(), aisession.StateRunning
	for _, again := range []aisession.Session{s, stub, running} {
		if err := aisession.RecordUsage(r.home, again); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(read(s.Common)); n != 1 {
		t.Errorf("%d records after the same session, a stub and a running one", n)
	}
	if other := read(t.TempDir()); len(other) != 0 {
		t.Errorf("another repository reads %+v", other)
	}
}

func endedSession(common string, ago time.Duration) aisession.Session {
	end := time.Now().Add(-ago)
	return aisession.Session{ID: aisession.NewID(), State: aisession.StateEnded, Code: aisession.CodeEndTurn, Common: common,
		Harness: "demo", HarnessName: "Demo", CreatedAt: end.Add(-time.Minute), EndedAt: &end}
}

// A cost that is not a number reads as none reported; the record is kept.
func TestUsageCostNotANumber(t *testing.T) {
	home, common := t.TempDir(), t.TempDir()
	s := endedSession(common, time.Hour)
	s.Usage = &aisession.Usage{Used: 1, Size: 2, CostAmount: math.NaN(), CostCurrency: "USD"}
	if err := aisession.RecordUsage(home, s); err != nil {
		t.Fatal(err)
	}
	records, err := aisession.ReadUsage(home, common, time.Time{})
	if err != nil || len(records) != 1 || records[0].CostReported || records[0].CostAmount != 0 || records[0].CostCurrency != "" {
		t.Errorf("records %+v, %v", records, err)
	}
}

func TestUsageRetention(t *testing.T) {
	home, common := t.TempDir(), t.TempDir()
	ledger := filepath.Join(home, "ai", "usage.jsonl")
	if records, err := aisession.ReadUsage(home, common, time.Time{}); err != nil || len(records) != 0 {
		t.Fatalf("empty home: %v %v", records, err)
	}
	if _, err := os.Stat(filepath.Dir(ledger)); !os.IsNotExist(err) {
		t.Errorf("reading created %s", filepath.Dir(ledger))
	}
	record := func(s aisession.Session) []aisession.UsageRecord {
		t.Helper()
		if err := aisession.RecordUsage(home, s); err != nil {
			t.Fatal(err)
		}
		records, err := aisession.ReadUsage(home, common, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		return records
	}
	if records := record(endedSession(common, aisession.UsageKeep+time.Hour)); len(records) != 0 {
		t.Errorf("a record past UsageKeep is kept: %+v", records)
	}
	hostile := endedSession(common, time.Hour)
	hostile.Usage = &aisession.Usage{Used: 1, Size: 2, CostAmount: 1e308, CostCurrency: "USD"}
	hostile.HarnessName = "Demo\u202e\nsecond line"
	records := record(hostile)
	if len(records) != 1 || records[0].CostReported || records[0].CostAmount != 0 || records[0].CostCurrency != "" || strings.ContainsAny(records[0].HarnessName, "\u202e\n") {
		t.Errorf("hostile record kept as %+v", records)
	}
	if since, err := aisession.ReadUsage(home, common, time.Now().Add(-time.Minute)); err != nil || len(since) != 0 {
		t.Errorf("since a minute ago: %+v %v", since, err)
	}

	// Past MaxUsageBytes the oldest go first.
	line, err := json.Marshal(records[0])
	if err != nil {
		t.Fatal(err)
	}
	var big strings.Builder
	for big.Len() <= aisession.MaxUsageBytes {
		big.WriteString(strings.Replace(string(line), string(records[0].Session), string(aisession.NewID()), 1) + "\n")
	}
	if err := os.WriteFile(ledger, []byte("not json\n"+big.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	newest := endedSession(common, time.Second)
	records = record(newest)
	info, err := os.Stat(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > aisession.MaxUsageBytes || records[len(records)-1].Session != newest.ID || strings.Contains(big.String()[:len(line)], string(records[0].Session)) {
		t.Errorf("size %d, first %s, last %s", info.Size(), records[0].Session, records[len(records)-1].Session)
	}
}

func TestSumUsage(t *testing.T) {
	rec := func(kind, feature, harness, code string, cost float64, currency string) aisession.UsageRecord {
		return aisession.UsageRecord{Kind: kind, Feature: feature, Harness: harness, HarnessName: "Name " + harness, Code: code,
			DurationMS: 10, CostReported: currency != "", CostAmount: cost, CostCurrency: currency}
	}
	resumed := rec("", "", "a", aisession.CodeEndTurn, 0, "")
	resumed.Resumes = aisession.NewID()
	records := []aisession.UsageRecord{
		rec("", "", "a", aisession.CodeEndTurn, 1, "USD"),
		rec("", "", "a", aisession.CodeExited, 2, "USD"),
		rec("", "", "a", aisession.CodeCancelled, 3, "EUR"),
		resumed,
		rec(aisession.KindDraft, "commit", "b", aisession.CodeEndTurn, 0, "credits"),
		rec(aisession.KindCompare, "", "b", aisession.CodeMaxTokens, 0, ""),
	}
	both := aisession.SumUsage(records, "")
	var names []string
	for _, r := range both {
		names = append(names, r.Feature+"/"+r.Harness)
	}
	if got := strings.Join(names, " "); got != "commit/b compare/b resume/a run/a" {
		t.Fatalf("rows %s", got)
	}
	run := aisession.UsageRow{Feature: "run", Harness: "a", HarnessName: "Name a", Sessions: 3, Failed: 1, DurationMS: 30,
		Cost: []aisession.UsageCost{{Currency: "EUR", Amount: 3, Sessions: 1}, {Currency: "USD", Amount: 3, Sessions: 2}}}
	if !reflect.DeepEqual(both[3], run) {
		t.Errorf("run row %+v", both[3])
	}
	if both[1].Failed != 1 || both[0].Failed != 0 {
		t.Errorf("failed: %+v", both)
	}
	if h := aisession.SumUsage(records, aisession.UsageByHarness); len(h) != 2 || h[0].Feature != "" || h[0].Sessions != 4 || h[1].HarnessName != "Name b" {
		t.Errorf("by harness %+v", h)
	}
	if f := aisession.SumUsage(records, aisession.UsageByFeature); len(f) != 4 || f[3].Harness != "" || f[3].HarnessName != "" || f[3].Sessions != 3 {
		t.Errorf("by feature %+v", f)
	}
	if empty := aisession.SumUsage(nil, ""); empty == nil || len(empty) != 0 {
		t.Errorf("no records: %#v", empty)
	}
}
