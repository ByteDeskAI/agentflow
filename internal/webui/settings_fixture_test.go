package webui

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/Helms-AI/agentflow/internal/config"
)

// The browser fixture is a hand-kept copy of the catalog. Which providers read
// a setting decides what the page shows, so that part must not drift.
func TestSettingsFixtureUsesMatchTheCatalog(t *testing.T) {
	data, err := os.ReadFile("testdata/settings/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Fields []config.CatalogField `json:"fields"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	real := map[[2]string]config.CatalogField{}
	for _, f := range config.Catalog() {
		real[[2]string{f.ID, f.Provider}] = f
	}
	for _, f := range fixture.Fields {
		want, ok := real[[2]string{f.ID, f.Provider}]
		if !ok {
			continue
		}
		if !reflect.DeepEqual(f.UsedBy, want.UsedBy) || f.Required != want.Required {
			t.Errorf("%s [%s]: used_by %v required %v, the catalog has %v %v", f.ID, f.Provider, f.UsedBy, f.Required, want.UsedBy, want.Required)
		}
	}
}
