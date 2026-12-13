package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/boundary"
	"github.com/Helms-AI/agentflow/internal/config"
)

// SessionScope returns the session's home repository (as the pre-bash hook
// finds it) and the personal boundary.allow entries that apply to it now.
// Like the hooks, it reads them from the account's own ~/.agentflow only.
func (a *App) SessionScope(ctx context.Context) (boundary.Repo, []config.BoundaryAllow) {
	home, ok := boundary.SessionHome(ctx, a.Repo.Dir)
	if !ok {
		return home, nil
	}
	u := AccountUser()
	if home.Slug == "" {
		// Only from "*" entries can match a home without a GitHub origin.
		return home, starOnly(config.ActiveAllowances(u, "", time.Now()))
	}
	return home, config.ActiveAllowances(u, home.Slug, time.Now())
}

// AccountUser is the personal configuration of the account's own home, or
// nil; tests replace it.
var AccountUser = func() *config.User {
	u, err := config.LoadAccountUser()
	if err != nil {
		return nil
	}
	return u
}

func starOnly(in []config.BoundaryAllow) []config.BoundaryAllow {
	var out []config.BoundaryAllow
	for _, e := range in {
		if e.From == "*" {
			out = append(out, e)
		}
	}
	return out
}

// ScopeText is the line agentflow context and the session-start hook print
// when allowances apply.
func ScopeText(home boundary.Repo, allow []config.BoundaryAllow) string {
	parts := make([]string, 0, len(allow))
	for _, e := range allow {
		until := "no expiry"
		if e.Expires != "" {
			until = "until " + e.Expires
		}
		parts = append(parts, fmt.Sprintf("%s (%s, %s)", e.To, strings.Join(e.Actions, ", "), until))
	}
	return fmt.Sprintf("agentflow · this session's home is %s. boundary.allow also lets it change: %s. "+
		"Each target's committed policy still decides merges and protected branches.\n", home.Label(), strings.Join(parts, "; "))
}

// BoundaryPolicy is what agentflow policy explain boundary returns.
type BoundaryPolicy struct {
	Home        string              `json:"home"`
	FetchIsRead bool                `json:"fetch_is_read"`
	Allowances  []BoundaryAllowance `json:"allowances"`
	Classes     map[string]string   `json:"classes"`
	Notes       []string            `json:"notes"`
}

// BoundaryAllowance is one boundary.allow entry and whether it applies to
// this session now.
type BoundaryAllowance struct {
	config.BoundaryAllow
	Active      bool `json:"active"`
	Expired     bool `json:"expired"`
	AppliesHere bool `json:"applies_here"`
}

// BoundaryExplain lists the personal boundary settings and how they apply
// to this session.
func (a *App) BoundaryExplain(ctx context.Context) *BoundaryPolicy {
	home, active := a.SessionScope(ctx)
	p := &BoundaryPolicy{Home: home.Label(), Allowances: []BoundaryAllowance{},
		Classes: map[string]string{
			config.BoundaryLocal:   "git fetch and worktree add/remove in the target; other git writes only in one of its linked worktrees",
			config.BoundaryRemote:  "git push of branches and gh writes such as pr create, pr comment and pr merge",
			config.BoundaryRelease: "gh release, tag pushes and the releases API",
		},
		Notes: []string{
			"Only ~/.agentflow/config.yml can hold boundary settings; a repository's configuration never widens another's boundary.",
			"The target's never-list, protected branches and policy.coordinator_merge are read from the configuration committed on its default branch.",
			"Repository administration (settings, secrets, rulesets, branch protection, git config, API merges and ref writes, --admin) is never allowed.",
			"A remote or release command into another repository must be the only command on its line.",
			"Every allowed command is written to ~/.agentflow/audit.log with the home, target and class.",
		}}
	if u := AccountUser(); u != nil {
		p.FetchIsRead = u.Boundary.FetchIsRead
		now := time.Now()
		for _, e := range u.Boundary.Allow {
			here := false
			for _, x := range active {
				if x.From == e.From && x.To == e.To && x.Expires == e.Expires {
					here = true
				}
			}
			p.Allowances = append(p.Allowances, BoundaryAllowance{BoundaryAllow: e, Active: !e.Expired(now), Expired: e.Expired(now), AppliesHere: here})
		}
	}
	return p
}

// PolicyExplainAction is PolicyExplain, or BoundaryExplain for the action
// "boundary".
func (a *App) PolicyExplainAction(ctx context.Context, action string) (any, error) {
	if action == "boundary" {
		return a.BoundaryExplain(ctx), nil
	}
	return a.PolicyExplain(ctx, action)
}
