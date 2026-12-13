package consolecfg

import (
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/goldentest"
)

// commented is a settings file with a comment above, beside and below its
// keys, some after a blank line, which yaml.v3 hangs below the previous key.
const commented = `# repository settings
agentflow: 1
# Task settings
task_management:
  provider: github-issues # chosen by the team
  settings:
    # the repository of the issues
    repository: example/console
    # about the labels, after a blank line, hung below repository

    # labels we add
    labels: [agentflow]
    # a note at the end of settings
# Commit rules
commit:
  # no keys yet
  require_key: false # until Jira
  subject_max: 60
nested:
  outer:
    inner: 1
    # about kept, hung below inner
  kept: 2
list:
  - one
  # about two, hung below one

  - two
# trailing comment
`

// S.3 (ADR "Phase 11"): removing a key keeps the comments of every other
// key. The golden file shows each removal; the test also checks that no
// comment of a key that stays is lost.
func TestRemovingAKeyKeepsOtherComments(t *testing.T) {
	removals := []struct {
		keys []string
		// own are the comments that belong to the removed entry.
		own []string
	}{
		{[]string{"task_management", "settings", "repository"}, []string{"# the repository of the issues"}},
		{[]string{"task_management", "settings", "labels"}, []string{"# labels we add"}},
		{[]string{"task_management", "settings"}, []string{"# the repository of the issues", "# about the labels", "# labels we add", "# a note at the end of settings"}},
		{[]string{"commit", "require_key"}, []string{"# no keys yet", "# until Jira"}},
		{[]string{"list", "0"}, nil},
		{[]string{"nested", "outer"}, nil},
		// A comment right above the first key is that key's own.
		{[]string{"agentflow"}, []string{"# repository settings"}},
	}
	var golden strings.Builder
	for _, r := range removals {
		out, err := EditLayer(commented, r.keys, nil, true)
		if err != nil {
			t.Fatalf("remove %v: %v", r.keys, err)
		}
		golden.WriteString("--- remove " + strings.Join(r.keys, ".") + "\n" + out)
		for line := range strings.SplitSeq(commented, "\n") {
			_, comment, ok := strings.Cut(line, "#")
			if !ok {
				continue
			}
			comment = "#" + comment
			owned := false
			for _, o := range r.own {
				owned = owned || strings.HasPrefix(comment, o)
			}
			if !owned && !strings.Contains(out, comment) {
				t.Errorf("remove %v lost %q:\n%s", r.keys, comment, out)
			}
		}
	}
	goldentest.Check(t, "layer/remove_comments.txt", golden.String())
}
