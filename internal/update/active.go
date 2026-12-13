package update

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/Helms-AI/agentflow/internal/config"
)

// versionFolder matches the version folder names the POSIX launchers accept for
// `current` (the glob [0-9]*.[0-9]*.[0-9]*, optionally after a v, of version
// characters), so ActiveBinary and af_installed agree.
var versionFolder = regexp.MustCompile(`^v?[0-9][0-9A-Za-z.+-]*\.[0-9][0-9A-Za-z.+-]*\.[0-9][0-9A-Za-z.+-]*$`)

// ActiveBinary returns the agentflow binary that the POSIX launchers (af_installed)
// run from the cache root, as CacheRoot returns it, or "" when there is none or
// they would refuse it; why says why it is refused. A version folder directly in
// the root, without a link on the way, is used when the root is the account's own
// cache or outside every repository, even when the account's home is inside
// another repository. Any other `current` is used only outside every repository.
// On Windows it reads current.txt, as agentflow.ps1 (Get-AgentflowActive) does.
// A version folder that holds a .git is refused in both layouts.
func ActiveBinary(root string) (bin, why string) {
	if runtime.GOOS == "windows" {
		return activeWindows(root)
	}
	cur := filepath.Join(root, "current")
	if !executableFile(filepath.Join(cur, "agentflow")) {
		return "", ""
	}
	rootP, errR := filepath.EvalSymlinks(root)
	v, errV := filepath.EvalSymlinks(cur)
	if errV == nil && holdsGit(v) {
		return "", "cannot be checked (its version folder " + v + " holds a .git)"
	}
	if errR == nil && errV == nil && filepath.Dir(v) == rootP && versionFolder.MatchString(filepath.Base(v)) {
		if fi, err := os.Lstat(filepath.Join(v, "agentflow")); err == nil && fi.Mode()&os.ModeSymlink == 0 {
			if isOwnCache(rootP) {
				return filepath.Join(v, "agentflow"), ""
			}
			if inside, _ := config.InsideRepository(rootP); !inside {
				return filepath.Join(v, "agentflow"), ""
			}
		}
	}
	if inside, reason := config.InsideRepository(cur); inside {
		return "", reason
	}
	if errV != nil {
		return "", "cannot be checked (its path does not resolve)"
	}
	return filepath.Join(v, "agentflow"), ""
}

// windowsVersionFolder is the version folder name agentflow.ps1 accepts.
var windowsVersionFolder = regexp.MustCompile(`^v?\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.+-]+)?$`)

// activeWindows is ActiveBinary for the Windows layout: root\current.txt names
// a version folder directly in root that holds agentflow.exe, neither of them
// a link, and root is the account's own cache or outside every repository.
func activeWindows(root string) (bin, why string) {
	pointer := filepath.Join(root, "current.txt")
	fi, err := os.Lstat(pointer)
	if err != nil || !fi.Mode().IsRegular() {
		return "", ""
	}
	b, err := os.ReadFile(pointer)
	if err != nil {
		return "", "cannot be checked (" + err.Error() + ")"
	}
	active := strings.TrimSpace(string(b))
	if active == "" || !samePath(filepath.Dir(active), root) || !windowsVersionFolder.MatchString(filepath.Base(active)) {
		return "", "is not used: current.txt does not name a version folder of " + root
	}
	if !isOwnWindowsCache(root) {
		if inside, reason := config.InsideRepository(root); inside {
			return "", reason
		}
	}
	exe := filepath.Join(active, "agentflow.exe")
	for _, p := range []string{active, exe} {
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return "", "cannot be checked (it goes through the link " + p + ")"
		}
	}
	if holdsGit(active) {
		return "", "cannot be checked (its version folder " + active + " holds a .git)"
	}
	if fi, err := os.Stat(exe); err != nil || !fi.Mode().IsRegular() {
		return "", ""
	}
	return exe, ""
}

// samePath compares two Windows paths as the file system does: cleaned and
// without regard to case.
func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func isOwnWindowsCache(root string) bool {
	own, err := ownCacheRoot("windows")
	return err == nil && samePath(own, root)
}

// holdsGit reports whether the version folder dir has a .git entry: a
// repository's checkout, never a release the launchers installed.
func holdsGit(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

func isOwnCache(physical string) bool {
	home, err := config.AccountHome()
	if err != nil {
		return false
	}
	own, err := filepath.EvalSymlinks(filepath.Join(home, ".cache", "agentflow"))
	return err == nil && own == physical
}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}
