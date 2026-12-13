package ai

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Helms-AI/agentflow/internal/aisession"
)

// Assignment redaction: the value of an assignment to a secret-sounding
// name is replaced with [redacted]. It runs only on text agentflow
// collected or a harness drafted on the way to a harness prompt or a
// draft: Filter's parts, labels and sources, the targets' labels, the
// manifest's ticket text and the answer's cleaning. aisession.Sanitize,
// and so transcripts and permission asks, keep only the token shapes of
// aisession.Redact, and agentflow commit's check (internal/app) does not
// use this rule.

// assignNameRe is a secret-sounding name, the quote that may close it (JSON
// or YAML) and the operator. The keyword may stand anywhere in the name
// (DB_PASSWORD_PROD, AWS_SECRET_ACCESS_KEY, --private-key). "==" and "::"
// are matched so that they are never read as "=" or ":"; the value after
// the operator is read by assignValue.
var assignNameRe = regexp.MustCompile(`(?i)([A-Za-z0-9_.\-]*(?:password|passwd|secret|token|api[ _.\-]?key|access[ _.\-]?key|private[ _.\-]?key|credential)[A-Za-z0-9_.\-]*)` +
	`\\?["']?[ \t]*(:=|=>|==|::|[:=])[ \t]*`)

// redactAssignments replaces the value of every assignment (=, :=, :, or
// => with a quoted value) to a secret-sounding name with [redacted],
// quoted or bare. The match reads s without its hidden characters and
// codes, so a zero width space or an ANSI code inside the name, the
// operator or the value does not hide it; only the value's span of s is
// replaced. A bare value ends at whitespace, a quote, a comma and the
// shell's & | ; < > ` and "$(", so a command that follows stays visible.
// Kept: placeholders, calls, nil and the like, and numbers given to
// count-like names (keepValue). The result is a fixed point.
func redactAssignments(s string) string {
	plain, at := withoutHidden(s)
	if !hasKeyword(plain) {
		return s
	}
	var b strings.Builder
	last := 0 // bytes of s written
	for pos := 0; pos < len(plain); {
		m := assignNameRe.FindStringSubmatchIndex(plain[pos:])
		if m == nil {
			break
		}
		name := plain[pos+m[2] : pos+m[3]]
		op := plain[pos+m[4] : pos+m[5]]
		vs := pos + m[1]
		start, end, quoted := assignValue(plain, vs, urlUser(plain, pos+m[2]))
		pos = max(end, vs, pos+m[1])
		if op == "==" || op == "::" || start == end || op == "=>" && !quoted {
			continue
		}
		if keepValue(name, plain[start:end], quoted) {
			continue
		}
		from, to := at[start], at[end-1]+1
		b.WriteString(s[last:from])
		b.WriteString(aisession.Redacted)
		last = to
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// hasKeyword reports whether s holds a stem of every keyword of
// assignNameRe, a cheap test that skips the expression on most text.
func hasKeyword(s string) bool {
	l := strings.ToLower(s)
	for _, k := range []string{"passw", "secret", "token", "key", "credential"} {
		if strings.Contains(l, k) {
			return true
		}
	}
	return false
}

// assignmentSecret reports whether s holds an assignment
// redactAssignments would redact: the last check on a built prompt, where
// every part has already been redacted, so a hit means a bypass.
func assignmentSecret(s string) bool { return redactAssignments(s) != s }

// withoutHidden is s without what never joins or breaks a word for the
// match, and the offset in s of each byte of the result. Removed: raw
// hazard characters other than newline and tab, raw terminal sequences,
// and <U+XXXX> codes (as visible and aisession.Visible write a hidden
// character, or 'U+XXXX' as labelText leaves them in a part's name) with
// the rest of a terminal sequence an escape code starts (hiddenAt).
func withoutHidden(s string) (string, []int) {
	var b strings.Builder
	at := make([]int, 0, len(s))
	for i := 0; i < len(s); {
		if n := hiddenAt(s, i); n > 0 {
			i += n
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		if r != '\n' && r != '\t' && (aisession.Hazard(r) || r == utf8.RuneError && n == 1) {
			i += n
			continue
		}
		for k := range n {
			at = append(at, i+k)
		}
		b.WriteString(s[i : i+n])
		i += n
	}
	return b.String(), at
}

// hiddenAt is the length of the code or terminal sequence at s[i], or 0.
// It is a scanner with bounded steps, never a regular expression, so it
// stays linear on hostile text: a CSI takes at most 32 parameter and 8
// intermediate bytes, and an OSC string counts only with its BEL or ST
// within 512 bytes, so an unterminated one hides nothing after its escape.
// A two-byte escape (ESC and one letter) leaves its letter, which can
// only lengthen a name.
func hiddenAt(s string, i int) int {
	esc := 0                            // the length of an escape at i
	code := func(j int) (string, int) { // a <U+XXXX> or 'U+XXXX' code at j
		if j+3 >= len(s) || s[j] != '<' && s[j] != '\'' || s[j+1] != 'U' || s[j+2] != '+' {
			return "", 0
		}
		k := j + 3
		for k < len(s) && k-j-3 < 6 && isHex(s[k]) {
			k++
		}
		if n := k - j - 3; n < 4 || k >= len(s) || s[k] != '>' && s[k] != '\'' {
			return "", 0
		}
		return strings.ToUpper(s[j+3 : k]), k + 1 - j
	}
	if s[i] == 0x1b {
		esc = 1
	} else {
		hex, n := code(i)
		if n == 0 {
			return 0
		}
		if hex != "001B" {
			return n
		}
		esc = n
	}
	j := i + esc
	if j >= len(s) {
		return esc
	}
	raw := esc == 1
	switch s[j] {
	case '[':
		k := j + 1
		for k < len(s) && k-j-1 < 32 && s[k] >= '0' && s[k] <= '?' {
			k++
		}
		for m := 0; k < len(s) && m < 8 && s[k] >= ' ' && s[k] <= '/'; m++ {
			k++
		}
		if k < len(s) && s[k] >= '@' && s[k] <= '~' {
			return k + 1 - i
		}
	case ']':
		for k := j + 1; k < len(s) && k-j-1 <= 512; k++ {
			if raw {
				switch {
				case s[k] == 0x07:
					return k + 1 - i
				case s[k] == 0x1b && k+1 < len(s) && s[k+1] == '\\':
					return k + 2 - i
				case s[k] == 0x1b || s[k] == '\n':
					return esc
				}
				continue
			}
			if s[k] == '\n' {
				return esc
			}
			if s[k] == '<' || s[k] == '\'' {
				hex, n := code(k)
				switch {
				case hex == "0007":
					return k + n - i
				case hex == "001B" && k+n < len(s) && s[k+n] == '\\':
					return k + n + 1 - i
				}
				return esc
			}
		}
	default:
		k := j
		for k < len(s) && k-j < 8 && s[k] >= ' ' && s[k] <= '/' {
			k++
		}
		if k > j && k < len(s) && s[k] >= '0' && s[k] <= '~' {
			return k + 1 - i
		}
	}
	return esc
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

// urlUser reports whether the name at i is a URL's user name
// (https://x-access-token:...@host), whose password ends at @ or /.
func urlUser(s string, i int) bool { return i >= 3 && s[i-3:i] == "://" }

// assignValue reads the value that starts at i: the inside of a quoted
// value ("...", '...' or \"...\"), or a bare value up to whitespace, a
// quote, a comma, & | ; < > `, "$(" or, in a URL, @ and /. A value that
// starts with < is a placeholder or a redirection and is empty.
func assignValue(s string, i int, url bool) (start, end int, quoted bool) {
	rest := s[i:]
	for _, q := range []string{`\"`, `"`, `'`} {
		if strings.HasPrefix(rest, q) {
			closing := strings.Index(rest[len(q):], q)
			if closing < 0 || strings.IndexByte(rest[len(q):len(q)+closing], '\n') >= 0 {
				return i, i, false
			}
			return i + len(q), i + len(q) + closing, true
		}
	}
	stop := " \t\r\n\"'`,;&|<>"
	if url {
		stop += "@/"
	}
	n := strings.IndexAny(rest, stop)
	if n < 0 {
		n = len(rest)
	}
	if d := strings.Index(rest[:n], "$("); d >= 0 {
		n = d
	}
	return i, i + n, false
}

var (
	callRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*\(`)
	countRe = regexp.MustCompile(`(?i)(?:tokens|[_.\-](?:length|len|ttl|limit|count|size|timeout|expiry|expires|seconds|age|bits|bytes|max|min))$`)
	numRe   = regexp.MustCompile(`^-?[0-9][0-9_.]*(?:ms|s|m|h|d)?$`)
)

// keepValue reports whether a value holds no secret: a placeholder (empty,
// $VAR, ${...}, ${{ ... }}, only asterisks, already [redacted]); and, when
// bare, a call (getToken(), os.Getenv(...)), nil, null, none, true, false
// or undefined, or a number given to a count-like name: one that ends in
// "tokens", or in _ - or . and a word such as length, ttl, limit or max
// (max_tokens: 1024, TOKEN_TTL=3600, but not PASSWORD_ADMIN=1234).
func keepValue(name, v string, quoted bool) bool {
	t := strings.TrimSpace(v)
	switch {
	case t == "", strings.HasPrefix(t, "$"), strings.Trim(t, "*") == "", strings.ReplaceAll(t, aisession.Redacted, "") == "":
		return true
	case quoted:
		return false
	case callRe.MatchString(t):
		return true
	}
	switch strings.ToLower(t) {
	case "nil", "null", "none", "true", "false", "undefined":
		return true
	}
	return countRe.MatchString(name) && numRe.MatchString(t)
}
