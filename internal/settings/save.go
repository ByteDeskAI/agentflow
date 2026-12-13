package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/configconsole"
	"github.com/Helms-AI/agentflow/internal/filelock"
	"github.com/Helms-AI/agentflow/internal/gitx"
	"github.com/Helms-AI/agentflow/internal/harness"
	"github.com/Helms-AI/agentflow/internal/harness/acpregistry"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
	"github.com/Helms-AI/agentflow/internal/plugin"
	"github.com/Helms-AI/agentflow/internal/plugin/manifest"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// Gate gates a save once: (*app.App).GateOperation.
type Gate func(app.OperationGate) (*app.Pending, error)

// Publisher publishes the repository half of a draft or direct save (one of
// the writers of the Strategy). DefaultPublisher uses the console publication
// flow of agentflow_config_apply; tests replace it.
type Publisher interface {
	// Plan checks the candidate and resolves what publishing binds.
	Plan(ctx context.Context, repo *gitx.Repo, path, original, content, title string) (configconsole.PublicationPlan, error)
	// Publish opens (draft) or applies (direct) the pull request. It never
	// touches the worktree.
	Publish(ctx context.Context, repo *gitx.Repo, plan configconsole.PublicationPlan, path, original, content string, draft bool, taskRef string) (Publication, error)
	// State is the pull request's state on GitHub: open, merged or closed.
	State(ctx context.Context, repo *gitx.Repo, pub Publication) (string, error)
}

// DefaultPublisher publishes through consolepublish.
var DefaultPublisher Publisher = consolePublisher{}

type consolePublisher struct{}

func (consolePublisher) Plan(ctx context.Context, repo *gitx.Repo, path, original, content, title string) (configconsole.PublicationPlan, error) {
	return configconsole.PlanPublication(ctx, repo, path, original, content, title)
}

func (consolePublisher) Publish(ctx context.Context, repo *gitx.Repo, plan configconsole.PublicationPlan, path, original, content string, draft bool, taskRef string) (Publication, error) {
	res, err := configconsole.Publish(ctx, repo, plan, path, original, content, draft, taskRef, nil)
	if err != nil {
		return Publication{}, err
	}
	mode := RepoDirect
	if draft {
		mode = RepoDraft
	}
	return Publication{Mode: mode, URL: res.URL, Number: pullNumber(res.URL), Branch: res.Branch, State: res.State}, nil
}

func (consolePublisher) State(ctx context.Context, repo *gitx.Repo, pub Publication) (string, error) {
	slug, number, ok := pullOf(pub.URL)
	if !ok {
		return "", errors.New("the saved pull request has no GitHub address")
	}
	client, err := (&app.App{Repo: repo}).GitHub(ctx)
	if err != nil {
		return "", err
	}
	var pr struct {
		State  string `json:"state"`
		Merged bool   `json:"merged"`
	}
	if err := client.Do(ctx, "GET", fmt.Sprintf("repos/%s/pulls/%d", slug, number), nil, &pr); err != nil {
		return "", err
	}
	if pr.Merged {
		return "merged", nil
	}
	return pr.State, nil
}

// pullOf parses https://github.com/OWNER/REPO/pull/N.
func pullOf(url string) (string, int, bool) {
	rest, ok := strings.CutPrefix(url, "https://github.com/")
	if !ok {
		return "", 0, false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 4 || parts[2] != "pull" {
		return "", 0, false
	}
	n, err := strconv.Atoi(parts[3])
	return parts[0] + "/" + parts[1], n, err == nil && n > 0
}

func pullNumber(url string) int {
	_, n, _ := pullOf(url)
	return n
}

// Save checks cs, gates it once and, on confirmation, writes every layer or
// none, then records the journal (config.set). A refusal returns the Preview
// (status invalid, conflict or unchanged); an unconfirmed call returns the
// gate's Pending; an applied save returns a SaveResult. A save only a person
// may make is an error with the needs_person refusal (personOnly).
func (s *Service) Save(ctx context.Context, cs ChangeSet, token string, gate Gate) (any, error) {
	p, err := s.plan(ctx, cs, nil)
	if err != nil {
		return nil, err
	}
	return s.commit(ctx, p, "config.set", "", token, gate)
}

// commit gates a checked plan and applies it.
//
// It writes its own audit line, with the class and action it gates under,
// for every outcome but a refused preview (which an audit line of the Invoker
// never had either). A needs_person refusal is audited as failed.
func (s *Service) commit(ctx context.Context, p *plan, operation, undoOf, token string, gate Gate) (any, error) {
	if p.preview.Status != StatusOK {
		return p.preview, nil
	}
	// The personal file is checked and written at one path, every link on the
	// way followed now: apply refuses when the way leads elsewhere by then.
	p.files.personal.abs = followLinks(p.files.personal.abs)
	class, action, related := p.gate()
	id, _ := policy.OperationIDOf(token)
	audit := func(outcome, code string) {
		if s.Audit != nil {
			s.Audit(policy.OperationAudit{Class: class, Action: action, Operation: operation, OperationID: id, Outcome: outcome, Code: code})
		}
	}
	if err := s.personOnly(ctx, p); err != nil {
		var refused *app.AIRefusal
		if errors.As(err, &refused) {
			audit("failed", refused.Refusal.Code)
		}
		return nil, err
	}
	pend, err := gate(app.OperationGate{Class: class, Action: action, Related: related, Summary: p.summary(operation),
		Token: token, RequireConfirmation: true, Commands: []string{"agentflow ui"}})
	if err != nil {
		audit("failed", errorCode(err))
		return nil, err
	}
	if pend != nil {
		if pend.Approval != nil {
			id = pend.Approval.OperationID
		}
		switch policy.Outcome(pend.Status) {
		case policy.SuggestOnly:
			audit("suggested", "")
		case policy.Prepared:
			audit("prepared", "")
		default:
			audit("awaiting_approval", "")
		}
		return pend, nil
	}
	out, err := s.apply(ctx, p, id, undoOf)
	switch r := out.(type) {
	case nil:
		audit("failed", errorCode(err))
	case PartialResult:
		audit("failed", string(r.Status))
	default:
		audit("applied", "")
	}
	return out, err
}

// personOnly refuses, with needs_person, what only a person may save: taking
// a harness ID off personal:ai.harnesses.disabled, which switches that
// harness back on (ADR "Phase 10B harness sharing", R32), and adding or
// changing a harness override in the account's own home
// (overrideNeedingPerson). The calling surface puts the requester in ctx;
// without one the caller is an agent.
//
// commit calls it for Save and for Undo, so an agent cannot undo a save that
// turned a harness off or set an override, and before the gate, so no token
// or approval gets past it. It compares the file as read with the file to be
// written, whatever the edits were. When the file as read does not parse,
// what it holds is unknown, so only a person may save at all.
func (s *Service) personOnly(ctx context.Context, p *plan) error {
	if r, ok := aisession.RequesterFrom(ctx); ok && r.Kind == aisession.RequesterPerson {
		return nil
	}
	refuse := func(message, fix string) error {
		return &app.AIRefusal{Refusal: &aisession.Refusal{Code: aisession.AnswerNeedsPerson, Message: message, Fix: fix}}
	}
	was, err := parseUser(p.files.personal.Content)
	if err != nil {
		return refuse(PersonalFile+" does not parse, so only a person may save settings",
			"Ask the person to fix the file, then try again")
	}
	next, err := parseUser(p.next[0])
	if err != nil {
		return err // the check chain refuses a file that would not load
	}
	for _, id := range was.AI.Harnesses.Disabled {
		if !slices.Contains(next.AI.Harnesses.Disabled, id) {
			return refuse("only a person may switch a harness back on: this save removes "+harnessdef.SafeID(id)+" from ai.harnesses.disabled",
				"Ask the person to remove it in Settings, or to run agentflow config set or config undo in their own terminal")
		}
	}
	if msg := s.pluginHarnessNeedingPerson(was, next); msg != "" {
		return refuse(msg,
			"Ask the person to turn it on in Settings, or to run agentflow config set in their own terminal")
	}
	id, taken := s.overrideNeedingPerson(p, was, next)
	if taken {
		return &app.AIRefusal{Refusal: &aisession.Refusal{Code: harnessdef.CodeIDTaken,
			Message: "this save offers the harness " + harnessdef.SafeID(id) + ", but another layer already defines that ID",
			Fix:     "Give the new harness an ID that no registry entry, agentflow overlay or plugin uses"}}
	}
	if id != "" {
		return refuse("only a person may add or change a harness: this save changes ai.harnesses.overrides."+harnessdef.SafeID(id),
			"Ask the person to make the change in Settings, or to run agentflow config set or config undo in their own terminal. "+
				"Without them you may only change display names, or add a new harness ID that the same save lists in ai.harnesses.disabled, "+
				"with a bare command name, plain arguments and no status_*, credential_env or config_env field")
	}
	return nil
}

// pluginHarnessNeedingPerson says why only a person may make this save, or
// "": it turns on a plugin whose manifest adds a harness (ADR "Phase 11
// owner decisions", Q2, which matches R32: switching a harness on is
// person-only, and a plugin harness is a program the person did not pick).
// It covers every home, as R32 does. A plugin that is neither installed in
// the home's registry nor compiled in may add a harness once installed, and
// a registry that cannot be read may hold one, so both count as adding one.
func (s *Service) pluginHarnessNeedingPerson(was, next *config.User) string {
	var on []string
	for id, p := range next.Plugins {
		if p.Enabled && !was.Plugins[id].Enabled {
			on = append(on, id)
		}
	}
	if len(on) == 0 {
		return ""
	}
	slices.Sort(on)
	reg, err := manifest.ReadRegistry(s.Home)
	if err != nil {
		return "only a person may turn on a plugin that adds a harness: this save turns on " + harnessdef.SafeID(on[0]) +
			", and the plugin registry cannot be read to tell whether it adds one"
	}
	installed := map[string]manifest.Installed{}
	for _, p := range reg.Plugins {
		installed[p.ID] = p
	}
	builtin := map[string]bool{}
	for _, b := range plugin.Builtins() {
		builtin[b.Manifest.ID] = true
	}
	for _, id := range on {
		p, ok := installed[id]
		switch {
		case ok && len(p.Manifest.Extensions.Harness) > 0:
			return "only a person may turn on a plugin that adds a harness: this save turns on " + harnessdef.SafeID(id) +
				", which adds the harness " + harnessdef.SafeID(p.Manifest.Extensions.Harness[0].ID)
		case !ok && !builtin[id]:
			return "only a person may turn on a plugin that is not installed: this save turns on " + harnessdef.SafeID(id) +
				", which could add a harness when it is installed"
		}
	}
	return ""
}

// Only a person adds, changes or removes a harness in
// personal:ai.harnesses.overrides of the account's own agentflow home: an
// override chooses the program agentflow runs and what that program
// receives. Display names are the exception, and so is the way an agent
// offers a harness (offered). Which homes count is writesAccountFile's: the
// account's own, and every other home but a temporary one of a test or a
// demo.

// overrideNeedingPerson returns the first harness ID, in order, whose
// override this save changes in a way only a person may, or "". p's personal
// file is the one read, and was and next are the two parsed files. taken is
// true when the change would offer a new harness but another layer already
// defines its ID (ADR "Phase 11 restrictive readings", R35): that is refused
// id_taken, not needs_person, because a person must pick another ID too.
func (s *Service) overrideNeedingPerson(p *plan, was, next *config.User) (id string, taken bool) {
	old, cur := was.AI.Harnesses.Overrides, next.AI.Harnesses.Overrides
	changed := changedOverrides(old, cur)
	if len(changed) == 0 || !s.writesAccountFile(p) {
		return "", false
	}
	for _, id := range changed {
		switch s.offered(id, old, cur, next.AI.Harnesses.Disabled) {
		case offerTaken:
			return id, true
		case offerNot:
			return id, false
		}
	}
	return "", false
}

// changedOverrides are the sorted IDs whose entry is added, removed, or
// differs in anything but its display names. behaviour is what the loosening
// rule compares (check_harness.go), so the two rules agree on what changes.
func changedOverrides(was, next map[string]harnessdef.Definition) []string {
	var ids []string
	for id, d := range was {
		if n, ok := next[id]; !ok || behaviour(d) != behaviour(n) {
			ids = append(ids, id)
		}
	}
	for id := range next {
		if _, ok := was[id]; !ok {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// offer is what offered finds.
type offer int

const (
	offerNot   offer = iota // not an offer: only a person may make the change
	offerOK                 // an offer anyone who may save settings may make
	offerTaken              // an offer, but another layer defines the ID (R35)
)

// offered reports whether the change to id only offers a new harness: the
// entry is new, nothing else defines the ID, and the file as written lists it
// in ai.harnesses.disabled, so it stays off until a person takes it off the
// list. The entry must also pass the rules of a shared harness file (R23),
// which are those of the plugin layer: a bare command name that is no refused
// launcher, plain arguments, and no status_*, credential_env or config_env
// field. An offer whose ID another layer defines is offerTaken. When what
// else defines the ID cannot be read, it is not an offer.
func (s *Service) offered(id string, was, next map[string]harnessdef.Definition, disabled []string) offer {
	_, existed := was[id]
	d, exists := next[id]
	if existed || !exists || !slices.Contains(disabled, id) || harnessdef.Validate(id, d, harnessdef.LayerPlugin) != nil {
		return offerNot
	}
	defined, err := s.definedHarnesses()
	switch {
	case err != nil:
		return offerNot
	case defined[id]:
		return offerTaken
	}
	return offerOK
}

// loadOverlay is agentflow's overlay; tests replace it.
var loadOverlay = harness.LoadOverlay

// DefinedHarnesses are the harness IDs some layer already defines, the
// personal overrides included: what a shared harness file may not use (ADR
// "Phase 10B restrictive readings", R23). Beyond the overrides it is the set
// that offered holds an agent's new harness to.
func (s *Service) DefinedHarnesses() (map[string]bool, error) {
	out, err := s.definedHarnesses()
	if err != nil {
		return nil, err
	}
	f, err := s.read()
	if err != nil {
		return nil, err
	}
	if f.personalErr != nil {
		return nil, f.personalErr
	}
	u, err := parseUser(f.personal.Content)
	if err != nil {
		return nil, fmt.Errorf("%s does not parse: %w", PersonalFile, err)
	}
	for id := range u.AI.Harnesses.Overrides {
		out[id] = true
	}
	return out, nil
}

// definedHarnesses are the IDs the pinned registry, agentflow's overlay or an
// installed plugin, enabled or not, defines.
func (s *Service) definedHarnesses() (map[string]bool, error) {
	catalog, err := acpregistry.Load()
	if err != nil {
		return nil, err
	}
	overlay, err := loadOverlay()
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, e := range catalog.Entries {
		out[e.ID] = true
	}
	for id := range overlay {
		out[id] = true
	}
	homes := []string{s.Home}
	if account, err := config.AccountAgentflowHomes(); err == nil {
		homes = append(homes, account...)
	}
	for _, home := range homes {
		reg, err := manifest.ReadRegistry(home)
		if err != nil {
			return nil, err
		}
		for _, plugin := range reg.Plugins {
			for _, e := range plugin.Manifest.Extensions.Harness {
				out[e.ID] = true
			}
		}
	}
	return out, nil
}

// writesAccountFile reports whether the person-only rule for harness
// overrides covers the personal file this save writes (ADR "Phase 11
// restrictive readings", R34). The account's own homes always count:
// ~/.agentflow or ~/.devflow of the account (config.AccountAgentflowHomes),
// or a file that is, or links to, the config.yml of one of them. Any other
// home counts too, unless both it and the file, links followed, sit inside a
// fixed temporary folder (tempRoots), as the mktemp home of a test or a demo
// does. A permanently moved AGENTFLOW_HOME is therefore covered. When the
// account cannot be found, every home is.
func (s *Service) writesAccountFile(p *plan) bool {
	homes, err := config.AccountAgentflowHomes()
	if err != nil {
		return true
	}
	if slices.ContainsFunc(homes, func(home string) bool {
		return samePlace(s.Home, home) || samePlace(p.files.personal.abs, filepath.Join(home, "config.yml"))
	}) {
		return true
	}
	roots := tempRoots(filepath.Dir(homes[0]))
	return !underAny(s.Home, roots) || !underAny(p.files.personal.abs, roots)
}

// tempRoots are the fixed temporary folders whose homes the person-only
// override rule leaves out, for the account whose home folder is account:
// /tmp, /private/tmp and /var/folders (macOS), or the account's own
// AppData\Local\Temp on Windows. TMPDIR and TEMP are never read: a
// repository's environment can set them (R34). Tests replace it.
var tempRoots = func(account string) []string {
	if runtime.GOOS == "windows" {
		return []string{filepath.Join(account, "AppData", "Local", "Temp")}
	}
	return []string{"/tmp", "/private/tmp", "/var/folders", "/private/var/folders"}
}

// underAny reports whether p, links followed, is inside one of roots, links
// followed too, compared without case as on macOS and Windows. A root itself
// does not count, only what is inside it.
func underAny(p string, roots []string) bool {
	real := strings.ToLower(followLinks(p))
	for _, root := range roots {
		rel, err := filepath.Rel(strings.ToLower(followLinks(root)), real)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return true
		}
	}
	return false
}

// samePlace reports whether a and b lead to the same file or folder, links
// followed. When one does not exist, their paths are compared with the links
// of the existing part followed, without case, as on macOS and Windows. When
// one cannot be checked, they count as the same.
func samePlace(a, b string) bool {
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	for _, err := range []error{errA, errB} {
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	if errA == nil && errB == nil {
		return os.SameFile(ia, ib)
	}
	return strings.EqualFold(followLinks(a), followLinks(b))
}

// followLinks is p with the links of its longest existing part followed.
func followLinks(p string) string {
	cur, rest := filepath.Clean(p), ""
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Join(cur, rest)
		}
		cur, rest = parent, filepath.Join(filepath.Base(cur), rest)
	}
}

// The loadable check ends the check chain, for everyone: a save may not write
// a personal file that config.ValidateAI rejects. Detection ignores every
// harness setting of such a file, the disabled list with them, and no command
// loads it.
func init() { chain = append(chain, loadableLink) }

func loadableLink(c *check) {
	if c.next[0] == c.files.personal.Content {
		return
	}
	u, err := parseUser(c.next[0])
	if err != nil {
		return // filesLink reports a file that does not parse
	}
	if err := config.ValidateAI(u.AI); err != nil {
		c.add(SeverityError, nil, CodeAI, PersonalFile+" would not load: "+err.Error()+".")
	}
}

// PartialResult is a save whose repository part was published while the
// personal write failed (status partial). It is a distinct type so that the
// command Invoker reports the call as op.failed with code partial, not
// op.applied; its JSON is the SaveResult's.
type PartialResult struct {
	SaveResult
}

// errorCode is the fixed audit code of err: a policy error code or "error".
func errorCode(err error) string {
	if code := policy.ErrorCode(err); code != "" {
		return code
	}
	return "error"
}

// mode is the repository mode of the plan.
func (p *plan) mode() RepoMode {
	if p.cs.Repo.Mode == "" {
		return RepoDraft
	}
	return p.cs.Repo.Mode
}

// gate resolves the class and action of the save (ADR, "Phase 4 save").
//
// A save that changes personal approval settings (autonomy.* or
// approval_window) or loosens policy anywhere also answers to
// console.autonomy, the action agentflow_config_apply gates personal
// approval changes with: the strictest of the related rules wins, so
// console.autonomy: suggest, personal or as a repository ceiling, cannot
// be bypassed through the settings editor.
func (p *plan) gate() (policy.Class, string, []string) {
	var related []string
	if p.touches(config.FieldRepo) && p.mode() != RepoWorktree {
		if p.touches(config.FieldPersonal) {
			related = append(related, "console.settings")
		}
		if p.approvalChange() {
			related = append(related, "console.autonomy")
		}
		return policy.Remote, "console.publish", related
	}
	if p.approvalChange() {
		related = append(related, "console.autonomy")
	}
	return policy.Local, "console.settings", related
}

// approvalChange reports whether the plan changes a personal approval
// setting or loosens policy.
func (p *plan) approvalChange() bool {
	if len(p.preview.Confirm) > 0 {
		return true
	}
	for _, c := range p.preview.Changes {
		if approvalField(c.ID) {
			return true
		}
	}
	return false
}

// approvalField reports whether id is a personal approval setting.
func approvalField(id string) bool {
	path, ok := strings.CutPrefix(id, "personal:")
	if !ok {
		return false
	}
	return path == "approval_window" || path == "autonomy" || strings.HasPrefix(path, "autonomy.")
}

// gateSummary is the payload bound into the approval: any difference
// between the preview and the save makes the token fail with
// operation_changed. The confirmations come first.
type gateSummary struct {
	Operation string          `json:"operation"`
	Confirm   []Confirmation  `json:"confirm"`
	Changes   []summaryChange `json:"changes"`
	// Removes are the settings a provider switch removes.
	Removes []summaryRemoval `json:"removes,omitempty"`
	// Keeps are the stored settings a provider switch keeps.
	Keeps []summaryKept `json:"keeps,omitempty"`
	Base  Revisions     `json:"base"`
	After Revisions     `json:"after"`
	Repo  *summaryRepo  `json:"repo,omitempty"`
}

type summaryChange struct {
	ID     string `json:"id"`
	Before Value  `json:"before"`
	After  Value  `json:"after"`
}

type summaryRemoval struct {
	ID     string `json:"id"`
	Before Value  `json:"before"`
}

type summaryKept struct {
	ID    string `json:"id"`
	Value Value  `json:"value"`
}

type summaryRepo struct {
	Mode        RepoMode          `json:"mode"`
	Title       string            `json:"title,omitempty"`
	TaskRef     string            `json:"task_ref,omitempty"`
	Branch      string            `json:"branch,omitempty"`
	Destination string            `json:"destination,omitempty"`
	Head        string            `json:"head,omitempty"`
	Baseline    map[string]string `json:"baseline,omitempty"`
}

func (p *plan) summary(operation string) gateSummary {
	pv := p.preview
	out := gateSummary{Operation: operation, Confirm: pv.Confirm, Base: pv.Base, Changes: []summaryChange{}}
	for _, c := range pv.Changes {
		if c.Implied && !c.After.Set {
			out.Removes = append(out.Removes, summaryRemoval{ID: c.ID, Before: c.Before})
			continue
		}
		out.Changes = append(out.Changes, summaryChange{ID: c.ID, Before: c.Before, After: c.After})
	}
	for _, s := range pv.Switches {
		for i, id := range s.Kept {
			out.Keeps = append(out.Keeps, summaryKept{ID: id, Value: s.kept[i]})
		}
	}
	for _, f := range pv.Files {
		if f.Layer == config.FieldPersonal {
			out.After.Personal = f.After
		} else {
			out.After.Repo = f.After
		}
	}
	if pv.Repo != nil {
		r := &summaryRepo{Mode: pv.Repo.Mode, Title: pv.Repo.Title, TaskRef: pv.Repo.TaskRef, Branch: pv.Repo.Branch}
		if p.pub != nil {
			r.Destination, r.Head, r.Baseline = p.pub.Destination, p.pub.Head, p.pub.Baseline
		}
		out.Repo = r
	}
	return out
}

// apply writes the plan: under the personal file lock, the revisions bound
// by the review must still hold; the repository half publishes or writes the
// worktree file first, then the personal file, then the journal.
func (s *Service) apply(ctx context.Context, p *plan, id, undoOf string) (any, error) {
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	now, err := s.read()
	if err != nil {
		return nil, err
	}
	if now.revisions() != p.files.revisions() {
		return nil, fmt.Errorf("a settings file changed after the review: %w", policy.ErrChanged)
	}
	// The same content is not the same file: a home or a config.yml that has
	// become a link since commit checked it, to the account's file for one,
	// is not written.
	moved := func() bool { return followLinks(now.personal.abs) != p.files.personal.abs }
	if p.touches(config.FieldPersonal) && moved() {
		return nil, fmt.Errorf("the personal settings file moved after the review: %w", policy.ErrChanged)
	}
	// The folders checked now are the folders written: one swapped since
	// the review, for a link or another folder, is refused here, and one
	// swapped from now on is refused by writeIn (ADR "Phase 11", B.7).
	if p.touches(config.FieldPersonal) && !sameFolderSince(p.files.personal.dir, now.personal.dir) ||
		p.touches(config.FieldRepo) && p.mode() == RepoWorktree && !sameFolderSince(p.files.repo.dir, now.repo.dir) {
		return nil, errSwapped
	}
	// A save that cannot be journaled would leave the previous record to
	// be undone over it: refuse before writing anything.
	journal, err := s.journalWritable()
	if err != nil {
		return nil, errors.New("cannot write the settings journal, so nothing was saved")
	}
	res := SaveResult{Status: StatusSaved, Operation: id, Changes: p.preview.Changes, Restart: p.preview.Restart, Error: p.note}
	var pub *Publication
	repoDone := false
	if p.touches(config.FieldRepo) {
		switch p.mode() {
		case RepoWorktree:
			branch := s.branch(ctx)
			if protectedBranch(branch, now.repo.Content, p.next[1]) {
				return nil, fmt.Errorf("the worktree is now on a protected branch: %w", policy.ErrChanged)
			}
			// The file exists (a save needs it), so its folder does too.
			if err := writeIn(now.repo.dir, now.repo.abs, p.next[1], 0); err != nil {
				if errors.Is(err, policy.ErrChanged) {
					return nil, err
				}
				return nil, errors.New("could not write " + RepoFile)
			}
			pub = &Publication{Mode: RepoWorktree, Branch: branch}
		default:
			if p.pub == nil {
				return nil, errors.New("the publication was not planned")
			}
			out, err := s.Publisher.Publish(ctx, s.Repo, *p.pub, RepoFile, now.repo.Content, p.next[1], p.mode() == RepoDraft, p.cs.Repo.TaskRef)
			if err != nil {
				return nil, err
			}
			pub = &out
		}
		repoDone = true
		res.Publication = pub
	}
	personalDone := false
	if p.touches(config.FieldPersonal) {
		// Asked again: publishing the repository half takes time.
		var werr error
		if moved() {
			werr = errSwapped
		} else {
			werr = writePersonalFile(p.files.personal.abs, p.next[0], now.personal.dir)
		}
		if werr != nil {
			if !repoDone {
				if errors.Is(werr, policy.ErrChanged) {
					return nil, werr
				}
				return nil, errors.New("could not write the personal settings")
			}
			res.Status, res.Error = StatusPartial, "The repository change was saved, but the personal settings could not be written."
		} else {
			personalDone = true
		}
	}
	after, err := s.read()
	if err == nil {
		res.Revisions = after.revisions()
	}
	rec := JournalRecord{Version: 1, Operation: id, Time: s.now().UTC(), Client: s.Client, Before: p.files.revisions(),
		After: res.Revisions, Publication: pub, UndoOf: undoOf, Edits: []JournalEdit{}}
	for _, e := range p.edits {
		if e.failed || e.layer == "" || e.beforeSet == e.afterSet && string(canonical(e.before)) == string(canonical(e.after)) {
			continue
		}
		if e.layer == config.FieldPersonal && !personalDone || e.layer == config.FieldRepo && !repoDone {
			continue
		}
		rec.Edits = append(rec.Edits, JournalEdit{ID: e.ID, Before: orNull(e.before, e.beforeSet), After: orNull(e.after, e.afterSet), Implied: e.implied})
	}
	if len(rec.Edits) > 0 {
		if err := s.writeJournalIn(ctx, rec, journal); err != nil {
			// Never leave the previous save's record: undo would revert it
			// over this one.
			_ = removeIn(journal, s.JournalPath(ctx))
		} else {
			res.Undo = true
		}
	}
	if res.Status == StatusPartial {
		return PartialResult{res}, nil
	}
	return res, nil
}

// lock takes the personal settings lock, the one agentflow_config_apply
// holds for personal approval saves. The journal is written under it too.
func (s *Service) lock() (func(), error) {
	if err := s.homeErr(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(s.Home, 0o700); err != nil {
		return nil, errors.New("cannot open the agentflow settings directory")
	}
	f, err := os.OpenFile(filepath.Join(s.Home, "config.yml.autonomy.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, errors.New("cannot lock the personal settings")
	}
	if err := filelock.Exclusive(f); err != nil {
		_ = f.Close()
		return nil, errors.New("cannot lock the personal settings")
	}
	return func() { _ = f.Close() }, nil
}

// writePersonalFile writes the personal layer into the folder dir; tests
// replace it to fail.
var writePersonalFile = func(path, content string, dir os.FileInfo) error { return writeIn(dir, path, content, 0o600) }

func orNull(raw json.RawMessage, set bool) json.RawMessage {
	if !set {
		return json.RawMessage("null")
	}
	return canonical(raw)
}
