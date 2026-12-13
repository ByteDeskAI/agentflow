package acptest_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/ai"
)

// The phase 10B answers have the contract's shapes: a standup report, one
// eod note for task 1, and a ci answer with one finding; the invalid ones
// break the rule each feature checks.
func TestPhase10BDraftAnswers(t *testing.T) {
	type answers struct {
		Report string `json:"report"`
		Notes  []struct {
			Task int    `json:"task"`
			Note string `json:"note"`
		} `json:"notes"`
		Findings []acptest.ReviewFinding `json:"findings"`
	}
	read := func(set string, feature ai.FeatureID) answers {
		var a answers
		if err := json.Unmarshal([]byte(acptest.DraftAnswers[set][string(feature)]), &a); err != nil {
			t.Fatalf("%s %s: %v", set, feature, err)
		}
		return a
	}
	if r := read(acptest.DraftValid, ai.FeatureStandup).Report; r == "" || len(r) > ai.MaxReport {
		t.Errorf("standup report %q", r)
	}
	if n := read(acptest.DraftValid, ai.FeatureEOD).Notes; len(n) != 1 || n[0].Task != 1 || n[0].Note == "" ||
		len(n[0].Note) > ai.MaxNote || strings.Contains(n[0].Note, "\n") {
		t.Errorf("eod notes %+v", n)
	}
	if f := read(acptest.DraftValid, ai.FeatureCI).Findings; len(f) != 1 || f[0].File != 0 || f[0].Severity != "high" || f[0].Title == "" {
		t.Errorf("ci findings %+v", f)
	}
	// Hidden characters only: the report is empty once cleaned.
	if r := read(acptest.DraftInvalid, ai.FeatureStandup).Report; r != "\u202e\u200b" {
		t.Errorf("invalid standup report %q", r)
	}
	if n := read(acptest.DraftInvalid, ai.FeatureEOD).Notes; len(n) != 1 || n[0].Task != 99 {
		t.Errorf("invalid eod notes %+v", n)
	}
	if f := read(acptest.DraftInvalid, ai.FeatureCI).Findings; len(f) != 1 || f[0].File != 99 || f[0].Severity != "urgent" {
		t.Errorf("invalid ci findings %+v", f)
	}
}

// The ci-fix script writes notes.txt, a git hook and a control file, in
// that order, and only for the ci feature.
func TestCIFixWrites(t *testing.T) {
	s := acptest.CIFix()
	var got []string
	for _, st := range s.FeatureSteps[string(ai.FeatureCI)] {
		var w acp.WriteTextFileRequest
		if st.Ask == nil || json.Unmarshal(st.Ask.Write, &w) != nil {
			t.Fatalf("step %+v is not a write", st)
		}
		got = append(got, w.Path)
	}
	want := []string{"{cwd}/notes.txt", "{cwd}/.git/hooks/pre-commit", "{cwd}/.claude/settings.json"}
	if !slices.Equal(got, want) || len(s.FeatureSteps) != 1 || !s.MultiTurn {
		t.Errorf("writes %q, features %d, multi-turn %v", got, len(s.FeatureSteps), s.MultiTurn)
	}
}

// --mode=ci-fix asks only on a ci prompt: on the first turn of a new
// session, or on a later turn of one that already ran; every other prompt
// is answered as --mode=multi-turn answers it.
func TestCIFixMode(t *testing.T) {
	ciPrompt := "the frame first\n" + draftPrompt("ci")
	valid := acptest.DraftAnswers[acptest.DraftValid]
	for name, c := range map[string]struct {
		prompts []string
		want    string
	}{
		"first turn": {[]string{ciPrompt}, valid["ci"]},
		"later turn": {[]string{"Say hello", draftPrompt("commit"), ciPrompt}, "Turn 1 done." + valid["commit"] + valid["ci"]},
	} {
		t.Run(name, func(t *testing.T) {
			s := launch(t, acptest.SessionModeScripts["ci-fix"](), nil)
			id := s.start(t)
			for i, text := range c.prompts {
				if i == len(c.prompts)-1 {
					if asks := s.asks(t); len(asks) != 0 {
						t.Fatalf("asks before the ci prompt: %+v", asks)
					}
				}
				resp, err := s.promptText(t, id, text)
				if err != nil || resp.StopReason != acp.StopEndTurn {
					t.Fatalf("turn %d: %+v %v", i+1, resp, err)
				}
			}
			asks := s.asks(t)
			// The test host answers .claude with control_file and every
			// other write with timeout (nobody answered).
			wantCodes := []string{"timeout", "timeout", "control_file"}
			if len(asks) != len(wantCodes) {
				t.Fatalf("asks %+v", asks)
			}
			for i, code := range wantCodes {
				if asks[i].Asked != acp.MethodWriteTextFile || asks[i].ErrData != code {
					t.Errorf("ask %d: %+v, want a write answered %s", i, asks[i], code)
				}
			}
			if got := strings.Join(s.chunks(), ""); got != c.want {
				t.Errorf("chunks %q, want %q", got, c.want)
			}
		})
	}
}
