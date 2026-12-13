package aisession

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Helms-AI/agentflow/internal/acp"
	"github.com/Helms-AI/agentflow/internal/filelock"
)

// Store file names ("Phase 7 session store and retention").
const (
	storeDir       = "ai"
	sessionsDir    = "sessions"
	lockFile       = "sessions.lock"
	sessionFile    = "session.json"
	transcriptFile = "transcript.jsonl"
	asksDir        = "asks"
	answerKeyFile  = "answer.key"
	hostLogFile    = "host.log"
	heartbeatFile  = "host.heartbeat"
	cancelFile     = "cancel.json"
	harnessPIDFile = "harness.pid"
	terminalsFile  = "terminals.json"
	claimFile      = "host.claim"
	claimTokenFile = "host.token" // SHA-256 of the claim token, hex
)

// ErrNoSession: no session has this ID.
var ErrNoSession = errors.New("aisession: no such session")

// ErrBadTransition: the state change is not in Transitions.
var ErrBadTransition = errors.New("aisession: state change not allowed")

// fileStore is the Store under <home>/ai.
type fileStore struct {
	dir string // <home>/ai
	now func() time.Time

	mu   sync.Mutex // in-process, around the file lock
	tmu  sync.Mutex // transcript appends, and seqs and full
	seqs map[ID]seqAt
	full map[ID]bool
}

// OpenStore opens (and creates, 0700) the session store of an agentflow
// home. It needs no Options: the AI projection uses it.
func OpenStore(home string) (Store, error) { return openStore(home, time.Now) }

func openStore(home string, now func() time.Time) (*fileStore, error) {
	if home == "" || !filepath.IsAbs(home) {
		return nil, errors.New("aisession: the agentflow home must be an absolute path")
	}
	s := &fileStore{dir: filepath.Join(home, storeDir), now: now, seqs: map[ID]seqAt{}, full: map[ID]bool{}}
	if err := mkdirPrivate(filepath.Join(s.dir, sessionsDir)); err != nil {
		return nil, err
	}
	return s, nil
}

func mkdirPrivate(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700) //nolint:gosec // G302: a directory needs its search bit; 0700 is owner-only
}

func (s *fileStore) Dir(id ID) string { return filepath.Join(s.dir, sessionsDir, string(id)) }

func (s *fileStore) path(id ID, name ...string) string {
	return filepath.Join(append([]string{s.Dir(id)}, name...)...)
}

// locked runs fn under the store lock.
func (s *fileStore) locked(fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(filepath.Join(s.dir, lockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := filelock.Exclusive(f); err != nil {
		return err
	}
	return fn()
}

// writePrivate writes a 0600 file atomically.
func writePrivate(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func (s *fileStore) read(id ID) (Session, error) {
	if !ValidID(string(id)) {
		return Session{}, ErrNoSession
	}
	b, err := readGuarded(s.path(id, sessionFile), maxSessionFile)
	if errors.Is(err, fs.ErrNotExist) {
		return Session{}, ErrNoSession
	}
	if err != nil {
		return Session{}, err
	}
	var out Session
	if err := json.Unmarshal(b, &out); err != nil || out.ID != id {
		return Session{}, fmt.Errorf("aisession: %s: session.json does not load", id)
	}
	return out, nil
}

// maxSessionFile bounds what is read of a session.json.
const maxSessionFile = 1 << 20

// readGuarded reads the regular file at path, at most max bytes. It never
// waits and never follows a link: a FIFO, a link, a folder or any other
// file that is not regular is refused at once (phase 11 B.4), as is a file
// longer than max.
func readGuarded(path string, max int64) ([]byte, error) {
	f, err := openHistoryFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errNotRegularFile
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errors.New("aisession: the file is too large")
	}
	return b, nil
}

// maxStoredFile bounds a JSON file agentflow wrote for a session (a
// draft, its targets, a delegation or compare record), and maxUsageLedger
// the usage ledger, when they are read back with readGuarded (phase 11 B.4).
const (
	maxStoredFile  = 8 << 20
	maxUsageLedger = 64 << 20
)

// askGrowth bounds how many bytes of an ask file one byte of the ACP
// frame that carried the request can become. A request is never
// shortened: each value is marked (U+0085, two bytes, is written
// "<U+0085>", 4 times as long; a "'" in a command line is quoted as
// '\” and JSON-escaped, 5 times; a DEL in the harness's description or an
// option name, one byte in the frame, is "<U+007F>", 8 times), and a
// write's path is kept three times (paths, resolved paths, the diff
// header): at most 12. The file is written without HTML escaping, which
// would make a mark 17 bytes.
const askGrowth = 16

// maxAskFile bounds an ask or answer file read back: the largest request
// the transport carries, grown by askGrowth, so every ask agentflow writes
// can be read, shown and answered.
func maxAskFile() int64 { return int64(acp.SessionLimits.MaxFrame) * askGrowth }

// errNotRegularFile: something other than a regular file sits where a
// file is expected.
var errNotRegularFile = errors.New("aisession: not a regular file")

func (s *fileStore) write(sess Session) error {
	b, err := json.MarshalIndent(sess, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(s.path(sess.ID, sessionFile), append(b, '\n'))
}

// heartbeat is the newest sign of life: the host's heartbeat file, the
// host's start or the record's creation.
func (s *fileStore) heartbeat(sess Session) time.Time {
	t := sess.CreatedAt
	if sess.Host.StartedAt.After(t) {
		t = sess.Host.StartedAt
	}
	if sess.Host.Heartbeat.After(t) {
		t = sess.Host.Heartbeat
	}
	if info, err := os.Stat(s.path(sess.ID, heartbeatFile)); err == nil && info.ModTime().After(t) {
		t = info.ModTime()
	}
	return t
}

func (s *fileStore) stale(sess Session, now time.Time) bool {
	return sess.State != StateEnded && now.Sub(s.heartbeat(sess)) > HeartbeatLost
}

// endLost ends a session whose host stopped beating, under the lock.
func (s *fileStore) endLost(sess *Session, now time.Time) {
	sess.State, sess.Code = StateEnded, CodeHostLost
	t := now
	sess.EndedAt = &t
	_ = s.write(*sess)
	killLostHarness(s.path(sess.ID, harnessPIDFile))
	killLostTerminals(s.path(sess.ID, terminalsFile))
	// Phase 11 (A.2): no host is left to say so, so the store writes each
	// queued turn the lost session drops into its transcript.
	if dropped := s.dropQueueLocked(sess.ID, true); len(dropped) > 0 {
		_, _ = s.Append(sess.ID, droppedItems(dropped, CodeHostLost)...)
	}
	s.removeEnded(sess.ID)
}

// removeEnded removes what no ended session keeps: its asks (write
// previews and env values), its TMPDIR and its answer key.
func (s *fileStore) removeEnded(id ID) {
	_ = os.RemoveAll(s.path(id, asksDir))
	_ = os.RemoveAll(s.path(id, "tmp"))
	_ = os.Remove(s.path(id, answerKeyFile))
	// Phase 10A: no queued turn or its prompt outlives the session.
	_ = os.RemoveAll(s.path(id, queueDir))
	// A draft's prompt and working folder live only while it runs.
	s.removeDraftTurn(id)
}

func (s *fileStore) listLocked() ([]Session, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, sessionsDir))
	if err != nil {
		return nil, err
	}
	now := s.now()
	var out []Session
	for _, e := range entries {
		if !e.IsDir() || !ValidID(e.Name()) {
			continue
		}
		sess, err := s.read(ID(e.Name()))
		if err != nil {
			continue
		}
		if s.stale(sess, now) {
			s.endLost(&sess, now)
		}
		out = append(out, sess)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// StateInvalid marks a session whose session.json does not load: a link,
// a FIFO, a folder or a file that is not a session record (phase 11 B.4).
// It is never a Session's state; InvalidSessions lists them.
const StateInvalid = "invalid"

// InvalidSession is a session directory whose record does not load. Only
// its ID is known: the record that would name its repository is what
// cannot be read, so every repository's ai status and ai history list it.
type InvalidSession struct {
	Session ID     `json:"session"`
	State   string `json:"state"` // StateInvalid
}

// InvalidSessions lists the sessions of st whose session.json does not
// load, by ID. It reads each record without waiting on it or following a
// link, so it returns at once whatever sits at the name. List and Get
// leave these sessions out, as before.
func InvalidSessions(st Store) []InvalidSession {
	s, ok := st.(*fileStore)
	if !ok {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(s.dir, sessionsDir))
	if err != nil {
		return nil
	}
	var out []InvalidSession
	for _, e := range entries {
		if !e.IsDir() || !ValidID(e.Name()) {
			continue
		}
		if _, err := s.read(ID(e.Name())); err != nil && !errors.Is(err, ErrNoSession) {
			out = append(out, InvalidSession{Session: ID(e.Name()), State: StateInvalid})
		}
	}
	return out
}

// List returns the store's sessions, newest first. Stubs (Elsewhere) are
// left out: they only count toward the caps.
func (s *fileStore) List() ([]Session, error) {
	var out []Session
	err := s.locked(func() error {
		all, err := s.listLocked()
		for _, sess := range all {
			if !sess.Elsewhere {
				out = append(out, sess)
			}
		}
		return err
	})
	return out, err
}

func (s *fileStore) Get(id ID) (Session, error) {
	var out Session
	err := s.locked(func() error {
		sess, err := s.read(id)
		if err != nil {
			return err
		}
		if sess.Elsewhere {
			return ErrNoSession
		}
		if now := s.now(); s.stale(sess, now) {
			s.endLost(&sess, now)
		}
		out = sess
		return nil
	})
	return out, err
}

func (s *fileStore) Create(sess Session, prompt string, caps Caps) (Session, error) {
	out, err := s.CreateGroup([]Session{sess}, prompt, caps)
	if err != nil {
		return Session{}, err
	}
	return out[0], nil
}

// CreateGroup is Create for several records under one lock: each is
// counted against the caps with the ones before it counted as running and
// started this hour, and all are written, or none is (phase 9 compare).
// The prompt item is appended to each after the lock.
func (s *fileStore) CreateGroup(ss []Session, prompt string, caps Caps) ([]Session, error) {
	if len(ss) == 0 {
		return nil, errors.New("aisession: an empty group")
	}
	for _, sess := range ss {
		if !ValidID(string(sess.ID)) {
			return nil, errors.New("aisession: invalid session ID")
		}
	}
	err := s.locked(func() error {
		all, err := s.listLocked()
		if err != nil {
			return err
		}
		now := s.now()
		counted := slices.Clone(all)
		for i := range ss {
			for _, o := range counted {
				if o.ID == ss[i].ID {
					return errors.New("aisession: the session exists")
				}
			}
			if err := checkCaps(counted, ss[i], caps, now); err != nil {
				return err
			}
			c := ss[i]
			c.State = StateStarting
			if c.CreatedAt.IsZero() {
				c.CreatedAt = now
			}
			counted = append(counted, c)
		}
		var made []ID
		undo := func() {
			for _, id := range made {
				_ = os.RemoveAll(s.Dir(id))
			}
		}
		for i := range ss {
			if err := s.createLocked(&ss[i], now); err != nil {
				undo()
				return err
			}
			made = append(made, ss[i].ID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]Session, 0, len(ss))
	for _, sess := range ss {
		limit := MaxPrompt
		if sess.IsDraft() || sess.Feature != "" {
			limit = MaxItemText // the manifest as text, not the prompt
		}
		first := Item{Kind: ItemPrompt, Text: Sanitize(prompt, limit), Turn: 1, Requester: TurnRequester(sess.StartedBy)}
		if _, err := s.Append(sess.ID, first); err != nil {
			return nil, err
		}
		got, err := s.Get(sess.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, got)
	}
	return out, nil
}

// createLocked writes one new record; the lock is held.
func (s *fileStore) createLocked(sess *Session, now time.Time) error {
	dir := s.Dir(sess.ID)
	for _, d := range []string{dir, filepath.Join(dir, asksDir), filepath.Join(dir, "tmp")} {
		if err := mkdirPrivate(d); err != nil {
			return err
		}
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	if err := writePrivate(filepath.Join(dir, answerKeyFile), key); err != nil {
		return err
	}
	sess.State = StateStarting
	if sess.CreatedAt.IsZero() {
		sess.CreatedAt = now
	}
	if sess.EnvNames == nil {
		sess.EnvNames = []string{}
	}
	if err := s.write(*sess); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, transcriptFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

// checkCaps counts the sessions of all (and caps' counts from elsewhere)
// against the caps for sess. Drafts and ai run sessions are counted apart
// for the per-worktree and hourly caps, and together for MaxRunning
// (phase 8). caps.Here and caps.Recent count sessions of sess's own kind.
func checkCaps(all []Session, sess Session, caps Caps, now time.Time) error {
	draft := sess.IsDraft()
	running, here, recent := caps.Running, caps.Here, caps.Recent
	for _, o := range all {
		if o.ID == sess.ID {
			continue
		}
		same := o.IsDraft() == draft
		if same && now.Sub(o.CreatedAt) < time.Hour {
			recent++
		}
		if o.State == StateEnded {
			continue
		}
		running++
		if same && sameDir(o.Worktree, sess.Worktree) {
			here++
		}
	}
	perWorktree, perHour := caps.PerWorktree, caps.StartsPerHour
	if draft {
		perWorktree, perHour = caps.DraftsPerWorktree, caps.DraftsPerHour
	}
	switch {
	case perWorktree > 0 && here >= perWorktree && draft:
		return &Refusal{Code: RefuseLimitDraftWorktree, Message: "A draft is already running in this worktree.", Fix: "Wait for it to end, or cancel it with agentflow ai cancel."}
	case perWorktree > 0 && here >= perWorktree:
		return &Refusal{Code: RefuseLimitWorktree, Message: "A session is already running in this worktree.", Fix: "Send it a follow-up with agentflow ai send, wait for it to end, or cancel it with agentflow ai cancel."}
	case caps.MaxRunning > 0 && running >= caps.MaxRunning:
		return &Refusal{Code: RefuseLimitRunning, Message: fmt.Sprintf("%d sessions are already running, the most ai.sessions.max_running allows.", running), Fix: "Wait for one to end, or cancel one with agentflow ai cancel."}
	case perHour > 0 && recent >= perHour && draft:
		return &Refusal{Code: RefuseLimitDraftRate, Message: fmt.Sprintf("%d drafts were started in the last hour, the most agentflow allows.", recent), Fix: "Try again later."}
	case perHour > 0 && recent >= perHour:
		return &Refusal{Code: RefuseLimitRate, Message: fmt.Sprintf("%d sessions were started in the last hour, the most agentflow allows.", recent), Fix: "Try again later."}
	}
	return nil
}

// precheck counts the caps for sess without writing anything: a draft's
// plan refuses early, and Create counts again under the lock.
func (s *fileStore) precheck(sess Session, caps Caps) error {
	return s.locked(func() error {
		all, err := s.listLocked()
		if err != nil {
			return err
		}
		return checkCaps(all, sess, caps, s.now())
	})
}

func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return resolvedPath(a) == resolvedPath(b) || filepath.Clean(a) == filepath.Clean(b)
}

func (s *fileStore) Update(id ID, fn func(*Session) error) (Session, error) {
	var out Session
	err := s.locked(func() error {
		sess, err := s.read(id)
		if err != nil {
			return err
		}
		before := sess
		if err := fn(&sess); err != nil {
			return err
		}
		if sess.ID != before.ID {
			return errors.New("aisession: a session ID never changes")
		}
		if sess.State != before.State && !slices.Contains(Transitions[before.State], sess.State) {
			return fmt.Errorf("%w: %s to %s", ErrBadTransition, before.State, sess.State)
		}
		if sess.State == StateEnded && sess.EndedAt == nil {
			t := s.now()
			sess.EndedAt = &t
		}
		out = sess
		return s.write(sess)
	})
	return out, err
}

// ---- transcript ----

// seqAt is the last sequence number this store wrote to a transcript and
// the file's size just after: another process may append between this
// store's appends, and a different size makes the store read the number
// again.
type seqAt struct {
	seq  int64
	size int64
}

// lastSeq is the largest sequence number in the transcript f, whose size
// is size: from the cache when the file has the size this store left it
// at, read from f otherwise. tmu and f's file lock are held.
func (s *fileStore) lastSeq(id ID, f *os.File, size int64) int64 {
	if c, ok := s.seqs[id]; ok && c.size == size {
		return c.seq
	}
	var last int64
	if _, err := f.Seek(0, io.SeekStart); err == nil {
		_ = scanItemsFrom(f, func(it Item) bool {
			last = max(last, it.Seq)
			return true
		})
	}
	return last
}

// forgetSeq drops id's cached sequence number.
func (s *fileStore) forgetSeq(id ID) {
	s.tmu.Lock()
	delete(s.seqs, id)
	s.tmu.Unlock()
}

// maxItemLine bounds one stored transcript line (phase 11): an item whose
// line would be longer keeps its text and loses its data, which is
// replaced by {"cut":true}.
const maxItemLine = 1 << 20

// cutData is the data an over-long item keeps.
var cutData = json.RawMessage(`{"cut":true}`)

// Append adds items to the transcript. The transcript's file lock is held
// for the append, across processes: the session's host and a reader that
// ends the session lost never give two items one sequence number.
func (s *fileStore) Append(id ID, items ...Item) ([]Item, error) {
	if !ValidID(string(id)) {
		return nil, ErrNoSession
	}
	s.tmu.Lock()
	defer s.tmu.Unlock()
	path := s.path(id, transcriptFile)
	f, err := openTranscriptAppend(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNoSession
		}
		return nil, err
	}
	defer f.Close() // releases the lock
	if err := filelock.Exclusive(f); err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	seq := s.lastSeq(id, f, size)
	var buf bytes.Buffer
	out := make([]Item, 0, len(items))
	for _, it := range items {
		seq++
		it.Seq = seq
		if it.Time.IsZero() {
			it.Time = s.now().UTC()
		}
		it.Text = Clamp(it.Text, MaxItemText)
		line, err := json.Marshal(it)
		if err != nil {
			return nil, err
		}
		if len(line) > maxItemLine {
			it.Data = cutData
			if line, err = json.Marshal(it); err != nil {
				return nil, err
			}
		}
		if size+int64(buf.Len()+len(line)+1) > MaxTranscript {
			// Past the limit text is dropped and counting goes on.
			if !s.full[id] {
				s.full[id] = true
				note, _ := json.Marshal(Item{Seq: seq, Time: it.Time, Kind: ItemInfo, Text: "transcript_truncated", Turn: it.Turn, Requester: it.Requester})
				buf.Write(note)
				buf.WriteByte('\n')
				seq++
				it.Seq = seq
			}
			it.Text, it.Data = "", nil
			line, _ = json.Marshal(it)
			if size+int64(buf.Len()+len(line)+1) > MaxTranscript+(1<<20) {
				out = append(out, it)
				continue
			}
		}
		buf.Write(line)
		buf.WriteByte('\n')
		out = append(out, it)
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		delete(s.seqs, id)
		return nil, err
	}
	s.seqs[id] = seqAt{seq: seq, size: size + int64(buf.Len())}
	return out, nil
}

// scanItems calls fn for each transcript item until it returns false.
// errNotRegularTranscript: something other than a regular file sits at a
// transcript's name.
var errNotRegularTranscript = errors.New("aisession: the transcript is not a regular file")

func scanItems(path string, fn func(Item) bool) error {
	// A link or a FIFO at the transcript is refused at once, never
	// followed or waited on (phase 11).
	f, err := openHistoryFile(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || extraLinks(info) {
		return errNotRegularTranscript
	}
	return scanItemsFrom(f, fn)
}

// maxScanLine is the longest transcript line read; a longer one (written
// before lines were bounded, or by something else) is skipped, and the
// lines after it are still read.
const maxScanLine = 4 << 20

// scanItemsFrom calls fn for each item read from r until it returns false.
func scanItemsFrom(r io.Reader, fn func(Item) bool) error {
	br := bufio.NewReaderSize(r, 64<<10)
	var line []byte
	long := false
	for {
		chunk, err := br.ReadSlice('\n')
		switch {
		case long:
		case len(line)+len(chunk) > maxScanLine:
			long, line = true, line[:0]
		default:
			line = append(line, chunk...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if !long && len(line) > 0 {
			var it Item
			if json.Unmarshal(line, &it) == nil && !fn(it) {
				return nil
			}
		}
		line, long = line[:0], false
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func (s *fileStore) Items(id ID, since int64, max int) ([]Item, error) {
	if !ValidID(string(id)) {
		return nil, ErrNoSession
	}
	if max <= 0 {
		max = 1000
	}
	out := []Item{}
	err := scanItems(s.path(id, transcriptFile), func(it Item) bool {
		if it.Seq > since {
			out = append(out, it)
		}
		return len(out) < max
	})
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	return out, err
}

func (s *fileStore) Tail(id ID, max, maxBytes int) ([]Item, bool, error) {
	if !ValidID(string(id)) {
		return nil, false, ErrNoSession
	}
	var all []Item
	err := scanItems(s.path(id, transcriptFile), func(it Item) bool {
		all = append(all, it)
		if len(all) > 4*max+64 {
			all = all[len(all)-max-1:]
		}
		return true
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, false, err
	}
	first := len(all)
	size := 0
	for first > 0 && len(all)-first < max {
		n := len(all[first-1].Text) + len(all[first-1].Data) + 64
		if size+n > maxBytes && first < len(all) {
			break
		}
		size += n
		first--
	}
	truncated := first > 0 || (len(all) > 0 && all[0].Seq > 1)
	return append([]Item{}, all[first:]...), truncated, nil
}

// ---- asks and answers ----

func (s *fileStore) askPath(id ID, ask, suffix string) (string, error) {
	if !ValidID(string(id)) || !validAskID(ask) {
		return "", ErrNoSession
	}
	return s.path(id, asksDir, ask+suffix), nil
}

func (s *fileStore) PutAsk(a AskRecord) error {
	p, err := s.askPath(a.Session, a.ID, ".json")
	if err != nil {
		return err
	}
	b, err := marshalAsk(a)
	if err != nil {
		return err
	}
	return writePrivate(p, b)
}

// marshalAsk is a's JSON without HTML escaping: a "<U+XXXX>" mark stays
// 8 bytes instead of 17 (see askGrowth).
func marshalAsk(a AskRecord) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(a); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

func (s *fileStore) GetAsk(id ID, ask string) (AskRecord, error) {
	p, err := s.askPath(id, ask, ".json")
	if err != nil {
		return AskRecord{}, err
	}
	b, err := readGuarded(p, maxAskFile())
	if err != nil {
		return AskRecord{}, err
	}
	var a AskRecord
	if err := json.Unmarshal(b, &a); err != nil || a.ID != ask || a.Session != id {
		return AskRecord{}, errors.New("aisession: the ask does not load")
	}
	return a, nil
}

func (s *fileStore) Asks(id ID) ([]AskRecord, error) {
	if !ValidID(string(id)) {
		return nil, ErrNoSession
	}
	entries, err := os.ReadDir(s.path(id, asksDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []AskRecord
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".answer.json") {
			continue
		}
		ask := strings.TrimSuffix(name, ".json")
		if !validAskID(ask) {
			continue
		}
		if _, ok, _ := s.ReadAnswer(id, ask); ok {
			continue
		}
		if a, err := s.GetAsk(id, ask); err == nil {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (s *fileStore) RemoveAsk(id ID, ask string) error {
	for _, suffix := range []string{".json", ".answer.json"} {
		p, err := s.askPath(id, ask, suffix)
		if err != nil {
			return err
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (s *fileStore) WriteAnswer(id ID, a AnswerRecord) error {
	p, err := s.askPath(id, a.Ask, ".answer.json")
	if err != nil {
		return err
	}
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return &Refusal{Code: AnswerAnswered, Message: "This request was already answered."}
		}
		return err
	}
	_, werr := f.Write(b)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

func (s *fileStore) ReadAnswer(id ID, ask string) (AnswerRecord, bool, error) {
	p, err := s.askPath(id, ask, ".answer.json")
	if err != nil {
		return AnswerRecord{}, false, err
	}
	b, err := readGuarded(p, maxAskFile())
	if errors.Is(err, fs.ErrNotExist) {
		return AnswerRecord{}, false, nil
	}
	if err != nil {
		return AnswerRecord{}, false, err
	}
	var a AnswerRecord
	if err := json.Unmarshal(b, &a); err != nil || a.Ask != ask {
		// A file that does not load is an answer that rejects.
		return AnswerRecord{Ask: ask, Decision: Deny}, true, nil
	}
	return a, true, nil
}

func (s *fileStore) AnswerKey(id ID) ([]byte, error) {
	if !ValidID(string(id)) {
		return nil, ErrNoSession
	}
	b, err := readGuarded(s.path(id, answerKeyFile), 64)
	if err != nil {
		return nil, err
	}
	if len(b) != 32 {
		return nil, errors.New("aisession: the answer key is not valid")
	}
	return b, nil
}

func (s *fileStore) RequestCancel(id ID, by Requester) error {
	if sess, err := s.read(id); err != nil {
		return err
	} else if sess.Elsewhere {
		return ErrNoSession
	}
	b, _ := json.Marshal(struct {
		By Requester `json:"by"`
		At time.Time `json:"at"`
	}{by, s.now().UTC()})
	f, err := os.OpenFile(s.path(id, cancelFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, werr := f.Write(b)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

func (s *fileStore) CancelRequested(id ID) bool {
	if !ValidID(string(id)) {
		return false
	}
	_, err := os.Stat(s.path(id, cancelFile))
	return err == nil
}

// beat writes the heartbeat file.
func (s *fileStore) beat(id ID) error {
	return writePrivate(s.path(id, heartbeatFile), []byte(s.now().UTC().Format(time.RFC3339Nano)+"\n"))
}

// dropTranscript deletes what keep_transcripts off does not keep: the
// transcript, the asks, host.log and answer.key.
func (s *fileStore) dropTranscript(id ID) {
	for _, n := range []string{transcriptFile, hostLogFile, hostLogFile + ".1", answerKeyFile} {
		_ = os.Remove(s.path(id, n))
	}
	_ = os.RemoveAll(s.path(id, asksDir))
}

// ---- retention ----

func (s *fileStore) Prune(keepDays int, keepTranscripts bool) error {
	if keepDays <= 0 {
		keepDays = DefaultKeepDays
	}
	return s.locked(func() error {
		all, err := s.listLocked()
		if err != nil {
			return err
		}
		now := s.now()
		var ended, drafts []Session
		for _, sess := range all {
			switch {
			case sess.Elsewhere:
				// A stub is needed only for the hourly start count.
				if sess.State == StateEnded && now.Sub(sess.CreatedAt) > time.Hour {
					_ = os.RemoveAll(s.Dir(sess.ID))
				}
			case sess.State == StateEnded && sess.IsDraft():
				drafts = append(drafts, sess)
			case sess.State == StateEnded:
				ended = append(ended, sess)
			}
		}
		// Ended drafts are kept at most DraftKeep and MaxDraftsKept, apart
		// from the sessions, so drafts never push session history out.
		keptDrafts := 0
		for _, sess := range drafts {
			end := sess.CreatedAt
			if sess.EndedAt != nil {
				end = *sess.EndedAt
			}
			if now.Sub(end) > DraftKeep || keptDrafts >= MaxDraftsKept {
				_ = os.RemoveAll(s.Dir(sess.ID))
				s.forgetSeq(sess.ID)
				continue
			}
			if !keepTranscripts {
				s.dropTranscript(sess.ID) // draft.json stays: it is the result
			}
			keptDrafts++
		}
		// ended is newest first.
		var total int64
		kept := 0
		for _, sess := range ended {
			end := sess.CreatedAt
			if sess.EndedAt != nil {
				end = *sess.EndedAt
			}
			size := dirSize(s.Dir(sess.ID))
			old := now.Sub(end) > time.Duration(keepDays)*24*time.Hour
			if old || kept >= MaxEndedKept || total+size > MaxStoreBytes {
				_ = os.RemoveAll(s.Dir(sess.ID))
				s.forgetSeq(sess.ID)
				continue
			}
			if !keepTranscripts {
				s.dropTranscript(sess.ID)
				size = dirSize(s.Dir(sess.ID))
			}
			kept++
			total += size
		}
		return nil
	})
}

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

// ---- stubs (Session.Elsewhere) ----

// putStub writes the stub of sess, a session stored in another agentflow
// home, under the lock the caller holds: only what the caps count.
func (s *fileStore) putStub(sess Session) error {
	if !ValidID(string(sess.ID)) {
		return errors.New("aisession: invalid session ID")
	}
	if err := mkdirPrivate(s.Dir(sess.ID)); err != nil {
		return err
	}
	return s.write(Session{ID: sess.ID, Worktree: sess.Worktree, State: StateStarting, Home: sess.Home, Kind: sess.Kind,
		EnvNames: []string{}, CreatedAt: sess.CreatedAt, Host: HostInfo{Mode: sess.Host.Mode, Heartbeat: sess.CreatedAt}, Elsewhere: true})
}

// beatStub keeps a stub alive while its session's host runs.
func (s *fileStore) beatStub(id ID) {
	if !ValidID(string(id)) {
		return
	}
	if _, err := os.Stat(s.path(id, sessionFile)); err == nil {
		_ = s.beat(id)
	}
}

// endStub marks a stub ended. It is kept for the hourly start count and
// pruned after that.
func (s *fileStore) endStub(id ID) {
	_ = s.locked(func() error {
		sess, err := s.read(id)
		if err != nil || !sess.Elsewhere || sess.State == StateEnded {
			return nil
		}
		t := s.now().UTC()
		sess.State, sess.EndedAt = StateEnded, &t
		return s.write(sess)
	})
}

// has reports whether the store holds a record for id.
func (s *fileStore) has(id ID) bool {
	if !ValidID(string(id)) {
		return false
	}
	_, err := os.Stat(s.path(id, sessionFile))
	return err == nil
}
