package webui

import (
	"time"

	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aiwork"
)

// Phase 7 AI projection state (lane 7.2). The contract is in the ADR,
// section "Phase 7 AI projection". Changing a shape needs an amendment.
// Every string is the session store's sanitized text; paths under the OS
// home are shown as "~/...".

const ProjectionAI = "ai"

// AIState is the "ai" state: this repository's sessions and drafts,
// newest first, and the draft features (phase 8, ADR "Phase 8 AI
// projection and console routes").
type AIState struct {
	Sessions   []AISession `json:"sessions"` // at most 20; drafts are not listed here
	Running    int         `json:"running"`  // across the user, drafts included
	MaxRunning int         `json:"max_running"`
	Drafts     []AIDraft   `json:"drafts"`   // this repository's, newest first, at most 20
	Features   []AIFeature `json:"features"` // every feature, in ai.Features() order
	// Phase 9 (ADR "Phase 9 AI projection and console routes").
	Delegations []AIDelegation `json:"delegations"` // started from this repository, newest first, at most 20
	Compares    []AICompare    `json:"compares"`    // this repository's, newest first, at most 20
	// Phase 10B (ADR "Phase 10B AI projection additions").
	History []AIHistoryEntry `json:"history"` // every kept ended session and draft of this repository, newest first
	Usage   AIUsageSummary   `json:"usage"`   // the last 30 days
}

// AIDelegation is one delegation started from this repository and, once
// started, its session in the target.
type AIDelegation struct {
	ID          string     `json:"id"`
	Target      string     `json:"target"`
	Worktree    string     `json:"worktree"` // "~/..."
	Branch      string     `json:"branch"`
	Start       string     `json:"start"` // short SHA
	Harness     string     `json:"harness"`
	HarnessName string     `json:"harness_name"`
	State       string     `json:"state"` // creating, failed, started, discarded; then the session's state
	Code        string     `json:"code,omitempty"`
	StartedBy   string     `json:"started_by"` // person, agent
	CreatedAt   time.Time  `json:"created_at"`
	Session     *AISession `json:"session,omitempty"` // its stream, as on the phase 7 page; asks shown, never answerable here (R4)
	Asks        int        `json:"asks"`              // waiting requests, read from the target's store
}

// AICompare is one compare of this repository.
type AICompare struct {
	ID        string         `json:"id"`
	Base      string         `json:"base"` // short SHA
	Branch    string         `json:"branch"`
	State     string         `json:"state"`
	Code      string         `json:"code,omitempty"`
	StartedBy string         `json:"started_by"`
	CreatedAt time.Time      `json:"created_at"`
	EndedAt   *time.Time     `json:"ended_at,omitempty"`
	Tests     string         `json:"tests"` // done, not_run: needs_person, not_run: no_test_command, testing
	Runs      []AICompareRun `json:"runs"`
}

// AICompareRun is one harness's run of a compare.
type AICompareRun struct {
	Harness     string   `json:"harness"`
	HarnessName string   `json:"harness_name"`
	Session     string   `json:"session"`
	Worktree    string   `json:"worktree"`
	Branch      string   `json:"branch"`
	State       string   `json:"state"`               // the run session's state, or failed, cancelled
	Code        string   `json:"code,omitempty"`      // the run session's end code
	DiffCode    string   `json:"diff_code,omitempty"` // the git refusal code when the diff was refused
	Asks        int      `json:"asks"`                // waiting requests of the run
	Unasked     int      `json:"unasked"`             // times the harness acted without asking
	Files       []string `json:"files"`
	FilesListed bool     `json:"files_listed"` // false when DiffCode is set: Files is then empty
	DiffStat    string   `json:"diffstat"`
	Diff        string   `json:"diff"` // sanitized, at most MaxDiffShown
	Cut         bool     `json:"cut"`
	TestCode    string   `json:"test_code,omitempty"`
	TestOutput  string   `json:"test_output,omitempty"` // sanitized tail, at most MaxTestShown
}

// AIFeature says whether the console can offer "Draft with AI".
type AIFeature struct {
	ID          string `json:"id"`
	Label       string `json:"label"` // agentflow's words
	Harness     string `json:"harness,omitempty"`
	HarnessName string `json:"harness_name,omitempty"`
	Available   bool   `json:"available"`
	Code        string `json:"code,omitempty"` // feature_off, not_ready, repo_disabled, ...
	Fix         string `json:"fix,omitempty"`
}

// AIDraft is one draft session and, once finished, its result.
type AIDraft struct {
	Session     string       `json:"session"`
	Feature     string       `json:"feature"`
	Harness     string       `json:"harness"`
	HarnessName string       `json:"harness_name"`
	Worktree    string       `json:"worktree"` // "~/..."
	WorktreeID  string       `json:"worktree_id"`
	Branch      string       `json:"branch,omitempty"`
	State       string       `json:"state"` // starting, running, cancelling, ready, invalid, failed, cancelled
	Code        string       `json:"code,omitempty"`
	StartedBy   string       `json:"started_by"` // person, agent
	CreatedAt   time.Time    `json:"created_at"`
	EndedAt     *time.Time   `json:"ended_at,omitempty"`
	Manifest    *ai.Manifest `json:"manifest"`
	Draft       *ai.Draft    `json:"draft,omitempty"`    // set once finished
	Denied      int          `json:"denied"`             // requests the draft profile denied
	Warnings    []ai.Issue   `json:"warnings,omitempty"` // worktree_changed and the draft's own
	// Turn is the follow-up turn that wrote a routed draft; 0 for a draft
	// session (phase 10A, ADR "Phase 10A AI projection additions").
	Turn int `json:"turn"`
	// Route is where the draft ran: draft (a fresh draft session) or
	// session (a follow-up turn on the session running in the worktree).
	Route aiwork.Route `json:"route"`
}

type AISession struct {
	ID           string             `json:"id"`
	Harness      string             `json:"harness"`
	HarnessName  string             `json:"harness_name"`
	Worktree     string             `json:"worktree"` // "~/..."
	WorktreeID   string             `json:"worktree_id"`
	Branch       string             `json:"branch,omitempty"`
	State        string             `json:"state"` // as aisession.State, idle included (phase 10A)
	Code         string             `json:"code,omitempty"`
	StartedBy    string             `json:"started_by"` // person, agent
	Client       string             `json:"client,omitempty"`
	Ceiling      string             `json:"ceiling,omitempty"`
	Home         string             `json:"home"`
	CreatedAt    time.Time          `json:"created_at"`
	EndedAt      *time.Time         `json:"ended_at,omitempty"`
	Prompt       string             `json:"prompt"` // at most 4 KiB
	Usage        *AIUsage           `json:"usage,omitempty"`
	Plan         []AIPlanEntry      `json:"plan,omitempty"`
	Items        []AIItem           `json:"items"`      // the last 200 items or 256 KiB, oldest first
	Truncated    bool               `json:"truncated"`  // older items exist
	ToolCalls    []AIToolCall       `json:"tool_calls"` // the last 50
	Terminals    []AITerminal       `json:"terminals,omitempty"`
	Asks         []AIAsk            `json:"asks,omitempty"` // waiting only
	ChangedFiles []string           `json:"changed_files,omitempty"`
	Counters     aisession.Counters `json:"counters"`
	// Phase 10A (ADR "Phase 10A AI projection additions"): the prompt
	// turns run so far and the follow-ups queued.
	Turns  int `json:"turns"`
	Queued int `json:"queued"`
	// Feature is the draft feature the session was started for (phase 11
	// UI review): its first prompt is then the request Agentflow built, not
	// the person's own words. Empty for an ai run session. Display data only.
	Feature string `json:"feature,omitempty"`
}

type AIUsage struct {
	Used         uint64  `json:"used"`
	Size         uint64  `json:"size"`
	CostAmount   float64 `json:"cost_amount,omitempty"`
	CostCurrency string  `json:"cost_currency,omitempty"`
	// CostReported is always the agent's own figure.
	CostReported bool `json:"cost_reported"`
}

type AIPlanEntry struct {
	Content  string `json:"content"`
	Priority string `json:"priority"`
	Status   string `json:"status"`
}

type AIItem struct {
	Seq      int64     `json:"seq"`
	Time     time.Time `json:"time"`
	Kind     string    `json:"kind"` // as aisession.Item.Kind
	Text     string    `json:"text,omitempty"`
	ToolCall string    `json:"tool_call,omitempty"`
	// Phase 11 (A.1, B.12): the prompt turn the item belongs to (0 in a
	// transcript stored before phase 11) and who asked for it: person,
	// agent or console (aisession.TurnRequester). Display data only: never
	// used to decide what an agent may do.
	Turn      int    `json:"turn,omitempty"`
	Requester string `json:"requester,omitempty"`
	// Dropped is set on the record of a queued turn that was dropped
	// (phase 11 A.2): which turn, and why.
	Dropped *AIDroppedTurn `json:"dropped,omitempty"`
}

// AIDroppedTurn is a queued turn that never ran: its number and the code
// that ended the session or the queue.
type AIDroppedTurn struct {
	Turn int    `json:"turn"`
	Code string `json:"code"`
}

type AIToolCall struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"` // the agent's words
	Kind      string   `json:"kind"`
	Status    string   `json:"status"`
	Locations []string `json:"locations,omitempty"` // worktree-relative, or "~/..." outside
	Diffs     []AIDiff `json:"diffs,omitempty"`
	Terminal  string   `json:"terminal,omitempty"`
	Asked     bool     `json:"asked"`
	Unasked   bool     `json:"unasked"`
}

type AIDiff struct {
	Path    string `json:"path"`
	OldText string `json:"old_text,omitempty"` // at most 64 KiB each
	NewText string `json:"new_text"`
	Cut     bool   `json:"cut,omitempty"`
}

type AITerminal struct {
	ID     string `json:"id"`
	Line   string `json:"line"`   // POSIX-quoted command
	Cwd    string `json:"cwd"`    // worktree-relative
	Output string `json:"output"` // the last 64 KiB, sequences removed
	Exit   *int   `json:"exit,omitempty"`
	Signal string `json:"signal,omitempty"`
}

type AIAsk struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	ToolKind string   `json:"tool_kind,omitempty"`
	Title    string   `json:"title,omitempty"` // the agent's words
	Paths    []string `json:"paths,omitempty"`
	Line     string   `json:"line,omitempty"`
	Cwd      string   `json:"cwd,omitempty"`
	EnvNames []string `json:"env_names,omitempty"`
	// Env is a terminal ask's environment entries with their values, and
	// Program the resolved program it would start; ResolvedPaths, when set,
	// is where each of Paths leads through a link. Like Diff they come from
	// the 0600 ask file only and reach the page only in this state.
	Env           []AIEnv    `json:"env,omitempty"`
	Program       string     `json:"program,omitempty"`
	ResolvedPaths []string   `json:"resolved_paths,omitempty"`
	Options       []AIOption `json:"options,omitempty"`
	// Diff, for an fs_write ask: what the write would change (phase 7
	// amendment). Not redacted.
	Diff        *AIDiff   `json:"diff,omitempty"`
	Reason      string    `json:"reason"`
	CanAllow    bool      `json:"can_allow"`
	ExpiresAt   time.Time `json:"expires_at"`
	Fingerprint string    `json:"fingerprint"`
}

// AIEnv is one environment entry of a terminal ask.
type AIEnv struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type AIOption struct {
	ID   string `json:"id"`
	Name string `json:"name"` // the agent's words
	Kind string `json:"kind"`
}

// AIHistoryEntry is one kept session or draft that has ended.
type AIHistoryEntry struct {
	Session      string     `json:"session"`
	Kind         string     `json:"kind"` // "", draft, delegate, compare
	Feature      string     `json:"feature,omitempty"`
	Harness      string     `json:"harness"`
	HarnessName  string     `json:"harness_name"`
	Branch       string     `json:"branch,omitempty"`
	Code         string     `json:"code,omitempty"`
	StartedBy    string     `json:"started_by"` // person, agent
	CreatedAt    time.Time  `json:"created_at"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
	Prompt       string     `json:"prompt,omitempty"` // ai run: its first 200 bytes, sanitized; drafts: none
	ChangedFiles int        `json:"changed_files"`
	Resumes      string     `json:"resumes,omitempty"`
	ResumedBy    string     `json:"resumed_by,omitempty"` // the newest session that continues it
	Transcript   bool       `json:"transcript"`           // false when keep_transcripts removed it
	Resumable    bool       `json:"resumable"`            // R17 from the record alone; the harness is checked when resumed
}

// AIUsageSummary is the usage of this repository's sessions since a time,
// in rows per feature and harness. AIUsage is one session's own.
type AIUsageSummary struct {
	Since    time.Time    `json:"since"`
	Sessions int          `json:"sessions"`
	Rows     []AIUsageRow `json:"rows"`
}

// AIUsageRow totals one feature on one harness.
type AIUsageRow struct {
	Feature     string   `json:"feature"` // run, resume, review, delegate, compare, or a draft feature
	Harness     string   `json:"harness"`
	HarnessName string   `json:"harness_name"`
	Sessions    int      `json:"sessions"`
	Failed      int      `json:"failed"`
	DurationMS  int64    `json:"duration_ms"`
	Cost        []AICost `json:"cost,omitempty"` // per currency, as reported
}

// AICost is the cost the harness reported, in one currency.
type AICost struct {
	Currency string  `json:"currency"`
	Amount   float64 `json:"amount"`
	Sessions int     `json:"sessions"` // that reported a cost
}
