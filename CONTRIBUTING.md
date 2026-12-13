# Contributing to agentflow

## Commits

This repo follows the same commit convention agentflow enforces in the repos that use it,
checked by `.githooks/commit-msg` (`make install-hooks`) and by the `convention` CI job on
every PR title and commit (`make install-hooks` also adds a `pre-push` check). PR titles
are checked as the squash commit they become, `<title> (#123)`, so keep them to 64
characters. Jira keys are optional here until agentflow has a Jira project
(`commit.require_key: false` in `.agentflow/config.yml`). The version and the changelog come
straight from the commit types:

```
feat(PLAT-123): add per-tenant quota preview
fix(PLAT-130)!: rename commit_context output fields
```

- `fix` releases a patch, `feat` a minor version, `!` or a `BREAKING CHANGE:` footer a
  major version.
- Run `make install-hooks` once to check your commit messages locally.
- No AI attribution trailers.

## Plugin metadata

With `make install-hooks` enabled, use Node 22.18+ or 24 LTS. Run
`.githooks/pre-commit` to check staged plugin versions and Forge metadata.
The existing commit message and push checks run at their usual Git stages.
See [Plugin Forge checks](docs/knowledge/engineering/guides/plugin-forge.md)
for CI coverage and how to review drift.

## AI agents

Agents follow [AGENTS.md](AGENTS.md). `CLAUDE.md` contains only `@AGENTS.md`: never edit it.
Claude Code is denied edits to it by `.claude/settings.json`, and CI fails if any
`CLAUDE.md` contains anything else (`make agent-docs`).

## Pull requests

- CI must pass: `go vet`, `go test -race`, golangci-lint, shellcheck, actionlint and a
  GoReleaser snapshot build.
- Changes to `flow-map.yml` need the owning team lead's approval (see `CODEOWNERS`).
- Changes to the reusable workflows reach every repo through its `agentflow pin` PR (and
  `actions/setup` changes reach them at once through `@v0`). Keep them backwards
  compatible within a major version.

## How releases happen

agentflow releases from a single branch. There is no Release PR and no version-bump commit.

1. Merging to `main` runs `.github/workflows/release.yml`.
2. `bin/next-version.sh` reads the commits since the last `vX.Y.Z` tag. If any is a
   `feat`, `fix`/`perf` or breaking change, the merge commit itself is tagged with the
   next version. Otherwise nothing is released.
3. `scripts/changelog.sh` generates the release's `CHANGELOG.md` section from those
   commits (features, fixes, performance, reverts and breaking changes), the workflow
   commits it as `chore(release): vX.Y.Z` and tags that commit.
4. GoReleaser builds five platforms and `checksums.txt`, and publishes the GitHub Release
   with the same notes. Build provenance is attested.
5. The release is published as a normal, stable release and becomes "Latest". The
   floating major tag (`v0` while agentflow is 0.x) moves to it. Repos that pin agentflow by SHA pick it up with
   `agentflow pin`, which the Claude Code session hook suggests once the pin is behind.

Use squash merges with a convention PR title: the title becomes the commit on `main`,
decides the bump and is the changelog entry. Never edit `CHANGELOG.md` by hand; CI fails
PRs that change it.

## Local development

```bash
make build         # build ./agentflow (builds the console first, so it needs Node 22+)
make test          # unit tests (builds the console first when it changed)
make check         # everything CI runs (needs Node, golangci-lint, shellcheck, actionlint)
make soak          # soak tests at full scale, up to 30 minutes (make test runs them small)
make snapshot      # goreleaser --snapshot --clean
```

The console's browser tests in `internal/webui` run only when `AGENTFLOW_TEST_CHROME` names
an installed Chrome or Chromium; otherwise they skip. CI sets it to the runner's Chrome
and fails when a browser test skips. To run them locally on macOS:

```bash
AGENTFLOW_TEST_CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" go test ./internal/webui
```

Set `AGENTFLOW_TEST_SCREENSHOTS` to an existing folder to also save the pictures that
some of those tests take, for a design review.

`make agent-docs` (part of `make check`) also runs `scripts/check-doc-links.sh`. It
checks that every relative link and heading anchor in `README.md` and `docs/` resolves.
CI does not run this check, so run it before you open a PR that changes docs.

Golden files in `internal/app/testdata/golden/` and `internal/cli/testdata/golden/` pin the
output of write operations. After an intended output change, run
`go test ./internal/app ./internal/cli -run Golden -update`, then review the diff and commit
it with your change.

### Console

The console's source is in `console/`. `make console` builds the files the binary embeds
(`internal/webui/next/`); build output is never committed, so commit only the source.
`make console-test` runs its browser tests. Both need Node 22 or later. Without Node,
`go build ./...`, `go vet` and the lint still work: a binary built that way serves a
placeholder page instead of the console. Released binaries carry the console; one built
with `go install` or `go build` needs `make console` first. See [console/README.md](console/README.md).

### Website

From the repository root, start the launch and documentation website with
Docker Compose v2.22 or later. The container includes Node, Vite, and the site
fonts.

```sh
docker compose up --build --wait website
```

Open [the local website](http://127.0.0.1:5173). Edit React components and CSS in
`website/src/` with your usual editor. Vite uses React Fast Refresh and reloads
the page for HTML edits. Installer commands live in `website/src/install.js`.
The release index and searchable summaries live in `website/src/docs-data.js`.

The site uses the agentflow design system's Dashboard and Workbench page
templates, shared React components, and theme tokens. The prebuilt archives in
`website/vendor/` are pinned in the npm lockfile, so local Docker builds install
them from this repository. When updating the design system, replace the
archives, update the file dependencies, then regenerate and commit the
lockfile.

| Task | Command |
| --- | --- |
| Follow Vite logs and errors | `docker compose logs -f website` |
| Check that the website builds for production | `docker compose exec website npm run build` |
| Automatically rebuild the image when dependencies or Vite configuration change | `docker compose up --build --watch website` |
| Stop the local environment | `docker compose down` |

Source edits work with either startup command. With the detached server, rerun
`docker compose up --build --wait website` after changing the package files,
package archives, Vite configuration, or Dockerfile. To add a dependency, use npm from
`website/` and include the updated `package-lock.json` with the change.

Set `AGENTFLOW_WEBSITE_PORT=5174` in your shell or a root Compose `.env` file to
use another host port. If Docker Desktop or WSL misses file changes, set
`VITE_USE_POLLING=1` the same way. Run the startup command again to apply
either setting. The website binds to the loopback address on the host.

For development directly with Node 24, run `npm ci` and `npm run dev` in
`website/`. Run `npm run build` to write a static site to `website/dist/`;
`npm run preview` serves that build locally.

## Testing the Claude Code plugin

`make e2e` (or `scripts/e2e-claude.sh`) builds agentflow, creates a throwaway repo with
`agentflow init`, and drives `claude -p` with the plugin loaded from `adapters/claude-code`.
It checks that the MCP server connects with every tool, the skills and
SessionStart context load, `/agentflow:commit` makes a convention commit through the
confirmation flow, and the PreToolUse hook blocks invalid commits, pushes to `main`,
force-pushes and `gh pr merge`. It also checks harness detection, the AI tools,
automatic setup and removal, a hook event and one session against the fake agent; the
script's header lists the checks.

It needs `go`, `git`, `jq` and a logged-in `claude` CLI, and it uses your Claude
account. It needs no GitHub sign-in: a `gh` that always fails comes first on its
`PATH`. It leaves one session stub in your `~/.agentflow` session store, and
`agentflow doctor` asks your console daemon, if one runs, for its status. `KEEP=1`
keeps the temp directory.
