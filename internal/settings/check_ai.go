package settings

import (
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/harness"
	"github.com/Helms-AI/agentflow/internal/harness/acpregistry"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
)

// CodeAI: a session setting the code would refuse (ADR "Phase 7
// configuration keys"): a rule with an unknown kind or decision, a glob that
// does not compile, an allow for a person-only tool kind, a bad mode, a
// repository path pattern that leaves the worktree, or a limit outside its
// range. It is an error in the Save review.
const CodeAI = "ai"

var (
	aiSessionsKeys    = []string{"ai", "sessions"}
	aiRulesKeys       = []string{"ai", "permissions", "rules"}
	aiModesKeys       = []string{"ai", "sessions", "modes"}
	aiRepoPermissions = []string{"ai", "permissions"}
	aiFeaturesKeys    = []string{"ai", "features"}
	aiDraftsKeys      = []string{"ai", "drafts"}
	// Phase 9.
	aiReviewKeys      = []string{"ai", "features", "review"}
	aiCompareKeys     = []string{"ai", "compare"}
	worktreeCheckouts = []string{"worktree", "checkouts"}
)

// maxModeLen bounds a session mode ID (the agent's own word).
const maxModeLen = 128

func hasPrefix(keys, prefix []string) bool {
	return len(keys) >= len(prefix) && slices.Equal(keys[:len(prefix)], prefix)
}

// aiLink checks every session edit in its layer file as it is after the
// edit: personal ai.sessions and ai.permissions.rules through
// config.ValidateAI and config.ValidateAIRule, modes by harness ID and mode
// text, and the repository's path patterns.
func aiLink(c *check) {
	for _, e := range c.live() {
		if e.next == ([2]string{}) || e.Op == OpUnset {
			continue
		}
		switch {
		case e.layer == config.FieldPersonal && (hasPrefix(e.keys, aiSessionsKeys) || hasPrefix(e.keys, aiRulesKeys) || slices.Equal(e.keys, aiRulesKeys[:2])):
			u, err := parseUser(e.next[0])
			if err != nil {
				continue // filesLink reports a file that does not load
			}
			if msg := aiPersonalProblem(u.AI, e.keys); msg != "" {
				c.add(SeverityError, e, CodeAI, msg)
			}
		case e.layer == config.FieldPersonal && (hasPrefix(e.keys, aiFeaturesKeys) || hasPrefix(e.keys, aiDraftsKeys) || slices.Equal(e.keys, aiFeaturesKeys[:1])):
			u, err := parseUser(e.next[0])
			if err != nil {
				continue
			}
			if err := config.ValidateAI(config.UserAI{Drafts: u.AI.Drafts, Features: config.UserAIFeatures{Review: u.AI.Features.Review}}); err != nil {
				c.add(SeverityError, e, CodeAI, sentence(err.Error()))
				continue
			}
			severity, msg := aiFeatureProblem(u.AI, e.keys)
			if msg == "" {
				severity, msg = aiReviewProblem(u.AI, e.keys)
			}
			if msg == "" && len(e.keys) == 1 { // the whole ai section
				severity, msg = SeverityError, aiCompareProblem(u.AI)
			}
			if msg != "" {
				c.add(severity, e, CodeAI, msg)
			}
		case e.layer == config.FieldPersonal && (hasPrefix(e.keys, aiCompareKeys) || slices.Equal(e.keys, aiCompareKeys[:1])):
			u, err := parseUser(e.next[0])
			if err != nil {
				continue
			}
			if msg := aiCompareProblem(u.AI); msg != "" {
				c.add(SeverityError, e, CodeAI, msg)
			}
		case e.layer == config.FieldPersonal && (hasPrefix(e.keys, worktreeCheckouts) || slices.Equal(e.keys, worktreeCheckouts[:1])):
			u, err := parseUser(e.next[0])
			if err != nil {
				continue
			}
			if msg := checkoutsProblem(u.Worktree.Checkouts); msg != "" {
				c.add(SeverityError, e, CodeAI, msg)
			}
		case e.layer == config.FieldRepo && hasPrefix(e.keys, aiRepoPermissions):
			repo, _, err := config.ParseRepoCore([]byte(e.next[1]))
			if err != nil || repo == nil {
				continue
			}
			if msg := aiRepoProblem(repo.AI); msg != "" {
				c.add(SeverityError, e, CodeAI, msg)
			}
		}
	}
}

func aiPersonalProblem(a config.UserAI, keys []string) string {
	if err := config.ValidateAI(config.UserAI{Sessions: a.Sessions, Permissions: a.Permissions}); err != nil {
		return sentence(err.Error())
	}
	if hasPrefix(keys, aiRulesKeys) || slices.Equal(keys, aiRulesKeys[:2]) {
		names := make([]string, 0, len(a.Permissions.Rules))
		for name := range a.Permissions.Rules {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if !ruleName(name) {
				return "A session permission rule name may use letters, digits, dots, underscores and hyphens only."
			}
			if err := config.ValidateAIRule(name, a.Permissions.Rules[name]); err != nil {
				return sentence(err.Error())
			}
		}
	}
	if hasPrefix(keys, aiModesKeys) || slices.Equal(keys, aiSessionsKeys) {
		ids := make([]string, 0, len(a.Sessions.Modes))
		for id := range a.Sessions.Modes {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			if harnessdef.SafeID(id) != id {
				return "A session mode is set for a harness ID that is not valid."
			}
			if !modeID(a.Sessions.Modes[id]) {
				return fmt.Sprintf("The session mode for %s must be 1 to %d characters with no spaces or control characters.", id, maxModeLen)
			}
		}
	}
	return ""
}

// aiFeatureProblem checks the draft feature harness IDs an edit touches
// (ADR "Phase 8 configuration keys"): an ID that breaks the phase 6 ID
// rule is an error; an ID with no definition in any layer, or one in
// ai.harnesses.disabled, is a warning, since the harness may be installed
// or turned on later. A message never quotes an invalid ID.
func aiFeatureProblem(a config.UserAI, keys []string) (Severity, string) {
	ids := a.Features.IDs()
	if len(keys) > len(aiFeaturesKeys) && hasPrefix(keys, aiFeaturesKeys) {
		if !slices.Contains(ids, keys[len(aiFeaturesKeys)]) {
			return "", ""
		}
		ids = []string{keys[len(aiFeaturesKeys)]}
	} else if !hasPrefix(keys, aiFeaturesKeys) && !slices.Equal(keys, aiFeaturesKeys[:1]) {
		return "", ""
	}
	var known map[string]bool
	for _, id := range ids {
		h := a.Features.Harness(id)
		if h == "" {
			continue
		}
		if harnessdef.SafeID(h) != h {
			return SeverityError, fmt.Sprintf("The harness for %s drafts is not a valid harness ID: use lowercase letters, digits and hyphens.", id)
		}
		if slices.Contains(a.Harnesses.Disabled, h) {
			return SeverityWarning, fmt.Sprintf("The harness %s for %s drafts is turned off in ai.harnesses.disabled, so those drafts are refused until you turn it on.", h, id)
		}
		if known == nil {
			known = knownHarnesses(a)
		}
		if !known[h] {
			return SeverityWarning, fmt.Sprintf("No harness definition is called %s yet, so %s drafts are refused until one is installed or added.", h, id)
		}
	}
	return "", ""
}

// aiReviewProblem checks the review harness list when an edit touches it
// (ADR "Phase 9 configuration keys"): an ID that breaks the phase 6 ID rule
// is an error; one no definition names, or one turned off, is a warning,
// as for a draft feature.
func aiReviewProblem(a config.UserAI, keys []string) (Severity, string) {
	if !hasPrefix(keys, aiReviewKeys) && !hasPrefix(aiReviewKeys, keys) {
		return "", ""
	}
	var known map[string]bool
	for _, h := range a.Features.Review.Harnesses {
		if harnessdef.SafeID(h) != h {
			return SeverityError, "A harness for second opinions is not a valid harness ID: use lowercase letters, digits and hyphens."
		}
		if slices.Contains(a.Harnesses.Disabled, h) {
			return SeverityWarning, fmt.Sprintf("The harness %s for second opinions is turned off in ai.harnesses.disabled, so reviews with it are refused until you turn it on.", h)
		}
		if known == nil {
			known = knownHarnesses(a)
		}
		if !known[h] {
			return SeverityWarning, fmt.Sprintf("No harness definition is called %s yet, so reviews with it are refused until one is installed or added.", h)
		}
	}
	return "", ""
}

// aiCompareProblem checks the compare keys: their limits, and a test
// command that splits into at least one word with no shell metacharacter
// or line break.
func aiCompareProblem(a config.UserAI) string {
	if err := config.ValidateAI(config.UserAI{Compare: a.Compare}); err != nil {
		return sentence(err.Error())
	}
	if a.Compare.TestCommand == "" {
		return ""
	}
	if _, err := config.AICompareTestWords(a.Compare.TestCommand); err != nil {
		return sentence(err.Error())
	}
	return ""
}

// checkoutsProblem checks worktree.checkouts: every path is absolute
// after ~ expansion, since a listed repository is one agentflow may write
// a delegation into.
func checkoutsProblem(checkouts map[string]string) string {
	for _, name := range slices.Sorted(maps.Keys(checkouts)) {
		p := checkouts[name]
		if p == "~" || strings.HasPrefix(p, "~/") || filepath.IsAbs(p) {
			continue
		}
		return fmt.Sprintf("The primary checkout of %s must be an absolute path or start with ~/.", name)
	}
	return ""
}

// knownHarnesses is every harness ID a definition layer names: the pinned
// registry, agentflow's overlay and the person's overrides. Plugin
// harnesses are not counted: an ID only a plugin adds gives a warning.
func knownHarnesses(a config.UserAI) map[string]bool {
	known := map[string]bool{}
	if cat, err := acpregistry.Load(); err == nil && cat != nil {
		for _, e := range cat.Entries {
			known[e.ID] = true
		}
	}
	if overlay, err := harness.LoadOverlay(); err == nil {
		for id := range overlay {
			known[id] = true
		}
	}
	for id := range a.Harnesses.Overrides {
		known[id] = true
	}
	return known
}

func aiRepoProblem(a config.RepoAI) string {
	for _, list := range []struct {
		name  string
		items []string
	}{{"ai.permissions.ask", a.Permissions.Ask}, {"ai.permissions.deny", a.Permissions.Deny}} {
		if len(list.items) > config.MaxAIRepoPaths {
			return fmt.Sprintf("%s holds at most %d patterns.", list.name, config.MaxAIRepoPaths)
		}
		for _, p := range list.items {
			if msg := repoPattern(p); msg != "" {
				return list.name + ": " + msg
			}
		}
	}
	return ""
}

// repoPattern checks one worktree-relative slash glob.
func repoPattern(p string) string {
	if p == "" || strings.ContainsAny(p, "\\\x00") || strings.HasPrefix(p, "/") {
		return "a pattern is a worktree-relative path with / between folders."
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." || part == "." {
			return "a pattern may not contain . or .. folders."
		}
		if part != "**" {
			if _, err := path.Match(part, ""); err != nil {
				return "a pattern is not a valid glob."
			}
		}
	}
	return ""
}

func ruleName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		ok := r == '.' || r == '_' || r == '-' || r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r))
		if !ok {
			return false
		}
	}
	return true
}

func modeID(s string) bool {
	if s == "" || len(s) > maxModeLen {
		return false
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == unicode.ReplacementChar {
			return false
		}
	}
	return true
}

func sentence(s string) string {
	return "This session setting is not valid: " + strings.TrimSuffix(s, ".") + "."
}

// aiPolicy is the part of policyState the session keys add (ADR "Phase 7
// configuration keys", Loosens column), on effective values.
type aiPolicy struct {
	agentStart, agentflowMCP bool
	home, unasked            string
	maxRunning               int
	maxDuration              time.Duration
	// Phase 10A: the time a session stays open between turns, and its turns.
	stay              time.Duration
	maxTurns          int
	rules             map[string]config.AIRule
	repoDisabled      bool
	repoAsk, repoDeny []string
	// Phase 8: each draft feature's harness, and the draft time limit.
	features      map[string]string
	draftDuration time.Duration
	// Phase 10B: whether CI triage sends job log tails.
	ciLogs bool
	// Phase 9: the review harnesses, the compare test command and time
	// limit, and the primary checkouts (delegation targets).
	reviewHarnesses []string
	testCommand     string
	testTimeout     time.Duration
	checkouts       map[string]string
}

func aiPolicyOf(user *config.User, repo *config.Repo) aiPolicy {
	s := user.AI.Sessions
	return aiPolicy{
		agentStart: s.AgentStartOn(), agentflowMCP: s.AgentflowMCPOn(),
		home: s.EffectiveHome(), unasked: s.EffectiveUnasked(),
		maxRunning: s.EffectiveMaxRunning(), maxDuration: s.EffectiveMaxDuration(),
		stay: s.EffectiveStay(), maxTurns: s.EffectiveMaxTurns(),
		rules:        user.AI.Permissions.Rules,
		repoDisabled: repo.AI.Sessions.Disabled,
		repoAsk:      repo.AI.Permissions.Ask, repoDeny: repo.AI.Permissions.Deny,
		features:        aiFeaturesOf(user.AI.Features),
		draftDuration:   user.AI.Drafts.EffectiveMaxDuration(),
		ciLogs:          user.AI.Features.CI.LogsOn(),
		reviewHarnesses: user.AI.Features.Review.Harnesses,
		testCommand:     user.AI.Compare.TestCommand,
		testTimeout:     user.AI.Compare.EffectiveTestTimeout(),
		checkouts:       user.Worktree.Checkouts,
	}
}

func aiFeaturesOf(f config.UserAIFeatures) map[string]string {
	out := map[string]string{}
	for _, id := range f.IDs() {
		out[id] = f.Harness(id)
	}
	return out
}

// aiPhase9Loosening says how going from a to b loosens the phase 9 keys
// (ADR "Phase 9 configuration keys", Loosens column), or "".
func aiPhase9Loosening(a, b aiPolicy) string {
	for _, h := range b.reviewHarnesses {
		if !slices.Contains(a.reviewHarnesses, h) {
			return fmt.Sprintf("Lets second opinions send your branch's changes to the harness %s and its model provider.", h)
		}
	}
	switch {
	case b.testCommand != "" && a.testCommand == "":
		return "Sets a test command that compares you confirm run, without a shell, on code a model wrote."
	case b.testCommand != "" && b.testCommand != a.testCommand:
		return "Changes the test command that compares you confirm run, without a shell, on code a model wrote."
	case b.testTimeout > a.testTimeout:
		return fmt.Sprintf("Lets a compare's tests run for %s instead of %s in each worktree.", shortDuration(b.testTimeout), shortDuration(a.testTimeout))
	}
	for _, name := range slices.Sorted(maps.Keys(b.checkouts)) {
		switch old, ok := a.checkouts[name]; {
		case !ok:
			return fmt.Sprintf("Lists %s as a repository that a delegation may add a new worktree and branch to.", name)
		case old != b.checkouts[name]:
			return fmt.Sprintf("Changes the checkout of %s, a repository that a delegation may add a new worktree and branch to.", name)
		}
	}
	return ""
}

// aiLoosening says how going from a to b loosens the session policy, or "".
func aiLoosening(a, b aiPolicy) string {
	switch {
	case b.agentStart && !a.agentStart:
		return "Lets agents start ACP sessions again, each after your confirmation."
	case b.home == config.AISessionHomeReal && a.home != config.AISessionHomeReal:
		return "Gives session harnesses your real home folder, with your sign-ins and credentials."
	case b.maxRunning > a.maxRunning:
		return fmt.Sprintf("Lets %d sessions run at once instead of %d.", b.maxRunning, a.maxRunning)
	case b.maxDuration > a.maxDuration:
		return fmt.Sprintf("Lets a session run for %s instead of %s.", shortDuration(b.maxDuration), shortDuration(a.maxDuration))
	case b.stay > a.stay:
		return fmt.Sprintf("Keeps a session's harness running for %s between turns instead of %s.", shortDuration(b.stay), shortDuration(a.stay))
	case b.maxTurns > a.maxTurns:
		return fmt.Sprintf("Lets a session run %d turns instead of %d.", b.maxTurns, a.maxTurns)
	case b.unasked == config.AIUnaskedWarn && a.unasked != config.AIUnaskedWarn:
		return "Keeps a session running when its harness edits, runs or fetches something in the worktree without asking."
	case b.agentflowMCP && !a.agentflowMCP:
		return "Passes agentflow's read-only tools to session harnesses."
	}
	for _, name := range slices.Sorted(maps.Keys(b.rules)) {
		r := b.rules[name]
		if r.Decision == config.AIDecisionAllow && a.rules[name] != r {
			return fmt.Sprintf("Adds the session rule %s, which allows %s requests matching %s without asking.", name, r.Kind, r.Match)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.rules)) {
		r := a.rules[name]
		if r.Decision != config.AIDecisionDeny && r.Decision != config.AIDecisionAsk {
			continue
		}
		if b.rules[name] != r {
			return fmt.Sprintf("Removes or changes the session rule %s, which made matching %s requests %s.", name, r.Kind, r.Decision)
		}
	}
	// Setting or changing a feature's harness turns on, or redirects,
	// sending repository and task text to a model provider.
	for _, id := range (config.UserAIFeatures{}).IDs() {
		switch h := b.features[id]; {
		case h == "" || h == a.features[id]:
		case a.features[id] == "":
			return fmt.Sprintf("Turns on %s drafts: they send the listed repository and task text to the harness %s and its model provider.", id, h)
		default:
			return fmt.Sprintf("Sends %s drafts to the harness %s instead of %s, and so to its model provider.", id, h, a.features[id])
		}
	}
	if b.ciLogs && !a.ciLogs {
		return "Sends the last 32 KiB of up to three failed GitHub Actions job logs to the CI triage harness."
	}
	if b.draftDuration > a.draftDuration {
		return fmt.Sprintf("Lets a draft run for %s instead of %s.", shortDuration(b.draftDuration), shortDuration(a.draftDuration))
	}
	if msg := aiPhase9Loosening(a, b); msg != "" {
		return msg
	}
	if a.repoDisabled && !b.repoDisabled {
		return "Lets sessions start in this repository again."
	}
	for _, p := range a.repoAsk {
		if !slices.Contains(b.repoAsk, p) {
			return fmt.Sprintf("Stops always asking for session requests on %s.", p)
		}
	}
	for _, p := range a.repoDeny {
		if !slices.Contains(b.repoDeny, p) {
			return fmt.Sprintf("Stops denying session requests on %s.", p)
		}
	}
	return ""
}
