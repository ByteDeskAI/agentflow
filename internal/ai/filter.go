package ai

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/app"
)

// The Content Filter ("Phase 8 prompt context"): every part's text passes
// it before it can reach a prompt. All the code that handles untrusted
// context text sits here and in prompt.go.

// Exclusion reasons.
const (
	ExcludedSecretFile = "secret_file"
	ExcludedBinary     = "binary"
	ExcludedGenerated  = "generated"
	ExcludedTooLarge   = "too_large"
	// ExcludedUnparsed: a file's "diff --git" header did not parse (no a/
	// and b/ prefixes, or a quoted name that does not unquote), so its
	// content is left out rather than checked against the wrong path.
	ExcludedUnparsed = "unparsed_header"
	// ExcludedSecretMoved: the draft's diffs delete or rename away a secret
	// file, so a file they add may be that secret under a new name.
	ExcludedSecretMoved = "secret_moved"
	// ExcludedSecretCopy: git relates the file to a secret file it was
	// copied (or renamed) from (aisession.SecretCopies).
	ExcludedSecretCopy = "secret_copy"
	// ExcludedSecretSource: the file comes from (is renamed, copied or
	// changed from) a name another section of the draft withholds as a
	// secret, so its content may be that secret.
	ExcludedSecretSource = "secret_source"
)

// generatedFiles are left out of a diff by base name; generatedSuffixes
// by ending.
var (
	generatedFiles    = []string{"go.sum", "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "Cargo.lock", "poetry.lock"}
	generatedSuffixes = []string{".min.js", ".map"}
)

// Generated reports whether a worktree-relative path is a generated file
// whose content a draft never sends.
func Generated(rel string) bool {
	base := path.Base(rel)
	if slices.Contains(generatedFiles, base) {
		return true
	}
	for _, s := range generatedSuffixes {
		if strings.HasSuffix(base, s) {
			return true
		}
	}
	return false
}

// Caps is an optional interface of a Feature: the per-part cap of the
// feature table, in bytes after filtering, for the whole part and (diffs)
// for each file. Zero means no cap of its own; MaxData always holds.
type Caps interface {
	PartCap(p Part) (total, perFile int)
}

// FilterOptions are what Filter needs from the caller: the worktree root
// and the OS home, which it writes as "." and "~".
type FilterOptions struct {
	Root string // the worktree root, as given and resolved
	Home string
	// Caps is the feature's, or nil.
	Caps Caps
}

// Filter cleans every part in order (paths, left-out files, hidden
// characters, redaction, the secret check, caps) and returns the parts as
// they would be sent. A part that still holds a secret refuses the draft
// secret_in_context, naming the part, never the match.
func Filter(parts []Part, o FilterOptions) ([]Part, error) {
	out := make([]Part, 0, len(parts))
	moved := secretRemoved(parts)
	held := secretNames(parts, moved)
	for _, p := range parts {
		p.Original = len(p.Text)
		p.Label = labelText(p.Label)
		p.Source = labelText(p.Source)
		if SecretText(p.Label) || SecretText(p.Source) {
			return nil, refuse(CodeSecretInContext, "A part's name still holds what looks like a secret, so agentflow does not send it.",
				"Remove the secret from where the part comes from, then draft again.")
		}
		// A name is prose ("API key: stored in vault"): an assignment in it
		// is redacted, never refused, so the prompt passes the last check.
		p.Label, p.Source = redactAssignments(p.Label), redactAssignments(p.Source)
		t := p.Text
		if !utf8.ValidString(t) {
			t = strings.ToValidUTF8(t, "�")
		}
		// 1. Paths of the person's machine.
		t = localPaths(t, o.Root, o.Home)
		// 2. Diffs: secret, binary and generated files lose their content.
		if p.Kind == PartDiff {
			var ex []Exclusion
			t, ex = leaveOut(t, moved, nil, held)
			p.Excluded = append(p.Excluded, ex...)
		}
		// 3. Hidden characters made visible.
		t = visible(t)
		// 4. Known token shapes, and the values of assignments to
		// secret-sounding names (redactAssignments reads past the codes
		// step 3 wrote).
		red := redactAssignments(aisession.Redact(t))
		p.Redacted += max(0, strings.Count(red, aisession.Redacted)-strings.Count(t, aisession.Redacted))
		t = red
		// 6 (per part). The feature's caps.
		if o.Caps != nil {
			total, perFile := o.Caps.PartCap(p)
			if p.Kind == PartDiff && perFile > 0 {
				var cut []Exclusion
				t, cut = capFiles(t, perFile)
				p.Excluded = append(p.Excluded, cut...)
				p.Cut = p.Cut || len(cut) > 0
			}
			if total > 0 && len(t) > total {
				t, p.Cut = cutPart(p.Kind, t, total), true
			}
		}
		// The left-out names as the manifest shows them: hidden characters
		// visible, never deleted.
		shown := make([]Exclusion, len(p.Excluded))
		for i, e := range p.Excluded {
			shown[i] = Exclusion{Path: ShownLine(e.Path, 512), Reason: e.Reason}
		}
		if len(shown) > 0 {
			p.Excluded = shown
		}
		// 5. A secret that is still there refuses the draft.
		if app.ContainsSecret(t) || (p.Kind == PartDiff && len(app.DraftSecrets(t)) > 0) {
			return nil, refuse(CodeSecretInContext,
				fmt.Sprintf("The %s still holds what looks like a secret, so agentflow does not send it.", p.Label),
				"Remove the secret from the change (or leave its file out), then draft again.")
		}
		p.Text = t
		p.Bytes = len(t)
		out = append(out, p)
	}
	// 6. MaxData over all parts: the largest are cut first, the diffs
	// before any other part, so CI checks and logs keep their room.
	// A part cut to nothing (spent) is passed over, so the next largest
	// is cut while the total is still over; the loop ends when every part
	// is spent.
	spent := map[int]bool{}
	for {
		total := 0
		largest, largestDiff := -1, -1
		for i, p := range out {
			total += len(p.Text)
			if spent[i] {
				continue
			}
			if largest < 0 || len(p.Text) > len(out[largest].Text) {
				largest = i
			}
			if p.Kind == PartDiff && len(p.Text) > 0 && (largestDiff < 0 || len(p.Text) > len(out[largestDiff].Text)) {
				largestDiff = i
			}
		}
		if total <= MaxData || largest < 0 {
			break
		}
		if largestDiff >= 0 {
			largest = largestDiff
		}
		over := total - MaxData
		p := &out[largest]
		keep := max(0, len(p.Text)-over-64)
		p.Text, p.Cut = cutPart(p.Kind, p.Text, keep), true
		p.Bytes = len(p.Text)
		if keep == 0 {
			spent[largest] = true
		}
	}
	return out, nil
}

// ShownLine is s as one line that is shown, stored and sent: line breaks
// and tabs become spaces, and every other hazard character (terminal
// escapes included) is written as <U+XXXX>. Nothing is deleted, so text
// checked after ShownLine is exactly the text that leaves: a hidden
// character cannot join two harmless pieces into a secret. It is clamped
// to max bytes.
func ShownLine(s string, max int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	s = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s)
	return strings.TrimSpace(aisession.Clamp(visible(s), max))
}

// SecretText reports whether s looks like it holds a secret: the scanner
// finds one, or a known token shape would be redacted. It does not use the
// assignment rule, so prose in a name, a JSON key or a target never
// refuses a draft; PromptSecret adds that rule for the built prompt.
func SecretText(s string) bool {
	return app.ContainsSecret(s) || aisession.Redact(s) != s
}

// PromptSecret is the last check on a built prompt: SecretText, or an
// assignment redactAssignments would still redact. Every part, name and
// target label was redacted before the build, so a hit is a bypass and
// refuses the draft.
func PromptSecret(s string) bool { return SecretText(s) || assignmentSecret(s) }

// secretInJSON reports whether s, or any string in it when it is JSON,
// looks like a secret. JSON that does not decode is checked as text.
func secretInJSON(s string) bool {
	if SecretText(s) {
		return true
	}
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return false
	}
	return secretValue(v)
}

func secretValue(v any) bool {
	switch v := v.(type) {
	case string:
		return SecretText(v)
	case []any:
		return slices.ContainsFunc(v, secretValue)
	case map[string]any:
		for k, e := range v {
			if SecretText(k) || secretValue(e) {
				return true
			}
		}
	}
	return false
}

// labelText is agentflow's label or source as it may stand in a fence
// header: one line, no quotes or angle brackets.
func labelText(s string) string {
	s = ShownLine(s, 128)
	return strings.Map(func(r rune) rune {
		switch r {
		case '"', '<', '>':
			return '\''
		}
		return r
	}, s)
}

// localPaths writes the worktree root as "." and the OS home as "~".
func localPaths(t, root, home string) string {
	var roots []string
	for _, r := range []string{root, resolved(root)} {
		if r != "" && r != "/" && !slices.Contains(roots, r) {
			roots = append(roots, r)
		}
	}
	// Longest first, so a resolved root under a linked one is replaced whole.
	slices.SortFunc(roots, func(a, b string) int { return len(b) - len(a) })
	for _, r := range roots {
		t = strings.ReplaceAll(t, r, ".")
	}
	var homes []string
	for _, h := range []string{home, resolved(home)} {
		if h != "" && h != "/" && !slices.Contains(homes, h) {
			homes = append(homes, h)
		}
	}
	slices.SortFunc(homes, func(a, b string) int { return len(b) - len(a) })
	for _, h := range homes {
		t = strings.ReplaceAll(t, h, "~")
	}
	return t
}

// visible writes every hazard character other than newline and tab as
// <U+XXXX>, so text a person cannot see is visible to the model and to
// the person reading the manifest.
func visible(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r != '\n' && r != '\t' && aisession.Hazard(r) {
			fmt.Fprintf(&b, "<U+%04X>", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// diffFile is one file's section of a unified diff.
type diffFile struct {
	path  string   // the new path (b/), or the old one for a deletion
	paths []string // every path the section names: a/, b/, ---, +++, rename and copy lines
	bad   bool     // a "diff --git" section whose header did not parse
	added bool     // a new file (new file mode, or --- /dev/null)
	gone  bool     // a deleted file (deleted file mode, or +++ /dev/null)
	src   []string // the names it comes from: the a/ side, "---", rename from, copy from
	text  string
}

// splitDiff splits a git diff at its "diff --git" lines. Text before the
// first one is a section with no path.
func splitDiff(diff string) []diffFile {
	var out []diffFile
	lines := strings.SplitAfter(diff, "\n")
	cur := diffFile{}
	var b strings.Builder
	flush := func() {
		cur.text = b.String()
		if cur.text != "" || cur.path != "" || cur.bad {
			out = append(out, cur)
		}
		b.Reset()
	}
	header := true   // in the section's extended header, before its first hunk
	started := false // a "diff " line was seen
	for _, l := range lines {
		line := strings.TrimSuffix(strings.TrimSuffix(l, "\n"), "\r")
		switch {
		case strings.HasPrefix(line, "diff "):
			// Every "diff " line starts a section: a combined diff
			// ("diff --cc", "diff --combined", written for a conflict or a
			// merge) is left out whole rather than joined to the file
			// before it.
			flush()
			cur, header, started = diffFile{}, true, true
			paths, ok := diffHeader(strings.TrimPrefix(line, "diff --git "))
			if !ok || !strings.HasPrefix(line, "diff --git ") {
				cur.bad = true
			}
			cur.add(paths...)
			for i := 0; i < len(paths); i += 2 {
				cur.src = append(cur.src, paths[i]) // a/ names
			}
		case !started && (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-")):
			// Changed lines before any header: content whose file is
			// unknown.
			cur.bad = true
		case header && strings.HasPrefix(line, "@@"):
			header = false
		case header && strings.HasPrefix(line, "new file mode"):
			cur.added = true
		case header && strings.HasPrefix(line, "deleted file mode"):
			cur.gone = true
		case header && (line == "--- /dev/null" || line == "+++ /dev/null"):
			cur.added = cur.added || line == "--- /dev/null"
			cur.gone = cur.gone || line == "+++ /dev/null"
		case header && (strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ")):
			p, ok := diffName(line[4:], true)
			if !ok {
				cur.bad = true
			}
			cur.add(p)
			if strings.HasPrefix(line, "--- ") {
				cur.src = append(cur.src, p)
			}
		case header:
			for _, k := range []string{"rename from ", "rename to ", "copy from ", "copy to "} {
				if strings.HasPrefix(line, k) {
					p, ok := diffName(line[len(k):], false)
					if !ok {
						cur.bad = true
					}
					cur.add(p)
					if strings.HasSuffix(k, "from ") {
						cur.src = append(cur.src, p)
					}
				}
			}
		}
		b.WriteString(l)
	}
	flush()
	return out
}

// add records the paths a section names; the last one named is its path.
func (f *diffFile) add(paths ...string) {
	for _, p := range paths {
		if p == "" || p == "/dev/null" {
			continue
		}
		if !slices.Contains(f.paths, p) {
			f.paths = append(f.paths, p)
		}
		f.path = p
	}
}

// diffHeader reads the two paths of a "diff --git" line: "a/X b/Y", each
// part C-quoted when git quotes it. It reports false when the line does
// not have the a/ and b/ prefixes agentflow asks git for (a
// diff.noprefix or diff.mnemonicPrefix setting, or a diff agentflow did
// not make), so the caller leaves the section's content out. An unquoted
// header with spaces is ambiguous; every way of reading it is returned.
func diffHeader(rest string) ([]string, bool) {
	if strings.HasPrefix(rest, `"`) {
		first, tail, ok := cQuoted(rest)
		if !ok || !strings.HasPrefix(first, "a/") || !strings.HasPrefix(tail, " ") {
			return nil, false
		}
		second, ok := diffName(tail[1:], true)
		if !ok {
			return []string{first[2:]}, false
		}
		return []string{first[2:], second}, true
	}
	if !strings.HasPrefix(rest, "a/") {
		return nil, false
	}
	if i := strings.Index(rest, ` "b/`); i >= 0 {
		second, ok := diffName(rest[i+1:], true)
		return []string{rest[2:i], second}, ok
	}
	var out []string
	for i := 0; i+3 <= len(rest); i++ {
		if strings.HasPrefix(rest[i:], " b/") {
			out = append(out, rest[2:i], rest[i+3:])
		}
	}
	return out, len(out) > 0
}

// diffName reads one path: C-quoted or plain, with the a/ or b/ prefix
// when prefixed (and "/dev/null" as itself). It reports false when the
// name does not parse or lacks its prefix.
func diffName(s string, prefixed bool) (string, bool) {
	if strings.HasPrefix(s, `"`) {
		q, tail, ok := cQuoted(s)
		if !ok || strings.TrimSpace(tail) != "" {
			return "", false
		}
		s = q
	} else if i := strings.IndexByte(s, '\t'); i >= 0 {
		s = s[:i] // "--- a/x\t2024-..." from some tools
	}
	if s == "/dev/null" {
		return s, true
	}
	if !prefixed {
		return s, s != ""
	}
	if !strings.HasPrefix(s, "a/") && !strings.HasPrefix(s, "b/") {
		return "", false
	}
	return s[2:], len(s) > 2
}

// cQuoted reads the C-quoted string git writes at the start of s (octal
// escapes for bytes outside ASCII, backslash escapes for '"', '\\' and
// control characters) and returns it and the rest of s.
func cQuoted(s string) (string, string, bool) {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			v, err := strconv.Unquote(s[:i+1])
			if err != nil {
				return "", "", false
			}
			return v, s[i+1:], true
		}
	}
	return "", "", false
}

// DiffRemovesSecret reports whether a diff deletes or renames away a secret
// file. A gatherer that sends only some files of a diff checks the whole
// diff, since the deletion may be in a file it does not send.
func DiffRemovesSecret(diff string) bool {
	return secretRemoved([]Part{{Kind: PartDiff, Text: diff}})
}

// LeaveOut is Filter's diff step for a gatherer that picks files out of a
// larger diff: with moved (DiffRemovesSecret of the whole diff) every added
// file loses its content, and so does every file in copies (from
// aisession.SecretCopies), besides the secret, generated and binary files.
// The exclusions go in the parts the gatherer makes.
func LeaveOut(diff string, moved bool, copies map[string]string) (string, []Exclusion) {
	return leaveOut(diff, moved, copies, secretNames([]Part{{Kind: PartDiff, Text: diff}}, moved))
}

// secretNames is every name the diff parts withhold as a secret: secret
// files, files added while a secret file is removed, and then, until
// nothing changes, every file that comes from one of those names (a secret
// renamed twice, once in the branch and once in the staged change, say).
func secretNames(parts []Part, moved bool) map[string]bool {
	var files []diffFile
	for _, p := range parts {
		if p.Kind == PartDiff {
			files = append(files, splitDiff(p.Text)...)
		}
	}
	held := map[string]bool{}
	hold := func(f diffFile) {
		for _, n := range f.paths {
			held[n] = true
		}
	}
	for _, f := range files {
		if slices.ContainsFunc(f.paths, aisession.IsSecretFile) || moved && f.added {
			hold(f)
		}
	}
	for changed := true; changed; {
		changed = false
		for _, f := range files {
			if slices.ContainsFunc(f.src, func(n string) bool { return held[n] }) && slices.ContainsFunc(f.paths, func(n string) bool { return !held[n] }) {
				hold(f)
				changed = true
			}
		}
	}
	return held
}

// secretRemoved reports whether any diff part deletes a secret file or
// renames one away. Git shows a moved file as a delete and an add when
// rename detection is off or the move came with large edits, so then no
// added file of any diff part is sent: one of them may be the secret under
// a new name. The rule spans every diff part of the draft (a branch diff
// and a staged diff, say), since a file can leave in one and arrive in the
// other.
func secretRemoved(parts []Part) bool {
	for _, p := range parts {
		if p.Kind != PartDiff {
			continue
		}
		for _, f := range splitDiff(p.Text) {
			secret := false
			for _, q := range f.paths {
				secret = secret || aisession.IsSecretFile(q)
			}
			renamedAway := secret && !aisession.IsSecretFile(f.path)
			if secret && (f.gone || renamedAway) {
				return true
			}
		}
	}
	return false
}

// leaveOut removes the content of secret, binary and generated files from
// a diff; each file's first line stays, with a line saying why.
func leaveOut(diff string, moved bool, copies map[string]string, held map[string]bool) (string, []Exclusion) {
	var b strings.Builder
	var ex []Exclusion
	for _, f := range splitDiff(diff) {
		reason := ""
		secret, generated := false, false
		for _, p := range f.paths {
			secret = secret || aisession.IsSecretFile(p)
			generated = generated || Generated(p)
		}
		switch {
		case f.bad:
			reason = ExcludedUnparsed
		case moved && f.added:
			reason = ExcludedSecretMoved
		case copies[f.path] != "":
			reason = ExcludedSecretCopy
		case f.path == "":
		case secret:
			reason = ExcludedSecretFile
		case slices.ContainsFunc(f.src, func(n string) bool { return held[n] }):
			reason = ExcludedSecretSource
		case generated:
			reason = ExcludedGenerated
		case binaryDiff(f.text):
			reason = ExcludedBinary
		}
		if reason == "" {
			b.WriteString(f.text)
			continue
		}
		first, _, _ := strings.Cut(f.text, "\n")
		if !strings.HasPrefix(first, "diff ") {
			// Changed lines with no header: not even the first is kept.
			first = "(changes before the first diff header)"
		}
		b.WriteString(first + "\n[content left out: " + reason + "]\n")
		name := f.path
		if name == "" {
			name = first
		}
		ex = append(ex, Exclusion{Path: name, Reason: reason})
	}
	return b.String(), ex
}

func binaryDiff(text string) bool {
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "Binary files ") || l == "GIT binary patch" {
			return true
		}
	}
	return false
}

// capFiles cuts each file's section of a diff to perFile bytes.
func capFiles(diff string, perFile int) (string, []Exclusion) {
	var b strings.Builder
	var cut []Exclusion
	for _, f := range splitDiff(diff) {
		if len(f.text) > perFile {
			b.WriteString(cutText(f.text, perFile))
			if f.path != "" {
				cut = append(cut, Exclusion{Path: f.path, Reason: ExcludedTooLarge})
			}
			continue
		}
		b.WriteString(f.text)
	}
	return b.String(), cut
}

// cutPart is cutText, except that a log keeps its end, where a failure
// is reported (cutTail).
func cutPart(kind PartKind, t string, keep int) string {
	if keep <= 0 {
		// Nothing kept: the note alone, unless it is no shorter than t.
		if note := fmt.Sprintf("[cut: %d bytes left out]\n", len(t)); len(note) < len(t) {
			return note
		}
		return ""
	}
	if kind == PartLog {
		return cutTail(t, keep)
	}
	return cutText(t, keep)
}

// cutTail keeps at most keep bytes of t's end, from the start of a line,
// after a line saying how much was left out.
func cutTail(t string, keep int) string {
	if len(t) <= keep {
		return t
	}
	note := func(n int) string { return fmt.Sprintf("[cut: %d bytes left out]\n", n) }
	room := max(0, keep-len(note(len(t))))
	tail := t[len(t)-room:]
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	if i := strings.IndexByte(tail, '\n'); i >= 0 && (len(tail) == len(t) || t[len(t)-len(tail)-1] != '\n') {
		tail = tail[i+1:]
	}
	return note(len(t)-len(tail)) + tail
}

// cutText keeps at most keep bytes of t, cut at a line boundary, and adds
// a line saying how much was left out.
func cutText(t string, keep int) string {
	if len(t) <= keep {
		return t
	}
	head := ""
	if keep > 0 {
		// Clamp(t, 0) is the whole of t, so keep <= 0 takes an empty head.
		head = aisession.Clamp(t, keep)
	}
	if i := strings.LastIndexByte(head, '\n'); i >= 0 {
		head = head[:i+1]
	} else {
		head = ""
	}
	if head != "" && !strings.HasSuffix(head, "\n") {
		head += "\n"
	}
	return head + fmt.Sprintf("[cut: %d bytes left out]\n", len(t)-len(head))
}
