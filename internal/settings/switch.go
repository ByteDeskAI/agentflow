package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/consolecfg"
)

// A provider switch takes the settings with it: the repository file must not
// keep what the new provider rejects (it would not load), nor settings only
// the old provider read. The removals are edits of the same ChangeSet, so the
// preview lists them, the confirmation binds them and undo restores them.

// providerSwitch is one role whose provider the ChangeSet changes.
type providerSwitch struct {
	Switch
	edit int // the index of the provider edit
}

// providerRole is the role whose provider e edits, or "".
func providerRole(e *edit) string {
	if e.layer != config.FieldRepo {
		return ""
	}
	role, n := roleOf(e.keys)
	if role == "" || len(e.keys) != n+1 || e.keys[n] != "provider" {
		return ""
	}
	return role
}

// switches lists the roles whose selected provider the live edits change.
func (c *check) switches(before func(string) string) []providerSwitch {
	var out []providerSwitch
	for _, e := range c.live() {
		role := providerRole(e)
		if role == "" {
			continue
		}
		to := selectedProvider("", role)
		if e.Op == OpSet {
			_ = json.Unmarshal(e.Value, &to)
		}
		if from := before(role); to != from {
			out = append(out, providerSwitch{Switch: Switch{Role: role, From: from, To: to}, edit: e.index})
		}
	}
	return out
}

// switchLink adds the removals a provider switch implies. It removes
//
//   - a stored setting of the switched role that the new provider does not
//     accept (no such setting, or a value it rejects); and
//   - a stored repository setting outside the role's section that was read
//     before the switch and is read by no selected provider after it.
//
// An accepted value is kept. A setting the ChangeSet already edits is left to
// that edit, and a personal setting is never removed. Undo restores exactly,
// so it adds only what the file needs to load: the rejected settings.
func switchLink(c *check) {
	before := selectedBy(c.files.repo.Content)
	c.switched = c.switches(before)
	if len(c.switched) == 0 {
		return
	}
	to := map[string]string{}
	for _, s := range c.switched {
		to[s.Role] = s.To
	}
	after := func(role string) string {
		if id, ok := to[role]; ok {
			return id
		}
		return before(role)
	}
	fields := c.s.Catalog.Fields()
	holder := holders(fields, before)
	seen := map[string]bool{}
	for _, f := range fields {
		if f.Layer != config.FieldRepo || seen[f.ID] || f.Provider != "" && holder[f.ID] != f.Provider {
			continue
		}
		at := slices.IndexFunc(c.switched, func(s providerSwitch) bool {
			return slices.ContainsFunc(f.UsedBy, func(u config.RoleUse) bool { return u.Role == s.Role })
		})
		if at < 0 {
			continue
		}
		seen[f.ID] = true
		keys, err := config.ParseFieldPath(f.Path)
		if err != nil || containsWildcard(keys) || c.edited(f.Layer, keys) {
			continue
		}
		raw, set, err := consolecfg.LayerValue(c.files.repo.Content, keys)
		if err != nil || !set {
			continue
		}
		if f.Provider != "" {
			s := &c.switched[at]
			if c.accepts(f.ID, s.To, raw) {
				s.Kept = append(s.Kept, f.ID)
				s.kept = append(s.kept, value(raw, true, f.Meta.Sensitive))
				if msg := c.keptMeaning(f.ID, s.From, s.To, keys, raw); msg != "" {
					c.diags = append(c.diags, Diagnostic{Severity: SeverityWarning, ID: f.ID, Edit: s.edit, Code: CodeReference, Message: msg})
				}
				continue
			}
			// A value an undo skips is newer than the save: never removed.
			if c.leftAlone(f.Layer, keys) {
				c.stuck = append(c.stuck, f.ID)
				continue
			}
		} else if c.cs.undo || !f.InUse(before) || f.InUse(after) {
			continue
		}
		c.edits = append(c.edits, &edit{Edit: Edit{ID: f.ID, Op: OpUnset, implied: true}, index: -1,
			layer: f.Layer, keys: keys, field: f, node: f.Schema, known: true})
	}
}

// keptMeaning warns when a kept repository value changes meaning with the
// provider (ADR "Phase 11", S.2): the same owner/name then names where other
// data lives, such as the repository of the task files instead of the one
// of the issues. It names the value, and both meanings.
func (c *check) keptMeaning(id, from, to string, keys []string, raw json.RawMessage) string {
	if keys[len(keys)-1] != "repository" {
		return ""
	}
	before, _, okFrom := c.s.Catalog.Lookup(id, from)
	after, _, okTo := c.s.Catalog.Lookup(id, to)
	if !okFrom || !okTo || before.Provider != from || after.Provider != to {
		return ""
	}
	return fmt.Sprintf("%s keeps the value %s, but it means something else now. For %s: %s For %s: %s Check that it names the repository you mean.",
		strings.Join(keys, "."), string(canonical(raw)), from, firstSentence(before.Meta.Description), to, firstSentence(after.Meta.Description))
}

// firstSentence is s up to and with its first full stop.
func firstSentence(s string) string {
	if i := strings.Index(s, ". "); i >= 0 {
		return s[:i+1]
	}
	return s
}

// edited reports whether the ChangeSet already edits keys, or a path above or
// below them.
func (c *check) edited(layer config.FieldLayer, keys []string) bool {
	return slices.ContainsFunc(c.edits, func(e *edit) bool {
		return e.layer == layer && (isPrefix(e.keys, keys) || isPrefix(keys, e.keys))
	})
}

// leftAlone reports whether an undo skipped keys, or a path above or below
// them.
func (c *check) leftAlone(layer config.FieldLayer, keys []string) bool {
	return slices.ContainsFunc(c.cs.skipped, func(id string) bool {
		l, skipped, err := fieldKeys(id)
		return err == nil && l == layer && (isPrefix(skipped, keys) || isPrefix(keys, skipped))
	})
}

// accepts reports whether provider has the setting id and takes the value.
func (c *check) accepts(id, provider string, raw json.RawMessage) bool {
	f, rest, ok := c.s.Catalog.Lookup(id, provider)
	if !ok || f.Provider != provider || len(rest) > 0 {
		return false
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return false
	}
	code, _ := validate(f.Schema, v, "")
	return code == ""
}

// prune removes the mappings a removal left empty, from keys upwards: an
// empty templates or default object does not load.
func prune(content string, keys []string) string {
	for ; len(keys) > 0; keys = keys[:len(keys)-1] {
		raw, set, err := consolecfg.LayerValue(content, keys)
		if err != nil || !set || string(canonical(raw)) != "{}" {
			break
		}
		next, err := consolecfg.EditLayer(content, keys, nil, true)
		if err != nil {
			break
		}
		content = next
	}
	return content
}

// requiredLink refuses a switch that would leave the new provider without a
// setting it cannot work without. Undo restores what was there.
func requiredLink(c *check) {
	if c.cs.undo || len(c.switched) == 0 || slices.ContainsFunc(c.diags, func(d Diagnostic) bool {
		return d.Severity == SeverityError && d.Code == CodeConfig
	}) {
		return
	}
	ev := c.s.evaluate(c.ctx, c.next[0], c.next[1])
	after := c.s.values(ev)
	for _, s := range c.switched {
		for _, f := range c.s.Catalog.Fields() {
			if !f.Required || f.Provider != s.To || !strings.HasPrefix(f.Path, s.Role+".settings.") {
				continue
			}
			v := after[valueKey{f.ID, f.Provider}].Effective
			if v.Set && string(v.JSON) != `""` && string(v.JSON) != "null" {
				if onlyPersonal(selection(ev.cfg, s.Role), strings.TrimPrefix(f.Path, s.Role+".settings.")) {
					c.diags = append(c.diags, Diagnostic{Severity: SeverityWarning, ID: f.ID, Edit: s.edit, Code: CodeReference,
						Message: fmt.Sprintf("Only your own provider definitions, in your agentflow home, set %s. They are not in the repository, so teammates and CI will not have this value. Set it in this change too.", f.Path)})
				}
				continue
			}
			c.diags = append(c.diags, Diagnostic{Severity: SeverityError, ID: f.ID, Edit: s.edit, Code: CodeRequired,
				Message: fmt.Sprintf("%s needs a value for %s. Set it in the same change.", s.To, f.Path)})
		}
	}
}

// onlyPersonal reports whether nothing but the person's own provider
// definitions gives the selection's setting key a value.
func onlyPersonal(sel config.Selection, key string) bool {
	if sel.Sources[key].Layer != config.LayerUser {
		return false
	}
	all, err := sel.Explain()
	if err != nil {
		return false
	}
	for _, setting := range all {
		if setting.Path != key {
			continue
		}
		for _, from := range setting.History {
			if from.Source.Layer != config.LayerUser && from.Source.Layer != config.LayerDefault && from.Value != nil && from.Value != "" {
				return false
			}
		}
	}
	return true
}
