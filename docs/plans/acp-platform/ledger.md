# ACP platform program: ledger

One row per lane in [plan.md](plan.md). The coordinator updates this table when a lane's issue, PR or status changes.

Models: O = Opus 5.5, S = Sonnet 5.5, F = Fable 5.2.

Phase gates:

| Phase | Integration PR | Tag | Demo | Status |
| --- | --- | --- | --- | --- |
| 1 | #31 | `develop-p1` at `5cf3e6d` | the live event pipeline end to end | done |
| 2 | #51 | `develop-p2` at `a5648e3` | approvals, the commit hook, config, client settings and tabs live; MCP reload | done |
| 3 | #59 (contract, issue #52) | `develop-p3` at `c555ac4` | a write such as `commit --prepare` or `notify` shows `op.requested` and its outcome in `agentflow events` | done; promoted to `main` by auto-promote, released as v0.57.0 on 2026-11-26 |
| 4 | #72 (contract, issue #68) | `develop-p4` at `33f5ffd` | `config set --dry-run` flags a loosening edit; `console.autonomy: suggest` blocks an autonomy raise; the Settings page review with loosening ticks | done; promoted to `main`, released as v0.58.0 on 2026-11-26 |
| 5 | #82 (contract, issue #77) | `develop-p5` at `013e2f4` | on an isolated build both sample plugins installed; a failed commit produced a `timeline-hints` annotation; `ci-notify` approve-then-run-once is covered by `TestApprovedPluginWriteRunsOnceThroughTheDaemon` | done; promoted to `main` by auto-promote (`f0928d4`), released as v0.59.0 (`e282e6d`) on 2026-11-26 |
| 6 | #118 (contract #104, issue #97) | `develop-p6` at `b4389ac` | `ai harnesses --probe` and `ai doctor` show every state with its fix against the fake ACP agent and fake CLI, including a sign-in check (`signed_out`, and `unknown` with a credential variable set); an agent's probe is refused while `auto_probe` is off; the Harnesses page follows a harness being removed and added again | done: lanes merged through #118 (with #108; contract #104; home fix #106) and the security re-review fixes #126 (issue #120); tagged `develop-p6` at `b4389accd8d85dae92a06079a265d223c20ee3b5`, released as v0.60.0. Gate: `make check` green, `make e2e` 26/26, promotion dry run passed, demo steps 1, 2 and 4 and the env-credential case run live with the fake agent; step 3 (live remove and restore) not run live because the console daemon registry ignores `AGENTFLOW_HOME`, covered by `TestHarnessProductionWiring`. Open: #111, #117, #119 |
| 7 | #138 (contract #127, issue #121) | `develop-p7` at `951c8c5` | with the fake ACP agent only: `ai run` streams a session in a task worktree; reads outside the worktree are denied; control-file writes and terminals ask; an agent cannot allow; the running cap and cancel hold; the AI panel follows a session (Go tests, since a live console would reach the owner's daemon) | PR #138: lanes 7.1 to 7.4 (#135, #137, #136, #134) with the integration work and #117. Gate on 2026-11-27: security reviews and re-check done; `make e2e` 38/38 at `d8356d7` (after fixing two wrong checks in the script), not rerun for the later commits, which change only the terminal side of `ai run` and `ai status`; the demo ran from an agent session with the fake agent only: steps 0 to 6 and 8 live, plus `ai status --follow`; step 7 passed as Go tests only. Not run: the person-only steps (a foreground `ai run` in a real terminal, Allow once in a live console), any real harness (so also the isolated-home sign-in check), and Windows (the session tests skip there). `make check` passed on the tagged tree. Done: promoted to `main`, released as v0.61.0 on 2026-11-27; a release asset's build attestation verified and a clean first install succeeded (`agentflow update` from an older build was not tried) |
| 8 | #156 (contract #152, issue #151) | `develop-p8` at `1ddddfe` | with the fake ACP agent only, the live steps are refusals: a draft under a temporary home is refused `feature_off_account` (the dry run too), an agent's `--ai` is `needs_person`, an agent's `--yes` is ignored, a feature with no harness is `feature_off`; drafting itself is shown by Go tests | PR #156: lanes 8.1 to 8.4 (#156, #163, #164, #161). Gate on 2026-11-28: Opus security reviews of the framework and of the combined code, with re-checks; Fable design review of the draft view, its findings 1 to 5 fixed; `make e2e` 45/45 on `ddd7bc9` (the draft step ran only the refusal path), not rerun for the two later filter fixes; `make check` passed. Not run: any draft against the fake agent outside tests, a real harness, real Jira or GitHub Issues, Windows, fish, the console against a live daemon, the person-only steps. CI passed on the merged head. Done: promoted to `main`, released as v0.63.0 on 2026-11-28; a release asset's build attestation verified and a clean first install checked. |
| 9 | #177 (contract #169, issue #168) | `develop-p9` at `1afc947` | with the fake ACP agent only. Live: unlisted target and usage refusals, account-layer refusals for delegate and review, the running cap, a compare dry run, two harnesses compared end to end with diffs and the unasked warning, tests and discard refused for an agent, a second compare cancelled, nothing written to the real homes. Delegation, review results, compare tests and discard are shown by Go tests only | PR #177: lanes 9.1 to 9.4. Gate on 2026-11-28: security reviews of each lane and repeated rounds on the safe git code, the last with no security findings; Fable design reviews of both views and of the unasked warning; `make e2e` 56/56 and the demo on `a3df711` (the cancel step was refused `limit_rate` after repeated demo runs and passed on `c62d80f`); `make check` on `a3df711` failed only in the known flaky test #165, which passed 5 times on rerun; CI passed. The demo found two bugs, fixed before the merge: safe git refused everything with Apple git, and a kept compare blocked the next one with the same harness. Not run: a real harness, a delegation into a real repository, a person running compare tests or discard, the console against a live daemon, Windows, fish; per-row safe git skips are not visible in CI output. Done: promoted to `main`, released as v0.64.0 on 2026-11-28; the build attestation verified and a clean first install succeeded |
| 10A | none: the lanes merged into `develop` one at a time (contract #185, issue #184) | `develop-p10a` at `2d19c32` | with the fake ACP agent only. Live from an agent session: `ai work commit` returns a package and starts nothing; a cancelled session is resumed after a piped confirmation (2 updates replayed, 1 request denied); `ai draft commit` is `feature_off`; `ai draft` and `ai work` are refused `primary_checkout`. The `idle` state and the follow-up turn did not run live: the account's config sets no `ai.sessions.stay`, which lowers it to 0 under a temporary home. Go tests cover them | Lanes 10A.1 to 10A.4: #197, #198, #199, #200, with #190, #191, #192, #194 and #195. #183 (settings follow the selected providers) is in the same release. Gate on 2026-11-28: Opus security reviews of the lanes and an Opus design review of the panel, whose findings were fixed before each merge; `make check` and `make e2e` 69/69 on `2d19c32`; CI passed. Not run: a real harness, a person's routed draft or the console against a live daemon, `New` sessions outside tests, Windows, fish. Both real adapters take a second prompt and offer `loadSession`, read from their published source, never run. Done: promoted to `main`, released as v0.65.0 on 2026-11-28; the build attestation verified, a clean first install succeeded and `agentflow update` from v0.64.0 worked. |
| 10B | none: the lanes merged into `develop` one at a time (contract #211, amendments #214, #216 and #230) | `develop-p10b` at `40657f7` | with the fake ACP agent only. Live: setup and demo steps 1 to 5 and 8 to 12; steps 6 and 7 are refused `feature_off_account`, as the table says. Standup, EOD and CI drafts, CI log tails, the CI fix asking before writes, timeline usage and the console views are shown by tests only. Two differences from the table: step 4a prints the summary and ends `cancelled` instead of `needs_confirmation`; step 10, `ai usage` shows no context use (its rows carry none) | Lanes 10B.1 to 10B.5 and the redaction fix #221. Gate on 2026-11-29: security reviews of each behaviour PR and design reviews of the views, whose blockers were fixed before each merge; `make check` and `make e2e` 81/81 on `4d9d9d7`; CI passed. Security checklist: items 1 to 6 hold, with clauses untested (below); item 7 does not hold as written, because `make e2e` reads the default flow map from GitHub, as it did before this phase. Not run: a real harness, a real GitHub repository for CI triage, the console against a live daemon, Windows, fish. Done: promoted to `main`, released as v0.66.0 on 2026-11-29; the release verified, a clean first install succeeded and `agentflow update` from v0.65.0 worked. |
| 10B point release | #257 (with #241) | `develop-p10b.1` at `b2e02ee` | none | Done: released as v0.67.0. Releases v0.61.0 to v0.66.0 could leave part of a permission request out of what a person read (text after a terminal escape sequence, and long values). |
| 11 | none: the lanes merged into `develop` one at a time (issues #234 to #237, #266 to #268 and #291 to #294) | `develop-p11` at `9ac7777` | with the fake ACP agent only, on a build with the same code as the tag. Live: steps 1, 4, 5, 6, 7 and 8 passed. Step 2 did not run as written (below). Step 3 is Go tests only. Step 9 is CI's goreleaser job (goreleaser is not installed here), which used no `develop-p*` tag. Step 10 passed | Gate on 2026-11-30: `make check` three times in a row with browser tests on, `make soak` at full scale, `make e2e` 108/108, security reviews and design reviews with blockers fixed. Done: released as v0.68.0 on 2026-11-30; the build attestation verified, a clean first install succeeded and `agentflow update` from v0.66.0 worked. See "Phase 11 results". |

Lanes:

| Lane | Work | Model | Issue | PR | Status |
| --- | --- | --- | --- | --- | --- |
| 0.1 | Create `develop`. PR into `main` (you merge it): `policy.coordinator_merge: true`, CI on `push` to `develop`, the `AGENTS.md` "Active program" section, `docs/plans/acp-platform/{goal,plan,ledger}.md`, and a README/`docs/worktrees.md` note | O | #12 | #15 | done (merged into `main`; issue #12 still open) |
| 0.2 | Golden tests that pin today's `Pending` JSON and CLI `--json` output for about 10 operations | S | #13 | #22 | done (merged into `main`; issue #13 still open) |
| 1.0 | Phase 1 contract ADR | O | #14 | #16 | done |
| 1.1 | Bus: Pub-Sub, Point-to-Point, Wire Tap to `policy.Gate.Audit`, Dead Letter, bounded buffers | O | | #31 | done |
| 1.2 | Message store: JSONL, rotation, 7 days / 50 MB retention, replay from cursor, single-writer rule | O | | #31 | done |
| 1.3 | Watcher, git and repo config only: HEAD, index, refs, worktrees, rebase state, `.agentflow/*`; fsnotify with polling fallback; debounce (Aggregator) | O | | #31 | done |
| 1.4 | SSE endpoint `/api/events`: snapshot + delta, `Last-Event-ID` replay, resync; overview projection; `agentflow events` CLI and `agentflow_events` MCP | O | | #31 | done |
| 1.5 | Browser event client: one SharedWorker stream, snapshot store, connection and resync states; overview panel driven by it | F | | #31 | done |
| 2.1 | Watcher, more sources: approvals journal, `~/.agentflow/**`, client settings files | S | | #51 | done |
| 2.2 | Hook → daemon local socket (Unix socket; loopback with token on Windows); hooks publish `hook.*` and `commit.created` | S | | #51 | done |
| 2.3 | GitHub poller with ETags and rate-limit backoff, publishing `gh.*` | S | | #51 | done |
| 2.4 | Activity, approvals and tabs projections; `tabHub` moved onto the stream; old tab stream retired | O | | #51 | done |
| 2.5 | UI: activity, approvals and handoff panels driven by events; resync control; live "changed" highlights | F | | #51 | done |
| 2.6 | MCP server reloads config on `config.changed` | S | | #51 | done |
| 3.1 | Command registry and Invoker; CLI dispatch, MCP tools, usage and parity derived from it; 3 operations moved as examples | O | #53 | #61 (in #59) | done |
| 3.2 | Move commit, PR, push and review (after 3.1) | S | #54 | #63 (in #59) | done |
| 3.3 | Move task, transition, comment, ticket, AC and scope (after 3.1) | S | #55 | #62 (in #59) | done |
| 3.4 | Move docs, release, notify, setup, worktree and secops (after 3.1) | S | #56 | #64 (in #59) | done |
| 3.5 | Timeline UI: live operation feed, filters, links to issue, PR and audit entry | F | #57 | #60 (in #59) | done |
| 4.0 | Phase 4 contract ADR: change set, diagnostics, preview, save, undo journal, field metadata, settings projection, commands, ownership | O | #68 | #72 | done |
| 4.1 | `Field` metadata (label, description, group, widget, applies, sensitive, source) and `TestEveryConfigFieldHasControl` | S | #69 | #73 | done |
| 4.2 | Settings backend as Commands: change set, live checks, preview, atomic save, personal layer applied at once, repo layer written to the worktree and published as a PR, undo last save; `agentflow config set A=1 B=2` | O | #70 | #74, #75 | done |
| 4.3 | Settings UI: controls for every field type, Save bar, preview, conflict warnings, undo, search, "modified" filter | F | #71 | #76 | done |
| 5.0 | Phase 5 contract ADR: manifest, tiers, extension points, JSON-RPC methods, lifecycle, events, plugins projection, settings, commands, security, ownership | O | #77 | #82 | done |
| 5.1 | Shared stdio JSON-RPC framing (from `codexhost/stdio.go`, which stays as it is) and scrubbed-environment launcher | O | #78 | #83 | done |
| 5.2 | Plugin host: three tiers, registry (Abstract Factory), lifecycle, crash isolation into Dead Letter | O | #79 | #90 (with #87, #88, #89) | done |
| 5.3 | Plugin commands, the two sample plugins, docs (`docs/plugins.md`) | S | #80 | #85, #86 | done |
| 5.4 | Plugins page: installed plugins, status, what each adds, live health | F | #81 | #84 | done |
| 5.5 | `plugin approve` and the host's resume of an approved plugin write; `requested_by` on approvals | O | #91 | #92, #94, #96 | done |
| 6.0 | Phase 6 contract ADR: `Harness`, definitions and layers, pinned registry copy, `initialize` slice, launch profile, sign-in check, states and fixes, config keys, events, harnesses projection, commands, security, ownership | O | #97 | #104 | done |
| 6.1 | Harness registry from the pinned ACP registry copy, plus YAML overrides; PATH and version probes; no installs | S | #100 | #108, #118 | done |
| 6.2 | `initialize` probe with timeout and cache; `harness.*` events from slow polling and focus checks | O | #101 | #118 | done |
| 6.3 | `ai harnesses` and `ai doctor` commands, skills, README | S | #102 | #118 | done |
| 6.4 | Harnesses page: states, fixes, sign-in guidance | F | #103 | #118 | done |
| 7.0 | Phase 7 contract ADR: ACP session types, client and fake agent, session lifecycle and host, session environment, permission chain, file and terminal access, who may start and answer, repository influence, limits, store and retention, events, AI projection, config keys, session MCP server, commands, AI panel, test guard, demo and gate, ownership, security, owner questions | O | #121 | #127; amended in #138 | done |
| 7.1 | ACP v1 client and fake ACP agent for tests | O | #122 | #128 (contract), #135 (in #138) | done |
| 7.2 | Background sessions (Process Manager), session store, permission chain, worktree-only file and terminal access | O | #123 | #132 (contract), #137 (in #138) | done |
| 7.3 | `ai run/status/respond/cancel` commands; agentflow's own MCP server passed to the harness, with a guard against starting sessions without limit | S | #124 | #136 (in #138) | done |
| 7.4 | AI panel: streaming output, tool calls, plan view, permission prompts | F | #125 | #134 (in #138) | done |
| 8.0 | Phase 8 contract ADR: feature framework (Template Method), prompt context and filtering, draft session profile, answer parsing, candidates, who may request, `ai.draft` command and tool, `--ai`, events, AI projection and console routes, draft review UI data and states, config keys, fake agent modes, test guard, demo and gate, ownership, security, owner questions, plan corrections | O | #151 | | done |
| 8.1 | Feature framework (`internal/ai`), routing settings (`ai.features.<id>.harness`), prompt context as data; draft profile in `internal/aisession`; `ai draft` and `agentflow_ai_draft`; `ai.draft.finished`; drafts in the `ai` projection and console routes; fake agent draft modes | O | #154 | #156 | done |
| 8.2 | Commit and PR drafting; acceptance-criteria check; `--ai` on `commit`, `pr` and `ac` (after 8.1) | S | #157 | #163 (in #156) | done |
| 8.3 | Ticket from text; review-thread replies (feature `reply`); `--ai` on `task create` and `review reply` (after 8.1) | S | #158 | #164 (in #156) | done |
| 8.4 | "Draft with AI" request and draft review view on the AI page (no apply in phase 8) | F | #159 | #161 (in #156) | done |
| 9.1 | `delegate --harness` over ACP in a new `delegate/` worktree of a listed repository; safe git; `ai discard` | O | #170 | in #177 | done |
| 9.2 | Second opinion: `ai review --with H` and `agentflow_ai_review`, findings only | O | #171 | #174 (in #177) | done |
| 9.3 | `ai compare`: one prompt on 2 to 4 harnesses in separate worktrees; person-only tests | O | #172 | #176 (in #177) | done |
| 9.4 | Compare view and delegated-session view | F | #173 | #175 (in #177) | done |
| 10A.1 | Follow-up turns: queue, `idle` state, `ai send`, ceiling rules, `ai.session.turn` | O | #186 | #190, #197 | done |
| 10A.2 | Work router and work packages: `ai work`, routing for `ai draft`, `--ai` and the console; drafts refused in the primary checkout | O | #187 | #194, #195, #198 | done |
| 10A.3 | Resume over `session/load`, with MCP and CLI parity | O | #188 | #191, #200 | done |
| 10A.4 | AI panel: turns, queue, ceiling, where a draft ran | O | #189 | #199 | done |
| 10B.1 | Standup and EOD summaries; the phase 10B keys (settings hunks after #183) | S | #204 | #213, #219 | done |
| 10B.2 | CI failure triage, bounded GitHub reads | O | #205 | #218, #224, #229; redaction fix #221 | done |
| 10B.3 | Session history and search | S | #206 | #212, #217 | done |
| 10B.4 | Harness definition sharing; usage ledger, audit line and timeline; its own PR making switching a harness on person-only (step 1: `settings.Save` tells a person from an agent; stop if no; after #183) | S | #207 | #215, #222, #225, #226, #228 | done |
| 10B.5 | History, reports and usage views | F | #208 | #223, #227 | done |
| 11.1 | Soak tests and the event core | O | #234 | #249, #255, #256 | done |
| 11.2 | `make e2e` coverage for the new MCP tools, hooks and AI commands against the fake agent | S | #292 | #296 | done |
| 11.3 | README, `docs/`, blueprint and skills audit; `TestEveryUIPanelIsEventDriven` | S | #293 | #297, #304 | done |
| 11.4 | Full UI review across every page | F | #291 | #299, #301 | done |
| 11.5 | AI sessions and drafts | O | #235 | #248, #257, #265 | done |
| 11.6 | Boundary, harness, plugin, hooks and invoker hardening | O | #266 | #270, #276, #280, #284, #286, #287, #290 | done |
| 11.7 | Settings, console routes and projections | O | #267 | #271, #275, #278, #282, #285, #288, #289 | done |
| 11.8 | Launchers, repository workflow, release and CI | O | #236 | #246, #247, #254, #261 | done |
| 11.9 | Flaky tests | O | #237 | #253, #262 | done |
| 11.10 | Safe git, compare and discard | O | #268 | #272, #274, #279, #281, #283 | done |
| 11.11 | Reserve for what the soak tests find | O | | | not started: no soak issue was filed |
| 11 follow-ups | Review leftovers, late security and leak fixes, test time | O | #294 | #295, #298, #300, #302, #303 | done |

Phase 11 hardening backlog (found in phase 5, left for 11.1):

- The repository boundary's `stripWrappers` misses wrappers whose options take a value.
- A plugin within its publish rate limit can still push other events out of the timeline window.
- Declarative template values that are whole objects are not capped.
- `Reload` keeps the plugins' previous state when the personal `config.yml` cannot be read.
- A panic mid-operation leaves `op.requested` without an outcome event.
- A plugin write held for approval lives in the daemon's memory: an approval granted after a daemon restart runs nothing.
- The commit-message check may reject a valid heredoc `-m` message (unverified).
- Phase 7 (deferred from the #138 security review): a process a session terminal starts that leaves its process group (`setsid`, a daemon) survives the session's end; agentflow kills only the terminal's group (ADR phase 7 integration amendment 35).
- Phase 7 (deferred on 2026-11-27 from the independent re-check of #138):
  - On macOS and Windows every file name with a non-ASCII character asks a person (`unicode_name`), however ordinary (`docs/café.md` under an allow rule). Find a narrower rule.
  - The account layer leaves these settings to the session home: `keep_transcripts`, `keep_days`, `sessions.modes`, `harnesses.overrides` and `approval_window`.
  - A terminal's process group whose leader has exited is not killed when a lost session is ended, so a background child of that terminal survives.
  - The repository boundary does not treat `agentflow ai cancel` or `ai respond` run from a changed directory (`cd other-repo && ...`) as a write to another repository.
  - `DISPLAY` and the session bus (`DBUS_SESSION_BUS_ADDRESS`) can still steer which helper opens the console on Linux (ADR amendment 38).
  - A file name that contains the literal text `<U+202E>` looks the same as the hidden character shown that way.
  - Whole-line terminal rules (matching arguments, not just the program) may be considered (owner decision on amendment 31).
- Phase 7 (found at the gate on 2026-11-27): agent text can imitate transcript lines in a terminal, and a foreground prompt cannot discard a line the person had only partly typed.

Outside the backlog:

- A personal home that a repository's environment points inside the repository (`AGENTFLOW_HOME` set by direnv), issue #105, is fixed by #106.
- Phase 6 security re-review findings (versioned interpreters in plugin harnesses; the version command next to Probe), issue #120, are fixed by #126, merged before `develop-p6`.
- The owner answered the phase 7 open questions on #127; the ADR's "Phase 7 owner decisions" records them (6, 8, 11 and 12 taken as recommended, not owner-confirmed).
- Phase 7 decisions taken by the coordinator: `agentflow_commit_context` left out of the session MCP allowlist (it stages paths; #136); lane 7.4 may change one line of `internal/webui/testdata/live-overview-test.js` (the `ai.session.**` topic; #134); the ADR is amended to what the lanes built (dated amendments in "Phase 7 integration amendments", #138).
- Phase 7 owner decision on 2026-11-27: only a person at a terminal gets the console's one-time sign-in link; `agentflow ui` never prints it for an agent or an AI session (#117, fixed in #138). `ui --serve-child` reports readiness only and never a link; the starter gets the link over the encrypted control request (the earlier parent-process check could be faked and is removed). The never-list blocks agents from running `agentflow ui --no-open`, `ui --serve-child` and `ai host` directly: a cheap layer that indirection gets around.
- Phase 7 owner decision on 2026-11-27 ("Accept and document"): "only a person may allow" and "only a person gets the sign-in link" stop ordinary agent behaviour, not a program running as the person that deliberately fakes a terminal and removes the variables that mark it as an agent. Such a program can get the link, allow its own asks and start sessions as the person, and the record says a person did it. The person rule is unchanged (ADR phase 7 integration amendment 41). Accepted with the other same-user limits: a same-user process can read agentflow's private files (the console registry and control socket, `answer.key`, the session store) and so forge a person's allow or obtain a ticket; the opener's URL is briefly visible in the process list while the browser opens; the opener's desktop variables (`DISPLAY`, `WAYLAND_DISPLAY`, `DBUS_SESSION_BUS_ADDRESS`, `XDG_CURRENT_DESKTOP`) pass; `AGENTFLOW_ACP_SESSION` can be unset by the harness's own shell, so the store caps are what bound a session that starts sessions.
- Phase 7 coordinator decisions in the #138 security review (2026-11-27): a person at the console may always cancel a session, even with `autonomy.actions.ai.cancel: suggest` (stopping is a safety action); `ai status`, `ai respond` and `ai cancel` (CLI, MCP and console routes) see only the caller's repository's sessions; `ai.respond` is not an autonomy action (nothing gates it); a terminal request carrying agent `env` always asks and shows each value; the ADR's "rules match the full line" contradicts its own configuration-key text and demo, so rules still match the program (open question for the owner, ADR amendment 31).
- Phase 7 owner decisions on 2026-11-27: terminal rules match the program name only, and the docs say plainly that allowing a program allows everything it can do; whole-line rules may be considered in phase 11 (ADR amendment 31, resolved). The pseudo-terminal limit stays "Accept and document" (amendment 41). The plugin marketplace rename is not marked breaking.
- The repository was made public on 2026-11-27, after a secret scan and before the clean-up in #130, with approval required for workflow runs from outside contributors, private vulnerability reporting, secret scanning and push protection turned on. The README status row says so; the rest of the clean-up is another session's.
- Phase 7 fixes from the independent re-check of #138 (2026-11-27): the caps count every agentflow home (stubs in the account store); no allow rule applies under an account layer; the account's agentflow home is on the session never-list; reads and writes are pinned to the file and folder the chain classified; the console's serve-child no longer marks a tab as awaited, so auto-open gets its link again (ADR amendments 28, 36, 37 and 39).
- The test cleanup race in `internal/plugin` that failed the first v0.59.0 release run is fixed by #99.
- Issue #129 (consumers keep the old launchers): `agentflow pin` also replaces the four launcher and hook files, but only when a file matches the SHA-256 of a stock file shipped from v0.53.0 on or the current template. Changed files, links and linked folders warn; devflow-era hooks are left out so an unmigrated repository is not switched to agentflow. The Claude Code plugin launcher no longer runs a repository's committed `.agentflow/bin/agentflow`.
- Phase 7 gate findings, fixed in #138 before the merge: `ai run` and `ai status` printed only the kind of most transcript items (such as `[ask]`), and the session list did not name a waiting ask's ID; the foreground prompt now takes an answer only from input typed after it (ADR amendment 44).
- Phase 7 demo differences from the ADR are recorded as amendment 45. The demo and `make e2e` also read the account's real agentflow home through the account layer, and each demo session left a stub record there, by design; every stub was ended and stubs are pruned after an hour.
- The first `develop-p7` attempt would have failed: a README Status row edit sits next to the version line each release rewrites on `main`. `main` was synced into `develop` with a merge commit (#147), and is synced again after v0.61.0.
- Releases up to v0.60.0 were built while the repository was private and have no build attestation, so a first install of them needs `AGENTFLOW_INSECURE_SKIP_ATTESTATION=1`; v0.61.0 on are attested.
- Phase 8 owner decisions on 2026-11-27 (all as recommended): drafting sends context only for a feature the person gave a harness (off by default), with a list of what is sent and secret files left out; agents may request drafts only while agent-started sessions are on, and always need confirmation; the console may start drafts and applies nothing; a draft's harness starts in an empty folder and drafts are allowed in the primary checkout.
- `develop-p7.1` at `e7855e0`, released as v0.62.0 on 2026-11-27: the prompt race fix (#150), the repository clean-up with the MIT license and the `agentflow` marketplace name (#144), the design-system plugin (#146) and setup questions with no default `init.orgs` (#149); #130, #142 and #143 closed. `make check` and `make e2e` 38/38 on that commit; the build attestation verified and a clean first install succeeded. v0.61.0 has the prompt race.
- Left from the clean-up, for phase 11: the session-start hook tests leak state when run repeatedly (`-count=3`); the Codex, Cursor and Copilot manifests of `design-system` are unverified; the `@agentflow` npm name is not claimed; an agent in a pseudo-terminal could answer the first-run setup questions (same limit as the accepted person check).
- Owner decision on 2026-11-27: keep the former brand's colours and palette names in the design system, which was renamed, not redesigned, and is now under the MIT license.
- Phase 8 owner decision on 2026-11-28: an agent's `--yes` is ignored for `ai draft`; `ai run --yes` is unchanged. In both, an agent that ignores its instructions can still answer the question or apply the token itself.
- Phase 8 coordinator decisions: the Jira link agentflow writes is left out of what a `pr` draft sends and added back locally; the console and the CLI offer no copy command on Windows; evidence for criteria that are not met is dropped, and `ac` with nothing met is `invalid`.
- Phase 8 adapter check (read from their published source, not run): `codex-acp` starts outside a git repository at the adapter layer and marks the working folder trusted, with its default mode asking on request inside the workspace; `claude-agent-acp` could not be read; the Codex app server was not checked. No refusal was found, so drafts were not stopped for it. A draft gets an empty folder and every tool call ends it.
- Left from phase 8, for phase 11: flaky tests #162 and #165; an `Issue` field for criteria evidence; `ai draft --dry-run` is refused `feature_off_account` under a temporary home although it sends nothing; the console cannot choose a ticket template or list open review threads; draft view follow-ups from the design review (left-out files scroller at narrow width, the "started without a question" note at `auto` vanishes, no way named to read the content before Send, page jumps after Send, unmarked model words in the command box, small tap targets); a console started under another host name is invisible to `ui --status` and `--stop` (cause inferred); review how released commands quote what they print for pasting, and which secret shapes session transcripts redact; an AI session should name its repository for the boundary hooks (phase 9); a secret already committed under a plain name cannot be recognised by a commit draft.
- Phase 9 owner decisions on 2026-11-28: agentflow adds a `delegate/` worktree in the other repository, only for targets listed in the person's own settings; an agent may start a delegation or compare with limits (it always needs confirmation, writes there ask, only a person allows them, no further delegation); a second opinion goes only to listed harnesses; compare tests run only the person's own test command, when a person confirmed the compare.
- Phase 9 restrictive readings taken by the coordinator (ADR "Phase 9 owner decisions", R1 to R9, still open for the owner): even a person's delegation asks before writes made through agentflow; the account's own settings must also list a target, review harness and test command; a home repository with sessions off blocks delegation; the home cannot answer a delegation's asks; the console requests no reviews; only the person's own `worktree.root` counts; duplicate IDs are refused; `finish` and `sweep` never remove delegate or compare worktrees; delegation needs the account's worktree root to match.
- Phase 9 coordinator rulings (ADR "Phase 9 integration amendments"): R10, `ai compare test` refuses a compare an agent started (`agent_compare`); an absent account home counts as empty lists; a compare run's folder is `<harness>-<id>` (the demo found one kept compare blocked the next); Apple git's installation file is read as system config (the demo found delegate and compare refused everything with Apple git); compare results warn when a harness acted without asking.
- Phase 9 discard: files hidden from `git status` (assume-unchanged, skip-worktree) and commits held only by the worktree's own refs are listed before removal (a second status from a fresh index also catches an edit the worktree's own index hides); a worktree holding a nested `.git` is refused and nothing is removed. The confirmation binds paths and commits, not file contents.
- Left from phase 9, for phase 11: the sessions page lets agent text imitate agentflow notes; tool-call titles keep emoji; right-to-left names are not isolated; "Cancel sent" has no retry; four compare runs wrap 2 by 2 at 1440px; the compare's glance table does not show which run acted without asking, the console does not announce it to screen readers, and the run card's two tags sit apart on wide screens; delegate and compare refuse a submodule or `--separate-git-dir` checkout; safe git does not verify pack contents, and an edit inside an `ident` keyword is not a change to git; fish copy quoting never run; deleting `testing.lock` during tests makes a compare look ended; `ai compare status` silently omits a tampered record; a compare record is not checked against `worktree.root`; `started_by` in `compare.json` can be rewritten by a same-user harness; the `/usr/bin/git` xcrun shim picks git through state a same-user process can write; a global `includeIf` matching only in the new worktree is not seen; commits held only by pseudorefs or reflogs are not listed before removal (git keeps them until gc); files a filter changes, such as Git LFS, can be listed as changed when they are not; a bare repository inside a worktree is listed as files, not refused; a nested repository created between the check and the removal is not seen; flaky under load: `TestCommanderLongTranscriptHistory`, `TestDeclarativePluginWritesWaitForAPerson`, a console `ai.cancel`/`ai.respond` case (with #162, #165, #111).
- `develop-p8.1` at `777248f`, released as v0.63.1 on 2026-11-28 (#178), ahead of phase 9 at the owner's choice: since v0.63.0, hidden characters in AI draft labels and target IDs could join a split secret before it was sent or stored, a repository's `diff.context` could send whole files, and a session's changed file names showed hidden characters as nothing. The build attestation verified and a clean first install succeeded.
- Phase 10A owner decisions after the contract (2026-11-28): the AI panel lane and its design review run on Opus while Fable is out of quota; the breaking provider-defaults follow-up to #183 merges after phase 11.
- Phase 10A coordinator rulings are in the ADR, "Phase 10A amendments from the lanes", rows 9 to 19.
- Open owner question from phase 10A: should the primary checkout also refuse `ai review` and `ai compare`? Both stay as released. Recommended: refuse reviews only.
- Phase 10A reviews caught these before release: a forged `.git` naming a real worktree passed the primary-checkout refusal (#194); the confirmation token did not bind the sanitized `ai send` prompt, forged queue files ran past `max_turns`, requests were served while a session was idle, and reading a FIFO under the turn lock hung cancel (#197); a harness request handled late was allowed without asking, during a replay and between turns (#200).
- Left from phase 10A, for phase 11: turn data on transcript items is not structured (no raised-at turn); the console page waits an hour for a queued turn that was dropped; a request without a read sequence is judged by the running turn (fail closed instead); require a deadline for `LoadSession`; `ai review --send` cuts findings at 4 KiB; the `gitx.PinnedDirs` comment sits between `pinRepo` and its comment; a draft session does not check the primary checkout again at start; a submodule inside a linked worktree is refused and not documented; a same-user process can forge both sides of a worktree's `.git` link; `agentflow start` branches from `main`, not the integration branch.
- Left from #183, for phase 11: the personal-layer warning wording; a kept `repository` value changes meaning when the provider changes; comments are lost when keys are removed; turning `secops` off asks only the normal confirmation.
- New flaky tests: #193 (`TestCommanderLongTranscriptHistory`), #196 (`TestDeliverWithoutDaemonStores`), #201 (`TestHarnessSourceRunTriggers`); with #111, #162 and #165, for phase 11.
- `develop-p10a.1` at `d76a20b` (#203): a docs-only promotion to `main`, with no release.
- Phase 10B owner decisions: only a person adds or changes a harness program (ADR "Phase 10B amendments from the lanes", row 11); the redaction fix (#221) ships with 10B; agent offers follow the stricter shared-file rules (row 36).

Phase 11 backlog (from phases 10A and 10B; the notes above give more detail):

- 10A leftovers: no structured turn data on `AIItem`; the console waits an hour for a dropped queued turn; an absent `ReadSeq` should fail closed; `LoadSession` needs a deadline; `ai review --send` cuts findings at 4 KiB; no second primary-checkout check at draft start; a submodule in a linked worktree is undocumented.
- The #183 leftovers.
- `agentflow start` and `agentflow pr` assume `main`.
- GoReleaser warns on `develop-p*` tags.
- A named pipe at a session's `session.json` hangs history and status.
- A private key split across transcript chunks can show in search.
- Harness rule: a permanently moved `AGENTFLOW_HOME` is not covered; an offered harness can later merge over one with the same ID.
- A folder swap race in the settings save and in plugin removal.
- Redaction: rare terminal codes before a value; changed control file names lose hidden characters instead of marking them.
- Console: repeating a draft request before confirming gets a misleading 409.
- Untested: the New session's terminal path, and terminal-command asks in it.
- UI: the session plan and Reports are not design-reviewed at narrow widths or with a screen reader; a turn's row does not name its requester.
- Flaky tests: #111, #162, #165, #193, #196, #201, #220.
- From the 10B gate: `make e2e` should use the local flow map instead of reading GitHub, and should call `agentflow_ai_harness_add` and check the exact tool count.
- Untested: that `agentflow standup` is unchanged; that no cost reaches a repository store; endless annotation and job-list reads on the `gh` command-line backend; an EOD draft session against the fake agent.
- `make check` skips the browser tests unless `AGENTFLOW_TEST_CHROME` is set, and CI does not set it.
- The CI `no_github` message blames a missing `origin` on GitHub for other causes too.
- Open question for the owner: should the primary checkout also refuse `ai review` and `ai compare`?
- Open question for the owner: should enabling a plugin that adds a harness require a person?

Phase 11 results (2026-11-30). The lists above that were left for phase 11 are settled here: what is not named below was fixed. The ADR's "Phase 11 inventory" gives each item.

Gate and demo:

- `make soak` at full scale passed (macOS, 18 cores): bus 26 s, bus/store 171 s, watch 203 s, webui 13 s, aisession 50 s.
- Demo step 2 was wrong as written: `agentflow start` has no `--json` flag and is refused without a task provider, which the demo repository has not got. Go tests cover the start point. The missing flag is a gap against the CLI rule and is a follow-up. The demo also needed `personal:worktree.root=` and an `ai harnesses --probe` before `ai run`.
- The third of the first three `make check` runs failed on `TestUsageLedger`, which matched the cost digits inside a timestamp; fixed in #304 and the three runs repeated.

Fixed late, found by the phase's reviews and tests:

- Releases with AI sessions, v0.61.0 through v0.67.0, cut a permission request's description at 512 bytes with no mark, removed hidden characters from it and redacted it (option names cut at 128); the console also showed two lines of it until asked. For a harness's own tool the description can be the only account of the action. Fixed in #302 and #301. The description is no longer redacted in the request record or the MCP result, as for the command line since v0.67.0.
- A terminal command that exited quickly could leave its child process running after the session (#303; never released).

Grants outside lane ownership: 11.8, `adapters/codex/plugin-mcp.json`, `internal/setup/launchers.go`, `testdata/stock/v0.61.0/` and the launch files; 11.6, `app.go` gate construction for the account's `approval_window` (#286); 11.7, `JournalRecord.DaemonRestarted` (#288); 11.4, the AI projection's session `feature` (#301); coordinator, `scripts/e2e-claude.sh`, which no longer lets a run fetch the release policy (#296; earlier runs did, with the owner's `gh`).

Coordinator readings:

- An empty `secops` findings list counts as loosening (R36).
- The repository boundary refuses unreadable or too deeply nested command lines, more than 64 git-lookup folders, more than 1024 `cd` and more than 256 KiB (#270).
- An `includeIf` outside a new worktree is treated as a direct entry. Every `ai` write is refused in another repository.
- Q5 is narrower than asked: ASCII and a closed Latin set. Greek, Cyrillic and CJK names still ask; matching them needs `golang.org/x/text`.
- Q6: the personal layer cannot add a mode. An over-cap template object fails like an over-cap string. A request without a host ID is refused.
- After a host rename, plain `agentflow ui` starts a second console.
- A compare keeps the state `testing`; lowering `test_timeout` during a run can end it early. Unparseable compare records are listed as invalid in every repository, without a cap.
- R37 reserved names: bob, cline, cortex, goose, muse, nova. A person enabling an override an agent offered counts as that person's choice and skips the check.
- The deny list for plugins has only the seven names of R38.
- The claude signed-out line was never checked against the real CLI. #242 is only partly closed.

Known limits, not fixed:

- A value padded with spaces can wrap in a terminal onto rows that look like agentflow's own, the command line included.
- Options past the eighth are not shown, although Allow once can pick one when an earlier allow-once has no ID. A request that carries no title shows none, even if an earlier tool call did. A request for a harness's own tool does not show the tool's raw input, and what real adapters put in each is unverified.
- Very large requests cost seconds and memory. Diff paths can pile up across updates (not reproduced; it fails closed without saying so).
- Settings: `sameFolderSince(nil)` accepts a home later created as a link; a reader can block on a swapped FIFO; R36 ignores an empty findings list in provider definitions.
- Terminal rules match the program name as typed. A failed plugin removal leaves `.removing-*`. A panicking write without `AuditByInvoker` gets no outcome audit line. `pre-bash` does not check AI attribution (the `commit-msg` hook strips it), and a quoted `-m "a""$(b)"` validates only the first part.
- The plugins `held` line can quote a fragment of `config.yml`. The daemon holds its lock during each event-store retry. The updater fetches the release policy even with `AGENTFLOW_NO_UPDATE`. The `make e2e` doctor step asks a running console for its status.
- CI runs `scripts/check-agent-docs.sh` but not the new link check. No code reads `atlassian.email`.
- Console: no forced-colours or screen-reader pass; right-to-left folders outside the workspace picker and names inside sentences are not direction-isolated; the page cannot show a draft part's text before Send, or know which words of a command a model wrote; a person's running follow-up turn cannot yet say whether it is draft work; the Configuration editor uses fixed sizes; the delegated view, Providers, Autonomy and the drafts list were not reviewed as pictures. The full table is in `docs/design/ui/review-phase-11.md`.

Deferred from the inventory, with the ADR's reasons: P5.8, P5.13, P5.15, CU.2, CU.3 (an owner task: claim the `@agentflow` npm name), CU.4, P8.2, P8.4, P8.9, P9.7, P9.8, P9.9, P9.13, P9.14, P9.17, P9.19, A.9, #119.2, #119.6, #141.12.

Issues left open: #242 (partly fixed), #243, #244 and #251 (Windows failures); #238 (pull request #240) and #258 (pull request #259), which are other sessions' work and were not part of the program. #259 also has an unfixed review blocker: it reads its opt-in from the uncommitted working copy.

Next, outside the program: the breaking change to provider defaults, which waited for this release.

## Repository tooling · 2026-12-13

Plugin Forge 0.14.0 adds a pinned read-only CI check and a standalone
[pre-commit check](../../knowledge/engineering/guides/plugin-forge.md)
for contributors using repository hooks. The hook requires Node with native
TypeScript support. Release ownership and runtime dependencies stay unchanged.
