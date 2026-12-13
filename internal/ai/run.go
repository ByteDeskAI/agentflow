package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
)

// The Template Method of one draft ("Phase 8 feature framework"): Prepare
// gathers, filters and builds (steps 1 and 2) and returns the manifest the
// confirmation shows; Start runs the draft session (step 3); Finish, in the
// session host, parses the answer and makes the candidates (steps 4 and
// 5). A feature never calls aisession, the gate or a write.

// NeverSent is the manifest's fixed never_sent list.
var NeverSent = []string{
	"environment values",
	"credentials and tokens agentflow holds",
	"the agentflow home, the console registry and the session store",
	".git contents other than what the diff shows",
	"remote URLs",
	"whole files (only diff hunks)",
	"files outside the worktree",
	"other worktrees and repositories",
	"approval tokens and IDs",
	"your configuration",
	"author e-mail addresses",
}

// Prepared is one prepared draft: the manifest, and what Start sends.
type Prepared struct {
	Manifest Manifest
	feature  FeatureID
	harness  string
	prompt   string
	targets  []byte
	limit    time.Duration
	// Phase 10A work packages (package.go): what passed Filter and the
	// secret refusal, with its text.
	parts   []Part
	exact   []Target
	task    string
	example string
	fixed   json.RawMessage
}

// Prompt is the exact prompt. Only the command line shows it, to a person
// at a terminal (--show-prompt); no tool returns it.
func (p Prepared) Prompt() string { return p.prompt }

// Targets is the draft-targets.json content (no data).
func (p Prepared) Targets() []byte { return p.targets }

// manager is the session Manager for o: the app's (tests set a fake) or
// the production one.
func manager(o aisession.Options) aisession.Manager {
	if app.NewAIManager != nil {
		return app.NewAIManager(o)
	}
	return aisession.NewManager(o)
}

// ValidateRequest checks that r names a feature and holds only the inputs
// of that feature, within the limits (usage). It runs before anything is
// read.
func ValidateRequest(r Request) error {
	if !Known(r.Feature) {
		return refuse(CodeUnknownFeature, fmt.Sprintf("There is no draft feature %q.", aisession.SanitizeLine(string(r.Feature), 32)),
			"Use one of: commit, pr, ticket, ac, reply, standup, eod, ci.")
	}
	usage := func(msg string) error {
		return refuse(CodeUsage, msg, "Run agentflow help ai to see which inputs each feature takes.")
	}
	ticket := r.Text != "" || r.Template != "" || r.TemplateRevision != "" || r.Project != "" || r.Type != "" || r.LinkTo != ""
	// A review names its harness, so it is its own command: ai draft and
	// agentflow_ai_draft keep "no input names a harness".
	switch {
	case r.Feature == FeatureReview && r.With == "":
		return refuse(CodeUsage, "A second opinion is not a draft: it names the harness that gives it.",
			"Run agentflow ai review --with H (or agentflow_ai_review) with a harness you listed for second opinions.")
	case r.With != "" && r.Feature != FeatureReview:
		return usage("A harness is named only for a second opinion (ai review --with).")
	case r.Feature == FeatureReview && harnessdef.SafeID(r.With) != r.With:
		return usage("The harness is not a valid harness ID: use lowercase letters, digits and hyphens.")
	}
	switch {
	case len(r.Paths) > 0 && r.Feature != FeatureCommit:
		return usage("Paths are only for commit drafts.")
	case ticket && r.Feature != FeatureTicket:
		return usage("Text, template, project, type and link_to are only for ticket drafts.")
	case r.Key != "" && r.Feature != FeatureAC:
		return usage("A task key is only for acceptance-criteria drafts.")
	case r.Thread != "" && r.Feature != FeatureReply:
		return usage("A thread is only for reply drafts.")
	case r.Since != 0 && r.Feature != FeatureStandup && r.Feature != FeatureEOD:
		return usage("A start time (since) is only for standup and end-of-day drafts.")
	case r.Since < 0:
		return usage("The start time (since) is how far to look back: give a positive duration.")
	case r.Check != "" && r.Feature != FeatureCI:
		return usage("A check name is only for CI failure triage.")
	case len(r.Check) > maxCheckName:
		return usage(fmt.Sprintf("The check name is longer than %d bytes.", maxCheckName))
	case len(r.Text) > MaxText:
		return usage(fmt.Sprintf("The description is longer than %d bytes.", MaxText))
	case len(r.Hint) > MaxHint:
		return usage(fmt.Sprintf("The hint is longer than %d bytes.", MaxHint))
	case r.TemplateRevision != "" && r.Template == "":
		return usage("A template revision needs a template.")
	case len(r.Paths) > 256:
		return usage("Name at most 256 paths.")
	}
	for _, p := range r.Paths {
		if p == "" || strings.ContainsRune(p, 0) || filepath.IsAbs(p) {
			return usage("Paths are worktree-relative.")
		}
	}
	return nil
}

// maxCheckName bounds a request's check run name.
const maxCheckName = 256

// Nested reports whether ctx's requester or this process is an AI session:
// a session cannot start a draft.
func Nested(ctx context.Context) bool {
	r, ok := aisession.RequesterFrom(ctx)
	return ok && r.Kind == aisession.RequesterSession || os.Getenv(app.SessionEnv) != ""
}

// Prepare runs every check of ai.draft in its order, gathers the context,
// filters it and builds the prompt. Nothing is started and nothing is
// written. A failed check is a *aisession.Refusal.
func Prepare(ctx context.Context, a *app.App, o aisession.Options, r Request) (Prepared, error) {
	f, err := precheck(ctx, a, r)
	if err != nil {
		return Prepared{}, err
	}
	harnessID, err := route(a, o, r)
	if err != nil {
		return Prepared{}, err
	}
	limit := DefaultDraftDuration
	if a.User != nil {
		limit = a.User.AI.Drafts.EffectiveMaxDuration()
	}
	// The session checks, in their order (agent_start_off, repo_disabled,
	// not_worktree, not_ready, plugin_launch, the environment, the caps):
	// the Manager's own Prepare, with the draft profile.
	m := manager(o)
	probe := aisession.StartRequest{Harness: harnessID, Dir: a.Repo.Dir, Detach: true, Preview: r.DryRun, Draft: &aisession.DraftStart{Feature: string(r.Feature), MaxDuration: limit}}
	plan, err := m.Prepare(ctx, probe)
	if err != nil {
		return Prepared{}, err
	}
	return assemble(ctx, a, r, f, plan)
}

// precheck is every check that comes before the harness: nested, the
// primary checkout, the inputs, the feature and the worktree.
func precheck(ctx context.Context, a *app.App, r Request) (Feature, error) {
	if Nested(ctx) {
		return nil, refuse(aisession.RefuseNested, "An AI session cannot start a draft.", "Ask the person to run agentflow ai draft in their own terminal.")
	}
	// Owner answer 9: no draft in the primary checkout, with the feature on
	// or off, so this comes before every check but nested. A second opinion
	// (ai review) is its own operation and keeps its own checks.
	if r.Feature != FeatureReview && a != nil && a.Repo != nil && a.Repo.Dir != "" && InPrimaryCheckout(ctx, a.Repo.Dir) {
		return nil, RefusePrimary()
	}
	if err := ValidateRequest(r); err != nil {
		return nil, err
	}
	f, ok := Lookup(r.Feature)
	if !ok {
		return nil, refuse(CodeUnknownFeature, Label(r.Feature)+" drafts are not in this build of agentflow.", "")
	}
	if a == nil || a.Repo == nil || a.Repo.Dir == "" {
		return nil, refuse(aisession.RefuseNotWorktree, "A draft needs a git worktree.", "Run the command inside the repository.")
	}
	return f, nil
}

// assemble gathers, filters and builds the prompt of r for plan's harness
// (none for a work package), and runs the last secret check.
func assemble(ctx context.Context, a *app.App, r Request, f Feature, plan aisession.Plan) (Prepared, error) {
	// 1. Gather.
	c, err := f.Gather(ctx, a, r)
	if err != nil {
		return Prepared{}, err
	}
	c.Feature = r.Feature
	if r.Hint != "" {
		c.Parts = append(c.Parts, Part{Kind: PartHint, Label: "the caller's guidance", Source: "caller", Text: r.Hint})
	}
	// 2. Filter and build.
	var caps Caps
	if fc, ok := f.(Caps); ok {
		caps = fc
	}
	home, _ := os.UserHomeDir()
	parts, err := Filter(c.Parts, FilterOptions{Root: a.Repo.Dir, Home: home, Caps: caps})
	if err != nil {
		return Prepared{}, err
	}
	// A target's label is shown, stored and sent as it is checked: hidden
	// characters are written as <U+XXXX>, never deleted, so they cannot
	// join two harmless pieces into a secret after the check.
	targets := make([]Target, len(c.Targets))
	for i, t := range c.Targets {
		t.Label = ShownLine(t.Label, 512)
		if SecretText(t.Label) {
			return Prepared{}, refuse(CodeSecretInContext, "A target's name still holds what looks like a secret, so agentflow does not send it.",
				"Remove the secret from the task, template or review it comes from, then draft again.")
		}
		// The label is sent: an assignment in it is redacted, not refused.
		t.Label = redactAssignments(t.Label)
		targets[i] = t
	}
	// The manifest the person confirms and the transcript keeps shows each
	// target's ID the same way. Only the targets file, which Finish reads
	// to apply an answer, keeps the exact ID.
	shown := make([]Target, len(targets))
	for i, t := range targets {
		t.ID = ShownLine(t.ID, 1024)
		shown[i] = t
	}
	// Work that changes the worktree, going to the session doing it (a turn
	// or a package: no harness of its own), carries the fix task and the
	// edit frame. A draft session only ever explains.
	task, edit := f.Task(), false
	if fx, ok := f.(Fixer); ok && plan.Harness == "" {
		task, edit = fx.FixTask(), true
	}
	built := PromptBuilder{Feature: r.Feature, Task: task, Example: f.Example(), Targets: targets, Parts: parts, Edit: edit}.Build()
	if len(built.Prompt) > MaxPrompt {
		return Prepared{}, refuse(CodeTooLarge, fmt.Sprintf("The draft's prompt would be %d bytes, more than the %d agentflow sends.", len(built.Prompt), MaxPrompt),
			"Draft with less context: fewer paths, a shorter hint or description.")
	}
	tf, err := json.Marshal(targetsFile{Feature: r.Feature, HarnessName: plan.HarnessName, Rules: c.Rules, Targets: targets, Fixed: c.Fixed})
	if err != nil {
		return Prepared{}, err
	}
	man := Manifest{
		Feature: r.Feature, Harness: plan.Harness, HarnessName: plan.HarnessName, Version: plan.Version, Path: plan.Path,
		Worktree: plan.Worktree, Branch: plan.Branch, StartedBy: plan.StartedBy, Parts: parts, Targets: shown,
		Bytes: len(built.Prompt), PromptSHA256: built.SHA256, MaxDuration: plan.Limits.MaxDuration,
		NeverSent: append([]string{}, NeverSent...), WouldRefuse: plan.WouldRefuse,
	}
	// The caller's own words are shown in full, exactly as they are sent:
	// the filtered hint and text parts, so what the person confirms is
	// everything the prompt carries of them.
	text := false
	for _, p := range parts {
		switch p.Kind {
		case PartHint:
			man.Hint += p.Text
		case PartText:
			man.Text, text = man.Text+p.Text, true
		}
	}
	if r.Feature == FeatureTicket && !text && r.Text != "" {
		man.Text = redactAssignments(visible(aisession.Redact(r.Text)))
	}
	if man.Parts == nil {
		man.Parts = []Part{}
	}
	// The last check, on everything as it is sent, shown and stored: the
	// whole prompt and the manifest, each as it is and as aisession.Sanitize
	// leaves it in the transcript, and the targets file as it is stored.
	// JSON is checked string by string, so escaped quotes do not hide an
	// assignment from the check. Only the prompt is checked with the
	// assignment rule: the manifest and the targets file hold exact IDs
	// (a branch, a heading) that are prose.
	rec := Record(man)
	if PromptSecret(built.Prompt) || PromptSecret(aisession.Sanitize(built.Prompt, 0)) ||
		secretInJSON(rec) || secretInJSON(aisession.Sanitize(rec, 0)) || secretInJSON(string(tf)) {
		return Prepared{}, refuse(CodeSecretInContext, "The draft still holds what looks like a secret, so agentflow does not send it.",
			"Remove the secret from the change, the task or your hint, then draft again.")
	}
	return Prepared{Manifest: man, feature: r.Feature, harness: plan.Harness, prompt: built.Prompt, targets: tf, limit: plan.Limits.MaxDuration,
		parts: parts, exact: targets, task: task, example: f.Example(), fixed: c.Fixed}, nil
}

// route is the feature's harness: the person's ai.features.<id>.harness for
// a draft, or for a review the --with harness when both layers list it.
func route(a *app.App, o aisession.Options, r Request) (string, error) {
	if r.Feature != FeatureReview {
		return Route(a.User, r.Feature)
	}
	h, err := RouteReview(a.User, r.With)
	if err != nil {
		return "", err
	}
	if err := RouteReviewAccount(o, h); err != nil {
		return "", err
	}
	return h, nil
}

// Start starts the draft session for p: hosted in this process by a person
// at a terminal (detach false), by a detached host otherwise.
func Start(ctx context.Context, a *app.App, p Prepared, o aisession.Options, detach bool) (aisession.Session, error) {
	if p.prompt == "" || a == nil || a.Repo == nil {
		return aisession.Session{}, errors.New("ai: start: the draft is not prepared")
	}
	return manager(o).Start(ctx, aisession.StartRequest{Harness: p.harness, Dir: a.Repo.Dir, Detach: detach, Draft: &aisession.DraftStart{
		Feature: string(p.feature), Prompt: p.prompt, Record: Record(p.Manifest), Targets: p.targets, MaxDuration: p.limit,
	}})
}

// Record is the manifest as text (compact JSON): the transcript's prompt
// item, which the console reads back. It names sources, sizes and hashes,
// never the data.
func Record(m Manifest) string {
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// resolved is p with links resolved, or "" when it cannot be.
func resolved(p string) string {
	if p == "" {
		return ""
	}
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return ""
	}
	return r
}
