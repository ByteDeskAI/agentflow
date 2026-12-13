package consolecfg

import (
	"maps"
	"slices"
	"strings"

	"github.com/Helms-AI/agentflow/internal/config"
)

// Omitted is what ActiveOnly left out of a Snapshot.
type Omitted struct {
	// Schemas are the providers, by role, whose setting schemas are not
	// listed.
	Schemas map[string][]string `json:"schemas,omitempty"`
	// Core are the keys of core settings no selected provider reads.
	Core []string `json:"core,omitempty"`
}

// ActiveOnly narrows s to the settings that apply: each role's selected
// provider schema, and the core settings a selected provider reads or the
// repository file sets. The provider choices stay, so a switch is always
// possible. It reads the main file's content, so call it before clearing it.
// A snapshot whose providers did not resolve is returned unchanged.
func (s Snapshot) ActiveOnly() Snapshot {
	if s.Providers == nil {
		return s
	}
	selected := map[string]string{}
	for _, role := range s.Providers.Roles {
		id := role.Selected
		for _, o := range role.Options {
			if id == "" && o.Default {
				id = o.ID
			}
		}
		selected[role.Role] = id
	}
	out := Omitted{Schemas: map[string][]string{}}
	s.Core = cloneMap(s.Core)
	schemas := map[string]map[string]config.Field{}
	for role, providers := range s.Schemas {
		schemas[role] = map[string]config.Field{}
		for id, field := range providers {
			if id == selected[role] {
				schemas[role][id] = field
			} else if id != "none" {
				out.Schemas[role] = append(out.Schemas[role], id)
			}
		}
		slices.Sort(out.Schemas[role])
	}
	s.Schemas = schemas
	var main string
	for _, f := range s.Files {
		if f.Path == MainFile {
			main = f.Content
		}
	}
	for _, f := range config.Catalog() {
		if f.Layer != config.FieldRepo || f.Provider != "" || f.InUse(func(role string) string { return selected[role] }) {
			continue
		}
		keys := strings.Split(f.Path, ".")
		if _, set, _ := LayerValue(main, keys); set {
			continue
		}
		if remove(s.Core, keys) {
			out.Core = append(out.Core, f.Path)
		}
	}
	slices.Sort(out.Core)
	s.Omitted = &out
	return s
}

// cloneMap copies m and the mappings inside it, which remove deletes from.
func cloneMap(m map[string]any) map[string]any {
	out := maps.Clone(m)
	for key, v := range out {
		if child, ok := v.(map[string]any); ok {
			out[key] = cloneMap(child)
		}
	}
	return out
}

// remove deletes keys from m, and any mapping that leaves empty. It reports
// whether there was anything to delete.
func remove(m map[string]any, keys []string) bool {
	if len(keys) == 1 {
		_, ok := m[keys[0]]
		delete(m, keys[0])
		return ok
	}
	child, ok := m[keys[0]].(map[string]any)
	if !ok || !remove(child, keys[1:]) {
		return false
	}
	if len(child) == 0 {
		delete(m, keys[0])
	}
	return true
}
