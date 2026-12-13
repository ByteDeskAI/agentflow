package watch_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Helms-AI/agentflow/internal/bus"
	"github.com/Helms-AI/agentflow/internal/bus/bustest"
	"github.com/Helms-AI/agentflow/internal/watch"
)

// soakScale reads the soak scale (ADR, "Phase 11 soak tests"): smoke scale
// in make test and CI, full scale when AGENTFLOW_SOAK=1 (make soak).
func soakScale(t *testing.T) soak {
	t.Helper()
	s := soak{full: os.Getenv("AGENTFLOW_SOAK") == "1", start: time.Now()}
	if s.full {
		t.Log("soak: full scale")
	}
	return s
}

type soak struct {
	full  bool
	start time.Time
}

func (s soak) pick(smoke, full int) int {
	if s.full {
		return full
	}
	return smoke
}

// done logs the elapsed time and, at full scale, warns when it passed the
// budget by more than half. A slow machine is not a failure.
func (s soak) done(t *testing.T, budget time.Duration) {
	t.Helper()
	took := time.Since(s.start)
	t.Logf("soak: %s took %s (full budget %s)", t.Name(), took.Round(time.Millisecond), budget)
	if s.full && took > budget+budget/2 {
		t.Logf("soak: WARNING %s took %s, more than half again its budget %s", t.Name(), took.Round(time.Millisecond), budget)
	}
}

// collector keeps every event a watcher publishes.
type collector struct {
	mu     sync.Mutex
	events []bus.Event
	more   chan struct{} // closed and replaced on each event
	errs   []error
}

// runWatcher starts w on a bus and collects its events until the test
// ends.
func runWatcher(t *testing.T, w *watch.FileWatcher, c *collector) {
	t.Helper()
	b := bustest.New(bus.Options{})
	all, _ := bus.ParseTopic("*/*/**")
	sub, err := b.Subscribe(bus.SubscribeOptions{Name: "soak", Buffer: 1 << 16}, all)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx, b) }()
	read := make(chan struct{})
	go func() {
		defer close(read)
		for e := range sub.Events() {
			c.mu.Lock()
			c.events = append(c.events, e)
			close(c.more)
			c.more = make(chan struct{})
			c.mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
		_ = b.Close()
		<-read
	})
}

func newCollector() *collector { return &collector{more: make(chan struct{})} }

func (c *collector) onError(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.errs = append(c.errs, err)
}

// waitFor returns the first event from index from on that matches pred,
// or false after d.
func (c *collector) waitFor(from int, d time.Duration, pred func(bus.Event) bool) (bus.Event, bool) {
	deadline := time.After(d)
	for i := from; ; {
		c.mu.Lock()
		for ; i < len(c.events); i++ {
			if pred(c.events[i]) {
				e := c.events[i]
				c.mu.Unlock()
				return e, true
			}
		}
		more := c.more
		c.mu.Unlock()
		select {
		case <-more:
		case <-deadline:
			return bus.Event{}, false
		}
	}
}

func (c *collector) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.events)
}

func (c *collector) all() []bus.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]bus.Event(nil), c.events...)
}

func headIs(t *testing.T, wt bus.WorktreeID, ref, oid string) func(bus.Event) bool {
	return func(e bus.Event) bool {
		if e.Type != bus.TypeGitHeadChanged || e.Worktree != wt {
			return false
		}
		p := payload[bus.GitHeadChanged](t, e)
		return (ref == "" || p.Ref == ref) && (oid == "" || p.OID == oid)
	}
}

// openFDs counts this process's open descriptors, or -1 where /dev/fd
// does not list them.
func openFDs() int {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return -1
	}
	list, err := os.ReadDir("/dev/fd")
	if err != nil {
		return -1
	}
	return len(list)
}

// soakWorktree is one watched worktree and what the test did in it.
type soakWorktree struct {
	repo   bus.RepoID
	id     bus.WorktreeID
	root   string
	main   string // the repository's primary checkout
	branch string
	n      int // commits and branches made, for unique names
}

func (wt *soakWorktree) target(t *testing.T) watch.Target {
	t.Helper()
	tg, err := watch.NewTarget(context.Background(), wt.repo, wt.id, wt.root)
	if err != nil {
		t.Fatal(err)
	}
	return tg
}

// soakRepo creates a repository with linked worktrees, each on its own
// branch, and returns its primary checkout and worktrees.
func soakRepo(t *testing.T, dir string, repo bus.RepoID, linked int) []*soakWorktree {
	t.Helper()
	root := filepath.Join(dir, "main")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, root, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(root, "a.txt"), "base\n")
	git(t, root, "add", "a.txt")
	git(t, root, "commit", "-q", "-m", "base")
	wts := []*soakWorktree{{repo: repo, id: "main", root: root, main: root, branch: "main"}}
	for i := range linked {
		name := fmt.Sprintf("w%d", i)
		wt := filepath.Join(dir, name)
		git(t, root, "worktree", "add", "-q", "-b", name, wt)
		wts = append(wts, &soakWorktree{repo: repo, id: bus.WorktreeID(name), root: wt, main: root, branch: name})
	}
	return wts
}

// noAutoGC turns git's automatic gc off. It would pack every loose ref in
// the background: a rescan of every worktree, which is not one of the
// changes these tests time, and a rescan they did not cause.
// TestCommitCheckoutAndBranches covers packed refs.
func noAutoGC(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{"GIT_CONFIG_COUNT": "2", "GIT_CONFIG_KEY_0": "gc.auto", "GIT_CONFIG_VALUE_0": "0",
		"GIT_CONFIG_KEY_1": "maintenance.auto", "GIT_CONFIG_VALUE_1": "false"} {
		t.Setenv(k, v)
	}
}

// TestSoakManyWorktrees watches many repositories, one with many linked
// worktrees, in notify mode, while commits, checkouts and index changes
// run in random worktrees and worktrees come and go. Each HEAD change
// gives exactly one event for its worktree within MaxDelay + 1 s, each
// index change an event; a removed worktree gives none and gives its
// watches back; and no queue overflow goes without a rescan.
func TestSoakManyWorktrees(t *testing.T) {
	sc := soakScale(t)
	defer sc.done(t, 4*time.Minute)
	isolateGit(t)
	noAutoGC(t)
	repos, linked, actions, churn := sc.pick(2, 20), sc.pick(2, 200), sc.pick(4, 400), sc.pick(1, 50)
	latency := watch.MaxDelay + time.Second

	base := t.TempDir()
	var wts []*soakWorktree
	for r := range repos {
		n := 1
		if r == 0 {
			n = linked
		}
		wts = append(wts, soakRepo(t, filepath.Join(base, fmt.Sprintf("r%d", r)), bus.RepoID(fmt.Sprintf("%016x", r+1)), n)...)
	}

	c := newCollector()
	var overflows int
	var omu sync.Mutex
	w, err := watch.New(watch.Options{Mode: watch.ModeNotify, OnError: c.onError, NewNotify: func() (watch.Source, error) {
		s, err := watch.NewNotifySource()
		if err != nil {
			return nil, err
		}
		return newTee(s, func() { omu.Lock(); overflows++; omu.Unlock() }), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, wt := range wts {
		if err := w.Add(wt.target(t)); err != nil {
			t.Fatal(err)
		}
		if m, _ := w.Mode(wt.repo, wt.id); m != watch.ModeNotify {
			t.Fatalf("%s/%s polls: %v", wt.repo, wt.id, c.errs)
		}
	}
	runWatcher(t, w, c)

	rng := rand.New(rand.NewPCG(5, 6))
	type expect struct {
		wt       *soakWorktree
		ref, oid string
	}
	var heads []expect
	removedAt := map[bus.WorktreeID]int{} // event count when the worktree was removed
	act := func(wt *soakWorktree) {
		from := c.len()
		switch rng.IntN(3) {
		case 0: // commit
			wt.n++
			writeFile(t, filepath.Join(wt.root, "a.txt"), fmt.Sprintf("%s %d\n", wt.id, wt.n))
			git(t, wt.root, "commit", "-q", "-am", "soak")
			oid := git(t, wt.root, "rev-parse", "HEAD")
			ref := "refs/heads/" + wt.branch
			if _, ok := c.waitFor(from, latency, headIs(t, wt.id, ref, oid)); !ok {
				t.Fatalf("no head event for a commit in %s/%s within %s", wt.repo, wt.id, latency)
			}
			heads = append(heads, expect{wt, ref, oid})
		case 1: // checkout of a new branch
			wt.n++
			wt.branch = fmt.Sprintf("%s-b%d", wt.id, wt.n)
			git(t, wt.root, "checkout", "-q", "-b", wt.branch)
			ref, oid := "refs/heads/"+wt.branch, git(t, wt.root, "rev-parse", "HEAD")
			if _, ok := c.waitFor(from, latency, headIs(t, wt.id, ref, oid)); !ok {
				t.Fatalf("no head event for a checkout in %s/%s within %s", wt.repo, wt.id, latency)
			}
			heads = append(heads, expect{wt, ref, oid})
		default: // index change
			wt.n++
			writeFile(t, filepath.Join(wt.root, "a.txt"), fmt.Sprintf("%s staged %d\n", wt.id, wt.n))
			git(t, wt.root, "add", "a.txt")
			if _, ok := c.waitFor(from, latency, is(bus.TypeGitIndexChanged, wt.id)); !ok {
				t.Fatalf("no index event in %s/%s within %s", wt.repo, wt.id, latency)
			}
		}
	}
	for range actions {
		act(wts[rng.IntN(len(wts))])
	}

	// Worktrees come and go: the open descriptors return to where they
	// were once the added worktrees and their branches are gone.
	primary := wts[0]
	settle := func() int {
		time.Sleep(2 * watch.Quiet)
		return openFDs()
	}
	before := settle()
	var added []*soakWorktree
	for i := range churn {
		name := fmt.Sprintf("churn%d", i)
		root := filepath.Join(filepath.Dir(primary.main), name)
		git(t, primary.main, "worktree", "add", "-q", "-b", name, root)
		wt := &soakWorktree{repo: primary.repo, id: bus.WorktreeID(name), root: root, main: primary.main, branch: name}
		if err := w.Add(wt.target(t)); err != nil {
			t.Fatal(err)
		}
		added = append(added, wt)
		act(wt)
	}
	for _, wt := range added {
		if err := w.Remove(wt.repo, wt.id); err != nil {
			t.Fatal(err)
		}
		removedAt[wt.id] = c.len()
		git(t, wt.main, "worktree", "remove", "--force", wt.root)
		for _, b := range []string{string(wt.id), wt.branch} {
			_, _ = gitErr(wt.main, "branch", "-q", "-D", b)
		}
	}
	if before >= 0 {
		after := settle()
		for deadline := time.Now().Add(5 * time.Second); after > before && time.Now().Before(deadline); {
			after = settle()
		}
		if after > before {
			t.Errorf("open descriptors: %d before the churn, %d after it", before, after)
		}
		t.Logf("open descriptors: %d before the churn, %d after it", before, after)
	}

	// The remaining worktrees still report.
	for range max(1, actions/10) {
		act(wts[rng.IntN(len(wts))])
	}

	// Exactly one head event per HEAD change; none from a removed
	// worktree, none that no action caused.
	time.Sleep(watch.MaxDelay)
	events := c.all()
	matched := make([]int, len(heads))
	rescans := 0
	for _, e := range events {
		if e.Type == bus.TypeGitRefsChanged && len(payload[bus.GitRefsChanged](t, e).Refs) == 0 {
			rescans++
		}
		if e.Type != bus.TypeGitHeadChanged {
			continue
		}
		hit := false
		for i, x := range heads {
			if headIs(t, x.wt.id, x.ref, x.oid)(e) && x.wt.repo == e.Repo {
				matched[i]++
				hit = true
			}
		}
		if !hit {
			t.Errorf("head event no action caused: %s %s", e.Worktree, e.Payload)
		}
	}
	for i, n := range matched {
		if n != 1 {
			t.Errorf("HEAD change %d in %s (%s%s) gave %d events", i, heads[i].wt.id, heads[i].ref, heads[i].oid, n)
		}
	}
	for i, e := range events {
		if at, ok := removedAt[e.Worktree]; ok && i >= at {
			t.Errorf("event from removed worktree %s: %s %s", e.Worktree, e.Type, e.Payload)
		}
	}
	omu.Lock()
	n := overflows
	omu.Unlock()
	if n > 0 && rescans == 0 {
		t.Errorf("%d queue overflows, no rescan", n)
	}
	c.mu.Lock()
	errs := c.errs
	c.mu.Unlock()
	for _, err := range errs {
		t.Errorf("watcher error: %v", err)
	}
	t.Logf("%d worktrees in %d repositories, %d actions, %d HEAD changes, %d events, %d overflows, %d rescans",
		len(wts)+len(added), repos, actions+churn+max(1, actions/10), len(heads), len(events), n, rescans)
}

// tee wraps a Source and counts the ErrOverflow it reports.
type tee struct {
	watch.Source
	errs     chan error
	overflow func()
}

func newTee(s watch.Source, overflow func()) *tee {
	t := &tee{Source: s, errs: make(chan error, 8), overflow: overflow}
	go func() {
		defer close(t.errs)
		for err := range s.Errors() {
			if errors.Is(err, watch.ErrOverflow) {
				overflow()
			}
			t.errs <- err
		}
	}()
	return t
}

func (t *tee) Errors() <-chan error { return t.errs }

// limitedNotify is a notify Source with the kernel's limits brought low:
// past limit watched folders Add fails with ENOSPC, and past hard with
// EMFILE, both wrapping ErrUnsupported as the real Source does. Every
// overflowEvery changes it drops one and reports ErrOverflow.
type limitedNotify struct {
	watch.Source
	limit, hard, overflowEvery int
	onOverflow                 func() // called before each reported overflow

	mu       sync.Mutex
	live     map[string]bool
	attempts int
	refused  int
	changes  chan watch.Change
	errs     chan error
	seen     int
	reported int
}

func newLimitedNotify(s watch.Source, limit, hard, overflowEvery int, onOverflow func()) *limitedNotify {
	l := &limitedNotify{Source: s, limit: limit, hard: hard, overflowEvery: overflowEvery, onOverflow: onOverflow, live: map[string]bool{},
		changes: make(chan watch.Change, 1024), errs: make(chan error, 8)}
	go func() {
		defer close(l.changes)
		for ch := range s.Changes() {
			l.mu.Lock()
			l.seen++
			drop := l.seen%l.overflowEvery == 0
			if drop {
				l.reported++
			}
			l.mu.Unlock()
			if drop {
				l.onOverflow()
				// The change is lost, as in a real queue overflow.
				select {
				case l.errs <- watch.ErrOverflow:
				default:
				}
				continue
			}
			l.changes <- ch
		}
	}()
	go func() {
		for err := range s.Errors() {
			select {
			case l.errs <- err:
			default:
			}
		}
	}()
	return l
}

func (l *limitedNotify) Add(dir string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.live[dir] {
		return nil
	}
	if len(l.live) >= l.limit {
		l.attempts++
		l.refused++
		errno := syscall.ENOSPC
		if len(l.live)+l.attempts > l.hard {
			errno = syscall.EMFILE
		}
		return fmt.Errorf("watch %s: %w: %w", dir, watch.ErrUnsupported, errno)
	}
	if err := l.Source.Add(dir); err != nil {
		return err
	}
	l.live[dir] = true
	return nil
}

func (l *limitedNotify) Remove(dir string) error {
	l.mu.Lock()
	delete(l.live, dir)
	l.mu.Unlock()
	return l.Source.Remove(dir)
}

func (l *limitedNotify) Changes() <-chan watch.Change { return l.changes }
func (l *limitedNotify) Errors() <-chan error         { return l.errs }

// TestSoakWatchLimitsFallback runs a watcher whose notify Source hits the
// watch limits and overflows, then one forced to poll by AGENTFLOW_WATCH.
// Folders past the limit poll; a HEAD change in a polled folder arrives
// within PollInterval + MaxDelay (plus a second for git); each overflow
// leads to a rescan and no HEAD change is lost; forced polling polls every
// worktree.
func TestSoakWatchLimitsFallback(t *testing.T) {
	sc := soakScale(t)
	defer sc.done(t, time.Minute)
	isolateGit(t)
	noAutoGC(t)
	linked, commits := sc.pick(3, 30), sc.pick(3, 300)
	limit, hard, every := sc.pick(8, 50), sc.pick(12, 80), sc.pick(8, 1000)
	const poll = 100 * time.Millisecond
	latency := poll + watch.MaxDelay + time.Second
	wts := soakRepo(t, t.TempDir(), testRepo, linked)

	var src *limitedNotify
	var omu sync.Mutex
	var overflowAt []int // events collected when each overflow was reported
	c := newCollector()
	w, err := watch.New(watch.Options{PollInterval: poll, PollRefsInterval: 2 * poll, OnError: c.onError,
		NewNotify: func() (watch.Source, error) {
			s, err := watch.NewNotifySource()
			if err != nil {
				return nil, err
			}
			src = newLimitedNotify(s, limit, hard, every, func() {
				omu.Lock()
				overflowAt = append(overflowAt, c.len())
				omu.Unlock()
			})
			return src, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	modes := map[watch.Mode]int{}
	for _, wt := range wts {
		if err := w.Add(wt.target(t)); err != nil {
			t.Fatal(err)
		}
		m, _ := w.Mode(wt.repo, wt.id)
		modes[m]++
	}
	if modes[watch.ModeNotify] == 0 || modes[watch.ModePoll] == 0 {
		t.Fatalf("modes %v: the limit should leave some worktrees on notifications and move the rest to polling", modes)
	}
	runWatcher(t, w, c)

	rng := rand.New(rand.NewPCG(7, 8))
	var worst time.Duration
	commit := func(c *collector, wt *soakWorktree, within time.Duration) string {
		wt.n++
		writeFile(t, filepath.Join(wt.root, "a.txt"), fmt.Sprintf("%s %d\n", wt.id, wt.n))
		from := c.len()
		git(t, wt.root, "commit", "-q", "-am", "soak")
		start := time.Now()
		oid := git(t, wt.root, "rev-parse", "HEAD")
		if _, ok := c.waitFor(from, within, headIs(t, wt.id, "", oid)); !ok {
			t.Fatalf("no head event for a commit in %s within %s", wt.id, within)
		}
		worst = max(worst, time.Since(start))
		return oid
	}
	for range commits {
		wt := wts[rng.IntN(len(wts))]
		m, _ := w.Mode(wt.repo, wt.id)
		within := latency
		if m == watch.ModeNotify {
			// A dropped change waits for the rescan its overflow causes.
			within = 2 * latency
		}
		commit(c, wt, within)
	}
	src.mu.Lock()
	reported, refused := src.reported, src.refused
	src.mu.Unlock()
	rescan := func(e bus.Event) bool {
		return e.Type == bus.TypeGitRefsChanged && len(payload[bus.GitRefsChanged](t, e).Refs) == 0
	}
	rescans := 0
	for _, e := range c.all() {
		if rescan(e) {
			rescans++
		}
	}
	// Each overflow leads to a rescan after it.
	omu.Lock()
	at := append([]int(nil), overflowAt...)
	omu.Unlock()
	for i, from := range at {
		if _, ok := c.waitFor(from, latency, rescan); !ok {
			t.Errorf("overflow %d: no rescan after it", i+1)
		}
	}
	if reported == 0 {
		t.Error("the Source reported no overflow")
	}
	if refused == 0 {
		t.Error("the limit refused no folder")
	}
	t.Logf("modes %v, %d folders refused, %d overflows, %d rescans, worst HEAD latency %s", modes, refused, reported, rescans, worst)

	// AGENTFLOW_WATCH=poll polls every worktree.
	t.Setenv(watch.EnvMode, string(watch.ModePoll))
	c2 := newCollector()
	w2, err := watch.New(watch.Options{PollInterval: poll, PollRefsInterval: 2 * poll, OnError: c2.onError,
		NewNotify: func() (watch.Source, error) { return nil, errors.New("notifications must not start") }})
	if err != nil {
		t.Fatal(err)
	}
	for _, wt := range wts {
		if err := w2.Add(wt.target(t)); err != nil {
			t.Fatal(err)
		}
		if m, _ := w2.Mode(wt.repo, wt.id); m != watch.ModePoll {
			t.Fatalf("%s: mode %s under %s=poll", wt.id, m, watch.EnvMode)
		}
	}
	runWatcher(t, w2, c2)
	for _, i := range rng.Perm(len(wts))[:min(len(wts), sc.pick(1, len(wts)))] {
		commit(c2, wts[i], latency)
	}
	for _, cc := range []*collector{c, c2} {
		cc.mu.Lock()
		for _, err := range cc.errs {
			// Falling back is reported; nothing else may fail.
			if !errors.Is(err, watch.ErrUnsupported) && !errors.Is(err, fs.ErrNotExist) && err.Error() != "watch: notifications failed, polling instead" {
				t.Errorf("watcher error: %v", err)
			}
		}
		cc.mu.Unlock()
	}
}
