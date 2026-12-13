# Install the Agentflow client plugin

Open the **target Git project** in your client. Install the plugin from the [Agentflow repository](https://github.com/Helms-AI/agentflow). For a first binary download, the host also needs a signed-in GitHub CLI with `gh attestation verify` available. The Codex, Cursor, VS Code and Gemini plugin servers run with Node.js on the host’s PATH. The existing Claude Code plugin uses its shell launcher.

| Client | Add from the repository | Verify |
| --- | --- | --- |
| Claude Code | Run `claude plugin marketplace add Helms-AI/agentflow`, then `claude plugin install agentflow@agentflow`. In an interactive session, the equivalent commands start with `/plugin`. | Open a new project session. Use `/agentflow:manager` and inspect the Agentflow server in `/mcp`. |
| Claude Desktop, local Code or Cowork | Open **Customize → Plugins → Add → Add marketplace → Add from a repository**, enter `Helms-AI/agentflow`, then add Agentflow and open the project. Organization policy must permit the source. | Check the available skills and MCP tools in the selected local surface. For Claude Code Desktop’s dedicated client adapter and provider setup, see the [provider guide](providers.md). |
| Codex CLI or desktop | Run `codex plugin marketplace add Helms-AI/agentflow`, then `codex plugin add agentflow@agentflow`. Restart the project session. The Codex IDE extension uses the project MCP adapter. | Check `codex plugin list --marketplace agentflow`, find the manager skill, and check `/mcp` for Agentflow in the project session. |
| Gemini CLI | Run `gemini extensions install https://github.com/Helms-AI/agentflow` and review its trust and installation prompts. A local checkout path is also supported. Restart the session. | `gemini extensions list` shows the manager skill and the Agentflow server. Inspect `/mcp` in the project. |
| Cursor Teams or Enterprise | An authorized administrator can import the repository under **Dashboard → Plugins & MCPs → Team Marketplaces → Add Marketplace**. Users can then install Agentflow in **Customize**. Where local imports are permitted, use a local checkout and **Import from Disk**. | Open the target workspace and inspect Agentflow under **Customize** and MCP tools. |
| VS Code with the Copilot harness | In **Chat: Open Customizations**, select the Copilot harness and install from the Agentflow Git repository. Choose the repo root for the Copilot plugin. Approve the host prompt. | Open the project, select that same harness, and inspect **MCP Servers** and **Skills**. |

Ask **“Use the Agentflow manager to install Agentflow in this project.”** The same skill handles updates and removal. Installing it puts the manager and Agentflow’s MCP tools in the client. The manager operates on the project you select and reports the result. Use the host's plugin manager to remove the client plugin itself.

The Agentflow server reads its repository from its working directory. Open a trusted local Git checkout before asking it for task context; this can be a project that has never used Agentflow. Check which provider and client configuration is active with `agentflow_setup_providers` and `agentflow_setup_plan`. Existing per-project adapters can already register a server called `agentflow`. If a host shows two copies, choose the registration for the active project. Gemini gives its project settings precedence over extension registrations of the same name.

These manifests provide local stdio services. Claude chat does not run a plugin’s local stdio server. Grok and other configured MCP-only clients can use their existing project adapters as described in the [README](../README.md). The binary release supports macOS and Linux on amd64/arm64, and Windows amd64. Host policies, runtimes and permissions also apply on remote development machines.

### Install the design system plugin

The same marketplace lists a second plugin, `design-system`. It holds one skill, `agentflow-design`, that tells an agent how to build a React interface with the Agentflow design tokens, components and page templates. It carries the three design packages as npm tarballs and has no MCP server, hooks or commands, so it needs no binary and no Node.js on the host. Install it in addition to Agentflow or on its own.

| Client | Install | Verify |
| --- | --- | --- |
| Claude Code | After `claude plugin marketplace add Helms-AI/agentflow`, run `claude plugin install design-system@agentflow`. | Open a new session and find the `design-system:agentflow-design` skill. |
| Claude Desktop, local Code or Cowork | Add the marketplace as above, then add **design-system**. | Check the available skills. |
| Codex CLI or desktop | After `codex plugin marketplace add Helms-AI/agentflow`, run `codex plugin add design-system@agentflow`. Restart the session. | `codex plugin list --marketplace agentflow` shows both plugins. |
| Cursor Teams or Enterprise | Import the repository as a team marketplace as above, then install **design-system** in **Customize**. For a local import, choose `plugins/design-system` in a checkout. | Inspect its skill under **Customize**. |
| VS Code with the Copilot harness | Install from the Agentflow Git repository as above and choose `plugins/design-system` for the plugin. | Inspect **Skills**. |

Gemini CLI installs the repository root as one extension, so it does not offer this plugin separately.

After changing a tarball in `website/vendor/`, run `scripts/build-design-system-plugin.sh`. It copies the tarballs and the skill's reference files into `plugins/design-system` and sets the plugin version to the design components version. `go test ./internal/setup/` fails while the copies are stale.

### Locate the installed CLI before project setup

The manager is available before the project has a `.agentflow` directory. In a Codex, Cursor, Gemini, or VS Code local session, the skill details identify the installed `skills/manager/SKILL.md` file. The directory containing `skills/` is the plugin root. Set the working directory to the target Git checkout. With that actual root substituted, check the binary on macOS or Linux with `sh "<plugin-root>/templates/repo/.agentflow/bin/agentflow" version`, or on Windows amd64 with PowerShell `& "<plugin-root>\templates\repo\.agentflow\bin\agentflow.ps1" version`. Append the manager’s requested CLI arguments to this same launcher. The Claude Code plugin exposes its own `bin/agentflow` on the session shell’s PATH; its POSIX launcher also works at `<claude-plugin-root>/bin/agentflow`. When the host cannot run local commands, use the [release installers](https://github.com/Helms-AI/agentflow/releases/latest) from a terminal with access to the project.

### How the plugin finds Agentflow

The packaged launchers use the shared verified binary cache and download a release only when required. A new download checks the archive checksum and GitHub build attestation before use. Native adapters preserve the project working directory and pass the host’s client identifier. The Codex compatibility descriptor includes the launchers as command arguments so it can run in the project even when Codex stores the plugin elsewhere. After editing either launcher or the Node wrapper, regenerate it with `node scripts/build-codex-plugin.mjs`. `node scripts/build-codex-plugin.mjs --check` checks for drift.

Each Agentflow release stamps the host plugin manifests with its version. A client
can still have an older plugin loaded after the manager updates the binary.
To pin the plugin, choose a Git ref containing its manifest. Codex supports
`codex plugin marketplace add Helms-AI/agentflow --ref <ref>`. Gemini supports
`gemini extensions install https://github.com/Helms-AI/agentflow --ref <ref>`.

### Host references

- [Claude Code plugin installation](https://code.claude.com/docs/en/discover-plugins) and [Claude Desktop plugin availability](https://support.claude.com/en/articles/13837440-use-plugins-in-claude).
- [Codex plugin availability](https://learn.chatgpt.com/docs/plugins) and [OpenAI plugin packaging and marketplaces](https://developers.openai.com/plugins/build/plugins).
- [Gemini extension installation, discovery and precedence](https://geminicli.com/docs/extensions/reference/).
- [Cursor team marketplaces and local imports](https://cursor.com/docs/plugins) and [Cursor plugin manifests](https://cursor.com/docs/reference/plugins).
- [VS Code agent plugin installation](https://code.visualstudio.com/docs/agent-customization/agent-plugins) and [Copilot plugin configuration](https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-plugin-reference).
