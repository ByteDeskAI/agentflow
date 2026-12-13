package settings

import (
	"context"
	"strings"

	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/consolecfg"
)

// Fields returns the settings that apply to the selected providers, with
// current values (config.fields), filtered by req.
func (s *Service) Fields(ctx context.Context, req FieldsRequest) (View, error) {
	f, err := s.read()
	if err != nil {
		return View{}, err
	}
	ev := s.evaluate(ctx, f.personal.Content, f.repo.Content)
	vals := s.values(ev)
	v := View{CatalogRevision: s.Catalog.Revision(), Revisions: f.revisions(), Groups: s.groups(),
		Fields: []config.CatalogField{}, Values: []FieldValue{}, Problems: f.problems(ev.problems)}
	query := strings.ToLower(strings.TrimSpace(req.Query))
	keep := map[valueKey]bool{}
	// shown are the IDs some provider's field of which applies or is stored.
	shown := map[string]bool{}
	for _, fv := range sortedValues(vals) {
		shown[fv.ID] = true
	}
	for _, fd := range s.Catalog.Fields() {
		k := valueKey{fd.ID, fd.Provider}
		fv, known := vals[k]
		// A named ID that nothing reads or stores is still described.
		listed := req.All || !known || fv.Active || fv.Layer.Set || len(req.IDs) > 0 && !shown[fd.ID]
		switch {
		case !listed:
			continue
		case req.Group != "" && fd.Meta.Group != req.Group && !strings.HasPrefix(fd.Meta.Group, req.Group+"."):
			continue
		case len(req.IDs) > 0 && !contains(req.IDs, fd.ID):
			continue
		case query != "" && !strings.Contains(strings.ToLower(fd.ID+"\n"+fd.Meta.Label+"\n"+fd.Meta.Description), query):
			continue
		case req.Modified && !fv.Layer.Set:
			continue
		}
		v.Fields = append(v.Fields, fd)
		keep[k] = true
	}
	for _, fv := range sortedValues(vals) {
		if keep[valueKey{fv.ID, fv.Provider}] {
			v.Values = append(v.Values, fv)
		}
	}
	return v, nil
}

// groups lists the sections of the page: the catalog's own, which include a
// group for each installed plugin, or the compiled ones for a catalog that
// has none.
func (s *Service) groups() []config.Group {
	if c, ok := s.Catalog.(interface{ Groups() []config.Group }); ok {
		return c.Groups()
	}
	return consolecfg.Groups()
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// State is what the settings projection reports for the worktree, computed
// from the files and the journal. Values above MaxStateValue are sent as
// TooLarge.
type State struct {
	Revisions       Revisions
	CatalogRevision string
	Values          []FieldValue
	Problems        []Diagnostic
	LastSave        *SaveSummary
	Branch          string
	Protected       bool
}

// State computes the worktree's settings state.
func (s *Service) State(ctx context.Context) (State, error) {
	f, err := s.read()
	if err != nil {
		return State{}, err
	}
	ev := s.evaluate(ctx, f.personal.Content, f.repo.Content)
	st := State{Revisions: f.revisions(), CatalogRevision: s.Catalog.Revision(), Values: sortedValues(s.values(ev)), Problems: f.problems(ev.problems)}
	for i := range st.Values {
		v := &st.Values[i]
		if len(v.Layer.JSON) > MaxStateValue || len(v.Effective.JSON) > MaxStateValue {
			v.TooLarge = true
			v.Layer.JSON, v.Effective.JSON = nil, nil
		}
	}
	if rec, err := s.Journal(ctx); err == nil {
		st.LastSave = s.Summary(ctx, rec)
	} else {
		st.Problems = append(st.Problems, Diagnostic{Severity: SeverityWarning, Edit: -1, Code: CodeConfig, Message: err.Error()})
	}
	st.Branch = s.branch(ctx)
	if s.Repo != nil {
		st.Protected = protectedBranch(st.Branch, f.repo.Content)
	}
	return st, nil
}

// problems adds the personal layer's problem, if any, to the evaluation's.
func (f files) problems(ev []Diagnostic) []Diagnostic {
	out := append([]Diagnostic{}, ev...)
	if f.personalErr != nil {
		out = append(out, Diagnostic{Severity: SeverityWarning, Edit: -1, Code: CodeConfig,
			Message: "Personal settings are not available: " + f.personalErr.Error() + "."})
	}
	return out
}
