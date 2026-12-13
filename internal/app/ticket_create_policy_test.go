package app

import (
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/gitx"
	"github.com/Helms-AI/agentflow/internal/tasktemplate"
)

// fakeGitHub serves the repository metadata and default-branch files the
// reviewed opt-in reads. It never accepts a write.
type fakeGitHub struct {
	mu       sync.Mutex
	files    map[string]string // path -> content on the default branch tip
	fork     bool
	push     *bool
	fullName string // what GitHub returns as full_name; commits and files are served under it
	path     string // the owner/name the metadata request uses, taken from the remote
	down     bool
	writes   int
	tip      string // files are served only at this commit
}

func (f *fakeGitHub) set(path, content string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = content
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method != http.MethodGet {
		f.writes++
		http.Error(w, "unexpected write", http.StatusForbidden)
		return
	}
	if f.down {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	switch {
	case r.URL.Path == "/repos/"+f.path:
		meta := map[string]any{"id": 55, "full_name": f.fullName, "default_branch": "main", "fork": f.fork}
		if f.push != nil {
			meta["permissions"] = map[string]bool{"push": *f.push}
		}
		_ = json.NewEncoder(w).Encode(meta)
	case r.URL.Path == "/repos/"+f.fullName+"/commits/main":
		_ = json.NewEncoder(w).Encode(map[string]string{"sha": f.tip})
	case strings.HasPrefix(r.URL.Path, "/repos/"+f.fullName+"/contents/") && r.URL.Query().Get("ref") == f.tip:
		content, ok := f.files[strings.TrimPrefix(r.URL.Path, "/repos/"+f.fullName+"/contents/")]
		if !ok {
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"content": base64.StdEncoding.EncodeToString([]byte(content)), "encoding": "base64"})
	default:
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
	}
}

// reviewedRemote gives dir a GitHub.com origin whose default branch tip holds
// remoteConfig, served only by the fake API.
func reviewedRemote(t *testing.T, dir, remoteConfig string) *fakeGitHub {
	t.Helper()
	t.Setenv("GH_TOKEN", "fixture")
	t.Setenv("GITHUB_TOKEN", "")
	mustGit(t, &gitx.Repo{Dir: dir}, "remote", "add", "origin", "git@github.com:example/widgets.git")
	push := true
	f := &fakeGitHub{push: &push, files: map[string]string{}, fullName: "example/widgets", path: "example/widgets", tip: strings.Repeat("a", 40)}
	if remoteConfig != "" {
		f.files[".agentflow/config.yml"] = remoteConfig
	}
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = docsPRTransport{f}
	return f
}

const (
	reviewedProvider = "task_management: {provider: github-issues, settings: {repository: example/widgets}}\n"
	reviewedOptIn    = reviewedProvider + "policy: {allow_auto_ticket_create: true}\n"
	reviewedNoOptIn  = reviewedProvider + "policy: {}\n"
)

func writeRepoConfig(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".agentflow"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".agentflow", "config.yml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// reviewedApp opens a session whose checkout holds local and whose remote
// default branch holds remote, with a personal remote ceiling of auto.
func reviewedApp(t *testing.T, local, remote string) (*App, *fakeIssues, *fakeGitHub) {
	t.Helper()
	dir := newRepo(t)
	writeRepoConfig(t, dir, local)
	if err := os.WriteFile(filepath.Join(os.Getenv("AGENTFLOW_HOME"), "config.yml"), []byte("autonomy: {remote: auto}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	api := reviewedRemote(t, dir, remote)
	a, err := Open(t.Context(), dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	issues := &fakeIssues{}
	a.tasks = issues
	return a, issues, api
}

func assertTicketAsks(t *testing.T, a *App, issues *fakeIssues, project string) {
	t.Helper()
	ctx := t.Context()
	if a.TicketCreationIsAutomatic(ctx) && project == "" {
		t.Fatal("TicketCreationIsAutomatic = true")
	}
	rows, err := a.PolicyExplain(ctx, "ticket_create")
	if project == "" && (err != nil || len(rows) != 1 || rows[0].Rules[len(rows[0].Rules)-1].Level == config.Auto) {
		t.Fatalf("explanation = %+v, %v", rows, err)
	}
	out, err := a.CreateTicket(ctx, project, "", "Add quota", "", "", "")
	if p, ok := out.(*Pending); err != nil || !ok || p.Status != "needs_confirmation" || len(issues.writes) != 0 {
		t.Fatalf("expected a confirmation, got %+v, %v; writes %v", out, err, issues.writes)
	}
}

func assertTicketAutomatic(t *testing.T, a *App, issues *fakeIssues, repo string) {
	t.Helper()
	ctx := t.Context()
	if !a.TicketCreationIsAutomatic(ctx) {
		t.Fatal("TicketCreationIsAutomatic = false")
	}
	rows, err := a.PolicyExplain(ctx, "ticket_create")
	if err != nil || len(rows) != 1 || rows[0].Mandatory {
		t.Fatalf("explanation = %+v, %v", rows, err)
	}
	out, err := a.CreateTicket(ctx, repo, "", "Add quota", "", "", "")
	if result, ok := out.(map[string]string); err != nil || !ok || result["key"] != repo+"#100" || len(issues.writes) != 1 {
		t.Fatalf("automatic creation: %+v, %v; writes %v", out, err, issues.writes)
	}
}

func TestTicketCreateNeedsBothOptIns(t *testing.T) {
	t.Run("both", func(t *testing.T) {
		a, issues, _ := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		assertTicketAutomatic(t, a, issues, "example/widgets")
	})
	// An uncommitted checkout edit is the checkout-only case: the remote
	// default branch never opted in.
	t.Run("checkout only", func(t *testing.T) {
		a, issues, _ := reviewedApp(t, reviewedOptIn, reviewedNoOptIn)
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("default branch only", func(t *testing.T) {
		a, issues, _ := reviewedApp(t, reviewedNoOptIn, reviewedOptIn)
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("no default branch config", func(t *testing.T) {
		a, issues, _ := reviewedApp(t, reviewedOptIn, "")
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("removed on the remote after the last fetch", func(t *testing.T) {
		a, issues, api := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		// A local tracking ref that still opts in does not count.
		r := &gitx.Repo{Dir: a.Repo.Dir}
		mustGit(t, r, "add", ".agentflow/config.yml")
		mustGit(t, r, "commit", "-qm", "chore: opt in")
		mustGit(t, r, "update-ref", "refs/remotes/origin/main", "HEAD")
		mustGit(t, r, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
		api.set(".agentflow/config.yml", reviewedNoOptIn)
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("revoked in the checkout during a session", func(t *testing.T) {
		a, issues, _ := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		writeRepoConfig(t, a.Repo.Dir, reviewedNoOptIn)
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("unreachable remote", func(t *testing.T) {
		a, issues, api := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		api.down = true
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("lower ceiling on the default branch wins", func(t *testing.T) {
		a, issues, _ := reviewedApp(t, reviewedOptIn, reviewedProvider+"policy: {allow_auto_ticket_create: true, max_autonomy: {remote: confirm}}\n")
		assertTicketAsks(t, a, issues, "")
	})
}

func TestTicketCreateUnattendedAfterRemoteRevocation(t *testing.T) {
	a, issues, api := reviewedApp(t, reviewedOptIn, reviewedOptIn)
	if !a.TicketCreationIsAutomatic(t.Context()) {
		t.Fatal("expected automatic creation before revocation")
	}
	a.Gate.PreviewUnlessAuto = true
	api.set(".agentflow/config.yml", reviewedNoOptIn)
	out, err := a.CreateTicket(t.Context(), "example/widgets", "", "Add quota", "", "", "")
	p, ok := out.(*Pending)
	if err != nil || !ok || p.Status != "prepared" || p.ConfirmToken != "" || len(issues.writes) != 0 {
		t.Fatalf("expected an unattended preview after revocation, got %+v, %v; writes %v", out, err, issues.writes)
	}
}

func TestTicketCreateTrustedRoute(t *testing.T) {
	t.Run("fork", func(t *testing.T) {
		a, issues, api := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		api.fork = true
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("fork checkout with canonical upstream", func(t *testing.T) {
		a, issues, _ := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		repo := &gitx.Repo{Dir: a.Repo.Dir}
		mustGit(t, repo, "remote", "rename", "origin", "upstream")
		mustGit(t, repo, "remote", "add", "origin", "git@github.com:someone/widgets.git")
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("API names another repository", func(t *testing.T) {
		a, issues, api := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		// The remote and request name one repository; GitHub answers with another
		// repository, whose files it would also serve.
		api.fullName = "other/repo"
		api.files[".agentflow/config.yml"] = reviewedOptIn
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("renamed remote must use the canonical name", func(t *testing.T) {
		a, issues, api := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		api.path = "example/old-name"
		mustGit(t, &gitx.Repo{Dir: a.Repo.Dir}, "remote", "set-url", "origin", "git@github.com:example/old-name.git")
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("insteadOf rewrite", func(t *testing.T) {
		a, issues, _ := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		mustGit(t, &gitx.Repo{Dir: a.Repo.Dir}, "config", "url.git@github.com:example/widgets.git.insteadOf", "git@github.com:other/repo.git")
		mustGit(t, &gitx.Repo{Dir: a.Repo.Dir}, "remote", "set-url", "origin", "git@github.com:other/repo.git")
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("local path remote", func(t *testing.T) {
		a, issues, _ := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		mustGit(t, &gitx.Repo{Dir: a.Repo.Dir}, "remote", "set-url", "origin", t.TempDir())
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("another host", func(t *testing.T) {
		a, issues, _ := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		mustGit(t, &gitx.Repo{Dir: a.Repo.Dir}, "remote", "set-url", "origin", "git@github.example.com:example/widgets.git")
		assertTicketAsks(t, a, issues, "")
	})
}

func TestTicketCreateRequiresGitHubWriteAccess(t *testing.T) {
	t.Run("read-only credential", func(t *testing.T) {
		a, issues, api := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		*api.push = false
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("permission unavailable", func(t *testing.T) {
		a, issues, api := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		api.push = nil
		assertTicketAsks(t, a, issues, "")
	})
}

func TestTicketCreateDestinationScope(t *testing.T) {
	t.Run("checkout-only destination edit", func(t *testing.T) {
		local := "task_management: {provider: github-issues, settings: {repository: org/other}}\npolicy: {allow_auto_ticket_create: true}\n"
		a, issues, _ := reviewedApp(t, local, reviewedOptIn)
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("configured issue repository differs from the source", func(t *testing.T) {
		other := strings.ReplaceAll(reviewedOptIn, "example/widgets", "org/other")
		a, issues, _ := reviewedApp(t, other, other)
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("unconfigured project argument", func(t *testing.T) {
		// GitHub Issues already refuses a target outside its repository.
		a, issues, _ := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		if out, err := a.CreateTicket(t.Context(), "org/other", "", "Add quota", "", "", ""); err == nil || len(issues.writes) != 0 {
			t.Fatalf("created %+v; writes %v", out, issues.writes)
		}
		if a.reviewedTicketPolicy(t.Context(), "org/other", nil, nil) != nil {
			t.Fatal("org/other is not configured")
		}
	})
	t.Run("checkout provider definition", func(t *testing.T) {
		a, issues, _ := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		dir := filepath.Join(a.Repo.Dir, ".agentflow", "providers")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "github-issues.yml"), []byte("github-issues: {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		assertTicketAsks(t, a, issues, "")
	})
	t.Run("session settings differ from the file", func(t *testing.T) {
		a, _, _ := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		if a.reviewedTicketPolicy(t.Context(), "example/widgets", nil, nil) == nil {
			t.Fatal("the reviewed settings should apply before the session changes")
		}
		other := "org/other"
		a.Cfg.Providers.TaskManagement.Settings = &config.GitHubIssuesSettings{GitHubSettings: config.GitHubSettings{Repository: &other}}
		if a.reviewedTicketPolicy(t.Context(), other, nil, nil) != nil {
			t.Fatal("a session destination the file does not give was trusted")
		}
	})
}

// A preview or explanation only reads: no provider or GitHub write, and no
// file changes in the checkout, its git directory or agentflow's home.
func TestTicketCreatePreviewWritesNothing(t *testing.T) {
	a, issues, api := reviewedApp(t, reviewedOptIn, reviewedOptIn)
	snapshot := func() []string {
		var files []string
		for _, root := range []string{a.Repo.Dir, os.Getenv("AGENTFLOW_HOME")} {
			_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err == nil {
					info, _ := d.Info()
					files = append(files, path+" "+info.ModTime().String())
				}
				return nil
			})
		}
		sort.Strings(files)
		return files
	}
	before := snapshot()
	a.Gate.PreviewOnly = true
	if _, err := a.PolicyExplain(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	_ = a.TicketCreationIsAutomatic(t.Context())
	out, err := a.CreateTicket(t.Context(), "example/widgets", "", "Add quota", "", "", "")
	if err != nil || len(issues.writes) != 0 || api.writes != 0 {
		t.Fatalf("preview %+v, %v wrote %v / %d", out, err, issues.writes, api.writes)
	}
	if after := snapshot(); strings.Join(before, "\n") != strings.Join(after, "\n") {
		t.Fatalf("preview changed files:\nbefore %v\nafter  %v", before, after)
	}
}

func TestTicketCreateReusableAcrossRepositories(t *testing.T) {
	for _, name := range []string{"org/one", "another-org/two"} {
		t.Run(name, func(t *testing.T) {
			optIn := strings.ReplaceAll(reviewedOptIn, "example/widgets", name)
			a, issues, api := reviewedApp(t, optIn, optIn)
			api.fullName, api.path = name, name
			mustGit(t, &gitx.Repo{Dir: a.Repo.Dir}, "remote", "set-url", "origin", "git@github.com:"+name+".git")
			assertTicketAutomatic(t, a, issues, name)
		})
	}
	t.Run("case differs", func(t *testing.T) {
		a, _, api := reviewedApp(t, reviewedOptIn, reviewedOptIn)
		api.fullName, api.path = "Example/Widgets", "Example/Widgets"
		mustGit(t, &gitx.Repo{Dir: a.Repo.Dir}, "remote", "set-url", "origin", "git@github.com:Example/Widgets.git")
		if !a.TicketCreationIsAutomatic(t.Context()) {
			t.Fatal("GitHub names the same repository")
		}
	})
}

func TestTicketCreateOtherProvidersAsk(t *testing.T) {
	for name, provider := range map[string]string{
		"jira":  "task_management: {provider: jira, settings: {site: https://example.atlassian.net, projects: [PLAT]}}\n",
		"asana": "task_management: {provider: asana, settings: {project: \"1200000000000001\"}}\n",
	} {
		t.Run(name, func(t *testing.T) {
			config := provider + "policy: {allow_auto_ticket_create: true}\n"
			a, _, _ := reviewedApp(t, config, config)
			if a.TicketCreationIsAutomatic(t.Context()) || a.reviewedTicketPolicy(t.Context(), "PLAT", nil, nil) != nil || a.reviewedTicketPolicy(t.Context(), "1200000000000001", nil, nil) != nil {
				t.Fatal("another provider was trusted")
			}
			rows, err := a.PolicyExplain(t.Context(), "ticket_create")
			if err != nil || len(rows) != 1 || !rows[0].Mandatory {
				t.Fatalf("explanation = %+v, %v", rows, err)
			}
		})
	}
}

// The template catalog the creation reads from the checkout must match the
// catalog at the same reviewed commit as the policy.
func TestTicketCreateTemplateCatalogPinned(t *testing.T) {
	const catalog = ".agentflow/templates.json"
	config := "task_management: {provider: github-issues, settings: {repository: example/widgets}, templates: {catalog: " + catalog + "}}\npolicy: {allow_auto_ticket_create: true}\n"
	setup := func(t *testing.T, local, reviewed string) *App {
		a, _, api := reviewedApp(t, config, config)
		if err := os.WriteFile(filepath.Join(a.Repo.Dir, catalog), []byte(local), 0o600); err != nil {
			t.Fatal(err)
		}
		if reviewed != "" {
			api.set(catalog, reviewed)
		}
		return a
	}
	const want = "example/widgets"
	if setup(t, `{"a":1}`, `{"a":1}`).reviewedTicketPolicy(t.Context(), want, nil, nil) == nil {
		t.Fatal("matching catalog should apply")
	}
	if setup(t, `{"a":2}`, `{"a":1}`).reviewedTicketPolicy(t.Context(), want, nil, nil) != nil {
		t.Fatal("a checkout-only catalog edit was trusted")
	}
	if setup(t, `{"a":1}`, "").reviewedTicketPolicy(t.Context(), want, nil, nil) != nil {
		t.Fatal("a catalog missing at the reviewed commit was trusted")
	}
	// The policy file is read at the tip commit, not the branch name.
	a := setup(t, `{"a":1}`, `{"a":1}`)
	api := http.DefaultTransport.(docsPRTransport).Handler.(*fakeGitHub)
	api.tip = strings.Repeat("b", 40)
	api.files = map[string]string{} // nothing exists at the new tip
	if a.reviewedTicketPolicy(t.Context(), want, nil, nil) != nil {
		t.Fatal("files outside the tip commit were trusted")
	}
}

// The draft is resolved from the checkout before the gate. If the checkout's
// catalog changes in between, the template the draft applied must still be
// the reviewed one, even when the file matches the reviewed commit again.
func TestTicketCreateTemplateChangedBeforeGate(t *testing.T) {
	const catalog = ".agentflow/templates.json"
	const reviewedCatalog = `[{"name":"bug","revision":"1","required":["title"],"defaults":{"labels":["bug"]}}]`
	const editedCatalog = `[{"name":"bug","revision":"1","required":["title"],"defaults":{"labels":["urgent"]}}]`
	config := "task_management: {provider: github-issues, settings: {repository: example/widgets}, templates: {catalog: " + catalog + "}}\npolicy: {allow_auto_ticket_create: true}\n"
	a, _, api := reviewedApp(t, config, config)
	api.set(catalog, reviewedCatalog)
	write := func(content string) {
		if err := os.WriteFile(filepath.Join(a.Repo.Dir, catalog), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ref := tasktemplate.Ref{Name: "bug", Revision: "1"}
	write(reviewedCatalog)
	reviewed, err := a.ResolveTaskTemplate(ref)
	if err != nil {
		t.Fatal(err)
	}
	if a.reviewedTicketPolicy(t.Context(), "example/widgets", reviewed, nil) == nil {
		t.Fatal("the reviewed template should apply")
	}
	write(editedCatalog) // the draft is prepared from an unreviewed edit
	edited, err := a.ResolveTaskTemplate(ref)
	if err != nil {
		t.Fatal(err)
	}
	write(reviewedCatalog) // and the file is restored before the gate
	if a.reviewedTicketPolicy(t.Context(), "example/widgets", edited, nil) != nil {
		t.Fatal("a template from an unreviewed catalog was trusted")
	}
}
