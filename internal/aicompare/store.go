package aicompare

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/filelock"
)

// The compare store is <home>/ai/compares: one folder per compare holding
// compare.json and runs/<harness>.diff and .test. Every file
// is 0600 and every folder 0700. Every change holds <home>/ai/compares.lock
// (never the session store's lock, which Store.CreateGroup takes) and
// replaces the file by rename, so a reader without the lock, such as the
// session layer's directory rule, always sees a whole file.

// ErrNotFound: no compare of that ID in the caller's repository.
var ErrNotFound = errors.New("aicompare: no such compare")

// Dir is a compare's folder.
func Dir(home string, id ID) string { return filepath.Join(home, "ai", "compares", string(id)) }

func recordPath(home string, id ID) string { return filepath.Join(Dir(home, id), "compare.json") }

// RunFile is a run's stored diff (ext "diff") or test output tail ("test").
func RunFile(home string, id ID, harness, ext string) string {
	return filepath.Join(Dir(home, id), "runs", harness+"."+ext)
}

func ensureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700) //nolint:gosec // a folder needs its search bit; 0700 is owner-only
}

// writeFile replaces path with data, 0600, by rename.
func writeFile(path string, data []byte) error {
	if err := ensureDir(filepath.Dir(path)); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// withLock runs fn holding <home>/ai/compares.lock.
func withLock(home string, fn func() error) error {
	dir := filepath.Join(home, "ai")
	if err := ensureDir(dir); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "compares.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := filelock.Exclusive(f); err != nil {
		return err
	}
	return fn()
}

// testingLock is the lock a process running a compare's tests holds while
// they run. A compare in state testing whose lock is free was left by a
// crash.
func testingLock(home string, id ID) string { return filepath.Join(Dir(home, id), "testing.lock") }

// holdTesting takes the testing lock without waiting. The returned func
// releases it; ok is false when another process holds it.
func holdTesting(home string, id ID) (release func(), ok bool, err error) {
	f, err := os.OpenFile(testingLock(home, id), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	ok, err = filelock.TryExclusive(f)
	if err != nil || !ok {
		_ = f.Close()
		return nil, false, err
	}
	return func() { _ = f.Close() }, true, nil
}

// testingHeld reports whether a process holds the compare's testing lock.
func testingHeld(home string, id ID) bool {
	f, err := os.OpenFile(testingLock(home, id), os.O_RDWR, 0o600)
	if err != nil {
		return false // no lock file: no test has run
	}
	defer func() { _ = f.Close() }()
	ok, err := filelock.TryExclusive(f)
	return err != nil || !ok
}

// Load reads one compare record.
func Load(home string, id ID) (Compare, error) {
	if !ValidID(string(id)) {
		return Compare{}, ErrNotFound
	}
	b, err := readRecord(home, id)
	if errors.Is(err, fs.ErrNotExist) {
		return Compare{}, ErrNotFound
	}
	if err != nil {
		return Compare{}, fmt.Errorf("aicompare: %s: %w", id, err)
	}
	var c Compare
	if err := json.Unmarshal(b, &c); err != nil {
		return Compare{}, fmt.Errorf("aicompare: %s: %w", id, err)
	}
	if c.ID != id {
		return Compare{}, fmt.Errorf("aicompare: %s holds the record of %s", id, c.ID)
	}
	if err := validRuns(c); err != nil {
		return Compare{}, err
	}
	return c, nil
}

// runDir is the name of a run's worktree folder. git names a worktree
// after its folder and the safe add refuses a name the repository already
// uses, so the folder carries the compare ID: a second compare with the
// same harness, or the person's own "claude" worktree, does not clash.
func runDir(id ID, harness string) string { return harness + "-" + string(id) }

// validRuns refuses a record whose runs do not name the compare's own
// worktrees and branches: compare.json sits in a folder a same-user process
// (a run's harness) can write, and discard removes, and tests run in, what
// it names. Each run's harness is a valid ID, used once; its branch is
// compare/<id>/<harness>; its worktree is an absolute, clean path ending in
// compare/<id>/<harness>-<id> with no link in those three parts, outside
// the repository's primary checkout.
func validRuns(c Compare) error {
	bad := func(i int, why string) error {
		return refuse(CodeRecord, fmt.Sprintf("The record of compare %s was changed: run %d %s.", c.ID, i+1, why),
			"Check its worktrees with git worktree list and remove them yourself.")
	}
	seen := map[string]bool{}
	for i, r := range c.Runs {
		if !validHarness(r.Harness) || seen[r.Harness] {
			return bad(i, "has no valid harness ID")
		}
		seen[r.Harness] = true
		if r.Branch != "compare/"+string(c.ID)+"/"+r.Harness {
			return bad(i, "names another branch")
		}
		suffix := string(filepath.Separator) + filepath.Join("compare", string(c.ID), runDir(c.ID, r.Harness))
		wt := r.Worktree
		if !filepath.IsAbs(wt) || filepath.Clean(wt) != wt || !strings.HasSuffix(wt, suffix) {
			return bad(i, "names another worktree")
		}
		// No link in compare/<id>/<harness>-<id>: the resolved worktree is the
		// resolved parent of compare/ with those three parts appended.
		parent := filepath.Dir(filepath.Dir(filepath.Dir(wt)))
		if _, err := os.Lstat(wt); err == nil && resolved(wt) != filepath.Join(resolved(parent), "compare", string(c.ID), runDir(c.ID, r.Harness)) {
			return bad(i, "names a worktree through a link")
		}
		if c.Common != "" && inside(wt, filepath.Dir(c.Common)) {
			return bad(i, "names a folder inside the primary checkout")
		}
	}
	return nil
}

// readRecord reads compare.json: the compare's folder must be a folder,
// not a link, and the record a regular file (readRegular).
func readRecord(home string, id ID) ([]byte, error) {
	fi, err := os.Lstat(Dir(home, id))
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, errNotRegular
	}
	return readRegular(recordPath(home, id), maxRecord)
}

func exists(home string, id ID) bool {
	_, err := os.Lstat(Dir(home, id))
	return err == nil
}

func save(home string, c Compare) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(recordPath(home, c.ID), append(b, '\n'))
}

// update applies fn to the record under the lock.
func update(home string, id ID, fn func(*Compare) error) (Compare, error) {
	var out Compare
	err := withLock(home, func() error {
		c, err := Load(home, id)
		if err != nil {
			return err
		}
		if err := fn(&c); err != nil {
			return err
		}
		if c.ID != id {
			return errors.New("aicompare: an update may not change the ID")
		}
		if err := save(home, c); err != nil {
			return err
		}
		out = c
		return nil
	})
	return out, err
}

// List returns the compares of the repository whose common git directory
// is common, newest first. A record that cannot be read or is refused
// (record_changed) is listed as Invalid with its folder's ID, never
// omitted (phase 11 P9.11): in this repository when the record names it,
// and in every repository when its repository cannot be read from it.
func List(home, common string) ([]Compare, error) {
	entries, err := os.ReadDir(filepath.Join(home, "ai", "compares"))
	if errors.Is(err, fs.ErrNotExist) {
		return []Compare{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Compare{}
	for _, e := range entries {
		if !e.IsDir() || !ValidID(e.Name()) {
			continue
		}
		id := ID(e.Name())
		c, err := Load(home, id)
		switch {
		case errors.Is(err, ErrNotFound):
			continue // a folder with no record is no compare
		case err != nil:
			if named, ok := recordRepository(home, id); ok && !sameDir(named, common) {
				continue
			}
			out = append(out, Invalid(id, CodeRecord))
			continue
		case !sameDir(c.Common, common):
			continue
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Compare) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(string(a.ID), string(b.ID))
	})
	return out, nil
}

// Invalid is the listing of a record nothing trusts: its ID, the state
// invalid and why. No field of the file is shown.
func Invalid(id ID, code string) Compare {
	return Compare{ID: id, State: StateInvalid, Code: code, Runs: []Run{}}
}

// recordRepository is the common directory a refused record names, when
// it can be read: only to list it under that repository.
func recordRepository(home string, id ID) (string, bool) {
	b, err := readRecord(home, id)
	if err != nil {
		return "", false
	}
	var r struct {
		Common string `json:"common"`
	}
	if json.Unmarshal(b, &r) != nil || r.Common == "" || !filepath.IsAbs(r.Common) {
		return "", false
	}
	return r.Common, true
}

// readRunFile reads at most max bytes of a stored run file: the start of a
// diff, the end of a test tail. The stored text is already sanitized; it is
// sanitized again because the file sits in a folder a same-user process
// could write.
func readRunFile(home string, id ID, harness, ext string, max int, tail bool) string {
	if !validHarness(harness) {
		return ""
	}
	if fi, err := os.Lstat(Dir(home, id)); err != nil || !fi.IsDir() {
		return ""
	}
	if fi, err := os.Lstat(filepath.Dir(RunFile(home, id, harness, ext))); err != nil || !fi.IsDir() {
		return ""
	}
	b, err := readRegular(RunFile(home, id, harness, ext), maxRunFile)
	if err != nil {
		return ""
	}
	s := aisession.Sanitize(string(b), 0)
	if tail {
		return aisession.ClampStart(s, max)
	}
	return aisession.Clamp(s, max)
}

// sameDir compares two directories with links resolved.
func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return resolved(a) == resolved(b)
}

func resolved(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// inside reports whether path is dir or below it, with links resolved.
func inside(path, dir string) bool {
	rel, err := filepath.Rel(resolved(dir), resolved(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
