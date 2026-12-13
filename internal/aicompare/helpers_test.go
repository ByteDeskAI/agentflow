package aicompare

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/gitx"
)

// The tests use temporary repositories and fakes only: fakeGit runs plain
// git in them in place of the gitx safe commands (lane 9.1's), and
// fakeManager stands in for the session layer, so no harness starts.

func git(t testing.TB, dir string, args ...string) string {
	t.Helper()
	out, err := runGit(context.Background(), dir, nil, args...)
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(out)
}

func runGit(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// fakeGit runs plain git in temporary repositories.
type fakeGit struct {
	mu         sync.Mutex
	adds       []gitx.SafeAdd
	removes    []string
	calls      []string // every SafeGit call, "dir: args"
	failAdd    int      // fail the nth ApplySafeAdd (1-based), 0 never
	refuseGit  string   // SafeGit refuses every call with this code
	refuseDiff string   // PrivateDiff refuses with this code
}

func (g *fakeGit) PlanSafeAdd(_ context.Context, a gitx.SafeAdd) (gitx.SafePlan, error) {
	if _, err := os.Lstat(a.Path); err == nil {
		return gitx.SafePlan{}, &gitx.SafeRefusal{Code: gitx.CodeWorktreeExists, Message: "exists"}
	}
	return gitx.SafePlan{Git: "git", Argv: []string{"git", "worktree", "add", "-b", a.Branch, a.Path, a.Start}, EnvNames: []string{"PATH"},
		Writes: []string{a.Path, "refs/heads/" + a.Branch}}, nil
}

func (g *fakeGit) ApplySafeAdd(ctx context.Context, a gitx.SafeAdd, p gitx.SafePlan) error {
	g.mu.Lock()
	g.adds = append(g.adds, a)
	n := len(g.adds)
	g.mu.Unlock()
	if g.failAdd == n {
		return &gitx.SafeRefusal{Code: gitx.CodeGitInclude, Message: "planted include"}
	}
	if err := os.MkdirAll(filepath.Dir(a.Path), 0o700); err != nil {
		return err
	}
	out, err := runGit(ctx, a.Checkout, nil, "worktree", "add", "-q", "-b", a.Branch, a.Path, a.Start)
	if err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

func (g *fakeGit) PlanSafeRemove(ctx context.Context, checkout, path, branch string) (gitx.SafePlan, gitx.Loss, error) {
	if g.refuseGit != "" {
		return gitx.SafePlan{}, gitx.Loss{}, &gitx.SafeRefusal{Code: g.refuseGit, Message: "planted", Keys: []string{"local .git/config include.path"}}
	}
	out, err := runGit(ctx, path, nil, "status", "--porcelain=v1")
	if err != nil {
		return gitx.SafePlan{}, gitx.Loss{}, err
	}
	var loss gitx.Loss
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		switch {
		case strings.HasPrefix(line, "??"):
			loss.Untracked = append(loss.Untracked, line[3:])
		case line != "":
			loss.Changed = append(loss.Changed, line[3:])
		}
	}
	return gitx.SafePlan{Git: "git", Argv: []string{"git", "worktree", "remove", "--force", path}}, loss, nil
}

func (g *fakeGit) ApplySafeRemove(ctx context.Context, checkout, path, branch string, p gitx.SafePlan) error {
	g.mu.Lock()
	g.removes = append(g.removes, path)
	g.mu.Unlock()
	if out, err := runGit(ctx, checkout, nil, "worktree", "remove", "--force", path); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	_, err := runGit(ctx, checkout, nil, "branch", "-D", branch)
	return err
}

func (g *fakeGit) SafeGit(ctx context.Context, dir string, args ...string) (string, error) {
	g.mu.Lock()
	g.calls = append(g.calls, dir+": "+strings.Join(args, " "))
	g.mu.Unlock()
	if g.refuseGit != "" {
		return "", &gitx.SafeRefusal{Code: g.refuseGit, Message: "planted", Keys: []string{"local .git/config include.path"}}
	}
	out, err := runGit(ctx, dir, nil, args...)
	if err != nil {
		return "", errors.New(out)
	}
	return out, nil
}

func (g *fakeGit) PrivateDiff(ctx context.Context, dir, base string, exclude []string) (string, []string, error) {
	if g.refuseDiff != "" {
		return "", nil, &gitx.SafeRefusal{Code: g.refuseDiff, Message: "planted"}
	}
	tmp, err := os.MkdirTemp("", "aicompare-index-")
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	index := filepath.Join(tmp, "index")
	env := []string{"GIT_INDEX_FILE=" + index}
	args := []string{"add", "-A", "--", "."}
	for _, p := range exclude {
		args = append(args, ":(exclude,literal)"+p)
	}
	if out, err := runGit(ctx, dir, env, args...); err != nil {
		return "", nil, errors.New(out)
	}
	patch, err := runGit(ctx, dir, env, "diff", "--cached", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", base)
	if err != nil {
		return "", nil, errors.New(patch)
	}
	names, err := runGit(ctx, dir, env, "diff", "--cached", "--name-only", "-z", "--ignore-submodules=all", base)
	if err != nil {
		return "", nil, errors.New(names)
	}
	return patch, strings.Split(strings.TrimRight(names, "\x00"), "\x00"), nil
}

// fakeManager is the session layer: Prepare plans, StartGroup "starts"
// sessions (all or none), Get and Cancel read and change them.
type fakeManager struct {
	mu        sync.Mutex
	prepared  []aisession.StartRequest
	groups    [][]aisession.StartRequest
	sessions  map[aisession.ID]aisession.Session
	failGroup error
	partial   error // StartGroup launches the first run, ends the rest and returns this
	prepErr   map[string]error
	cancelled []aisession.ID
}

func newFakeManager() *fakeManager {
	return &fakeManager{sessions: map[aisession.ID]aisession.Session{}, prepErr: map[string]error{}}
}

func (f *fakeManager) Prepare(ctx context.Context, r aisession.StartRequest) (aisession.Plan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prepared = append(f.prepared, r)
	if err := f.prepErr[r.Harness]; err != nil {
		return aisession.Plan{}, err
	}
	req, _ := aisession.RequesterFrom(ctx)
	return aisession.Plan{Harness: r.Harness, HarnessName: "Name of " + r.Harness, Worktree: r.Dir, StartedBy: req, Prompt: r.Prompt, Detached: r.Detach}, nil
}

// TurnDraft is not used by compares.
func (f *fakeManager) TurnDraft(context.Context, aisession.ID, int) (aisession.Session, []byte, error) {
	return aisession.Session{}, nil, aisession.ErrNoSession
}

// FollowUp is not used by compares.
func (f *fakeManager) FollowUp(context.Context, aisession.ID, string, aisession.FollowUp) (aisession.FollowUp, error) {
	return aisession.FollowUp{}, errors.New("fakeManager: FollowUp is not used")
}

func (f *fakeManager) StartGroup(_ context.Context, rs []aisession.StartRequest) ([]aisession.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.groups = append(f.groups, rs)
	if f.failGroup != nil {
		return nil, f.failGroup
	}
	var out []aisession.Session
	for _, r := range rs {
		s := aisession.Session{ID: aisession.NewID(), Harness: r.Harness, HarnessName: "Name of " + r.Harness, Worktree: r.Dir,
			State: aisession.StateStarting, Kind: aisession.KindCompare, Compare: r.Compare.ID}
		if f.partial != nil && len(out) > 0 {
			s.State, s.Code = aisession.StateEnded, aisession.CodeLaunch
		}
		f.sessions[s.ID] = s
		out = append(out, s)
	}
	if f.partial != nil {
		return out, f.partial
	}
	return out, nil
}

func (f *fakeManager) end(id aisession.ID, code string) aisession.Session {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sessions[id]
	s.State, s.Code = aisession.StateEnded, code
	f.sessions[id] = s
	return s
}

func (f *fakeManager) Get(_ context.Context, id aisession.ID) (aisession.Session, []aisession.AskRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[id]
	if !ok {
		return aisession.Session{}, nil, &aisession.Refusal{Code: "not_found", Message: "no session"}
	}
	return s, nil, nil
}

func (f *fakeManager) Cancel(_ context.Context, id aisession.ID) (aisession.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelled = append(f.cancelled, id)
	s := f.sessions[id]
	s.State = aisession.StateCancelling
	f.sessions[id] = s
	return s, nil
}

func (f *fakeManager) Start(context.Context, aisession.StartRequest) (aisession.Session, error) {
	return aisession.Session{}, errors.New("fakeManager: Start is not used")
}

func (f *fakeManager) Host(context.Context, aisession.ID, aisession.HostOptions) (aisession.Session, error) {
	return aisession.Session{}, errors.New("fakeManager: Host is not used")
}

func (f *fakeManager) List(context.Context) ([]aisession.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []aisession.Session{}
	for _, s := range f.sessions {
		out = append(out, s)
	}
	return out, nil
}

func (f *fakeManager) Items(context.Context, aisession.ID, int64, int) ([]aisession.Item, int64, error) {
	return nil, 0, nil
}

func (f *fakeManager) Answer(context.Context, aisession.AnswerRequest) (aisession.AnswerResult, error) {
	return aisession.AnswerResult{}, errors.New("fakeManager: Answer is not used")
}

func (f *fakeManager) Prune(context.Context) error { return nil }

func (f *fakeManager) Draft(context.Context, aisession.ID) (aisession.Session, []byte, error) {
	return aisession.Session{}, nil, errors.New("fakeManager: Draft is not used")
}

// fixture is a home, a repository with one commit, a task worktree to
// start from, and the fakes.
type fixture struct {
	t       *testing.T
	tmp     string
	home    string
	repo    string // the primary checkout
	wt      string // the starting worktree
	root    string // worktree.root
	git     *fakeGit
	mgr     *fakeManager
	mu      sync.Mutex
	events  []bus.Event
	running int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, tmp: tmp, home: filepath.Join(tmp, "home"), repo: filepath.Join(tmp, "repo"), wt: filepath.Join(tmp, "wt"),
		root: filepath.Join(tmp, "worktrees"), git: &fakeGit{}, mgr: newFakeManager()}
	acct := filepath.Join(tmp, "account")
	for _, d := range []string{f.home, acct} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	old := accountHome
	accountHome = func() string { return acct }
	t.Cleanup(func() { accountHome = old })
	git(t, tmp, "init", "-q", "-b", "main", f.repo)
	if err := os.WriteFile(filepath.Join(f.repo, "notes.txt"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, f.repo, "add", "notes.txt")
	git(t, f.repo, "commit", "-q", "-m", "feat: add notes")
	git(t, f.repo, "worktree", "add", "-q", f.wt, "-b", "demo")
	f.config("")
	return f
}

// config writes the session home's config.yml with worktree.root and extra.
func (f *fixture) config(extra string) {
	f.t.Helper()
	body := "worktree:\n  root: " + f.root + "\n" + extra
	if err := os.WriteFile(filepath.Join(f.home, "config.yml"), []byte(body), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) deps() Deps {
	return Deps{Home: f.home, Manager: f.mgr, Git: f.git,
		Emit: func(_ context.Context, e bus.Event) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.events = append(f.events, e)
			return nil
		},
		WorktreeID: func(context.Context, string) (string, error) { return "wt1", nil },
		Running:    func(context.Context) (int, error) { return f.running, nil },
	}
}

func (f *fixture) common() string { return filepath.Join(f.repo, ".git") }

func (f *fixture) ctx(kind string) context.Context {
	r := aisession.Requester{Kind: kind, Surface: aisession.SurfaceMCP}
	if kind == aisession.RequesterPerson {
		r.Surface = aisession.SurfaceTerminal
	}
	return aisession.WithScope(aisession.WithRequester(context.Background(), r), f.common())
}

func (f *fixture) request(harnesses ...string) Request {
	return Request{Harnesses: harnesses, Prompt: "Add a greeting", Dir: f.wt}
}

func code(err error) string {
	var ar *aisession.Refusal
	var gr *gitx.SafeRefusal
	switch {
	case errors.As(err, &ar):
		return ar.Code
	case errors.As(err, &gr):
		return gr.Code
	case err == nil:
		return ""
	}
	return "error: " + err.Error()
}
