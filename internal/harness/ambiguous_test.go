package harness

import (
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
	"github.com/Helms-AI/agentflow/internal/harness/harnesstest"
	"github.com/Helms-AI/agentflow/internal/plugin/manifest"
)

// R37 (#119.5): a program found under an ambiguous registry name (goose is
// pinned at 1.61.1) whose --version does not match is incompatible, with a
// fix that names its path and the personal override, and is never started
// for initialize.
func TestAmbiguousNameNeedsAMatchingVersion(t *testing.T) {
	e := newEnv(t, harnesstest.Settings{})
	log := harnesstest.StatusCLI(t, e.bin, "goose", 0, "goose 3.0.0")
	h := byID(t, e.detect(t, DetectOptions{Requester: RequesterPerson, Probe: true}), "goose")
	if h.State != StateIncompatible || h.Code != CodeAmbiguousName || e.prober.count() != 0 {
		t.Fatalf("goose 3.0.0 = %s/%s, %d probes", h.State, h.Code, e.prober.count())
	}
	if calls, _ := log.Calls(); len(calls) != 1 {
		t.Fatalf("version runs = %d, want 1", len(calls))
	}
	if h.Fix == nil || !strings.Contains(h.Fix.Text, h.Path) || !strings.Contains(h.Fix.Text, "personal harness override for goose") {
		t.Fatalf("fix = %+v", h.Fix)
	}
	// A read later still shows it incompatible from the stored record.
	if h := byID(t, e.detect(t, DetectOptions{Requester: RequesterAgent}), "goose"); h.Code != CodeAmbiguousName {
		t.Fatalf("read = %s/%s", h.State, h.Code)
	}

	// No version read is refused too.
	harnesstest.StatusCLI(t, e.bin, "goose", 0, "a goose")
	if h := byID(t, e.detect(t, DetectOptions{Requester: RequesterPerson, Probe: true}), "goose"); h.Code != CodeAmbiguousName || e.prober.count() != 0 {
		t.Fatalf("no version = %s/%s, %d probes", h.State, h.Code, e.prober.count())
	}

	// The same major as the pinned entry is goose.
	harnesstest.StatusCLI(t, e.bin, "goose", 0, "goose 1.70.2")
	if h := byID(t, e.detect(t, DetectOptions{Requester: RequesterPerson, Probe: true}), "goose"); h.State != StateNative || e.prober.count() != 1 {
		t.Fatalf("goose 1.70.2 = %s/%s, %d probes", h.State, h.Code, e.prober.count())
	}
}

// A stored OK probe whose version does not match is not used.
func TestAmbiguousNameIgnoresAStoredOKProbe(t *testing.T) {
	e := newEnv(t, harnesstest.Settings{})
	harnesstest.StatusCLI(t, e.bin, "goose", 0, "goose 1.61.1")
	h := byID(t, e.detect(t, DetectOptions{Requester: RequesterPerson, Probe: true}), "goose")
	if h.State != StateNative || h.Probe.Status != ProbeOK {
		t.Fatalf("goose 1.61.1 = %s/%s %+v", h.State, h.Code, h.Probe)
	}
	e.store.mu.Lock()
	for k, r := range e.store.records {
		r.Version = "3.0.0"
		e.store.records[k] = r
	}
	e.store.mu.Unlock()
	if h := byID(t, e.detect(t, DetectOptions{Requester: RequesterAgent}), "goose"); h.State != StateIncompatible || h.Code != CodeAmbiguousName {
		t.Fatalf("stored OK with 3.0.0 = %s/%s", h.State, h.Code)
	}
}

// Only the person's own override that names the command exempts it.
func TestAmbiguousNameExemptOnlyByThePerson(t *testing.T) {
	e := newEnv(t, harnesstest.Settings{Overrides: demo(map[string]harnessdef.Definition{"goose": {Command: "goose"}})})
	harnesstest.StatusCLI(t, e.bin, "goose", 0, "goose 3.0.0")
	if h := byID(t, e.detect(t, DetectOptions{Requester: RequesterPerson, Probe: true}), "goose"); h.State != StateNative || e.prober.count() != 1 {
		t.Fatalf("person's override = %s/%s, %d probes", h.State, h.Code, e.prober.count())
	}

	// An override that does not name the command does not exempt it.
	e = newEnv(t, harnesstest.Settings{Overrides: demo(map[string]harnessdef.Definition{"goose": {Args: []string{"acp"}}})})
	harnesstest.StatusCLI(t, e.bin, "goose", 0, "goose 3.0.0")
	if h := byID(t, e.detect(t, DetectOptions{Requester: RequesterPerson, Probe: true}), "goose"); h.Code != CodeAmbiguousName || e.prober.count() != 0 {
		t.Fatalf("args-only override = %s/%s, %d probes", h.State, h.Code, e.prober.count())
	}

	// A plugin harness under an ambiguous name has no pinned version: refused,
	// even when the person probes it by name.
	e = pluginEnv(t, manifest.HarnessEntry{ID: "acme-agent", Definition: harnessdef.Definition{Name: "Acme", Command: "nova", Args: []string{"acp"}}})
	harnesstest.StatusCLI(t, e.bin, "nova", 0, "nova 1.1.69")
	if h := byID(t, e.detect(t, DetectOptions{Requester: RequesterPerson, Probe: true, IDs: []string{"acme-agent"}}), "acme-agent"); h.Code != CodeAmbiguousName || e.prober.count() != 0 {
		t.Fatalf("plugin nova = %s/%s, %d probes", h.State, h.Code, e.prober.count())
	}
}

// The name is compared as the launcher list compares it: without case, a
// Windows extension or a version suffix.
func TestAmbiguityNameForms(t *testing.T) {
	for _, cmd := range []string{"goose", "nova.cmd", "Goose.BAT", "goose2", "cline-1.2", `C:\bin\CORTEX.EXE`, "muse_v3"} {
		if !ambiguityOf(Layered{Definition: harnessdef.Definition{Command: cmd}}).Applies {
			t.Errorf("%s: not checked", cmd)
		}
	}
	for _, cmd := range []string{"goosey", "my-nova", "claude"} {
		if ambiguityOf(Layered{Definition: harnessdef.Definition{Command: cmd}}).Applies {
			t.Errorf("%s: checked", cmd)
		}
	}
}

func TestAmbiguityMatchRule(t *testing.T) {
	a := ambiguity{Applies: true, Pinned: "1.61.1"}
	zero := ambiguity{Applies: true, Pinned: "0.13.4"}
	for _, c := range []struct {
		a       ambiguity
		version string
		refuses bool
	}{
		{a, "1.0.0", false}, {a, "1.99.3-rc.1", false}, {a, "2.0.0", true}, {a, "", true},
		{zero, "0.13.0", false}, {zero, "0.14.0", true}, {zero, "1.13.0", true},
		{ambiguity{Applies: true}, "1.0.0", true},
		{ambiguity{}, "", false},
	} {
		if got := c.a.refuses(c.version); got != c.refuses {
			t.Errorf("%+v refuses(%q) = %v, want %v", c.a, c.version, got, c.refuses)
		}
	}
}
