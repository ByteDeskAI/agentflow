package aisession

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"time"

	"github.com/Helms-AI/agentflow/internal/policy"
)

// The usage ledger (ADR "Phase 10B usage"): <home>/ai/usage.jsonl, 0600,
// one line per ended session, drafts and compare runs included, stubs
// excluded. The host appends it after the session's last transition and
// before ai.session.ended. A session ended without its host (it never
// launched, or its host was lost) has no line.
//
// Cost is kept only here and in session.json: no audit line and no event
// carries it (R25). The figures are the harness's own, in ACP v1's words
// (schema-v1.35.0): used is "Tokens currently in context", not tokens
// spent, and cost is the "Total cumulative cost for session", so a resumed
// session's may include the turns before it. Nothing here is checked or
// enforced.

const usageFile = "usage.jsonl"

const (
	// UsageKeep is how long a record is kept.
	UsageKeep = 90 * 24 * time.Hour
	// MaxUsageBytes caps the ledger; the oldest records are dropped first.
	MaxUsageBytes = 4 << 20
	// maxUsageCost is the largest reported amount kept. A larger or
	// negative one reads as none reported, so a total stays a number.
	maxUsageCost = 1e12
)

// UsageFailedRule says what UsageRow.Failed counts, for people.
const UsageFailedRule = "Failed counts sessions that ended with any code other than end_turn (the harness finished its turn) or cancelled; the answer is not judged, so an unusable draft that ended with end_turn is not counted."

// UsageRecord is one line of the ledger.
type UsageRecord struct {
	Time         time.Time `json:"time"` // the session's end
	Session      ID        `json:"session"`
	Common       string    `json:"common"` // for the phase 7 scope rule
	Kind         string    `json:"kind"`   // "", draft, delegate, compare
	Feature      string    `json:"feature,omitempty"`
	Harness      string    `json:"harness"`
	HarnessName  string    `json:"harness_name"`
	StartedBy    string    `json:"started_by"` // person, agent
	Code         string    `json:"code"`
	DurationMS   int64     `json:"duration_ms"`
	ContextUsed  uint64    `json:"context_used,omitempty"` // the last usage_update's used
	ContextSize  uint64    `json:"context_size,omitempty"`
	CostReported bool      `json:"cost_reported"`
	CostAmount   float64   `json:"cost_amount,omitempty"` // as the harness reported it; never trusted
	CostCurrency string    `json:"cost_currency,omitempty"`
	Resumes      ID        `json:"resumes,omitempty"`
	Turns        int       `json:"turns"` // follow-up turns, the first included
}

// clean bounds a record's fields: each string is one line without hidden
// characters, and a cost that cannot be added up is not reported.
func (r UsageRecord) clean() UsageRecord {
	r.Kind, r.Feature = SanitizeLine(r.Kind, 16), SanitizeLine(r.Feature, 64)
	r.Harness, r.HarnessName = SanitizeLine(r.Harness, 64), SanitizeLine(r.HarnessName, 128)
	r.StartedBy, r.Code = SanitizeLine(r.StartedBy, 16), SanitizeLine(r.Code, 64)
	r.CostCurrency = SanitizeLine(r.CostCurrency, 8)
	r.DurationMS = min(max(r.DurationMS, 0), UsageKeep.Milliseconds())
	// Written as one range so that NaN, which fails every comparison, is out.
	if !r.CostReported || r.CostCurrency == "" || !(r.CostAmount >= 0 && r.CostAmount <= maxUsageCost) {
		r.CostReported, r.CostAmount, r.CostCurrency = false, 0, ""
	}
	return r
}

// RecordUsage appends s's record to home's ledger. A session that has not
// ended and a stub (Elsewhere) add nothing.
func RecordUsage(home string, s Session) error {
	st, err := openStore(home, time.Now)
	if err != nil {
		return err
	}
	return st.recordUsage(s)
}

// recordUsage appends sess's record under the store lock, drops records
// older than UsageKeep and past MaxUsageBytes, and rewrites the file
// atomically.
func (s *fileStore) recordUsage(sess Session) error {
	if sess.Elsewhere || sess.State != StateEnded || sess.EndedAt == nil || !ValidID(string(sess.ID)) {
		return nil
	}
	end := sess.EndedAt.UTC()
	rec := UsageRecord{Time: end, Session: sess.ID, Common: sess.Common, Kind: sess.Kind, Feature: sess.Feature,
		Harness: sess.Harness, HarnessName: sess.HarnessName, StartedBy: sess.StartedBy.Kind, Code: sess.Code,
		DurationMS: end.Sub(sess.CreatedAt).Milliseconds(), Resumes: sess.Resumes, Turns: sess.Turns}
	if u := sess.Usage; u != nil {
		// The session record has no "reported" flag: a cost has a currency.
		rec.ContextUsed, rec.ContextSize = u.Used, u.Size
		rec.CostReported, rec.CostAmount, rec.CostCurrency = u.CostCurrency != "", u.CostAmount, u.CostCurrency
	}
	return s.locked(func() error {
		path := filepath.Join(s.dir, usageFile)
		records, err := readUsage(path)
		if err != nil {
			return err
		}
		records = slices.DeleteFunc(records, func(r UsageRecord) bool { return r.Session == rec.Session })
		return writePrivate(path, encodeUsage(append(records, rec.clean()), s.now().Add(-UsageKeep)))
	})
}

// encodeUsage is the ledger's content: of records, oldest first, those that
// ended at or after cutoff, the newest that fit in MaxUsageBytes.
func encodeUsage(records []UsageRecord, cutoff time.Time) []byte {
	var lines [][]byte
	size := 0
	for _, r := range slices.Backward(records) {
		b, err := json.Marshal(r)
		if err != nil || r.Time.Before(cutoff) {
			continue
		}
		if size += len(b) + 1; size > MaxUsageBytes {
			break
		}
		lines = append(lines, append(b, '\n'))
	}
	slices.Reverse(lines)
	return bytes.Join(lines, nil)
}

// readUsage reads the ledger at path. A missing file has no records, and a
// line that is not a record is skipped.
func readUsage(path string) ([]UsageRecord, error) {
	b, err := readGuarded(path, maxUsageLedger)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []UsageRecord
	for line := range bytes.SplitSeq(b, []byte("\n")) {
		var r UsageRecord
		if json.Unmarshal(line, &r) == nil && ValidID(string(r.Session)) {
			out = append(out, r.clean())
		}
	}
	return out, nil
}

// ReadUsage returns the records of the repository whose common git
// directory is common that ended at or after since, oldest first, at most
// UsageKeep back. It only reads: nothing is created.
func ReadUsage(home, common string, since time.Time) ([]UsageRecord, error) {
	if home == "" || !filepath.IsAbs(home) {
		return nil, errors.New("aisession: the agentflow home must be an absolute path")
	}
	records, err := readUsage(filepath.Join(home, storeDir, usageFile))
	if err != nil {
		return nil, err
	}
	if cutoff := time.Now().Add(-UsageKeep); since.Before(cutoff) {
		since = cutoff
	}
	mine := map[string]bool{} // sameDir by the record's Common
	var out []UsageRecord
	for _, r := range records {
		in, seen := mine[r.Common]
		if !seen {
			in = sameDir(r.Common, common)
			mine[r.Common] = in
		}
		if in && !r.Time.Before(since) {
			out = append(out, r)
		}
	}
	return out, nil
}

// recordUsage records the ended session s and writes its audit line, which
// carries IDs and codes only, never cost (R25). Neither can fail the
// session. A session whose setup failed before its gate was made has no
// audit line.
func (h *host) recordUsage(s Session) {
	_ = h.st.recordUsage(s)
	if h.gate != nil && s.State == StateEnded {
		h.gate.AuditSession(policy.SessionAudit{Action: "ai.usage", Session: string(s.ID), Kind: s.Kind, Subject: s.Harness, Code: s.Code})
	}
}

// UsageByFeature and UsageByHarness make SumUsage total by one of the two;
// "" totals each feature on each harness.
const (
	UsageByFeature = "feature"
	UsageByHarness = "harness"
)

// UsageRow totals the records of one feature, one harness, or both.
type UsageRow struct {
	// Feature is run, resume, review, delegate, compare, or a draft feature.
	Feature     string      `json:"feature,omitempty"`
	Harness     string      `json:"harness,omitempty"`
	HarnessName string      `json:"harness_name,omitempty"`
	Sessions    int         `json:"sessions"`
	Failed      int         `json:"failed"` // see UsageFailedRule
	DurationMS  int64       `json:"duration_ms"`
	Cost        []UsageCost `json:"cost,omitempty"`
}

// UsageCost is the cost reported in one currency by Sessions of a row's
// sessions. Currencies are never added together.
type UsageCost struct {
	Currency string  `json:"currency"`
	Amount   float64 `json:"amount"`
	Sessions int     `json:"sessions"`
}

func usageFeature(r UsageRecord) string {
	switch {
	case r.Kind == KindDraft && r.Feature != "":
		return r.Feature
	case r.Kind != "":
		return r.Kind
	case r.Resumes != "":
		return "resume"
	}
	return "run"
}

// SumUsage totals records, oldest first as ReadUsage returns them, into
// rows ordered by feature then harness. A harness shows its newest name.
func SumUsage(records []UsageRecord, by string) []UsageRow {
	type key struct{ feature, harness string }
	rows := map[key]*UsageRow{}
	for _, r := range records {
		k := key{usageFeature(r), r.Harness}
		switch by {
		case UsageByFeature:
			k.harness = ""
		case UsageByHarness:
			k.feature = ""
		}
		row := rows[k]
		if row == nil {
			row = &UsageRow{Feature: k.feature, Harness: k.harness}
			rows[k] = row
		}
		if k.harness != "" {
			row.HarnessName = r.HarnessName
		}
		row.Sessions++
		if r.Code != CodeEndTurn && r.Code != CodeCancelled {
			row.Failed++
		}
		row.DurationMS += r.DurationMS
		if !r.CostReported {
			continue
		}
		i := slices.IndexFunc(row.Cost, func(c UsageCost) bool { return c.Currency == r.CostCurrency })
		if i < 0 {
			i = len(row.Cost)
			row.Cost = append(row.Cost, UsageCost{Currency: r.CostCurrency})
		}
		row.Cost[i].Amount += r.CostAmount
		row.Cost[i].Sessions++
	}
	out := make([]UsageRow, 0, len(rows))
	for _, row := range rows {
		slices.SortFunc(row.Cost, func(a, b UsageCost) int { return cmp.Compare(a.Currency, b.Currency) })
		out = append(out, *row)
	}
	slices.SortFunc(out, func(a, b UsageRow) int {
		return cmp.Or(cmp.Compare(a.Feature, b.Feature), cmp.Compare(a.Harness, b.Harness))
	})
	return out
}
