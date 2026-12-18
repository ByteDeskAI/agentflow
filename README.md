[ByteDeskAI · Agentflow](https://bytedesk.ai/open-source/agentflow) · [Edition overview](.github/README.md)

# agentflow

[![ci](https://github.com/Helms-AI/agentflow/actions/workflows/ci.yml/badge.svg)](https://github.com/Helms-AI/agentflow/actions/workflows/ci.yml)
[![release](https://github.com/Helms-AI/agentflow/actions/workflows/release.yml/badge.svg)](https://github.com/Helms-AI/agentflow/actions/workflows/release.yml)

**agentflow connects GitHub, Jira and Confluence into one delivery loop.** Engineers state
intent once, in the commit message, and agentflow moves the ticket, publishes the release,
updates the docs and tells the team. The same rules apply whether the work is done by a person
in a terminal or by an AI agent in Claude Code, Codex, Grok, Cursor, Copilot or Gemini.

| | |
| --- | --- |
| **Status** | Public and MIT-licensed. The repository moved to `Helms-AI/agentflow` on 2026-12-12. Existing issue numbers and PRs were preserved. Run `agentflow pin` with the first Helms AI release to migrate older workflow references. The plugin marketplace is now `agentflow`: [reinstall plugins installed before the rename](#reinstall-plugins-after-the-marketplace-rename). agentflow uses a Git-backed OKF knowledge bundle. The ACP platform program's phases are delivered ([docs/plans/acp-platform/](docs/plans/acp-platform/)); changes still merge into the `develop` integration branch first. |
| **Owner** | Ryan Helms |
| **Architecture** | [docs/artifact/agentflow-delivery-loop.html](docs/artifact/agentflow-delivery-loop.html): architecture and rollout plan |
| **Support** | Open an issue in this repo · security issues: see [SECURITY.md](SECURITY.md) |
| **Current release** | <!-- agentflow:version -->`v0.74.2`<!-- /agentflow:version --> · [CHANGELOG.md](CHANGELOG.md) · [all releases](https://github.com/Helms-AI/agentflow/releases) |

---

## Contents

- [Why agentflow](#why-agentflow)
- [What it does](#what-it-does)
- [Architecture](#architecture)
- [Getting started](#getting-started)
- [Day-to-day use](#day-to-day-use)
- [Commit convention](#commit-convention)
- [Versioning and releases](#versioning-and-releases)
- [AI client support](#ai-client-support)
- [Security and governance](#security-and-governance)
- [Operations](#operations)
- [How agentflow itself is released](#how-agentflow-itself-is-released)
- [Repository layout](#repository-layout)
- [Contributing](#contributing)
- [Documentation](#documentation)
- [License](#license)

## Why agentflow

Without agentflow, engineers move Jira tickets by hand, PRs link to tickets only when
someone remembers, releases are cut inconsistently, and Confluence drifts away from the
code. agentflow makes git the source of truth and turns the rest into automation:

- **Tickets move themselves.** Branch, PR, merge and deploy events move each ticket
  through *its own team's* Jira workflow, using one reviewed status map.
- **Every deployable is versioned and released the same way.** Semantic versions come from
  commit types, every release is a GitHub Release with attested artifacts, and production
  only deploys releases.
- **Docs and notes write themselves.** Release notes, design-doc pages and sprint reports
  are generated into Confluence.
- **AI agents follow the rules.** The agentflow plugin gives agents the ticket context, writes
  convention commits, previews Jira effects and asks before acting.

## What it does

| Area | Capabilities |
| --- | --- |
| **Commit and PR hygiene** | Commit convention with Jira keys, enforced locally (`commit-msg`) and in CI (`key-check` runs the same rules from `.agentflow/config.yml` on the PR title and every commit, then checks the keys exist; `commit.require_key: false` makes keys optional) · generated, validated and split commits · PR readiness checks and PR creation from templates |
| **Ticket flow** | Branch → In Progress, PR → In Review, merge → QA/Done, deploy → Released, mapped per project in [`flow-map.yml`](flow-map.yml) · commit verbs `#start #review #qa #done #block` · forward-only transitions and provider previews |
| **Versioning and releases** | SemVer for apps, services, CLIs, images, Helm charts and libraries · one version per deployable unit · fully automatic GitHub Releases · branch-aware prerelease versions · production release guard with an approved hotfix path · Jira fix versions |
| **Confluence** | Release notes, docs-as-code sync, epic design pages, sprint reports from shared templates |
| **Signals** | Slack and webhook notifications with per-destination replay, hygiene checks (stale PRs, idle tickets), incident flow, Jira issues from security alerts and failing builds |
| **Plugins** | Add behaviour without changing agentflow: YAML rules or a small program, installed from a local path, by you or by an agent session, after a summary that lists every permission, turned on in your personal settings, with its own settings on the Settings page · see [docs/plugins.md](docs/plugins.md) |
| **AI assist** | 74 MCP tools, detection of the AI coding agents (ACP harnesses) on your machine, a live event stream of git and configuration changes, ticket context at session start, acceptance-criteria tracking, scope-drift checks, standups, Claude PR drafts (opt-in) |

## Architecture

```mermaid
flowchart LR
  dev["Engineer or AI agent<br/>(any client)"] -->|commit · PR| gh[GitHub]
  dev <-->|MCP · CLI · hooks| bin["agentflow binary"]
  bin -->|developer's own tokens| jira[Jira Cloud]
  bin --> conf[Confluence Cloud]
  bin --> gh
  gh -->|GitHub for Jira app| jira
  gh -->|reusable workflows @v0| actions["agentflow Actions<br/>transitions · releases · notes"]
  actions -->|flow-map.yml| jira
  actions --> conf
  actions --> rel["GitHub Releases<br/>binaries · images · charts"]
  jira -->|Jira Automation| conf
  actions --> notifications[Slack and webhook destinations]
```

agentflow has two halves that share one status map and one set of rules:

1. **Reusable GitHub Actions** (`.github/workflows/`, `actions/`) react to code events in
   every opted-in repo: task reference checks, ticket transitions, semantic releases, release
   guard, Confluence publishing, delivery notifications and hygiene. Repos call them from a single
   caller workflow, pinned to a release commit (`@<sha> # vX.Y.Z`) that `agentflow pin`
   moves forward in a reviewed PR.
2. **The `agentflow` binary**, one Go program that is a CLI, an MCP server and a set of git
   and AI-client hooks. Each repo commits a small launcher that installs the latest
   verified release on first use; the binary then keeps itself updated.

Responsibilities are split deliberately: the GitHub for Jira app links development data,
agentflow Actions handle everything that starts in code, and Jira Automation handles
everything that starts in Jira. See [the blueprint](docs/artifact/agentflow-delivery-loop.html#architecture).

## Getting started

### Enable agentflow in a repository (repo owners)

Sign in to the GitHub CLI with access to `Helms-AI/agentflow`. Run the command for
your OS from the project or one of its subdirectories. If you start outside a
Git worktree, the installer keeps asking for a checkout path until you supply
one or cancel.

**macOS or Linux**

```bash
s=$(gh release download -R Helms-AI/agentflow -p install.sh -O -) && bash -c "$s" agentflow
```

Append `--repo '/path/to/my project'` to target a checkout.

**Windows PowerShell**

```powershell
$s = gh release download -R Helms-AI/agentflow -p install.ps1 -O -; if ($LASTEXITCODE -eq 0) { & ([scriptblock]::Create($s -join "`n")) }
```

Add `-Repo 'C:\src\my project'` before the closing brace to supply the path.
Both commands install the verified stable binary and run `agentflow init`.
The interactive setup shows provider evidence, lets you change a selection and
asks about roles it cannot determine. Choices are saved with the project.
Agents can read the same suggestions with `agentflow init --detect-providers`
and apply choices with `--non-interactive --provider ROLE=ID`. The choices are saved
with the template, before release setup runs, so a release setup error leaves them in
place.
Review and commit the generated project files. For integrations, configure the
organization-level settings and the project's flow map.
[Upgrade from Devflow](docs/agentflow-migration.md) · [Agent installation guide](docs/knowledge/engineering/guides/project-installation.md) · [Operations](docs/operations.md) · [Flow map](flow-map.yml)

`agentflow init` writes the files in [`templates/repo/`](templates/repo/) and sets up
releases:

| File | Purpose |
| --- | --- |
| `.agentflow/config.yml` | Provider selections, task templates, commit rules, autonomy ceiling, update channel. `policy.test_cmd` and `policy.lint_cmd` come from the repository: `make test`/`make lint` targets, then `package.json` scripts (`test`; `lint`, `typecheck` or `check`, run with npm, pnpm, yarn or bun by lockfile), then `go.mod` or `Cargo.toml`; empty when none is found |
| `.agentflow/installation.yml` | Pre-existing paths recorded by new installations for cleanup |
| `.agentflow/releases.yml` + release-please files | Deployable units and branching strategy for semantic releases. Units that share a folder name, such as `core/worker` and `control-plane/worker`, are named after their path (`core-worker`, `control-plane-worker`) |
| `.agentflow/bin/agentflow` (+ `.cmd`, `.ps1`) | Launcher: installs and verifies the binary, then runs it |
| `.githooks/commit-msg` | Local commit convention check |
| `.githooks/pre-commit` | Refuses commits in the primary checkout, and commits from another repository's session unless `boundary.allow` permits them; use a task worktree. With `policy.coordinator_merge: true` it allows finishing a merge on an integration branch other than `main` or `master` |
| `.githooks/pre-push` | Blocks pushes to `policy.protected_branches` |
| `.github/workflows/agentflow.yml` | The one caller workflow for every agentflow Action, pinned to the release commit (`@<sha> # vX.Y.Z`) |
| `.jira/config.yml` | Maps GitHub Environments to Jira deployment environments. Written only when Jira is the task provider; after you select Jira later, `agentflow init` adds it |
| `docs/confluence.yml` | Maps repository docs to Confluence pages. Written only when Confluence is the knowledge provider; after you select Confluence later, `agentflow init` adds it |
| `.claude/`, `.codex/`, `.grok/`, `.cursor/`, `.vscode/`, `.gemini/` | AI client configuration |
| `AGENTS.md` | Agentflow-managed instructions that direct agents to the effective provider configuration |

`agentflow init` and `agentflow install` write the same managed block in `AGENTS.md`
and preserve project instructions around it. The block tells agents to use
Agentflow for task context, task creation, acceptance criteria, and linked
knowledge. Agentflow reads the provider selections and task template from
`.agentflow/config.yml`. The MCP server and Claude Code session hook report the
resolved task and knowledge providers. For an already-initialized project,
`agentflow init --guidance-only` refreshes just the managed instruction block.

Disable agentflow in a repo at any time with the repository variable `AGENTFLOW_ENABLED=false`:
every job in the caller workflow checks it.

**Automatic setup with the Claude Code plugin.** When a Claude Code session starts in a
repo with no `.agentflow/config.yml` and the repo's GitHub owner is in your `init.orgs`,
the plugin runs `agentflow init` for you. It writes the files above and commits nothing;
Claude tells you what was written and offers a branch and PR. `init.orgs` has no default:
with no owners listed, the session hook sets nothing up and suggests nothing. Choose the
behaviour in `~/.agentflow/config.yml` (or `$AGENTFLOW_HOME/config.yml`):

```yaml
init:
  auto: auto        # auto (default) | ask (only suggest /agentflow:init) | off
  orgs: [acme]      # GitHub owners; empty means none
```

**First `agentflow init` on a machine.** Your agentflow home (`AGENTFLOW_HOME`, default
`~/.agentflow`, never a folder inside a repository) counts as set up once its
`config.yml` exists. Until then, `agentflow init`:

| | Home not set up | Home set up |
| --- | --- | --- |
| **In a terminal** | Asks which GitHub owners may be set up automatically (empty means none; nothing is preselected) and, if you name any, `auto`, `ask` or `off`. Saves the answers to `config.yml`, an empty list included, so it never asks again. | Asks no personal questions. |
| **No terminal** (an agent, CI, `--non-interactive`) | Sets the repository up, saves no settings (it does not create `config.yml`), and prints the questions with the command that answers them. | Asks no personal questions. |

The command that answers the questions asks you to confirm before it saves:

```sh
agentflow config set init.orgs=acme init.auto=ask
agentflow config set init.orgs=     # no automatic setup
```

The session hook never asks and never changes your settings. Repository settings stay in
each repository's `.agentflow/`, and provider questions are still asked per repository,
so several repositories share one home without interfering.

**Updating the pinned workflows.** `agentflow pin` (or `/agentflow:pin`) moves every
`Helms-AI/agentflow` or `ryanhelms/agentflow` reference in `.github/workflows/agentflow.yml` to the release you have
installed; commit it in a PR. It also replaces `.agentflow/bin/agentflow`,
`.agentflow/bin/agentflow.ps1`, `.githooks/commit-msg` and `.githooks/pre-push` with this
release's files, but only where a file is byte-for-byte a stock file from an older agentflow
release. It warns about a changed file (line endings that git converted count as a
change), a link or a linked folder and leaves it alone, and it never creates a missing
file. A caller workflow that is a link is left alone with a warning, and the launcher
files are still replaced. `agentflow pin` refuses to run while `GIT_DIR` or `GIT_WORK_TREE`
is set, because either could point it at another checkout. `agentflow pin --check` exits 1
when the workflow or a stock file is behind. `agentflow doctor` reports a workflow pin and
stock launcher files that are behind, and the Claude Code session hook offers
`/agentflow:pin` when either is. No Dependabot or GitHub App
access is needed.

**Removing agentflow.** Preview the affected files with `agentflow remove --dry-run`,
then run `agentflow remove` or use `/agentflow:manager remove`. Removal cleans up
the generated files, Agentflow's instruction block, managed client registrations
and the hooks path it set. New installations record pre-existing project paths
and preserve existing release configuration and custom hooks. For older
installations, inspect the preview and use `--keep-releases` for project-owned
release-please files. Removal preserves authored task and knowledge records and
disables automatic re-enrollment in that clone. Review and commit the resulting diff.

For provider MCP companions, removal compares each project entry with the receipt
written by setup. It removes unchanged, recorded entries and lists edited or
untracked entries for manual review, including registrations from older versions.
The shared installation stays available to other projects. [Companion cleanup and repair](docs/providers.md#companion-cleanup-and-repair).

### Set up your machine (engineers)

Opening the repo in a supported client runs the agentflow launcher.

```bash
agentflow setup plan --client NAME   # preferred provider MCP and CLI fallback
agentflow doctor --fix               # checks binary, hooks, flow map and client config
```

The [provider configuration reference](docs/providers.md) documents independent
service sections, versioned settings, defaults, and their override rules. Task
management and knowledge base each require an explicit provider selection in
`.agentflow/config.yml`. Agentflow skips the operations for an unassigned role. Jira
tasks and Confluence can use separate sites and credentials. See the
[migration and rollback rehearsal](docs/rollout.md#provider-migration-rehearsal)
and the [provider authoring guide](docs/provider-authoring.md). Use the
`filesystem` knowledge provider to search a local directory with
`agentflow docs search` or `agentflow_docs_search`.

Run `agentflow setup providers` (MCP: `agentflow_setup_providers`) to list every provider
each role accepts, its default, which one this repo selects, and how to verify
readiness. Jira, Confluence, Slack, and Asana support client verification. Headless
setup can also probe Asana directly with an explicit `ASANA_ACCESS_TOKEN`.
Add `--explain` to see the selected providers' effective settings and which layer
set them. Release locks distinguish unset settings from explicitly empty maps
and lists. Personal defaults can narrow the repository’s configured write targets.
Both native and fallback writes enforce the repository scope. Restart the MCP
server to pick up configuration edits. [Provider definitions](docs/providers.md#provider-definitions).
Run `agentflow setup plan --client NAME` to see which providers and companions
are ready in the current environment. `agentflow setup apply --client NAME`
registers a supported project adapter after approval. `agentflow setup verify`
checks provider readiness and returns an error for missing requirements.
In an agent session, use the setup skill to reuse the provider's connected MCP
or start its OAuth flow. Use `agentflow setup login --provider NAME` to start
the supported vendor CLI's browser login when no MCP is available. In a Claude Code
Desktop workspace, `agentflow setup login --provider slack --client claude-desktop --register`
can register the official Slack connector locally and start Claude’s sign-in flow.
The same command with `--provider asana` reuses the official Asana V2 connector.
For a new Asana connector, pass `--client-id ID` from an approved MCP app and
enter the app secret at Claude’s secure prompt.
[Interactive provider setup](docs/providers.md#interactive-provider-setup).

For Agentflow’s own Slack connection, start browser consent with
`agentflow setup login --provider slack --client agentflow --public-client-id CLIENT_ID --team-id TEAM_ID`.
Use the approved PKCE-enabled app’s public client ID and the destination’s Slack workspace ID.
The user approves in Slack. Agentflow checks the workspace before storing the grant in the OS keychain.
[Slack app and callback setup](docs/providers.md#agentflow-slack-enrollment).

Jira work and issue context, Confluence search, and individual Asana and
GitHub issue reads can use the client’s connected provider MCP. If the
connector is unavailable or its OAuth sign-in fails, Agentflow automatically
tries the supported vendor CLI with its own saved login. It checks the
executable and can install a checksum-pinned release of `gh` or `twg`
in its user cache. If the CLI cannot finish the read, the agent can offer
connector setup or start the vendor’s sign-in. Resource access denials
remain final for the operation. Standalone task and knowledge reads can also
prepare the configured provider’s CLI using the same installer.

For GitHub Issues in Claude Code, Agentflow can install the pinned official local
GitHub MCP server and register it for the workspace after approval. The first
GitHub read in a fresh session initiates browser OAuth. This registration
exposes read-only issue tools. [GitHub OAuth setup](docs/providers.md#github-oauth-in-claude-code).

A connected Codex MCP can also handle Jira issue
writes and web links, Confluence page replacement, selected Asana and GitHub
Issues writes, and Slack delivery. An approved Asana MCP app also enables
Desktop task creation, completion, and comments through a separate Agentflow OAuth
enrollment. Agentflow binds approval to the authenticated
session and exact operation. Use `agentflow --native-client codex` for supported
CLI writes, `agentflow_jira_remote_link` for Jira web links, and `agentflow_notify`
for delivery. When using its own Slack enrollment, Agentflow checks the workspace
and configured actor against the stored grant before connecting to Slack MCP.
A Slack send with an uncertain outcome keeps its receipt claim and
blocks another send for the same operation and destination.

The Claude Code Desktop pilot uses separate Agentflow Rovo enrollments for Jira
and Confluence. Alongside Jira web links, a fixture-tested `agentflow_comment`
route adds one comment after approval and returns its verified comment ID.
The CLI equivalent is `agentflow --native-client claude-desktop comment [KEY] TEXT`.
If the MCP comment capability is unavailable, interactive clients can use the
Teamwork Graph CLI’s saved OAuth login. Run `agentflow setup login --provider jira`
to sign in. The preview shows the profile, site, project, issue and comment.
Each approval permits one post. If the outcome is uncertain, inspect the issue
before approving again. Unattended Jira REST workflows keep their configured identity.

With the same Jira enrollment, `agentflow_transition` previews a forward move
and `agentflow_start` creates the branch or worktree, assigns the issue to the
signed-in Jira user and applies the configured start transition. Both require
approval. Agentflow reads the issue on the write connection to verify each change.
Hosted Jira canaries verified forward transitions and self-assignment.

For Confluence, use `agentflow setup login --provider confluence --client agentflow`
and preview the update with `agentflow_docs_publish`. Desktop verifies the page’s
space ID and key on the same site before it can publish. Repositories can limit
publication to space keys in `knowledge_base.settings.publish_spaces`.

In a regular Claude Code Desktop session, `agentflow_ticket_create` can create an
unlinked Jira issue through the Agentflow Rovo enrollment. Agentflow checks the Jira
project and issue type, then requests approval for the exact issue. When the MCP
create operation is unavailable, an interactive `agentflow_ticket_create` or
`agentflow task create` can use the signed-in Teamwork Graph CLI. The preview
binds the OAuth profile, site, project, issue type, title, description and
labels. Agentflow returns the key after verifying the new issue on that profile.
This fallback has been tested with fixtures.

The same tool can create a GitHub issue through signed-in `gh`. Its interactive
preview shows the GitHub account and repository. If sign-in is needed, run
`agentflow setup login --provider github-issues` from the checkout.
[Provider setup](docs/providers.md#interactive-provider-setup) ·
[Slack destination configuration](docs/notifications.md)

If Claude Code Desktop on macOS is missing the agentflow tools, run
`agentflow setup apply --client claude-desktop` in the enrolled checkout.
It registers the project launcher in `.mcp.json`. Restart Claude Code Desktop,
approve the project server if prompted, and look for `mcp__agentflow__agentflow_setup_plan`.
Use `--client claude` for the Claude Code plugin marketplace.
[Desktop setup and verification](docs/providers.md#claude-code-desktop).

On macOS and Linux, if a selected GitHub provider needs `gh` and the PATH
copy fails its version check or is missing, you can pin a raw executable in
`~/.agentflow/companions.yml` and approve `agentflow setup apply --install-gh`.
Agentflow verifies its SHA256 and uses the cached executable directly. See the
[manifest format and MCP confirmation flow](docs/providers.md#install-a-pinned-gh-companion).

To add a provider MCP server, declare its native executable pins or HTTPS
endpoint in your user-owned `~/.agentflow/mcp-companions.yml`. Run
`agentflow setup verify --companion ID` to check the MCP handshake and tool
discovery headlessly. Approve installation and registration separately in
VS Code, Cursor, Claude Code or Gemini CLI. [Provider MCP setup](docs/providers.md#register-a-provider-mcp-companion).

FileSystem and Repository publish new knowledge documents as OKF v0.3 concepts
by default. Use `agentflow docs publish` with optional `--type`, `--description`
and `--tags '["capacity"]'`, or pass `type`, `description` and `tags` to
`agentflow_docs_publish`. Set `knowledge_base.settings.format: legacy` to create
legacy records. Search finds nested OKF concepts alongside legacy records.
Updates keep each document’s existing format and preserve unknown OKF
frontmatter. Converting a legacy record takes an explicit migration. [OKF knowledge bundles](docs/providers.md#read-an-okf-knowledge-bundle)

Choose the `repository` knowledge provider to search a Git destination and
publish managed Markdown with `agentflow docs publish`. A GitHub review
publication uses the saved `gh` sign-in and returns the PR link and review status.

Select `knowledge_base.provider: github-wiki` to search and publish managed
pages with the same CLI and MCP tools. Enable Wikis, create the first page on
GitHub, and configure Git credentials for the wiki remote. Publication uses the
remote approval policy and targets the wiki's default branch. See the
[GitHub Wiki configuration and commands](docs/providers.md#publish-a-github-wiki-page).

Create tasks with `agentflow task create --summary "Review capacity"` or
`agentflow_ticket_create`. Both use the configured task provider. Use
`--dry-run` to inspect the resolved task and `--yes` to approve in a
noninteractive workflow. To select a catalog revision, pass
`--template NAME --template-revision REV` or the MCP fields `template`
and `template_revision`. Omit both to use the configured default.

`agentflow task create --ai --description "..."` drafts the ticket first, with
the harness you set in `ai.features.ticket.harness`. It sends your description
and the task template's sections, shows you the draft, asks `Use this draft?`
and then runs the normal create with the drafted title and description. Your
other flags are passed on unchanged. With a template, the harness writes the
text of each section and agentflow writes the headings.

`agentflow review reply --ai [THREAD_ID]` drafts replies to the open review
threads of your branch's PR (the first 10, or the one you name), with the
harness in `ai.features.reply.harness`. It sends each thread's first comment
with its file, line and author, the branch's committed changes to those files
and the branch's commit subjects. It asks `Send this reply?` for each draft,
then runs the normal `review reply`.

Both are for you at your own terminal and take no `--yes`. An agent asks for the
same draft with `agentflow_ai_draft` and uses the fields itself. See
[Draft with AI](#draft-with-ai) for what is filtered and never sent.

Select `asana` to list open project tasks, start a branch from a plain task GID,
read linked knowledge documents and move a task to a configured section.
Set the default project GID and provide `ASANA_ACCESS_TOKEN` in the calling
environment. Verify access with `agentflow setup verify`.
[Asana setup, project mappings and capabilities](docs/providers.md#asana-project-tasks)

Select `github-issues` in `task_management.provider` to work with GitHub issues
through the existing task commands. Start an issue with `agentflow start '#42'`
when the issue repository is known, or specify `owner/repo#42`. Agentflow carries
the qualified issue reference in the PR body and interactive commit message.
Configure a catalog and default under `task_management.templates` to preview new issues
with template defaults, required sections and checklist items. Agentflow records
the selected revision and validates the issue against it before a comment or
state change. See the [task template configuration](docs/providers.md#task-templates).

When creating a GitHub issue through Agentflow, pass a qualified document
reference such as `--link-to repository/engineering/quota`. Agentflow adds the
reference to the issue and includes it in the creation preview.
For an existing issue, add a `## Related Knowledge`
heading and one bullet such as `- repository/engineering/quota` per document.
`agentflow context` and `agentflow_context` show the resolved titles and references.
Reviewers can read a document with `agentflow docs get REF [--json]` or
`agentflow_docs_get`. [Issue format and review example](docs/providers.md#link-knowledge-to-a-github-issue)

New issues created through agentflow in this repository use the
[`engineering-task` template](.agentflow/task-templates.json).
The [OKF rollout plan](docs/okf-rollout.md) tracks the compatible reader,
knowledge migration, and full repository workflow. The
[Agentflow knowledge index](docs/knowledge/index.md) lists the repository’s
decisions, guides, and runbooks.
Task transitions read the reviewed PR base or default-branch revision. Slack notification workflows load configuration from the reviewed default branch.

The pinned `jira-key.yml` and `transitions.yml` workflows use the configured
task provider. Validation checks the squash title and each commit. The
existing Jira paths apply transitions and fix versions when configured.
Other task providers use previews in the generic transition, ship and release
workflows. Apply a reviewed change through `agentflow transition`. For GitHub Issues and Asana, PR and commit bodies carry
qualified `Task-Ref` trailers. The optional `task-events.yml` PR preview uses
read-only issue permissions. The [consumer canary](docs/consumer-canary.md)
covers runner credentials, event replay, release outputs and pin rollback.

The Agentflow repository rollout adds read-only
previews from the PR base configuration. Its merge writer requires one
qualified issue matching `AGENTFLOW_PROVIDER_PILOT_ISSUE`. Clear that variable
to pause writes, or set `AGENTFLOW_ENABLED=false` to pause both jobs. Activation
awaits the signed compatible reader and the live OKF bundle cutover.
[Repository pilot](docs/providers.md#agentflow-repository-pilot)

Use `agentflow secops triage` to preview tasks from configured GitHub findings
and fixture incidents. Apply a source reference to create a linked task using
the selected task provider's template and approval policy. The reusable
`secops-triage.yml` workflow calls the same command.
[SecOps configuration and replay](docs/secops.md)

Select `filesystem` or `repository` to manage Markdown tasks. Start work with
`agentflow start <qualified-key>` to bind a local branch or worktree to the task.
With a default task template, both providers store its exact name and revision
in the Markdown front matter and validate the task against it before closing.
FileSystem writes use local autonomy. Repository creates and transitions require
remote confirmation. By default they return `pending_review` with the task key,
GitHub PR URL and review branch. The task listing reflects the change after
merge. Use `publication: push` for direct writes to an unprotected branch.
[Provider configuration](docs/providers.md)

Confluence search returns the page ID, space key and revision in `agentflow docs search QUERY --json`.
Use `agentflow docs publish confluence/SPACE/PAGE_ID` with the expected revision
to replace an existing page through the remote approval policy. The page body
displays Markdown as literal text. See the [Confluence example](docs/providers.md#replace-a-confluence-page).

`agentflow status` reads checks and deployments from their own `devops` providers.
Deployments match the open PR's head commit or the local `HEAD` when there is no
open PR. Use `agentflow release get TAG` to inspect a release from `devops.releases`.
GitHub lookup includes the tagged commit and any assets attached by the build pipeline.
Deployments and release lookup also support local JSON fixtures.
[DevOps provider configuration](docs/providers.md#deployment-and-release-providers)

## Day-to-day use

| Task | Terminal | AI client |
| --- | --- | --- |
| Open the local repository console | `agentflow ui` | `agentflow_ui_open` or `/agentflow:ui` |
| Inspect, edit and review configuration | `agentflow config OP`; apply a reviewed change with `agentflow config publish` (repository) or `agentflow config save_personal` (yours) | `agentflow_config`, `agentflow_config_apply` |
| List the settings the selected providers use, with values and sources | `agentflow config fields [--group G] [--search Q] [--modified]`, `agentflow config list --active` | `agentflow_config_fields`, `agentflow_config` with `active_only` |
| Change settings in both layers as one confirmed save | `agentflow config set [--dry-run] [--unset KEY] KEY=VALUE...` | `agentflow_config_preview`, `agentflow_config_set` |
| Undo (or redo) the last settings save | `agentflow config undo [--skip-conflicts]` | `agentflow_config_undo` |
| Create a task | `agentflow task create` (`--ai --description TEXT` drafts it first) | `agentflow_ticket_create` |
| Add a web link to a Jira issue | `agentflow task link KEY --url URL` | `agentflow_jira_remote_link` |
| Pick up a ticket | `agentflow start` | `/agentflow:start` or "start PLAT-123" |
| Work in a task worktree | `agentflow start KEY --worktree` | `agentflow_start` with `worktree: true` |
| Start a task from a script | `agentflow start KEY [--worktree] --json`: standard output holds only the `agentflow_start` result; the confirmation goes to standard error | `agentflow_start` |
| Branch from and open PRs into an integration branch such as `develop` | `worktree.base: develop` in `.agentflow/config.yml` ([Task worktrees](docs/worktrees.md#the-integration-branch)) | the same key, through `agentflow_config` |
| Regenerate the worktree's `go.work` | `agentflow worktree go-work` | `agentflow_worktree_go_work` |
| Clean up after the PR merges | `agentflow finish [BRANCH]` | `/agentflow:finish` |
| Finish merged worktrees, report the rest | `agentflow sweep [--all-repos]` | `/agentflow:sweep` |
| Hand work to a session in another repository | `agentflow delegate --repo NAME TASK` | `agentflow_delegate` or `/agentflow:delegate` |
| Start an AI session in a new worktree of a listed repository (always confirmed first) | `agentflow delegate --repo NAME --harness ID TASK` | `agentflow_delegate` with `harness` |
| Preview the develop → main release PR | `agentflow promote --dry-run` | – |
| Open the develop → main release PR from a standalone terminal | `agentflow promote` | – |
| Request a release PR from an agent session with repository opt-in | `agentflow promote`, then approve the exact request in GitHub Actions | [Approval and first-promotion bootstrap](docs/worktrees.md#agent-requested-promotion-prs) |
| See the ticket context | `agentflow context` | loaded automatically at session start |
| Track acceptance criteria | `agentflow ac`, `agentflow ac done ITEM --evidence SHA`, `agentflow ac undo ITEM`, [`agentflow ac --ai`](#draft-a-commit-pr-or-criteria-check-with---ai) | `/agentflow:ac` |
| Check for scope drift | `agentflow scope` | `/agentflow:scope` |
| Comment on the task | `agentflow comment [KEY] TEXT` | `/agentflow:comment` |
| Check for overlapping PRs | `agentflow collisions` | `/agentflow:collisions` |
| Commit | `agentflow commit` (or plain `git commit`), [`agentflow commit --ai`](#draft-a-commit-pr-or-criteria-check-with---ai) | `/agentflow:commit` |
| Preview Jira effects | `agentflow preview` | shown before every commit |
| Check PR readiness | `agentflow pr --check` | `agentflow_pr_ready` |
| Open a PR | `agentflow pr`, [`agentflow pr --ai`](#draft-a-commit-pr-or-criteria-check-with---ai) | `/agentflow:pr` |
| Push a feature branch | `agentflow push` | `agentflow_push` |
| Mark an existing draft ready for review | `agentflow pr mark-ready` | `agentflow_pr_mark_ready` |
| Explain an approval, or the cross-repository allowances (`boundary`) | `agentflow policy explain ACTION` | `agentflow_policy_explain` |
| List installed plugins | `agentflow plugin list [--json]` | `agentflow_plugin_list` or `/agentflow:plugin` |
| Add a plugin from a local path | `agentflow plugin add PATH [--yes]` | `agentflow_plugin_add` or `/agentflow:plugin` |
| Remove a plugin, its data and its settings | `agentflow plugin remove ID [--yes]` | `agentflow_plugin_remove` or `/agentflow:plugin` |
| Approve or decline a write a plugin asked for | `agentflow plugin approve OP_ID [--decline] [--yes]` | `agentflow_plugin_approve` or `/agentflow:plugin` |
| List the AI harnesses on this machine, with each one's state and fix | `agentflow ai harnesses [--probe] [--all] [--id ID]` | `agentflow_ai_harnesses` or `/agentflow:ai` |
| Check why a harness is missing or not ready | `agentflow ai doctor [--probe]` | `agentflow_ai_doctor` or `/agentflow:ai` |
| Print a harness as a file to share, with no sign-in field | `agentflow ai harnesses export ID` | – |
| Add a harness from a shared file, switched off (always confirmed first) | `agentflow ai harnesses add FILE [--dry-run]` | `agentflow_ai_harness_add` or `/agentflow:ai` |
| Run one prompt through a harness in this worktree (always confirmed first) | `agentflow ai run --harness ID [--detach] PROMPT` | `agentflow_ai_run` or `/agentflow:ai` |
| Follow AI sessions, or one session's transcript | `agentflow ai status [SESSION] [--follow] [--since SEQ]` | `agentflow_ai_status` or `/agentflow:ai` |
| Answer a request a session waits on (agents can only reject) | `agentflow ai respond SESSION ASK (--allow \| --reject)` | `agentflow_ai_respond` (reject only) |
| Send a follow-up turn to a running session (an agent: only to its own sessions, always confirmed) | `agentflow ai send SESSION PROMPT` | `agentflow_ai_send` or `/agentflow:ai` |
| Resume an ended session with a new prompt (always confirmed; an agent: only its own sessions) | `agentflow ai resume SESSION PROMPT` | `agentflow_ai_resume` or `/agentflow:ai` |
| List and search this repository's ended AI sessions and drafts (a read) | `agentflow ai history [SESSION] [--grep TEXT]` | `agentflow_ai_history` or `/agentflow:ai` |
| Total how long AI sessions ran and the cost their harnesses reported (a read) | `agentflow ai usage [--days N] [--by feature\|harness]` | `agentflow_ai_usage` or `/agentflow:ai` |
| Stop an AI session, or every run of a compare | `agentflow ai cancel (SESSION \| COMPARE)` | `agentflow_ai_cancel` or `/agentflow:ai` |
| Remove a delegation's or compare's worktrees after seeing what is lost (you, at a terminal) | `agentflow ai discard ID` | – |
| Draft a commit message, PR, ticket, criteria check, review reply, standup summary or end-of-day notes with a harness (always confirmed first; nothing is applied) | `agentflow ai draft FEATURE [--dry-run [--show-prompt]]` | `agentflow_ai_draft` or `/agentflow:ai` |
| Get that work to write yourself: the filtered context, the instructions and the tool to call next (a read; nothing starts) | `agentflow ai work FEATURE [--json]` | `agentflow_ai_work` or `/agentflow:ai` |
| Compare 2 to 4 harnesses on one prompt, each in a new worktree (always confirmed first) | `agentflow ai compare --harness H --harness H [--detach] [--dry-run] PROMPT` | `agentflow_ai_compare` or `/agentflow:ai` |
| See a compare's runs, diffs and test results | `agentflow ai compare status [ID]` | `agentflow_ai_compare_status` or `/agentflow:ai` |
| Run your test command in a compare's worktrees (you, at a terminal) | `agentflow ai compare test ID` | – |
| Ask a harness you listed for a second opinion on the branch (always confirmed first; nothing is posted) | `agentflow ai review --with H [--hint TEXT] [--dry-run [--show-prompt]]` | `agentflow_ai_review` or `/agentflow:ai` |
| Address review comments | `agentflow review`, `agentflow review reply THREAD_ID BODY` (`reply --ai [THREAD_ID]` drafts replies) | `/agentflow:review` |
| Check CI, deploys, ticket | `agentflow status` | `/agentflow:status` |
| Explain why the head commit's CI checks failed, and fix them in the session working here | `agentflow ai draft ci [--check NAME]`; `agentflow ai work ci` (an agent fixes them itself) | `agentflow_ai_work`, `agentflow_ai_draft` or `/agentflow:ai` |
| Standup | `agentflow standup` (every repository); `agentflow ai draft standup` (this repository, written by your harness) | `/agentflow:standup` |
| See or follow git and configuration events | `agentflow events [--follow] [--all-repos]` | `agentflow_events` or `/agentflow:events` |
| End-of-day task comments | `agentflow eod post KEY=NOTE` (`agentflow ai draft eod` drafts the notes) | `/agentflow:eod` |
| Next release version | `agentflow release plan` | "what version will this ship as?" |
| See unreleased commits by type | `agentflow release preview` | `agentflow_release_preview` |
| Draft an architecture decision record | `agentflow adr new TITLE` | `agentflow_adr_draft` or `/agentflow:adr` |

Ask Agent Commander “Open the task management provider editor for this repo.”
One local daemon serves your checkouts. Each clone gets a stable hostname
such as `agentflow.localhost`, with a separate path and editor drafts for each
linked worktree. On an interactive harness launch, agentflow opens a tab when
the clone needs one. Asking for a screen directs that tab to the worktree
where you asked. From a terminal, use
`agentflow ui --screen providers --role task_management`. The command returns
once the local console has opened. Use `agentflow ui --status` to check the
daemon or `agentflow ui --stop` to shut it down for all clones.
Only a person at a terminal sees the console's one-time sign-in link: standard
input is a terminal and no AI agent or AI session is in the environment. For
anyone else, `agentflow ui` opens the browser itself and never prints the link,
and `agentflow ui --no-open` refuses. `agentflow_ui_open` never returns it, and
the console's startup step `ui --serve-child` never prints it. The browser opener
gets a fixed environment, so a caller's `BROWSER` or `PATH` cannot receive the
link. This stops ordinary agent behaviour, not a program running as you that
deliberately fakes a terminal and removes the agent variables: that program gets
the link as you would. [Repository console](docs/repository-console.md)
An authorized browser can reopen bookmarks for 30 days. A reconnect screen
offers a chat prompt and local command when authorization expires.

The overview is live: a branch switch, a commit, staging or an edit under
`.agentflow/` shows without a refresh. So do the repository's open pull
requests with their checks, review and merge readiness, the issues bound to
its worktrees, recent commits and blocked or failed hooks, approvals with the
time each has left. The **Activity** panel also shows
when GitHub is unavailable or rate limited and when Agentflow retries. The
**Timeline** panel is a live feed of operations run from the command line,
from agents and from the console: each shows its steps with times (requested,
waiting for approval, applied or failed), who ran it, and links to its task,
pull request and commit, and you can filter it by worktree, state and origin.
It fills as Agentflow's commands start to record `op.*` events. All
tabs of a clone share one event stream, which also carries requests to show a
screen in an open tab. If the overview looks out of date, press **Resync** to
discard it and load a fresh snapshot. `agentflow events --follow` prints the same events in a
terminal; see [docs/events.md](docs/events.md). The daemon records events
while it runs, in the repository's git dir under `agentflow/events/`. Changes to
user-level files (the personal configuration layer and user-level client
settings) go to one store per OS user and host, `~/.agentflow-ui/<host-hash>.events/`,
which must be a private directory owned by that user.
Agentflow's hooks record a `hook.ran` event each time they run (`pre-bash` only
when it blocks a command) and hand it to a running daemon over a private local
socket. Operations run through the command registry (so far `policy`, `eod post`,
`commit`, `push`, `pr`, `pr mark-ready`, `review reply`, the task commands such as
`start`, `transition`, `comment` and `ac done`, the document, release, notification and
worktree commands, and `secops triage`; from the CLI or MCP, as `docs/events.md` lists)
record `op.requested` and their outcome (`op.applied`, `op.failed`,
`op.awaiting_approval`, ...) the same way, grouped by operation ID; like hooks, they
never create a store. Approval requests and their outcomes (`approval.requested`,
`approval.resolved`, `approval.expired`) and changes to a worktree's AI client
settings files (`client.settings.changed`) are events too. Approval records are
read from the `AGENTFLOW_HOME` the daemon started with, so start the console from
a shell that uses the same home as your agents; `agentflow doctor` warns when the
console daemon uses a different `AGENTFLOW_HOME`.
The daemon also polls GitHub for pull request, check and bound-issue changes of each
repository with a GitHub remote, using your `gh` login, and records them as
`gh.pr.updated`, `gh.ci.updated` and `gh.issue.updated` events. A quiet
repository costs only conditional requests, which GitHub does not count against
the rate limit, and polling slows down by itself as the limit runs low. The
console shows the poller's health (`ok`, `rate_limited`, `unavailable`, or `disabled`
for a repository without a GitHub remote) as soon as the first poll ends.
`agentflow events` reads this repository's events and the user-level (`global`) ones, such as
a change to `~/.agentflow/config.yml`. Add `--all-repos` to read every repository the
daemon serves in one list. A running MCP server follows the same configuration events and
reloads its configuration when `.agentflow/` or `~/.agentflow/` changes.

Run `agentflow ui` from the worktree you want to manage. The **Settings** page
has a control for every option of your personal settings and the repository's
`.agentflow/config.yml`: switches, selects, steppers, duration pickers, lists,
key and value tables, and pickers for providers, branches, files and credential
variables. Each control shows where its value comes from, the repository ceiling
that limits it, and what a live check found. Edits collect in one draft, and a
Save bar shows how many there are and where each will go: personal changes to
your own file, repository changes to a draft pull request by default, or to the
worktree. **Review and save** shows every change, its effect and the repository
diff, and asks you to tick each change that loosens the policy. **Undo** reverses
the last save. A change made outside the page shows at once, with a choice to keep
your edit or take the new value. You can search by name, description or ID and
show only modified settings. **Providers** and **Autonomy** open their groups of
this page. [Settings page design](docs/design/ui/settings.md)

The page, `agentflow config fields` and `agentflow_config_fields` show only the
settings the selected providers use. A stored value that nothing uses still shows,
so you can remove it.

**Switching a provider changes its settings with it**, from the page, `config set`
or `agentflow_config_set`:

- It **removes** the stored settings the new provider does not use, such as the
  GitHub Issues repository when tasks move to Jira. Task templates and the Jira,
  Confluence and flow-map keys go too when no selected provider reads them any
  more. Personal settings are never removed.
- It **keeps** the values the new provider also accepts.
- It **needs** the settings the new provider cannot work without in the same save:
  the Jira or Confluence site, the Asana project, or a fixture's file.

The preview and the confirmation list every removal, and the page counts them in
the Save bar and on its button. Undo (`agentflow config undo`) puts them back
once this worktree has the change. While a pull request carries it, close the
pull request instead. Undo holds only the last save, so after another save it can
no longer restore them. Editing `.agentflow/config.yml` by hand removes nothing.

```sh
agentflow config set --dry-run task_management.provider=jira task_management.settings.site=https://example.atlassian.net
```

The **Plugins** page lists the plugins installed for your user, live: each one's
name, version, tier and state (running, degraded, restarting with a countdown,
failed and why), whether it is enabled and whether this repository turned it
off, the handlers and permission rules it adds, the permissions it was granted,
its counters and its recent failed deliveries. A plugin runs as you and is not
sandboxed, and the page says so. **Enable in Settings** opens the plugin's group
on the Settings page, so turning a plugin on goes through the same review as any
other setting. The page does not install or remove anything: it shows
`agentflow plugin add PATH` and `agentflow plugin remove ID` to copy into a
terminal. Notes that plugins attach to an operation show under it on the
**Timeline**, labelled with the plugin's ID. When a plugin's write waits for
your approval, its card and the Approvals panel show
`agentflow plugin approve <operation ID>` to copy and run; the
console has no Approve button for it. `agentflow ui --screen plugins` opens the
page.
[Plugins page design](docs/design/ui/plugins.md)

The **Harnesses** page lists the ACP harnesses Agentflow found on this computer,
live: which are **Ready** (installed, and answered a probe) and which **Need
attention**. Each card shows the harness's state and code, its version, the
command and where it was found, the layers that define it, the probe result, its
ACP capabilities, and the fix with a command to copy. It also says whether you
are signed in, signed out, or whether Agentflow cannot tell, and lists the
harness's own ways to sign in. **Probe now** asks the console to probe every
harness found, or one card; the results arrive over the event stream. A harness a
plugin added is probed only from its own card. The header
shows the pinned registry copy, whether automatic probes are on, the PATH entries
Agentflow skipped and any definition it refused. The page installs nothing and
changes no setting: automatic probes, the sign-in check and harness overrides
are on the Settings page, in the AI harnesses group. `agentflow ui --screen
harnesses` opens the page.
[Harnesses page design](docs/design/ui/harnesses.md)

The **AI sessions** page shows this repository's ACP sessions as they run: the
harness, the state and why a session ended, who started it, its worktree and
branch. For the session you pick it shows the prompt, the agent's plan, what the
agent wrote and did (messages, thoughts, tool calls with their files, diffs and
command output), the commands Agentflow ran for it, usage with the cost the
harness reported, and the changed files once it ends. When an agent asks for
permission, a card shows what Agentflow checked, in full: the file and the
change a write would make, or the command line, the program it starts, the
folder, every variable the harness sets with its whole value, and why it asks. A
path that is a link shows where it leads, and a hidden character in a name or a
command shows as a mark such as `<U+202E>`. The agent's own wording is kept apart and marked as the
agent's, and a request about one of the harness's own tools says that Agentflow
cannot check it. You answer with **Reject** or **Allow once**; **Allow once** is
absent when the request cannot be allowed or the page cannot show all of it. A
card shows the time left, and a button answers only after it has stood still
for a moment. **Cancel session** asks once more before it stops a session.
Everything an agent wrote is shown as plain text: never as HTML or rendered
Markdown, and no address in it is a link. The page starts no session: it shows
`agentflow ai run` to copy into a terminal. A session that takes follow-up turns
shows **Between turns** while it waits, a line such as "3 turns so far · 1 queued",
a heading in its stream where each turn starts, and the turn from which every write
and command asks you first. Every update arrives over the event stream.
[AI sessions page design](docs/design/ui/ai-panel.md)

**Draft with AI**, at the top of the same page, requests a draft and shows the
result. Each feature has a card: a feature without a harness is off, has no
button and links to the AI settings. **Draft** opens the request, and **Show what
would be sent** lists the harness, each part with its size, what is left out, cut
or replaced, and what is never sent. Nothing is sent to get that list. You then
choose **Send** or **Discard**; **Send** answers only after it has stood still for
a moment, and is absent when the page cannot show the whole list. Next to **Send**
the page shows where the draft would run, which harness gets the data and what
asks you first; a draft sent into a session you started also shows that session's
allow-rules warning, and waits for the session's current turn. When **Send** would
start a new session in the worktree, the page says so and shows that session
first: the control files that changed (a warning), the program and its arguments,
the home folder, the names of the variables and sign-in variables it gets, and
its MCP server. Without that list, or when the page cannot show all of it, there
is no **Send**: use `agentflow ai draft` in a terminal. A draft session
shows as it runs and can be cancelled. A draft that a turn of a running session
wrote appears once it is written, with no **Cancel draft**: cancelling it would stop
the session. Each draft has a **Where this draft ran** box: a fresh draft session or
that session, the turn, the harness that got the data, and, for a session you
started, that it ran under your allow rules. A finished draft shows each candidate: the
model's words as plain text in a box of their own, the warnings, and the command
to copy into a terminal, quoted for bash, zsh and fish. On Windows it offers the
text to copy and no command. The console applies nothing.
[Draft view design](docs/design/ui/ai-draft.md)

**Delegated sessions** and **Compares**, further down the same page, show what
`agentflow delegate --harness` and `agentflow ai compare` started. Both update over
the event stream, and neither starts anything: each panel shows its command to copy
into a terminal.

- A delegated session shows its state, its task, what the agent did, and its changed
  files once it ends. **Cancel session** asks once more. When the agent waits for
  permission, the page shows each request and cannot answer it: an answer counts only
  in the other repository, so each request comes with the
  `agentflow ai respond SESSION ASK --allow` and `--reject` commands to copy, and the
  `cd` line that goes to the delegation's worktree. The path in that line is quoted for
  bash, zsh and fish. The page offers no such line on Windows, or when it cannot show
  the path as it is.
- A compare shows its runs side by side: for each harness the run's state, the changed
  files, git's summary, the diff and, once you ran them, the test result with the end
  of its output. A table sums the runs up. The page says where a diff is cut and why a
  run has none. **Cancel compare** stops every run. The page runs no test: it shows
  `agentflow ai compare test ID` to copy.
- The page removes nothing. A delegation or a compare that is over shows
  `agentflow ai discard ID` to copy.

Every name, path, diff and test output is shown as plain text, and no address in it is
a link.
[Delegated-session view design](docs/design/ui/ai-delegate.md) ·
[Compare view design](docs/design/ui/ai-compare.md)

**Reports**, below the compares, shows the standup summaries, end-of-day notes and CI
failure triages drafted in this repository. You request one under **Draft with AI**, like
any other draft; the panel is where you read it.

- A standup summary shows its report, with **Copy text**. A text longer than 16 KiB
  is cut, and the page and the copy button say so.
- End-of-day notes show each note and the command that posts them, quoted for bash,
  zsh and fish. Nothing is posted until you run it. The page offers the command
  only when it is `agentflow eod post` followed only by `KEY=NOTE` words, and
  never on Windows.
- A CI failure triage shows its summary and findings, each with its severity, file and
  line. **Where the work went** says whether a fresh draft session, the session already
  running in the worktree or a new session received it, warns when that session uses
  your allow rules, and lists the files that session changed.
- The page posts nothing and changes no file. A report, a note and a finding are the
  model's words: plain text in a box that says so, and no address in them is a link.

When the console's daemon is too old to send drafts, the panel says so and tells you
to update Agentflow, instead of saying that nothing was drafted.

The draft view shows the same report in the draft's result.
[Reports view design](docs/design/ui/ai-report.md)

**History** and **Usage**, at the end of the same page, show what Agentflow kept and
what the sessions used. Both update over the event stream and send nothing.

- History lists this repository's ended sessions and drafts, newest first. You filter
  them by kind, harness and how they ended, and **Find** looks through the ID, the
  harness, the branch and the start of the prompt. It does not search what a session
  said: the panel shows `agentflow ai history --grep "TEXT"` to copy. A session the
  page still lists opens in the stream view; any other shows
  `agentflow ai status SESSION` to copy.
- The page resumes nothing and deletes nothing. A session that can be resumed shows
  `agentflow ai resume SESSION "PROMPT"` to copy; any other says why it cannot.
- Usage is a table for each feature and harness: the sessions, how many did not end
  well, the time and the cost. Cost is what the harness reported, for each currency:
  as reported, may count resumed sessions twice. Agentflow enforces no cost.
- The Timeline shows, on the operation that started a session, how long it ran, its
  context use (what the harness last reported of its context window, not tokens spent)
  and its reported cost.

A harness's name, a branch and a prompt are shown as plain text, and no address in them
is a link.
[History and usage views design](docs/design/ui/ai-history.md)

The **Flow** and **Files** pages edit the repository's registered files (the
repository settings, provider definitions, release units, the flow map, task
templates). **Flow** draws the delivery flow from them: select a step, a
provider or a branch to edit its fields. **Files** lists every file, with a
field for each value and the file's source beside it. A field states its
value's configuration-policy rule: a locked value cannot be edited, an allow
list limits the choices, and an append-only list or a required pattern is
named. Edits are staged in the browser. **Save** previews one file's change
and publishes it through a GitHub pull request or to the default branch.
`agentflow ui --screen configuration` opens the flow editor. The overview
also brings together local changes, open PRs and pending Agent Commander
questions for this worktree. The console uses the agentflow design system. The
**Appearance** control follows your system theme or selects light or dark mode.
[Repository console guide](docs/repository-console.md)

There is one console, served at each worktree's console address, such as
`http://agentflow.localhost/w/agentflow/`. Its screens are Overview, Settings
(with Providers and Autonomy as groups), Plugins, Harnesses, AI sessions and
the flow editor: `agentflow ui --screen NAME` and `agentflow_ui_open` open
`overview`, `settings`, `providers`, `autonomy`, `plugins`, `harnesses`, `ai`
or `configuration`. Another name opens Overview with a note. Agent Commander
can navigate an attached tab to a requested screen. The console is desktop
only: use a window at least 1280 pixels wide. The former address `next/` under
a worktree's address redirects to the worktree's address.
[The console](docs/repository-console.md#the-console)

The console's side panel (Inspector, Assistant) and bottom panel (Changes, Checks, Events
and the rest) keep a strip of tabs on their edge. A pinned panel sits beside the page; an
unpinned one opens over the page from its tab and closes when you click away or press
`Esc`. Pin, tab and size stay as you left them after a reload.
[Docks design](docs/design/ui/docks.md)

The side panel's **Assistant** tab (rail button or `A`) is a chat with a Claude Agent. The daemon hosts one
long-lived ACP session of the harness `claude-acp` for the chat, on any branch (in a task worktree or
in your main checkout), and streams it to the panel. Sending a message is the confirmation: there is
no card to approve. A line under the title says where it runs and follows the branch. Its writes and
commands still ask you like any session's, and in your main checkout every one asks, whatever your
settings say. It remembers the conversation across messages, reloads and branch switches (a branch
change is noted to it), and a session that ended is continued by the next message. Closing the panel
does not cancel it.
Answers stream in at a steady pace and are drawn as markdown (lists, tables, links, code blocks with a
Copy button), never as HTML. The conversation follows the stream until you scroll up; **Jump to latest**
goes back, and **Stop** cancels the turn.
It stores no API key and sends nothing but what the harness itself sends. It has no MCP
tool or command of its own: it is the console's way of running `agentflow ai run`.
[The Assistant](docs/ai-sessions.md#the-consoles-assistant)

From a connected chat, ask “Show which rule governs
local commits here” or “Set my local commits to automatic and show me the change
before saving.” You can also edit provider settings, repository ceilings and the
other editable files in the console inventory. Agentflow returns the proposed
change for review before saving personal preferences or publishing a repository
change. [Configure Agentflow from chat](docs/repository-console.md#configure-agentflow-from-chat)

PR readiness requires a Jira key in the branch name by default. With
`commit.require_key: false` in `.agentflow/config.yml`, a keyless branch can pass
readiness if its other checks pass. To open a PR from that branch, supply a
conventional title with `agentflow pr --title "feat: add quota"` or the
`agentflow_pr_open` tool's `title` input.

### Settings with no section of their own

Each has a control on the **Settings** page. Repository keys go in
`.agentflow/config.yml`, personal keys in `~/.agentflow/config.yml`.

| Key | Layer | What it does |
| --- | --- | --- |
| `commit.types` | repository | The commit types allowed. Default: those in the [commit convention](#commit-convention) |
| `commit.ai_trailer` | repository | `false` (default) strips known AI co-author trailers; `true` keeps them |
| `commit.breaking_paths` | repository | Path patterns (`**` allowed) whose change makes agentflow suggest `!` and a `BREAKING CHANGE` footer |
| `policy.test_cmd`, `policy.lint_cmd` | repository | Commands the readiness check runs with `sh` when you ask (`agentflow pr --run`), 15 minutes each |
| `flow_map` | repository | The Jira flow map: a file in the repository, or `owner/repo@ref:path`. Default `Helms-AI/agentflow@v0:flow-map.yml` |
| `update.track`, `update.channel` | repository | The major version to follow, and `stable` (default) or `beta` |
| `update.pin`, `update.check_every` | repository | A fixed version, for incidents only; how often to check (default `6h`) |
| `update.auto` | personal | `false` turns automatic update checks off |
| `jira.site`, `jira.projects`, `confluence.site` | repository | The older form of the Jira and Confluence settings, still read when that provider is selected. `confluence.site` defaults to `jira.site` |
| `atlassian.email` | personal | Stored but not read today: `agentflow login` takes `--email`, else git's `user.email` |
| `ai.permissions.ask`, `ai.permissions.deny` | repository | Worktree-relative path patterns whose AI session requests always ask a person, or are always denied |
| `ai.sessions.unasked` | personal | What happens when a harness acts inside the worktree without asking: `warn` (default) records it, `cancel` stops the session. Outside the worktree the session is always cancelled |
| `boundary.allow`, `boundary.fetch_is_read` | personal (account's own `~/.agentflow` only) | Deliberate exceptions to the [repository boundary](docs/repo-boundary.md#deliberate-exceptions-boundaryallow): let sessions in one repository also change another, for listed action classes (`local`, `remote`, `release`) until an expiry date. The target's own committed policy still decides merges and protected branches. Off by default |
| `commit.authors` | personal (account's own `~/.agentflow` only) | The name and e-mail commits must use per repository (`match: owner/*`), and `forbid_emails` patterns they must never use. The `commit-msg` hook refuses a commit that does not match and prints the fix; `agentflow commit` uses the identity. GitHub squash merges take the author from the merging account, which no local hook sets |
| `worktree.checkout_patterns` | personal | Where `agentflow delegate` looks for a repository's primary checkout after `worktree.checkouts` (which also takes `owner/name` keys): patterns with `{owner}` and `{name}`, default `~/GitHub/{name}`. When none matches, it finds a checkout by its `origin` and prints the `worktree.checkouts` line to add |

### Draft a commit, PR or criteria check with `--ai`

Once you set a harness for the feature ([Draft with AI](#draft-with-ai)), one command
drafts the text and then uses it. It is for you, at a terminal. As with `ai draft`,
agentflow first shows what it would send and asks, unless you set `ai.draft` to `auto`.

| Command | What it sends to your harness | After the draft |
| --- | --- | --- |
| `agentflow commit --ai [--path P]` | the diff `commit` would record, its file list, the commit rules, the task's title and recent subjects | asks "Use this draft?", then confirms the commit as usual |
| `agentflow pr --ai` | the branch's commit messages and diff against its base, the task, its criteria, the title rules and the default PR body | asks, then opens the PR as `pr` does |
| `agentflow ac --ai [KEY]` | the criteria, the branch's diff, the staged diff and the commit messages | asks before each tick; never posts to the task |

- `commit --ai --prepare` and `pr --ai --prepare` only prepare the commit or PR, so
  they do not ask "Use this draft?".
- `--ai` takes no `--yes` and no text of its own. `pr --ai` keeps `--draft`,
  `--reviewer`, `--label` and `--run`.
- Agents are refused (`needs_person`). They call `ai draft` or `agentflow_ai_draft`
  and pass the candidate's fields to the usual command.
- In the primary checkout, `--ai` is refused (`primary_checkout`), with the feature on
  or off. Draft in a task worktree (`agentflow start <task> --worktree`).
- Secret files such as `.env` are left out of these diffs, whatever your git diff
  settings. A change that moves one, or deletes one, also sends no content of the
  file it moved to or the files it adds.
- Commit authors and `...-by:` trailers are not sent.
- `pr` also sends the default PR body, built from your PR template. A template that
  links out of the repository or to a secret file is not read.
- With Jira, the link to the issue is not sent. agentflow puts it back at the top
  of the drafted body.

### Control agent approvals

To allow local commits while keeping other writes under review, add this to your
personal `~/.agentflow/config.yml` (or `$AGENTFLOW_HOME/config.yml`). Keep
`AGENTFLOW_HOME` outside every repository: agentflow ignores a home inside one (see
[Security and governance](#security-and-governance)). `config.yml` itself may link into
a dotfiles checkout.

```yaml
autonomy:
  local: confirm
  remote: confirm
  actions:
    commit: auto
approval_window: 15m
```

Or set the same values from the terminal, previewing first:

```sh
agentflow config set --dry-run autonomy.actions.commit=auto approval_window=15m
agentflow config set autonomy.actions.commit=auto approval_window=15m
```

When `AGENTFLOW_HOME` points somewhere else, the confirmations of `agentflow ai`
commands (`ai run`, `ai review` and the rest) expire within your own
`~/.agentflow` `approval_window` (5 minutes when it sets none) if that is shorter,
and within 1 minute if agentflow cannot find your account or read that folder.

`config set` saves every edit together or none of them, and always asks for
confirmation, even under `auto` (action `console.settings`). A save that
changes `autonomy.*` or `approval_window`, or loosens policy, also answers to
`console.autonomy`, so `console.autonomy: suggest` still holds. The summary lists
edits that loosen policy first. Personal edits apply at once. Repository edits
(`repo:` IDs, such as `repo:policy.max_autonomy.local`) open a draft pull request
by default; `--mode direct` applies them to the default branch through the same
publication flow, and `--mode worktree` writes `.agentflow/config.yml` in this
worktree for you to commit (refused on a protected branch). `agentflow config
undo` reverses the last save, and a second undo redoes it. See
[Change settings as one save](docs/repository-console.md#change-settings-as-one-save).

The two classes default to `confirm`. A named action overrides your class
preference for that operation. The repository's `.agentflow/config.yml` sets
ceilings independently.

```yaml
policy:
  max_autonomy:
    local: auto
    remote: confirm
    actions:
      review_reply: suggest
  max_approval_window: 20m
```

A repo action ceiling can tighten its class ceiling. `suggest` returns commands
for you to run, `confirm` requires your approval, and `auto` lets Agentflow carry
out an authorized operation. Task creation requires confirmation by default.
`policy.allow_auto_ticket_create: true` lets a GitHub.com repository opt in to
automatic creation in its own GitHub Issues. The setting defaults to off. Both
the checkout and the current default-branch commit must opt in. The GitHub
identity creating the issue needs repository write access, and the effective
remote policy must allow automatic writes. Jira, Asana and file-backed
tasks still require confirmation. Release publication and other writes with
mandatory review still require confirmation when set to `auto`.
This repository's `develop` policy opts in; the default branch must also opt in
before automatic creation is available here.
When a noninteractive creation needs confirmation, the CLI prints a preview
and asks for `--yes`; it does not acquire an approval prompt.
[Issue creation policy](docs/operations.md#automatic-issue-creation)

The default review window is five minutes. Configured windows accept one minute
through one hour, subject to the repo maximum.

In `agentflow ui`, open **Autonomy** to edit your personal levels and, under
**Repository policy**, the repository ceilings, on the Settings page. Select
**Inherit** to remove an override. Run `agentflow policy explain commit` in the
affected checkout to see which setting wins. Run `agentflow policy explain` to see the supported actions. A running
Agentflow MCP server reloads the configuration after you edit it (see
[MCP configuration reload](docs/events.md#mcp-configuration-reload)), so the next tool call uses
the new settings. Restart the AI session after you change the selected providers, which changes the
server's instructions, or to leave configuration recovery mode. Host sandbox
permissions and provider sign-in prompts are controlled by their respective clients.

Agentflow runs configured Git commit hooks, including native hooks on Windows.
It verifies the approved tree and message before Git moves the branch.

To let an agent open a draft or ready PR while keeping standalone pushes under
review, add this repository setting to `.agentflow/config.yml` on the target
repository’s default branch and bring that change into your checkout. The setting
applies only to pull requests into that default branch. When `worktree.base` names
another branch, every pull request asks for confirmation.

```yaml
policy:
  max_autonomy:
    remote: confirm
  allow_auto_pr_publication: true
```

In your personal configuration, choose which kinds of PR may open automatically.

```yaml
autonomy:
  remote: confirm
  actions:
    push: auto
    pr_open_draft: auto
    pr_open: auto
```

With these settings, Agentflow can push the exact feature-branch revision and open
the PR in one operation. Adding reviewers or labels also writes to GitHub and
uses the usual remote ceiling. A standalone push, promoting an existing draft, and
other remote writes still require review. To require review for ready PRs, set
`pr_open: confirm`. The opt-in defaults to off. Personal preferences, explicit
per-action ceilings and a repository-wide `suggest` ceiling can still require
review or manual execution. [PR publication examples](docs/operations.md#pr-publication-and-its-branch-push)

The table above gives the terminal commands for the same day-to-day operations.
When a provider write needs confirmation, the CLI shows the approval summary. Pass
`--yes` to accept it. For supported writes through a connected Codex provider, put
`--native-client codex` before the command. See [provider routing and examples](docs/providers.md).

### Add plugins

A plugin adds behaviour to agentflow: it reacts to events, adds notes to the timeline
and can deny operations you choose to block. It is either YAML rules, which run no
code of their own, or a program that you build first. Plugins belong to you, not to a
repository, and run in the repository console.

```text
agentflow plugin add examples/plugins/ci-notify    # shows every permission, then asks (--yes: does not ask)
agentflow config set plugins.ci-notify.enabled=true
```

`plugin add` reads a local directory or YAML file and never downloads or builds
anything. It shows the plugin's permissions and hash under every approval setting,
installs the plugin turned off, and checks the installed files against their hash
before each start.

**Turn on a plugin that adds an AI harness yourself.** Agentflow refuses it
(`needs_person`) from agent sessions and AI sessions, in every agentflow home. The
same holds for a plugin that is neither installed nor built in, and for any plugin
while the plugin registry cannot be read.
[Harnesses](docs/harnesses.md#only-a-person-turns-on-a-plugin-that-adds-a-harness)

**An agent session can add, remove and approve plugins.** Agentflow no longer
refuses `plugin add`, `plugin remove` and `plugin approve` from agent sessions and
non-interactive shells, and its Claude Code hook no longer blocks them, so a Claude
Code or Codex session can build a plugin and install it. Each command, and each of
the tools `agentflow_plugin_add`, `agentflow_plugin_remove` and
`agentflow_plugin_approve`, still takes two steps: a summary first, then the change,
tied to the files in the summary. `--yes` skips the question, never the summary. A
plugin that an agent installs and turns on runs as you, so ask for this only when
you accept that.
[Agent sessions and plugins](docs/plugins.md#agent-sessions-can-add-remove-and-approve-plugins)

Turning a plugin on is a loosening
change in the Save review, and so is turning off a plugin that has a permission
rule. A repository can turn a plugin off for itself with
`plugins.disabled`, and can never install or turn one on.

A plugin's write, such as a `notify`, always waits for an approval, even under `auto`.
`agentflow plugin approve OP_ID` shows the plugin, the command, when the request
expires and, in full, what the command will do (for `notify` the message and where
it goes, for `comment` the ticket and the whole body), then asks. It refuses a
request that does not store that summary. After you answer `y`, the console runs the
write once, by itself, and its result appears on the timeline. `--decline` cancels
it instead. Run it in the repository the plugin acted on, before the request
expires, while the console that held it is still running: after a restart, approving
is refused (`daemon_restarted`) and the request is cancelled. While your personal
`config.yml` cannot be read, no plugin starts and no plugin write runs, approved or not,
until it reads again. A console you stop waits up to 10 seconds for a write that is already running.
Upgrading a plugin that is turned on names each harness the new version adds or changes,
which is available at once. **A program plugin runs as you and is not sandboxed: add only
plugins you trust.** [Plugins](docs/plugins.md) explains the commands, the
permissions and how to write your own, and `examples/plugins/` has two samples.

### Detect AI harnesses

A harness is an AI coding agent that speaks the Agent Client Protocol (ACP), or an
ACP adapter for one. Agentflow finds the ones on your PATH and says what to do
about each. Detection never installs one and never starts a session; `ai run` below starts one only after you confirm.
When one is missing and the ACP registry names its package, you install it with one press or one command.

```text
agentflow ai harnesses            # state and fix of each harness found
agentflow ai harnesses --probe    # also confirm that each one speaks ACP
agentflow ai doctor               # checks with fixes; exits 1 when one fails
agentflow ai harnesses fix ID     # install or update one, after you confirm
```

States are `native`, `adapter_installed`, `adapter_available` (the CLI is there,
its ACP adapter is not), `needs_auth`, `incompatible` and, with `--all`,
`not_installed`. Agentflow shows fix commands and runs one only when you ask.

**Install a harness.** When a harness or its ACP adapter is missing or too old and
the registry names an npm or uv package for it, its card on the Harnesses page has an
**Install** (or **Update**) button, and `agentflow ai harnesses fix ID` does the same
in a terminal. Both show the exact command first and run it only after you confirm.
The console shows the output as it arrives, in a dialog you can hide, and you can stop
the install. Agentflow installs the version pinned in its copy of the registry into
its own folder (`~/.agentflow/tools`), not into your global packages, so it needs no
administrator rights, and then probes the harness. Only you can start an install: an
AI agent is refused, there is no MCP tool for it, and the page never runs a command
that it did not show you. It needs `npm` and `node` (or `uv`) on your PATH and is not
offered on Windows. Binary downloads, and harnesses a plugin or your overrides define, are still yours to do, and the fix says why. When an install ends with the harness needing a sign-in, the dialog offers it next.

**Sign in to a harness.** When a harness needs you to sign in, its card has **Sign in**,
and so does each terminal method the harness advertised, and `agentflow ai harnesses fix
ID --sign-in [--method M]` does the same in a terminal. It runs the command the card
shows (for Claude Code and Codex, their own login command), with the same dialog, stop
button and confirmation as an install. Agentflow cannot type into the command: it
closes the command's input, so one that asks you a question fails and tells you to run
it in your own terminal, where **Copy** still gives you the line. If the command prints
a page to open, the dialog links it. When it ends, agentflow asks the harness whether
you are signed in and reports that answer, not the command's exit code; where it has no
sign-in check it says it cannot tell. The output may hold a one-time link or code, so
it is cleared once the sign-in worked and never goes into events or logs.

Each harness from the ACP registry shows its own mark on its card. The icons come
with agentflow's pinned copy of the registry, are checked to be plain drawings, and
are never fetched while agentflow runs. They are the trademarks of their owners and
only identify each harness.

A probe runs an installed harness's version command, sends one ACP `initialize`
request and, for Claude Code and Codex, runs their sign-in status command. Probes
are on by default. Turn off `ai.harnesses.auto_probe` and only you can ask for one:
you, in a terminal outside an AI agent, or with the console's Probe button. Turn
off `ai.harnesses.sign_in_check` and no sign-in status command runs for anyone (a sign-in you start yourself still runs). A harness
that a plugin added runs only when you probe it by name; `ai harnesses` and its card
show the version command and the command that probe runs. Package runners,
interpreters and shells are never run, also with a version in the name (`python3.12`).
`ai.harnesses.disabled` lists the harnesses agentflow ignores, and only you can take
one off it: in Settings, or with `config set` or `config undo` in your own terminal.
In every agentflow home outside a fixed temporary folder (`/tmp`, `/var/folders`,
`AppData\Local\Temp`), only you can also add, change or remove a harness in
`ai.harnesses.overrides`. An agent may change a display name, or offer a new harness
that stays off until you switch it on. A plugin's harness may not run `ssh`,
`docker`, `podman`, `kubectl`, `git`, `make` or `rsync` (that list holds only these
seven; another remote or container tool is not on it). A program found under a
common registry name (`goose`, `nova`, `bob`, `muse`, `cortex`, `cline`) is started
only when its version matches the pinned registry entry, or when your own override
names its command.
[AI harnesses](docs/harnesses.md) explains the states, the checks and the
overrides. Adding or removing an override, or changing anything in it but `name` and
`base_name`, is a loosening change, because it can change what agentflow runs: the Save
review marks it, and your `console.autonomy` rule applies to it.

#### Share a harness

```text
agentflow ai harnesses export my-agent > my-agent.yml   # your definition, with no sign-in field
agentflow ai harnesses add my-agent.yml --dry-run       # what it would add; writes nothing
agentflow ai harnesses add my-agent.yml                 # asks, then adds it switched off
```

A shared file chooses a program on your PATH and its arguments, so read them before you
add it. The file follows the rules of a plugin's harness, may set no sign-in or
credential field and needs an ID you do not have yet. The harness starts switched off,
and only you switch it on. [Share a harness](docs/harnesses.md#share-a-harness)
explains the file and the refusals.

### Run an AI session

`ai run` runs one prompt through a ready harness, in the task worktree you run it
from. No flag or tool input chooses another directory or repository, and it
refuses in the primary checkout: start a task worktree first
(`agentflow start <task> --worktree`).

```text
agentflow ai run --harness gemini "Add a greeting"   # asks you to confirm, then streams
agentflow ai status                                  # sessions and waiting requests
agentflow ai status SESSION --follow                 # a detached session's transcript
agentflow ai respond SESSION ASK --allow             # only you, in your own terminal
agentflow ai send SESSION "Now add a test"           # a follow-up turn on the same session
agentflow ai resume SESSION "Carry on"               # continue an ended session
agentflow ai history --grep "greeting"               # find an ended session
agentflow ai usage                                   # time and reported cost, last 30 days
agentflow ai cancel SESSION
```

`ai run` always shows a summary first: the harness, the worktree, the names of the
environment variables passed, agentflow's read-only MCP tools, the limits, the
control files that changed, and the prompt. Every file and command request the
harness sends agentflow is checked: the never-list, the worktree boundary, your
`ai.permissions.rules`, then your autonomy policy, and denied when nothing allows
it. Control-file writes and secret-file reads always ask you, also through a link
or, on macOS and Windows, a spelling the file system could read as another name (any
non-ASCII name except one of plain Latin letters such as `café.md`); a command that sets its own
environment variables always asks and shows each value. In a terminal, agentflow
wraps a long request itself and starts every row it adds with `more+ `, `old+ ` or
`new+ `. A request can be allowed from the command line only when it prints to the
terminal you type at, not into a file or a pipe; on Windows it need only print to a
terminal
([how a long line is shown](docs/ai-sessions.md#how-a-long-line-is-shown)). `ai status`, `ai respond`
and `ai cancel` see only the sessions of the repository you run them in. When
`AGENTFLOW_HOME` points somewhere else, your own `~/.agentflow` settings still hold
and can only make a session stricter: their shorter `keep_days`, `keep_transcripts`
off and their `ai.sessions.modes` win, so sessions and transcripts can be deleted
sooner. An agent can start a
session (turn off `ai.sessions.agent_start` to stop that), but its session asks you
for every write and command, and an agent can only reject a request, never allow
one. **Cancel session** in the console's AI panel stops a session at once;
`ai cancel` and `agentflow_ai_cancel` follow your autonomy policy. A session can
never start a session. The harness's own tools stay outside
these checks.

`ai send` queues a follow-up turn: the session runs it on the same harness after
its current turn. Between turns a session waits `idle` for up to
`ai.sessions.stay` (0 by default: it ends after its turn, as before), and takes at
most `ai.sessions.max_turns` turns (10). An agent may send only to a session an
agent started, always after confirmation. A session you started keeps your allow
rules for every turn; a turn from anyone else raises it to asking for every write
and command. Work agentflow routes into a session you started carries text others
wrote, and that text can make it write without asking where your rules allow it.
[AI sessions](docs/ai-sessions.md#follow-up-turns)

`ai resume` continues an ended `ai run` session from its own worktree and branch:
a new session asks the harness to reload the conversation (ACP `session/load`),
then runs your prompt. It always asks first and keeps the stricter ceiling of the
old session's and yours. An agent may resume only a session an agent started. A
harness that cannot load sessions is refused; agentflow never pastes a transcript
into a prompt. The harness reloads its own record, which agentflow cannot read or
check. [AI sessions](docs/ai-sessions.md#resuming-a-session)

`ai history` lists this repository's ended sessions and drafts, newest first, and
with `--grep` searches their transcripts: prompts, the agent's messages, tool
call titles and command lines. The search is plain text, never a pattern, returns
at most 50 short snippets and only reads. Agents may use it
(`agentflow_ai_history`), for this repository only; a session may not. It shows
only what retention still keeps, and nothing deletes from it.
[AI sessions](docs/ai-sessions.md#session-history)

`ai usage` totals the last 30 days (`--days`, at most 90) by feature and harness:
sessions, failed, time and reported cost. Failed counts sessions that ended with any code other than `end_turn` (the harness finished its turn) or `cancelled`; the answer is not judged, so an unusable draft that ended with `end_turn` is not counted.
Cost is what the harness reported, if anything: as reported, may count resumed
sessions twice, and agentflow neither checks nor limits it. It is kept for 90
days in your agentflow home, never in the audit log or an event. Agents may use
it (`agentflow_ai_usage`), for this repository only; a session may not. Once a
session ends, the timeline data of the `ai run`, `ai resume`, `ai draft` or
`ai review` operation that started or used it carries the session's time, context
use (how much of its context window was last reported, not tokens spent) and
reported cost.
[AI sessions](docs/ai-sessions.md#usage)

`delegate --harness ID` starts a session in another repository instead: in a new
worktree on a new `delegate/<id>` branch at that repository's default branch, and
only for a repository you listed in `worktree.checkouts`. It always asks first, an
agent included, and the session asks you for every write and command whatever your
rules allow. You follow and cancel it from the repository that delegated it, and
answer its requests in the other one. The worktree stays (`finish` and `sweep`
report it `protected`) until you run `agentflow ai discard ID`, which lists the
changed, untracked and ignored files (edits git status hides too) and the commits that
would be lost and asks y/N; it removes nothing if any of that changed before you
answered, or if the worktree holds or points at another repository
(`nested_repository`, `git_config`), and agents cannot run it. [Repository boundary](docs/repo-boundary.md#over-acp-an-ai-session-in-a-new-worktree-there) [AI sessions](docs/ai-sessions.md) explains the checks, the limits and
what agentflow cannot control.

### Draft with AI

`ai draft FEATURE` asks a harness to write text: `commit`, `pr`, `ticket`, `ac`,
`reply`, `standup`, `eod` or `ci`. A draft is a candidate only: agentflow never applies it, and
you run the operation with its fields through that operation's own checks. Every
feature is off until you set its harness in your personal settings:

```yaml
ai:
  features:
    commit:
      harness: claude-acp   # off when empty; pr, ticket, ac, reply, standup, eod and ci have their own
  drafts:
    max_duration: 3m        # 30s to 15m
```

```text
agentflow ai draft commit --dry-run    # the manifest: what would be sent, nothing sent
agentflow ai draft commit              # asks you to confirm, then shows the draft
```

Before anything is sent you see the manifest: the harness, each part of the context
with its size and what was left out, cut or redacted, the prompt's size and hash, and
what is never sent. The context is filtered first, and a draft with a secret still in
it is refused. The harness runs in an empty folder with no agentflow tools, every file,
terminal and permission request is denied, and any other tool call ends the draft. An
agent's draft always needs your confirmation, and an agent's `--yes` does not give it.
`--ai` on `commit`, `pr`, `ac`, `task create` and `review reply` is for a person at a
terminal.

**Standup and end-of-day drafts read this repository only.**

- `ai draft standup` summarizes your work here since the last working day: your commits
  on local branches, the pull requests of `origin` you opened or reviewed (when it is on
  GitHub), and the tasks named by those commits and the branch name. The result is text;
  nothing is posted.
- `ai draft eod` writes one note for each task with commits since local midnight. Its
  candidate is the input of `eod post`, so it needs the Jira task provider
  (`eod_unsupported` otherwise).
- `--since 48h` (`since_hours` for the MCP tools) changes the window of both.
- `agentflow standup` is unchanged: it reads every repository and sends nothing to a
  model. [What each draft sends](docs/ai-drafts.md#standup-and-end-of-day-drafts)

**CI triage reads only HEAD's checks on `origin`.** `ai draft ci` explains why the
failed GitHub checks of HEAD's exact commit failed: their output and annotations and the
branch's changes, all as filtered data. It needs a GitHub remote named `origin` and HEAD
pushed there (`no_github`, `not_pushed` otherwise); no request is made without one.

- The end of each failed GitHub Actions job's log (32 KiB, at most three) is sent only
  with `ai.features.ci.logs: true` in your settings, and in your own agentflow home's
  when `AGENTFLOW_HOME` names another. Off by default. With a `gh` login, `gh run view
  --log-failed` reads it, and gh may keep downloaded run logs on this machine; agentflow
  does not control that.
- CI output is written by others (a branch, its dependencies, someone else's pull
  request) and can try to steer the session that fixes it. agentflow itself writes
  nothing: an agent's `ai work ci` gives it the fix to make in its own worktree, and your
  own `ai draft ci` with an agentflow session active here goes to that session as its
  next turn, under its own rules. With no session active it starts a new session that
  asks before every write and command, your allow rules included.
  [CI triage](docs/ai-ci.md)

Drafts run only in a task worktree. In the primary checkout, `ai draft`, every `--ai`,
`agentflow_ai_draft`, `ai work`, `ai review`, `agentflow_ai_review` and the console's
Draft are refused (`primary_checkout`),
with the feature on or off; start a task worktree first
(`agentflow start <task> --worktree`). `ai status` still works there.

**Where a draft runs.** agentflow decides from who asks and whether an agentflow
session is active in the worktree, never from the request's text:

| Who asks | An `ai run` session is active in the worktree | None is active |
| --- | --- | --- |
| You, at a terminal or in the console | the draft runs as that session's next turn; agentflow waits for it and shows it as usual | a fresh draft session that cannot write, as before |
| An agent, with `agentflow_ai_draft` | a fresh draft session | a fresh draft session |
| An agent, with `agentflow_ai_work` | nothing starts: the agent gets the work and writes the text itself | the same |

The confirmation shows where the draft runs and why (`route`). **A session you started
keeps your allow rules for that turn.** The diff, task and review text in the draft were
written by others and can make that session write files or run commands your rules
allow, without asking, so agentflow always asks before it sends a draft or review
findings to such a session, even under `auto`. A session an agent started still asks. A delegated or compare
session never takes a draft; a fresh draft session writes it.

`agentflow ai work FEATURE` (and `agentflow_ai_work`) takes the `ai draft` inputs and
returns a package: the instructions, each context part after the same filters and
secret refusal as a draft, the targets, the shape of the answer and the tool to call
with the text. It is a read: no harness, no session, no confirmation. In an agent's own
session agentflow's permission checks do not apply, and the parts are data written by
others.

[AI drafts](docs/ai-drafts.md) explains the manifest, the filters, the limits and the
answer rules.

### Compare harnesses

`ai compare` runs one prompt on two to four harnesses. Each runs as an `ai run`
session in its own new worktree and branch, `compare/<id>/<harness>`, under your
personal `worktree.root` (default `~/.worktrees`), starting at the HEAD of the
worktree you run it from. Uncommitted changes there are not carried, and the
summary lists them.

```text
agentflow ai compare --harness claude-acp --harness gemini "Add a greeting"   # asks you, waits, then tests
agentflow ai compare status ID      # each run's end code, files, diffstat, diff and test
agentflow ai compare test ID        # only you, in your own terminal
agentflow ai cancel ID              # cancels every running run
agentflow ai discard ID             # only you: lists what is lost, then removes the worktrees
```

The summary lists every harness, each worktree with its exact git command, and the
test command. All runs start or none does, and a compare of 3 or 4 harnesses needs
`ai.sessions.max_running` raised from 2. Worktrees are created so that no hook,
filter or other configured program runs. The test command comes only from your own
settings and runs without a shell:

```yaml
ai:
  compare:
    test_command: make check   # no shell characters, quotes or backslashes
    test_timeout: 10m          # 1m to 1h, per worktree
```

Tests run only for you: after a foreground `ai compare` at your terminal, or later
with `ai compare test`. An agent can start a compare, always with your confirmation,
but its compare never runs tests. Nothing removes a compare's worktrees except your
`ai discard`. [AI compares](docs/ai-compare.md) explains the worktrees, the tests and
what is kept.

### Get a second opinion

`ai review --with H` asks a harness for findings on the branch's changes: the
committed changes against the branch's base and the staged changes, with the changed
files, the commits and the task's title. Untracked files are not sent. Each finding has
a severity, a title, an optional detail, and the changed file and line it is about. The
findings are shown and never posted: no comment, no review and no check. Review is off
until you list the harnesses it may ask, in your personal settings:

```yaml
ai:
  features:
    review:
      harnesses: [codex-acp]   # off when empty; at most 8
```

```text
agentflow ai review --with codex-acp --dry-run   # the manifest: what would be sent, nothing sent
agentflow ai review --with codex-acp             # asks you to confirm, then shows the findings
```

A review is a draft with findings in place of candidates. It sends the same filtered
context as `ai draft` does and shows the same manifest before anything is sent, and the
harness runs the same way: in an empty folder, with every request denied. A harness you
did not list is refused (`review_off` when the list is empty, `review_harness_off`
otherwise), and so is one your account's own home does not list when `AGENTFLOW_HOME`
points somewhere else (`feature_off_account`). An agent's review always needs your
confirmation, and an agent's `--yes` does not give it. `ai draft review` is refused:
only `ai review` names a harness. The console shows finished reviews but cannot ask
for one. With `--send` (you, at a terminal), agentflow then sends the findings to the
`ai run` session active in the worktree as its next turn, through `ai send` and its
confirmation; the reviewer stays a separate harness, and nothing is sent when no session
is active.
[AI drafts](docs/ai-drafts.md#second-opinions) has the details.

## Commit convention

```
<type>(<JIRA-KEY>[,<KEY>])[!]: <imperative summary> [#verb]

[body: why the change was needed]

[BREAKING CHANGE: what breaks and how to migrate]
[Refs: PLAT-456]
[Agentflow: skip]
```

- `type`: `feat fix perf refactor docs test build ci chore revert`
- `#start #review #qa #done #block` select ticket transitions from `flow-map.yml`. Jira Smart
  Commits still handle `#comment` and `#time`
- `feat` → minor, `fix`/`perf` → patch, `!` or `BREAKING CHANGE:` → major
- No AI attribution trailers; agentflow strips known ones
- PR titles follow the same format and are checked as the squash commit they become
  (`<title> (#123)` ≤ 72 characters), before the PR is created and again in CI

## Versioning and releases

Every deployable asset is versioned with SemVer and shipped as a GitHub Release, which is
the system of record for what runs in production.

- **Automatic.** Each merge to the default branch with `feat`, `fix` or `!` commits
  publishes a release for every changed unit, with changelog, artifacts and attestations.
- **Per deployable.** Units live in `.agentflow/releases.yml`; monorepo tags carry the unit
  (`api-v1.4.0`).
- **Branch-aware.** Other branches build prereleases: `-alpha` (GitFlow `develop`),
  `-rc` (`release/*`), `-hotfix` (`hotfix/*`), `-pr` (everything else).
- **Production takes releases.** `actions/release-guard` blocks anything but a published
  release, except an approved hotfix through the `production-hotfix` environment, which
  must end in a patch release.
- **Artifacts.** Binaries (GoReleaser), container images (`X.Y.Z`, `X.Y`, `X`, sha),
  Helm charts (OCI) and libraries (Go submodule tags, npm, PyPI, Terraform).

Full rules and examples: [docs/releases.md](docs/releases.md).

For a manual release, `agentflow release publish TAG --revision SHA --dry-run`
previews the destination and commit. Publication takes an explicit full commit
SHA and confirmation under the remote autonomy policy. Retry the same tag, SHA,
title and notes to reconcile the result.
[Manual release publication](docs/releases.md#publish-an-explicit-release)

## AI client support

| Layer | Claude Code | Codex CLI | Grok CLI | Cursor · Copilot · Gemini | Terminal |
| --- | --- | --- | --- | --- | --- |
| Tools | Plugin MCP | MCP | MCP | MCP | CLI |
| Instructions | Plugin skill | `AGENTS.md` | Instructions file | `AGENTS.md` / rules | – |
| Commands | `/agentflow:*` skills | Custom prompts | Where supported | Where supported | Subcommands |
| Hooks | SessionStart, PreToolUse, Stop | git hooks | git hooks | git hooks | git hooks |

Enforcement is identical everywhere: the `commit-msg` hook locally and the PR `key-check` (same rules, same `.agentflow/config.yml`) in
CI.

The Claude Code plugin has a skill for every CLI command: `/agentflow:init`, `remove`,
`install`, `setup`, `config`, `login`, `logout`, `doctor`, `work`, `start`, `context`, `ac`, `scope`,
`comment`, `collisions`, `commit`, `preview`, `transition`, `pr`, `review`, `status`, `standup`, `events`,
`eod`, `docs`, `adr`, `release`, `update`, `version`, `finish`, `sweep`, `delegate`, `worktree`, `ai` and `promote`
(which describes the developer command and the opt-in approval workflow). The plugin's `bin/agentflow` is on Claude's PATH and installs the latest verified
release on first use, so the skills work in repos agentflow has not set up yet. Skills that
change the repo or your credentials (`init`, `remove`, `install`, `login`, `logout`,
`update`) run only when you invoke them. Install directly from the Agentflow repository:

```sh
claude plugin marketplace add Helms-AI/agentflow
claude plugin install agentflow@agentflow
```

Use `/agentflow:manager install`, `update` or `remove` for a project. Update
resolves GitHub's latest stable release, verifies it, and refreshes the project's
workflow pins. The CLI equivalent is `agentflow update --latest-stable` followed
by `agentflow pin` through the updated launcher. Project pins and major-version
restrictions are reported for review. Other clients have their own installation
commands and capabilities. [Client installation guide](docs/client-plugins.md).

The same marketplace offers a second plugin, `design-system`, with a skill for building React
interfaces with the agentflow design packages. In Claude Code, run
`claude plugin install design-system@agentflow`.
[Install the design system plugin](docs/client-plugins.md#install-the-design-system-plugin).

### Reinstall plugins after the marketplace rename

The marketplace was renamed from `nscale` to `agentflow`. A plugin installed from the old
name gets no more updates, so remove it and install it again.

Claude Code:

```sh
claude plugin uninstall agentflow@nscale
claude plugin marketplace remove nscale
claude plugin marketplace add Helms-AI/agentflow
claude plugin install agentflow@agentflow
```

Codex:

```sh
codex plugin remove agentflow@nscale
codex plugin marketplace remove nscale
codex plugin marketplace add Helms-AI/agentflow
codex plugin add agentflow@agentflow
```

In Cursor, VS Code and Copilot, remove the plugin and the marketplace in the client's plugin
manager, then add them again.

In each repository set up for Claude Code, delete `extraKnownMarketplaces.nscale` and
`enabledPlugins."agentflow@nscale"` from `.claude/settings.json`, then run
`agentflow install --client claude`. `agentflow remove` still undoes old entries that name
`ryanhelms/agentflow`; delete older ones by hand.

## Security and governance

- **Identity.** Writes use each developer's own Atlassian and GitHub credentials. GitHub
  Wiki uses Git's configured credentials. CI uses a scoped service account.
- **Release integrity.** agentflow installs only builds whose SHA-256 and GitHub build
  attestation both verify, and the attestation must come from agentflow's release workflow
  (`gh attestation verify --repo Helms-AI/agentflow --signer-workflow Helms-AI/agentflow/.github/workflows/release.yml`).
  The caller workflow gives each job only the secrets and permissions it uses.
- **Untrusted content.** Ticket, page and review text reaches agents as labelled reference
  data; remote writes derived from it always need confirmation.
- **Never list.** At every autonomy level agentflow refuses force-pushes, pushes to protected
  branches, PR merges, remote branch deletes and acting as another user. Its Claude Code
  hook also blocks agents from running `agentflow plugin add`, `remove` or `approve`, in
  `--convention-only` mode too. With
  `policy.coordinator_merge: true`, an agent may run `gh pr merge` for a PR whose base is not
  `main` or `master`, as one plain command; other spellings of a merge, such as
  `gh -R OWNER/NAME pr merge`, a second command on another line or `gh api`, are refused.
  `agentflow finish` and `sweep` keep a branch that holds commits the merged PR did not
  include. `agentflow init` also installs a `pre-push` hook that blocks pushes to
  `policy.protected_branches` and a `pre-commit` hook that refuses commits in the primary
  checkout, except a merge commit on an integration branch other than `main` or `master`
  under `policy.coordinator_merge`. The pre-bash hook reads policy and commit rules from
  the folder the command runs in (its working folder, then a leading `cd DIR &&`), the
  same folder the repository boundary checks, so a raw `git commit` and `agentflow commit`
  apply the same rules. [Task worktrees](docs/worktrees.md)
- **Repository boundary.** A session changes only the repository it runs in. The pre-bash
  hook refuses `gh -R`/`--repo`, `GH_REPO`, PR URLs, `gh api repos/...` writes, `git -C`,
  `--git-dir`, `cd DIR && git ...` and `cd DIR && agentflow ai cancel ...` that change
  another repository, in every mode, also behind prefixes such as `sudo -u x` or
  `nice -n 5`; reads stay allowed. A line too long or too deeply nested to read in linear
  time is refused. The session-start hook exports `AGENTFLOW_SESSION_REPO`, and the
  `pre-commit` and `pre-push` hooks refuse commits and pushes from another repository's
  session. `policy.coordinator_merge` looks up the base in the PR's own repository.
  Nothing crosses by default. An owner can allow it deliberately with `boundary.allow`
  in the account's own `~/.agentflow/config.yml` (never a repository's configuration or
  `AGENTFLOW_HOME`): per home and target, per action class, with an expiry date. The
  target's never-list, protected branches and `coordinator_merge` are then read from the
  configuration committed on its default branch, in every mode; repository
  administration, `--admin` and API merges stay refused; every crossing is written to
  `~/.agentflow/audit.log`. `agentflow context` and `agentflow policy explain boundary`
  show the active allowances, and each refusal names the entry that would allow it.
  `agentflow delegate` hands the work to a session in the other repository. When the
  Claude Code plugin finds no verified agentflow binary, refuses the installed one, or the
  installed one cannot run or fails (any exit but 0 or 2), the pre-bash hook blocks every
  shell command (exit 2) and says how to install the release in your own terminal; it
  never runs a command unchecked. The stop hook stays open.
  With `--harness` it starts an AI session there in a new worktree, only for a
  repository you listed; every git command it runs there uses a fixed environment and
  `-c` list, so none of that repository's hooks, filters or configured programs run.
  [Repository boundary](docs/repo-boundary.md)
- **Plugins.** A plugin is installed only from a local path, after a confirmation that
  lists every permission and that neither an approval setting nor `--yes` skips.
  Agentflow refuses `plugin add` and `plugin remove` from agent sessions and
  non-interactive shells, and its Claude Code hook blocks agents from running them.
  A process running as you could still get around this on purpose. Turning off a
  plugin with a deny rule counts as loosening. A plugin starts turned off,
  its files are checked against their hash before every start, and a repository can
  turn it off but never install or enable it. Only you can turn on a plugin that adds
  an AI harness. A plugin never holds a confirmation
  token: its writes wait for you. A program plugin gets a clean environment, which is
  not a sandbox: it runs as you. [Plugins](docs/plugins.md)
- **AI harnesses.** Agentflow starts only a harness program that you put on your PATH
  or named in your own settings; a repository cannot choose one. It skips PATH entries
  inside a repository it is working in, under `node_modules` or writable by others, and
  never runs a package runner, installer or download. A probe gets a scrubbed
  environment without tokens or keys. The sign-in status command is the exception: it
  runs with your real home folder, and agentflow keeps only its verdict, never its
  output. Who asked is set by agentflow, not by the caller's input: MCP calls count as
  an agent, and an agent can probe only while `ai.harnesses.auto_probe` is on. A
  harness a plugin defines is never probed automatically, for an agent or in a probe of
  every harness, only when you probe it by name (`--id`, or its card's **Probe now**),
  and its arguments must be plain words or flags, never a path, host or URL.
  A settings save removes an ID from `ai.harnesses.disabled` only for a person: an
  agent's `config set` or `config undo` that would is refused (`needs_person`),
  whatever token it holds. The same holds in your own `~/.agentflow` or `~/.devflow` for adding,
  changing or removing a harness in `ai.harnesses.overrides`; an agent may only change
  display names, or add a new ID that the same save lists as disabled, with a bare
  command name, plain arguments and no sign-in or credential field. A save that
  would leave a `config.yml` that does not load is refused for everyone.
  A shared harness file is untrusted input: `ai harnesses add` holds it to a plugin's
  rules, refuses every sign-in, credential and configuration variable field, always
  asks, and adds the harness switched off; the question says when a harness you have
  runs the same command or has the same name. An agent can answer that question itself,
  so the switch, which only you have, is the protection. `ai harnesses export` leaves
  sign-in fields out and refuses an absolute command and an argument that holds an
  absolute or `~` path or a common credential shape; it cannot find every secret.
  [AI harnesses](docs/harnesses.md)
- **AI sessions.** A session runs only in the worktree of the process that starts it,
  never in the primary checkout. It gets a listed environment without tokens, keys,
  `SSH_AUTH_SOCK`, proxy or `AGENTFLOW_*` variables; only the harness's own verified
  sign-in variables pass. Its `PATH` drops every entry inside a worktree of its own
  repository or of any repository the console serves. Every file and command request it sends agentflow goes
  through the never-list, the worktree boundary, your rules and your policy, and is
  denied when nothing allows it; paths are checked as named and as they resolve.
  Only a person allows a request, and an allow is bound
  to the request as the person saw it (its fingerprint): `agentflow_ai_respond`
  can only reject, `ai respond --allow` refuses agents and non-terminals, and the
  pre-bash hook blocks agents from running it in every mode. These stop ordinary
  agent behaviour: a program running as you that deliberately fakes a terminal and
  removes the agent variables can allow its own requests and start sessions as you,
  and the record will say a person did it. Your account's own settings hold
  whatever `AGENTFLOW_HOME` a caller sets, and the session limits count both homes. The MCP server agentflow
  passes to a harness (`agentflow mcp --session ID`) has only read-only tools, and its
  client can never write. A session cannot start a session. The harness's own tools
  are not checked: agentflow reports what it ran without asking and lists the changed
  files. [AI sessions](docs/ai-sessions.md)
- **A draft is only a candidate.** `ai draft` and `agentflow_ai_draft` never apply what
  a harness writes. Each feature is off until you route it to a harness in your
  personal settings, and a repository cannot turn one on. You confirm the manifest of
  what is sent every time an agent asks; the context is filtered and a draft with a
  secret in it is refused. The harness runs in an empty folder, gets no agentflow tools,
  and every request it sends agentflow is denied. [AI drafts](docs/ai-drafts.md)
- **A compare writes only its own worktrees.** `ai compare` creates new
  worktrees on new `compare/<id>/<harness>` branches, starts all its sessions or none,
  and keeps them until you run `ai discard`, which, like the tests, refuses a record
  naming any other worktree or branch. Its test command comes only from your own
  settings, must match your account's own settings, runs only for you at a terminal and
  only on a compare you started, without a shell, through the never-list, with a time
  limit and a process-group kill.
  Diffs and test output are sanitized, capped and stored 0600. [AI compares](docs/ai-compare.md)
- **A second opinion posts nothing.** `ai review` and `agentflow_ai_review` ask only a
  harness you listed in `ai.features.review.harnesses` (in your account's own home too,
  when `AGENTFLOW_HOME` is another home), send the same filtered context a draft does,
  and show the findings without posting them. They are refused in the primary checkout
  (`primary_checkout`), with `--dry-run` and `--send` too; `ai compare` still works
  there. Every refusal comes before anything is sent. [AI drafts](docs/ai-drafts.md#second-opinions)
- **Personal settings stay outside repositories.** The agentflow home (`AGENTFLOW_HOME`,
  `DEVFLOW_HOME`, or `~/.agentflow` under `$HOME`) holds your personal settings,
  provider definitions, approvals and plugins. A repository's environment (direnv, an
  editor or AI-client setting) can set those variables, so agentflow ignores a home that
  sits inside a git repository: any checkout, linked worktree or git directory, after
  following links and `..`, and a home whose location cannot be checked. It then uses
  `~/.agentflow` of your OS account (looked up from the account, not `$HOME`: in
  `/etc/passwd`, then through `/usr/bin/getent` by user ID for LDAP or SSSD accounts and
  names with an `@`; the launchers do the same) and prints
  a warning on stderr, also shown by the session-start hook, that names the variable
  and how to fix it. Your account's own `~/.agentflow` is always used, also when it is a
  link into a dotfiles checkout, and so is a home inside a repository whose root is
  your account's home directory. To keep settings in a separate dotfiles checkout, link
  `~/.agentflow` (or just its `config.yml`) there instead of setting `AGENTFLOW_HOME`.
  The pre-bash, commit-msg, pre-commit and pre-push hooks never read `AGENTFLOW_HOME`,
  so they enforce the same rules either way; for `boundary.allow` and `commit.authors`
  they read only your account's own `~/.agentflow/config.yml`. This check, and the cache check below, see only git
  repositories: a folder with no `.git`, such as a zip download or another version
  control tool's checkout, is not seen as a repository, so a home or cache inside it is
  used. Agentflow needs git by design.
- **The binary never comes from a repository.** The launchers, the git hooks, the
  Claude Code plugin hooks, the installers and self-update find the binary in
  `${XDG_CACHE_HOME:-~/.cache}/agentflow` (Windows: `%LOCALAPPDATA%\agentflow`). A
  repository's environment can set `HOME`, `XDG_CACHE_HOME` or `LOCALAPPDATA`, so a cache
  inside a git working tree or git directory is never used to find or install the
  binary, after following links, and neither is one that is relative, has a `.` or `..`
  folder or cannot be checked (on Windows also one that goes through a link or
  junction, or is on a drive that does not exist). Agentflow then uses your OS account's own cache (`~/.cache/agentflow` from
  the account, not `$HOME`; on Windows the account's local application data folder) and
  prints a warning on stderr. A cache folder reached through a link is used by its real
  path, and a dangling link counts as impossible to check. A `current` link that points
  into a repository is not run either, nor is a version folder that holds a `.git`; a
  version folder directly in the cache is, even when your account's home is inside
  another repository. The check reads only the file
  system, never `git`, so `GIT_DIR` and the other git variables do not change it. A cache
  inside a repository whose root is your account's home directory (a dotfiles checkout)
  is still used. Every other cache location keeps the same layout. A repository that can
  set `PATH`, or that commits its own `.agentflow/bin/agentflow` or `.githooks`, still
  runs its own code when you run those files: they are repository files. The Claude Code
  plugin's hooks and MCP server never run a repository's launcher; like the other
  plugins, they use the checked cache or the plugin's own launcher. In a repository set
  up before this change, `agentflow pin` replaces the old launchers and hooks with the
  checked ones when they are unchanged stock files. It warns about each one you changed:
  replace those by hand with the file from this release. A file whose line endings git
  converted (`core.autocrlf` on Windows) counts as changed. Don't use
  `agentflow init --force` for this: it also overwrites `.agentflow/config.yml` and the
  pinned workflow. The Claude Code and Codex plugins get the check when the plugin
  updates.
- **Audit.** Every local and remote action is logged to `~/.agentflow/audit.log`. When it
  reaches 10 MiB it is renamed to `audit.log.1`, replacing the older one, and a new
  `audit.log` starts, so old audit lines are deleted: enough audited calls, an agent's
  included, push earlier lines out of both files. The limit is fixed, with no setting. A
  link, pipe or folder at `audit.log` is never written to.
- **Change control.** `flow-map.yml` blocks need the owning team lead's approval
  ([CODEOWNERS](CODEOWNERS)); caller workflows pin agentflow to a release
  commit SHA, and each new agentflow release reaches a repo only through a reviewed
  `agentflow pin` PR. Reusable workflows resolve the setup action at their own commit.
  The directly callable `@v0` tag remains protected. Only the release workflow and repo admins can move it: the "Protect release tags"
  ruleset guards every `v*` tag ([docs/operations.md](docs/operations.md#releases)).

Report vulnerabilities as described in [SECURITY.md](SECURITY.md).

## Operations

| Task | How |
| --- | --- |
| Org secrets, optional GitHub App, Atlassian service account | [docs/operations.md](docs/operations.md) |
| Configure and replay delivery notifications from CI or `agentflow notify` | [docs/notifications.md](docs/notifications.md) |
| Rollout phases and checklists | [docs/rollout.md](docs/rollout.md) |
| Stop a bad agentflow release everywhere | Add it to `blocked` in [`policy/versions.json`](policy/versions.json); installs update or stop on their next start |
| Pause agentflow in one repo | Repository variable `AGENTFLOW_ENABLED=false` |
| Roll back the binary on a machine | `agentflow update --rollback` |

## How agentflow itself is released

This section is about the agentflow repository's own releases, not the release tooling
agentflow offers other repos.

> **`develop` integration branch.** While the ACP platform program runs
> ([docs/plans/acp-platform/](docs/plans/acp-platform/)), program PRs target `develop`,
> CI also runs on pushes to `develop`, and the coordinator merges them there. Releases
> still come only from `main`.

- **Phase-gate auto-promotion.** When a phase passes its gate, the coordinator tags the
  `develop` commit `develop-pN`. The `auto-promote` workflow
  ([.github/workflows/auto-promote.yml](.github/workflows/auto-promote.yml)) then merges
  that commit into `main` with a merge commit, `chore(release): promote develop to main
  (develop-pN)`, and dispatches the release workflow. It does nothing, and fails with an
  error, unless all of these hold:
  - the commit is on `develop`;
  - `ci` passed on a push to `develop` for exactly that commit (it waits up to 30 minutes);
  - no commit since `main` is breaking (`!` or a `BREAKING CHANGE:` footer); the owner
    promotes breaking changes by hand with `agentflow promote`;
  - `main` has nothing `develop` lacks except `chore(release): vX.Y.Z` commits and earlier
    promotion merges;
  - the commit merges into `main` without conflicts. `develop` never edits `CHANGELOG.md`,
    the README version marker or the plugin manifest versions, which only releases change.

  Try it without merging:

  ```bash
  gh workflow run auto-promote.yml -f ref=develop-p1 -f dry_run=true
  ```

  The dry run runs every check and prints the commits it would merge and the version the
  release would get. To stop auto-promotion, disable the `auto-promote` workflow in the
  Actions tab, or stop pushing `develop-p*` tags. Nothing needs deleting.

- **Single branch.** Dispatch `release.yml` on `main` to publish. Phase promotions
  dispatch it automatically. The repository variable `AGENTFLOW_AUTO_RELEASE=true`
  also enables push releases after the owner checks [signing and tag access](docs/operations.md#releases).
  Each run derives the next version from the commit types
  since the last `vX.Y.Z` tag (`bin/next-version.sh`). The release workflow generates the
  [CHANGELOG.md](CHANGELOG.md) section from those commits, commits it as
  `chore(release): vX.Y.Z`, tags it and publishes the GitHub Release with the same notes.
  A breaking change (`!` or `BREAKING CHANGE:`) is listed once, under Breaking changes,
  not again under its type. No Release PR.
- **Same commit convention as agentflow-managed repos.** Enforced locally by
  `.githooks/commit-msg` and in CI on every PR title and commit. `CHANGELOG.md` is never
  edited by hand.
- **Verified before publication.** The release workflow uploads a draft, verifies the
  published assets against the checksums and release workflow's attestations, then marks
  the release "Latest" and moves the floating major tag (`v0` while agentflow is 0.x).
  Use `policy/versions.json` to block a version and `agentflow update --rollback` to restore
  a cached version.
- **Updates.** Installs check at most every 6 hours without blocking, verify each build,
  swap it in atomically, and keep the previous version for rollback.
- **Merging.** PRs are squash-merged, so the PR title decides the version bump.

## Repository layout

```
cmd/agentflow/              CLI entry point
internal/                 operations (app), MCP server, hooks, commit engine, flow map,
                          release maths, policy, self-update, Atlassian and GitHub clients
adapters/                 per-client files; adapters/claude-code is the Claude Code plugin
examples/plugins/         sample plugins: ci-notify (YAML) and timeline-hints (a program)
templates/repo/           files agentflow init writes into a consuming repo
.github/workflows/        agentflow's CI and releases, plus reusable workflows for other repos
actions/                  composite actions: setup, ship, version, release-guard
bin/                      shell helpers used by workflows and actions
flow-map.yml              canonical events → each project's Jira statuses
policy/versions.json      minimum and blocked agentflow versions
jira-automation/          Jira Automation rule specs
confluence-templates/     design doc, postmortem, release notes, sprint report
docs/                     blueprint, releases, rollout, operations
scripts/                  e2e test, blueprint build, agent-docs check
```

## Contributing

The React console is built, never committed. `make build`, `make test` and `make check` build
it first (Node 22 or later); without Node, `go build ./...` and the lint still work and the
daemon serves a placeholder page. Released binaries (GitHub Releases, `agentflow update`) carry
the console; a binary from `go install` or a plain `go build` needs `make console` first.
[Console development](console/README.md)

[Plugin Forge checks](docs/knowledge/engineering/guides/plugin-forge.md) cover the
root Codex and Cursor manifests in this repository. Run `make install-hooks` with
Node 22.18+ or 24 LTS to check staged metadata before committing. CI also checks
the Forge baseline on pull requests. Agentflow's release workflow still versions
all five host manifests.

To view the launch and documentation website locally, run
`docker compose up --build --wait website` from the repository root and open
[the local website](http://127.0.0.1:5173). Edit `website/src/` to see changes
in the browser. The site uses the agentflow design packages for page layouts,
components and tokens. [Website development guide](CONTRIBUTING.md#website)

```bash
make check     # vet, race tests, golangci-lint, shellcheck, actionlint, agent docs
make soak      # soak tests at full scale (minutes; `make test` runs them small)
make e2e       # end-to-end Claude Code plugin test
```

Read [CONTRIBUTING.md](CONTRIBUTING.md) first. AI agents working on this repo follow
[AGENTS.md](AGENTS.md); `CLAUDE.md` only points to it and must not be edited.

## Documentation

| Document | For |
| --- | --- |
| [docs/artifact/agentflow-delivery-loop.html](docs/artifact/agentflow-delivery-loop.html) | Architecture, automations, plugin, rollout and decisions |
| [docs/releases.md](docs/releases.md) | Semantic versioning, GitHub Releases, release guard |
| [docs/worktrees.md](docs/worktrees.md) | Task worktrees, `go.work`, `finish`, `sweep`, `promote` and the hooks |
| [docs/plugins.md](docs/plugins.md) | Add, turn on and remove plugins, what a plugin may do, and how to write one |
| [docs/events.md](docs/events.md) | Live events: `agentflow events`, `agentflow_events` and the console's event stream |
| [docs/harnesses.md](docs/harnesses.md) | AI harness detection and sharing: states, `ai harnesses`, `ai doctor`, what a probe runs, who may ask, `ai harnesses add` and `export` |
| [docs/ai-sessions.md](docs/ai-sessions.md) | AI sessions: `ai run`, `status`, `respond`, `cancel` and `history`, the request checks, who may answer, limits and what agentflow cannot control |
| [docs/ai-drafts.md](docs/ai-drafts.md) | AI drafts and second opinions: `ai draft`, `ai review`, the feature settings, the manifest, what is filtered and never sent, and the answer rules |
| [docs/ai-compare.md](docs/ai-compare.md) | AI compares: `ai compare`, `status` and `test`, the worktrees, who runs tests, what is kept and how `ai discard` removes it |
| [docs/repo-boundary.md](docs/repo-boundary.md) | One session, one repository: what is refused, and `agentflow delegate` |
| [docs/rollout.md](docs/rollout.md) | Phase-by-phase rollout checklist |
| [docs/operations.md](docs/operations.md) | Secrets, apps, accounts, token rotation, blocking releases |
| [CHANGELOG.md](CHANGELOG.md) | Generated release history of agentflow |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Building, testing and changing agentflow |
| [AGENTS.md](AGENTS.md) | Instructions for AI agents working on this repo |
| [SECURITY.md](SECURITY.md) | Security model and reporting |

## License

MIT. See [LICENSE](LICENSE).
