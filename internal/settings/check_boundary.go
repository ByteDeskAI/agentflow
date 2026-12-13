package settings

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Helms-AI/agentflow/internal/config"
)

// boundaryPolicy is the personal boundary and commit identity state:
// boundary.allow, boundary.fetch_is_read, worktree.checkout_patterns and
// commit.authors.
type boundaryPolicy struct {
	allow       []config.BoundaryAllow
	fetchIsRead bool
	patterns    []string
	authors     []config.CommitAuthor
}

func boundaryPolicyOf(u *config.User) boundaryPolicy {
	return boundaryPolicy{allow: u.Boundary.Allow, fetchIsRead: u.Boundary.FetchIsRead,
		patterns: u.Worktree.CheckoutPatterns, authors: u.Commit.Authors}
}

// boundaryLoosening says how going from a to b loosens the boundary or the
// commit identity, or "".
func boundaryLoosening(a, b boundaryPolicy) string {
	for _, e := range b.allow {
		if !slices.ContainsFunc(a.allow, func(o config.BoundaryAllow) bool { return sameAllow(o, e) }) {
			until := "with no expiry date"
			if e.Expires != "" {
				until = "until " + e.Expires
			}
			return fmt.Sprintf("Lets sessions in %s change %s (%s) %s.", e.From, e.To, strings.Join(e.Actions, ", "), until)
		}
	}
	if b.fetchIsRead && !a.fetchIsRead {
		return "Lets sessions run git fetch in other repositories."
	}
	for _, p := range b.patterns {
		if !slices.Contains(a.patterns, p) {
			return fmt.Sprintf("Adds %s to the folders where a delegation may find a repository to write to.", p)
		}
	}
	for _, old := range a.authors {
		i := slices.IndexFunc(b.authors, func(n config.CommitAuthor) bool { return n.Match == old.Match })
		if i < 0 {
			return fmt.Sprintf("Stops checking the commit identity in %s.", old.Match)
		}
		for _, f := range old.ForbidEmails {
			if !slices.Contains(b.authors[i].ForbidEmails, f) {
				return fmt.Sprintf("Stops refusing commits with the e-mail %s in %s.", f, old.Match)
			}
		}
	}
	return ""
}

func sameAllow(a, b config.BoundaryAllow) bool {
	return strings.EqualFold(a.From, b.From) && strings.EqualFold(a.To, b.To) && a.Expires == b.Expires &&
		!slices.ContainsFunc(b.Actions, func(c string) bool { return !slices.Contains(a.Actions, c) }) &&
		(a.Expires != "" || b.Expires == "")
}

var (
	boundaryKeys = []string{"boundary"}
	authorsKeys  = []string{"commit", "authors"}
)

// boundaryLink checks the personal boundary and commit identity sections as
// config.LoadUser does, so that a saved file still loads.
func boundaryLink(c *check) {
	for _, e := range c.live() {
		if e.next == ([2]string{}) || e.Op == OpUnset || e.layer != config.FieldPersonal {
			continue
		}
		if !hasPrefix(e.keys, boundaryKeys) && !hasPrefix(e.keys, authorsKeys) && !slices.Equal(e.keys, authorsKeys[:1]) {
			continue
		}
		u, err := parseUser(e.next[0])
		if err != nil {
			continue // filesLink reports a file that does not load
		}
		if err := config.ValidateBoundary(u.Boundary); err != nil {
			c.add(SeverityError, e, CodeConfig, sentence(err.Error()))
		} else if err := config.ValidateCommitAuthors(u.Commit); err != nil {
			c.add(SeverityError, e, CodeConfig, sentence(err.Error()))
		}
	}
}
