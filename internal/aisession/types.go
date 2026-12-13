package aisession

import (
	"context"
	"encoding/json"
	"io/fs"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/bus"
)

// ID is a session ID: "ais_" and 32 lowercase hex characters.
type ID string

// IDPrefix starts every session ID.
const IDPrefix = "ais_"

// Options is what the session layer needs from the app, command, webui and
// plugin layers ("Phase 7 package dependencies"). Lane 7.3 wires them in
// internal/command/ops/ai_sessions.go (ops.AISessionOptions).
type Options struct {
	Home    string // the agentflow home
	Version string // agentflow's version, for clientInfo
	// Emit delivers one event (command/deliver: the store.Exists check, the
	// socket, the unknown_worktree retry). nil drops events.
	Emit func(ctx context.Context, e bus.Event) error
	// WorktreeID is webui.IdentifyWorktree's ID for dir.
	WorktreeID func(ctx context.Context, dir string) (string, error)
	// PluginDeny runs the registered Invoker stages (command.CheckStages)
	// for a synthetic operation "ai.request" with the request's gate class
	// and action and the session's branch; a non-nil error is a plugin deny.
	PluginDeny func(ctx context.Context, class, action, branch string) error
	// MergeBase is policy.NeverOptions.MergeBase, as the pre-bash hook wires it.
	MergeBase func(cmd string) (string, error)
	// Detach starts the detached host; nil means re-execute os.Executable.
	Detach func(ctx context.Context, id ID) error
	// MCPServer is the server entry for session/new, or nil for none.
	MCPServer func(id ID) *acp.MCPServer
	// FinishDraft turns a draft's targets file, stop reason and answer
	// text into draft.json (ADR "Phase 8 draft sessions"). It does no I/O.
	// ops.AISessionOptions wires it to ai.Finish; nil ends every draft
	// failed with no candidates.
	FinishDraft func(id ID, targets []byte, stopReason, answer string) (draft []byte)
	// WorkDirs lists the repositories the console daemon serves (their
	// common git directories). PATH entries inside any worktree of them, or
	// of the session's own repository, are dropped from the session PATH,
	// and SHELL there is not passed. An error refuses the start
	// (unsafe_environment): the repositories cannot be told. nil means
	// only the session's own repository. (Integration amendment, 2026-11-27.)
	WorkDirs func(ctx context.Context) ([]string, error)
	Now      func() time.Time
	// AccountHome is the OS account's own agentflow home (~/.agentflow of
	// the os/user account, not $HOME or AGENTFLOW_HOME). When it differs
	// from Home, its settings may only make a session stricter and its
	// sessions count toward the caps (account.go). Empty: no account layer
	// (tests, unless they set one).
	AccountHome string
	// FinishCompare is called by the host after a compare run's session
	// ended and before ai.session.ended (ADR "Phase 9 session additions").
	// ops.AISessionOptions wires it to aicompare.Finish. nil leaves the run
	// without a diff.
	FinishCompare func(ctx context.Context, s Session)
	// EmitDelegate publishes a delegated session's ai.delegate.changed to
	// its home repository, whose common git directory is origin
	// (integration amendment: the session's own Emit publishes to the
	// target). ops.AISessionOptions wires it to notifysock.Deliver; nil
	// publishes nothing, and the record stays the truth.
	EmitDelegate func(ctx context.Context, origin string, e bus.Event) error
}

// ---- lifecycle ("Phase 7 session lifecycle") ----

// State is a session's lifecycle state.
type State string

const (
	StateStarting     State = "starting"
	StateInitializing State = "initializing"
	StateCreating     State = "creating"
	StateRunning      State = "running"
	StateWaiting      State = "waiting" // an ask is held for a person
	StateCancelling   State = "cancelling"
	StateEnded        State = "ended"
)

// StateIdle is between turns: the harness is alive, no prompt runs (ADR
// "Phase 10A follow-up turns").
const StateIdle State = "idle"

// Transitions lists the states each state may move to. Every transition
// is written to session.json under the store lock and publishes
// ai.session.changed. Ended is final.
var Transitions = map[State][]State{
	StateStarting:     {StateInitializing, StateEnded},
	StateInitializing: {StateCreating, StateEnded},
	StateCreating:     {StateRunning, StateEnded},
	StateRunning:      {StateWaiting, StateIdle, StateCancelling, StateEnded},
	StateWaiting:      {StateRunning, StateCancelling, StateEnded},
	StateIdle:         {StateRunning, StateCancelling, StateEnded},
	StateCancelling:   {StateEnded},
	StateEnded:        {},
}

// End codes (Session.Code once ended). A turn that the agent ended carries
// its stop reason: end_turn, max_tokens, max_turn_requests, refusal or
// cancelled.
const (
	CodeEndTurn         = string(acp.StopEndTurn)
	CodeMaxTokens       = string(acp.StopMaxTokens)
	CodeMaxTurnRequests = string(acp.StopMaxTurnRequests)
	CodeRefusal         = string(acp.StopRefusal)
	CodeCancelled       = string(acp.StopCancelled) // ai cancel
	CodeLaunch          = "launch"
	CodeProtocolVersion = "protocol_version"
	CodeProtocol        = "protocol"
	CodeTimeout         = "timeout" // initialize, session/new or set_mode
	CodeAuthRequired    = "auth_required"
	CodeLimitDuration   = "limit_duration"
	CodeLimitIdle       = "limit_idle"
	CodeLimitOutput     = "limit_output"
	CodeUnasked         = "unasked"
	CodeExited          = "exited"
	CodeHostLost        = "host_lost"
)

// Refusal codes of Prepare and Start (Refusal.Code), in the order ai.run
// checks them.
const (
	RefuseNested            = "nested"
	RefuseAgentStartOff     = "agent_start_off"
	RefuseRepoDisabled      = "repo_disabled"
	RefusePrimaryCheckout   = "primary_checkout"
	RefuseNotReady          = "not_ready"
	RefusePluginLaunch      = "plugin_launch"
	RefuseUnsafeEnvironment = "unsafe_environment"
	RefuseHomeUnsafe        = "home_unsafe"
	RefuseTestGuard         = "test_guard"
	RefuseLimitRunning      = "limit_running"
	RefuseLimitWorktree     = "limit_worktree"
	RefuseLimitRate         = "limit_rate"
	RefuseNotWorktree       = "not_worktree" // the directory is not in a git worktree
	// Phase 8 draft refusals.
	RefuseFeatureOffAccount  = "feature_off_account" // the account's own home names another harness
	RefuseLimitDraftWorktree = "limit_draft_worktree"
	RefuseLimitDraftRate     = "limit_draft_rate"
	// Phase 9 refusals of a delegation or a compare (ADR "Phase 9 delegate
	// over ACP", "Phase 9 compare", "Phase 9 discard"). The git refusals
	// (git_include and the rest) are gitx's codes.
	RefuseTargetNotListed        = "target_not_listed"         // not a key of the person's worktree.checkouts
	RefuseTargetNotListedAccount = "target_not_listed_account" // the account's own home does not list the same path (R2)
	RefuseTargetOwner            = "target_owner"              // --repo OWNER/NAME and origin is another repository
	RefuseTargetNotPrimary       = "target_not_primary"        // the listed path is not a primary checkout
	RefuseTargetIsHome           = "target_is_home"
	RefuseNoBase                 = "no_base"           // neither origin/<default> nor <default> exists
	RefuseDelegationExists       = "delegation_exists" // R7
	RefuseCompareExists          = "compare_exists"    // R7
	RefuseWorktreeRootAccount    = "worktree_root_account"
	RefuseWorktreeRootUnsafe     = "worktree_root_unsafe"
	RefuseTestCommandAccount     = "test_command_account" // R2
	RefuseRunning                = "running"              // ai discard while a session of the ID runs
	RefuseNotImplemented         = "not_implemented"      // a phase 9 start this build does not run yet
	// Phase 10A refusals (ADR "Phase 10A follow-up turns", "Phase 10A
	// delivery targets and the router").
	RefuseLimitTurns   = "limit_turns"   // ai.sessions.max_turns turns in this session
	RefuseLimitQueue   = "limit_queue"   // MaxQueued turns already queued
	RefuseWorktreeBusy = "worktree_busy" // a delegate or compare session runs in the worktree
)

// Phase 10A resume codes (ADR "Phase 10A resume"; the declarations of
// the first phase 10 draft's "Phase 10 resume", which 10A moves there).
const (
	CodeResumeUnsupported = "resume_unsupported" // initialize said loadSession false
	CodeResumeUnavailable = "resume_unavailable" // no agent-session.id
	CodeResumeKind        = "resume_kind"        // not an ai run session (R17)
	CodeResumeScope       = "resume_scope"       // another worktree or branch (R17)
	CodeHarnessChanged    = "harness_changed"    // the harness's identity changed (R17)
	CodeResumeReplay      = "resume_replay"      // a request during the replay (R20)
)

// Draft codes (ADR "Phase 8 draft sessions"): a request the draft profile
// denied (a verdict code), a tool call that ended the draft, an answer
// past MaxDraftAnswer (end codes).
const (
	CodeDraftProfile   = "draft_profile"
	CodeDraftTool      = "draft_tool"
	CodeAnswerTooLarge = "answer_too_large"
)

// Refusal is the error Prepare, Start, Answer and Cancel return for a rule
// that refuses. Code is fixed; Message and Fix are agentflow's own text.
type Refusal struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
}

func (r *Refusal) Error() string { return r.Message }

// ---- requester ("Phase 7 who may start a session and who may answer") ----

// Requester kinds and surfaces.
const (
	RequesterPerson  = "person"
	RequesterAgent   = "agent"
	RequesterSession = "session"

	SurfaceTerminal = "terminal"
	SurfaceConsole  = "console"
	SurfaceCLI      = "cli"
	SurfaceMCP      = "mcp"
)

// Requester is set by the calling surface, never by an input field.
type Requester struct {
	Kind    string `json:"kind"`              // person, agent, session
	Surface string `json:"surface,omitempty"` // terminal, console, cli, mcp
	Client  string `json:"client,omitempty"`  // the app client: "cli", "claude", "ai-session:<id>"
	Session ID     `json:"session,omitempty"` // the caller's own session when Kind is session, else ""
}

// Turn requesters: who asked for a prompt turn, as transcript items name
// it (Item.Requester, phase 11 A.1).
const (
	TurnByPerson  = "person"
	TurnByAgent   = "agent"
	TurnByConsole = "console"
)

// TurnRequester is how a transcript item names the requester of its turn:
// console for a person in the console, person for a person elsewhere, and
// agent for every other kind (an agent, or an AI session as its caller).
// An empty requester (a queued record that did not read) is "".
func TurnRequester(r Requester) string {
	switch {
	case r.Kind == "":
		return ""
	case r.Kind == RequesterPerson && r.Surface == SurfaceConsole:
		return TurnByConsole
	case r.Kind == RequesterPerson:
		return TurnByPerson
	}
	return TurnByAgent
}

type requesterKey struct{}

type assistantKey struct{}

// WithAssistant marks ctx as the console Assistant's own call for chat. Only
// internal/webui/assistant.go sets it, after the console's checks; the
// Manager honours it for a person at the console only, so an agent, the CLI
// and the MCP tools can never carry it.
func WithAssistant(ctx context.Context, chat string) context.Context {
	return context.WithValue(ctx, assistantKey{}, chat)
}

// AssistantFrom returns the chat WithAssistant set, or "".
func AssistantFrom(ctx context.Context) string {
	c, _ := ctx.Value(assistantKey{}).(string)
	return c
}

// AssistantStay is how long an idle Assistant session waits for the next
// message before it ends (the chat then resumes in a new session). It does
// not depend on ai.sessions.stay, whose default is 0.
const AssistantStay = 30 * time.Minute

// WithRequester carries r in ctx.
func WithRequester(ctx context.Context, r Requester) context.Context {
	return context.WithValue(ctx, requesterKey{}, r)
}

// RequesterFrom returns the requester WithRequester set. Without one the
// caller is treated as an agent by every rule.
func RequesterFrom(ctx context.Context) (Requester, bool) {
	r, ok := ctx.Value(requesterKey{}).(Requester)
	return r, ok
}

// ---- permission chain ("Phase 7 permission chain") ----

// Kind is what the agent asked for.
type Kind string

const (
	KindPermission Kind = "permission" // session/request_permission
	KindRead       Kind = "fs_read"    // fs/read_text_file
	KindWrite      Kind = "fs_write"   // fs/write_text_file
	KindTerminal   Kind = "terminal"   // terminal/create
)

// Request is one agent request, as agentflow resolved it. Title, ToolKind,
// ToolCallID and Options are the agent's words (display only): Title and
// the option names as the harness sent them, the rest sanitized;
// everything else agentflow worked out itself.
type Request struct {
	Session    ID
	Kind       Kind
	ToolCallID string
	ToolKind   acp.ToolKind
	Title      string
	Options    []acp.PermissionOption
	// Paths: fs path, or the tool call's locations, resolved by the boundary.
	Paths   []Path
	Command *Command // KindTerminal
	Size    int64    // KindWrite: content bytes
	// Set by the never-list: only a person may allow this.
	PersonOnly bool
	// Reason is why it would ask: control_file, secret_file, terminal,
	// repository_program, no_locations, kind, rule, gate, ceiling.
	Reason string
	// turn is the turn the request arrived in (F1): what it does must
	// happen in that turn, never after it or in a later one.
	turn int
}

type Path struct {
	Abs    string // cleaned absolute path as asked
	Rel    string // slash path relative to the worktree root; "" when outside
	Real   string // resolved, when it exists
	Exists bool

	// What resolve found, kept so the read and the write compare the file
	// they open with the one the chain classified (os.SameFile), not with
	// whatever the path names at that moment: info is the file (nil when it
	// did not exist), dir the folder it is in (nil when that did not exist).
	info, dir fs.FileInfo
}

type Command struct {
	Program  string // as asked
	Resolved string // absolute, after lookup on the session PATH
	Args     []string
	Cwd      Path
	EnvNames []string // the agent's env names; values are never shown or stored
	Line     string   // POSIX-quoted Program and Args, for the never-list and the boundary
}

type Decision string

const (
	Allow Decision = "allow"
	Deny  Decision = "deny"
	Ask   Decision = "ask" // hold it for a person
)

// Verdict names who decided and why.
type Verdict struct {
	Decision Decision
	Handler  string // never, boundary, rule, gate, default, person, timeout, cancel
	Code     string // e.g. outside_worktree, git_dir, never_list, rule:<name>, gate_never
}

type Next func(ctx context.Context, r *Request) Verdict

// PermissionHandler is one link of the chain. It returns Deny, or sets
// fields on r and returns next(ctx, r). Only the rule and gate links may
// return Allow or Ask.
type PermissionHandler interface {
	Decide(ctx context.Context, r *Request, next Next) Verdict
}

// Verdict handlers.
const (
	HandlerNever    = "never"
	HandlerBoundary = "boundary"
	HandlerRule     = "rule"
	HandlerGate     = "gate"
	HandlerDefault  = "default"
	HandlerPerson   = "person"
	HandlerTimeout  = "timeout"
	HandlerCancel   = "cancel"
	HandlerLimit    = "limit" // asks waiting, ask rate, terminals: before the chain
)

// Verdict codes. A rule verdict's code is "rule:" and the rule's name; a
// plugin rule's "plugin:" and the plugin ID.
const (
	// boundary and file access ("Phase 7 file access")
	VerdictRelative         = "relative"
	VerdictOutsideWorktree  = "outside_worktree"
	VerdictGitDir           = "git_dir"
	VerdictName             = "name"
	VerdictNestedRepository = "nested_repository"
	VerdictOtherRepository  = "other_repository" // boundary.Checker refused a terminal
	VerdictNotRegular       = "not_regular"
	VerdictTooLarge         = "too_large"
	VerdictNotText          = "not_text"
	VerdictLink             = "link"
	VerdictHardlink         = "hardlink"
	VerdictNotFound         = "not_found" // answered -32002
	VerdictIO               = "io"
	VerdictChanged          = "changed" // the file changed since its preview was shown
	// never-lists ("Phase 7 terminals")
	VerdictNeverList          = "never_list"
	VerdictAgentflowInSession = "agentflow_in_session"
	VerdictAgentflowHome      = "agentflow_home"
	VerdictPrivilege          = "privilege"
	VerdictEnv                = "env"
	VerdictTestGuard          = "test_guard"
	VerdictProgram            = "program" // the program is not found or not executable
	// requests and limits
	VerdictWrongSession     = "wrong_session"
	VerdictTooManyAsks      = "too_many_asks"
	VerdictRate             = "rate"
	VerdictTooManyTerminals = "too_many_terminals"
	VerdictUnknownTerminal  = "unknown_terminal"
	VerdictBetweenTurns     = "between_turns" // phase 10A: no turn runs (F1)
	VerdictNoReadSeq        = "no_read_seq"   // phase 11 (A.3): a request with no read sequence
	// gate and default
	VerdictGateAuto    = "gate_auto"
	VerdictGateConfirm = "gate_confirm"
	VerdictGateSuggest = "gate_suggest"
	VerdictGateNever   = "gate_never"
	VerdictPlugin      = "plugin"
	VerdictDefault     = "default"
	// person, timeout, cancel
	VerdictAllowed   = "allowed"
	VerdictRejected  = "rejected"
	VerdictExpired   = "expired"
	VerdictCancelled = "cancelled"
)

// Reasons a request asks a person (Request.Reason).
const (
	ReasonControlFile       = "control_file"
	ReasonSecretFile        = "secret_file"
	ReasonTerminal          = "terminal"
	ReasonRepositoryProgram = "repository_program"
	ReasonShell             = "shell" // a shell or wrapper
	ReasonNoLocations       = "no_locations"
	ReasonKind              = "kind"
	ReasonRule              = "rule"
	ReasonGate              = "gate"
	ReasonCeiling           = "ceiling"
	// ReasonPreviewTooLarge: an fs_write whose preview is cut or not text;
	// no one can allow it.
	ReasonPreviewTooLarge = "preview_too_large"
	// ReasonUnicodeName: on macOS and Windows a path below the worktree
	// has a component with a non-ASCII rune, which the file system may
	// fold onto another name; only a person may allow it.
	ReasonUnicodeName = "unicode_name"
	// ReasonEnv: a terminal request carries the agent's own environment
	// entries; no rule allows it, a person sees every name and value.
	ReasonEnv = "env"
)

// Gate actions and their classes ("Per request kind").
const (
	ActionRun        = "ai.run"
	ActionRespond    = "ai.respond" // the audit name of ai respond; not an autonomy action: only the answer rules decide
	ActionCancel     = "ai.cancel"
	ActionFSRead     = "ai.fs.read"
	ActionFSWrite    = "ai.fs.write"
	ActionTerminal   = "ai.terminal"
	ActionFetch      = "ai.fetch"
	ActionPermission = "ai.permission"
)

// KindPrimary is Plan.MCPSkipped for a session in the primary checkout.
const KindPrimary = "primary_checkout"

// CeilingConfirm is Session.Ceiling for a session an agent started: every
// gate action except ai.fs.read is capped at confirm.
const CeilingConfirm = "confirm"

// ---- asks and answers ----

// AskRecord is asks/<ask>.json: a request held for a person. Only the
// session's host writes it. Fingerprint is the SHA-256 of the canonical
// ask; every answer is bound to it and to ExpiresAt.
type AskRecord struct {
	// ID is "ask_" and 16 lowercase hex characters (^ask_[0-9a-f]{16}$).
	ID         string                 `json:"id"`
	Session    ID                     `json:"session"`
	Kind       Kind                   `json:"kind"`
	ToolCallID string                 `json:"tool_call,omitempty"`
	ToolKind   acp.ToolKind           `json:"tool_kind,omitempty"`
	Title      string                 `json:"title,omitempty"`   // the agent's words, whole and marked (VisibleRaw)
	Options    []acp.PermissionOption `json:"options,omitempty"` // each name whole and marked (VisibleRaw)
	// Paths are worktree-relative, or "~/..." outside the worktree.
	Paths []string `json:"paths,omitempty"`
	// ResolvedPaths, set when a link moves any of Paths elsewhere in the
	// worktree, is where each path leads (worktree-relative), in the same
	// order: the place the operation would reach.
	ResolvedPaths []string `json:"resolved_paths,omitempty"`
	Line          string   `json:"line,omitempty"` // POSIX-quoted command line
	Cwd           string   `json:"cwd,omitempty"`  // worktree-relative
	EnvNames      []string `json:"env_names,omitempty"`
	// Env, for a terminal ask, is each of the agent's environment entries
	// with its value, as the process would get it: a value can run code
	// (GIT_EXTERNAL_DIFF, PAGER, GOFLAGS), so the person judges it. Like
	// Diff it lives only in this 0600 file, is covered by the fingerprint
	// and never reaches the transcript, an event, a log or the audit.
	Env []AskEnv `json:"env,omitempty"`
	// Program, for a terminal ask, is the resolved program agentflow would
	// start ("~/..." under the account home).
	Program string `json:"program,omitempty"`
	Size    int64  `json:"size,omitempty"`
	// Diff, for an fs_write ask, is what the write would change: the
	// current content and the exact bytes that will be written, each at
	// most MaxPreview. It is not redacted (the person judges the real
	// content), lives only in this 0600 file, and is removed when the ask is
	// answered, expires or the session ends: never in the transcript, an
	// event, a log or the audit. NewSHA256 is the SHA-256 of the content
	// (covered by the fingerprint); agentflow writes exactly those bytes.
	Diff      *AskDiff `json:"diff,omitempty"`
	NewSHA256 string   `json:"new_sha256,omitempty"`
	Reason    string   `json:"reason"`
	// CanAllow is false for a permission request without an allow_once
	// option: the ask then shows only Reject.
	CanAllow  bool      `json:"can_allow"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	// Fingerprint is the SHA-256 of the canonical ask as 64 lowercase hex
	// characters (^[0-9a-f]{64}$).
	Fingerprint string `json:"fingerprint"`
}

// AskEnv is one environment entry of a terminal ask.
type AskEnv struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// AskDiff is an fs_write ask's preview. Cut is set when either text was
// longer than MaxPreview or is not valid UTF-8: the ask then cannot be
// allowed (CanAllow false, reason preview_too_large).
type AskDiff struct {
	Path    string `json:"path"`
	OldText string `json:"old_text,omitempty"` // empty for a new file
	NewText string `json:"new_text"`
	Cut     bool   `json:"cut,omitempty"`
}

// MaxPreview bounds each text of an AskDiff.
const MaxPreview = 256 << 10

// AnswerRecord is asks/<ask>.answer.json, created with O_EXCL: the first
// answer wins. An allow carries MAC, the hex HMAC-SHA256 of the
// fingerprint under the session's answer.key; without a valid MAC the host
// treats the answer as a reject.
type AnswerRecord struct {
	Ask         string    `json:"ask"`
	Decision    Decision  `json:"decision"` // allow (allow_once) or deny
	By          Requester `json:"by"`
	At          time.Time `json:"at"`
	Fingerprint string    `json:"fingerprint"`
	MAC         string    `json:"mac,omitempty"`
}

// AnswerRequest is one answer to an ask (aisession.Answer applies the rules
// of "who may answer"; the requester comes from the context).
type AnswerRequest struct {
	Session ID
	Ask     string
	// Decision is Allow or Deny.
	Decision Decision
	// Fingerprint, when set, must match the ask's (the console sends the
	// one it showed).
	Fingerprint string
}

// AnswerResult is what Answer reports.
type AnswerResult struct {
	Session  ID       `json:"session"`
	Ask      string   `json:"ask"`
	Decision Decision `json:"decision"`
	State    State    `json:"state"`
}

// Answer refusal codes (Refusal.Code).
const (
	AnswerNeedsPerson = "needs_person" // an agent may only reject
	AnswerSelf        = "self_answer"  // a session never answers its own requests
	AnswerNotFound    = "not_found"    // no such session or waiting ask
	AnswerAnswered    = "answered"     // another answer came first
	AnswerExpired     = "expired"
	AnswerFingerprint = "fingerprint" // the ask changed since it was shown
	AnswerCannotAllow = "cannot_allow"
	AnswerEnded       = "ended"
)

// ---- session store ("Phase 7 session store and retention") ----

// Session is session.json.
type Session struct {
	ID          ID     `json:"id"`
	Harness     string `json:"harness"`
	HarnessName string `json:"harness_name"`
	Identity    string `json:"identity"` // harness.Found.Identity at start
	Repo        string `json:"repo"`     // bus repository ID
	// Common is the repository's common git directory, resolved: every
	// worktree of one repository shares it. Callers see only the sessions
	// of their own repository (WithScope).
	Common       string     `json:"common,omitempty"`
	WorktreeID   string     `json:"worktree_id"`
	Worktree     string     `json:"worktree"` // absolute; shown with "~"
	Branch       string     `json:"branch,omitempty"`
	State        State      `json:"state"`
	Code         string     `json:"code,omitempty"`
	StartedBy    Requester  `json:"started_by"`
	Ceiling      string     `json:"ceiling,omitempty"`       // "confirm" for an agent's session
	Home         string     `json:"home"`                    // real, isolated
	EnvNames     []string   `json:"env_names"`               // names passed to the harness, never values
	MCP          bool       `json:"mcp"`                     // agentflow's MCP server passed
	AgentSession string     `json:"agent_session,omitempty"` // the ACP sessionId, sanitized, 128 bytes
	Mode         string     `json:"mode,omitempty"`
	Host         HostInfo   `json:"host"`
	CreatedAt    time.Time  `json:"created_at"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
	Usage        *Usage     `json:"usage,omitempty"`
	Counters     Counters   `json:"counters"`
	ChangedFiles []string   `json:"changed_files,omitempty"`
	// Kind is empty for an ai run session and KindDraft for a draft;
	// Feature is the draft's feature ID (phase 8).
	Kind    string `json:"kind,omitempty"`
	Feature string `json:"feature,omitempty"`
	// Phase 9: Origin is the home repository's common git directory of a
	// delegated session (its home lists, follows and cancels it), and
	// Delegation and Compare the IDs of its delegation or compare.
	Origin     string `json:"origin,omitempty"`
	Delegation string `json:"delegation,omitempty"` // aid_...
	Compare    string `json:"compare,omitempty"`    // aic_...
	// Elsewhere marks a stub: the account store's record of a session
	// stored in another agentflow home. It holds only the ID, worktree,
	// state, times and heartbeat, never content. It counts toward the caps
	// and is hidden from every reader (List, Get).
	Elsewhere bool `json:"elsewhere,omitempty"`
	// Phase 10A ("Phase 10A follow-up turns"): the prompt turns run so far
	// and the follow-ups queued.
	Turns  int `json:"turns"`
	Queued int `json:"queued"`
	// Phase 10A ("Phase 10A resume"): the session this one continues, and
	// the session/update notifications during the load: counted, not
	// stored.
	Resumes  ID  `json:"resumes,omitempty"`
	Replayed int `json:"replayed,omitempty"`
	// Chat marks a session of the console's Assistant (ADR "Assistant keeps
	// its memory"): the chat's ID, which the daemon derives from the
	// checkout it serves. Only a person at the console starts one, and only
	// such a session takes follow-up turns from the console. ChatClosed is
	// set on the newest one when the person starts a new chat, so the next
	// message does not continue it.
	Chat       string `json:"chat,omitempty"`
	ChatClosed bool   `json:"chat_closed,omitempty"`
}

type HostInfo struct {
	PID        int       `json:"pid"`
	Mode       string    `json:"mode"` // foreground, detached
	StartedAt  time.Time `json:"started_at"`
	Heartbeat  time.Time `json:"heartbeat"`
	HarnessPID int       `json:"harness_pid,omitempty"`
}

// Host modes (HostInfo.Mode).
const (
	HostForeground = "foreground"
	HostDetached   = "detached"
)

type Usage struct {
	Used, Size   uint64
	CostAmount   float64 `json:"cost_amount,omitempty"`
	CostCurrency string  `json:"cost_currency,omitempty"`
}

type Counters struct {
	Updates         int   `json:"updates"`
	ToolCalls       int   `json:"tool_calls"`
	Asks            int   `json:"asks"`
	Allowed         int   `json:"allowed"`
	Denied          int   `json:"denied"`
	Unasked         int   `json:"unasked"`
	Terminals       int   `json:"terminals"`
	BytesRead       int64 `json:"bytes_read"`
	BytesWritten    int64 `json:"bytes_written"`
	TranscriptBytes int64 `json:"transcript_bytes"`
}

// Item is one transcript line.
type Item struct {
	Seq      int64           `json:"seq"`
	Time     time.Time       `json:"time"`
	Kind     string          `json:"kind"`           // prompt, message, thought, tool, plan, usage, mode, ask, answer, terminal, file, unasked, limit, info, unknown
	Text     string          `json:"text,omitempty"` // sanitized, at most 64 KiB
	ToolCall string          `json:"tool_call,omitempty"`
	Data     json.RawMessage `json:"data,omitempty"` // the kind's view, sanitized
	// Phase 11 (A.1, amendment 3): the prompt turn the item belongs to (1
	// for the first, and for what the session records while it sets up;
	// 0, omitted, only in a transcript stored before phase 11) and who
	// asked for that turn
	// (TurnRequester). A dropped queued turn's record carries the dropped
	// turn's own number and requester.
	Turn      int    `json:"turn,omitempty"`
	Requester string `json:"requester,omitempty"`
}

// Item kinds.
const (
	ItemPrompt   = "prompt"
	ItemMessage  = "message"
	ItemThought  = "thought"
	ItemTool     = "tool"
	ItemPlan     = "plan"
	ItemUsage    = "usage"
	ItemMode     = "mode"
	ItemAsk      = "ask"
	ItemAnswer   = "answer"
	ItemTerminal = "terminal"
	ItemFile     = "file"
	ItemUnasked  = "unasked"
	ItemLimit    = "limit"
	ItemInfo     = "info"
	ItemUnknown  = "unknown"
)

// Caps are the store-counted start limits, checked with the new record
// under the store lock.
type Caps struct {
	MaxRunning    int // per user
	PerWorktree   int // 1
	StartsPerHour int
	// DraftsPerWorktree and DraftsPerHour are the draft caps: a draft is
	// counted against these, an ai run session against PerWorktree and
	// StartsPerHour, and both together against MaxRunning (phase 8).
	DraftsPerWorktree int
	DraftsPerHour     int
	// Counted elsewhere (the account store, when AGENTFLOW_HOME is another
	// folder): added to this store's own counts.
	Running, Here, Recent int
}

// Store is the session store under <home>/ai (OpenStore). Every method
// that changes session.json holds the store lock (<home>/ai/sessions.lock)
// and replaces the file atomically. Files are 0600 in 0700 directories.
type Store interface {
	// Dir is the session's directory.
	Dir(id ID) string
	// Create counts the running sessions (not ended, fresh heartbeat), the
	// sessions in s.Worktree and the starts in the last hour, refuses past
	// caps (*Refusal limit_running, limit_worktree, limit_rate), and writes
	// s (state starting), answer.key and the prompt item, all under one
	// lock.
	Create(s Session, prompt string, caps Caps) (Session, error)
	Get(id ID) (Session, error)
	// List returns every session, newest first. Sessions whose host
	// heartbeat is older than 30 s are ended host_lost first.
	List() ([]Session, error)
	// Update applies fn under the lock. A state change must be in
	// Transitions; fn may not change ID.
	Update(id ID, fn func(*Session) error) (Session, error)
	// Append adds items to transcript.jsonl, numbering them, and returns
	// them with their Seq. Past the transcript limit text is dropped.
	Append(id ID, items ...Item) ([]Item, error)
	// Items returns up to max items with Seq > since.
	Items(id ID, since int64, max int) ([]Item, error)
	// Tail returns the newest items, at most max and maxBytes, oldest
	// first, and whether older ones exist.
	Tail(id ID, max, maxBytes int) ([]Item, bool, error)
	PutAsk(a AskRecord) error
	// Asks returns the asks of id that have no answer yet.
	Asks(id ID) ([]AskRecord, error)
	GetAsk(id ID, ask string) (AskRecord, error)
	RemoveAsk(id ID, ask string) error
	// WriteAnswer creates asks/<ask>.answer.json with O_EXCL.
	WriteAnswer(id ID, a AnswerRecord) error
	ReadAnswer(id ID, ask string) (AnswerRecord, bool, error)
	AnswerKey(id ID) ([]byte, error)
	// RequestCancel records a cancel request for the host.
	RequestCancel(id ID, by Requester) error
	CancelRequested(id ID) bool
	// Prune applies the retention rules; running sessions are never deleted.
	Prune(keepDays int, keepTranscripts bool) error
	// CreateGroup is Create for several records under one lock, counting
	// them together against max_running and the hourly starts: all are
	// written, or none is (phase 9 compare).
	CreateGroup(ss []Session, prompt string, caps Caps) ([]Session, error)
}

// ---- host and manager ----

// Host runs one claimed session: it is the acp.ClientHandler the harness
// talks to, and Run drives the lifecycle until the session ends.
type Host interface {
	acp.ClientHandler
	Run(ctx context.Context) (Session, error)
}

// StartRequest asks for a session. Dir is the starting process's own
// working directory (the CLI's, or the MCP server's); the session runs in
// the worktree that contains it. No caller input chooses another.
type StartRequest struct {
	Harness string
	Prompt  string
	Dir     string
	// Detach hosts the session in a detached `ai host` process. A session
	// an agent starts is always detached.
	Detach bool
	// Preview is for Prepare only, as a dry run asks (phase 11 P8.3,
	// owner answer Q8): when the account layer routes the draft's feature
	// to another harness, Prepare returns the plan with that refusal in
	// Plan.WouldRefuse instead of refusing. Start refuses a request with
	// Preview set; nothing is ever started from one.
	Preview bool
	// Draft makes the session a draft (phase 8); nil for ai run.
	Draft *DraftStart
	// Delegate runs the session in a delegation's worktree (phase 9); Dir
	// is then the delegation's worktree. Only internal/delegate sets it.
	Delegate *DelegateStart
	// Compare runs the session as one run of a compare (phase 9); Dir is
	// then this run's worktree. Only internal/aicompare sets it.
	Compare *CompareStart
	// Resume continues an ended ai run session (phase 10A); Dir must be
	// From's worktree. Only internal/app's AIResume sets it.
	Resume *ResumeStart
	// Work makes the first turn routed work (phase 10B, the router's New
	// target): an ai run session with the confirm ceiling, whose first
	// turn's answer becomes turn 1's draft. Only a person starts one, and
	// Prompt is then empty.
	Work *WorkStart
}

// WorkStart is routed edit work for a new session's first turn (ADR
// "Phase 10B amendments from the lanes", row 6). The fields are
// DraftStart's: the prompt (at most MaxDraftPrompt) is written to
// draft-prompt.txt, never to the transcript, and the transcript's prompt
// item is Record.
type WorkStart struct {
	Feature string
	Prompt  string
	Record  string
	Targets []byte
}

// KindDraft is Session.Kind for a draft.
const KindDraft = "draft"

// Phase 9 session kinds (Session.Kind).
const (
	KindDelegate = "delegate" // a delegated session
	KindCompare  = "compare"  // one run of a compare
)

// EnvSessionRepo carries the session's repository: its common git
// directory, resolved. It is boundary.SessionEnv, so the pre-bash hook and
// the git hooks treat that repository as the session's home.
const EnvSessionRepo = boundary.SessionEnv // "AGENTFLOW_SESSION_REPO"

// DelegateStart runs the session in a delegation's worktree. Only
// internal/delegate sets it, from a delegation record it wrote.
type DelegateStart struct {
	ID   string // "aid_" and 16 hex: the delegation
	From string // the starting process's own directory (the home worktree)
}

// CompareStart runs the session in a compare's worktree. Only
// internal/aicompare sets it, from a compare record it wrote.
type CompareStart struct {
	ID   string // "aic_" and 16 hex
	From string
}

// ResumeStart continues an ended ai run session (ADR "Phase 10A resume").
// Only internal/app's AIResume sets it.
//
// agent-session.id (0600, in the session directory) holds the exact ACP
// sessionId, written once when session/new answers. It is written only
// when the ID is at most 1024 bytes of printable ASCII; otherwise the
// session cannot be resumed.
type ResumeStart struct {
	From ID // the session it continues
}

// FollowUp is one queued turn: <session>/queue/<n>.json (0600), created
// with O_EXCL under the store lock (ADR "Phase 10A follow-up turns").
type FollowUp struct {
	Turn      int       `json:"turn"` // 2, 3, ...
	By        Requester `json:"by"`
	Feature   string    `json:"feature,omitempty"` // a routed draft feature; empty for ai send
	Record    string    `json:"record"`            // what the transcript shows: the person's prompt, or the manifest
	Untrusted bool      `json:"untrusted"`         // the prompt carries fenced data (routed work); shown, never used to route or to set the ceiling
	Targets   []byte    `json:"targets,omitempty"` // as DraftStart.Targets, for FinishDraft
	Queued    time.Time `json:"queued"`
}

// The prompt itself is <session>/queue/<n>.prompt (0600), deleted when the
// turn starts; at most MaxPrompt (4 KiB) for ai send, MaxDraftPrompt for
// routed work.

// Follow-up limits (ADR "Phase 10A follow-up turns", "Phase 10A
// configuration keys").
const (
	MaxQueued       = 3
	DefaultMaxTurns = 10
	MinMaxTurns     = 1
	MaxMaxTurns     = 50
	DefaultStay     = 0 // end after the turn, as phase 7
	MaxStay         = time.Hour
)

// DraftStart makes a session a draft (ADR "Phase 8 draft sessions").
type DraftStart struct {
	Feature string
	// Prompt is the full prompt, at most 160 KiB. It is written to
	// draft-prompt.txt, never to the transcript.
	Prompt string
	// Record is the manifest as text: the transcript's prompt item.
	Record string
	// Targets is draft-targets.json: feature, rules, targets and fixed
	// fields, no data. FinishDraft receives it.
	Targets     []byte
	MaxDuration time.Duration
}

// Draft limits (ADR "Phase 8 draft sessions"), in addition to the phase 7
// limits of every session.
const (
	DraftsPerWorktree = 1
	DraftsPerHour     = 30
	MaxDraftPrompt    = 160 << 10
	MaxDraftAnswer    = 256 << 10
	MaxDraftsKept     = 20
	DraftKeep         = 24 * time.Hour
	// DraftWait is how much longer than its max_duration ai draft waits
	// for a draft's result.
	DraftWait = 15 * time.Second
)

// Plan is what a start would do: the confirmation summary. It holds
// variable names, never values.
type Plan struct {
	Harness     string    `json:"harness"`
	HarnessName string    `json:"harness_name"`
	Version     string    `json:"version,omitempty"`
	Command     string    `json:"command"`
	Path        string    `json:"path"` // "~/..."
	Args        []string  `json:"args"`
	Identity    string    `json:"identity"`
	Worktree    string    `json:"worktree"` // "~/..."
	Branch      string    `json:"branch,omitempty"`
	StartedBy   Requester `json:"started_by"`
	Ceiling     string    `json:"ceiling,omitempty"`
	Home        string    `json:"home"` // real, isolated
	EnvNames    []string  `json:"env_names"`
	// CredentialEnv are the definition's credential_env names that are set
	// and pass to the harness (never to its terminals).
	CredentialEnv []string `json:"credential_env,omitempty"`
	MCP           bool     `json:"mcp"`
	MCPSkipped    string   `json:"mcp_skipped,omitempty"` // mcp_skipped, off
	Limits        Limits   `json:"limits"`
	// ControlFiles differ from the merge base with the default branch, or
	// are untracked: the harness loads them at start (a warning).
	ControlFiles []string `json:"control_files,omitempty"`
	Prompt       string   `json:"prompt"` // the first 4 KiB
	Detached     bool     `json:"detached"`
	// Primary is set when the session runs in the repository's primary
	// checkout (the console's Assistant only): on whatever branch is checked
	// out, with the confirm ceiling and no agentflow tools.
	Primary bool `json:"primary,omitempty"`
	// WouldRefuse, on a preview only, is the refusal a real start would
	// get from the account layer (feature_off_account).
	WouldRefuse *Refusal `json:"would_refuse,omitempty"`
	// Resumes, for a resume (phase 10A), is the session it continues.
	Resumes *ResumePlan `json:"resumes,omitempty"`
}

// Limits are one session's effective limits ("Phase 7 limits").
type Limits struct {
	MaxRunning  int           `json:"max_running"`
	MaxDuration time.Duration `json:"max_duration"`
	IdleTimeout time.Duration `json:"idle_timeout"`
	AskTimeout  time.Duration `json:"ask_timeout"`
}

// Fixed limits.
const (
	DefaultMaxRunning   = 2
	MinMaxRunning       = 1
	MaxMaxRunning       = 4
	PerWorktree         = 1
	StartsPerHour       = 10
	DefaultMaxDuration  = 30 * time.Minute
	MinMaxDuration      = time.Minute
	MaxMaxDuration      = 4 * time.Hour
	DefaultIdleTimeout  = 10 * time.Minute
	MinIdleTimeout      = time.Minute
	MaxIdleTimeout      = time.Hour
	DefaultAskTimeout   = 5 * time.Minute
	MinAskTimeout       = 30 * time.Second
	MaxAskTimeout       = 30 * time.Minute
	MaxAsksWaiting      = 4
	MaxAsksPerMinute    = 30
	MaxFileBytes        = 4 << 20
	MaxTerminalsOpen    = 4
	MaxTerminals        = 64
	DefaultTerminalOut  = 256 << 10
	MaxTerminalOut      = 1 << 20
	TranscriptTermOut   = 64 << 10
	MaxTranscript       = 32 << 20
	MaxItemText         = 64 << 10
	MaxPrompt           = 4 << 10
	MaxAgentEnv         = 32
	MaxAgentEnvValue    = 4 << 10
	MaxChangedFiles     = 200
	SetupTimeout        = 30 * time.Second // initialize, session/new, set_mode
	CancelWait          = 10 * time.Second
	StopGrace           = 2 * time.Second
	HeartbeatEvery      = 5 * time.Second
	HeartbeatLost       = 30 * time.Second
	OutputEventInterval = 250 * time.Millisecond // at most 4 a second
	DefaultKeepDays     = 7
	MinKeepDays         = 1
	MaxKeepDays         = 90
	MaxEndedKept        = 50
	MaxStoreBytes       = 200 << 20
)

// HostOptions configure Manager.Host.
type HostOptions struct {
	// Mode is HostForeground (the ai run process) or HostDetached.
	Mode string
	// OnItems receives new transcript items as they are stored (the
	// foreground terminal). It must not block for long.
	OnItems func([]Item)
	// OnAsk is called when an ask is held, for the foreground terminal to
	// prompt; the answer goes through Manager.Answer.
	OnAsk func(AskRecord)
	// OnTurn is called when a prompt turn ends, with the turn's number and
	// its end code (end_turn, cancelled, a limit, ...), after the turn's
	// items were passed to OnItems. It must not block for long.
	OnTurn func(turn int, code string)
	// ClaimToken is the secret Start made for this session: only a host
	// that presents it may claim the record. Start passes it to a detached
	// host on its standard input; a host in the starting process finds it
	// without this field. Empty in any other process, which is refused.
	ClaimToken string
}

// Manager is the Process Manager every surface uses (lane 7.3's app
// methods call it; the console projects the store and answers through the
// ai.respond and ai.cancel commands). The requester comes from ctx
// (WithRequester); without one every rule treats the caller as an agent.
type Manager interface {
	// Prepare runs every ai.run check and returns the confirmation summary.
	// A failed check is a *Refusal.
	Prepare(ctx context.Context, r StartRequest) (Plan, error)
	// Start runs Prepare again, writes the record under the store lock and,
	// when detached, starts the detached host. A foreground caller then
	// calls Host.
	Start(ctx context.Context, r StartRequest) (Session, error)
	// Host claims a starting session and runs it until it ends.
	Host(ctx context.Context, id ID, o HostOptions) (Session, error)
	// List returns the sessions, newest first.
	List(ctx context.Context) ([]Session, error)
	// Get returns one session and its waiting asks.
	Get(ctx context.Context, id ID) (Session, []AskRecord, error)
	// Items returns transcript items after since, and the next since.
	Items(ctx context.Context, id ID, since int64, max int) ([]Item, int64, error)
	// Answer applies the answer rules and writes the answer file.
	Answer(ctx context.Context, r AnswerRequest) (AnswerResult, error)
	// Cancel asks the host to cancel the session.
	Cancel(ctx context.Context, id ID) (Session, error)
	// Prune applies the retention rules.
	Prune(ctx context.Context) error
	// Draft returns a draft session and its draft.json (nil until it is
	// finished), with the scope rule of Get (phase 8).
	Draft(ctx context.Context, id ID) (Session, []byte, error)
	// StartGroup starts every request as a compare run of one compare:
	// all sessions start, or none does (phase 9).
	StartGroup(ctx context.Context, rs []StartRequest) ([]Session, error)
	// FollowUp queues one turn on an active session (phase 10A, ADR
	// "Phase 10A follow-up turns"): the prompt and its record f. It
	// returns the queued record with its turn number.
	FollowUp(ctx context.Context, id ID, prompt string, f FollowUp) (FollowUp, error)
	// TurnDraft returns an ai run session and the draft.json its routed
	// draft turn wrote (nil until it is written), with the scope rule of
	// Draft (phase 10A).
	TurnDraft(ctx context.Context, id ID, turn int) (Session, []byte, error)
}
