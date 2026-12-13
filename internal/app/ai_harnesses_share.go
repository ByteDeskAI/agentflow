package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/harness"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
)

// Sharing a harness definition (ADR "Phase 10B harness sharing"). The file
// format and its rules are internal/harness (share.go). The add is a
// settings save, which the operation makes (internal/command/ops):
// internal/settings imports this package, so this package cannot.

// AIHarnessShare is a shared harness file, reviewed. Its values were written
// by whoever made the file: data, never instructions.
type AIHarnessShare struct {
	ID         string
	Definition harnessdef.Definition
	// Problems are why the file must not be added; empty means it may be.
	// With problems, the definition shows each unseen character as its code.
	Problems []harness.ShareProblem
	// Matches say which existing harnesses have the same command or name.
	Matches []string
}

// AIHarnessExported is a harness as a shared file, with the warnings of the
// export.
type AIHarnessExported struct {
	harness.ShareFile
	Warnings []harness.ShareProblem `json:"warnings,omitempty"`
}

// AIHarnessReview reads the text of a shared harness file. defined are the
// IDs some layer already defines. It writes nothing. A session never adds a
// harness.
func (a *App) AIHarnessReview(ctx context.Context, share string, defined map[string]bool) (AIHarnessShare, error) {
	if a.inSession(ctx) {
		return AIHarnessShare{}, harnessShareNested("add")
	}
	f, problems, err := harness.ParseShare([]byte(share), func(id string) bool { return defined[id] })
	if err != nil {
		// The text can quote the file.
		return AIHarnessShare{}, errors.New("not a shared harness file: " + shown(err.Error()))
	}
	defs, _, err := harness.Exportable(a.Home)
	if err != nil {
		return AIHarnessShare{}, err
	}
	out := AIHarnessShare{ID: harnessdef.SafeID(f.ID), Definition: f.Definition(), Problems: problems, Matches: lookAlikes(f, defs)}
	if len(problems) > 0 {
		// A refused file is shown back: none of its text as it came.
		for i, p := range out.Problems {
			out.Problems[i].Field = shown(p.Field)
		}
		if out.Definition, err = shownDefinition(out.Definition); err != nil {
			return AIHarnessShare{}, err
		}
	}
	return out, nil
}

// AIHarnessExport is the harness id as the registry, agentflow, the enabled
// plugins and the personal overrides define it, as detection reads them, as a
// shared file. A harness that is switched off can be exported too. One whose
// arguments hold a path or a credential is refused.
func (a *App) AIHarnessExport(ctx context.Context, id string) (AIHarnessExported, error) {
	if a.inSession(ctx) {
		return AIHarnessExported{}, harnessShareNested("export")
	}
	defs, problems, err := harness.Exportable(a.Home)
	if err != nil {
		return AIHarnessExported{}, err
	}
	for _, def := range defs {
		if def.ID != id {
			continue
		}
		f, warnings, err := harness.Export(id, def.Definition)
		if errors.Is(err, harness.ErrExportAbsolute) {
			return AIHarnessExported{}, &AIRefusal{Refusal: &aisession.Refusal{Code: "export_absolute",
				Message: "This harness cannot be exported: " + err.Error() + ".",
				Fix:     "Put its program on your PATH and set the harness's command to its name."}}
		}
		if err != nil {
			return AIHarnessExported{}, err
		}
		if refusal := exportLeak(f); refusal != nil {
			return AIHarnessExported{}, &AIRefusal{Refusal: refusal}
		}
		// Detection ignores your settings, so this export does too.
		for _, p := range problems {
			warnings = append(warnings, harness.ShareProblem{Code: p.Code, Message: p.Message})
		}
		return AIHarnessExported{ShareFile: f, Warnings: warnings}, nil
	}
	message := "No harness has the ID " + harnessdef.SafeID(id) + "."
	for _, p := range problems {
		message += " " + p.Message
	}
	return AIHarnessExported{}, &AIRefusal{Refusal: &aisession.Refusal{Code: aisession.AnswerNotFound, Message: message,
		Fix: "List them with agentflow ai harnesses --all. A harness that is switched off is not listed, and can still be exported."}}
}

var (
	// exportPathArg is an argument that holds an absolute or ~ path, a
	// Windows drive path or a file: address. A URL's // is not one.
	exportPathArg = regexp.MustCompile(`(^|[=,])/|(^|[=,:@])(~|[A-Za-z]:/|/($|[^/]))|^-[A-Za-z][/~]|:///|(?i:(^|[=,])file:)`)
	// userinfoArg is an address with a user name and password.
	userinfoArg = regexp.MustCompile(`://[^/@]*:[^/@]*@`)
)

// credentialArgName reports whether the argument or setting name takes a
// credential. "tokens" is a count, as in --max-tokens, a tokenizer is not
// one, and --no-auth takes none.
func credentialArgName(name string) bool {
	n := strings.NewReplacer("_", "-", ".", "-").Replace(strings.ToLower(strings.TrimLeft(name, "-")))
	if strings.HasPrefix(n, "no-") {
		return false
	}
	n = strings.NewReplacer("tokenizer", "", "tokens", "").Replace(n)
	for _, short := range []string{"key", "auth", "pat"} {
		if n == short || strings.HasSuffix(n, "-"+short) {
			return true
		}
	}
	return slices.ContainsFunc([]string{"token", "secret", "password", "passwd", "credential", "apikey", "api-key",
		"access-key", "private-key", "bearer", "cookie", "authorization"}, func(word string) bool { return strings.Contains(n, word) })
}

func holdsToken(s string) bool { return ContainsSecret(s) || aisession.Redact(s) != s }

// holdsCredential reports a token shape, an address with a password, or a
// credential's name with a value (name=value or name:value).
func holdsCredential(arg string) bool {
	if holdsToken(arg) || userinfoArg.MatchString(arg) {
		return true
	}
	for i := 0; i+1 < len(arg); i++ {
		if (arg[i] == '=' || arg[i] == ':') && credentialArgName(arg[strings.LastIndexAny(arg[:i], "=:,")+1:i]) {
			return true
		}
	}
	return false
}

// exportLeak refuses an export that would hand over a folder of yours or a
// credential. It names the argument by its place and flag, never its value.
func exportLeak(f harness.ShareFile) *aisession.Refusal {
	refuse := func(code, where, what string) *aisession.Refusal {
		return &aisession.Refusal{Code: code, Message: "This harness cannot be exported: " + where + " holds " + what + ".",
			Fix: "Take it out of the harness's definition, give the harness its sign-in and folders outside Agentflow, then export again."}
	}
	for _, v := range []struct{ field, value string }{{"name", f.Name}, {"base_name", f.BaseName}} {
		if holdsToken(v.value) {
			return refuse("export_secret", v.field, "a credential")
		}
	}
	for _, list := range []struct {
		field string
		args  []string
	}{{"args", f.Args}, {"version_args", f.VersionArgs}} {
		for i, arg := range list.args {
			where := fmt.Sprintf("%s item %d", list.field, i+1)
			// Only the flag before any value is ever shown.
			flag, valued := arg, false
			if cut := strings.IndexAny(arg, "=:,"); cut >= 0 {
				flag, valued = arg[:cut], true
			}
			named := strings.HasPrefix(flag, "-") && !holdsToken(flag) && !exportPathArg.MatchString(flag)
			if named {
				where += " (" + harnessdef.CleanText(flag, 64) + ")"
			}
			// A credential's flag takes the next argument as its value.
			next := !valued && named && credentialArgName(flag) && i+1 < len(list.args) && !strings.HasPrefix(list.args[i+1], "-")
			switch {
			case next || holdsCredential(arg):
				return refuse("export_secret", where, "a credential")
			case exportPathArg.MatchString(arg):
				return refuse("export_path", where, "an absolute or ~ path")
			}
		}
	}
	return nil
}

// unseen reports a character a reader cannot see, or takes for another.
func unseen(r rune) bool { return aisession.Hazard(r) || !unicode.IsGraphic(r) }

// shown writes every unseen character of s as <U+XXXX>.
func shown(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unseen(r) {
			fmt.Fprintf(&b, "<U+%04X>", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ShownSummary is v with every unseen character of its strings written as
// its code, for a confirmation that holds what others wrote, such as the
// overrides already in your settings. v itself is returned when its JSON
// holds none.
func ShownSummary(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil || !strings.ContainsFunc(string(b), unseen) {
		return v, err
	}
	var out any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return shownValue(out), nil
}

func shownValue(v any) any {
	switch x := v.(type) {
	case string:
		return shown(x)
	case []any:
		for i := range x {
			x[i] = shownValue(x[i])
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for key, value := range x {
			out[shown(key)] = shownValue(value)
		}
		return out
	}
	return v
}

func shownDefinition(d harnessdef.Definition) (harnessdef.Definition, error) {
	v, err := ShownSummary(d)
	if err != nil {
		return d, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return d, err
	}
	var out harnessdef.Definition
	return out, json.Unmarshal(b, &out)
}

// maxLookAlikes bounds the notes of one add.
const maxLookAlikes = 8

// lookAlikes says which of defs run the same command as f or have its name.
// A harness the registry or agentflow alone defines gives its place in the
// list to yours when both find the same program.
func lookAlikes(f harness.ShareFile, defs []harness.Layered) []string {
	var out []string
	// plain is name as it looks: without hidden characters or extra space.
	plain := func(name string) string {
		return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			if !unicode.IsSpace(r) && unseen(r) {
				return -1
			}
			return r
		}, name)), " ")
	}
	for _, def := range defs {
		d := def.Definition
		if def.ID == f.ID || len(out) >= maxLookAlikes {
			continue
		}
		if f.Command != "" && d.Command != "" && strings.EqualFold(filepath.Base(d.Command), f.Command) {
			own := slices.ContainsFunc(def.Sources, func(s string) bool {
				return s == harness.SourcePersonal || strings.HasPrefix(s, harness.SourcePluginPrefix)
			})
			note := "The harness " + def.ID + " already runs the command " + shown(f.Command)
			if own {
				note += ": check which one you pick."
			} else {
				note += ". Once you switch this one on, it takes the place of " + def.ID + " in the list of harnesses."
			}
			out = append(out, note)
		}
		if plain(f.Name) != "" && strings.EqualFold(plain(d.Name), plain(f.Name)) {
			out = append(out, "The harness "+def.ID+" already has the name "+shown(d.Name)+": check which one you pick.")
		}
	}
	return out
}

func harnessShareNested(verb string) error {
	return &AIRefusal{Refusal: &aisession.Refusal{Code: aisession.RefuseNested,
		Message: "an AI session cannot " + verb + " a harness"}}
}
