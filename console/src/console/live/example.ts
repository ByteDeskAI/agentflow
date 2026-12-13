/**
 * Example data for the screens that read the daemon: what `api/state` and the stream's states
 * would deliver, for the demo build only. The simulated daemon (daemon.ts) feeds it into the same
 * store fields the real host fills, so the same components show it. Nothing here is real.
 */
import type { LiveStates, LoadedState } from '../host';

export const EXAMPLE_LOADED: LoadedState = {
  root: '/Users/example/agentflow', repository: 'Helms-AI/agentflow', version: '0.69.0', pin: 'v0.69.0',
  branch: 'develop', head: 'a1b2c3d4e5f60718', dirty: true, dirty_count: 2,
  attention: [
    { title: 'Pull request #241 is waiting for review', detail: 'feat(482): add lane layout · Helms-AI/agentflow', url: 'https://github.com/Helms-AI/agentflow/pull/241' },
    { title: 'Checks failed on #240', detail: 'convention · 1 commit message refused' },
  ],
  config: { problems: [], files: [{ path: '.agentflow/config.yml', kind: 'Repository', editable: true, content: 'worktree:\n  base: develop\n', digest: 'example-revision' }], providers: { roles: [
    { role: 'code_hosting', selected: 'github' }, { role: 'task_management', selected: 'linear' }, { role: 'knowledge_base', selected: '' },
    { role: 'devops.checks', selected: 'github' }, { role: 'devops.releases', selected: 'github' }, { role: 'notifications', selected: 'slack' },
  ] } },
};

const base = { branch: 'develop', head: 'a1b2c3d', oid: 'a1b2c3d4e5f60718293a4b5c6d7e8f9012345678', detached: false, upstream: { name: 'origin/develop', ahead: 0, behind: 0 }, changed: 2, staged: 0, unstaged: 2, untracked: 0, operation: '', task: '', config: { valid: true, problems: [] as string[] } };

/** The "overview" state, one frame after another: the changes a reader would see arrive live. */
const OVERVIEW = [
  base,
  { ...base, staged: 1, unstaged: 1 },
  { ...base, branch: 'feat/482-flow-editor', head: 'c4d5e6f', oid: 'c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f7', upstream: { name: 'origin/feat/482-flow-editor', ahead: 1, behind: 0 }, changed: 0, staged: 0, unstaged: 0, task: 'Helms-AI/agentflow#482' },
  { ...base, branch: 'feat/482-flow-editor', head: 'c4d5e6f', upstream: { name: 'origin/feat/482-flow-editor', ahead: 1, behind: 2 }, changed: 0, staged: 0, unstaged: 0, operation: 'rebase' },
  { ...base, changed: 1, staged: 0, unstaged: 0, untracked: 1, config: { valid: false, problems: ['commit.types must be a list'] } },
];

const at = (ms: number) => new Date(Date.now() + ms).toISOString();
const pull = (number: number, title: string, extra: Record<string, unknown>) => ({ number, title, url: 'https://github.com/Helms-AI/agentflow/pull/' + number, state: 'open', draft: false, head_ref: 'feat/' + number, base_ref: 'develop', author: 'ryanhelms', ...extra });

/** The "activity" state: pull requests, issues, recent commits and stopped hooks. */
const activity = (n: number) => ({
  pulls: [
    pull(241, 'feat(482): add lane layout', { review_decision: n % 3 ? 'approved' : 'review_required', merge_state: 'clean', ci: n % 3 === 1 ? 'pending' : 'success', worktree: 'main' }),
    pull(240, 'fix(479): keep the base lane next to work', { ci: 'failure', failed: ['convention'], merge_state: 'blocked' }),
    pull(242, 'docs: describe the flow editor', { draft: true, depends_on: 241, base_ref: 'feat/241' }),
  ],
  issues: [{ number: 482, title: 'Flow editor', url: 'https://github.com/Helms-AI/agentflow/issues/482', state: 'open', labels: ['console'], assignees: ['ryanhelms'], worktree: 'main' }],
  recent: [
    ...(n % 2 ? [{ event_id: 'c' + n, type: 'commit.created', time: at(-5000), worktree: 'main', commit: { oid: '5e6f7a8b9c0d', branch: 'feat/482-flow-editor', subject: 'feat(482): add lane layout', type: 'feat', scope: '482' } }] : []),
    { event_id: 'c0', type: 'commit.created', time: at(-900000), worktree: 'main', commit: { oid: '9f8e7d6c5b4a', branch: 'develop', subject: 'fix(479): keep base lane next to work', type: 'fix', scope: '479' } },
    { event_id: 'h0', type: 'hook.ran', time: at(-1800000), worktree: 'main', hook: { hook: 'commit-msg', client: 'claude-code', outcome: 'blocked', reason: 'convention', duration_ms: 12 } },
  ],
  github: { state: 'ok' }, handoff: '',
});

// the approval's times are fixed when the page opens, so its countdown runs
const ASKED = at(-60000), DUE = at(240000);
/** The "approvals" state: one request that waits, then is approved and used. */
const approvals = (n: number) => {
  const push = { operation_id: 'op_' + '4'.repeat(32), action: 'push', class: 'remote', client: 'claude-code', policy_source: '.agentflow/config.yml', issued_at: ASKED, expires_at: DUE };
  const used = { operation_id: 'op_' + '1'.repeat(32), action: 'commit', class: 'local', client: 'claude-code', policy_source: '.agentflow/config.yml', issued_at: at(-3600000), expires_at: at(-3300000), state: 'consumed' };
  const step = n % 4;
  return step < 2 ? { open: [{ ...push, state: step ? 'approved' : 'pending' }], recent: [used] } : { open: [], recent: [{ ...push, state: 'consumed' }, used] };
};

const stepOf = (id: string, type: string, state: string, ms: number, code?: string) => ({ event_id: id, seq: 1, type, time: at(ms), state, ...(code ? { code } : {}) });
/** The "timeline" state: one operation per row. The push waits for the approval of the example above, then is applied. */
const timeline = (n: number) => {
  const step = n % 4;
  const push = {
    id: 'op_' + '4'.repeat(32), operation: 'push', action: 'push', class: 'remote', client: 'claude-code', worktree: 'main', subject: 'Push feat/482-flow-editor', task: 'Helms-AI/agentflow#482', branch: 'feat/482-flow-editor',
    state: step === 0 ? 'awaiting_approval' : step === 1 ? 'approved' : 'applied', started: ASKED, updated: at(-1000),
    ...(step < 2 ? { approval: { state: step ? 'approved' : 'pending', expires_at: DUE } } : {}),
    steps: [stepOf('p1', 'op.requested', 'requested', -60000), stepOf('p2', 'op.awaiting_approval', 'awaiting_approval', -59000), ...(step > 0 ? [stepOf('p3', 'approval.resolved', 'approved', -20000)] : []), ...(step > 1 ? [stepOf('p4', 'op.applied', 'applied', -5000)] : [])],
    links: step > 1 ? [{ kind: 'branch', id: 'feat/482-flow-editor', url: 'https://github.com/Helms-AI/agentflow/tree/feat/482-flow-editor' }] : [],
  };
  return { operations: [
    push,
    { id: 'op-commit', operation: 'commit', action: 'commit', class: 'local', client: 'cli', worktree: 'main', subject: 'feat(482): add lane layout', state: 'applied', started: at(-900000), updated: at(-899000),
      steps: [stepOf('c1', 'op.requested', 'requested', -900000), stepOf('c2', 'op.applied', 'applied', -899000)],
      links: [{ kind: 'commit', id: '5e6f7a8b9c0d1e2f3a4b', url: 'https://github.com/Helms-AI/agentflow/commit/5e6f7a8b9c0d1e2f3a4b' }, { kind: 'task', id: 'Helms-AI/agentflow#482', url: 'https://github.com/Helms-AI/agentflow/issues/482' }],
      annotations: [{ event_id: 'a1', plugin: 'linear-tasks', level: 'info', text: 'Moved the task to In Review.', time: at(-898000) }] },
    { id: 'op-pr', operation: 'pr.open', action: 'pr_open_draft', class: 'remote', client: 'codex', worktree: 'docs', subject: 'Open the docs pull request', state: 'failed', code: 'operation_changed', started: at(-1800000), updated: at(-1799000),
      steps: [stepOf('f1', 'op.requested', 'requested', -1800000), stepOf('f2', 'op.failed', 'failed', -1799000, 'operation_changed')] },
  ] };
};

/** Worker requests, as `api/activity` would report them to a tab that Agent Commander opened. */
export const EXAMPLE_REQUESTS = [{ title: 'Worker asks: which base branch?', detail: 'feat/482-flow-editor · asked 2 minutes ago', run_id: 'run-example', request_id: 'req-example' }];

/** The stream states at step `n` of the example. */
export function exampleStates(n: number): LiveStates {
  return { overview: OVERVIEW[n % OVERVIEW.length], activity: activity(n), approvals: approvals(n), timeline: timeline(n), tabs: null, ai: exampleAI(n), harnesses: { detector: true, auto_probe: true, checked_at: at(-5000), registry: { agents: 2 }, harnesses: [
    { id: 'gemini', name: 'Gemini CLI', kind: 'native', state: 'native', code: 'ok', command: 'gemini', path: '~/.local/bin/gemini', probe: { status: 'ok', code: 'ok', probed_at: at(-60000), duration_ms: 500 }, auth: { status: 'unknown', code: 'no_check' } },
    { id: 'cursor', name: 'Cursor', kind: 'native', state: 'native', code: n % 2 ? 'ok' : 'not_probed', command: 'cursor-agent', probe: n % 2 ? { status: 'ok', code: 'ok', probed_at: at(-5000) } : { status: 'none', code: 'not_probed' }, auth: { status: 'unknown', code: 'no_check' } },
  ] }, plugins: { host: true, plugins: [{ id: 'timeline-notes', name: 'Timeline notes', version: '1.0.0', tier: 'declarative', enabled: true, state: n % 3 === 1 ? 'degraded' : 'running', description: 'Adds notes to the timeline.', extensions: [], permissions: { subscribe: [], publish: [], invoke: [] } }], dead_letters: [] }, settings: { revisions: { personal: "p1", repo: "r" + (n % 2) }, catalog_revision: "sha256:fixture-1", values: [
    { id: 'repo:task_management.provider', layer: { set: true, json: 'github-issues' }, effective: { set: true, json: 'github-issues' }, source: 'repo', active: true },
    { id: 'repo:commit.subject_max', layer: { set: true, json: n % 2 ? 80 : 72 }, effective: { set: true, json: n % 2 ? 80 : 72 }, source: 'repo', active: true },
    { id: 'repo:commit.require_key', layer: { set: true, json: false }, effective: { set: true, json: false }, source: 'repo', active: true },
  ], problems: [], branch: "develop", protected: false } };
}

/** Example AI projection, delivered through the same store field as the live stream. */
function exampleAI(n: number) {
  return { running: 1, max_running: 2,
    features: [{ id: 'commit', label: 'Commit message', harness: 'example', harness_name: 'Example agent', available: true }, { id: 'standup', label: 'Standup summary', harness: 'example', available: true }],
    drafts: [{ session: 'ais_' + '2'.repeat(32), feature: 'commit', harness: 'example', state: 'ready', started_by: 'person', created_at: at(-1200000), draft: { session: 'ais_' + '2'.repeat(32), feature: 'commit', state: 'ready', candidates: [{ operation: 'commit.prepare', cli: ['agentflow', 'commit', '--prepare', '-m', 'feat: improve greeting'], fields: [{ name: 'message', label: 'Message', value: 'feat: improve greeting' }] }] } }, { session: 'ais_' + '5'.repeat(32), feature: 'standup', harness: 'example', state: 'ready', started_by: 'person', created_at: at(-1800000), draft: { session: 'ais_' + '5'.repeat(32), feature: 'standup', state: 'ready', report: 'Yesterday: reviewed the greeting.\nToday: run the tests.\nBlocked: nothing.' } }],
    delegations: [{ id: 'aid_' + '1'.repeat(16), target: 'example-service', harness: 'example', harness_name: 'Example agent', state: n % 2 ? 'running' : 'creating', started_by: 'person', created_at: at(-90000), asks: 0 }],
    compares: [{ id: 'aic_' + '1'.repeat(16), branch: 'feat/example', base: 'abc1234', state: 'running', started_by: 'person', created_at: at(-120000), tests: 'not_run: needs_person', runs: [{ harness: 'example', harness_name: 'Example agent', session: 'ais_' + '3'.repeat(32), state: 'running', asks: 0, files: [] }] }],
    history: [{ session: 'ais_' + '4'.repeat(32), harness: 'example', harness_name: 'Example agent', branch: 'feat/example', code: 'end_turn', started_by: 'person', created_at: at(-3600000), ended_at: at(-3500000), prompt: 'Review the greeting.', transcript: true, resumable: true }],
    usage: { since: at(-86400000), sessions: 3, rows: [{ feature: 'run', harness: 'example', harness_name: 'Example agent', sessions: 3, duration_ms: 180000, failed: 0 }] },
    sessions: [{
    id: 'ais_' + '1'.repeat(32), harness: 'example', harness_name: 'Example agent',
    state: 'running', started_by: 'person', client: 'cli', branch: 'feat/example',
    created_at: at(-600000), prompt: 'Improve the greeting and run the tests.',
    plan: [{ content: 'Read the greeting', status: 'completed' }, { content: 'Run the tests', status: 'in_progress' }],
    items: [{ seq: 1, kind: 'message', text: n % 2 ? 'The tests are running.' : 'I am reviewing the greeting.' }],
    tool_calls: [], terminals: [], asks: [], counters: {},
  }] };
}
