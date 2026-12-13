package aicompare

import (
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

type ID string // "aic_" + the first 16 hex of SHA-256(home common, base, harnesses in order, prompt)

const (
	MinHarnesses       = 2
	MaxHarnesses       = 4         // and never more than max_running minus the running sessions
	MaxDiffStored      = 1 << 20   // per run, in the compare store; past it "cut"
	MaxDiffShown       = 64 << 10  // per run, in tool output, CLI text and the console
	MaxTestOutput      = 256 << 10 // per run, the tail kept
	MaxTestShown       = 64 << 10
	DefaultTestTimeout = 10 * time.Minute
)

type Request struct {
	Harnesses []string // distinct harness IDs, in the order shown
	Prompt    string   // at most the phase 7 prompt cap
	Dir       string   // the starting process's own directory
}

// Plan is the confirmation summary.
type Plan struct {
	Compare     ID            `json:"compare"`
	Base        string        `json:"base"`                  // HEAD's full SHA in the starting worktree
	Branch      string        `json:"branch"`                // the starting worktree's branch
	NotCarried  []string      `json:"not_carried,omitempty"` // uncommitted paths, which the runs do not get
	Runs        []RunPlan     `json:"runs"`
	Tests       string        `json:"tests"`                  // "after the sessions end, in each worktree" | "not_run: needs_person" | "not_run: no_test_command"
	TestCommand []string      `json:"test_command,omitempty"` // the person's words, as they will run
	TestTimeout time.Duration `json:"test_timeout"`
	Keep        string        `json:"keep"` // fixed text: kept until agentflow ai discard <id>
}

type RunPlan struct {
	Harness  string         `json:"harness"`
	Worktree string         `json:"worktree"` // <personal worktree root>/<repo>/compare/<id>/<harness>-<id>
	Branch   string         `json:"branch"`   // compare/<id>/<harness>
	Git      gitx.SafePlan  `json:"git"`
	AI       aisession.Plan `json:"ai"`
}

type State string // creating, running, ended, testing, done, failed, cancelled

// Compare is compares/<id>/compare.json (0600).
type Compare struct {
	ID        ID                  `json:"id"`
	Common    string              `json:"common"`
	From      string              `json:"from"`             // the starting worktree's top level, absolute and resolved (amendment)
	Branch    string              `json:"branch,omitempty"` // its branch (amendment)
	Base      string              `json:"base"`
	State     State               `json:"state"`
	Code      string              `json:"code,omitempty"`
	StartedBy aisession.Requester `json:"started_by"`
	Runs      []Run               `json:"runs"`
	CreatedAt time.Time           `json:"created_at"`
	EndedAt   *time.Time          `json:"ended_at,omitempty"`
	// TestingPID and TestingUntil name the process running the tests while
	// the state is testing, and when its tests end at the latest (every
	// run's time limit), so a removed testing.lock does not end a compare
	// whose tests still run (phase 11 P9.10).
	TestingPID   int        `json:"testing_pid,omitempty"`
	TestingUntil *time.Time `json:"testing_until,omitempty"`
}

type Run struct {
	Harness     string       `json:"harness"`
	HarnessName string       `json:"harness_name"`
	Session     aisession.ID `json:"session"`
	Worktree    string       `json:"worktree"`
	Branch      string       `json:"branch"`
	Code        string       `json:"code,omitempty"`    // the session's end code
	Unasked     int          `json:"unasked,omitempty"` // times the harness acted without asking
	Files       []string     `json:"files"`             // changed paths against Base, untracked included
	DiffStat    string       `json:"diffstat"`
	DiffBytes   int          `json:"diff_bytes"`
	Cut         bool         `json:"cut,omitempty"`
	DiffCode    string       `json:"diff_code,omitempty"` // why the run keeps no diff: git_include and the rest (amendment)
	Test        *Test        `json:"test,omitempty"`
}

type Test struct {
	Argv       []string            `json:"argv"`
	Code       string              `json:"code"` // passed, failed, timeout, refused
	Exit       int                 `json:"exit"`
	DurationMS int64               `json:"duration_ms"`
	Bytes      int                 `json:"bytes"`
	RanBy      aisession.Requester `json:"ran_by"` // always a person
	At         time.Time           `json:"at"`
}
