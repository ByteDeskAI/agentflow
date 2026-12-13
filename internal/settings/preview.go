package settings

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/configconsole"
	"github.com/Helms-AI/agentflow/internal/consolecfg"
	"github.com/Helms-AI/agentflow/internal/policy"
)

// DefaultTitle is the publication title when a save gives none.
const DefaultTitle = "chore: update agentflow settings"

// plan is a checked ChangeSet: the preview, and what a save would write.
type plan struct {
	cs      ChangeSet
	files   files
	next    [2]string
	edits   []*edit
	preview Preview
	pub     *configconsole.PublicationPlan
	// stuck is check.stuck.
	stuck []string
	// note is display text the SaveResult carries (Error): what an undo
	// left out.
	note string
}

func (p *plan) touches(l config.FieldLayer) bool {
	return p.next[layerIndex(l)] != p.files.of(l).Content
}

// Preview checks cs and says what saving it would do. It writes nothing.
func (s *Service) Preview(ctx context.Context, cs ChangeSet) (Preview, error) {
	p, err := s.plan(ctx, cs, nil)
	if err != nil {
		return Preview{}, err
	}
	return p.preview, nil
}

// plan runs the check chain over cs and computes the preview. extra are
// diagnostics a caller adds (undo's published).
func (s *Service) plan(ctx context.Context, cs ChangeSet, extra func(c *check)) (*plan, error) {
	f, err := s.read()
	if err != nil {
		return nil, err
	}
	c := &check{s: s, ctx: ctx, cs: cs, files: f, ev: s.evaluate(ctx, f.personal.Content, f.repo.Content)}
	for i, e := range cs.Edits {
		c.edits = append(c.edits, &edit{Edit: e, index: i})
	}
	for _, l := range chain {
		l(c)
	}
	if extra != nil {
		extra(c)
	}
	p := &plan{cs: cs, files: f, next: c.next, edits: c.edits, stuck: c.stuck}
	pv := Preview{Status: StatusOK, Base: f.revisions(), Changes: []FieldChange{}, Effects: []Effect{}, Files: []FileChange{},
		Diagnostics: c.diags, Confirm: []Confirmation{}}
	if pv.Diagnostics == nil {
		pv.Diagnostics = []Diagnostic{}
	}
	s.describe(ctx, c, p, &pv)
	pv.Status = status(pv)
	if pv.Status == StatusOK && p.touches(config.FieldRepo) {
		s.repoPlan(ctx, p, &pv)
		pv.Status = status(pv)
	}
	p.preview = pv
	return p, nil
}

// status derives a preview's status from its diagnostics and changes.
func status(pv Preview) Status {
	conflict, invalid := false, false
	for _, d := range pv.Diagnostics {
		if d.Severity != SeverityError {
			continue
		}
		if d.Code == CodeConflict {
			conflict = true
		} else {
			invalid = true
		}
	}
	switch {
	case invalid:
		return StatusInvalid
	case conflict:
		return StatusConflict
	case len(pv.Changes) == 0:
		return StatusUnchanged
	}
	return StatusOK
}

// describe fills the changes, effects, files and confirmations.
func (s *Service) describe(ctx context.Context, c *check, p *plan, pv *Preview) {
	before := s.values(c.ev)
	after := before
	if p.next != [2]string{f0(p), f1(p)} {
		after = s.values(s.evaluate(ctx, p.next[0], p.next[1]))
	}
	was, is := byID(before), byID(after)
	changed := map[string]bool{}
	for _, e := range c.edits {
		if e.failed || !e.known || !p.touches(e.layer) {
			continue
		}
		id := e.field.ID
		if changed[id] {
			if e.loosens != "" {
				markLoosens(pv, id)
			}
			continue
		}
		keys, err := config.ParseFieldPath(e.field.Path)
		if err != nil || containsWildcard(keys) {
			continue
		}
		// The change is of the file's value, whichever provider's field
		// reads it before and after.
		b := stored(p.files.of(e.layer).Content, keys, e.field.Meta.Sensitive)
		a := stored(p.next[layerIndex(e.layer)], keys, e.field.Meta.Sensitive)
		if sameValue(b, a) {
			continue
		}
		changed[id] = true
		fc := FieldChange{ID: id, Provider: e.field.Provider, Edit: e.index, Before: b, After: a,
			Applies: e.field.Meta.Applies, Loosens: e.loosens != "", Implied: e.implied}
		if !sameValue(was[id].Effective, is[id].Effective) {
			fc.Effect = &Effect{ID: id, Before: was[id].Effective, After: is[id].Effective, SourceBefore: was[id].Source, SourceAfter: is[id].Source}
		}
		if fc.Applies == config.AppliesRestart {
			pv.Restart = true
		}
		pv.Changes = append(pv.Changes, fc)
	}
	for _, e := range c.edits {
		if e.loosens != "" && !e.failed {
			pv.Confirm = append(pv.Confirm, Confirmation{ID: e.ID, Reason: CodeLoosens, Message: e.loosens})
		}
	}
	for _, s := range c.switched {
		pv.Switches = append(pv.Switches, s.Switch)
	}
	for _, id := range slices.Sorted(maps.Keys(is)) {
		b, a := was[id], is[id]
		if changed[id] || !b.Active && !a.Active || sameValue(b.Effective, a.Effective) {
			continue
		}
		pv.Effects = append(pv.Effects, Effect{ID: id, Before: b.Effective, After: a.Effective, SourceBefore: b.Source, SourceAfter: a.Source})
	}
	if len(pv.Changes) == 0 {
		return
	}
	if p.touches(config.FieldRepo) {
		diff := c.planDiff
		// A sensitive value never leaves the disk, not even as a context
		// line of a diff for another field.
		if s.sensitiveSet(p.files.repo.Content) || s.sensitiveSet(p.next[1]) {
			diff = ""
		}
		pv.Files = append(pv.Files, FileChange{Layer: config.FieldRepo, Path: RepoFile, Before: p.files.repo.Revision,
			After: Revision(p.next[1], true), Diff: diff})
	}
	if p.touches(config.FieldPersonal) {
		pv.Files = append(pv.Files, FileChange{Layer: config.FieldPersonal, Path: PersonalFile, Before: p.files.personal.Revision,
			After: Revision(p.next[0], true)})
	}
}

// sensitiveSet reports whether the repository file content sets any
// sensitive field (for a wildcard path, anything under its fixed prefix).
// A file that does not parse counts as set.
func (s *Service) sensitiveSet(content string) bool {
	for _, f := range s.Catalog.Fields() {
		if f.Layer != config.FieldRepo || !f.Meta.Sensitive {
			continue
		}
		keys, err := config.ParseFieldPath(f.Path)
		if err != nil {
			return true
		}
		for i, k := range keys {
			if k == config.FieldWildcard {
				keys = keys[:i]
				break
			}
		}
		if len(keys) == 0 {
			return strings.TrimSpace(content) != ""
		}
		_, set, err := consolecfg.LayerValue(content, keys)
		if err != nil || set {
			return true
		}
	}
	return false
}

func f0(p *plan) string { return p.files.personal.Content }
func f1(p *plan) string { return p.files.repo.Content }

// stored is the value a layer file holds at keys.
func stored(content string, keys []string, sensitive bool) Value {
	raw, set, _ := consolecfg.LayerValue(content, keys)
	return value(raw, set, sensitive)
}

func markLoosens(pv *Preview, id string) {
	for i := range pv.Changes {
		if pv.Changes[i].ID == id {
			pv.Changes[i].Loosens = true
		}
	}
}

// repoPlan fills the repository half: the mode, and for worktree the
// protected-branch check, for draft and direct the publication.
func (s *Service) repoPlan(ctx context.Context, p *plan, pv *Preview) {
	mode := p.cs.Repo.Mode
	if mode == "" {
		mode = RepoDraft
	}
	rp := &RepoPlan{Mode: mode, TaskRef: p.cs.Repo.TaskRef}
	pv.Repo = rp
	if mode == RepoWorktree {
		rp.Branch = s.branch(ctx)
		if protectedBranch(rp.Branch, p.files.repo.Content, p.next[1]) {
			pv.Diagnostics = append(pv.Diagnostics, Diagnostic{Severity: SeverityError, Edit: -1, Code: CodeProtected,
				Message: "This worktree is on a protected branch. Save to a pull request instead, or switch to a task branch."})
		}
		return
	}
	rp.Title = p.cs.Repo.Title
	if rp.Title == "" {
		rp.Title = DefaultTitle
	}
	pub, err := s.Publisher.Plan(ctx, s.Repo, RepoFile, p.files.repo.Content, p.next[1], rp.Title)
	if err != nil {
		rp.Warning = safeMessage(err)
		pv.Diagnostics = append(pv.Diagnostics, Diagnostic{Severity: SeverityError, Edit: -1, Code: CodeReference,
			Message: "Cannot publish this change: " + rp.Warning})
		return
	}
	rp.Destination, rp.CI = pub.Destination, pub.CI
	p.pub = &pub
}

// protectedBranch reports whether branch is protected under the repository
// policy, in the current file or the new one.
func protectedBranch(branch string, files ...string) bool {
	if branch == "" {
		return true // detached: nothing to commit the change to
	}
	for _, content := range files {
		cfg, _, err := config.ParseRepoCore([]byte(content))
		if err != nil || policy.IsProtected(branch, cfg.Policy.ProtectedBranches) {
			return true
		}
	}
	return false
}
