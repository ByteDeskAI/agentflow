// Package config loads the repo's .agentflow/config.yml and the developer's ~/.agentflow/config.yml.
package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Level is an autonomy level for a class of actions.
type Level string

const (
	Suggest Level = "suggest"
	Confirm Level = "confirm"
	Auto    Level = "auto"
)

func (l Level) rank() int {
	switch l {
	case Suggest:
		return 0
	case Confirm:
		return 1
	case Auto:
		return 2
	}
	return 1
}

// Min returns the more restrictive of two levels. Unknown values count as confirm.
func Min(a, b Level) Level {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	if a.rank() <= b.rank() {
		return a
	}
	return b
}

// Autonomy holds levels for local and remote actions.
type Autonomy struct {
	Local   Level            `yaml:"local"`
	Remote  Level            `yaml:"remote"`
	Actions map[string]Level `yaml:"actions,omitempty"`

	defaultLocal, defaultRemote bool
}

// Repo is .agentflow/config.yml.
type Repo struct {
	Agentflow int `yaml:"agentflow"`
	// Providers holds the effective role selections populated by LoadRepo.
	Providers Providers `yaml:"-"`
	Update    struct {
		Channel    string `yaml:"channel"`
		Track      *int   `yaml:"track"`
		CheckEvery string `yaml:"check_every"`
		Pin        string `yaml:"pin"`
	} `yaml:"update"`
	Jira struct {
		Site     string   `yaml:"site"`
		Projects []string `yaml:"projects"`
	} `yaml:"jira"`
	Confluence struct {
		Site string `yaml:"site"`
	} `yaml:"confluence"`
	FlowMap string `yaml:"flow_map"`
	Commit  Commit `yaml:"commit"`
	Policy  struct {
		AllowAgentPromotion    bool           `yaml:"allow_agent_promotion,omitempty"`
		AllowAutoTicketCreate  bool           `yaml:"allow_auto_ticket_create,omitempty"`
		AllowAutoPRPublication bool           `yaml:"allow_auto_pr_publication,omitempty"`
		MaxAutonomy            Autonomy       `yaml:"max_autonomy"`
		MaxApprovalWindow      *time.Duration `yaml:"max_approval_window,omitempty"`
		ProtectedBranches      []string       `yaml:"protected_branches"`
		TestCmd                string         `yaml:"test_cmd"`
		LintCmd                string         `yaml:"lint_cmd"`
		// CoordinatorMerge lets an agent run `gh pr merge` for a PR whose base is not
		// main or master. The rest of the never-list still applies.
		CoordinatorMerge bool `yaml:"coordinator_merge,omitempty"`
	} `yaml:"policy"`
	Worktree Worktree `yaml:"worktree,omitempty"`
	// Plugins lets a repository turn installed plugins off for itself.
	Plugins RepoPlugins `yaml:"plugins,omitempty"`
	// AI holds the repository's tightening session keys (phase 7).
	AI RepoAI `yaml:"ai,omitempty"`

	legacyJiraSite, legacyConfluenceSite bool
}

// Commit holds commit message rules.
type Commit struct {
	Types         []string `yaml:"types"`
	SubjectMax    int      `yaml:"subject_max"`
	RequireKey    *bool    `yaml:"require_key"` // default true; false allows type(scope): or type: without a Jira key
	AITrailer     bool     `yaml:"ai_trailer"`
	BreakingPaths []string `yaml:"breaking_paths"`
}

// KeyRequired reports whether subjects must carry a Jira key (the default).
func (c Commit) KeyRequired() bool {
	return c.RequireKey == nil || *c.RequireKey
}

// User is ~/.agentflow/config.yml.
type User struct {
	Autonomy       Autonomy       `yaml:"autonomy"`
	ApprovalWindow *time.Duration `yaml:"approval_window,omitempty"`
	Update         struct {
		Auto *bool `yaml:"auto"`
	} `yaml:"update"`
	Atlassian struct {
		Email string `yaml:"email"`
	} `yaml:"atlassian"`
	// Init controls automatic `agentflow init` by the AI-client plugins in repos without
	// .agentflow/config.yml: auto (default), ask or off, for repos owned by Orgs.
	// Orgs has no default: with none listed, the plugins set nothing up.
	Init struct {
		Auto string   `yaml:"auto"`
		Orgs []string `yaml:"orgs"`
	} `yaml:"init"`
	Worktree UserWorktree `yaml:"worktree,omitempty"`
	// Plugins holds the installed plugins' enabled flags and settings, by
	// plugin ID. Only the personal layer enables a plugin.
	Plugins map[string]UserPlugin `yaml:"plugins,omitempty"`
	// AI configures ACP harness detection (phase 6). Only the personal
	// layer has it.
	AI UserAI `yaml:"ai,omitempty"`
	// Boundary holds deliberate exceptions to the repository boundary. Only
	// the personal layer has it (docs/repo-boundary.md).
	Boundary UserBoundary `yaml:"boundary,omitempty"`
	// Commit sets the commit identity per repository. Only the personal layer has it.
	Commit UserCommit `yaml:"commit,omitempty"`
}

// Worktree is the repository's worktree section: where `agentflow start --worktree`
// creates checkouts and which go.work it writes into them.
type Worktree struct {
	// Root holds <root>/<repo>/<branch>. Default ~/.worktrees.
	Root string `yaml:"root,omitempty"`
	// Base is the integration branch: `agentflow start` branches from
	// origin/<base> and `agentflow pr` proposes it. Empty means the remote's
	// default branch.
	Base   string  `yaml:"base,omitempty"`
	GoWork *GoWork `yaml:"go_work,omitempty"`
}

// worktreeBaseRe is the branch name form worktree.base accepts: plain path
// segments that cannot start with '-' or '.', so the value can never be read as
// a git option or reach outside refs/heads.
var worktreeBaseRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*(?:/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$`)

// ValidWorktreeBase reports whether b may be used as worktree.base.
func ValidWorktreeBase(b string) bool {
	// HEAD and refs/... would name git state other than a branch.
	return len(b) <= 200 && worktreeBaseRe.MatchString(b) && !strings.Contains(b, "..") &&
		!strings.HasSuffix(b, ".lock") && !strings.HasSuffix(b, ".") &&
		b != "HEAD" && !strings.HasPrefix(b, "refs/")
}

// GoWork describes the go.work written into each task worktree.
type GoWork struct {
	// Use lists module directories relative to the worktree root.
	Use []string `yaml:"use"`
	// Siblings maps a module path to a directory in another repository. The
	// go.work replaces the module with that repository's matching worktree, or
	// its primary checkout.
	Siblings map[string]GoWorkSibling `yaml:"siblings,omitempty"`
}

// GoWorkSibling names a module directory inside another repository.
type GoWorkSibling struct {
	Repo string `yaml:"repo"`
	Path string `yaml:"path"`
}

// UserWorktree is the personal worktree section in ~/.agentflow/config.yml.
type UserWorktree struct {
	// Root is used when the repository sets no worktree.root.
	Root string `yaml:"root,omitempty"`
	// Checkouts maps a repository name, or owner/name, to its primary checkout.
	// Default ~/GitHub/<repo>.
	Checkouts map[string]string `yaml:"checkouts,omitempty"`
	// CheckoutPatterns are tried in order after Checkouts, with {owner} and
	// {name} filled in. Default [~/GitHub/{name}].
	CheckoutPatterns []string `yaml:"checkout_patterns,omitempty"`
}

// Defaults applied when fields are missing.
var (
	DefaultTypes   = []string{"feat", "fix", "perf", "refactor", "docs", "test", "build", "ci", "chore", "revert"}
	DefaultFlowMap = "Helms-AI/agentflow@v0:flow-map.yml"
	// DefaultInitOrgs is empty: no GitHub owner is set up automatically until
	// the person lists it in init.orgs.
	DefaultInitOrgs   = []string{}
	DefaultProtected  = []string{"main", "master", "develop", "release/*"}
	DefaultCheckEvery = 6 * time.Hour
)

// LoadRepo reads project settings and definitions. Agentflow config takes precedence
// over the legacy directory while an existing checkout is being migrated.
func LoadRepo(root string) (*Repo, bool, error) {
	c, extra, configDir, found, err := loadRepoFile(root)
	if err != nil {
		return nil, found, err
	}
	return resolveRepo(c, extra, found, func(d *definitions, schemas map[string]roleSchema) error {
		return d.loadDir(LayerProject, filepath.Join(root, configDir, "providers"), configDir+"/providers", schemas)
	}, false)
}

// InspectRepo resolves a snapshot of the repository inputs against the current
// release and personal layers. A nil content represents an absent config.
// No candidate data is written to the working tree or used to call a provider.
func InspectRepo(content []byte, projectFiles map[string][]byte) (*Repo, bool, error) {
	c, extra, found, err := parseRepoFile(content)
	if err != nil {
		return nil, found, err
	}
	return resolveRepo(c, extra, found, func(d *definitions, schemas map[string]roleSchema) error {
		for _, name := range slices.Sorted(maps.Keys(projectFiles)) {
			src := Source{Layer: LayerProject, File: name}
			if err := d.add(src, projectFiles[name], schemas); err != nil {
				return &DefinitionError{Source: src, Err: err}
			}
			d.files = append(d.files, src)
		}
		return nil
	}, true)
}

func resolveRepo(c *Repo, extra map[string]yaml.Node, found bool, project definitionLoader, trace bool) (*Repo, bool, error) {
	providers, err := resolveProviders(c, extra, project, trace)
	var defErr *DefinitionError
	if errors.As(err, &defErr) {
		return nil, found, err
	}
	if err != nil {
		return nil, found, fmt.Errorf(".agentflow/config.yml: %w", err)
	}
	if c.Worktree.Base != "" && !ValidWorktreeBase(c.Worktree.Base) {
		return nil, found, fmt.Errorf(".agentflow/config.yml: worktree.base %q is not a branch name: use letters, digits, '.', '_', '-' and '/', not starting with '-' or '.'", c.Worktree.Base)
	}
	c.Providers = providers
	return c, found, nil
}

// AtlassianSite is the site that login and logout act on when none is given: the
// Jira task provider's, then jira.site, then the Confluence one. It is empty when
// the repository at root names none.
func AtlassianSite(root string) string {
	c, _, err := LoadRepo(root)
	if err != nil {
		// A provider definition that cannot be loaded must not stop a sign-in.
		if c, _, err = LoadRepoCore(root); err != nil {
			return ""
		}
	}
	if s, ok := c.Providers.TaskManagement.Settings.(*JiraSettings); ok && s.Site != "" {
		return s.Site
	}
	if c.Jira.Site != "" {
		return c.Jira.Site
	}
	if s, ok := c.Providers.KnowledgeBase.Settings.(*ConfluenceSettings); ok && s.Site != "" {
		return s.Site
	}
	return c.Confluence.Site
}

// LoadRepoCore reads repository policy, update and commit settings independently
// of optional provider files. Provider operations must use LoadRepo.
func LoadRepoCore(root string) (*Repo, bool, error) {
	c, _, _, found, err := loadRepoFile(root)
	return c, found, err
}

// ParseRepoCore reads repository policy, update and commit settings from a
// snapshot, such as the configuration committed on a PR's target base.
func ParseRepoCore(raw []byte) (*Repo, bool, error) {
	c, _, found, err := parseRepoFile(raw)
	return c, found, err
}

func loadRepoFile(root string) (*Repo, map[string]yaml.Node, string, bool, error) {
	configDir := ".agentflow"
	b, err := os.ReadFile(filepath.Join(root, configDir, "config.yml"))
	if errors.Is(err, os.ErrNotExist) {
		legacy := ".devflow"
		if legacyData, legacyErr := os.ReadFile(filepath.Join(root, legacy, "config.yml")); !errors.Is(legacyErr, os.ErrNotExist) {
			configDir, b, err = legacy, legacyData, legacyErr
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, configDir, false, err
	}
	c, extra, found, err := parseRepoFile(b)
	return c, extra, configDir, found, err
}

func parseRepoFile(b []byte) (*Repo, map[string]yaml.Node, bool, error) {
	var file struct {
		Repo  `yaml:",inline"`
		Extra map[string]yaml.Node `yaml:",inline"`
	}
	found := b != nil
	if found {
		if err := yaml.Unmarshal(b, &file); err != nil {
			return nil, nil, true, fmt.Errorf(".agentflow/config.yml: %w", err)
		}
	}
	c := &file.Repo
	if err := validateAutonomy(c.Policy.MaxAutonomy, "policy.max_autonomy", c.Policy.MaxApprovalWindow, "policy.max_approval_window"); err != nil {
		return nil, nil, found, fmt.Errorf(".agentflow/config.yml: %w", err)
	}
	c.legacyJiraSite = c.Jira.Site != ""
	c.legacyConfluenceSite = c.Confluence.Site != "" || c.legacyJiraSite
	c.applyDefaults()
	// The repo alone selects the task provider. Its commit convention must
	// remain available even when an unrelated definition cannot be loaded.
	if c.Commit.RequireKey == nil {
		var task struct {
			Provider string `yaml:"provider"`
		}
		if node, ok := file.Extra["task_management"]; !ok || node.Decode(&task) == nil {
			switch task.Provider {
			case "", "none", "github-issues", "asana":
				optional := false
				c.Commit.RequireKey = &optional
			}
		}
	}
	return c, file.Extra, found, nil
}

func (c *Repo) applyDefaults() {
	if len(c.Commit.Types) == 0 {
		c.Commit.Types = DefaultTypes
	}
	if c.Commit.SubjectMax == 0 {
		c.Commit.SubjectMax = 72
	}
	if c.Confluence.Site == "" {
		c.Confluence.Site = c.Jira.Site
	}
	if c.FlowMap == "" {
		c.FlowMap = DefaultFlowMap
	}
	if c.Update.Channel == "" {
		c.Update.Channel = "stable"
	}
	if len(c.Policy.ProtectedBranches) == 0 {
		c.Policy.ProtectedBranches = DefaultProtected
	}
	if c.Policy.MaxAutonomy.Local == "" {
		c.Policy.MaxAutonomy.defaultLocal = true
		c.Policy.MaxAutonomy.Local = Auto
	}
	if c.Policy.MaxAutonomy.Remote == "" {
		c.Policy.MaxAutonomy.defaultRemote = true
		c.Policy.MaxAutonomy.Remote = Auto
	}
}

// CheckEvery parses update.check_every, defaulting to 6h.
func (c *Repo) CheckEvery() time.Duration {
	if d, err := time.ParseDuration(c.Update.CheckEvery); err == nil && d > 0 {
		return d
	}
	return DefaultCheckEvery
}

// Home returns ~/.agentflow, creating it if needed.
func Home() (string, error) {
	dir, err := HomeDir()
	if err != nil {
		return "", err
	}
	return dir, os.MkdirAll(dir, 0o700)
}

// LoadUser reads ~/.agentflow/config.yml, defaulting autonomy to confirm.
func LoadUser() (*User, error) {
	u := &User{}
	dir, err := Home()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.yml"))
	if err == nil {
		if err := yaml.Unmarshal(b, u); err != nil {
			return nil, fmt.Errorf("~/.agentflow/config.yml: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := validateAutonomy(u.Autonomy, "autonomy", u.ApprovalWindow, "approval_window"); err != nil {
		return nil, fmt.Errorf("~/.agentflow/config.yml: %w", err)
	}
	if err := ValidateAI(u.AI); err != nil {
		return nil, fmt.Errorf("~/.agentflow/config.yml: %w", err)
	}
	if err := ValidateBoundary(u.Boundary); err != nil {
		return nil, fmt.Errorf("~/.agentflow/config.yml: %w", err)
	}
	if err := ValidateCommitAuthors(u.Commit); err != nil {
		return nil, fmt.Errorf("~/.agentflow/config.yml: %w", err)
	}
	if u.Autonomy.Local == "" {
		u.Autonomy.defaultLocal = true
		u.Autonomy.Local = Confirm
	}
	if u.Autonomy.Remote == "" {
		u.Autonomy.defaultRemote = true
		u.Autonomy.Remote = Confirm
	}
	if u.Init.Auto == "" {
		u.Init.Auto = "auto"
	}
	if len(u.Init.Orgs) == 0 {
		u.Init.Orgs = DefaultInitOrgs
	}
	return u, nil
}

// SaveUser writes ~/.agentflow/config.yml.
func SaveUser(u *User) error {
	if err := validateAutonomy(u.Autonomy, "autonomy", u.ApprovalWindow, "approval_window"); err != nil {
		return fmt.Errorf("~/.agentflow/config.yml: %w", err)
	}
	dir, err := Home()
	if err != nil {
		return err
	}
	b, err := yaml.Marshal(u)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "config.yml"), b, 0o600)
}

// Effective returns the developer's autonomy capped by the repo maximum.
func Effective(u *User, r *Repo) Autonomy {
	return Autonomy{
		Local:  Min(u.Autonomy.Local, r.Policy.MaxAutonomy.Local),
		Remote: Min(u.Autonomy.Remote, r.Policy.MaxAutonomy.Remote),
	}
}
