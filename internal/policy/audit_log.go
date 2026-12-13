package policy

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/Helms-AI/agentflow/internal/filelock"
)

// AuditLogLimit is the size at which audit.log rotates (owner answer Q7,
// phase 11): 10 MiB, fixed, with no setting.
const AuditLogLimit = 10 << 20

// auditLockName is the lock file beside audit.log.
const auditLockName = "rotation.lock"

// errNotRegularAudit: a link, pipe, folder or other non-regular file sits
// where an audit file is expected. It is never followed or written to.
var errNotRegularAudit = errors.New("policy: the audit file is not a regular file")

// appendAuditLine appends line to dir/audit.log. Before the append, a
// writer that finds audit.log at or over AuditLogLimit renames it to
// audit.log.1, replacing the older one, so the append starts a new
// audit.log. The size check, the rename and the append share one
// cross-process lock (rotation.lock; its name avoids "audit" so a
// scan for audit files does not take it for one). Keeping the line comes before keeping
// the size: when the lock or the rotation fails, the line is still appended
// to a regular audit.log. A link, pipe or folder at audit.log gets no line.
// Nothing here fails or holds up the audited operation: the lock is tried
// for at most auditLockWait, and when another process holds it (or a
// stopped one, or a file system that does not answer) the line is appended
// without rotating.
func appendAuditLine(dir string, line []byte) {
	path := filepath.Join(dir, "audit.log")
	if lock, err := openAuditFile(filepath.Join(dir, auditLockName), false); err == nil {
		defer lock.Close() // releases the lock
		if tryAuditLock(lock) {
			rotateAudit(path)
		}
	}
	f, err := openAuditFile(path, true)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(line)
}

// auditLockWait is how long an append tries for the rotation lock.
const auditLockWait = 100 * time.Millisecond

// tryAuditLock takes the lock on f without blocking, trying again for up to
// auditLockWait. It never waits on a holder.
func tryAuditLock(f *os.File) bool {
	deadline := time.Now().Add(auditLockWait)
	for {
		ok, err := filelock.TryExclusive(f)
		if ok || err != nil || time.Now().After(deadline) {
			return ok
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// rotateAudit renames a regular audit.log at or over the limit to
// audit.log.1. The caller holds the lock.
func rotateAudit(path string) {
	f, err := openAuditFile(path, false)
	if err != nil {
		return
	}
	info, err := f.Stat()
	if err != nil || info.Size() < AuditLogLimit {
		_ = f.Close()
		return
	}
	_ = f.Chmod(0o600)
	_ = f.Close()
	old := path + ".1"
	if info, err := os.Lstat(old); err == nil && !info.Mode().IsRegular() {
		return // never replace a link, pipe or folder someone put there
	}
	_ = os.Rename(path, old)
}
