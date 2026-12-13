package settings

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Helms-AI/agentflow/internal/policy"
)

// errSwapped: a folder a save writes into is not the folder the save
// checked. A folder swapped for a link, or for another folder, between the
// check and the write is never followed (ADR "Phase 11", B.7).
var errSwapped = fmt.Errorf("a settings folder changed after the review: %w", policy.ErrChanged)

// folderOf is the identity of the folder that holds path, or nil when it
// cannot be read (a missing folder is made, and checked, at write time).
func folderOf(path string) os.FileInfo {
	info, err := os.Stat(filepath.Dir(path))
	if err != nil || !info.IsDir() {
		return nil
	}
	return info
}

// sameFolder reports whether a and b are the same folder. nil is a folder
// that was not there: it matches only nil.
func sameFolder(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return os.SameFile(a, b)
}

// beforeWrite runs between a save's last check and its write; tests use it
// to swap a folder there.
var beforeWrite = func(path string) {}

// writeIn replaces path with content through its folder, opened once: the
// folder must still be want (os.SameFile), the file there must be a regular
// file or absent, and the temporary file is created and renamed through the
// open folder, so a folder swapped for a link after the check changes
// nothing. perm 0 keeps the current file's mode.
func writeIn(want os.FileInfo, path, content string, perm os.FileMode) error {
	if want == nil {
		return errSwapped
	}
	beforeWrite(path)
	dir, name := filepath.Dir(path), filepath.Base(path)
	root, err := os.OpenRoot(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errSwapped
		}
		return err
	}
	defer root.Close()
	here, err := root.Stat(".")
	if err != nil || !os.SameFile(here, want) {
		return errSwapped
	}
	if info, err := root.Lstat(name); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", name)
		}
		if perm == 0 {
			perm = info.Mode().Perm()
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if perm == 0 {
		perm = 0o644
	}
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	tmp := ".agentflow-settings-" + hex.EncodeToString(b)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer root.Remove(tmp) //nolint:errcheck // gone after the rename
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		return err
	}
	if err := f.Chmod(perm); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return root.Rename(tmp, name)
}

// sameFolderSince reports whether the folder read at the review, was, is the
// folder read now. A folder that did not exist at the review (a first save
// makes the home) may exist now.
func sameFolderSince(was, now os.FileInfo) bool {
	return was == nil || sameFolder(was, now)
}

// removeIn removes path through its folder, opened once, which must still be
// want: never through a folder swapped in since the check.
func removeIn(want os.FileInfo, path string) error {
	if want == nil {
		return errSwapped
	}
	beforeWrite(path)
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return errSwapped
	}
	defer root.Close()
	if here, err := root.Stat("."); err != nil || !os.SameFile(here, want) {
		return errSwapped
	}
	return root.Remove(filepath.Base(path))
}
