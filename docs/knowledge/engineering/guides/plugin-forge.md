---
type: Guide
title: Plugin Forge checks
description: Validate staged plugin metadata and distinguish Forge drift from Agentflow release changes.
tags: [plugins, ci, releases]
x-agentflow-ref: {scope: engineering, id: plugin-forge}
---
# Plugin Forge checks

Run `make install-hooks` once in the Agentflow repository. With Node 22.18+
or 24 LTS, `.githooks/pre-commit` runs the standalone checker against the Git
index. It checks matching versions in the root Codex and Cursor manifests
and validates the four files in `.forge/`. If it fails, review `git diff --cached`
and stage the correction. Changes left in the working tree do not fix the index.

The read-only **Plugin Forge check** runs on pull requests, on Mondays and
on manual dispatch. To reproduce it with a local Plugin Forge 0.14.0 checkout,
set `FORGE` to that checkout's absolute path and run from the Agentflow root.

```sh
node "$FORGE/scripts/plugin-forge.mjs" check --repo "$PWD"
node "$FORGE/scripts/plugin-forge.mjs" diff --repo "$PWD"
```

Errors fail CI. Review warnings against the last release and the intended
changes to shared files, including workflows and Git hooks. Review the
baseline separately before accepting drift. Do not hand-edit manifest
versions on `develop` to clear a finding.

Agentflow promotes through its own workflow. Its release job updates the
Codex and Cursor manifests, `adapters/claude-code/.claude-plugin/plugin.json`,
`plugin.json` and `gemini-extension.json` alongside the Go binary release.
The last three manifests are outside the root Forge check. The separately
versioned `plugins/design-system/`, the website and consumer hooks installed
by `agentflow init` are also outside this check.
