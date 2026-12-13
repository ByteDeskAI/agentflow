package ops_test

import (
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/command/ops"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// ai discard is a person's at a terminal: an agent environment, a session
// or a non-terminal is refused needs_person before the repository is
// opened, and --yes changes nothing.
func TestAIDiscardNeedsPerson(t *testing.T) {
	for name, set := range map[string]func(t *testing.T){
		"agent":       func(t *testing.T) { terminal(t, true); t.Setenv("CLAUDECODE", "1") },
		"no terminal": func(t *testing.T) { person(t); terminal(t, false) },
		"session": func(t *testing.T) {
			person(t)
			t.Setenv(app.SessionEnv, "ais_0123456789abcdef0123456789abcdef")
		},
	} {
		t.Run(name, func(t *testing.T) {
			set(t)
			for _, args := range [][]string{{"ai", "discard", "aid_0123456789abcdef"}, {"ai", "discard", "--yes", "aic_0123456789abcdef"}} {
				if code, _ := aiCode(t, aiVerb(t, args...)); code != aisession.AnswerNeedsPerson {
					t.Errorf("%v: %s", args, code)
				}
			}
		})
	}
}

// Review 3: the discard question shows hidden characters in paths,
// commands and commit subjects as <U+XXXX>; nothing raw reaches the
// terminal.
func TestPrintDiscardShowsHiddenCharacters(t *testing.T) {
	var b strings.Builder
	ops.PrintDiscardForTest(&b, "aid_0123456789abcdef", []app.DiscardWorktree{{
		Worktree: "~/w\x1b[2K", Branch: "delegate/aid_0123456789abcdef",
		Git:  gitx.SafePlan{Argv: []string{"git", "x\x1b]0;t\x07"}, Writes: []string{"w\r"}},
		Loss: gitx.Loss{Untracked: []string{"x\x1b[1Ay.txt"}, Ignored: []string{".env\u200b"}, Commits: []string{"abc real\x1b[2K\r loses nothing"}},
	}})
	out := b.String()
	if strings.ContainsAny(out, "\x1b\r\x07\u200b") {
		t.Fatalf("raw characters reach the terminal: %q", out)
	}
	for _, want := range []string{"<U+001B>", "loses ignored: .env<U+200B>", "<U+000D>"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in %q", want, out)
		}
	}
}
