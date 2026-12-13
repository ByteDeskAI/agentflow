package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"

	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/harness"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
)

// CodeHarness: a harness override that harnessdef.Validate refuses (ADR
// "Phase 6 configuration keys"). A refused launcher or an unsafe argument is
// an error in the Save review.
const CodeHarness = "harness"

// overridesKeys is the path of personal:ai.harnesses.overrides.
var overridesKeys = []string{"ai", "harnesses", "overrides"}

// harnessLink checks every harness override an edit touches, in the
// personal file as it is after that edit: harnessdef.Validate for the
// personal layer, and status_from base only for an adapter (the kind may
// come from agentflow's overlay).
func harnessLink(c *check) {
	var overlay map[string]harnessdef.Definition
	for _, e := range c.live() {
		if e.layer != config.FieldPersonal || len(e.keys) < len(overridesKeys) || !slices.Equal(e.keys[:len(overridesKeys)], overridesKeys) {
			continue
		}
		if e.next == ([2]string{}) {
			continue
		}
		u, err := parseUser(e.next[0])
		if err != nil {
			continue // filesLink reports a file that does not load
		}
		ids := make([]string, 0, len(u.AI.Harnesses.Overrides))
		if len(e.keys) > len(overridesKeys) {
			if _, ok := u.AI.Harnesses.Overrides[e.keys[len(overridesKeys)]]; ok {
				ids = append(ids, e.keys[len(overridesKeys)])
			}
		} else {
			for id := range u.AI.Harnesses.Overrides {
				ids = append(ids, id)
			}
			sort.Strings(ids)
		}
		for _, id := range ids {
			d := u.AI.Harnesses.Overrides[id]
			if err := harnessdef.Validate(id, d, harnessdef.LayerPersonal); err != nil {
				msg := err.Error()
				var ve *harnessdef.ValidationError
				if errors.As(err, &ve) {
					msg = "Harness " + id + ": " + ve.Message + "."
					if ve.Field != "" {
						msg = "Harness " + id + ", " + ve.Field + ": " + ve.Message + "."
					}
				}
				c.add(SeverityError, e, CodeHarness, msg)
				break
			}
			if d.StatusFrom == harnessdef.StatusFromBase {
				if overlay == nil {
					overlay, _ = harness.LoadOverlay()
				}
				kind := d.Kind
				if kind == "" {
					kind = overlay[id].Kind
				}
				if kind != harnessdef.KindAdapter {
					c.add(SeverityError, e, CodeHarness, "Harness "+id+", status_from: base is only for a harness of kind adapter.")
					break
				}
			}
		}
	}
}

// overrideLoosening says how going from the harness overrides a to b loosens
// policy, or "" (ADR "Phase 10B restrictive readings", R26, and amendment row
// 11's set of fields): an override can change the program a routed feature
// starts, so adding or removing an entry loosens, and so does any change to
// one but its name and base_name.
func overrideLoosening(a, b map[string]harnessdef.Definition) string {
	ids := slices.AppendSeq(slices.Collect(maps.Keys(a)), maps.Keys(b))
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		old, had := a[id]
		d, has := b[id]
		name := harnessdef.SafeID(id)
		switch {
		case !had:
			return fmt.Sprintf("Adds the harness override %s, which can choose the program agentflow starts.", name)
		case !has:
			return fmt.Sprintf("Removes the harness override %s, which can change the program agentflow starts.", name)
		case behaviour(d) != behaviour(old):
			return fmt.Sprintf("Changes what the harness override %s starts or how agentflow checks it.", name)
		}
	}
	return ""
}

// behaviour is every field of a definition but its display names. A field
// added to harnessdef.Definition counts without a change here. An empty list
// and an absent one are the same, as harness.Merge reads them.
func behaviour(d harnessdef.Definition) string {
	d.Name, d.BaseName = "", ""
	b, err := json.Marshal(d)
	if err != nil {
		return err.Error() // not reachable: strings, numbers and lists of them
	}
	return string(b)
}
