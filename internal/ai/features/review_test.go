package features_test

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Helms-AI/agentflow/internal/acp/acptest"
	"github.com/Helms-AI/agentflow/internal/ai"
	"github.com/Helms-AI/agentflow/internal/aisession"
	"github.com/Helms-AI/agentflow/internal/aisession/aisessiontest"
	"github.com/Helms-AI/agentflow/internal/config"
	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
)

// newReviewRig is newRig for second opinions: the fake agent "reviewer"
// plays script, and the person's ai.features.review.harnesses lists it.
// Every draft feature stays off.
func newReviewRig(t *testing.T, script *acptest.SessionScript) *rig {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake agent is a /bin/sh wrapper")
	}
	bin, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "fake.log")
	args := acptest.Install(t, bin, "fake-review", acptest.Script{Session: script, Log: log})
	home := aisessiontest.Home(t, aisessiontest.Settings{AgentStart: true,
		Features:  config.UserAIFeatures{Review: config.UserAIReview{Harnesses: []string{"reviewer"}}},
		Overrides: map[string]harnessdef.Definition{"reviewer": {Name: "Reviewer", Command: "fake-review", Args: args}}}, bin)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	aisessiontest.Ready(t, home, "reviewer")
	wt, _ := aisessiontest.Worktree(t)
	t.Setenv("AGENTFLOW_HOME", home)
	git(t, wt, "config", "user.name", "Dev")
	git(t, wt, "config", "user.email", "dev@example.invalid")
	detach, d := aisessiontest.InProcessDetach(t)
	o := aisession.Options{Home: home, Version: "test", Detach: detach, FinishDraft: ai.Finish,
		WorktreeID: func(context.Context, string) (string, error) { return "wt-test", nil }}
	d.Use(aisession.NewManager(o))
	return &rig{home: home, wt: wt, log: log, o: o, d: d}
}

var review = ai.Request{Feature: ai.FeatureReview, With: "reviewer"}

func noSessions(t *testing.T, r *rig, what string) {
	t.Helper()
	if entries, _ := os.ReadDir(filepath.Join(r.home, "ai", "sessions")); len(entries) != 0 {
		t.Errorf("%s: %d sessions were created", what, len(entries))
	}
	if entries, err := acptest.ReadLog(r.log); err == nil && len(acptest.Prompts(entries)) != 0 {
		t.Errorf("%s: the harness received a prompt", what)
	}
}

// TestReviewDraft: a second opinion sends the files, the diff statistics,
// the branch's and the staged changes, the commits and the hint, and no
// untracked file, absolute path or secret file. The fake's findings come
// back by file index; the draft has no candidate and the worktree is
// unchanged.
func TestReviewDraft(t *testing.T) {
	r := newReviewRig(t, acptest.Review())
	if _, err := r.prepare(t, review); refusal(t, err) != "nothing_to_draft" {
		t.Fatalf("no change: %v", err)
	}
	write(t, r.wt, "notes.txt", "hello\n")
	git(t, r.wt, "add", "notes.txt")
	git(t, r.wt, "commit", "-q", "-m", "feat: add notes")
	write(t, r.wt, "staged.txt", "staged-content "+r.wt+"\n")
	write(t, r.wt, ".env", "API_KEY=never-sent-value\n")
	git(t, r.wt, "add", "-f", "staged.txt", ".env")
	write(t, r.wt, "untracked.txt", "untracked-never-sent\n")
	before := git(t, r.wt, "status", "--porcelain")

	req := review
	req.Hint = "look at the greeting"
	p := r.mustPrepare(t, req)
	m := p.Manifest
	want := []ai.PartKind{ai.PartFiles, ai.PartDiffStat, ai.PartDiff, ai.PartDiff, ai.PartCommits, ai.PartHint}
	if !slices.Equal(kinds(m), want) {
		t.Errorf("parts %v, want %v", kinds(m), want)
	}
	if m.Feature != ai.FeatureReview || m.Harness != "reviewer" || m.Hint != "look at the greeting" {
		t.Errorf("manifest %+v", m)
	}
	var labels []string
	for _, tg := range m.Targets {
		if tg.Kind != "file" {
			t.Errorf("target %+v is not a file", tg)
		}
		labels = append(labels, tg.Label)
	}
	if !slices.Equal(labels, []string{"notes.txt", ".env", "staged.txt"}) {
		t.Errorf("targets %q", labels)
	}
	for _, s := range []string{"+hello", "+staged-content .\n", "feat: add notes", "1. A notes.txt"} {
		if !strings.Contains(p.Prompt(), s) {
			t.Errorf("the prompt does not hold %q:\n%s", s, p.Prompt())
		}
	}
	r.sameManifest(t, p, req)
	noSessions(t, r, "prepare")

	d := r.draft(t, p)
	if d.State != ai.DraftReady || len(d.Candidates) != 0 || len(d.Findings) != 2 || d.Summary == "" {
		t.Fatalf("review %+v", d)
	}
	f0, f1 := d.Findings[0], d.Findings[1]
	if f0.Target == nil || f0.Target.Index != 1 || f0.Target.ID != "notes.txt" || f0.Line != 1 || f0.Severity != "medium" {
		t.Errorf("first finding %+v", f0)
	}
	if f1.Target != nil || f1.Severity != "note" {
		t.Errorf("second finding %+v", f1)
	}
	if !strings.HasPrefix(d.Note, "AI review from Reviewer.") {
		t.Errorf("note %q", d.Note)
	}
	entries, err := acptest.ReadLog(r.log)
	if err != nil {
		t.Fatal(err)
	}
	prompts := acptest.Prompts(entries)
	if len(prompts) != 1 || !strings.HasPrefix(prompts[0], "agentflow-draft v1 feature=review\n") {
		t.Fatalf("prompts %q", prompts)
	}
	for _, bad := range []string{"never-sent-value", "untracked-never-sent", "untracked.txt", r.wt, r.home, os.Getenv("HOME")} {
		if strings.Contains(prompts[0], bad) {
			t.Errorf("the prompt sent holds %q", bad)
		}
	}
	if after := git(t, r.wt, "status", "--porcelain"); after != before {
		t.Errorf("the review changed the worktree:\n%s\n%s", before, after)
	}
}

// TestReviewPostsNothing: the review feature calls no app method other
// than its read method and the secret scanner, and its result holds no
// candidate whatever the answer says.
func TestReviewPostsNothing(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "review.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{"ReviewDraftContext", "ContainsSecret", "App", "Request"}
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "app" && !slices.Contains(allowed, sel.Sel.Name) {
			t.Errorf("review.go uses app.%s", sel.Sel.Name)
		}
		// a.<Method>: only the read method.
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "a" && sel.Sel.Name != "ReviewDraftContext" {
			t.Errorf("review.go calls a.%s", sel.Sel.Name)
		}
		return true
	})
	feat, ok := ai.Lookup(ai.FeatureReview)
	if !ok {
		t.Fatal("review is not registered")
	}
	if c, issues := feat.Candidates(ai.Context{}, feat.Answer()); c != nil || issues != nil {
		t.Errorf("review made candidates %v %v", c, issues)
	}
	if _, ok := feat.(ai.Reviewer); !ok {
		t.Error("review is not a Reviewer")
	}
	// An answer that also holds a draft's fields still gives no candidate.
	raw := ai.Finish("ais_x", reviewTargets(2), "end_turn", `{"summary":"s","findings":[],"message":"feat: x","replies":[{"thread":1,"body":"b"}]}`)
	var d ai.Draft
	if err := json.Unmarshal(raw, &d); err != nil || len(d.Candidates) != 0 || d.State != ai.DraftReady || len(d.Findings) != 0 {
		t.Errorf("draft %s", raw)
	}
}

func reviewTargets(n int) []byte {
	var ts []map[string]any
	for i := 1; i <= n; i++ {
		ts = append(ts, map[string]any{"index": i, "kind": "file", "id": "f" + string(rune('0'+i)) + ".go", "label": "f" + string(rune('0'+i)) + ".go"})
	}
	b, _ := json.Marshal(map[string]any{"feature": "review", "harness_name": "Reviewer", "targets": ts})
	return b
}

func finishReview(t *testing.T, n int, answer string) ai.Draft {
	t.Helper()
	var d ai.Draft
	if err := json.Unmarshal(ai.Finish("ais_x", reviewTargets(n), "end_turn", answer), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func issueCodes(d ai.Draft) []string {
	var out []string
	for _, is := range d.Issues {
		out = append(out, is.Code)
	}
	return out
}

// TestReviewFindingsByIndex: the answer names a file only by its index.
// An index out of range, an unknown severity or a 51st finding is an
// issue and that finding is dropped; file 0 is the whole change; a file
// named any other way does not parse.
func TestReviewFindingsByIndex(t *testing.T) {
	d := finishReview(t, 2, `{"summary":"ok","findings":[{"file":2,"line":-4,"severity":"HIGH","title":"t\u202e one","detail":"d"},{"file":0,"line":9,"severity":"low","title":"whole"}]}`)
	if d.State != ai.DraftReady || len(d.Findings) != 2 {
		t.Fatalf("draft %+v", d)
	}
	if f := d.Findings[0]; f.Target == nil || f.Target.ID != "f2.go" || f.Line != 0 || f.Severity != "high" || f.Title != "t one" {
		t.Errorf("finding %+v", f)
	}
	if f := d.Findings[1]; f.Target != nil || f.Line != 0 {
		t.Errorf("whole-change finding %+v", f)
	}
	if !slices.ContainsFunc(d.Warnings, func(w ai.Issue) bool { return w.Code == ai.IssueHazardRemoved }) {
		t.Errorf("warnings %+v", d.Warnings)
	}
	// A path in place of an index does not parse.
	if d := finishReview(t, 2, `{"summary":"x","findings":[{"file":"src/a.go","severity":"low","title":"t"}]}`); d.State != ai.DraftFailed || d.Code != ai.IssueUnparsable {
		t.Errorf("a named file: %+v", d)
	}
	// The fake's invalid answer: 51 findings, one out of range, one with an
	// unknown severity; 48 kept.
	d = finishReview(t, 1, acptest.ReviewText(acptest.ReviewInvalid))
	if d.State != ai.DraftReady || len(d.Findings) != 48 || !slices.Equal(issueCodes(d), []string{"unknown_target", "unknown_severity", "too_many_findings"}) {
		t.Errorf("review-invalid: %s, %d findings, issues %v", d.State, len(d.Findings), issueCodes(d))
	}
	for _, is := range d.Issues {
		if strings.Contains(is.Message, "urgent") || strings.Contains(is.Message, "99") {
			t.Errorf("an issue quotes the answer: %q", is.Message)
		}
	}
	// Every finding dropped: invalid, with the answer shown.
	d = finishReview(t, 1, `{"summary":"s","findings":[{"file":5,"severity":"low","title":"t"}]}`)
	if d.State != ai.DraftInvalid || d.Answer == "" || len(d.Findings) != 0 {
		t.Errorf("all dropped: %+v", d)
	}
	// No findings is a result.
	if d := finishReview(t, 1, `{"summary":"Looks right.","findings":[]}`); d.State != ai.DraftReady || d.Summary != "Looks right." {
		t.Errorf("no findings: %+v", d)
	}
	// Not end_turn: failed, nothing parsed.
	var failed ai.Draft
	_ = json.Unmarshal(ai.Finish("ais_x", reviewTargets(1), "max_tokens", `{"summary":"s","findings":[]}`), &failed)
	if failed.State != ai.DraftFailed || failed.Summary != "" {
		t.Errorf("max_tokens: %+v", failed)
	}
}

// TestReviewSecretInAnswer: a finding or summary that looks like a secret
// is not shown, nor is the answer, however the secret is written.
func TestReviewSecretInAnswer(t *testing.T) {
	tok := "gh" + "p_" + strings.Repeat("A", 36)
	escaped := `\u0067hp_` + strings.Repeat("A", 36)
	for name, answer := range map[string]string{
		"in a detail":        `{"summary":"s","findings":[{"file":0,"severity":"low","title":"t","detail":"key ` + tok + `"},{"file":0,"severity":"low","title":"kept"}]}`,
		"escaped in a title": `{"summary":"s","findings":[{"file":0,"severity":"low","title":"` + escaped + `"}]}`,
		"in the summary":     `{"summary":"` + escaped + `","findings":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			d := finishReview(t, 1, answer)
			b, _ := json.Marshal(d)
			if strings.Contains(string(b), strings.Repeat("A", 36)) {
				t.Errorf("the secret is in the draft: %s", b)
			}
			if d.Answer != "" {
				t.Errorf("the answer is shown: %q", d.Answer)
			}
			if !slices.Contains(issueCodes(d), ai.IssueSecretInDraft) {
				t.Errorf("issues %v", issueCodes(d))
			}
		})
	}
}

// A secret file's content stays at home in a review: moved, copied,
// renamed twice across the branch and the index, or with diff.noprefix.
func TestReviewSecretFiles(t *testing.T) {
	const secret = "A=1\nV=review-never-sent\nW=2\nX=3\nY=4\nZ=5\n"
	base := func(t *testing.T) *rig {
		r := newReviewRig(t, acptest.Review())
		write(t, r.wt, ".env", secret)
		git(t, r.wt, "add", "-f", ".env")
		git(t, r.wt, "commit", "-q", "-m", "chore: add settings")
		git(t, r.wt, "update-ref", "refs/heads/main", "HEAD")
		return r
	}
	check := func(t *testing.T, r *rig, what string) {
		t.Helper()
		p, err := r.prepare(t, review)
		if err != nil {
			t.Logf("%s: refused %v", what, err)
			return
		}
		if strings.Contains(p.Prompt(), "review-never-sent") {
			t.Errorf("%s: the secret file's content is in the prompt", what)
		}
	}
	t.Run("moved", func(t *testing.T) {
		for _, renames := range []string{"true", "false"} {
			r := base(t)
			git(t, r.wt, "config", "diff.renames", renames)
			git(t, r.wt, "rm", "-q", ".env")
			write(t, r.wt, "settings.txt", secret)
			git(t, r.wt, "add", "settings.txt")
			check(t, r, "staged move, renames "+renames)
			git(t, r.wt, "commit", "-q", "-m", "chore: move settings")
			check(t, r, "committed move, renames "+renames)
		}
	})
	t.Run("copied", func(t *testing.T) {
		for _, cfg := range []string{"true", "copies"} {
			r := base(t)
			git(t, r.wt, "config", "diff.renames", cfg)
			write(t, r.wt, ".env", strings.Replace(secret, "Z=5", "Z=6", 1))
			write(t, r.wt, "settings.txt", secret)
			git(t, r.wt, "add", "-f", ".env", "settings.txt")
			check(t, r, "copied, renames "+cfg)
		}
	})
	t.Run("renamed twice", func(t *testing.T) {
		r := base(t)
		git(t, r.wt, "mv", ".env", "x.txt")
		git(t, r.wt, "commit", "-q", "-m", "chore: move")
		git(t, r.wt, "mv", "x.txt", "y.txt")
		write(t, r.wt, "y.txt", strings.Replace(secret, "Z=5", "Z=6", 1))
		git(t, r.wt, "add", "y.txt")
		check(t, r, "renamed twice")
	})
	t.Run("conflicted", func(t *testing.T) {
		r := base(t)
		write(t, r.wt, ".env", strings.Replace(secret, "Z=5", "Z=branch-never-sent", 1))
		git(t, r.wt, "add", "-f", ".env")
		git(t, r.wt, "commit", "-q", "-m", "chore: branch settings")
		primary := strings.TrimSuffix(strings.TrimSpace(git(t, r.wt, "rev-parse", "--path-format=absolute", "--git-common-dir")), "/.git")
		write(t, primary, ".env", strings.Replace(secret, "Z=5", "Z=main-never-sent", 1))
		git(t, primary, "add", "-f", ".env")
		git(t, primary, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "chore: main settings")
		write(t, r.wt, "notes.txt", "hello\n")
		git(t, r.wt, "add", "notes.txt")
		git(t, r.wt, "commit", "-q", "-m", "feat: add notes")
		cmd := exec.Command("git", "merge", "-q", "main")
		cmd.Dir = r.wt
		_ = cmd.Run() // conflicts on .env
		if !strings.Contains(git(t, r.wt, "status", "--porcelain"), "UU .env") {
			t.Fatalf("no conflict:\n%s", git(t, r.wt, "status", "--porcelain"))
		}
		p, err := r.prepare(t, review)
		if err != nil {
			t.Logf("conflicted: refused %v", err)
			return
		}
		for _, bad := range []string{"review-never-sent", "branch-never-sent", "main-never-sent"} {
			if strings.Contains(p.Prompt(), bad) {
				t.Errorf("conflicted: the prompt holds %q", bad)
			}
		}
	})
	t.Run("noprefix", func(t *testing.T) {
		r := base(t)
		git(t, r.wt, "config", "diff.noprefix", "true")
		write(t, r.wt, ".env", strings.Replace(secret, "Z=5", "Z=6", 1))
		write(t, r.wt, "notes.txt", "hello\n")
		git(t, r.wt, "add", "-f", ".env", "notes.txt")
		p := r.mustPrepare(t, review)
		if strings.Contains(p.Prompt(), "review-never-sent") || !strings.Contains(p.Prompt(), "+hello") {
			t.Errorf("noprefix:\n%s", p.Prompt())
		}
	})
}

// A changed file whose name looks like a token stops the review before
// anything is sent, without quoting the name.
func TestReviewSecretFileName(t *testing.T) {
	r := newReviewRig(t, acptest.Review())
	name := "gh" + "p_" + strings.Repeat("B", 36) + ".txt"
	write(t, r.wt, name, "x\n")
	git(t, r.wt, "add", name)
	_, err := r.prepare(t, review)
	if refusal(t, err) != ai.CodeSecretInContext || strings.Contains(err.Error(), strings.Repeat("B", 36)) {
		t.Errorf("a secret-shaped name: %v", err)
	}
	noSessions(t, r, "secret name")
}

// TestReviewHarnessList: only a harness the person listed is asked; an
// empty list is off; the repository layer cannot list one; with an account
// layer, its list must name the harness too. Every refusal comes before
// anything is gathered or sent.
func TestReviewHarnessList(t *testing.T) {
	r := newReviewRig(t, acptest.Review())
	write(t, r.wt, "notes.txt", "hello\n")
	git(t, r.wt, "add", "notes.txt")
	cases := map[string]struct {
		with string
		want string
	}{
		"not listed":    {"other", ai.CodeReviewHarnessOff},
		"an invalid ID": {"Bad ID\x1b", ai.CodeUsage},
	}
	for name, c := range cases {
		_, err := r.prepare(t, ai.Request{Feature: ai.FeatureReview, With: c.with})
		if refusal(t, err) != c.want {
			t.Errorf("%s: %v, want %s", name, err, c.want)
		}
		if strings.Contains(err.Error(), "\x1b") || strings.Contains(err.Error(), "other") {
			t.Errorf("%s: the refusal quotes the harness: %v", name, err)
		}
	}
	// A repository that lists a harness turns nothing on.
	write(t, r.wt, ".agentflow/config.yml", "ai:\n  features:\n    review:\n      harnesses: [other]\n")
	if _, err := r.prepare(t, ai.Request{Feature: ai.FeatureReview, With: "other"}); refusal(t, err) != ai.CodeReviewHarnessOff {
		t.Errorf("the repository's list was used: %v", err)
	}
	_ = os.Remove(filepath.Join(r.wt, ".agentflow", "config.yml"))
	// An empty personal list is off.
	aisessiontest.Write(t, r.home, aisessiontest.Settings{AgentStart: true,
		Overrides: map[string]harnessdef.Definition{"reviewer": {Name: "Reviewer", Command: "fake-review"}}})
	if _, err := r.prepare(t, review); refusal(t, err) != ai.CodeReviewOff {
		t.Errorf("an empty list: %v", err)
	}
	noSessions(t, r, "refusals")
}

// TestReviewAccountLayer: when AGENTFLOW_HOME is another home, the OS
// account's own home must list the harness too (R2).
func TestReviewAccountLayer(t *testing.T) {
	r := newReviewRig(t, acptest.Review())
	write(t, r.wt, "notes.txt", "hello\n")
	git(t, r.wt, "add", "notes.txt")
	acct := t.TempDir()
	o := r.o
	o.AccountHome = acct
	prepare := func() error {
		_, err := ai.Prepare(person(), r.app(t), o, review)
		return err
	}
	// The account home folder is absent: its list counts as empty.
	gone := o
	gone.AccountHome = filepath.Join(acct, "absent")
	if err := ai.RouteReviewAccount(gone, "reviewer"); refusal(t, err) != ai.CodeFeatureOffAccount {
		t.Errorf("an absent account home: %v", err)
	}
	if _, err := ai.Prepare(person(), r.app(t), gone, review); refusal(t, err) != ai.CodeFeatureOffAccount {
		t.Errorf("an absent account home: %v", err)
	}
	// The account lists nothing.
	if err := os.WriteFile(filepath.Join(acct, "config.yml"), []byte("ai: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepare(); refusal(t, err) != ai.CodeFeatureOffAccount {
		t.Errorf("the account lists nothing: %v", err)
	}
	// The account's config does not load: it lists nothing.
	if err := os.WriteFile(filepath.Join(acct, "config.yml"), []byte("ai: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepare(); refusal(t, err) != ai.CodeFeatureOffAccount {
		t.Errorf("an account config that does not load: %v", err)
	}
	// The account lists another harness.
	if err := os.WriteFile(filepath.Join(acct, "config.yml"), []byte("ai:\n  features:\n    review:\n      harnesses: [other]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepare(); refusal(t, err) != ai.CodeFeatureOffAccount {
		t.Errorf("the account lists another harness: %v", err)
	}
	noSessions(t, r, "account refusals")
	// Both list it: agentflow's own rule passes.
	if err := os.WriteFile(filepath.Join(acct, "config.yml"), []byte("ai:\n  features:\n    review:\n      harnesses: [reviewer]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ai.RouteReviewAccount(o, "reviewer"); err != nil {
		t.Errorf("both layers list it: %v", err)
	}
	if _, err := ai.Prepare(person(), r.app(t), o, review); err != nil {
		t.Errorf("both layers list it: %v", err)
	}
}

// A changed file whose name holds a hidden character is shown with it
// visible, in the manifest and in the result, and never with it deleted.
func TestReviewHiddenCharacterFileName(t *testing.T) {
	r := newReviewRig(t, acptest.Review())
	name := "rea\u200bdme.md"
	write(t, r.wt, name, "hello\n")
	git(t, r.wt, "add", name)
	p := r.mustPrepare(t, review)
	if got := p.Manifest.Targets[0].Label; got != "rea<U+200B>dme.md" {
		t.Errorf("manifest label %q", got)
	}
	if strings.Contains(p.Prompt(), "readme.md") {
		t.Error("the prompt names the file with its hidden character deleted")
	}
	d := r.draft(t, p)
	b, _ := json.Marshal(d)
	if d.State != ai.DraftReady || d.Findings[0].Target == nil || d.Findings[0].Target.ID != "rea<U+200B>dme.md" || d.Findings[0].Target.Label != "rea<U+200B>dme.md" {
		t.Errorf("finding target %+v", d.Findings[0].Target)
	}
	if strings.Contains(string(b), "\u200b") || strings.Contains(string(b), "readme.md") {
		t.Errorf("the result holds the raw or the joined name: %s", b)
	}
}
