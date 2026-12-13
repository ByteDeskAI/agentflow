package delegate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// Delegation over ACP (ADR "Phase 9 delegate over ACP"). With
// Request.Harness set, app.Delegate calls BuildSession instead of Build: it
// plans a new delegate/<id> worktree of a target the person listed in
// worktree.checkouts, created through gitx.PlanSafeAdd, and a phase 7
// session there with the confirm ceiling. The plan is Plan.ACP, with
// status StatusSession, then StatusSessionStarted.
//
// Every git command on the target runs through gitx's safe commands, with
// the SafeEnv the caller put in ctx (gitx.WithSafeEnv). Nothing in the
// target is written before ApplySession, and then only the new worktree,
// its admin folder and its branch.

// Statuses of an ACP delegation (Plan.Status).
const (
	// StatusSession plans an ACP session in a new worktree of the target.
	StatusSession = "session"
	// StatusSessionStarted reports a delegation whose session started.
	StatusSessionStarted = "session_started"
)

// DelegationIDPrefix starts every delegation ID: "aid_" and 16 hex.
const DelegationIDPrefix = "aid_"

// CodeUsage refuses --agent or --start with --harness. The other refusal
// codes of an ACP delegation are aisession's (nested, target_not_listed
// and the rest) and gitx's (git_include and the rest).
const CodeUsage = "usage"

// KeepText is SessionPlan.Keep, before the ID.
const KeepText = "agentflow keeps the worktree and its branch until you run agentflow ai discard "

// SessionPlan is the confirmation summary of an ACP delegation. It hashes
// the same on the preview and on the confirmed call: no time, no random part.
type SessionPlan struct {
	Delegation   string         `json:"delegation"` // "aid_" + the first 16 hex of SHA-256(home common, target common, start, harness, message)
	Target       string         `json:"target"`     // the worktree.checkouts name
	Checkout     string         `json:"checkout"`   // "~/..."
	StartRef     string         `json:"start_ref"`  // origin/<default>, else <default>; never fetched
	Start        string         `json:"start"`      // its full SHA
	StartDate    time.Time      `json:"start_date"` // its committer date, so a stale base shows
	Worktree     string         `json:"worktree"`   // <personal worktree root>/<target>/delegate/<id>, "~/..."
	Branch       string         `json:"branch"`     // delegate/<id>
	Git          gitx.SafePlan  `json:"git"`
	AI           aisession.Plan `json:"ai"`            // harness, env names, ceiling (always confirm), limits, MCP, prompt
	ControlFiles []string       `json:"control_files"` // every control file at Start: the harness loads them
	Keep         string         `json:"keep"`          // fixed text: kept until agentflow ai discard <id>
}

// Starter starts the delegated session. app.Delegate passes in the
// aisession.Manager's Start, so this package never imports the layers above.
type Starter func(ctx context.Context, r aisession.StartRequest) (aisession.Session, error)

// SessionDeps is what BuildSession and ApplySession need from app.Delegate.
type SessionDeps struct {
	// Home is the agentflow home the session runs under.
	Home string
	// User is the person's layer; Account is the OS account's own layer
	// when AGENTFLOW_HOME names another home, else nil (R2, R9).
	User, Account *config.User
	// Prepare runs the phase 7 session checks against the target worktree
	// as it will be (aisession.Manager.Prepare).
	Prepare func(ctx context.Context, r aisession.StartRequest) (aisession.Plan, error)
	// Start starts the session, always detached.
	Start Starter
	// AccountHome is the OS account's home folder (~), for the default
	// worktree root, "~/..." paths and the unsafe-root check.
	AccountHome string
	// Notify publishes ai.delegate.changed to the home repository; nil
	// publishes nothing.
	Notify func(ctx context.Context, rec aisession.DelegationRecord)
}

// sessionState is what ApplySession needs that the JSON plan does not
// carry.
type sessionState struct {
	add gitx.SafeAdd
	rec aisession.DelegationRecord
	req aisession.StartRequest
}

func refusal(code, msg, fix string) error {
	return &aisession.Refusal{Code: code, Message: msg, Fix: fix}
}

func tildeOf(p, home string) string {
	if home == "" {
		return p
	}
	for _, h := range []string{home, resolved(home)} {
		if rel, err := filepath.Rel(h, p); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return "~/" + filepath.ToSlash(rel)
		}
	}
	return p
}

func resolved(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// resolvedRoot resolves the nearest existing parent of p and joins the rest.
func resolvedRoot(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for {
		if _, err := os.Lstat(p); err == nil {
			return filepath.Join(resolved(p), rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

// listedCheckout is name's path in u's worktree.checkouts, expanded and
// resolved; "" when not listed. No ~/GitHub/<name> fallback.
func listedCheckout(u *config.User, name, home string) string {
	if u == nil || u.Worktree.Checkouts == nil {
		return ""
	}
	p, ok := u.Worktree.Checkouts[name]
	if !ok || strings.TrimSpace(p) == "" {
		return ""
	}
	p = expandHome(p, home)
	if !filepath.IsAbs(p) {
		return ""
	}
	return resolved(p)
}

// personalRoot is u's worktree.root, else ~/.worktrees, resolved (R6).
func personalRoot(u *config.User, home string) string {
	root := ""
	if u != nil {
		root = u.Worktree.Root
	}
	if root == "" {
		root = filepath.Join(home, ".worktrees")
	}
	root = expandHome(root, home)
	if !filepath.IsAbs(root) {
		return ""
	}
	return resolvedRoot(root)
}

func within(p, dir string) bool {
	if dir == "" {
		return false
	}
	rel, err := filepath.Rel(resolvedRoot(dir), p)
	return err == nil && (rel == "." || !strings.HasPrefix(rel, ".."))
}

// unsafeRoot reports a folder inside an agentflow home or a repository.
func unsafeRoot(p, home, acctHome string) bool {
	return within(p, home) || within(p, filepath.Join(acctHome, ".agentflow")) ||
		within(p, filepath.Join(acctHome, ".agentflow-ui")) || insideRepository(p)
}

// DelegationPlace is where a delegation of target with id must be, from
// the person's settings alone: its worktree under the person's worktree
// root, its delegate/<id> branch and the checkout the person lists for
// target. ai discard checks a record against it before trusting it
// (review 6). worktree or checkout is "" when the settings name none.
func DelegationPlace(u *config.User, acctHome, target, id string) (worktree, branch, checkout string) {
	root := personalRoot(u, acctHome)
	if root != "" && SafeName(target) == target {
		worktree = filepath.Join(root, target, "delegate", id)
	}
	return worktree, "delegate/" + id, listedCheckout(u, target, acctHome)
}

// slugOf is the lower-case owner/name of a git remote URL, or "".
func slugOf(url string) string {
	u := strings.TrimSuffix(strings.TrimSpace(url), "/")
	u = strings.TrimSuffix(u, ".git")
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
		if j := strings.Index(u, "/"); j >= 0 {
			u = u[j+1:]
		}
	} else if i := strings.Index(u, ":"); i >= 0 {
		u = u[i+1:]
	}
	parts := strings.Split(u, "/")
	if len(parts) < 2 {
		return ""
	}
	return strings.ToLower(parts[len(parts)-2] + "/" + parts[len(parts)-1])
}

// startRef finds origin/<default>, else <default>, as a full SHA. Nothing
// is fetched.
func startRef(ctx context.Context, checkout string) (ref, sha string, ok bool) {
	var names []string
	if head, err := gitx.SafeGit(ctx, checkout, "rev-parse", "--abbrev-ref", "refs/remotes/origin/HEAD"); err == nil {
		if n, found := strings.CutPrefix(strings.TrimSpace(head), "origin/"); found && n != "" && n != "HEAD" {
			names = append(names, n)
		}
	}
	names = append(names, "main", "master")
	for _, n := range names {
		for _, r := range []string{"refs/remotes/origin/" + n, "refs/heads/" + n} {
			out, err := gitx.SafeGit(ctx, checkout, "rev-parse", "--verify", "--quiet", r+"^{commit}")
			if err == nil && strings.TrimSpace(out) != "" {
				label := n
				if strings.HasPrefix(r, "refs/remotes/") {
					label = "origin/" + n
				}
				return label, strings.TrimSpace(out), true
			}
		}
	}
	return "", "", false
}

// DelegationID is "aid_" and the first 16 hex of SHA-256 over the home and
// target common directories, the start, the harness and the message.
func DelegationID(homeCommon, targetCommon, start, harness, message string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{homeCommon, targetCommon, start, harness, message}, "\x00")))
	return DelegationIDPrefix + hex.EncodeToString(sum[:])[:16]
}

// inSession reports whether ctx's requester or the environment is a session.
func inSession(ctx context.Context) bool {
	r, ok := aisession.RequesterFrom(ctx)
	return ok && r.Kind == aisession.RequesterSession || os.Getenv(aisession.EnvSession) != ""
}

// BuildSession plans an ACP delegation from home, whose worktree from is
// the starting process's own directory, to the target req.Repo names in the
// person's worktree.checkouts. It runs the checks of "Phase 9 delegate over
// ACP" in order and writes nothing.
func BuildSession(ctx context.Context, home boundary.Repo, from string, req Request, d SessionDeps) (*Plan, error) {
	// 1. nested
	if inSession(ctx) {
		return nil, refusal(aisession.RefuseNested, "An AI session cannot delegate.", "Ask the person to run agentflow delegate in their own terminal.")
	}
	// 2. usage
	if req.Agent != "" || req.Start {
		return nil, refusal(CodeUsage, "--agent and --start choose a tmux session; they do not go with --harness.", "Drop --agent and --start, or drop --harness.")
	}
	if strings.TrimSpace(req.Task) == "" {
		return nil, refusal(CodeUsage, "delegate needs a task: say what the other session should do.", "")
	}
	name := RepoName(req.Repo)
	acctHome := d.AccountHome
	// 3, 4. listed in the person's layer, and the same in the account's (R2)
	checkout := listedCheckout(d.User, name, acctHome)
	if checkout == "" {
		return nil, refusal(aisession.RefuseTargetNotListed, "You did not list "+SafeName(name)+" in worktree.checkouts, so agentflow does not delegate there.",
			"Add it in Settings (worktree.checkouts), then try again.")
	}
	if d.Account != nil && listedCheckout(d.Account, name, acctHome) != checkout {
		return nil, refusal(aisession.RefuseTargetNotListedAccount, "Your own agentflow home does not list the same checkout of "+SafeName(name)+".",
			"Add worktree.checkouts."+SafeName(name)+" with the same path in your own agentflow home.")
	}
	// 5. owner
	if strings.Contains(strings.Trim(req.Repo, "/"), "/") {
		url, _, err := gitx.SafeConfig(ctx, checkout, "remote.origin.url")
		if err != nil {
			return nil, err
		}
		if slugOf(url) != strings.ToLower(strings.TrimSuffix(strings.Trim(req.Repo, "/"), ".git")) {
			return nil, refusal(aisession.RefuseTargetOwner, "The listed checkout's origin is another repository than "+SafeName(req.Repo)+".", "")
		}
	}
	// 6. primary checkout
	notPrimary := refusal(aisession.RefuseTargetNotPrimary, "The listed path of "+SafeName(name)+" is not a primary checkout.",
		"List the repository's primary checkout in worktree.checkouts.")
	if fi, err := os.Lstat(filepath.Join(checkout, ".git")); err != nil || !fi.IsDir() {
		return nil, notPrimary
	}
	targetCommon, err := gitx.SafeIsPrimary(ctx, checkout)
	if err != nil {
		var sr *gitx.SafeRefusal
		if errors.As(err, &sr) && sr.Code == gitx.CodeGitConfig && len(sr.Keys) == 0 {
			return nil, notPrimary
		}
		return nil, err
	}
	// 7. home
	if resolved(targetCommon) == resolved(home.CommonDir) {
		return nil, refusal(aisession.RefuseTargetIsHome, SafeName(name)+" is this repository; do the work here.", "")
	}
	// The start is needed to read the target's settings there (8); its
	// absence is refused as no_base (9).
	ref, sha, ok := startRef(ctx, checkout)
	// 8. sessions off in the home or in the target at the start (R3)
	if repo, _, err := config.LoadRepoCore(home.Dir); err == nil && repo != nil && repo.AI.Sessions.Disabled {
		return nil, refusal(aisession.RefuseRepoDisabled, "This repository turned sessions off (ai.sessions.disabled).", "")
	}
	if ok {
		if raw, err := gitx.SafeGit(ctx, checkout, "cat-file", "blob", sha+":.agentflow/config.yml"); err == nil {
			repo, _, perr := config.ParseRepoCore([]byte(raw))
			if perr != nil || (repo != nil && repo.AI.Sessions.Disabled) {
				return nil, refusal(aisession.RefuseRepoDisabled, SafeName(name)+" turned sessions off (ai.sessions.disabled), or its settings do not load.", "")
			}
		}
	}
	// 9. no base
	if !ok {
		return nil, refusal(aisession.RefuseNoBase, "Neither origin/<default> nor <default> exists in "+SafeName(name)+".", "")
	}
	message := Message(home, req.Task)
	if len(message) > aisession.MaxPrompt {
		return nil, refusal(CodeUsage, "The task is longer than the 4 KiB a session's prompt may be.", "Shorten the task.")
	}
	id := DelegationID(resolved(home.CommonDir), resolved(targetCommon), sha, req.Harness, message)
	// 10. exists (R7); the worktree root (R6, R9)
	if _, err := aisession.ReadDelegation(d.Home, id); !errors.Is(err, aisession.ErrNoDelegation) {
		return nil, refusal(aisession.RefuseDelegationExists, "This delegation already exists ("+id+").",
			"Follow it with agentflow ai status, or run agentflow ai discard "+id+" first.")
	}
	root := personalRoot(d.User, acctHome)
	if d.Account != nil && personalRoot(d.Account, acctHome) != root {
		return nil, refusal(aisession.RefuseWorktreeRootAccount, "Your own agentflow home places worktrees elsewhere, so agentflow does not create one here.",
			"Set the same worktree.root in your own agentflow home.")
	}
	path := filepath.Join(root, SafeName(name), "delegate", id)
	// The root, and the nearest existing parent of the worktree itself
	// with its links resolved: a link inside the root must not send the
	// worktree into an agentflow home or a repository (review 5).
	if real := resolvedRoot(path); root == "" || unsafeRoot(root, d.Home, acctHome) || !within(real, root) || unsafeRoot(real, d.Home, acctHome) {
		return nil, refusal(aisession.RefuseWorktreeRootUnsafe, "The worktree root, or where a link inside it leads, is inside a repository or an agentflow home.",
			"Set worktree.root to a folder of its own, such as ~/.worktrees, with no links inside it.")
	}
	branch := "delegate/" + id
	// 11. the safe add's refusals
	add := gitx.SafeAdd{Checkout: checkout, Path: path, Branch: branch, Start: sha}
	gp, err := gitx.PlanSafeAdd(ctx, add)
	if err != nil {
		return nil, err
	}
	// 12. the phase 7 checks, against the worktree as it will be
	if d.Prepare == nil {
		return nil, errors.New("delegate: no session manager")
	}
	sreq := aisession.StartRequest{Harness: req.Harness, Prompt: message, Dir: path, Detach: true,
		Delegate: &aisession.DelegateStart{ID: id, From: from}}
	ai, err := d.Prepare(ctx, sreq)
	if err != nil {
		return nil, err
	}
	ai.Ceiling = aisession.CeilingConfirm
	ai.Worktree, ai.Branch = tildeOf(path, acctHome), branch
	dateOut, _ := gitx.SafeGit(ctx, checkout, "log", "-1", "--format=%cI", sha)
	date, _ := time.Parse(time.RFC3339, strings.TrimSpace(dateOut))
	controls := []string{}
	if files, err := gitx.SafeGit(ctx, checkout, "ls-tree", "-r", "-z", "--name-only", sha); err == nil {
		for _, f := range strings.Split(files, "\x00") {
			if f != "" && aisession.IsControlFile(f) {
				controls = append(controls, aisession.SanitizeLine(f, 512))
			}
		}
	}
	sp := &SessionPlan{
		Delegation: id, Target: SafeName(name), Checkout: tildeOf(checkout, acctHome), StartRef: ref, Start: sha,
		StartDate: date.UTC(), Worktree: tildeOf(path, acctHome), Branch: branch, Git: gp, AI: ai,
		ControlFiles: controls, Keep: KeepText + id,
	}
	p := &Plan{Status: StatusSession, Repo: SafeName(name), Checkout: tildeOf(checkout, acctHome), From: home.Label(), Message: message,
		DryRun: req.DryRun, ACP: sp,
		Next: "Once it starts, agentflow ai status follows the session from here and agentflow ai cancel stops it."}
	p.session = &sessionState{add: add, req: sreq, rec: aisession.DelegationRecord{
		ID: id, Origin: resolved(home.CommonDir), From: from, Target: SafeName(name), Checkout: checkout,
		Common: resolved(targetCommon), Worktree: path, Branch: branch, StartRef: ref, Start: sha, StartDate: date.UTC(),
		Harness: ai.Harness, HarnessName: ai.HarnessName, StartedBy: ai.StartedBy,
	}}
	return p, nil
}

// insideRepository: p or its nearest existing parent is inside a git
// working tree or git directory.
func insideRepository(p string) bool {
	d := resolvedRoot(p)
	for {
		if filepath.Base(d) == ".git" {
			return true
		}
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(d)
		if parent == d {
			return false
		}
		d = parent
	}
}

// SafeName keeps a repository name to the characters a path and a branch
// may hold.
func SafeName(s string) string {
	return unsafeSession.ReplaceAllString(aisession.SanitizeLine(s, 100), "-")
}

// ApplySession writes the delegation record, creates the worktree with
// gitx.ApplySafeAdd and starts the session with d.Start. p must come from
// BuildSession in this process (app.Delegate plans again on the confirmed
// call, and the gate refuses a changed plan). A failure after the record
// is written sets it failed with its code and keeps what was created.
func ApplySession(ctx context.Context, p *Plan, d SessionDeps) (*Plan, error) {
	if p == nil || p.ACP == nil || p.session == nil {
		return p, errors.New("delegate: ApplySession needs a plan from BuildSession")
	}
	st := p.session
	if err := aisession.CreateDelegation(d.Home, st.rec); err != nil {
		return p, err
	}
	notify := func(rec aisession.DelegationRecord) {
		if d.Notify != nil {
			d.Notify(ctx, rec)
		}
	}
	fail := func(err error) (*Plan, error) {
		code := aisession.CodeLaunch
		var sr *gitx.SafeRefusal
		var ar *aisession.Refusal
		switch {
		case errors.As(err, &sr):
			code = sr.Code
		case errors.As(err, &ar):
			code = ar.Code
		}
		rec, _ := aisession.UpdateDelegation(d.Home, st.rec.ID, func(r *aisession.DelegationRecord) error {
			r.State, r.Code = aisession.DelegationFailed, code
			return nil
		})
		notify(rec)
		return p, err
	}
	if rec, err := aisession.ReadDelegation(d.Home, st.rec.ID); err == nil {
		notify(rec)
	}
	if err := gitx.ApplySafeAdd(ctx, st.add, p.ACP.Git); err != nil {
		return fail(err)
	}
	if d.Start == nil {
		return fail(errors.New("delegate: no session manager"))
	}
	s, err := d.Start(ctx, st.req)
	if err != nil {
		return fail(err)
	}
	rec, err := aisession.UpdateDelegation(d.Home, st.rec.ID, func(r *aisession.DelegationRecord) error {
		r.State, r.Session = aisession.DelegationStarted, s.ID
		return nil
	})
	if err != nil {
		return p, err
	}
	notify(rec)
	p.Status = StatusSessionStarted
	p.Session = string(s.ID)
	p.Next = "agentflow ai status " + string(s.ID) + " --follow follows the session; agentflow ai cancel " + string(s.ID) + " stops it."
	return p, nil
}
