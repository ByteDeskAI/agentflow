package aisession

import (
	"context"
	"testing"
	"unicode"

	"github.com/Helms-AI/agentflow/internal/config"
)

// P5.9 (owner answer Q5): under an allow rule a one-script NFC name the file
// system cannot read as another name passes; every other non-ASCII name
// still asks unicode_name.
func TestChainPlainNamesPassUnicodeNamesAsk(t *testing.T) {
	SetFoldForTest(t, true)
	c := newChainRig(t)
	ctx := context.Background()
	auto := config.Autonomy{Local: config.Auto}
	allowAll := userWith(map[string]config.AIRule{
		"r": {Kind: config.AIRuleKindFSRead, Match: "**", Decision: config.AIDecisionAllow},
		"w": {Kind: config.AIRuleKindFSWrite, Match: "**", Decision: config.AIDecisionAllow},
	}, auto)
	for _, rel := range []string{"docs/café.md", "docs/Ærøskøbing/Œuvre.txt", "src/łódź.go", "naïve-ÿ.txt"} {
		if v := Run(ctx, c.chain(t, allowAll, nil, ""), c.read(rel)); v.Decision != Allow {
			t.Errorf("read %s = %+v, want allow", rel, v)
		}
	}
	for name, rel := range map[string]string{
		"mixed scripts (Cyrillic a)":   "docs/cаfé.md",
		"another script":               "docs/кафе.md",
		"non-NFC (e and U+0301)":       "docs/cafe\u0301.md",
		"hidden (U+200B)":              "docs/ca\u200bfe.md",
		"bidirectional (U+202E)":       "docs/\u202egpj.md",
		"fl ligature (U+FB02)":         ".agentﬂow/config.yml",
		"long s (U+017F)":              "id_rſa",
		"Kelvin (U+212A)":              "src/Key.txt",
		"dotless i (U+0131)":           "confıg.yml",
		"dotted capital I (U+0130)":    "İndex.md",
		"sharp s (U+00DF)":             "straße.md",
		"micro (U+00B5)":               "µs.txt",
		"ordinal (U+00AA)":             "ª.txt",
		"ij ligature (U+0133)":         "ĳs.txt",
		"apostrophe n (U+0149)":        "ŉ.txt",
		"Angstrom sign (U+212B)":       "Å.txt",
		"fullwidth a (U+FF41)":         "ａ.txt",
		"combining mark alone":         "a\u0300.txt",
		"no-break space (U+00A0)":      "a\u00a0b.txt",
		"soft hyphen (U+00AD)":         "a\u00adb.txt",
		"Latin Extended-B (U+01F0)":    "ǰ.txt",
		"Latin Extended Additional":    "ẞ.txt",
		"Greek question mark (U+037E)": "a;.txt",
	} {
		if v := Run(ctx, c.chain(t, allowAll, nil, ""), c.read(rel)); v.Decision != Ask || v.Code != ReasonUnicodeName {
			t.Errorf("%s: read %q = %+v, want ask unicode_name", name, rel, v)
		}
	}
}

// Every admitted rune is a Latin letter whose case partners are admitted
// too, so no folding the standard library knows leaves the set or reaches
// ASCII.
func TestPlainLatinIsClosedUnderFolding(t *testing.T) {
	n := 0
	for r := rune(0x80); r <= 0x2FFFF; r++ {
		if !plainLatin(r) {
			continue
		}
		n++
		if !unicode.IsLetter(r) || !unicode.Is(unicode.Latin, r) || unicode.Is(unicode.Mn, r) {
			t.Errorf("U+%04X is not a plain Latin letter", r)
		}
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if !plainLatin(f) {
				t.Errorf("U+%04X folds to U+%04X outside the set", r, f)
			}
		}
		for _, f := range []rune{unicode.ToUpper(r), unicode.ToLower(r), unicode.ToTitle(r)} {
			if !plainLatin(f) {
				t.Errorf("U+%04X maps to U+%04X outside the set", r, f)
			}
		}
	}
	if n == 0 {
		t.Fatal("no rune is admitted")
	}
}

// A deny or ask pattern in another spelling (NFD) can name the NFC path the
// harness asks for. While one is in scope, from the repository or from a
// person's rule, every non-ASCII path asks unicode_name again; ASCII paths
// are unaffected.
func TestNonPlainRestrictingPatternKeepsUnicodeAsks(t *testing.T) {
	SetFoldForTest(t, true)
	c := newChainRig(t)
	ctx := context.Background()
	auto := config.Autonomy{Local: config.Auto}
	const nfd = "secret/cafe\u0301.txt"
	allow := map[string]config.AIRule{"r": {Kind: config.AIRuleKindFSRead, Match: "**", Decision: config.AIDecisionAllow}}
	with := func(name string, rule config.AIRule) map[string]config.AIRule {
		out := map[string]config.AIRule{name: rule}
		for k, v := range allow {
			out[k] = v
		}
		return out
	}
	repoDeny, repoAsk := &config.Repo{}, &config.Repo{}
	repoDeny.AI.Permissions.Deny = []string{nfd}
	repoAsk.AI.Permissions.Ask = []string{nfd}
	for name, cfg := range map[string]struct {
		user *config.User
		repo *config.Repo
	}{
		"repository deny": {userWith(allow, auto), repoDeny},
		"repository ask":  {userWith(allow, auto), repoAsk},
		"person deny":     {userWith(with("a", config.AIRule{Kind: config.AIRuleKindFSRead, Match: nfd, Decision: config.AIDecisionDeny}), auto), nil},
		"person ask":      {userWith(with("a", config.AIRule{Kind: config.AIRuleKindFSRead, Match: nfd, Decision: config.AIDecisionAsk}), auto), nil},
	} {
		v := Run(ctx, c.chain(t, cfg.user, cfg.repo, ""), c.read("secret/caf\u00e9.txt"))
		if v.Decision == Allow {
			t.Errorf("%s: the NFC spelling was allowed: %+v", name, v)
		}
		if v.Decision == Ask && v.Code != ReasonUnicodeName {
			t.Errorf("%s: asked %s, want unicode_name", name, v.Code)
		}
		if v := Run(ctx, c.chain(t, cfg.user, cfg.repo, ""), c.read("docs/plain.md")); v.Decision != Allow {
			t.Errorf("%s: an ASCII path no longer passes: %+v", name, v)
		}
	}
}
