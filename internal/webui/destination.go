package webui

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Helms-AI/agentflow/internal/config"
)

// Destination is a screen in the current worktree's console.
type Destination struct {
	Screen string `json:"screen,omitempty" jsonschema:"Console screen: overview, settings, providers (default for chat), autonomy, plugins, harnesses, ai (AI sessions), or configuration (the flow editor). Another name opens the overview with a note."`
	Role   string `json:"role,omitempty" jsonschema:"Optional role to select on the providers screen: code_hosting, task_management, knowledge_base, devops.checks, devops.deployments, devops.releases, secops, or notifications."`
}

func (d Destination) Normalize(defaultScreen string) (Destination, error) {
	if d.Screen == "" {
		d.Screen = defaultScreen
		if d.Role != "" {
			d.Screen = "providers"
		}
	}
	// A name the console does not have is kept: the console opens its
	// overview and says so (Note). Only its form is checked, because it is
	// put in the launch link and shown on the page.
	if !screenName.MatchString(d.Screen) {
		return Destination{}, errors.New("choose a screen: " + strings.Join(Screens, ", "))
	}
	if d.Role != "" {
		if d.Screen != "providers" {
			return Destination{}, errors.New("a provider role requires the providers screen")
		}
		if !slices.Contains(config.ProviderRoles, d.Role) {
			return Destination{}, fmt.Errorf("choose a provider role: %s", strings.Join(config.ProviderRoles, ", "))
		}
	}
	return d, nil
}

// Screens are the console's screens by the name a launch takes. The React
// console keeps the same list (console/src/console/host.ts, SCREENS).
var Screens = []string{"overview", "settings", "providers", "autonomy", "plugins", "harnesses", "ai", "configuration"}

var screenName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// Note says what the console does with a screen name it does not have,
// such as a screen of an earlier console. It is empty for a known screen.
func (d Destination) Note() string {
	if d.Screen == "" || slices.Contains(Screens, d.Screen) {
		return ""
	}
	return fmt.Sprintf("The console has no screen named %q. It opens the overview instead. Screens: %s.", d.Screen, strings.Join(Screens, ", "))
}

// Fragment returns the destination fields to include in a one-time launch link.
func (d Destination) Fragment() string {
	fields := url.Values{"screen": {d.Screen}}
	if d.Role != "" {
		fields.Set("role", d.Role)
	}
	return fields.Encode()
}

func (d Destination) command() string {
	cmd := "agentflow ui --screen " + d.Screen
	if d.Role != "" {
		cmd += " --role " + d.Role
	}
	return cmd
}
