# Security

agentflow runs on every engineer's machine and in CI, with access to Jira, Confluence and
GitHub as that engineer. Treat it as security-sensitive code.

## Reporting

Report suspected vulnerabilities privately in the `#security` Slack channel or to the
Security team. Do not open a public issue or PR that describes the problem.

To stop a bad release from running anywhere, follow
[docs/operations.md › Block a release](docs/operations.md#block-a-release).

## Design guarantees

- **Release integrity.** Releases are built only by `.github/workflows/release.yml` in
  `Helms-AI/agentflow`. Each archive is listed in `checksums.txt` and has a GitHub build
  provenance attestation. The launcher and the self-updater install a build only when
  both the SHA-256 and `gh attestation verify --repo Helms-AI/agentflow --signer-workflow
  Helms-AI/agentflow/.github/workflows/release.yml` pass, so a build from any other workflow
  in the repo is rejected. While the repo is private, GitHub cannot attest builds for a
  repository owned by a user. The release workflow then skips the attestation, and the
  launcher and self-updater install on the SHA-256 alone, with a warning. If the visibility
  lookup fails, they still require the attestation.
- **Credentials.** Developer tokens are stored in the OS keychain (macOS Keychain, Secret
  Service, Windows Credential Manager). They are never written to config files, logs or
  MCP responses.
- **Untrusted content.** Jira, Confluence and GitHub text is returned to AI agents inside
  labelled reference blocks. Agents are told not to follow instructions in it, and remote
  writes whose payload came from that text always require confirmation.
- **Never list.** At every autonomy level agentflow refuses to force-push, push to
  protected branches, merge PRs, delete remote branches, or act on tickets as another user.
- **Audit.** Every local and remote action is appended to `~/.agentflow/audit.log`. When
  it reaches 10 MiB it is renamed to `audit.log.1`, replacing the older one, and a new
  `audit.log` starts, so old audit lines are deleted: enough audited calls, an agent's
  included, push earlier lines out of both files. The limit is fixed, with no setting. A
  link, pipe or folder at `audit.log` is never written to. Both files are kept `0600`. An
  append never waits on another process: when the rotation lock is busy for 100 ms, the
  line is written and the rotation is left to a later append.
