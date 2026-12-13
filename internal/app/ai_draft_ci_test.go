package app

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Helms-AI/agentflow/internal/gh"
)

// ciOptions are the feature's limits.
func ciOptions(logs bool) CIOptions {
	return CIOptions{Logs: logs, MaxChecks: 3, LogBytes: 32 << 10}
}

// ciRequests records every request the GitHub client sends, through
// http.DefaultTransport, which gh.New's client uses.
type ciRequests struct {
	mu   sync.Mutex
	seen []*http.Request
}

func (c *ciRequests) paths() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, r := range c.seen {
		out = append(out, r.URL.Host+r.URL.Path)
	}
	return out
}

func ciTransport(t *testing.T, handler http.HandlerFunc) *ciRequests {
	t.Helper()
	rec := &ciRequests{}
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = docsPRTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		rec.seen = append(rec.seen, r)
		rec.mu.Unlock()
		handler(w, r)
	})}
	return rec
}

// ciRepo is a branch pushed to a GitHub origin, with a token client.
func ciRepo(t *testing.T) (*App, string) {
	t.Helper()
	a := deliveryRepo(t)
	mustGit(t, a.Repo, "remote", "add", "origin", "https://github.com/o/r.git")
	mustGit(t, a.Repo, "update-ref", "refs/remotes/origin/main", "main")
	mustGit(t, a.Repo, "update-ref", "refs/remotes/origin/PLAT-1-quota", "HEAD")
	head, err := a.Repo.Git(t.Context(), "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	a.ghc = gh.New("fixture-token")
	return a, strings.TrimSpace(head)
}

// ciGitHub serves one failed Actions check, one failed check of another
// app and one passing check, with annotations and a log behind a redirect.
func ciGitHub(t *testing.T, head string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "logs.example.com" {
			if r.Header.Get("Authorization") != "" {
				t.Errorf("the log download carried a token")
			}
			fmt.Fprint(w, "\x1b[31mFAIL\x1b[0m TestQuota\nexpected 2, got 3\n")
			return
		}
		if r.URL.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Errorf("unexpected API identity for %s", r.URL)
		}
		switch r.URL.Path {
		case "/repos/o/r/commits/" + head + "/check-runs":
			fmt.Fprintf(w, `{"check_runs":[
 {"id":77,"name":"test","head_sha":%[1]q,"conclusion":"failure","app":{"slug":"github-actions"},"check_suite":{"id":9},"output":{"title":"1 test failed","summary":"TestQuota"}},
 {"id":78,"name":"lint","head_sha":%[1]q,"conclusion":"success","app":{"slug":"github-actions"}},
 {"id":79,"name":"external","head_sha":%[1]q,"conclusion":"failure","app":{"slug":"other-ci"}}]}`, head)
		case "/repos/o/r/check-runs/77/annotations", "/repos/o/r/check-runs/79/annotations":
			fmt.Fprint(w, `[{"path":"api/quota.go","start_line":3,"end_line":3,"annotation_level":"failure","message":"expected 2"}]`)
		case "/repos/o/r/actions/runs":
			fmt.Fprintf(w, `{"workflow_runs":[{"id":11,"head_sha":%q,"check_suite_id":9}]}`, head)
		case "/repos/o/r/actions/runs/11/jobs":
			fmt.Fprintf(w, `{"jobs":[{"id":555,"run_id":11,"head_sha":%q,"check_run_url":"https://api.github.com/repos/o/r/check-runs/77"}]}`, head)
		case "/repos/o/r/actions/jobs/555/logs":
			w.Header().Set("Location", "https://logs.example.com/555?sig=x")
			w.WriteHeader(http.StatusFound)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}
}

// TestCIGatherNoGitHub: without a GitHub origin no request is made and no
// gh is looked up or installed.
func TestCIGatherNoGitHub(t *testing.T) {
	for _, remote := range []string{"", "https://gitlab.com/o/r.git"} {
		t.Run(fmt.Sprintf("remote %q", remote), func(t *testing.T) {
			a := deliveryRepo(t)
			if remote != "" {
				mustGit(t, a.Repo, "remote", "add", "origin", remote)
			}
			// A gh on PATH that records being run, and no token.
			bin := t.TempDir()
			marker := filepath.Join(bin, "ran")
			if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\ntouch '"+marker+"'\nexit 1\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("GH_TOKEN", "")
			t.Setenv("GITHUB_TOKEN", "")
			rec := ciTransport(t, func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("request %s", r.URL)
				http.Error(w, "no", http.StatusTeapot)
			})
			_, err := a.CIDraftContext(t.Context(), deliveryGit(a), ciOptions(true))
			deliveryCode(t, err, "no_github")
			// Phase 11 B.17: the message names the cause; the code stays.
			want := "no remote named origin"
			if remote != "" {
				want = "is not a GitHub.com repository"
			}
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("the message does not name the cause %q: %v", want, err)
			}
			if got := rec.paths(); len(got) > 0 {
				t.Fatalf("requests: %v", got)
			}
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("gh was run")
			}
			if a.ghc != nil {
				t.Fatal("a GitHub client was made")
			}
		})
	}
}

// TestCILogsOffByDefault: with logs off no log is requested and none is
// returned (R12). With logs on, the Actions job's tail comes, colour codes
// taken out, and the other app's check gets no log.
func TestCILogsOffByDefault(t *testing.T) {
	a, head := ciRepo(t)
	rec := ciTransport(t, ciGitHub(t, head))
	d, err := a.CIDraftContext(t.Context(), deliveryGit(a), ciOptions(false))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range rec.paths() {
		if strings.Contains(p, "/actions/") || strings.HasPrefix(p, "logs.example.com") {
			t.Fatalf("log request with logs off: %s", p)
		}
	}
	if d.LogsAsked || len(d.Checks) != 2 {
		t.Fatalf("draft = %+v", d)
	}
	for _, c := range d.Checks {
		if c.Log != "" || c.LogNote != "" {
			t.Fatalf("check %s has a log with logs off", c.Name)
		}
	}
	if d.SHA != head || d.Repo != "o/r" || d.Checks[0].Name != "test" || len(d.Checks[0].Annotations) != 1 ||
		len(d.Files) != 1 || d.Files[0].Path != "api/quota.go" || !strings.Contains(d.Branch.Diff, "package api") {
		t.Fatalf("draft = %+v", d)
	}

	d, err = a.CIDraftContext(t.Context(), deliveryGit(a), ciOptions(true))
	if err != nil {
		t.Fatal(err)
	}
	if !d.LogsAsked || d.Checks[0].Log != "FAIL TestQuota\nexpected 2, got 3\n" || d.Checks[1].Log != "" || d.Checks[1].LogNote != "" {
		t.Fatalf("checks = %+v", d.Checks)
	}
}

func TestCIGatherRefusals(t *testing.T) {
	t.Run("not pushed", func(t *testing.T) {
		a, _ := ciRepo(t)
		mustGit(t, a.Repo, "commit", "-q", "--allow-empty", "-m", "fix: more")
		ciTransport(t, func(_ http.ResponseWriter, r *http.Request) { t.Errorf("request %s", r.URL) })
		_, err := a.CIDraftContext(t.Context(), deliveryGit(a), ciOptions(false))
		deliveryCode(t, err, "not_pushed")
	})
	t.Run("no failed check of that name", func(t *testing.T) {
		a, head := ciRepo(t)
		ciTransport(t, ciGitHub(t, head))
		o := ciOptions(false)
		o.Check = "lint"
		_, err := a.CIDraftContext(t.Context(), deliveryGit(a), o)
		deliveryCode(t, err, "no_failed_checks")
	})
	t.Run("one by name, capped", func(t *testing.T) {
		a, head := ciRepo(t)
		ciTransport(t, ciGitHub(t, head))
		o := ciOptions(false)
		o.MaxChecks = 1
		d, err := a.CIDraftContext(t.Context(), deliveryGit(a), o)
		if err != nil || len(d.Checks) != 1 || d.More != 1 {
			t.Fatalf("draft %+v, err %v", d, err)
		}
		o.Check = "external"
		d, err = a.CIDraftContext(t.Context(), deliveryGit(a), o)
		if err != nil || len(d.Checks) != 1 || d.Checks[0].Name != "external" {
			t.Fatalf("draft %+v, err %v", d, err)
		}
	})
}

func TestStripTerminalCodes(t *testing.T) {
	in := "\x1b[1;31mred\x1b[0m \x1b]0;title\x07ok\x1b[2K\n"
	if got := stripTerminalCodes(in); got != "red ok\n" {
		t.Fatalf("got %q", got)
	}
}

// R15: only the remote named origin counts. A GitHub remote by another name
// reads nothing, and with an upstream beside origin the checks are origin's.
func TestCIReadsTheRemoteNamedOrigin(t *testing.T) {
	t.Run("no origin", func(t *testing.T) {
		a := deliveryRepo(t)
		mustGit(t, a.Repo, "remote", "add", "fork", "https://github.com/me/r.git")
		mustGit(t, a.Repo, "update-ref", "refs/remotes/fork/PLAT-1-quota", "HEAD")
		a.ghc = gh.New("fixture-token")
		rec := ciTransport(t, func(w http.ResponseWriter, r *http.Request) { t.Errorf("request %s", r.URL) })
		_, err := a.CIDraftContext(t.Context(), deliveryGit(a), ciOptions(false))
		deliveryCode(t, err, "no_github")
		if got := rec.paths(); len(got) > 0 {
			t.Fatalf("requests: %v", got)
		}
	})
	t.Run("origin beside upstream", func(t *testing.T) {
		a, _ := ciRepo(t)
		mustGit(t, a.Repo, "remote", "set-url", "origin", "https://github.com/me/r.git")
		mustGit(t, a.Repo, "remote", "add", "upstream", "https://github.com/o/r.git")
		mustGit(t, a.Repo, "update-ref", "refs/remotes/upstream/main", "main")
		var repos []string
		ciTransport(t, func(w http.ResponseWriter, r *http.Request) {
			repos = append(repos, strings.Join(strings.SplitN(strings.TrimPrefix(r.URL.Path, "/repos/"), "/", 3)[:2], "/"))
			http.Error(w, "{}", http.StatusNotFound)
		})
		_, _ = a.CIDraftContext(t.Context(), deliveryGit(a), ciOptions(false))
		if len(repos) == 0 {
			t.Fatal("no request was made")
		}
		for _, r := range repos {
			if r != "me/r" {
				t.Fatalf("read %s, want origin's me/r", r)
			}
		}
	})
}
