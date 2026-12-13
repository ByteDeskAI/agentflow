# Repository boundary: one session, one repository

An agent session works only in the repository it runs in. It never closes, creates,
merges, pushes or otherwise changes another repository. To get work done in another
repository, it hands the task to a session there with `agentflow delegate`.

This came from a real incident. A coordinator in agent-commander ran
`gh pr merge 5 -R Helms-AI/agentflow`. `policy.coordinator_merge` looked up PR 5 in the
current folder's repository (agent-commander, base `develop`), so it allowed the merge,
and agentflow PRs 5 and 6 were merged into agentflow `main`.

## What the rule allows and refuses

The session's repository is its **home**. agentflow identifies it by the Git common
directory, so every linked worktree of the home repository counts as home too. The
GitHub `owner/name` of `origin` identifies it for `gh`.

| Command | Home repository | Another repository |
| --- | --- | --- |
| `git` reads: `status`, `log`, `show`, `diff`, `blame`, `grep`, `rev-parse`, `ls-files`, `branch`/`tag` listing, `remote -v`, `config --get`, `worktree list`, ... | allowed | allowed |
| Any other `git` subcommand: `commit`, `push`, `merge`, `rebase`, `reset`, `checkout`, `switch`, `fetch`, `pull`, `branch -D`, `tag v1`, `worktree add`, ... | allowed (the never-list still applies) | **refused** |
| `git push` to a URL of a different GitHub repository | **refused** | **refused** |
| `gh` reads: `view`, `list`, `diff`, `checks`, `status`, `search`, `browse`, `clone`, `download`, `watch` | allowed | allowed |
| Any other `gh` command: `pr merge`, `pr create`, `pr close`, `issue create`, `release create`, `run rerun`, `workflow run`, ... | allowed (the never-list still applies) | **refused** |
| `gh api` with GET (no `-X`, no `-f`/`-F`/`--input`) | allowed | allowed |
| `gh api repos/OWNER/NAME/...` with another method or fields | allowed | **refused** |
| `agentflow ai` reads: `ai status`, `ai history`, `ai usage`, `ai harnesses`, `ai doctor` | allowed | allowed |
| Any other `agentflow ai` command run in another repository's folder: `ai cancel`, `ai respond`, `ai send`, `ai resume`, `ai run`, ... (`ai compare status` is a read) | allowed (the never-list still applies) | **refused** |

agentflow finds the target repository of a command from:

- `git -C DIR`, `git --git-dir DIR`, `git --work-tree DIR`, and the `GIT_DIR` and
  `GIT_WORK_TREE` variables;
- `cd DIR` and `pushd DIR` earlier in the same command line, including `(cd DIR && ...)`,
  and `env -C DIR` or `sudo -D DIR` before the command;
- `gh -R`/`--repo`, the `GH_REPO` variable, and `github.com/OWNER/NAME/...` URLs in the
  arguments (`gh pr merge https://github.com/OWNER/NAME/pull/5`). gh acts on the
  repository of a URL even when `-R` or `GH_REPO` names another, so a GitHub URL given
  as an argument (not as a flag's value, such as `--body`) must name the home repository
  too. `gh api` paths are checked only in the `repos/OWNER/NAME/...` form;
- `gh api repos/OWNER/NAME/...`; `{owner}/{repo}` placeholders mean the current folder's
  repository;
- `bash -c`, `sh -c`, `zsh -c` and `ksh -c` scripts (also in a cluster such as `bash -lc`),
  `env -S` command lines, and the commands inside `$(...)`, backquotes, `<(...)` and
  `>(...)`, which are checked the same way;
- `bash -c` also after other options or `--` (`bash -c -e 'cmd'`), fish's `--command` and
  `-C`; a shell given a script file (`bash run.sh -c x`) runs the script, which is not read;
- prefixes and their options, values included, and GNU long options by any unique
  prefix (`env --c=DIR`): `env`, `sudo`, `doas`, `nice -n 5`,
  `timeout -s KILL 5`, `xargs -I {}`, `exec -a NAME`, `time`, `command`, `nohup`,
  `setsid`, `stdbuf`, `caffeinate`, `unbuffer`, and shell keywords such as `if`, `then`
  and `do`.

Reads stay allowed because a coordinator needs to see the state of other repositories
(a PR's checks, a branch's log) to decide what to delegate. Reads change nothing there.
`git fetch` counts as a write: it updates the other checkout's refs. Use
`gh -R OWNER/NAME pr view` or `gh api` to read remote state instead, or set
[`boundary.fetch_is_read`](#deliberate-exceptions-boundaryallow).

A session that does not run in a Git repository has no home and is not restricted.

## Where it is enforced

1. **The pre-bash hook** (Claude Code plugin, `agentflow hook pre-bash`). It checks
   every Bash command before it runs, in every repository, including agentflow's own
   convention-only mode. The home is `CLAUDE_PROJECT_DIR`, then `AGENTFLOW_SESSION_REPO`,
   then the hook's folder.
2. **The git hooks.** The session-start hook writes
   `AGENTFLOW_SESSION_REPO=<home common Git directory>` to `CLAUDE_ENV_FILE`, so every
   command the session runs carries it. `agentflow delegate` sets it for the sessions
   it starts. The pre-commit hook refuses a commit, and the pre-push hook refuses a
   push, when the repository they run in has a different common Git directory. This
   catches what a command parser cannot see, such as a script that changes folder.
   A person who inherited the variable in a shell can clear it with
   `unset AGENTFLOW_SESSION_REPO`.
3. **`agentflow sweep --all-repos`** finishes merged worktrees of the home repository
   only. It reports the other repositories' merged worktrees as `other_repo`, with the
   command to run there.

The pre-push hook also refuses a push to a URL that is not one of the repository's
configured remotes.

`policy.coordinator_merge` now looks up the PR's base in the PR's own repository: it
passes the command's `-R`/`--repo`, `GH_REPO` or PR URL on to `gh pr view`. With the
boundary in place, a merge in another repository is refused before that lookup runs,
unless a `boundary.allow` entry lets it through; then the other repository's own
committed policy decides (below).

The hook reads a command line in time linear in its length. A line past any of these
limits is refused, whatever it does, and so is the never-list check of it, with or
without a session home:

- longer than 256 KiB;
- shells (`bash -c`, `eval`) nested more than 4 deep, or command substitutions more
  than 8 deep;
- more than 4 `env -S` command lines, or more than 8 folder changes (`env -C`,
  `sudo -D`), in one command;
- more than 1024 folder changes (`cd`, `pushd`, `env -C`, `git -C`) in the line, or a
  folder longer than 4096 bytes;
- more than 64 different folders to look up with git.

Limits. A parser cannot see everything: a script file, a Makefile target or an alias
can still reach another folder. The git hooks cover commits and pushes in those cases.
`gh api graphql` mutations name objects by node ID, so the hook cannot tell which
repository they change; they are allowed. Codex has no pre-bash hook, so a Codex
session relies on the git hooks (when `AGENTFLOW_SESSION_REPO` is set) and on the
AGENTS.md rule.

## Deliberate exceptions: boundary.allow

Nothing crosses the boundary by default. An owner who wants a coordinator in one
repository to keep working in another can allow it in the **account's own**
`~/.agentflow/config.yml`:

```yaml
boundary:
  allow:
    - from: ryanhelms/marketplace-private   # the home, as owner/name, or "*"
      to: Helms-AI/harness-router          # one repository; no wildcards
      actions: [local, remote]              # local, remote, release: each must be listed
      expires: 2026-12-31                   # last day it applies, local time
  fetch_is_read: false                      # optional, see below
```

Only that file counts. A repository's `.agentflow/config.yml` has no `boundary` key, and
the hooks never read `AGENTFLOW_HOME`, `DEVFLOW_HOME` or `HOME` for it, so a repository
(or its environment, such as direnv) can never widen its own or another repository's
boundary. An entry with `from: "*"` needs an `expires` date. A file that does not load
allows nothing.

| Class | Covers in the target | Never covers |
| --- | --- | --- |
| `local` | `git fetch` and `git worktree add/remove` anywhere; every other git write (`commit`, `rebase`, `branch`, `merge`, ...) only in one of the target's **linked worktrees** | any write in the target's primary checkout |
| `remote` | `git push` of branches; `gh` writes such as `pr create`, `pr comment`, `pr merge`, `issue create`, `run rerun`, `workflow run`; `gh api` writes to `issues`, `pulls`, `labels`, `milestones`, `statuses`, `check-runs`, `comments`, `deployments`, `dispatches`, `actions/runs` | `gh pr merge --admin` |
| `release` | `gh release`, tag pushes (`--tags`, `--follow-tags`, `refs/tags/...`), the `releases` and tag APIs | |

Repository administration is never allowed, whatever the entry says: `gh repo`,
`gh secret`, `gh variable`, `gh ruleset`, `gh workflow enable/disable`, `git config`,
`git remote`, `git update-ref` and other ref or history rewrites, `git push --mirror`,
`--all` or to a URL, and `gh api` writes to any other repository path (settings, branch
protection, hooks, `git/refs`, `contents`, `pulls/N/merge`, ...).

**The target's policy still decides.** For a `remote` or `release` command, the
pre-bash hook reads the target's never-list, `policy.protected_branches`,
`policy.coordinator_merge` and commit rules from the `.agentflow/config.yml` committed
on the target's default branch (`origin/HEAD`), not from its working tree, and applies
them in every mode, also when the home runs in convention-only mode. So that a session
cannot rewrite that ref with git, a fetch, pull or push into another repository that
names a path or URL instead of a remote (`git fetch .`), or a refspec that writes
anything but a branch or a tag (`HEAD:refs/remotes/origin/develop`, `+main:main`), is
repository administration and never allowed. Without a committed configuration it uses the defaults: `main`,
`master`, `develop` and `release/*` protected, merging off. To find the target's
checkout for `gh -R` commands it uses the [delegate lookup](#delegating-to-another-repository)
and requires `origin` to match. The pre-push hook in the target also reads the
committed protected branches, and `AGENTFLOW_ALLOW_PROMOTE` does not help a session
from another repository. So the original incident stays impossible: with an allowance
from agent-commander to agentflow, `gh pr merge 5 -R Helms-AI/agentflow` is refused
unless agentflow itself commits `coordinator_merge: true`, and a merge into `main` is
refused even then.

A `remote` or `release` command into another repository must be the only command on
its line, so that the target's policy judges all of it. `local` commands can be
chained (`cd WT && git add . && git commit ...`); commit messages there follow the
target's commit rules.

**The git hooks follow the list.** pre-commit accepts a session whose
`AGENTFLOW_SESSION_REPO` names an allowed `from` with `local`, in a linked worktree of
the target. pre-push accepts one with `remote`, and also `release` for tag refs. The
pre-commit script calls `agentflow hook pre-commit`; with an older agentflow it falls
back to its own check, which refuses every cross-repository commit. A repository whose
hooks predate this release keeps refusing until `agentflow pin` refreshes them.

**Audit.** Every command an allowance lets through, and every one the target's policy
then refuses, is written to `~/.agentflow/audit.log` with the home, the target, the
class and the command name (`git push`, `gh pr merge`), never its arguments.

**Visibility.** `agentflow policy explain boundary` (MCP: `agentflow_policy_explain`
with `action: boundary`) lists every entry, whether it has expired and whether it
applies to this session. `agentflow context` and the session-start hook print the
session's home and its active allowances. Each refusal names the entry that would allow
the command.

**`fetch_is_read`.** With `true`, `git fetch` into another repository counts as a read
when it writes no local branch: no refspec with a destination (`main:main`), no
`--update-head-ok`, `--upload-pack`, `--refmap` or `--recurse-submodules`. A fetch
still updates remote-tracking refs, `FETCH_HEAD` and, as git does by default, tags.
Off by default.

`gh api graphql` mutations stay unclassifiable (see Limits above), and no allowance
changes that.

Limits of an allowance. With `local`, a session writes files in the target's linked
worktree, and a tool that writes files directly (an editor tool, not a shell command)
could also write inside the target's `.git` folder, which no command check sees. The
committed-policy check stops the routes through git; GitHub's own branch protection
and rulesets on the target are the backstop for the rest. Give allowances to targets
whose release branches GitHub protects, and keep `expires` short.

## Delegating to another repository

```bash
agentflow delegate --repo agentflow "Fix the merge-base lookup and open a PR into main"
```

MCP: `agentflow_delegate` with `repo` and `task`.

`delegate` finds the repository's primary checkout, in this order:

1. `worktree.checkouts.<owner/name>`, then `worktree.checkouts.<name>`, in
   `~/.agentflow/config.yml`;
2. each of `worktree.checkout_patterns`, with `{owner}` and `{name}` filled in
   (default `~/GitHub/{name}` alone). A pattern with `{owner}` is skipped when `--repo`
   gives only a name. When the patterns are set and `--repo` names an owner, a match
   must have `owner/name` as its `origin`:

   ```yaml
   worktree:
     checkout_patterns:
       - ~/GitHub/{name}
       - ~/GitHub/{owner}/{name}
   ```

3. When nothing matches, it looks up to two folders below each pattern's root, without
   following links, for a folder of that name whose `origin` is `owner/name`, and the
   error prints the exact `worktree.checkouts` line to add.

Then it hands the task over:

1. **A running tmux session.** It looks for a tmux pane in that checkout or one of its
   worktrees: first a pane agentflow started (tagged `@agentflow_repo`), then any pane
   running `claude`, `codex` or `node`. It types the task into that pane and presses
   Enter.
2. **The native harness.** When no pane is found and the caller runs in a client with
   its own session tools (Claude Code desktop exposes `CLAUDE_CODE_MESSAGING_SOCKET`),
   it returns `status: native` with the checkout. The agent then uses its client's
   tools: message a session whose folder is that checkout, or start one there.
3. **A new session.** Otherwise, or with `--start`, it starts a detached tmux session in
   the checkout running the client (`claude` or `codex`, from `--client` or the caller)
   with the task as its first prompt, and sets `AGENTFLOW_SESSION_REPO` for it.

The task is prefixed with `[agentflow delegate from <home>]` so the receiving session
knows who asked. Sending or starting goes through the usual confirmation flow
(`needs_confirmation`, `--yes`). `--dry-run` shows what would happen.

agentflow has no session-provider contract (providers cover tasks, knowledge and
notifications), so delegation lives in `internal/delegate` with a small transport
interface for tmux and a hand-off result for native harnesses.

### Over ACP: an AI session in a new worktree there

```bash
agentflow delegate --repo agentflow --harness claude-acp "Fix the merge-base lookup"
```

MCP: `agentflow_delegate` with `repo`, `task` and `harness`. The tmux and native paths
above are unchanged; `--harness` takes a third path:

- **Listed targets only.** The name must be a key of `worktree.checkouts` in your own
  settings; the `~/GitHub/<name>` default is not used. With `AGENTFLOW_HOME` set, your
  account's own agentflow home must list the same path. The path must be a primary
  checkout, not this repository, and neither repository may turn sessions off
  (`ai.sessions.disabled`). A submodule checkout or a `--separate-git-dir` clone has a
  `.git` file, not a folder, so it is not a primary checkout here and is refused
  `target_not_primary`.
- **A new worktree, made safely.** agentflow adds `<worktree root>/<target>/delegate/<id>`
  on a new `delegate/<id>` branch at `origin/<default>` (or `<default>`), without
  fetching. Every git command it runs on the other repository uses a fixed environment
  and a fixed `-c` list: no hook, filter, fsmonitor, pager, editor, signing program,
  external diff, network protocol or alias runs, whatever that repository's
  configuration says. It refuses a repository whose local configuration includes other
  files, sets `core.worktree`, a filter or hook name it cannot read, a partial clone or
  a non-`files` ref store, and one whose `worktrees`, `refs/heads` or `logs` folders
  are links. It writes only the new worktree, its admin folder and its branch. `docs/knowledge/engineering/decisions/event-driven-platform.md` ("Phase 9 safe
  worktree creation") lists every key and the tests that prove each one.
- **Always asked.** The gate action is `delegate.session`, on the mandatory list: a
  person sees the summary and answers y/N (`--yes` accepted), an agent always gets
  `needs_confirmation`. The summary shows the worktree, branch, start commit and its
  date, the exact git command, what it writes, the harness and the prompt.
- **The session's ceiling is `confirm`.** Your allow rules do not apply to it, and only
  a person answers its requests, in the other repository. From this repository you
  list, follow and cancel it (`agentflow ai status`, `agentflow ai cancel`), and the
  console shows it under Delegations. It cannot delegate on.
- **Kept until you discard it.** `agentflow finish` and `agentflow sweep` report a
  `delegate/*` worktree as `protected`. Only you remove it, in your own terminal:

  ```bash
  agentflow ai discard aid_0123456789abcdef
  ```

  It lists the changed, untracked and ignored files and the commits on no other
  branch, with hidden characters shown as `<U+XXXX>`, asks y/N (`--yes` is ignored),
  then removes the worktree, the `delegate/<id>` branch (only at the commit it showed)
  and the record. The changed files include edits git status hides (a file marked
  assume-unchanged or skip-worktree, or whose index entry says it is unchanged, that
  differs from the commit, marked `(hidden from git status: ...)`), and the commits include those held only by the
  worktree's own refs (`refs/worktree/*`, `refs/bisect/*`, `refs/rewritten/*`). If
  any path or commit it listed changed before you answered, it removes nothing; it
  does not bind what is in the files. It also removes nothing when anything inside the
  worktree is named `.git` (`nested_repository`, a nested repository or an initialized
  submodule): move that repository out, or remove the worktree yourself. A repository
  created in the worktree after agentflow's last check, as the removal runs, is not
  seen and is deleted with it, so do not discard a worktree something still writes in.
  It refuses
  in the same way when the worktree's `.git`, `gitdir` or `commondir` names another
  repository (`git_config`), or when a `shallow` file cuts the history at a commit it
  would lose (`shallow_history`). It also removes nothing when the record no longer matches your
  `worktree.root` and `worktree.checkouts`. It touches nothing else in that repository. When the other repository's
  configuration changed in a way the safe commands refuse, it removes nothing and
  prints the keys and the commands to drop them.

## Plan

This is the plan this change follows (issue Helms-AI/agentflow#8).

1. `internal/boundary`: parse a shell command into simple commands, follow `cd`,
   `-C`, `--git-dir`, `-R`, `GH_REPO`, URLs and `gh api` paths, classify reads and
   writes, and compare the target with the home repository.
2. Pre-bash: run the boundary check before the never-list, always, with a refusal that
   says how to delegate. Fix `MergeBase` to pass the PR's repository to `gh pr view`.
3. Git hooks: session-start exports `AGENTFLOW_SESSION_REPO`; pre-commit and pre-push
   compare it with their repository. Sweep applies only to the home repository.
4. `agentflow delegate` and `agentflow_delegate` over `internal/delegate`, with the
   confirmation flow, a plugin skill, the parity row and usage text.
5. Tests for each refusal, each allowed case and the delegate paths; this document,
   the AGENTS.md managed block, the README and the blueprint capability table.
