package boundary

import (
	"strings"
	"testing"
)

// allowAll lets every allowable crossing into other through; linked says
// whether the target folder is a linked worktree (/w/... is).
func allowAll(c *Checker, classes ...string) *Checker {
	c.Allow = func(x Crossing) bool {
		if x.Target.Slug != other.Slug {
			return false
		}
		for _, cl := range classes {
			if cl == x.Class {
				return true
			}
		}
		return false
	}
	c.Linked = func(dir string) bool { return strings.HasPrefix(dir, "/w/") }
	return c
}

// Without an allowance every command refused before is still refused, and
// the refusal names the setting that would allow it.
func TestDefaultRefusesAndNamesTheSetting(t *testing.T) {
	for cmd, class := range map[string]string{
		"git -C /h/agentflow fetch -q":                          ClassLocal,
		"git -C /h/agentflow worktree add /w/agentflow/x":       ClassLocal,
		"git -C /w/agentflow/x commit -m 'feat: x'":             ClassLocal,
		"git -C /w/agentflow/x push origin x":                   ClassRemote,
		"git -C /w/agentflow/x push origin --tags":              ClassRelease,
		"gh pr merge 5 -R helms-ai/agentflow":                   ClassRemote,
		"gh pr create -R helms-ai/agentflow --title x":          ClassRemote,
		"gh release create v1 -R helms-ai/agentflow":            ClassRelease,
		"gh api -X POST repos/helms-ai/agentflow/issues -f t=x": ClassRemote,
	} {
		r := checker().Check(cmd)
		if r == nil {
			t.Errorf("%q: allowed without an allowance", cmd)
			continue
		}
		if r.Class != class {
			t.Errorf("%q: class %q, want %q", cmd, r.Class, class)
		}
		want := "boundary.allow entry with from: helms-ai/agent-commander, to: helms-ai/agentflow and actions: [" + class + "]"
		if !strings.Contains(r.Message(), want) {
			t.Errorf("%q: message does not name the setting:\n%s", cmd, r.Message())
		}
	}
}

func TestAllowanceLetsItsClassesThrough(t *testing.T) {
	for _, tc := range []struct {
		cmd     string
		classes []string
		allowed bool
	}{
		{"git -C /h/agentflow fetch -q", []string{ClassLocal}, true},
		{"git -C /h/agentflow worktree add /w/agentflow/x -b x origin/develop", []string{ClassLocal}, true},
		{"git -C /w/agentflow/x commit -m 'feat: x'", []string{ClassLocal}, true},
		{"cd /w/agentflow/x && git add . && git commit -m 'feat: x'", []string{ClassLocal}, true},
		// local writes in the target's primary checkout stay refused
		{"git -C /h/agentflow commit -m 'feat: x'", []string{ClassLocal}, false},
		{"git -C /h/agentflow reset --hard", []string{ClassLocal}, false},
		{"git -C /h/agentflow checkout main", []string{ClassLocal}, false},
		// each class must be listed
		{"git -C /w/agentflow/x push origin x", []string{ClassLocal}, false},
		{"git -C /w/agentflow/x push origin x", []string{ClassRemote}, true},
		{"git -C /w/agentflow/x push origin --tags", []string{ClassRemote}, false},
		{"git -C /w/agentflow/x push origin refs/tags/v1", []string{ClassRemote}, false},
		{"git -C /w/agentflow/x push origin --tags", []string{ClassRelease}, true},
		{"gh pr merge 5 -R helms-ai/agentflow --squash", []string{ClassRemote}, true},
		{"gh pr merge 5 -R helms-ai/agentflow --squash", []string{ClassLocal, ClassRelease}, false},
		{"gh release create v1 -R helms-ai/agentflow", []string{ClassRemote}, false},
		{"gh release create v1 -R helms-ai/agentflow", []string{ClassRelease}, true},
		{"gh api -X POST repos/helms-ai/agentflow/releases -f tag_name=v1", []string{ClassRelease}, true},
		{"gh api -X POST repos/helms-ai/agentflow/issues -f title=x", []string{ClassRemote}, true},
		// a remote command must be alone on its line
		{"gh pr merge 5 -R helms-ai/agentflow && echo done", []string{ClassRemote}, false},
		{"git -C /w/agentflow/x push origin x; true", []string{ClassRemote}, false},
		// administration is never allowed
		{"gh pr merge 5 -R helms-ai/agentflow --admin", allClasses, false},
		{"gh pr merge 5 -R helms-ai/agentflow --admin=true", allClasses, false},
		{"git -C /w/agentflow/x fetch . HEAD:refs/remotes/origin/develop", allClasses, false},
		{"git -C /w/agentflow/x fetch origin develop:refs/remotes/origin/develop", allClasses, false},
		{"git -C /w/agentflow/x fetch ../evil main", allClasses, false},
		{"git -C /w/agentflow/x push . HEAD:refs/remotes/origin/develop", allClasses, false},
		{"git -C /w/agentflow/x push origin HEAD:refs/notes/x", allClasses, false},
		{"git -C /w/agentflow/x push origin HEAD:refs/heads/x", allClasses, true},
		{"git -C /w/agentflow/x push -u origin x", allClasses, true},
		{"gh api -X PUT repos/helms-ai/agentflow/pulls/5/merge", allClasses, false},
		{"gh api -X PATCH repos/helms-ai/agentflow/git/refs/heads/main -f sha=abc", allClasses, false},
		{"gh api -X PUT repos/helms-ai/agentflow/contents/README.md -f message=x", allClasses, false},
		{"gh api -X PUT repos/helms-ai/agentflow/branches/main/protection --input p.json", allClasses, false},
		{"gh api -X PATCH repos/helms-ai/agentflow -f visibility=public", allClasses, false},
		{"gh repo edit helms-ai/agentflow --visibility public", allClasses, false},
		{"gh secret set TOKEN -R helms-ai/agentflow", allClasses, false},
		{"gh variable set X -R helms-ai/agentflow", allClasses, false},
		{"gh workflow disable ci -R helms-ai/agentflow", allClasses, false},
		{"git -C /w/agentflow/x config core.hooksPath /dev/null", allClasses, false},
		{"git -C /w/agentflow/x remote set-url origin https://example.com/x.git", allClasses, false},
		{"git -C /w/agentflow/x update-ref refs/heads/main HEAD", allClasses, false},
		{"git -C /w/agentflow/x push --mirror origin", allClasses, false},
		{"git -C /w/agentflow/x push https://github.com/helms-ai/agentflow.git x", allClasses, false},
		// a URL naming a third repository decides where gh acts
		{"gh pr merge https://github.com/ryanhelms/third/pull/5 -R helms-ai/agentflow", allClasses, false},
		// agentflow ai in another repository has no allowance
		{"cd /h/agentflow && agentflow ai run review", allClasses, false},
	} {
		c := allowAll(checker(), tc.classes...)
		crossings, r := c.CheckAll(tc.cmd)
		if tc.allowed && r != nil {
			t.Errorf("%q with %v: refused: %s", tc.cmd, tc.classes, r.Message())
		}
		if !tc.allowed && r == nil {
			t.Errorf("%q with %v: allowed (%+v)", tc.cmd, tc.classes, crossings)
		}
		if tc.allowed && len(crossings) == 0 {
			t.Errorf("%q: allowed but no crossing returned", tc.cmd)
		}
	}
}

var allClasses = []string{ClassLocal, ClassRemote, ClassRelease}

func TestPrimaryCheckoutRefusalSaysWhy(t *testing.T) {
	r := allowAll(checker(), ClassLocal).Check("git -C /h/agentflow commit -m 'feat: x'")
	if r == nil || !strings.Contains(r.Message(), "linked worktrees") {
		t.Fatalf("want the linked-worktree explanation, got %v", r)
	}
}

func TestFetchIsRead(t *testing.T) {
	c := checker()
	c.FetchIsRead = true
	for cmd, allowed := range map[string]bool{
		"git -C /h/agentflow fetch -q":                          true,
		"git -C /h/agentflow fetch origin":                      true,
		"git -C /h/agentflow fetch --all --prune":               true,
		"git -C /h/agentflow fetch origin main":                 true,
		"git -C /h/agentflow fetch origin main:main":            false,
		"git -C /h/agentflow fetch origin +main:refs/heads/x":   false,
		"git -C /h/agentflow fetch -u origin main:main":         false,
		"git -C /h/agentflow fetch --upload-pack=evil origin":   false,
		"git -C /h/agentflow fetch --recurse-submodules origin": false,
		"git -C /h/agentflow pull":                              false,
		"git -C /h/agentflow fetch . HEAD":                      false,
		"git -C /h/agentflow fetch /tmp/x main":                 false,
	} {
		if r := c.Check(cmd); (r == nil) != allowed {
			t.Errorf("%q: allowed=%v, want %v", cmd, r == nil, allowed)
		}
	}
	if r := checker().Check("git -C /h/agentflow fetch -q"); r == nil {
		t.Error("fetch is a write by default")
	}
}

func TestAllowSeesTheCrossing(t *testing.T) {
	var seen []Crossing
	c := checker()
	c.Linked = func(string) bool { return true }
	c.Allow = func(x Crossing) bool { seen = append(seen, x); return true }
	crossings, r := c.CheckAll("GH_REPO=helms-ai/agentflow gh pr merge 5 --squash")
	if r != nil {
		t.Fatal(r.Message())
	}
	if len(seen) != 1 || len(crossings) != 1 || crossings[0].Target.Slug != other.Slug || crossings[0].Class != ClassRemote {
		t.Fatalf("crossings %+v, seen %+v", crossings, seen)
	}
}
