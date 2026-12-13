package harness

import "github.com/Helms-AI/agentflow/internal/harness/harnessdef"

// ambiguousNames are registry command names that are common words or the
// names of unrelated programs (R37, #119.5). A program found under one of
// them is started for initialize only when its --version output matches the
// pinned registry entry, or when the person's own override names the
// command. The list is a judgement recorded in the ledger; docs/harnesses.md
// lists it too.
var ambiguousNames = map[string]bool{
	"bob":    true,
	"cline":  true,
	"cortex": true,
	"goose":  true,
	"muse":   true,
	"nova":   true,
}

// ambiguity is the R37 check for one harness. Applies is false when the
// command is not an ambiguous name, or when the person's own override (the
// personal layer, which holds the account layer too) chose the command: a
// repository, plugin or registry update never exempts a name. Pinned is the
// registry entry's version, "" when there is none.
type ambiguity struct {
	Applies bool
	Pinned  string
}

func ambiguityOf(def Layered) ambiguity {
	// The same name rule as the launcher list: no case, no Windows
	// extension, no version suffix (goose2, cline-1.2, nova.cmd).
	if !ambiguousNames[harnessdef.LauncherName(def.Definition.Command)] || def.launch.command == SourcePersonal {
		return ambiguity{}
	}
	a := ambiguity{Applies: true}
	if def.Entry != nil {
		a.Pinned = def.Entry.Version
	}
	return a
}

// refuses reports whether version, read from --version, fails the match
// rule: no version, no pinned version, or a different release line. The
// release line is the major version, or major and minor while the major is 0.
func (a ambiguity) refuses(version string) bool {
	if !a.Applies {
		return false
	}
	got, _, okGot := splitVersion(version)
	want, _, okWant := splitVersion(a.Pinned)
	if !okGot || !okWant || got[0] != want[0] {
		return true
	}
	return got[0] == 0 && got[1] != want[1]
}
