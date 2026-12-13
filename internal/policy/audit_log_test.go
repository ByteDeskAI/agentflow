package policy

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/filelock"
)

// fillAudit makes path a file of exactly size bytes, ending in a newline.
func fillAudit(t *testing.T, path string, size int64, mark string) []byte {
	t.Helper()
	data := bytes.Repeat([]byte("."), int(size))
	copy(data, mark)
	data[len(data)-1] = '\n'
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return data
}

func readAudit(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAuditLogRotatesAtTheLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")
	line := []byte(`{"n":1}` + "\n")
	first := fillAudit(t, path, AuditLogLimit-1, "first")

	// One byte under the limit: the append does not rotate.
	appendAuditLine(dir, line)
	if _, err := os.Lstat(path + ".1"); err == nil {
		t.Fatal("rotated under the limit")
	}
	old := append(append([]byte{}, first...), line...)
	if got := readAudit(t, path); !bytes.Equal(got, old) {
		t.Fatalf("audit.log is %d bytes, want %d", len(got), len(old))
	}

	// Now at or over it: the next append rotates first.
	next := []byte(`{"n":2}` + "\n")
	appendAuditLine(dir, next)
	if got := readAudit(t, path+".1"); !bytes.Equal(got, old) {
		t.Fatalf("audit.log.1 does not hold the old bytes exactly (%d bytes, want %d)", len(got), len(old))
	}
	if got := readAudit(t, path); !bytes.Equal(got, next) {
		t.Fatalf("audit.log = %q, want only the new line", got)
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{path, path + ".1"} {
			info, err := os.Stat(p)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("%s: %v %v, want 0600", p, info.Mode(), err)
			}
		}
	}

	// A later rotation replaces audit.log.1.
	second := fillAudit(t, path, AuditLogLimit, "second")
	appendAuditLine(dir, line)
	if got := readAudit(t, path+".1"); !bytes.Equal(got, second) {
		t.Fatal("a later rotation did not replace audit.log.1")
	}
	if got := readAudit(t, path); !bytes.Equal(got, line) {
		t.Fatalf("audit.log = %q", got)
	}
}

func TestAuditLogWidePermissionsBecome0600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes have no meaning on Windows")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")
	fillAudit(t, path, AuditLogLimit, "wide")
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	appendAuditLine(dir, []byte("x\n"))
	for _, p := range []string{path, path + ".1"} {
		if info, err := os.Stat(p); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v, want 0600", p, info.Mode(), err)
		}
	}
}

// A small audit.log with wide permissions is narrowed on the next append,
// before any rotation.
func TestAuditLogNarrowsOnAppend(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes have no meaning on Windows")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	appendAuditLine(dir, []byte("x\n"))
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v, want 0600", info.Mode(), err)
	}
}

// A hard-linked audit.log is not narrowed: the chmod would change the file
// under its other name too.
func TestAuditLogLeavesAHardLinkedFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes have no meaning on Windows")
	}
	dir := t.TempDir()
	other := filepath.Join(t.TempDir(), "shared")
	if err := os.WriteFile(other, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(other, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(other, filepath.Join(dir, "audit.log")); err != nil {
		t.Skipf("no hard links here: %v", err)
	}
	appendAuditLine(dir, []byte("x\n"))
	if info, err := os.Stat(other); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("%v %v, want 0644", info.Mode(), err)
	}
}

// Another holder of the rotation lock never holds up an append: the line
// is written without rotating, within a fraction of a second.
func TestAuditLogDoesNotWaitForTheLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")
	fillAudit(t, path, AuditLogLimit, "big")
	holder, err := openAuditFile(filepath.Join(dir, auditLockName), false)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	if ok, err := filelock.TryExclusive(holder); !ok || err != nil {
		t.Fatalf("lock: %v %v", ok, err)
	}
	done := make(chan struct{})
	start := time.Now()
	go func() {
		appendAuditLine(dir, []byte("line\n"))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the append waited for the lock")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("the append took %v", d)
	}
	if got := readAudit(t, path); !bytes.HasSuffix(got, []byte("line\n")) {
		t.Fatal("the line was lost")
	}
	if _, err := os.Lstat(path + ".1"); err == nil {
		t.Fatal("rotated without the lock")
	}
}

// A failed lock or rotation never loses the line while audit.log is a
// regular file, and never fails anything.
func TestAuditLogKeepsTheLineWhenRotationFails(t *testing.T) {
	t.Run("lock is a folder", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, auditLockName), 0o700); err != nil {
			t.Fatal(err)
		}
		fillAudit(t, filepath.Join(dir, "audit.log"), AuditLogLimit, "big")
		appendAuditLine(dir, []byte("kept\n"))
		if got := readAudit(t, filepath.Join(dir, "audit.log")); !bytes.HasSuffix(got, []byte("kept\n")) {
			t.Fatal("the line was lost without the lock")
		}
		if _, err := os.Lstat(filepath.Join(dir, "audit.log.1")); err == nil {
			t.Fatal("rotated without the lock")
		}
	})
	t.Run("audit.log.1 is a folder", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "audit.log.1"), 0o700); err != nil {
			t.Fatal(err)
		}
		fillAudit(t, filepath.Join(dir, "audit.log"), AuditLogLimit, "big")
		appendAuditLine(dir, []byte("kept\n"))
		if got := readAudit(t, filepath.Join(dir, "audit.log")); !bytes.HasSuffix(got, []byte("kept\n")) {
			t.Fatal("the line was lost when the rotation failed")
		}
		if info, err := os.Lstat(filepath.Join(dir, "audit.log.1")); err != nil || !info.IsDir() {
			t.Fatal("the folder at audit.log.1 was replaced")
		}
	})
	t.Run("audit.log is a folder", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "audit.log"), 0o700); err != nil {
			t.Fatal(err)
		}
		appendAuditLine(dir, []byte("x\n")) // must not panic or block
		if _, err := os.Lstat(filepath.Join(dir, "audit.log.1")); err == nil {
			t.Fatal("a folder was rotated")
		}
	})
	t.Run("the gate still audits", func(t *testing.T) {
		home := t.TempDir()
		if err := os.Mkdir(filepath.Join(home, auditLockName), 0o700); err != nil {
			t.Fatal(err)
		}
		g := gateFor(t, home, "test")
		g.Audit(Local, "commit", "payload", "applied")
		if got := readAudit(t, filepath.Join(home, "audit.log")); !bytes.Contains(got, []byte(`"result":"applied"`)) {
			t.Fatalf("audit.log = %q", got)
		}
	})
}

// Several processes append across one rotation: every line is whole and is
// exactly once in audit.log or audit.log.1.
func TestAuditLogRotationAcrossProcesses(t *testing.T) {
	const helper = "AGENTFLOW_AUDIT_TEST_HELPER"
	if dir := os.Getenv(helper); dir != "" {
		id := os.Getenv("AGENTFLOW_AUDIT_TEST_ID")
		for i := range 50 {
			appendAuditLine(dir, []byte(fmt.Sprintf(`{"w":%s,"i":%d,"pad":"%s"}`+"\n", id, i, strings.Repeat("p", 40))))
		}
		return
	}
	const workers = 4
	dir := t.TempDir()
	// A few lines below the limit, so exactly one rotation happens.
	fillAudit(t, filepath.Join(dir, "audit.log"), AuditLogLimit-300, "start")
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=^TestAuditLogRotationAcrossProcesses$")
			cmd.Env = append(os.Environ(), helper+"="+dir, "AGENTFLOW_AUDIT_TEST_ID="+strconv.Itoa(w))
			if out, err := cmd.CombinedOutput(); err != nil {
				errs <- fmt.Errorf("worker %d: %w %s", w, err, out)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, name := range []string{"audit.log", "audit.log.1"} {
		for _, l := range strings.Split(string(readAudit(t, filepath.Join(dir, name))), "\n") {
			if strings.HasPrefix(l, `{"w":`) {
				if !strings.HasSuffix(l, `"}`) {
					t.Fatalf("a broken line in %s: %q", name, l)
				}
				seen[l]++
			}
		}
	}
	if len(seen) != workers*50 {
		t.Fatalf("%d distinct lines, want %d", len(seen), workers*50)
	}
	for l, n := range seen {
		if n != 1 {
			t.Fatalf("%q appears %d times", l, n)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, "audit.log.1")); err != nil || info.Size() < AuditLogLimit {
		t.Fatalf("no rotation happened: %v %v", info, err)
	}
}
