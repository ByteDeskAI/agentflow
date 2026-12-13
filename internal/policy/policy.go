// Package policy decides whether an action may run (autonomy levels), issues
// single-use confirmation tokens, keeps the audit log, and enforces the
// "never" list that applies at every autonomy level.
package policy

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/config"
)

// Class is the kind of side effect an action has.
type Class string

const (
	Read   Class = "read"
	Local  Class = "local"
	Remote Class = "remote"
)

// Outcome of a gate check.
type Outcome string

const (
	Proceed           Outcome = "proceed"
	SuggestOnly       Outcome = "suggest"
	NeedsConfirmation Outcome = "needs_confirmation"
	AwaitingApproval  Outcome = "awaiting_approval"
	Prepared          Outcome = "prepared"
)

// TokenTTL is also the lifetime of an existing native provider write lease.
const TokenTTL = config.DefaultApprovalWindow

// Gate applies the effective policy and shares pending approvals within a repository.
type Gate struct {
	Autonomy config.Autonomy
	Client   string
	// PreviewOnly is set by a CLI that displays an informational preview and exits.
	// Such a preview neither dispatches the operation nor acquires the prompt.
	PreviewOnly bool
	// PreviewUnlessAuto prevents unattended clients from claiming a prompt.
	PreviewUnlessAuto bool
	secret            []byte
	owner             string
	auditDir          string
	scope             string
	user              *config.User
	repo              *config.Repo
	initial           config.Autonomy
	now               func() time.Time
	// ceiling caps every level Explain resolves (WithCeiling); "" for none.
	ceiling config.Level
	// aiWindow caps the window of ai.* operations (CapAIWindow); 0 for none.
	aiWindow time.Duration
}

// Configure scopes operations to the repository and enables action-specific policy.
// The caller uses the common Git directory as the identity for linked worktrees.
// Configure is called before the gate begins serving requests.
func (g *Gate) Configure(repository string, user *config.User, repo *config.Repo) {
	if resolved, err := filepath.EvalSymlinks(repository); err == nil {
		repository = resolved
	}
	g.scope, g.user, g.repo = repository, user, repo
}

// WithConfiguration keeps the prompt owner and journal while resolving each
// operation against a new on-disk policy. Existing callers keep their snapshot.
func (g *Gate) WithConfiguration(repository string, user *config.User, repo *config.Repo) *Gate {
	current := *g
	current.Autonomy = config.Effective(user, repo)
	current.initial = current.Autonomy
	current.Configure(repository, user, repo)
	return &current
}

// Decision is the result of a policy check.
type Decision struct {
	Outcome  Outcome                  `json:"status"`
	Token    string                   `json:"confirm_token,omitempty"`
	Reason   string                   `json:"reason,omitempty"`
	Approval *Approval                `json:"approval,omitempty"`
	Policy   *config.AutonomyDecision `json:"policy,omitempty"`
}

// Explain returns the strictest rule among the effects of the operation.
func (g *Gate) Explain(class Class, action string, related []string, force bool) config.AutonomyDecision {
	u := config.User{Autonomy: g.Autonomy}
	if g.user != nil {
		u = *g.user
		// Honor callers that override the class level after constructing a gate.
		if g.initial.Local != g.Autonomy.Local {
			u.Autonomy.Local = g.Autonomy.Local
		}
		if g.initial.Remote != g.Autonomy.Remote {
			u.Autonomy.Remote = g.Autonomy.Remote
		}
	}
	rules := config.ResolveOperationAutonomy(&u, g.repo, string(class), action, related, force)
	result := rules[0]
	for _, candidate := range rules[1:] {
		if candidate.Level != result.Level && config.Min(candidate.Level, result.Level) == candidate.Level {
			result = candidate
		}
	}
	return g.capAIWindow(g.clamp(result), action, related)
}

func (g *Gate) Check(class Class, action string, payload any, token string, force bool) (Decision, error) {
	return g.CheckActions(class, action, nil, payload, token, force, false)
}

func (g *Gate) CheckActions(class Class, action string, related []string, payload any, token string, force, prepareOnly bool) (Decision, error) {
	return g.CheckActionsUntil(class, action, related, payload, token, force, prepareOnly, time.Time{})
}

// CheckActionsUntil also enforces the expiry of an already-bound provider session.
func (g *Gate) CheckActionsUntil(class Class, action string, related []string, payload any, token string, force, prepareOnly bool, deadline time.Time) (Decision, error) {
	rule := g.Explain(class, action, related, force)
	d := Decision{Policy: &rule, Outcome: Proceed}
	if !deadline.IsZero() && !g.now().Before(deadline) {
		return Decision{}, ErrExpired
	}
	if class == Read {
		return d, nil
	}
	if IsSessionClient(g.Client) {
		return Decision{}, ErrSessionReadOnly
	}
	if rule.Level == config.Suggest {
		d.Outcome, d.Reason = SuggestOnly, fmt.Sprintf("%s sets %s to suggest. Run it yourself", rule.Source, rule.Action)
		return d, nil
	}
	if g.PreviewOnly || (g.PreviewUnlessAuto && token == "" && rule.Level != config.Auto) {
		d.Outcome, d.Reason = Prepared, "informational preview only"
		return d, nil
	}
	directAuto := rule.Level == config.Auto && token == "" && !prepareOnly
	if directAuto && rule.Source != config.PRPublicationPolicySource {
		return d, nil
	}
	digest, err := g.fingerprint(class, action, related, payload)
	if err != nil {
		return Decision{}, err
	}
	err = g.locked(func() error {
		if token != "" {
			if prepareOnly {
				return fmt.Errorf("preparing an operation cannot redeem an approval")
			}
			return g.consume(&d, token, digest)
		}
		if err := g.prepare(&d, class, action, related, digest, force, deadline); err != nil || !directAuto {
			return err
		}
		// A direct automatic PR can race another agent's preview. Redeem the
		// same snapshot under this lock so an older receipt cannot replay it.
		id := d.Approval.OperationID
		d = Decision{Policy: &rule, Outcome: Proceed}
		return g.consume(&d, g.token(id), digest)
	})
	return d, err
}

// Audit appends one JSON line to ~/.agentflow/audit.log.
func (g *Gate) Audit(class Class, action string, payload any, result string) {
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	entry := map[string]any{
		"time": time.Now().UTC().Format(time.RFC3339), "client": g.Client, "class": class,
		"action": action, "payload_sha256": fmt.Sprintf("%x", sum[:8]), "result": result,
	}
	g.appendAudit(entry)
}

// appendAudit writes one JSON line to audit.log, rotating it at
// AuditLogLimit (appendAuditLine). Audit lines are best effort: a write
// error never changes the operation's result.
func (g *Gate) appendAudit(entry map[string]any) {
	line, _ := json.Marshal(entry)
	appendAuditLine(g.auditDir, append(line, '\n'))
}

// ---- never list ----

var (
	forcePushRe  = regexp.MustCompile(`\bgit\s+push\b[^|;&]*(\s--force\b|\s-f\b|\s--force-with-lease\b|\s\+\S+)`)
	deleteRefRe  = regexp.MustCompile(`\bgit\s+push\b[^|;&]*(\s--delete\b|\s-d\b|\s:\S+)`)
	ghMergeRe    = regexp.MustCompile(`\bgh\s+pr\s+merge\b`)
	pushTargetRe = regexp.MustCompile(`\bgit\s+push\s+(?:-\S+\s+)*\S+\s+(?:\S+:)?(\S+)`)
)

// Forbidden returns a reason if a shell command is on the never list.
func Forbidden(cmd string, protected []string, currentBranch string) string {
	return ForbiddenWith(cmd, protected, currentBranch, NeverOptions{})
}

// NeverOptions relax the never-list for configured roles.
type NeverOptions struct {
	// CoordinatorMerge (policy.coordinator_merge) allows `gh pr merge` when
	// MergeBase reports a base other than main or master.
	CoordinatorMerge bool
	// MergeBase returns the base branch of the PR a `gh pr merge` command names.
	MergeBase func(cmd string) (string, error)
}

// ReleaseBranches are the bases a coordinator may never merge into.
var ReleaseBranches = []string{"main", "master"}

// ForbiddenWith is Forbidden with the configured relaxations.
func ForbiddenWith(cmd string, protected []string, currentBranch string, opt NeverOptions) string {
	read := boundary.Read(cmd)
	if reason := forbiddenAlways(read); reason != "" {
		return reason
	}
	switch {
	case forcePushRe.MatchString(cmd):
		return "force-push is never allowed through agentflow-managed agents"
	case deleteRefRe.MatchString(cmd):
		return "deleting remote branches is never allowed through agentflow-managed agents"
	case ghMergeRe.MatchString(cmd) || boundary.MergesIn(read.List):
		if reason := coordinatorMerge(cmd, opt); reason != "" {
			return reason
		}
		return ""
	}
	target := ""
	if m := pushTargetRe.FindStringSubmatch(cmd); m != nil {
		target = m[1]
	} else if regexp.MustCompile(`\bgit\s+push\b`).MatchString(cmd) {
		target = currentBranch
	}
	if target != "" && IsProtected(target, protected) {
		return fmt.Sprintf("pushing to protected branch %q is never allowed; push a feature branch and open a PR", target)
	}
	return ""
}

// ForbiddenAlways returns a reason for the never-list entries that hold in
// every mode and repository, including pre-bash --convention-only. Allowing
// what an AI session asks for is a person's decision, whatever a repository's
// mode says, and so are the other entries here. Adding, removing and
// approving plugins is not on the list: an agent session may run those
// (owner decision, 2026-12-03), and each still confirms with its summary.
//
// The line is read once (boundary.Read). A line agentflow cannot read in
// full, such as one longer than boundary.MaxLine, is refused.
func ForbiddenAlways(cmd string) string {
	return forbiddenAlways(boundary.Read(cmd))
}

func forbiddenAlways(read boundary.Commands) string {
	if read.Unparsed != "" {
		return fmt.Sprintf("agentflow cannot check this command line (%s), so it is refused; run a shorter, flatter command, or a script file", read.Unparsed)
	}
	inv := invocations(read.List)
	if allowsSessionAsk(inv) {
		return "allowing what an AI session asks for is a human decision; ask the user to answer in the console's AI panel, or to run agentflow ai respond --allow in their own terminal"
	}
	if signInCommand(inv) {
		return "the console's sign-in link is for the user only; use agentflow_ui_open to open the console in their browser, or ask them to run agentflow ui in their own terminal"
	}
	if hostsSession(inv) {
		return "agentflow ai host is started by agentflow itself for a detached session; follow a session with agentflow ai status instead"
	}
	if installsHarness(inv) {
		return "installing a harness or signing in to one is the user's decision; ask the user to press Install or Sign in on the console's Harnesses page, or to run agentflow ai harnesses fix in their own terminal"
	}
	if personOnlyAI(inv) {
		return "removing a delegation's or compare's worktrees and running a compare's tests are the user's decisions; ask the user to run agentflow ai discard or agentflow ai compare test in their own terminal"
	}
	return ""
}

// signInCommand reports whether cmd runs agentflow ui --no-open (which
// prints the one-time sign-in link) or the console's startup plumbing
// ui --serve-child. Found by program name (invocations): a cheap layer that
// indirection gets around.
func signInCommand(inv [][]string) bool {
	for _, args := range inv {
		if len(args) < 1 || args[0] != "ui" {
			continue
		}
		for _, a := range args[1:] {
			if a == "--" {
				break
			}
			name, value, hasValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"), "=")
			if !strings.HasPrefix(a, "-") {
				continue
			}
			if on, err := strconv.ParseBool(value); (name == "no-open" || name == "serve-child") && (!hasValue || err != nil || on) {
				return true
			}
		}
	}
	return false
}

// hostsSession reports whether cmd runs agentflow ai host.
func hostsSession(inv [][]string) bool {
	for _, args := range inv {
		if len(args) > 1 && args[0] == "ai" && args[1] == "host" {
			return true
		}
	}
	return false
}

// installsHarness reports agentflow ai harnesses fix: only a person runs
// it, in every mode.
func installsHarness(inv [][]string) bool {
	for _, args := range inv {
		if len(args) > 2 && args[0] == "ai" && args[1] == "harnesses" && args[2] == "fix" {
			return true
		}
	}
	return false
}

// personOnlyAI reports agentflow ai discard and agentflow ai compare test
// (phase 9): only a person runs them, in every mode.
func personOnlyAI(inv [][]string) bool {
	for _, args := range inv {
		if len(args) > 1 && args[0] == "ai" && args[1] == "discard" {
			return true
		}
		if len(args) > 2 && args[0] == "ai" && args[1] == "compare" && args[2] == "test" {
			return true
		}
	}
	return false
}

// allowsSessionAsk reports whether cmd runs agentflow ai respond with
// --allow (also --allow=true). --reject stays open to agents. It finds the
// program by name, by the path of a launcher or of a cached build, or through
// go run, also inside a shell, script or another wrapper
// (boundary.SimpleCommands). It does not see every form: not a command built
// while it runs, piped into a shell or written to a file first, nor one
// behind a prefix option that boundary does not know takes a value. This
// stops ordinary agent use, not a deliberate way around.
func allowsSessionAsk(inv [][]string) bool {
	for _, args := range inv {
		if len(args) < 2 || args[0] != "ai" || args[1] != "respond" {
			continue
		}
		for _, a := range args[2:] {
			if a == "--" {
				break
			}
			if !strings.HasPrefix(a, "-") {
				continue
			}
			name, value, hasValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"), "=")
			if on, err := strconv.ParseBool(value); name == "allow" && (!hasValue || err != nil || on) {
				return true
			}
		}
	}
	return false
}

// invocations returns the arguments of every agentflow invocation among the
// simple commands of a line (boundary.Read), after the program and an
// optional --native-client NAME. It finds the program by name, by the path
// of a launcher or of a cached build, or through go run, also inside a
// shell, script or another wrapper.
func invocations(list [][]string) [][]string {
	var out [][]string
	for _, words := range list {
		if args, ok := boundary.AgentflowArgs(words); ok {
			out = append(out, args)
		}
	}
	return out
}

// IsProtected reports whether branch matches any protected pattern.
func IsProtected(branch string, patterns []string) bool {
	branch = strings.TrimPrefix(branch, "refs/heads/")
	for _, p := range patterns {
		if ok, _ := path.Match(p, branch); ok {
			return true
		}
	}
	return false
}

func coordinatorMerge(cmd string, opt NeverOptions) string {
	const human = "merging PRs is a human decision; ask the user to merge"
	if !opt.CoordinatorMerge || opt.MergeBase == nil {
		return human + " (a repository lets a coordinator agent merge PRs into branches other than main and master with policy.coordinator_merge: true in its .agentflow/config.yml)"
	}
	// An unquoted newline runs a second command just like ";" does (boundary.Words
	// refuses it), and <(...) runs one inside. A quoted one is part of a word.
	if _, single := boundary.Words(cmd); !single || strings.ContainsAny(cmd, ";&|`$\r") {
		return human + " (policy.coordinator_merge allows only a single gh pr merge command)"
	}
	base, err := opt.MergeBase(cmd)
	if err != nil || base == "" {
		return human + " (policy.coordinator_merge could not determine the PR base)"
	}
	if slices.Contains(ReleaseBranches, base) {
		return fmt.Sprintf("merging into %s is a release decision; ask the user (agentflow promote opens that PR)", base)
	}
	return ""
}
