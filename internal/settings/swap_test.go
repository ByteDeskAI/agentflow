package settings_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/app"
	"github.com/Helms-AI/agentflow/internal/policy"
	"github.com/Helms-AI/agentflow/internal/settings"
)

// swapFolder replaces the folder dir with a link to a new folder that holds
// a file name with content, and returns that new folder.
func swapFolder(t *testing.T, dir, name, content string) string {
	t.Helper()
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+".was"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, dir); err != nil {
		t.Fatal(err)
	}
	return other
}

// swapBefore swaps dir, once, right before the write of a file in it: after
// the save's last check.
func swapBefore(t *testing.T, dir, name, content string) *string {
	t.Helper()
	var other string
	t.Cleanup(settings.BeforeWrite(func(path string) {
		if other == "" && filepath.Dir(path) == dir {
			other = swapFolder(t, dir, name, content)
		}
	}))
	return &other
}

// confirmed asks for the save and confirms it, returning the second answer.
func (f *fixture) confirmed(t *testing.T, cs settings.ChangeSet) (any, error) {
	t.Helper()
	out, err := f.svc.Save(t.Context(), cs, "", f.app.GateOperation)
	p, ok := out.(*app.Pending)
	if err != nil || !ok {
		t.Fatalf("got %#v, %v; want a confirmation", out, err)
	}
	return f.svc.Save(t.Context(), cs, p.ConfirmToken, f.app.GateOperation)
}

func readString(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// B.7 (ADR "Phase 11"): a folder swapped for a link between the save's last
// check and its write is not followed.
func TestSaveDoesNotFollowASwappedFolder(t *testing.T) {
	const theirs = "# someone else's file\n"

	t.Run("the agentflow home", func(t *testing.T) {
		f := newFixture(t, "task-1")
		f.writePersonal(t, "approval_window: 5m\n")
		home := followed(t, f.home)
		other := swapBefore(t, home, "config.yml", theirs)
		out, err := f.confirmed(t, change(set("personal:approval_window", "10m")))
		if !errors.Is(err, policy.ErrChanged) {
			t.Errorf("got %#v, %v; want a changed refusal", out, err)
		}
		if *other == "" {
			t.Fatal("the home was not swapped")
		}
		if got := readString(t, filepath.Join(*other, "config.yml")); got != theirs {
			t.Errorf("the swapped-in folder's file: %q", got)
		}
		// Nothing of the save's own goes there: the audit line of the
		// refusal is the audit log's (internal/policy), not the save's.
		if _, err := os.Lstat(filepath.Join(*other, settings.JournalDir)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the save wrote its journal into the swapped-in folder: %v", err)
		}
	})

	t.Run("the repository's .agentflow folder", func(t *testing.T) {
		f := newFixture(t, "task-1")
		dir := filepath.Join(followed(t, f.dir), ".agentflow")
		other := swapBefore(t, dir, "config.yml", theirs)
		cs := settings.ChangeSet{Edits: []settings.Edit{set("repo:commit.subject_max", 60)}, Repo: settings.RepoTarget{Mode: settings.RepoWorktree}}
		out, err := f.confirmed(t, cs)
		if !errors.Is(err, policy.ErrChanged) {
			t.Errorf("got %#v, %v; want a changed refusal", out, err)
		}
		if *other == "" {
			t.Fatal("the folder was not swapped")
		}
		if got := readString(t, filepath.Join(*other, "config.yml")); got != theirs {
			t.Errorf("the swapped-in folder's file: %q", got)
		}
	})

	t.Run("the journal folder", func(t *testing.T) {
		f := newFixture(t, "task-1")
		journal := filepath.Dir(f.svc.JournalPath(t.Context()))
		if err := os.MkdirAll(journal, 0o700); err != nil {
			t.Fatal(err)
		}
		other := swapBefore(t, journal, filepath.Base(f.svc.JournalPath(t.Context())), theirs)
		out, err := f.confirmed(t, change(set("personal:approval_window", "10m")))
		res, ok := out.(settings.SaveResult)
		if err != nil || !ok || res.Undo {
			t.Errorf("got %#v, %v; want a save without undo", out, err)
		}
		if *other == "" {
			t.Fatal("the folder was not swapped")
		}
		if got := readString(t, filepath.Join(*other, filepath.Base(f.svc.JournalPath(t.Context())))); got != theirs {
			t.Errorf("the swapped-in folder's journal: %q", got)
		}
	})

	// The file itself is never replaced through a link put in its place.
	t.Run("a link at the file", func(t *testing.T) {
		f := newFixture(t, "task-1")
		dir := filepath.Join(followed(t, f.dir), ".agentflow")
		target := filepath.Join(t.TempDir(), "elsewhere.yml")
		if err := os.WriteFile(target, []byte(theirs), 0o600); err != nil {
			t.Fatal(err)
		}
		swapped := false
		t.Cleanup(settings.BeforeWrite(func(path string) {
			if !swapped && filepath.Dir(path) == dir {
				swapped = true
				if err := os.Remove(path); err != nil {
					t.Error(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Error(err)
				}
			}
		}))
		cs := settings.ChangeSet{Edits: []settings.Edit{set("repo:commit.subject_max", 60)}, Repo: settings.RepoTarget{Mode: settings.RepoWorktree}}
		if out, err := f.confirmed(t, cs); err == nil {
			t.Errorf("got %#v; want a refusal", out)
		}
		if got := readString(t, target); got != theirs || !swapped {
			t.Errorf("the link's target: %q (swapped %v)", got, swapped)
		}
	})
}

// followed is path with its links followed, as the save sees it.
func followed(t *testing.T, path string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(real, string(filepath.Separator))
}
