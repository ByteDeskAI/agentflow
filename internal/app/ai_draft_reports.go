package app

// The read methods of the standup and end-of-day drafts (ADR "Phase 10B
// report features"). Unlike Standup, which reads the person's work across
// every repository and project, they read this repository's activity only
// (R11): commits on its local branches by the configured author, pull
// requests of origin found with a repo: search, and the tasks named by those
// commits or the branch name. Nothing here writes, posts or stages.

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Helms-AI/agentflow/internal/gitx"
	"github.com/Helms-AI/agentflow/internal/provider"
	"github.com/Helms-AI/agentflow/internal/provider/legacy"
)

const (
	reportMaxCommits = 200
	reportMaxTasks   = 10
)

// reportNow is the clock of the report windows (a variable for tests).
var reportNow = time.Now

// ReportTask is one task named by a report's commits or the branch name.
type ReportTask struct {
	Key, Title, Status string
}

// ReportDraft is the material of a standup summary.
type ReportDraft struct {
	Subjects []string     // newest first
	PRs      []string     // this repository's, by the viewer
	Reviewed []string     // this repository's, reviewed by the viewer
	Tasks    []ReportTask // at most 10
	Source   string       // the task provider
}

// EODTask is one task with the subjects of the commits that name it.
type EODTask struct {
	Key      string
	Subjects []string
}

// EODDraft is the material of end-of-day notes: at most 10 tasks, by key.
type EODDraft struct {
	Tasks []EODTask
}

type reportCommit struct{ subject, message string }

// ReportDraftContext reads what a standup summary may send: this
// repository's activity since since ago, 0 meaning since the last working
// day.
func (a *App) ReportDraftContext(ctx context.Context, since time.Duration) (*ReportDraft, error) {
	if since == 0 {
		since = lastWorkingDay()
	}
	from := reportNow().Add(-since)
	commits, err := a.reportCommits(ctx, from)
	if err != nil {
		return nil, err
	}
	d := &ReportDraft{Source: a.draftTaskSource()}
	var keys []string
	if key := a.CurrentKey(ctx); key != "" {
		keys = append(keys, key)
	}
	for _, c := range commits {
		d.Subjects = append(d.Subjects, withoutAddresses(c.subject))
		for _, key := range a.reportKeys(c.message) {
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	// GitHub is read only for a GitHub origin, and searched only for it (R11).
	repo, github := a.reportOrigin(ctx)
	if github {
		d.PRs, d.Reviewed = a.reportPulls(ctx, repo, from)
	}
	d.Tasks = a.reportTasks(ctx, keys, github)
	return d, nil
}

// EODDraftContext reads what end-of-day notes may send: for each task a
// commit since since ago names, the subjects of those commits; 0 means since
// local midnight. It reads no provider. The notes become the input of
// eod.post, so a repository that cannot post them is refused first.
func (a *App) EODDraftContext(ctx context.Context, since time.Duration) (*EODDraft, error) {
	if _, err := a.jiraSite(); err != nil {
		return nil, deliveryRefusal("eod_unsupported",
			"End-of-day notes are posted with agentflow eod post, which needs the Jira task provider and its site.",
			"Set up the Jira task provider to draft notes for agentflow eod post, or comment on each task with agentflow comment.")
	}
	now := reportNow()
	from := now.Add(-since)
	if since == 0 {
		year, month, day := now.Date()
		from = time.Date(year, month, day, 0, 0, 0, 0, now.Location())
	}
	commits, err := a.reportCommits(ctx, from)
	if err != nil {
		return nil, err
	}
	var tasks []EODTask
	for _, c := range commits {
		for _, key := range a.reportKeys(c.message) {
			if !a.reportsJiraKey(key) {
				continue
			}
			i := slices.IndexFunc(tasks, func(t EODTask) bool { return t.Key == key })
			if i < 0 {
				// The newest commits come first: past the limit, the tasks
				// worked on longest ago are left out.
				if len(tasks) == reportMaxTasks {
					continue
				}
				i, tasks = len(tasks), append(tasks, EODTask{Key: key})
			}
			tasks[i].Subjects = append(tasks[i].Subjects, withoutAddresses(c.subject))
		}
	}
	if len(tasks) == 0 {
		return nil, deliveryRefusal("no_task", "No commit of yours in that time names a task.",
			"Name the task in the commit message, or post the note yourself with agentflow eod post KEY=NOTE.")
	}
	slices.SortFunc(tasks, func(x, y EODTask) int { return strings.Compare(x.Key, y.Key) })
	return &EODDraft{Tasks: tasks}, nil
}

// reportCommits is the configured author's commits on the local branches
// since from, newest first. It refuses an empty window (nothing_to_draft).
func (a *App) reportCommits(ctx context.Context, from time.Time) ([]reportCommit, error) {
	// With no address, the filter "<>" would match every commit whose author
	// has none.
	email := a.Repo.UserEmail(ctx)
	if email == "" {
		return nil, deliveryRefusal("nothing_to_draft", "git has no user.email, so your commits cannot be told from others'.",
			"Set git config user.email, then draft again.")
	}
	// A .mailmap, which anyone can commit, must not pass another address off
	// as the author's.
	out, err := a.Repo.Git(ctx, "log", "--branches", "--date-order", "--no-merges", "--no-use-mailmap", "--fixed-strings", "--author=<"+email+">",
		"--since="+from.Format(time.RFC3339), "--max-count="+strconv.Itoa(reportMaxCommits),
		"--no-show-signature", "--no-decorate", "--no-color", "--no-notes", "--format=%s%x00%B%x00", "--")
	if err != nil {
		return nil, err
	}
	var commits []reportCommit
	for fields := strings.Split(out, "\x00"); len(fields) >= 2; fields = fields[2:] {
		commits = append(commits, reportCommit{subject: strings.TrimSpace(fields[0]), message: strings.TrimSpace(fields[1])})
	}
	if len(commits) == 0 {
		return nil, deliveryRefusal("nothing_to_draft", "You have no commit on a local branch of this repository in that time.",
			"Commit first, or look further back with --since (since_hours).")
	}
	return commits, nil
}

// reportKeys is the task keys a commit message names. A message whose task
// references do not parse names none.
func (a *App) reportKeys(message string) []string {
	if a.Cfg.Providers.TaskManagement.Provider == "none" {
		return nil
	}
	keys, err := a.keysInMessages([]string{message}, false)
	if err != nil {
		return nil
	}
	return keys
}

// reportOrigin is owner/name of the remote named origin, when the code host
// is GitHub.com and origin is a repository there (R11). GitHubRepo is not
// that: it names where a pull request would go, upstream in a fork.
func (a *App) reportOrigin(ctx context.Context) (string, bool) {
	repo, cause := a.reportOriginCause(ctx)
	return repo, cause == ""
}

// Why reportOrigin found no GitHub origin (phase 11 B.17): the refusal
// keeps its code, no_github, and its message names the cause.
const (
	originProviderNotGitHub = "provider_not_github" // the code-hosting provider is another one
	originDetectFailed      = "detect_failed"       // the remotes could not be read or checked
	originMissing           = "no_origin"           // no remote is named origin
	originNotGitHub         = "origin_not_github"   // origin is not a GitHub.com repository
)

// reportOriginCause is reportOrigin with the cause when there is none ("" when
// there is one). It finds the same origin reportOrigin always did.
func (a *App) reportOriginCause(ctx context.Context) (string, string) {
	if p := a.Cfg.Providers.CodeHosting.Provider; p != "" && p != "auto" && p != "github" {
		return "", originProviderNotGitHub
	}
	d, err := a.detectForge(ctx)
	if err != nil {
		return "", originDetectFailed
	}
	i := slices.IndexFunc(d.Remotes, func(r gitx.Remote) bool { return r.Name == "origin" })
	switch {
	case i < 0:
		return "", originMissing
	case d.Remotes[i].Forge != gitx.ForgeGitHub || !publicGitHubRemote(d.Remotes[i].URL):
		return "", originNotGitHub
	}
	if _, err := a.githubRemotes(ctx); err != nil {
		return "", originDetectFailed
	}
	return d.Remotes[i].URL.Path, ""
}

// reportPulls is the titles of origin's pull requests the viewer
// opened, and of those they reviewed, updated since from. Every search
// carries repo: (R11). A search that fails adds nothing.
func (a *App) reportPulls(ctx context.Context, repo string, from time.Time) (own, reviewed []string) {
	c, err := a.GitHub(ctx)
	if err != nil {
		return nil, nil
	}
	me, err := c.Viewer(ctx)
	if err != nil || me == "" {
		return nil, nil
	}
	updated := from.UTC().Format("2006-01-02T15:04:05Z")
	if prs, err := c.SearchPRs(ctx, fmt.Sprintf("repo:%s author:%s updated:>=%s", repo, me, updated)); err == nil {
		for _, p := range prs {
			own = append(own, fmt.Sprintf("%s (%s)", withoutAddresses(p.Title), p.State))
		}
	}
	if prs, err := c.SearchPRs(ctx, fmt.Sprintf("repo:%s reviewed-by:%s -author:%s updated:>=%s", repo, me, me, updated)); err == nil {
		for _, p := range prs {
			reviewed = append(reviewed, withoutAddresses(p.Title))
		}
	}
	return own, reviewed
}

// reportTasks reads the title and status of the tasks keys name, asking for
// at most reportMaxTasks. A task that cannot be read is left out. github
// says that origin is a GitHub repository.
func (a *App) reportTasks(ctx context.Context, keys []string, github bool) []ReportTask {
	if a.Cfg.Providers.TaskManagement.Provider == "none" {
		return nil
	}
	var out []ReportTask
	asked := 0
	for _, key := range keys {
		if asked == reportMaxTasks {
			break
		}
		var task provider.Task
		var err error
		if a.UsesTaskRefs() {
			ref, refErr := a.taskRef(ctx, key)
			if refErr != nil || !a.reportsTask(ctx, ref, github) {
				continue
			}
			asked++
			task, err = a.getTask(ctx, ref)
		} else {
			if !a.reportsJiraKey(key) {
				continue
			}
			asked++
			task, err = a.jiraTask(ctx, key)
		}
		if err != nil {
			continue
		}
		out = append(out, ReportTask{Key: key, Title: withoutAddresses(task.Title), Status: task.State.Name})
	}
	return out
}

// reportsTask reports whether a report may read ref (R11): a GitHub issue of
// this repository's issue repository, and only with a GitHub origin; an
// Asana task of the configured project; any task of a file provider, which
// lives in the repository.
func (a *App) reportsTask(ctx context.Context, ref provider.Ref, github bool) bool {
	switch {
	case a.usesIssues():
		if !github {
			return false
		}
		repo, err := a.defaultIssueRepo(ctx)
		return err == nil && strings.EqualFold(ref.Scope, repo)
	case a.usesAsana():
		return ref.Scope == a.asanaSettings().Project
	}
	return true
}

// reportsJiraKey reports whether key is of a project this repository lists
// (any project when it lists none): the keys eod post accepts. Another
// project's titles are not read (R11), and one note outside the list would
// make eod post refuse them all.
func (a *App) reportsJiraKey(key string) bool {
	ref, err := legacy.JiraRef("jira", key)
	return err == nil && a.jiraWriteScope(ref.Scope) == nil
}
