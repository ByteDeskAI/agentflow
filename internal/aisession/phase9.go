package aisession

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"github.com/Helms-AI/agentflow/internal/config"
)

// Phase 9 records ("Phase 9 session additions", the directory rule, and
// integration amendment 6). delegation.json is aisession's own record
// type: internal/delegate writes it through CreateDelegation and
// UpdateDelegation. compare.json is internal/aicompare's; the directory
// rule reads only its common, state, runs[].worktree and runs[].branch.
// Both store absolute, resolved paths. Records live under
// <home>/ai/delegations/<id>/ and <home>/ai/compares/<id>/, 0600 in 0700
// folders, and are never pruned.

const (
	delegationsDir = "delegations"
	comparesDir    = "compares"
	delegationFile = "delegation.json"
	compareFile    = "compare.json"
)

// Delegation states (DelegationRecord.State). Once started, the session's
// own state is what follows.
const (
	DelegationCreating  = "creating"
	DelegationStarted   = "started"
	DelegationFailed    = "failed"
	DelegationDiscarded = "discarded"
)

var (
	delegationIDRe = regexp.MustCompile(`^aid_[0-9a-f]{16}$`)
	compareIDRe    = regexp.MustCompile(`^aic_[0-9a-f]{16}$`)
)

// ValidDelegationID reports whether id is "aid_" and 16 lowercase hex.
func ValidDelegationID(id string) bool { return delegationIDRe.MatchString(id) }

// ValidCompareID reports whether id is "aic_" and 16 lowercase hex.
func ValidCompareID(id string) bool { return compareIDRe.MatchString(id) }

// DelegationRecord is delegation.json: one ACP delegation and the worktree
// agentflow created for it in the target.
type DelegationRecord struct {
	ID          string    `json:"id"`
	State       string    `json:"state"`
	Code        string    `json:"code,omitempty"`
	Origin      string    `json:"origin"` // the home repository's common git directory
	From        string    `json:"from"`   // the home worktree the delegation was started from
	Target      string    `json:"target"` // the worktree.checkouts name
	Checkout    string    `json:"checkout"`
	Common      string    `json:"common"` // the target's common git directory
	Worktree    string    `json:"worktree"`
	Branch      string    `json:"branch"`
	StartRef    string    `json:"start_ref"`
	Start       string    `json:"start"`
	StartDate   time.Time `json:"start_date"`
	Harness     string    `json:"harness"`
	HarnessName string    `json:"harness_name"`
	Session     ID        `json:"session,omitempty"`
	StartedBy   Requester `json:"started_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// compareRecord is the part of aicompare's compare.json the directory rule
// and the scope read.
type compareRecord struct {
	ID     string `json:"id"`
	Common string `json:"common"`
	State  string `json:"state"`
	Runs   []struct {
		Worktree string `json:"worktree"`
		Branch   string `json:"branch"`
	} `json:"runs"`
}

// ErrNoDelegation: no delegation has this ID.
var ErrNoDelegation = errors.New("aisession: no such delegation")

func delegationPath(home, id string) string {
	return filepath.Join(home, storeDir, delegationsDir, id, delegationFile)
}

// CompareRecordPath is where aicompare keeps a compare's record.
func CompareRecordPath(home, id string) string {
	return filepath.Join(home, storeDir, comparesDir, id, compareFile)
}

// CreateDelegation writes rec as a new delegation.json under the store
// lock, state creating. A delegation with the same ID refuses
// delegation_exists (R7): nothing is reused or overwritten.
func CreateDelegation(home string, rec DelegationRecord) error {
	if !ValidDelegationID(rec.ID) {
		return errors.New("aisession: invalid delegation ID")
	}
	st, err := openStore(home, time.Now)
	if err != nil {
		return err
	}
	return st.locked(func() error {
		dir := filepath.Dir(delegationPath(home, rec.ID))
		if err := mkdirPrivate(filepath.Dir(dir)); err != nil {
			return err
		}
		if err := os.Mkdir(dir, 0o700); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return refuse(RefuseDelegationExists, "A delegation with this ID already exists, so agentflow does not create it again.",
					"Run agentflow ai discard "+rec.ID+" first, or change the task.")
			}
			return err
		}
		rec.State = DelegationCreating
		now := st.now().UTC()
		rec.CreatedAt, rec.UpdatedAt = now, now
		return writeJSONPrivate(delegationPath(home, rec.ID), rec)
	})
}

// UpdateDelegation applies fn to delegation id under the store lock.
func UpdateDelegation(home, id string, fn func(*DelegationRecord) error) (DelegationRecord, error) {
	var out DelegationRecord
	st, err := openStore(home, time.Now)
	if err != nil {
		return out, err
	}
	err = st.locked(func() error {
		rec, err := ReadDelegation(home, id)
		if err != nil {
			return err
		}
		if err := fn(&rec); err != nil {
			return err
		}
		rec.ID = id
		rec.UpdatedAt = st.now().UTC()
		out = rec
		return writeJSONPrivate(delegationPath(home, id), rec)
	})
	return out, err
}

// ReadDelegation reads delegation id.
func ReadDelegation(home, id string) (DelegationRecord, error) {
	var rec DelegationRecord
	if !ValidDelegationID(id) {
		return rec, ErrNoDelegation
	}
	b, err := readGuarded(delegationPath(home, id), maxStoredFile)
	if errors.Is(err, fs.ErrNotExist) {
		return rec, ErrNoDelegation
	}
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(b, &rec); err != nil || rec.ID != id {
		return rec, fmt.Errorf("aisession: %s: delegation.json does not load", id)
	}
	return rec, nil
}

// ListDelegations returns every delegation record, newest first.
func ListDelegations(home string) ([]DelegationRecord, error) {
	ents, err := os.ReadDir(filepath.Join(home, storeDir, delegationsDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []DelegationRecord
	for _, e := range ents {
		if !e.IsDir() || !ValidDelegationID(e.Name()) {
			continue
		}
		if rec, err := ReadDelegation(home, e.Name()); err == nil {
			out = append(out, rec)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// RemoveDelegation removes delegation id's record folder, under the store
// lock. Only ai discard calls it, after the worktree is removed.
func RemoveDelegation(home, id string) error {
	if !ValidDelegationID(id) {
		return ErrNoDelegation
	}
	st, err := openStore(home, time.Now)
	if err != nil {
		return err
	}
	return st.locked(func() error { return os.RemoveAll(filepath.Dir(delegationPath(home, id))) })
}

func readCompareRecord(home, id string) (compareRecord, error) {
	var rec compareRecord
	if !ValidCompareID(id) {
		return rec, errors.New("aisession: invalid compare ID")
	}
	b, err := readGuarded(CompareRecordPath(home, id), maxStoredFile)
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(b, &rec); err != nil || rec.ID != id {
		return rec, fmt.Errorf("aisession: %s: compare.json does not load", id)
	}
	return rec, nil
}

func writeJSONPrivate(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(path, append(b, '\n'))
}

// startDir is what the directory rule found for a delegated or compare
// start.
type startDir struct {
	kind       string // KindDelegate, KindCompare
	id         string
	origin     string // a delegation's home common directory
	worktree   string // the record's worktree, resolved
	branch     string
	homeCommon string // the starting process's repository
	fromRoot   string // the starting process's worktree
	// preview: Prepare for a worktree that does not exist yet (the
	// confirmation before it is created). Start never previews.
	preview bool
}

// directoryRule checks a start with Delegate or Compare set against the
// record agentflow wrote ("Phase 9 session additions"): Dir is the
// record's worktree, a linked worktree on the record's branch; From is
// inside a worktree of the record's home repository; the record is in state
// creating. Anything else refuses not_worktree.
func (m *manager) directoryRule(ctx context.Context, r StartRequest, strict bool) (*startDir, error) {
	if r.Delegate == nil && r.Compare == nil {
		return nil, nil
	}
	bad := func(why string) error {
		return refuse(RefuseNotWorktree, "agentflow does not start this session: "+why+".", "")
	}
	if !strict && r.Dir != "" && filepath.IsAbs(r.Dir) {
		if _, err := os.Lstat(r.Dir); errors.Is(err, fs.ErrNotExist) {
			return m.previewDir(ctx, r, bad)
		}
	}
	if r.Delegate != nil && r.Compare != nil {
		return nil, bad("a start is a delegation or a compare run, not both")
	}
	if r.Draft != nil {
		return nil, bad("a draft is never delegated or compared")
	}
	d := &startDir{}
	from := ""
	var common string
	switch {
	case r.Delegate != nil:
		rec, err := ReadDelegation(m.o.Home, r.Delegate.ID)
		if err != nil {
			return nil, bad("its delegation record cannot be read")
		}
		if rec.State != DelegationCreating {
			return nil, bad("its delegation is not being created")
		}
		d.kind, d.id, d.origin, d.worktree, d.branch = KindDelegate, rec.ID, rec.Origin, rec.Worktree, rec.Branch
		from, common = r.Delegate.From, rec.Origin
	default:
		rec, err := readCompareRecord(m.o.Home, r.Compare.ID)
		if err != nil {
			return nil, bad("its compare record cannot be read")
		}
		if rec.State != "creating" {
			return nil, bad("its compare is not being created")
		}
		d.kind, d.id = KindCompare, rec.ID
		for _, run := range rec.Runs {
			if run.Worktree != "" && sameDir(run.Worktree, r.Dir) {
				d.worktree, d.branch = run.Worktree, run.Branch
			}
		}
		if d.worktree == "" {
			return nil, bad("the directory is not one of the compare's worktrees")
		}
		from, common = r.Compare.From, rec.Common
	}
	if d.worktree == "" || !sameDir(d.worktree, r.Dir) {
		return nil, bad("the directory is not the record's worktree")
	}
	root, gitDir, _, branch, err := worktreeOf(ctx, d.worktree)
	if err != nil || gitDir == "" || !sameDir(root, d.worktree) || branch != d.branch {
		return nil, bad("the record's worktree is not a worktree on its branch")
	}
	if _, wgd, wcommon, _, _ := worktreeOf(ctx, d.worktree); sameDir(wgd, wcommon) {
		return nil, bad("the record's worktree is a primary checkout")
	}
	if from == "" || !filepath.IsAbs(from) {
		return nil, bad("the starting directory is missing")
	}
	froot, _, fcommon, _, err := worktreeOf(ctx, from)
	if err != nil || !sameDir(fcommon, common) {
		return nil, bad("the starting directory is not in the record's home repository")
	}
	d.homeCommon, d.fromRoot = fcommon, froot
	return d, nil
}

// previewDir is the directory rule's answer for Prepare before the
// worktree exists: the session as it will be, in the starting process's
// repository's context (integration amendment for lanes 9.1 and 9.3).
// Nothing runs there and nothing is written.
func (m *manager) previewDir(ctx context.Context, r StartRequest, bad func(string) error) (*startDir, error) {
	d := &startDir{preview: true, worktree: filepath.Clean(r.Dir)}
	from := ""
	switch {
	case r.Delegate != nil:
		if !ValidDelegationID(r.Delegate.ID) {
			return nil, bad("the delegation ID is not valid")
		}
		d.kind, d.id, from = KindDelegate, r.Delegate.ID, r.Delegate.From
	default:
		if !ValidCompareID(r.Compare.ID) {
			return nil, bad("the compare ID is not valid")
		}
		d.kind, d.id, from = KindCompare, r.Compare.ID, r.Compare.From
	}
	if from == "" || !filepath.IsAbs(from) {
		return nil, bad("the starting directory is missing")
	}
	froot, _, fcommon, _, err := worktreeOf(ctx, from)
	if err != nil {
		return nil, bad("the starting directory is not in a git worktree")
	}
	d.homeCommon, d.fromRoot = fcommon, froot
	if d.kind == KindDelegate {
		d.origin = fcommon
	}
	return d, nil
}

// homeDisabled reports whether the home repository at the start (R3) set
// ai.sessions.disabled.
func homeDisabled(fromRoot string) bool {
	repo, _, err := config.LoadRepoCore(fromRoot)
	return err == nil && repo != nil && repo.AI.Sessions.Disabled
}

// StoreHome is the agentflow home of a session store opened by
// OpenStore, where the delegation and compare records live beside the
// sessions; "" for any other Store. The console's AI projection reads the
// records of the same home as the sessions it shows.
func StoreHome(st Store) string {
	if fs, ok := st.(*fileStore); ok {
		return filepath.Dir(fs.dir)
	}
	return ""
}
