package plugin

import (
	"testing"

	"github.com/Helms-AI/agentflow/internal/bus"
)

// A host without a bus publishes nothing and does not panic.
func TestPublishGlobalWithoutABus(t *testing.T) {
	h := &Host{}
	h.publishGlobal(bus.TypePluginLifecycleChanged, map[string]string{"plugin": "demo"})
}
