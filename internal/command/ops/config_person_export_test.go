package ops

import "github.com/Helms-AI/agentflow/internal/webui"

// ConsoleSettingsForTest is the console's settings backend, for the external
// tests.
var ConsoleSettingsForTest webui.SettingsBackend = consoleSettings{}
