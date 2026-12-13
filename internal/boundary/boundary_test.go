package boundary

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var (
	home  = Repo{CommonDir: "/h/agent-commander/.git", Dir: "/h/agent-commander", Slug: "helms-ai/agent-commander"}
	other = Repo{CommonDir: "/h/agentflow/.git", Dir: "/h/agentflow", Slug: "helms-ai/agentflow"}
)

// fakeResolver knows the two checkouts above and a worktree of each.
func fakeResolver(dir string) (Repo, bool) {
	for prefix, r := range map[string]Repo{
		"/h/agent-commander": home, "/w/agent-commander": home,
		"/h/agentflow": other, "/w/agentflow": other,
	} {
		if dir == prefix || strings.HasPrefix(dir, prefix+"/") {
			return r, true
		}
	}
	return Repo{}, false
}

func checker() *Checker {
	return &Checker{
		Home: home, Cwd: "/h/agent-commander", Resolve: fakeResolver, UserHome: "/h",
		Getenv: func(k string) string {
			if k == "OTHER" {
				return "/h/agentflow"
			}
			return ""
		},
	}
}

func TestRefusesOtherRepository(t *testing.T) {
	for _, cmd := range []string{
		// the incident
		"gh pr merge 5 -R helms-ai/agentflow",
		"gh pr merge 5 --squash --repo helms-ai/agentflow",
		"gh pr merge 5 --repo=helms-ai/agentflow",
		"gh -Rhelms-ai/agentflow pr close 3",
		"gh pr merge https://github.com/Helms-AI/agentflow/pull/5 --squash",
		"GH_REPO=helms-ai/agentflow gh pr merge 5",
		"export GH_REPO=helms-ai/agentflow; gh issue create --title x --body y",
		"gh -R github.com/Helms-AI/AgentFlow release create v1",
		"gh -R agentflow pr create --title x",
		"gh api -X POST repos/helms-ai/agentflow/issues -f title=x",
		"gh api repos/helms-ai/agentflow/pulls/5/merge -X PUT",
		"gh api --method=DELETE /repos/helms-ai/agentflow/git/refs/heads/x",
		"gh api repos/helms-ai/agentflow/issues/1/comments -f body=hi",
		"gh repo create ryanhelms/new-thing --private",
		"gh repo delete helms-ai/agentflow --yes",
		// process substitution runs the command inside
		"cat <(gh pr close 3 -R helms-ai/agentflow)",
		"tee >(gh pr close 3 -R helms-ai/agentflow) </dev/null",
		// gh takes the repository from the URL, not from -R or GH_REPO
		"gh pr merge https://github.com/Helms-AI/agentflow/pull/5 -R Helms-AI/agent-commander",
		"GH_REPO=Helms-AI/agent-commander gh pr close https://github.com/Helms-AI/agentflow/pull/5",
		// zsh runs =gh as the gh on PATH
		"=gh pr close 3 -R helms-ai/agentflow",
		// boolean short flags before the URL
		"gh pr merge -s https://github.com/Helms-AI/agentflow/pull/5",
		"gh pr merge -m https://github.com/Helms-AI/agentflow/pull/5",
		"gh pr merge -r https://github.com/Helms-AI/agentflow/pull/5",
		"gh pr review -a https://github.com/Helms-AI/agentflow/pull/5",
		"gh pr review -c -b ok https://github.com/Helms-AI/agentflow/pull/5",
		// git into another checkout or worktree
		"git -C /h/agentflow commit -m 'feat: x'",
		"git -C ../agentflow push origin feature",
		"git -C ~/agentflow merge main",
		"git --git-dir=/h/agentflow/.git branch -D old",
		"git --work-tree /w/agentflow/issue-1 reset --hard",
		"GIT_DIR=/h/agentflow/.git git tag v9",
		"cd /h/agentflow && git push",
		"cd ../agentflow; git commit -am 'fix: y'",
		"(cd /w/agentflow/issue-2 && git rebase main)",
		"pushd /h/agentflow && git checkout -b x",
		"cd $OTHER && git fetch",
		"cd /h/agentflow && gh pr merge 5",
		"cd /h/agentflow\ngit switch main",
		"bash -c 'cd /h/agentflow && git push'",
		"sh -c \"git -C /h/agentflow stash\"",
		"echo $(git -C /h/agentflow commit -m x)",
		"env GH_REPO=helms-ai/agentflow gh pr close 5",
		"timeout 30 git -C /h/agentflow pull",
		"/usr/bin/git -C /h/agentflow worktree add /w/agentflow/x",
		"git -C /h/agentflow config user.name bot",
		"git -C /h/agentflow branch new-branch",
		"git -C /h/agentflow tag -d v1",
		"git -C /h/agentflow remote add up https://x",
		// pushing the home checkout to another GitHub repository
		"git push https://github.com/helms-ai/agentflow.git HEAD:feature",
		"git push git@github.com:helms-ai/agentflow.git feature",
	} {
		r := checker().Check(cmd)
		if r == nil {
			t.Errorf("allowed: %s", cmd)
			continue
		}
		msg := r.Message()
		for _, want := range []string{"agentflow delegate --repo", "agentflow_delegate", "helms-ai/agent-commander"} {
			if !strings.Contains(msg, want) {
				t.Errorf("%s: message lacks %q: %s", cmd, want, msg)
			}
		}
	}
}

func TestAllowsHomeAndReads(t *testing.T) {
	for _, cmd := range []string{
		// the home repository and its worktrees
		"gh pr merge 5",
		"gh pr merge 5 -R helms-ai/agent-commander",
		"gh pr merge -s https://github.com/helms-ai/agent-commander/pull/5",
		"gh pr merge -s 5 -R helms-ai/agent-commander",
		"gh pr review -r -b 'needs work' https://github.com/helms-ai/agent-commander/pull/5",
		"gh issue list -s open -R helms-ai/agentflow",
		"gh pr create -a someone -m v1 --title x --body y",
		"gh pr merge https://github.com/helms-ai/agent-commander/pull/5",
		"gh pr merge https://github.com/helms-ai/agent-commander/pull/5 -R helms-ai/agent-commander",
		"gh -R Helms-AI/Agent-Commander issue create --title x",
		"gh -R agent-commander pr close 2",
		"git commit -m 'feat: x'",
		"git push origin feature",
		"git push https://github.com/helms-ai/agent-commander.git feature",
		"cd /w/agent-commander/issue-3 && git commit -m 'fix: z'",
		"git -C /w/agent-commander/issue-3 push",
		"gh api -X POST repos/helms-ai/agent-commander/issues -f title=x",
		"gh api -X POST repos/{owner}/{repo}/issues -f title=x",
		// reads of another repository
		"gh pr view 5 -R helms-ai/agentflow",
		"gh pr checks 5 --repo helms-ai/agentflow --watch",
		"gh pr list -R helms-ai/agentflow --state open",
		"gh pr diff https://github.com/Helms-AI/agentflow/pull/5",
		"gh run view 123 -R helms-ai/agentflow --log",
		"gh release list -R helms-ai/agentflow",
		"gh repo clone helms-ai/agentflow /tmp/x",
		"gh repo view helms-ai/agentflow",
		"gh api repos/helms-ai/agentflow/pulls/5",
		"gh api repos/helms-ai/agentflow/pulls -X GET -f state=open",
		"gh search prs --repo helms-ai/agentflow",
		"gh api graphql -f query='mutation { x }'",
		"gh auth status",
		"git -C /h/agentflow status",
		"git -C /h/agentflow log --oneline -5",
		"git -C /h/agentflow diff main...HEAD",
		"git -C /h/agentflow branch -a",
		"git -C /h/agentflow branch --list 'issue-*'",
		"git -C /h/agentflow tag --list",
		"git -C /h/agentflow remote -v",
		"git -C /h/agentflow config --get remote.origin.url",
		"git -C /h/agentflow worktree list",
		"git -C /h/agentflow stash list",
		"cd /h/agentflow && git log && cd /h/agent-commander && git commit -m 'feat: x'",
		"(cd /h/agentflow && git status) && git push",
		// not a repository, or a new one
		"git -C /tmp/scratch commit -m x",
		"git clone https://github.com/helms-ai/agentflow /tmp/af",
		"cd /tmp && git init demo",
		// text that only mentions commands
		"echo 'gh pr merge 5 -R helms-ai/agentflow'",
		"git commit -m \"fix: refuse gh pr merge -R helms-ai/agentflow\"",
		"git commit -F - <<'EOF'\nfix: x\n\ncd /h/agentflow && git push\nEOF",
		"git commit -m \"$(cat <<'EOF'\nfix: x\n\ngit -C /h/agentflow push\nEOF\n)\"",
		"ls -la 2>&1 | grep x > out.txt",
	} {
		if r := checker().Check(cmd); r != nil {
			t.Errorf("refused: %s: %s", cmd, r.Message())
		}
	}
}

func TestNoHomeRestrictsNothing(t *testing.T) {
	c := &Checker{Cwd: "/tmp", Resolve: fakeResolver}
	if r := c.Check("gh pr merge 5 -R helms-ai/agentflow"); r != nil {
		t.Fatalf("refused without a home: %v", r)
	}
}

func TestHomeWithoutGitHubRemote(t *testing.T) {
	c := checker()
	c.Home = Repo{CommonDir: "/h/agent-commander/.git", Dir: "/h/agent-commander"}
	if r := c.Check("gh pr merge 5 -R helms-ai/agentflow"); r == nil {
		t.Error("allowed another repository's merge")
	}
	if r := c.Check("gh pr merge 5 -R someone/agent-commander"); r != nil {
		t.Errorf("refused the home name: %v", r)
	}
}

func TestResolveDirWorktrees(t *testing.T) {
	dir := t.TempDir()
	main, wt, sibling := filepath.Join(dir, "main"), filepath.Join(dir, "wt"), filepath.Join(dir, "sibling")
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", main)
	run("-C", main, "remote", "add", "origin", "git@github.com:Helms-AI/Agent-Commander.git")
	run("-C", main, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init")
	run("-C", main, "worktree", "add", "-q", "-b", "x", wt)
	run("init", "-q", sibling)
	ctx := context.Background()
	a, err := ResolveDir(ctx, main)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ResolveDir(ctx, wt)
	if err != nil {
		t.Fatal(err)
	}
	if !Same(a, b) || a.Slug != "helms-ai/agent-commander" || a.Name() != "agent-commander" {
		t.Errorf("worktree is not the same repository: %+v %+v", a, b)
	}
	s, err := ResolveDir(ctx, sibling)
	if err != nil || Same(a, s) {
		t.Errorf("sibling: %+v %v", s, err)
	}
	if _, err := ResolveDir(ctx, filepath.Join(dir, "missing")); err == nil {
		t.Error("resolved a missing folder")
	}
	c := &Checker{Home: a, Cwd: wt, Resolve: GitResolver(ctx)}
	if r := c.Check("git -C " + sibling + " commit -m x"); r == nil {
		t.Error("allowed a commit in a sibling repository")
	}
	if r := c.Check("cd " + main + " && git commit -m x"); r != nil {
		t.Errorf("refused the primary checkout from a worktree: %v", r)
	}
}

// P5.1: wrappers whose options take a value, followed by a push to another
// repository.
func TestRefusesThroughWrapperOptionValues(t *testing.T) {
	const push = "git -C /h/agentflow push"
	for _, prefix := range []string{
		"nice -n 5", "nice -n5", "nice --adjustment 5", "nice --adjustment=5", "nice -5",
		"sudo -u x", "sudo -ux", "sudo --user x", "sudo --user=x", "sudo -E -u x -g staff", "sudo -u x VAR=1",
		"xargs -I {}", "xargs -I{}", "xargs -n 1 -P 4", "xargs -0 -L 1", "xargs -i", "xargs -i{}", "xargs --max-args 1",
		"timeout -s KILL 5", "timeout --signal=KILL -k 1 5", "timeout --kill-after 2 5",
		"env -u HOME", "env -i -u HOME A=1", "env -", "env --unset=HOME",
		"command -p", "command", "builtin", "exec -a name", "time -f %e", "time -p", "nohup",
		"doas -u root", "setsid -f", "stdbuf -o L", "stdbuf --output=L", "caffeinate -t 5", "unbuffer",
		"sudo -u x nice -n 5 timeout -s KILL 5", "env A=1 sudo -u x",
		"sudo --", "nice -n 5 --",
	} {
		cmd := prefix + " " + push
		if r := checker().Check(cmd); r == nil {
			t.Errorf("allowed: %s", cmd)
		}
	}
	if r := checker().Check("env -S '" + push + "'"); r == nil {
		t.Errorf("allowed: env -S")
	}
}

// Folder changes through a prefix, a shell's option cluster or a shell
// keyword reach another repository too.
func TestRefusesOtherFolderForms(t *testing.T) {
	for _, cmd := range []string{
		"env -C /h/agentflow git push",
		"env --chdir=/h/agentflow git push",
		"env -C ../agentflow git commit -m x",
		"sudo -D /h/agentflow git push",
		"sudo --chdir /h/agentflow git push",
		"env -S 'git -C /h/agentflow push'",
		"env -S'git -C /h/agentflow push'",
		"env --split-string='git -C /h/agentflow push'",
		"bash -lc 'cd /h/agentflow && git push'",
		"zsh -ec 'git -C /h/agentflow push'",
		"ksh -c 'git -C /h/agentflow push'",
		"if true; then git -C /h/agentflow push; fi",
		"while true; do git -C /h/agentflow push; done",
		"! git -C /h/agentflow push",
		"{ cd /h/agentflow; git push; }",
	} {
		if r := checker().Check(cmd); r == nil {
			t.Errorf("allowed: %s", cmd)
		}
	}
}

// P5.12: an agentflow command run in another repository's folder acts on that
// repository.
func TestRefusesAgentflowInOtherRepository(t *testing.T) {
	for _, cmd := range []string{
		"cd /h/agentflow && agentflow ai cancel aiw_1 --yes",
		"cd /h/agentflow; agentflow ai respond aiw_1 --reject",
		"(cd /h/agentflow && agentflow ai cancel aiw_1)",
		"pushd /h/agentflow && agentflow ai respond aiw_1 --allow",
		"cd /w/agentflow/issue-2 && agentflow ai send aiw_1 'go on'",
		"cd $OTHER && agentflow ai resume aiw_1 'go on'",
		"cd /h/agentflow && agentflow ai run --harness x 'do it'",
		"cd /h/agentflow && ~/.cache/agentflow/current/agentflow ai cancel aiw_1",
		"cd /h/agentflow && \"$CLAUDE_PLUGIN_ROOT/scripts/launch\" ai cancel aiw_1",
		"cd /h/agentflow && go run ./cmd/agentflow ai cancel aiw_1",
		"cd /h/agentflow && agentflow --native-client codex ai cancel aiw_1",
		"env -C /h/agentflow agentflow ai cancel aiw_1",
		"bash -c 'cd /h/agentflow && agentflow ai cancel aiw_1'",
	} {
		if r := checker().Check(cmd); r == nil {
			t.Errorf("allowed: %s", cmd)
		}
	}
}

func TestAllowsWrappersAndAgentflowReads(t *testing.T) {
	for _, cmd := range []string{
		"nice -n 5 git push",
		"sudo -u x git -C /h/agentflow status",
		"xargs -I {} git -C /h/agentflow log {}",
		"timeout -s KILL 5 git commit -m x",
		"env -C /w/agent-commander/issue-3 git push",
		"env -S 'git status'",
		"agentflow ai cancel aiw_1 --yes",
		"cd /w/agent-commander/issue-3 && agentflow ai respond aiw_1 --reject",
		"cd /h/agentflow && agentflow ai status",
		"cd /h/agentflow && agentflow context --json",
		"cd /h/agentflow && agentflow docs search x",
		"cd /h/agentflow && agentflow policy explain git.push",
		"cd /h/agentflow && agentflow version",
		"cd /h/agentflow && agentflow ai harnesses",
		"cd /h/agentflow && agentflow ai history",
		"cd /h/agentflow && agentflow ai --help",
		"cd /h/agentflow && agentflow work",
		"cd /tmp && agentflow ai cancel aiw_1",
		"cd /h/agentflow && agentflow ai status && cd /h/agent-commander && agentflow ai cancel aiw_1",
		"agentflow delegate --repo agentflow 'fix it'",
		"if git status; then git push; fi",
	} {
		if r := checker().Check(cmd); r != nil {
			t.Errorf("refused: %s: %s", cmd, r.Message())
		}
	}
}

// What the reading before phase 11 refused stays refused: a prefix option
// that now takes a value must not swallow the program.
func TestWrapperOptionsRefuseWhatTheyRefusedBefore(t *testing.T) {
	const push = " git -C /h/agentflow push"
	for _, w := range []string{"env", "command", "builtin", "exec", "time", "nohup", "nice", "sudo", "xargs"} {
		for c := 'A'; c <= 'z'; c++ {
			// env -u, -C and -S took a value before too.
			if (c > 'Z' && c < 'a') || (w == "env" && strings.ContainsRune("uCS", c)) {
				continue
			}
			cmd := w + " -" + string(c) + push
			if r := checker().Check(cmd); r == nil {
				t.Errorf("allowed: %s", cmd)
			}
		}
		for _, long := range []string{"--user", "--chdir", "--split-string", "--signal", "--output", "--arg-file"} {
			cmd := w + " " + long + push
			if r := checker().Check(cmd); r == nil {
				t.Errorf("allowed: %s", cmd)
			}
		}
	}
	for _, cmd := range []string{"timeout -s 5" + push, "timeout -k 5" + push} {
		if r := checker().Check(cmd); r == nil {
			t.Errorf("allowed: %s", cmd)
		}
	}
}
