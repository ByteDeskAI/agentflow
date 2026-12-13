package webui

import (
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Helms-AI/agentflow/internal/bus"
)

// TestEveryConsoleScreenIsEventDriven (ADR event-driven-platform, "Phase 11")
// reads the console's source (console/src) as text and checks four rules:
//
//  1. Every live state has a topic. The host part (console/host.ts) is the one
//     event client. Each state it keeps (LiveStates) must be a projection of
//     the daemon, be selected by the topics the client subscribes to, be
//     filled from both the snapshot and the delta handler (FINDERS), and be
//     read by a screen.
//  2. Reads come from the stream. Only the files of fetchFiles may call
//     fetch, and every other file reaches the daemon through the host's
//     request. A request without a body is a GET: it may read only api/state
//     (the first load, Resync, and a changed configuration) and the routes of
//     readAllow.
//  3. Timers do not fetch. A setInterval may not call request or fetch, as
//     written or through a function of its file that it names or calls. A
//     setTimeout may not read, as written or through the function it names,
//     but it may send a body: the Settings preview delays a POST that way
//     while the reader types.
//  4. One stream. Nothing but the event client opens a stream, a socket or a
//     worker, and only the host part connects it, once.
//
// It scans text and does not parse TypeScript, and it does not follow an
// alias of fetch or request, or a function beyond one level.
//
// A new live state needs a reader and a projection; a new GET route needs a
// row in readAllow with the reason the stream does not carry it.

const (
	panelRuleTopic  = 1
	panelRuleRead   = 2
	panelRuleTimer  = 3
	panelRuleStream = 4

	panelWorktree = "w1"
	panelRepo     = bus.RepoID("r1")

	consoleSource = "../../console/src"
	hostFile      = "console/host.ts"
	streamFile    = "console/events/stream.ts"
)

// readAllow are the GET routes request may read besides api/state, each with
// why the stream does not carry it.
var readAllow = map[string]string{
	"api/activity":         "Agent Commander worker requests have no projection; read with the checkout and after a reply, only in a Commander session",
	"api/settings/catalog": "the field catalog (labels, types, help) is not in a projection; read when Settings first opens and when the settings state names a new catalog revision",
}

// fetchFiles may call fetch: the host's request and the tab controller's
// keepalive send, the event client, and the worktree picker, which is its
// own page without a host part.
var fetchFiles = []string{hostFile, streamFile, "console/navigation/tabs.ts", "console/picker/worktrees.ts", "picker.tsx"}

// streamFiles may name a SharedWorker or the stream's hub: the event client
// and the worker script it runs in.
var streamFiles = []string{streamFile, "console/events/worker.ts"}

type panelFinding struct {
	rule int
	text string
}

func (f panelFinding) String() string { return fmt.Sprintf("rule %d: %s", f.rule, f.text) }

// panelScan is what a check found and what it looked at.
type panelScan struct {
	findings  []panelFinding
	reads     map[string]bool // GET routes request reads
	intervals map[string]bool // files with a setInterval
	states    []string        // the live states of the host part
}

func (s *panelScan) report(rule int, format string, args ...any) {
	s.findings = append(s.findings, panelFinding{rule, fmt.Sprintf(format, args...)})
}

// jsSource is one file with its comments blanked, and a second view with
// the contents of its strings and regular expressions blanked too. Both keep
// every byte's offset.
type jsSource struct {
	name       string
	text, code string
}

func (s jsSource) at(offset int) string {
	return fmt.Sprintf("%s:%d", s.name, strings.Count(s.text[:offset], "\n")+1)
}

// jsKeywords may come before a regular expression, where a name would make
// "/" a division.
var jsKeywords = []string{"return", "typeof", "case", "of", "in", "delete", "void", "throw", "new", "instanceof", "else", "do", "yield", "await"}

type jsBlanker struct {
	src        string
	text, code []byte
	i          int
	// jsx: the file holds markup. A "/" beside "<" or ">" closes a tag, and
	// a quote that does not close on its line is an apostrophe in text.
	jsx bool
}

func blank(b []byte, from, to int) {
	for i := from; i < to && i < len(b); i++ {
		if b[i] != '\n' {
			b[i] = ' '
		}
	}
}

// scanTS reads a TypeScript file. In a .tsx file the text of the markup is
// read as code: a call written there as words would be found, which errs on
// the side of a finding.
func scanTS(name, src string) (jsSource, error) {
	b := &jsBlanker{src: src, text: []byte(src), code: []byte(src), jsx: strings.HasSuffix(name, ".tsx")}
	if err := b.scan(false); err != nil {
		return jsSource{}, fmt.Errorf("%s: %w", name, err)
	}
	s := jsSource{name: name, text: string(b.text), code: string(b.code)}
	if b.jsx {
		return s, nil // text in markup may hold a lone bracket
	}
	for _, pair := range []string{"()", "{}", "[]"} {
		if strings.Count(s.code, pair[:1]) != strings.Count(s.code, pair[1:]) {
			return jsSource{}, fmt.Errorf("%s: unbalanced %s: the scanner lost its place", name, pair)
		}
	}
	return s, nil
}

// scan reads code to the end, or in a template's ${ } to the closing brace.
func (b *jsBlanker) scan(inTemplate bool) error {
	depth := 0
	last := "" // the last token, to tell a regular expression from a division
	for b.i < len(b.src) {
		c := b.src[b.i]
		next := byte(0)
		if b.i+1 < len(b.src) {
			next = b.src[b.i+1]
		}
		switch {
		case c == '/' && next == '/':
			end := strings.IndexByte(b.src[b.i:], '\n')
			if end < 0 {
				end = len(b.src) - b.i
			}
			blank(b.text, b.i, b.i+end)
			blank(b.code, b.i, b.i+end)
			b.i += end
			continue
		case c == '/' && next == '*':
			end := strings.Index(b.src[b.i+2:], "*/")
			if end < 0 {
				return fmt.Errorf("unterminated comment")
			}
			blank(b.text, b.i, b.i+end+4)
			blank(b.code, b.i, b.i+end+4)
			b.i += end + 4
			continue
		case c == '"' || c == '\'' || c == '/' && regexpMayStart(last) && (!b.jsx || (last != "<" && next != '>')):
			closed, err := b.literal(c)
			if err != nil {
				return err
			}
			if closed {
				last = ")"
				continue
			}
		case c == '`':
			if err := b.template(); err != nil {
				return err
			}
			last = ")"
			continue
		case isJSWord(c):
			start := b.i
			for b.i < len(b.src) && isJSWord(b.src[b.i]) {
				b.i++
			}
			last = b.src[start:b.i]
			continue
		case c == '{':
			depth++
		case c == '}':
			if inTemplate && depth == 0 {
				return nil
			}
			depth--
		}
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			last = string(c)
		}
		b.i++
	}
	if inTemplate {
		return fmt.Errorf("unterminated template expression")
	}
	return nil
}

func isJSWord(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func regexpMayStart(last string) bool {
	if last == "" || slices.Contains(jsKeywords, last) {
		return true
	}
	return !isJSWord(last[0]) && last != ")" && last != "]" && last != "}"
}

// literal blanks a string or a regular expression in the code view.
func (b *jsBlanker) literal(quote byte) (bool, error) {
	start, class := b.i, false
	for b.i++; b.i < len(b.src); b.i++ {
		switch c := b.src[b.i]; {
		case c == '\\':
			b.i++
		case c == '\n':
			if b.jsx {
				b.i = start
				return false, nil
			}
			return false, fmt.Errorf("unterminated literal on line %d", strings.Count(b.src[:start], "\n")+1)
		case quote == '/' && c == '[':
			class = true
		case quote == '/' && c == ']':
			class = false
		case c == quote && !class:
			blank(b.code, start+1, b.i)
			b.i++
			return true, nil
		}
	}
	if b.jsx {
		b.i = start
		return false, nil
	}
	return false, fmt.Errorf("unterminated literal at the end of the file")
}

func (b *jsBlanker) template() error {
	from := b.i + 1
	for b.i++; b.i < len(b.src); b.i++ {
		switch b.src[b.i] {
		case '\\':
			b.i++
		case '$':
			if b.i+1 < len(b.src) && b.src[b.i+1] == '{' {
				blank(b.code, from, b.i)
				b.i += 2
				if err := b.scan(true); err != nil {
					return err
				}
				from = b.i + 1
			}
		case '`':
			blank(b.code, from, b.i)
			b.i++
			return nil
		}
	}
	return fmt.Errorf("unterminated template")
}

// closing is the offset of the bracket that closes the one at open.
func closing(code string, open int) int {
	depth := 0
	for i := open; i < len(code); i++ {
		switch code[i] {
		case '(', '{', '[':
			depth++
		case ')', '}', ']':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return len(code) - 1
}

type jsArg struct{ text, code string }

// args splits the arguments of the call whose "(" is at open.
func (s jsSource) args(open int) []jsArg {
	var out []jsArg
	end, from, depth := closing(s.code, open), open+1, 0
	add := func(to int) {
		if strings.TrimSpace(s.text[from:to]) != "" {
			out = append(out, jsArg{strings.TrimSpace(s.text[from:to]), strings.TrimSpace(s.code[from:to])})
		}
		from = to + 1
	}
	for i := open + 1; i < end; i++ {
		switch s.code[i] {
		case '(', '{', '[':
			depth++
		case ')', '}', ']':
			depth--
		case ',':
			if depth == 0 {
				add(i)
			}
		}
	}
	add(end)
	return out
}

// A pattern that starts with a word has no leading \b: a literal start lets
// regexp skip ahead, which the race detector needs. findWords adds the \b.
var (
	jsFetch       = regexp.MustCompile(`fetch\s*(?:\?\.)?\(`)
	jsRequest     = regexp.MustCompile(`request\s*(?:<[^()<>]*(?:<[^()<>]*>)?[^()<>]*>)?\s*(?:\?\.)?\(`)
	jsLiteralPath = regexp.MustCompile("^\"([^\"\\\\]*)\"$|^'([^'\\\\]*)'$|^`([^`\\\\$]*)`$")
	jsTimer       = regexp.MustCompile(`set(Interval|Timeout)\s*(?:\?\.)?\(`)
	jsReference   = regexp.MustCompile(`^[\w$]+(?:\??\.[\w$]+)*$`)
	jsCalled      = regexp.MustCompile(`([\w$]+)\s*(?:\?\.)?\(`)
	jsAlwaysReads = regexp.MustCompile(`\bfetch\b|\bXMLHttpRequest\b|\bEventSource\b`)
	jsBusPort     = regexp.MustCompile(`(?:\bport|\bport\([^()]*\))\s*\.\s*$`)
	jsDeclaration = regexp.MustCompile(`(?:\bfunction\s+|^\s*(?:(?:private|public|protected|static|async)\s+)*)$`)

	jsOtherReads = []*regexp.Regexp{regexp.MustCompile(`XMLHttpRequest\b`), regexp.MustCompile(`sendBeacon\b`), regexp.MustCompile(`importScripts\b`)}
	jsStreams    = []*regexp.Regexp{regexp.MustCompile(`EventSource\b`), regexp.MustCompile(`WebSocket\b`)}
	jsHubs       = []*regexp.Regexp{regexp.MustCompile(`SharedWorker\s*\(`), regexp.MustCompile(`new\s+(?:[\w$]+\.)?Worker\b`), regexp.MustCompile(`createHub\s*\(`)}

	tsStreamImport = regexp.MustCompile(`import\s*\{([^}]*)\}\s*from\s*'[./\w-]*events/stream'`)
	tsLiveStates   = regexp.MustCompile(`export interface LiveStates \{([^}]*)\}`)
	tsStateKey     = regexp.MustCompile(`([\w$]+)\s*:`)
	// Between a function's parameters and its body: a return type, an arrow, or nothing.
	tsBeforeBody = regexp.MustCompile(`^\s*(?::[^=;{]+)?(?:=>)?\s*$`)
)

// findWords are the matches of re that begin a word.
func findWords(re *regexp.Regexp, code string) [][]int {
	var out [][]int
	for _, m := range re.FindAllStringSubmatchIndex(code, -1) {
		if m[0] == 0 || !isJSWord(code[m[0]-1]) {
			out = append(out, m)
		}
	}
	return out
}

// bodies are the bodies of the functions of the file called name: declared
// with "function", assigned to a const, let or var, or a method of a class.
func (s jsSource) bodies(name string) []string {
	declared := regexp.MustCompile(`(?m)(?:\bfunction\s+|\b(?:const|let|var)\s+|^[ \t]*(?:(?:private|public|protected|static|async)\s+)*)` + regexp.QuoteMeta(name) + `\s*(?:=\s*(?:async\s*)?(?:function\b[^(]*)?)?\(`)
	var out []string
	for _, m := range declared.FindAllStringIndex(s.code, -1) {
		params := closing(s.code, m[1]-1)
		rest := s.code[params+1:]
		line := strings.IndexByte(rest, '\n')
		if line < 0 {
			line = len(rest)
		}
		// A body follows the parameters on the same line: after a return type and "=>", or at once.
		if brace := strings.IndexByte(rest[:line], '{'); brace >= 0 && tsBeforeBody.MatchString(rest[:brace]) {
			open := params + 1 + brace
			out = append(out, s.code[open:closing(s.code, open)+1])
		} else if strings.Contains(rest[:line], "=>") {
			out = append(out, rest[:line]) // an arrow without braces
		}
	}
	return out
}

// isRead reports whether a request call with args sends no body, so is a GET.
func isRead(args []jsArg) bool {
	return len(args) < 2 || args[1].code == "undefined" || args[1].code == "void 0"
}

// checkReads is rule 2 for one file.
func checkReads(sc *panelScan, s jsSource) {
	if !slices.Contains(fetchFiles, s.name) {
		for _, m := range findWords(jsFetch, s.code) {
			sc.report(panelRuleRead, "%s calls fetch: only %s may, and every other file reaches the daemon through the host part's request", s.at(m[0]), strings.Join(fetchFiles, ", "))
		}
	}
	for _, re := range jsOtherReads {
		for _, m := range findWords(re, s.code) {
			sc.report(panelRuleRead, "%s uses %s: the console reads through the host part's request only", s.at(m[0]), strings.TrimSpace(s.code[m[0]:m[1]]))
		}
	}
	for _, m := range findWords(jsRequest, s.code) {
		before := s.code[:m[0]]
		// A declaration of a method called request, and a request of the parts' own bus.
		if jsDeclaration.MatchString(before[strings.LastIndexByte(before, '\n')+1:]) || jsBusPort.MatchString(before) {
			continue
		}
		args := s.args(m[1] - 1)
		if len(args) == 0 || !isRead(args) {
			continue
		}
		literal := jsLiteralPath.FindStringSubmatch(args[0].text)
		if literal == nil {
			sc.report(panelRuleRead, "%s reads a route that is not a string (%s): this check cannot tell what it reads", s.at(m[0]), args[0].text)
			continue
		}
		route := literal[1] + literal[2] + literal[3]
		if !strings.HasPrefix(route, "api/") {
			continue // a command of the parts' bus
		}
		sc.reads[route] = true
		if _, allowed := readAllow[route]; !allowed && route != "api/state" {
			sc.report(panelRuleRead, "%s reads %s with a GET: a screen's state comes from the stream. Add a projection, or a row in readAllow with the reason", s.at(m[0]), route)
		}
	}
}

// timerFinds says what a timer's callback, or a function it names, does that
// a timer may not: any request for an interval, a read for a timeout.
func (s jsSource) timerFinds(interval bool, code string) string {
	if m := jsAlwaysReads.FindString(code); m != "" {
		return m
	}
	for _, m := range findWords(jsRequest, code) {
		open := strings.Index(s.code, code) + m[1] - 1
		if interval || isRead(s.args(open)) {
			return "request"
		}
	}
	return ""
}

// checkTimers is rule 3 for one file.
func checkTimers(sc *panelScan, s jsSource) {
	for _, m := range findWords(jsTimer, s.code) {
		interval := s.code[m[2]:m[3]] == "Interval"
		if interval {
			sc.intervals[s.name] = true
		}
		args := s.args(m[1] - 1)
		if len(args) == 0 {
			continue
		}
		callback := args[0].code
		kind := map[bool]string{true: "setInterval", false: "setTimeout"}[interval]
		if found := s.timerFinds(interval, callback); found != "" {
			sc.report(panelRuleTimer, "%s: a %s calls %s: a timer may redraw, and may not ask the daemon", s.at(m[0]), kind, found)
			continue
		}
		var names []string
		if jsReference.MatchString(callback) {
			names = append(names, callback[strings.LastIndexByte(callback, '.')+1:])
		}
		// A timeout an event starts may run a function that reads: a changed
		// configuration is loaded again a moment after its event. A timeout
		// that names its function is a poll.
		if interval {
			for _, call := range jsCalled.FindAllStringSubmatch(callback, -1) {
				names = append(names, call[1])
			}
		}
		for _, name := range names {
			for _, body := range s.bodies(name) {
				if found := s.timerFinds(interval, body); found != "" {
					sc.report(panelRuleTimer, "%s: a %s runs %s, which calls %s: a timer may redraw, and may not ask the daemon", s.at(m[0]), kind, name, found)
				}
			}
		}
	}
}

// checkStream is rule 4 for one file.
func checkStream(sc *panelScan, s jsSource) {
	for _, re := range jsStreams {
		for _, m := range findWords(re, s.code) {
			sc.report(panelRuleStream, "%s names %s: the console has one stream, the event client's", s.at(m[0]), strings.TrimSpace(s.code[m[0]:m[1]]))
		}
	}
	if !slices.Contains(streamFiles, s.name) {
		for _, re := range jsHubs {
			for _, m := range findWords(re, s.code) {
				sc.report(panelRuleStream, "%s opens %s: only the event client (%s) opens a worker or a hub", s.at(m[0]), strings.TrimSpace(s.code[m[0]:m[1]]), streamFile)
			}
		}
	}
	if s.name == hostFile || s.name == streamFile {
		return
	}
	for _, m := range tsStreamImport.FindAllStringSubmatch(s.text, -1) {
		for _, name := range strings.Split(m[1], ",") {
			if strings.Fields(strings.TrimPrefix(strings.TrimSpace(name), "type "))[0] == "connect" && !strings.HasPrefix(strings.TrimSpace(name), "type ") {
				sc.report(panelRuleStream, "%s imports the event client's connect: only the host part (%s) connects the stream", s.name, hostFile)
			}
		}
	}
}

// checkTopics is rule 1: what the host part keeps from the stream.
func checkTopics(sc *panelScan, sources map[string]jsSource) error {
	host, ok := sources[hostFile]
	if !ok {
		return fmt.Errorf("the console has no %s", hostFile)
	}
	connects := findWords(regexp.MustCompile(`connectEvents\s*\(`), host.code)
	if len(connects) != 1 {
		sc.report(panelRuleStream, "%s connects the event client %d times, want once", hostFile, len(connects))
		if len(connects) == 0 {
			return nil
		}
	}
	open := connects[0][1] - 1
	options := host.text[open : closing(host.code, open)+1]
	optionsCode := host.code[open : closing(host.code, open)+1]
	handler := func(name string) string {
		i := strings.Index(optionsCode, name+"(")
		if i < 0 {
			return ""
		}
		params := closing(optionsCode, i+len(name))
		brace := params + strings.IndexByte(optionsCode[params:], '{')
		return options[brace : closing(optionsCode, brace)+1]
	}
	snapshot, delta := handler("onSnapshot"), handler("onDelta")
	if snapshot == "" || delta == "" {
		return fmt.Errorf("%s: the event client has no onSnapshot or no onDelta", hostFile)
	}
	i := strings.Index(optionsCode, "topics: () => [")
	if i < 0 {
		return fmt.Errorf("%s: the event client has no list of topics this check can read", hostFile)
	}
	list := i + len("topics: () => ")
	var raw []string
	for _, entry := range (jsSource{text: options, code: optionsCode}).args(list) {
		literal := jsLiteralPath.FindStringSubmatch(strings.ReplaceAll(entry.text, "${worktree}", panelWorktree))
		if literal == nil {
			return fmt.Errorf("%s: the topic %s is not a string this check can read", hostFile, entry.text)
		}
		raw = append(raw, literal[1]+literal[2]+literal[3])
	}
	topics, _, err := streamTopics(raw, panelRepo)
	if err != nil {
		return fmt.Errorf("the console refuses the host part's topics: %w", err)
	}
	projections := map[string]Projection{}
	for _, p := range repoProjections(&repoEvents{id: panelRepo}, nil, nil) {
		projections[p.Name()] = p
	}
	states := tsLiveStates.FindStringSubmatch(host.text)
	if states == nil {
		return fmt.Errorf("%s has no LiveStates this check can read", hostFile)
	}
	for _, key := range tsStateKey.FindAllStringSubmatch(states[1], -1) {
		sc.states = append(sc.states, key[1])
	}
	for _, name := range sc.states {
		projection, ok := projections[name]
		if !ok {
			sc.report(panelRuleTopic, "live state %q: no projection of the daemon is called that", name)
			continue
		}
		if !selects(topics, projection, ProjectionKey{Repo: panelRepo, Worktree: panelWorktree}) {
			sc.report(panelRuleTopic, "live state %q: the host part's topics do not select the %s projection", name, name)
		}
		if !strings.Contains(host.text, "['"+name+"', ") {
			sc.report(panelRuleTopic, "live state %q: FINDERS has no row that finds it in a frame", name)
		}
		reader := regexp.MustCompile(`useWireState\(\s*'` + name + `'|\blive\.` + name + `\b`)
		read := name == "tabs" && strings.Contains(snapshot, "tabs.receive(live.tabs)") && strings.Contains(delta, "tabs.receive(")
		for file, source := range sources {
			// The cheap checks are what the pattern needs to match at all; the pattern decides.
			if file != hostFile && file != "console/daemon.ts" && (strings.Contains(source.text, "useWireState(") || strings.Contains(source.text, "live."+name)) && reader.MatchString(source.text) {
				read = true
			}
		}
		if !read {
			sc.report(panelRuleTopic, "live state %q: no screen reads it (useWireState or host.store's live)", name)
		}
	}
	for _, at := range []struct{ name, text string }{{"onSnapshot", snapshot}, {"onDelta", delta}} {
		if !strings.Contains(at.text, " of FINDERS)") {
			sc.report(panelRuleTopic, "%s: %s does not take the states of FINDERS from the frame", hostFile, at.name)
		}
	}
	return nil
}

// checkPanels checks the four rules over the console's source files.
func checkPanels(files fs.FS) (*panelScan, error) {
	sc := &panelScan{reads: map[string]bool{}, intervals: map[string]bool{}}
	sources := map[string]jsSource{}
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !strings.HasSuffix(name, ".ts") && !strings.HasSuffix(name, ".tsx") || strings.HasSuffix(name, ".gen.ts") || strings.HasSuffix(name, ".d.ts") || strings.Contains(name, ".test.") {
			return nil
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		source, err := scanTS(name, string(data))
		if err != nil {
			return err
		}
		sources[name] = source
		return nil
	})
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(sources))
	for name := range sources {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		checkReads(sc, sources[name])
		checkTimers(sc, sources[name])
		checkStream(sc, sources[name])
	}
	if err := checkTopics(sc, sources); err != nil {
		return nil, err
	}
	return sc, nil
}

// sourceFiles is a copy of the console's source files, with each addition
// appended to the file of that name, or added as a new file.
func sourceFiles(t *testing.T, additions map[string]string) fstest.MapFS {
	t.Helper()
	out := fstest.MapFS{}
	source := os.DirFS(consoleSource)
	err := fs.WalkDir(source, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || (!strings.HasSuffix(name, ".ts") && !strings.HasSuffix(name, ".tsx")) {
			return err
		}
		data, err := fs.ReadFile(source, name)
		if err != nil {
			return err
		}
		out[name] = &fstest.MapFile{Data: data}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, added := range additions {
		if file, ok := out[name]; ok {
			out[name] = &fstest.MapFile{Data: append(slices.Clone(file.Data), []byte("\n"+added)...)}
		} else {
			out[name] = &fstest.MapFile{Data: []byte(added)}
		}
	}
	return out
}

func wantOneFinding(t *testing.T, additions map[string]string, rule int) {
	t.Helper()
	sc, err := checkPanels(sourceFiles(t, additions))
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.findings) != 1 || sc.findings[0].rule != rule {
		t.Errorf("findings = %v, want one of rule %d", sc.findings, rule)
	}
}

func TestEveryConsoleScreenIsEventDriven(t *testing.T) {
	sc, err := checkPanels(sourceFiles(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range sc.findings {
		t.Error(f)
	}
	// A scan that stops seeing the code would pass: these must be found.
	for route := range readAllow {
		if !sc.reads[route] {
			t.Errorf("readAllow has %q, which nothing reads", route)
		}
	}
	if !sc.reads["api/state"] {
		t.Error("the scan found no read of api/state")
	}
	for _, file := range []string{"console/screens/ai/draft.ts", "console/screens/ai/sessions.ts", "console/screens/overview/live.ts"} {
		if !sc.intervals[file] {
			t.Errorf("the scan found no setInterval in %s", file)
		}
	}
	want := []string{"activity", "ai", "approvals", "harnesses", "overview", "plugins", "settings", "tabs", "timeline"}
	got := slices.Clone(sc.states)
	sort.Strings(got)
	if !slices.Equal(got, want) {
		t.Errorf("the host part keeps the states %v, want %v: a new state needs a projection, a topic and a reader", got, want)
	}
}

// The scan is of text, so these pin what it must and must not find.
func TestConsoleEventScan(t *testing.T) {
	const screen = "console/screens/plugins/model.ts"
	for _, c := range []struct {
		name, file, added string
		rule              int // 0: nothing is wrong
	}{
		{"a timer that names its function", screen, `async function poll() { await host.request('api/state'); } setInterval(poll, 5000);`, panelRuleTimer},
		{"a timer that calls its function", screen, `const poll = () => host.request('api/state'); setInterval(() => poll(), 5000);`, panelRuleTimer},
		{"a timer that calls its method", screen, "class Poller {\n  start() { setInterval(() => { this.poll(); }, 5000); }\n  private async poll(): Promise<void> { await this.host.request('api/state'); }\n}", panelRuleTimer},
		{"a timeout that polls", screen, `function poll() { void host.request('api/state'); setTimeout(poll, 5000); }`, panelRuleTimer},
		{"a read in a setTimeout", screen, `setTimeout(async () => { await host.request('api/state'); }, 5000);`, panelRuleTimer},
		{"an interval that writes", screen, `const save = () => host.request('api/x', {}); setInterval(save, 5000);`, panelRuleTimer},
		{"a delayed write", screen, `async function save() { await host.request('api/x', {}); } setTimeout(save, 100);`, 0},
		{"a read of a route with no projection", screen, `void host.request('api/plugins');`, panelRuleRead},
		{"a typed read", screen, `void host.request<{ plugins: unknown[] }>('api/plugins');`, panelRuleRead},
		{"an undefined body", screen, `void host.request('api/plugins', undefined);`, panelRuleRead},
		{"a route that is not a string", screen, `void host.request(route);`, panelRuleRead},
		{"fetch in a screen", screen, `void fetch('api/plugins');`, panelRuleRead},
		{"a read inside a template", screen, "const note = `${host.request('api/plugins')}`;", panelRuleRead},
		{"a write", screen, `void host.request('api/plugins/enable', { id });`, 0},
		{"a command of the parts' bus", screen, `port.request('config.undo'); sdk.port('ui').request(command);`, 0},
		{"a second stream", screen, `new EventSource('api/events');`, panelRuleStream},
		{"a second worker", screen, `new SharedWorker('assets/event-worker.js');`, panelRuleStream},
		{"a second client", "console/screens/plugins/stream.ts", `import { connect } from '../../events/stream'; connect({});`, panelRuleStream},
		{"a type of the event client", "console/screens/plugins/stream.ts", `import { type EventsClient } from '../../events/stream'; export type Client = EventsClient;`, 0},
		{"calls in comments and strings", screen, "// host.request('api/plugins')\n/* fetch('x') */ const re = /\\/\\/'\"`/g, s = \"new EventSource(x)\";", 0},
		{"calls in the text of a component", "console/organisms/Example.tsx", "export function Example() { return <p title=\"fetch('x')\">Don't poll the daemon's state here.</p>; }", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if c.rule != 0 {
				wantOneFinding(t, map[string]string{c.file: c.added}, c.rule)
				return
			}
			sc, err := checkPanels(sourceFiles(t, map[string]string{c.file: c.added}))
			if err != nil {
				t.Fatal(err)
			}
			if len(sc.findings) != 0 {
				t.Errorf("findings = %v, want none", sc.findings)
			}
		})
	}
	// A state that has no projection, or loses its way from the stream to a screen, is reported.
	for _, c := range []struct{ name, file, old, with, want string }{
		{"a state with no projection", hostFile, `harnesses: unknown }`, `harnesses: unknown; queue: unknown }`, `live state "queue": no projection`},
		{"a projection no topic selects", hostFile, `'*/*/ai.session.**', '*/*/ai.delegate.**', '*/*/ai.compare.**', '*/*/ai.draft.**'`, `'*/*/zz.**'`, "topics do not select the ai projection"},
		{"a state no frame fills", hostFile, `['ai', repo('ai')],`, ``, `live state "ai": FINDERS has no row`},
		{"a handler that drops the states", hostFile, "let live = store.get().live;\n        for (const [name, find] of FINDERS) {", "let live = store.get().live;\n        for (const [name, find] of [] as Array<[keyof LiveStates, (e: StateEntry) => boolean]>) {", "onDelta does not take the states of FINDERS"},
		{"a state no screen reads", "console/organisms/HarnessesScreen.tsx", `useWireState('harnesses')`, `useWireState('plugins')`, `live state "harnesses": no screen reads it`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			files := sourceFiles(t, nil)
			text := string(files[c.file].Data)
			if !strings.Contains(text, c.old) {
				t.Fatalf("%s has no %s", c.file, c.old)
			}
			files[c.file] = &fstest.MapFile{Data: []byte(strings.ReplaceAll(text, c.old, c.with))}
			sc, err := checkPanels(files)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(sc.findings, func(f panelFinding) bool { return f.rule == panelRuleTopic && strings.Contains(f.text, c.want) }) {
				t.Errorf("findings = %v, want one of rule 1 with %q", sc.findings, c.want)
			}
		})
	}
}
