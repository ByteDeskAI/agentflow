package webui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aicompare"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aiwork"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/harness"
)

// The ai projection (lane 7.2; ADR "Phase 7 AI projection"). One AIState
// per repository: the sessions of this repository in the daemon home's
// session store, read on every ai.session.* event of the repository, never
// from event payloads. Asks come only from the store.

const (
	aiMaxSessions  = 20
	aiMaxItems     = 200
	aiMaxItemBytes = 256 << 10
	aiMaxToolCalls = 50
)

func init() {
	projectionExtensions = append(projectionExtensions, func(r *repoEvents) Projection {
		return &aiProjection{repo: r, runtime: currentAI}
	})
}

type aiProjection struct {
	repo    *repoEvents
	runtime func() AIOptions
}

func (p *aiProjection) Name() string { return ProjectionAI }

func (p *aiProjection) Topics() []bus.Topic {
	return []bus.Topic{
		{Repo: p.repo.id, Worktree: bus.Any, Types: bus.Pattern("ai.session.**")},
		{Repo: p.repo.id, Worktree: bus.Any, Types: bus.Pattern("ai.draft.**")},
		// Phase 9: a delegation's record or session changed (published to
		// the home repository), or a compare of this repository changed.
		{Repo: p.repo.id, Worktree: bus.Any, Types: bus.Pattern("ai.delegate.**")},
		{Repo: p.repo.id, Worktree: bus.Any, Types: bus.Pattern("ai.compare.**")},
	}
}

func (p *aiProjection) Keys(e bus.Event) []ProjectionKey {
	if e.Repo == p.repo.id && bus.MatchAny(p.Topics(), e) {
		return p.AllKeys()
	}
	return nil
}

func (p *aiProjection) AllKeys() []ProjectionKey { return []ProjectionKey{{Repo: p.repo.id}} }

func (p *aiProjection) State(_ context.Context, key ProjectionKey) (json.RawMessage, error) {
	if key.Repo != p.repo.id || key.Worktree != "" {
		return jsonNull, nil
	}
	o := p.runtime()
	st := aiStateOf(o, string(p.repo.id), osHome())
	if o.Store != nil {
		st.History = aiHistory(o.Store, p.repo.common)
		if h := aisession.StoreHome(o.Store); h != "" {
			st.Delegations = aiDelegationsOf(o.Store, h, p.repo.common, osHome())
			st.Compares = aiCompares(o.Store, h, p.repo.common, osHome())
			st.Usage = aiUsageOf(h, p.repo.common, time.Now())
		}
	}
	return json.Marshal(st)
}

// aiStateOf builds the state of repository repo from the store. A store
// that cannot be read gives no sessions.
func aiStateOf(o AIOptions, repo, home string) AIState {
	st := AIState{Sessions: []AISession{}, MaxRunning: aisession.DefaultMaxRunning, Drafts: []AIDraft{}, Features: aiFeatures(),
		Delegations: []AIDelegation{}, Compares: []AICompare{},
		History: []AIHistoryEntry{}, Usage: AIUsageSummary{Rows: []AIUsageRow{}}}
	if o.MaxRunning != nil {
		st.MaxRunning = o.MaxRunning()
	}
	if o.Store == nil {
		return st
	}
	all, err := o.Store.List()
	if err != nil {
		return st
	}
	for _, s := range all {
		if s.State != aisession.StateEnded {
			st.Running++
		}
		switch {
		case s.Repo != repo:
		case s.Compare != "":
			// A compare run is shown in its compare (phase 9), not here.
		case s.IsDraft():
			// Drafts are listed apart, never among the sessions (phase 8).
			if len(st.Drafts) < aiMaxDrafts {
				st.Drafts = append(st.Drafts, aiDraftOf(o.Store, s, home))
			}
		case len(st.Sessions) < aiMaxSessions:
			st.Sessions = append(st.Sessions, aiSessionOf(o.Store, s, home))
		}
		// Phase 10A: a routed draft turn's result is listed under Drafts,
		// with its session's ID, once its draft.json is written.
		if s.Repo == repo && s.Kind == "" {
			for _, n := range aisession.TurnDrafts(o.Store, s.ID) {
				if len(st.Drafts) < aiMaxDrafts {
					st.Drafts = append(st.Drafts, aiTurnDraftOf(o.Store, s, n, home))
				}
			}
		}
	}
	return st
}

// ---- usage (phase 10B; ADR "Phase 10B usage") ----

// aiUsageOf totals the sessions of the repository whose common git
// directory is common that ended in the last 30 days, by feature and
// harness, from home's usage ledger. A ledger that cannot be read gives no
// usage.
func aiUsageOf(home, common string, now time.Time) AIUsageSummary {
	since := now.Add(-30 * 24 * time.Hour).UTC().Truncate(time.Second)
	records, err := aisession.ReadUsage(home, common, since)
	if err != nil {
		return AIUsageSummary{Rows: []AIUsageRow{}}
	}
	out := AIUsageSummary{Since: since, Sessions: len(records), Rows: []AIUsageRow{}}
	for _, r := range aisession.SumUsage(records, "") {
		row := AIUsageRow{Feature: r.Feature, Harness: r.Harness, HarnessName: r.HarnessName,
			Sessions: r.Sessions, Failed: r.Failed, DurationMS: r.DurationMS}
		for _, c := range r.Cost {
			row.Cost = append(row.Cost, AICost(c))
		}
		out.Rows = append(out.Rows, row)
	}
	return out
}

// ---- history (phase 10B; ADR "Phase 10B AI projection additions") ----

// aiHistory lists the kept, ended sessions and drafts of the repository
// whose common git directory is common, newest first. A store that cannot
// be read gives none.
func aiHistory(store aisession.Store, common string) []AIHistoryEntry {
	out := []AIHistoryEntry{}
	entries, _, err := aisession.History(store, common, aisession.Query{})
	if err != nil {
		return out
	}
	for _, e := range entries {
		out = append(out, AIHistoryEntry{
			Session: string(e.Session), Kind: e.Kind, Feature: e.Feature, Harness: e.Harness, HarnessName: e.HarnessName,
			Branch: e.Branch, Code: e.Code, StartedBy: e.StartedBy, CreatedAt: e.CreatedAt, EndedAt: e.EndedAt,
			Prompt: e.Prompt, ChangedFiles: e.ChangedFiles, Resumes: string(e.Resumes), ResumedBy: string(e.ResumedBy),
			Transcript: e.Transcript, Resumable: e.Resumable,
		})
	}
	return out
}

// ---- delegations and compares (phase 9; ADR "Phase 9 AI projection") ----

const aiMaxDelegations = 20

// aiCompares builds the compares of the repository whose common git
// directory is common. Production reads the compare records lane 9.3's
// internal/aicompare writes (aiComparesOf); a test may replace it.
var aiCompares = aiComparesOf

const (
	aiMaxCompares     = 20
	aiMaxDiffShown    = 64 << 10 // aicompare.MaxDiffShown
	aiMaxTestShown    = 64 << 10 // aicompare.MaxTestShown
	aiTestsNeedPerson = "not_run: needs_person"
	aiTestsNoCommand  = "not_run: no_test_command"
)

// compareFile is the part of aicompare.Compare (compare.json) the
// projection shows, under its JSON names.
type compareFile struct {
	ID        string              `json:"id"`
	Common    string              `json:"common"`
	Branch    string              `json:"branch"`
	Base      string              `json:"base"`
	State     string              `json:"state"`
	Code      string              `json:"code"`
	StartedBy aisession.Requester `json:"started_by"`
	CreatedAt time.Time           `json:"created_at"`
	EndedAt   *time.Time          `json:"ended_at"`
	Runs      []struct {
		Harness     string       `json:"harness"`
		HarnessName string       `json:"harness_name"`
		Session     aisession.ID `json:"session"`
		Worktree    string       `json:"worktree"`
		Branch      string       `json:"branch"`
		Code        string       `json:"code"`
		Files       []string     `json:"files"`
		DiffStat    string       `json:"diffstat"`
		DiffBytes   int          `json:"diff_bytes"`
		Cut         bool         `json:"cut"`
		DiffCode    string       `json:"diff_code"`
		Unasked     int          `json:"unasked"`
		Test        *struct {
			Code string `json:"code"`
		} `json:"test"`
	} `json:"runs"`
}

var aiHarnessRule = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// aiComparesOf lists the compares of the repository whose common git
// directory is common, newest first, from their records under home, as
// ai compare status lists them (aicompare.Listed): a refused record, or
// one naming a worktree outside the person's worktree.root, is listed as
// invalid with its ID and code only. A run's state and asks come from the
// session store; a run lists its files (files_listed) once its session
// ended with a diff kept (no diff_code), also when nothing changed.
func aiComparesOf(store aisession.Store, home, common, osHome string) []AICompare {
	out := []AICompare{}
	dir := filepath.Join(home, "ai", "compares")
	list, err := aicompare.Listed(aicompare.Deps{Home: home}, common)
	if err != nil {
		return out
	}
	var files []compareFile
	for _, c := range list {
		var f compareFile
		if b, err := json.Marshal(c); err != nil || json.Unmarshal(b, &f) != nil {
			continue
		}
		files = append(files, f)
	}
	sort.SliceStable(files, func(i, j int) bool {
		if !files[i].CreatedAt.Equal(files[j].CreatedAt) {
			return files[i].CreatedAt.After(files[j].CreatedAt)
		}
		return files[i].ID < files[j].ID
	})
	tests := aiTestsLine()
	shown := 0
	for _, c := range files {
		// An invalid record has no time to sort by: it is always listed and
		// does not count toward the newest aiMaxCompares.
		if c.State == "invalid" {
			out = append(out, AICompare{ID: c.ID, State: c.State, Code: c.Code, Runs: []AICompareRun{}})
			continue
		}
		if shown == aiMaxCompares {
			continue
		}
		shown++
		base := c.Base
		if len(base) > 12 {
			base = base[:12]
		}
		ac := AICompare{ID: c.ID, Base: base, Branch: c.Branch, State: c.State, Code: c.Code, StartedBy: c.StartedBy.Kind,
			CreatedAt: c.CreatedAt, EndedAt: c.EndedAt, Tests: tests, Runs: []AICompareRun{}}
		if c.State == "testing" || c.State == "done" {
			ac.Tests = c.State
		}
		for _, r := range c.Runs {
			run := AICompareRun{Harness: r.Harness, HarnessName: r.HarnessName, Session: string(r.Session), Worktree: tildePath(r.Worktree, osHome),
				Branch: r.Branch, Code: r.Code, DiffCode: r.DiffCode, Unasked: r.Unasked, Files: []string{}, DiffStat: r.DiffStat}
			ended := false
			if s, err := store.Get(r.Session); r.Session != "" && err == nil {
				run.State = string(s.State)
				ended = s.State == aisession.StateEnded
				if run.Code == "" {
					run.Code = s.Code
				}
				// The session counts what the record may not hold: a run still going, or a record written before the count was kept.
				run.Unasked = max(r.Unasked, s.Counters.Unasked)
				if !ended {
					if asks, err := store.Asks(s.ID); err == nil {
						run.Asks = len(asks)
					}
				}
			} else if c.State == "cancelled" {
				run.State = "cancelled"
			} else {
				run.State = "failed"
			}
			if ended && r.DiffCode == "" {
				run.FilesListed = true
				if r.Files != nil {
					run.Files = r.Files
				}
				run.Diff = aiRunFile(dir, c.ID, r.Harness, "diff", aiMaxDiffShown, false)
				run.Cut = r.Cut || r.DiffBytes > len(run.Diff)
			}
			if r.Test != nil {
				run.TestCode = r.Test.Code
				run.TestOutput = aiRunFile(dir, c.ID, r.Harness, "test", aiMaxTestShown, true)
			}
			ac.Runs = append(ac.Runs, run)
		}
		out = append(out, ac)
	}
	return out
}

// aiRunFile reads a run's stored diff (the start) or test tail (the end),
// sanitized again: the folder is one a same-user process could write.
func aiRunFile(dir, id, harness, ext string, max int, tail bool) string {
	if !aiHarnessRule.MatchString(harness) {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, id, "runs", harness+"."+ext))
	if err != nil {
		return ""
	}
	t := aisession.Sanitize(string(b), 0)
	if tail {
		return aisession.ClampStart(t, max)
	}
	return aisession.Clamp(t, max)
}

// aiTestsLine is a compare's tests line before tests run: no test command
// in the person's settings, or a person must run them. A test binary reads
// no real home.
var aiTestsLine = func() string {
	if testing.Testing() {
		return aiTestsNeedPerson
	}
	home, err := config.HomeDir()
	if err != nil {
		return aiTestsNeedPerson
	}
	if u, err := config.LoadUserAt(home); err == nil && strings.TrimSpace(u.AI.Compare.TestCommand) == "" {
		return aiTestsNoCommand
	}
	return aiTestsNeedPerson
}

// aiDelegationsOf lists the delegations started from the repository whose
// common git directory is common, newest first, from their records under
// home. Once a delegation has a session, its state is the session's, and
// its asks are counted from the store: the target's own (R4: shown,
// never answerable here).
func aiDelegationsOf(store aisession.Store, home, common, osHome string) []AIDelegation {
	out := []AIDelegation{}
	recs, err := aisession.ListDelegations(home)
	if err != nil {
		return out
	}
	for _, rec := range recs {
		if len(out) == aiMaxDelegations {
			break
		}
		if !sameDir(rec.Origin, common) {
			continue
		}
		start := rec.Start
		if len(start) > 12 {
			start = start[:12]
		}
		d := AIDelegation{ID: rec.ID, Target: rec.Target, Worktree: tildePath(rec.Worktree, osHome), Branch: rec.Branch, Start: start,
			Harness: rec.Harness, HarnessName: rec.HarnessName, State: rec.State, Code: rec.Code, StartedBy: rec.StartedBy.Kind, CreatedAt: rec.CreatedAt}
		if rec.Session != "" {
			if s, err := store.Get(rec.Session); err == nil {
				view := aiSessionOf(store, s, osHome)
				for i := range view.Asks {
					view.Asks[i].CanAllow = false // R4: answered in the target only
				}
				d.Session, d.State, d.Asks = &view, string(s.State), len(view.Asks)
				if s.Code != "" {
					d.Code = s.Code
				}
			}
		}
		out = append(out, d)
	}
	return out
}

func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if r, err := filepath.EvalSymlinks(a); err == nil {
		a = r
	}
	if r, err := filepath.EvalSymlinks(b); err == nil {
		b = r
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// ---- drafts (phase 8; ADR "Phase 8 AI projection and console routes") ----

const aiMaxDrafts = 20

// aiDraftOf is one draft from the store: its record, the manifest of its
// prompt item and, once finished, its draft.json. No event payload is
// read: they are never trusted.
func aiDraftOf(store aisession.Store, s aisession.Session, home string) AIDraft {
	out := AIDraft{
		Session: string(s.ID), Feature: s.Feature, Harness: s.Harness, HarnessName: s.HarnessName,
		Worktree: tildePath(s.Worktree, home), WorktreeID: s.WorktreeID, Branch: s.Branch,
		State: aiDraftState(s.State), Code: s.Code, StartedBy: s.StartedBy.Kind,
		CreatedAt: s.CreatedAt, EndedAt: s.EndedAt, Denied: s.Counters.Denied,
		Route: aiwork.Route{Target: aiwork.Draft, Harness: s.Harness, Reason: aiRouteDraft},
	}
	if first, err := store.Items(s.ID, 0, 1); err == nil && len(first) == 1 && first[0].Kind == aisession.ItemPrompt {
		var m ai.Manifest
		if json.Unmarshal([]byte(first[0].Text), &m) == nil {
			out.Manifest = &m
		}
	}
	if s.State == aisession.StateEnded {
		out.State = string(ai.DraftFailed)
		if raw, err := aisession.ReadDraft(store, s.ID); err == nil && raw != nil {
			var d ai.Draft
			if json.Unmarshal(raw, &d) == nil {
				out.Draft = &d
				out.State, out.Code, out.Warnings = string(d.State), d.Code, d.Warnings
			}
		}
	}
	return out
}

// The reasons a draft's route shows: agentflow's words, from the kind of
// draft only.
const (
	aiRouteDraft   = "A fresh draft session in an empty folder: it cannot change files."
	aiRouteSession = "A follow-up turn on the session already running in this worktree."
	aiRouteNew     = "A new session in this worktree, which asks before every write and command."
)

// aiTurnDraftOf is the draft a routed draft turn n of s wrote (phase 10A).
// It has no manifest: the turn's record is in the session's transcript.
func aiTurnDraftOf(store aisession.Store, s aisession.Session, n int, home string) AIDraft {
	out := AIDraft{
		Session: string(s.ID), Harness: s.Harness, HarnessName: s.HarnessName,
		Worktree: tildePath(s.Worktree, home), WorktreeID: s.WorktreeID, Branch: s.Branch,
		State: string(ai.DraftFailed), StartedBy: s.StartedBy.Kind, CreatedAt: s.CreatedAt, Turn: n,
		Route: aiwork.Route{Target: aiwork.Session, Session: s.ID, Harness: s.Harness, Ceiling: s.Ceiling, Reason: aiRouteSession},
	}
	if n == 1 {
		// Turn 1 of a session started for the work (phase 10B, New).
		out.Route.Target, out.Route.Reason = aiwork.New, aiRouteNew
	}
	if raw, err := aisession.ReadTurnDraft(store, s.ID, n); err == nil {
		var d ai.Draft
		if json.Unmarshal(raw, &d) == nil {
			out.Draft = &d
			out.Feature = string(d.Feature)
			out.State, out.Code, out.Warnings = string(d.State), d.Code, d.Warnings
		}
	}
	return out
}

// aiDraftState is a running draft's state for the page.
func aiDraftState(s aisession.State) string {
	switch s {
	case aisession.StateStarting, aisession.StateInitializing, aisession.StateCreating:
		return "starting"
	case aisession.StateRunning, aisession.StateWaiting:
		return "running"
	case aisession.StateCancelling:
		return "cancelling"
	}
	return string(s)
}

// aiFeatureState says, per registered feature, whether the console can
// offer "Draft with AI": from the effective configuration and the harness
// state the daemon already published, never by probing. A test binary
// reads no real home unless a test replaces it.
var aiFeatureState = func() (user *config.User, published map[string]harness.PublishedState) {
	if testing.Testing() {
		return nil, nil
	}
	home, err := config.HomeDir()
	if err != nil {
		return nil, nil
	}
	u, err := config.LoadUserAt(home)
	if err != nil {
		return nil, nil
	}
	p, _ := harness.NewFileStore(home).Published()
	return u, p
}

func aiFeatures() []AIFeature {
	user, published := aiFeatureState()
	out := []AIFeature{}
	for _, f := range ai.Features() {
		id := f.ID()
		af := AIFeature{ID: string(id), Label: ai.Label(id)}
		h := ""
		if user != nil {
			h = user.AI.Features.Harness(string(id))
		}
		switch {
		case h == "":
			af.Code, af.Fix = ai.CodeFeatureOff, "Choose a harness for this feature in Settings (ai.features."+string(id)+".harness)."
		case slices.Contains(user.AI.Harnesses.Disabled, h):
			af.Harness, af.Code, af.Fix = h, aisession.RefuseNotReady, "You turned this harness off in Settings."
		default:
			af.Harness = h
			if d, ok := user.AI.Harnesses.Overrides[h]; ok {
				af.HarnessName = aisession.SanitizeLine(d.Name, 64)
			}
			if st, ok := published[h]; ok && (st.State == harness.StateNative || st.State == harness.StateAdapterInstalled) {
				af.Available = true
			} else {
				af.Code, af.Fix = aisession.RefuseNotReady, "Check the harness on the Settings page, or run agentflow ai harnesses --probe --id "+aisession.SanitizeLine(h, 64)+"."
			}
		}
		out = append(out, af)
	}
	return out
}

func aiSessionOf(store aisession.Store, s aisession.Session, home string) AISession {
	out := AISession{
		ID: string(s.ID), Harness: s.Harness, HarnessName: s.HarnessName,
		Worktree: tildePath(s.Worktree, home), WorktreeID: s.WorktreeID, Branch: s.Branch,
		State: string(s.State), Code: s.Code, StartedBy: s.StartedBy.Kind, Client: s.StartedBy.Client,
		Ceiling: s.Ceiling, Home: s.Home, CreatedAt: s.CreatedAt, EndedAt: s.EndedAt,
		Items: []AIItem{}, ToolCalls: []AIToolCall{}, ChangedFiles: s.ChangedFiles, Counters: s.Counters,
		Turns: s.Turns, Queued: s.Queued, Feature: aisession.SanitizeLine(s.Feature, 64),
	}
	if u := s.Usage; u != nil {
		out.Usage = &AIUsage{Used: u.Used, Size: u.Size, CostAmount: u.CostAmount, CostCurrency: u.CostCurrency}
	}
	if first, err := store.Items(s.ID, 0, 1); err == nil && len(first) == 1 && first[0].Kind == aisession.ItemPrompt {
		out.Prompt = aisession.Clamp(first[0].Text, aisession.MaxPrompt)
	}
	items, truncated, _ := store.Tail(s.ID, aiMaxItems, aiMaxItemBytes)
	out.Truncated = truncated
	tools := map[string]int{} // ID -> index in out.ToolCalls
	terms := map[string]int{}
	for _, it := range items {
		out.Items = append(out.Items, aiItemOf(it))
		switch it.Kind {
		case aisession.ItemTool:
			var tc AIToolCall
			if json.Unmarshal(it.Data, &tc) != nil || tc.ID == "" {
				continue
			}
			if i, ok := tools[tc.ID]; ok {
				out.ToolCalls[i] = tc
			} else {
				tools[tc.ID] = len(out.ToolCalls)
				out.ToolCalls = append(out.ToolCalls, tc)
			}
		case aisession.ItemPlan:
			var plan struct {
				Entries []AIPlanEntry `json:"entries"`
			}
			if json.Unmarshal(it.Data, &plan) == nil {
				out.Plan = plan.Entries
			}
		case aisession.ItemUsage:
			if out.Usage != nil {
				var u struct {
					Reported bool `json:"cost_reported"`
				}
				if json.Unmarshal(it.Data, &u) == nil {
					out.Usage.CostReported = u.Reported
				}
			}
		case aisession.ItemTerminal:
			var t AITerminal
			if json.Unmarshal(it.Data, &t) != nil || t.ID == "" {
				continue // a denied terminal has no ID
			}
			if i, ok := terms[t.ID]; ok {
				out.Terminals[i] = t
			} else {
				terms[t.ID] = len(out.Terminals)
				out.Terminals = append(out.Terminals, t)
			}
		}
	}
	if n := len(out.ToolCalls); n > aiMaxToolCalls {
		out.ToolCalls = out.ToolCalls[n-aiMaxToolCalls:]
	}
	if s.State != aisession.StateEnded {
		asks, _ := store.Asks(s.ID)
		for _, a := range asks {
			out.Asks = append(out.Asks, aiAskOf(a))
		}
	}
	return out
}

func aiAskOf(a aisession.AskRecord) AIAsk {
	ask := AIAsk{
		ID: a.ID, Kind: string(a.Kind), ToolKind: string(a.ToolKind), Title: a.Title, Paths: a.Paths,
		Line: a.Line, Cwd: a.Cwd, EnvNames: a.EnvNames, Program: a.Program, ResolvedPaths: a.ResolvedPaths,
		Reason: a.Reason, CanAllow: a.CanAllow,
		ExpiresAt: a.ExpiresAt, Fingerprint: a.Fingerprint,
	}
	for _, e := range a.Env {
		ask.Env = append(ask.Env, AIEnv{Name: e.Name, Value: e.Value})
	}
	for _, o := range a.Options {
		ask.Options = append(ask.Options, AIOption{ID: o.OptionID, Name: o.Name, Kind: string(o.Kind)})
	}
	if d := a.Diff; d != nil {
		ask.Diff = &AIDiff{Path: d.Path, OldText: d.OldText, NewText: d.NewText, Cut: d.Cut}
	}
	return ask
}

// turnRequester is a stored item's requester when it is one the host
// records (aisession.TurnRequester), else "".
func turnRequester(r string) string {
	switch r {
	case aisession.TurnByPerson, aisession.TurnByAgent, aisession.TurnByConsole:
		return r
	}
	return ""
}

// aiItemOf is a stored transcript item as the projection shows it.
func aiItemOf(it aisession.Item) AIItem {
	out := AIItem{Seq: it.Seq, Time: it.Time, Kind: it.Kind, Text: it.Text, ToolCall: it.ToolCall,
		Turn: it.Turn, Requester: turnRequester(it.Requester)}
	if it.Kind == aisession.ItemInfo && len(it.Data) > 0 {
		var d struct {
			Turn *int   `json:"dropped_turn"`
			Code string `json:"code"`
		}
		if json.Unmarshal(it.Data, &d) == nil && d.Turn != nil && *d.Turn > 0 {
			out.Dropped = &AIDroppedTurn{Turn: *d.Turn, Code: aisession.SanitizeLine(d.Code, 64)}
		}
	}
	return out
}
