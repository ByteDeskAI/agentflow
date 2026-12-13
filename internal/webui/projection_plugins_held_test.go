package webui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/plugin"
)

// P5.4: while the personal config.yml cannot be read, the plugins state
// says why every plugin write is held, including when the file could not be
// read from the host's first reload; once it reads again the reason clears.
func TestPluginsStateSaysWhyPluginsAreHeld(t *testing.T) {
	src, layers := pluginFixture()
	layers.SetErr(errors.New("yaml: line 3: did not find expected key\nsecond line"))
	host := plugin.NewHost(plugin.Options{Source: src, Layers: layers, Home: t.TempDir(), Bus: bus.New(bus.Options{})})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := host.Start(ctx); err == nil {
		t.Fatal("the host started with an unreadable personal layer")
	}
	defer host.Stop()
	rt := pluginsRuntime{host: host, source: src, layers: layers}

	st, err := pluginsStateOf(ctx, rt, "/repo")
	if err != nil {
		t.Fatalf("the state failed instead of saying why: %v", err)
	}
	if !strings.Contains(st.Held, "every plugin write is held") || !strings.Contains(st.Held, "did not find expected key") ||
		strings.Contains(st.Held, "second line") || len(st.Plugins) != 1 || st.Plugins[0].Enabled {
		t.Fatalf("held %q, plugins %+v", st.Held, st.Plugins)
	}

	// Before the host reloads, the projection's own read already answers.
	layers.SetErr(nil)
	if st, err = pluginsStateOf(ctx, rt, "/repo"); err != nil || st.Held != "" || !st.Plugins[0].Enabled {
		t.Fatalf("readable again: held %q, %v", st.Held, err)
	}
	layers.SetErr(errors.New("permission denied"))
	if st, _ = pluginsStateOf(ctx, rt, "/repo"); !strings.Contains(st.Held, "permission denied") {
		t.Fatalf("held %q", st.Held)
	}
	layers.SetErr(nil)
	if err := host.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if st, err = pluginsStateOf(ctx, rt, "/repo"); err != nil || st.Held != "" || host.ConfigProblem() != "" {
		t.Fatalf("after reload: held %q, host %q, %v", st.Held, host.ConfigProblem(), err)
	}
}
