/**
 * Example configuration for Helms-AI/agentflow. Nothing here is read from or written to a real
 * repository. In the product these tables come from the daemon: provider definitions, the flow map
 * and the files themselves.
 */
import type { Branch, Conflict, FieldDef, FileDef, HistoryRow, Job, Level, RoleDef, RuleDef, StepDef, StrategyDef, Values, Widget } from './types';

const T = (p: string, label: string, w: Widget, o: Partial<FieldDef> = {}): FieldDef => ({ p, label, w, ...o });

export const LEVELS: Level[] = ['suggest', 'confirm', 'auto'];

const HTTPS = { pat: '^https://[\\w.-]+$', patMsg: 'Use https:// and a host name.', ph: 'https://example.atlassian.net' };
const WINDOW = { pat: '^\\d+(m|h)$', patMsg: 'Use a number and m or h, such as 30m.' };

export const ROLES: RoleDef[] = [
  { id: 'task_management', name: 'Tasks', desc: 'Where tasks live and how their status moves.', def: 'none', steps: ['start', 'commit', 'pr', 'merge', 'stg', 'prod'], prov: {
    'github-issues': { name: 'GitHub Issues', f: [
      T('repository', 'Repository', 'text', { sug: ['Helms-AI/agentflow'], ph: 'this repository', desc: 'owner/name. Empty means this repository.' }),
      T('labels', 'Labels', 'chips', { sug: ['agentflow', 'bug', 'enhancement', 'docs'], desc: 'Only issues that carry these labels.' }),
      T('search/open_only', 'Open issues only', 'toggle', { def: true, adv: true, desc: 'Leave closed issues out of search results.' }),
      T('search/limit', 'Search limit', 'stepper', { def: 30, min: 1, max: 100, adv: true, desc: 'Most issues one search returns.' })] },
    jira: { name: 'Jira', f: [
      T('site', 'Site', 'text', { req: true, ...HTTPS, desc: 'Base address of the Jira site.' }),
      T('projects', 'Projects', 'chips', { sug: ['PLAT', 'INFRA', 'CLOUD'], desc: 'Project keys that tasks may come from.' })] },
    asana: { name: 'Asana', f: [T('project', 'Project', 'text', { req: true, desc: 'Project id or address.' })] },
    filesystem: { name: 'Files on disk', f: [T('root', 'Folder', 'text', { def: '.agentflow/tasks' }), T('scope', 'Scope', 'text', { def: 'default' })] },
    repository: { name: 'Files in a repository', sn: 'Repository files', f: [
      T('repository', 'Repository', 'text', { sug: ['Helms-AI/agentflow'], ph: 'this repository' }), T('branch', 'Branch', 'text', { sug: ['main', 'develop'] }), T('directory', 'Folder', 'text', { sug: ['tasks', 'docs/tasks'] }),
      T('publication', 'Publish by', 'select', { opts: ['pull-request', 'push'], def: 'pull-request' }), T('scope', 'Scope', 'text', { def: 'default' })] },
    none: { name: 'Off', f: [] } } },
  { id: 'knowledge_base', name: 'Knowledge', desc: 'Documents agents search before they start.', def: 'none', steps: ['start'], prov: {
    confluence: { name: 'Confluence', f: [T('site', 'Site', 'text', { req: true, ...HTTPS }), T('publish_spaces', 'Spaces to publish to', 'chips', { sug: ['ENG', 'PLAT'] })] },
    repository: { name: 'Files in a repository', sn: 'Repository files', f: [
      T('repository', 'Repository', 'text', { sug: ['Helms-AI/agentflow'], ph: 'this repository' }), T('branch', 'Branch', 'text', { sug: ['main', 'develop'] }), T('directory', 'Folder', 'text', { def: 'docs', sug: ['docs', 'docs/knowledge'] }),
      T('publication', 'Publish by', 'select', { opts: ['pull-request', 'push'], def: 'pull-request' }), T('format', 'Format', 'select', { opts: ['okf', 'legacy'], def: 'okf', adv: true })] },
    filesystem: { name: 'Files on disk', f: [T('root', 'Folder', 'text', { def: 'docs' }), T('format', 'Format', 'select', { opts: ['okf', 'legacy'], def: 'okf' })] },
    'github-wiki': { name: 'GitHub Wiki', f: [T('repository', 'Repository', 'text', { ph: 'this repository' })] },
    none: { name: 'Off', f: [] } } },
  { id: 'code_hosting', name: 'Code hosting', desc: 'Where branches and pull requests live.', def: 'auto', steps: ['start', 'pr', 'merge'], prov: {
    auto: { name: 'Detect from remote', sn: 'Auto-detect', f: [T('source_remote', 'Push to remote', 'text', { sug: ['origin', 'upstream'], def: 'origin' }), T('target_remote', 'Pull requests against', 'text', { sug: ['origin', 'upstream'], def: 'origin' })] },
    github: { name: 'GitHub', f: [T('source_remote', 'Push to remote', 'text', { sug: ['origin', 'upstream'], def: 'origin' }), T('target_remote', 'Pull requests against', 'text', { sug: ['origin', 'upstream'], def: 'origin' })] },
    none: { name: 'Off', f: [] } } },
  { id: 'devops/checks', name: 'Checks', desc: 'Where check results are read from.', def: 'github', steps: ['checks'], prov: {
    github: { name: 'GitHub checks', sn: 'GitHub', f: [T('repository', 'Repository', 'text', { ph: 'this repository' })] }, none: { name: 'Off', f: [] } } },
  { id: 'secops', name: 'Security', desc: 'Findings that block a merge.', def: 'github', steps: ['checks'], prov: {
    github: { name: 'GitHub security', sn: 'GitHub', f: [
      T('findings', 'Findings', 'chips', { def: ['dependabot', 'code-scanning'], sug: ['dependabot', 'code-scanning', 'secret-scanning'] }),
      T('min_severity', 'Block at severity', 'select', { opts: ['low', 'medium', 'high', 'critical'], def: 'high', desc: 'Findings at this level or above block the merge.' }),
      T('repository', 'Repository', 'text', { ph: 'this repository', adv: true })] },
    none: { name: 'Off', f: [] } } },
  { id: 'devops/releases', name: 'Releases', desc: 'Where releases are published.', def: 'github', steps: ['release'], prov: {
    github: { name: 'GitHub Releases', sn: 'GitHub', f: [T('repository', 'Repository', 'text', { ph: 'this repository' })] }, fixture: { name: 'Fixture file', f: [T('path', 'File', 'text', { req: true })] }, none: { name: 'Off', f: [] } } },
  { id: 'devops/deployments', name: 'Deployments', desc: 'Where deployment events come from.', def: 'github', steps: ['stg', 'prod'], prov: {
    github: { name: 'GitHub Deployments', sn: 'GitHub', f: [T('repository', 'Repository', 'text', { ph: 'this repository' })] }, fixture: { name: 'Fixture file', f: [T('path', 'File', 'text', { req: true })] }, none: { name: 'Off', f: [] } } },
  { id: 'notifications', name: 'Notifications', desc: 'Where delivery news is posted.', def: 'slack', steps: ['merge'], prov: {
    slack: { name: 'Slack', f: [T('destination', 'Channel', 'text', { sug: ['#plat-eng', '#releases'], ph: '#channel' }), T('credential_ref', 'Credential', 'cred', { sug: ['SLACK_BOT_TOKEN', 'SLACK_WEBHOOK_URL'], desc: 'Name of the secret. Never the secret itself.' })] },
    webhook: { name: 'Webhook', f: [T('credential_ref', 'Credential', 'cred', { req: true, sug: ['NOTIFY_WEBHOOK_URL'], desc: 'Name of the secret that holds the address.' })] },
    none: { name: 'Off', f: [] } } },
];

export const STEPS: StepDef[] = [
  { id: 'start', ev: 'branch.created', real: true, name: 'Start work', act: 'start', desc: 'Binds a task, creates the branch and its worktree.', f: [
    T('worktree/base', 'Integration branch', 'branch', { desc: 'New branches start here and pull requests target it.' }),
    T('worktree/root', 'Worktree folder', 'text', { def: '~/.worktrees', sug: ['~/.worktrees', '../worktrees'] }),
    T('worktree/go_work/use', 'Add worktree to go.work', 'toggle', { def: false, adv: true }),
    T('policy/allow_auto_ticket_create', 'Agents may create tasks', 'toggle', { def: false, adv: true, loose: (a, b) => !a && b })] },
  { id: 'commit', ev: 'commit-msg hook', name: 'Commit', act: 'commit', verbs: true, desc: 'Checks every commit message before it is recorded.', f: [
    T('commit/types', 'Allowed types', 'chips', { def: ['feat', 'fix', 'perf', 'refactor', 'docs', 'test', 'build', 'ci', 'chore', 'revert'], sug: ['feat', 'fix', 'perf', 'refactor', 'docs', 'test', 'build', 'ci', 'chore', 'revert', 'style', 'deps'] }),
    T('commit/subject_max', 'Subject length', 'stepper', { def: 72, min: 13, max: 120, desc: 'Longest summary line, in characters.' }),
    T('commit/require_key', 'Require a task key', 'toggle', { def: true, desc: 'Refuse commits with no task key in the scope.' }),
    T('commit/ai_trailer', 'Keep AI attribution trailers', 'toggle', { def: false, adv: true }),
    T('commit/breaking_paths', 'Paths that mean breaking', 'chips', { adv: true, sug: ['api/**', 'proto/**', 'cmd/**'], desc: 'A change here must be marked with !.' })] },
  { id: 'pr', ev: 'pr.opened', real: true, name: 'Pull request', act: 'pr_open', desc: 'Opens a draft pull request into the integration branch.', f: [
    T('policy/protected_branches', 'Protected branches', 'chips', { def: ['main', 'master', 'develop', 'release/*'], sug: ['main', 'develop', 'release/*', 'hotfix/*'], desc: 'Agents never push to these directly.', loose: (a, b) => (a || []).some((x: string) => !(b || []).includes(x)) }),
    T('policy/allow_auto_pr_publication', 'Publish without asking', 'toggle', { def: false, loose: (a, b) => !a && b, desc: 'Mark the pull request ready with no confirmation.' })] },
  { id: 'checks', ev: 'ci', name: 'Checks', act: null, desc: 'Runs tests, lint and security checks on the pull request.', f: [
    T('policy/test_cmd', 'Test command', 'text', { sug: ['make test', 'go test -race ./...'] }),
    T('policy/lint_cmd', 'Lint command', 'text', { sug: ['make lint', 'golangci-lint run'] })] },
  { id: 'merge', ev: 'pr.merged', real: true, name: 'Merge', act: 'finish', drag: true, desc: 'Merges into the integration branch. Drag it to another branch to change the target.', f: [
    T('policy/coordinator_merge', 'Only the coordinator merges', 'toggle', { def: false, loose: (a, b) => a && !b, desc: 'Other agents hand the merge to the coordinator.' }),
    T('policy/allow_agent_promotion', 'Agents may promote', 'toggle', { def: false, adv: true, loose: (a, b) => !a && b })] },
  { id: 'release', ev: 'tag', name: 'Release', act: 'release_publish', desc: 'Derives the next version from commit types and tags it.', f: [
    T('@releases/strategy', 'Branching strategy', 'strategy', { desc: 'Sets the branches, their release channels and where work merges.' }),
    T('policy/max_approval_window', 'Approval stays valid for', 'text', { adv: true, sug: ['15m', '30m', '1h'], ...WINDOW })] },
  { id: 'stg', ev: 'deploy.staging', real: true, name: 'Staging', act: 'transition', desc: 'Moves the task when the build reaches staging.', f: [] },
  { id: 'prod', ev: 'deploy.production', real: true, name: 'Production', act: 'promote', desc: 'Moves the task when the build reaches production.', f: [] },
];

export const VERBS = ['#start', '#review', '#done', '#qa', '#block'];
export const REMOTE_ACTS = ['pr_open', 'finish', 'release_publish', 'transition', 'promote', 'push', 'notify', 'ticket_create'];

export const STRATS: Record<string, StrategyDef> = {
  trunk: { name: 'Trunk', desc: 'One long-lived branch. Releases cut from main.', base: 'main', lanes: [['main', 'default', '', 1], ['release/*', 'release', 'rc', 1], ['hotfix/*', 'hotfix', 'hotfix', 0]] },
  gitflow: { name: 'GitFlow', desc: 'Work merges into develop. Releases promote to main.', base: 'develop', lanes: [['main', 'default', '', 1], ['develop', 'integration', 'alpha', 1], ['release/*', 'release', 'rc', 1], ['hotfix/*', 'hotfix', 'hotfix', 1]] },
  'github-flow': { name: 'GitHub flow', desc: 'Short branches into main. Every merge can ship.', base: 'main', lanes: [['main', 'default', '', 1]] },
  'release-train': { name: 'Release train', desc: 'Main collects work. A release branch leaves on schedule.', base: 'main', lanes: [['main', 'default', 'next', 1], ['release/*', 'release', '', 1]] },
  custom: { name: 'Custom', desc: 'Your own branches and rules.', base: null, lanes: null },
};

export const BRANCH_ROLES = ['default', 'integration', 'release', 'hotfix', 'other'];
const MERGE_LEVELS = ['never', 'ask first', 'automatic'];

export const RULES: RuleDef[] = [
  { k: 'required_checks', label: 'Required checks', w: 'chips', gh: 'required_status_checks.contexts', desc: 'Checks that must pass before a merge.' },
  { k: 'approvals', label: 'Approvals', w: 'stepper', min: 0, max: 6, def: 1, gh: 'required_approving_review_count', desc: 'Reviews needed before a merge.', loose: (a, b) => (+b || 0) < (+a || 0) },
  { k: 'merge_method', label: 'Merge method', w: 'select', opts: ['squash', 'merge', 'rebase'], def: 'squash', gh: 'repository merge settings', desc: 'How pull requests into this branch are merged.' },
  { k: 'agent_merge', label: 'Agent merge', w: 'select', opts: MERGE_LEVELS, def: 'ask first', desc: 'Whether an agent may merge into this branch.', loose: (a, b) => MERGE_LEVELS.indexOf(b) > MERGE_LEVELS.indexOf(a) },
  { k: 'commit_types', label: 'Commit types', w: 'chips', sug: ['feat', 'fix', 'perf', 'docs', 'chore'], desc: 'Only these types may land here.' },
];

export function presetBranches(key: string): Branch[] | null {
  const s = STRATS[key];
  if (!s || !s.lanes) return null;
  const out: Branch[] = s.lanes.map(([name, role, pre]) => ({
    name, role, pre,
    from: role === 'default' ? '' : role === 'hotfix' ? 'main' : s.base === 'develop' && role === 'release' ? 'develop' : 'main',
    target: role === 'default' ? '' : 'main',
    rules: {},
  }));
  const main = out.find((b) => b.role === 'default');
  if (main) main.rules = { required_checks: ['ci / test', 'ci / lint', 'convention'], approvals: 1, merge_method: key === 'gitflow' ? 'merge' : 'squash', agent_merge: 'never' };
  const dev = out.find((b) => b.role === 'integration');
  if (dev) dev.rules = { required_checks: ['ci / test', 'ci / lint', 'convention'], merge_method: 'squash', agent_merge: 'ask first' };
  out.push({ name: 'task/*', role: 'work', pre: 'pr', from: s.base, target: s.base, rules: {} });
  return out;
}

export function presetProtected(key: string): string[] | null {
  const s = STRATS[key];
  return s && s.lanes ? s.lanes.filter((l) => l[3]).map((l) => l[0]) : null;
}

export interface TransDef { opts: string[]; map: boolean; def: Record<string, string> }
export const TRANS: Record<string, TransDef> = {
  jira: { opts: ['To Do', 'In Progress', 'In Review', 'QA', 'Done', 'none'], map: true, def: { 'branch.created': 'In Progress', 'pr.opened': 'In Review', 'pr.merged': 'Done', '#start': 'In Progress', '#review': 'In Review', '#done': 'Done' } },
  asana: { opts: ['To do', 'Doing', 'Review', 'completed', 'none'], map: true, def: { 'branch.created': 'Doing', 'pr.opened': 'Review', 'pr.merged': 'completed', '#done': 'completed' } },
  linear: { opts: ['Backlog', 'In Progress', 'In Review', 'Done', 'none'], map: true, def: { 'branch.created': 'In Progress', 'pr.opened': 'In Review', 'pr.merged': 'Done' } },
  simple: { opts: ['open', 'closed', 'none'], map: false, def: { 'pr.merged': 'closed', '#done': 'closed' } },
};

const JOBS: Job[] = [
  { name: 'lint', stage: 0, on: 'pr.opened', run: 'make lint', timeout: 10, check: 'ci / lint', src: 'imported' },
  { name: 'test', stage: 0, on: 'pr.opened', run: 'go test -race ./...', timeout: 15, check: 'ci / test', src: 'imported' },
  { name: 'convention', stage: 0, on: 'pr.opened', run: 'agentflow lint-msg', timeout: 5, check: 'convention', src: 'imported' },
  { name: 'build', stage: 1, on: 'pr.opened', run: 'make build', timeout: 15, check: 'ci / build', src: 'imported' },
  { name: 'publish-legacy', stage: 2, on: 'pr.merged', run: './scripts/pub.sh "$TARGET"', timeout: 10, check: 'ci / publish-legacy', src: 'imported', opaque: true },
  { name: 'deploy-staging', stage: 2, on: 'deploy.staging', run: 'make deploy ENV=staging', timeout: 20, check: 'ci / deploy-staging', src: 'imported' },
];

export const BASE: Values = {
  'task_management/provider': 'github-issues', 'task_management/settings/repository': 'Helms-AI/agentflow',
  'task_management/settings/transitions/pr.merged': 'closed', 'task_management/settings/transitions/#done': 'none',
  'knowledge_base/provider': 'repository', 'knowledge_base/settings/directory': 'docs/knowledge', 'knowledge_base/settings/publication': 'pull-request',
  'code_hosting/provider': 'auto', 'devops/checks/provider': 'github', 'devops/releases/provider': 'github', 'devops/deployments/provider': 'github',
  'secops/provider': 'github', 'secops/settings/min_severity': 'high',
  'notifications/provider': 'slack', 'notifications/settings/destination': '#releases', 'notifications/settings/credential_ref': 'SLACK_BOT_TOKEN',
  'commit/types': ['feat', 'fix', 'perf', 'refactor', 'docs', 'test', 'build', 'ci', 'chore', 'revert'], 'commit/subject_max': 72, 'commit/ai_trailer': false, 'commit/require_key': false,
  'policy/coordinator_merge': true, 'policy/protected_branches': ['main', 'develop', 'release/*', 'hotfix/*'], 'policy/test_cmd': 'make test', 'policy/lint_cmd': 'make lint',
  'policy/max_autonomy/local': 'auto', 'policy/max_autonomy/remote': 'auto', 'policy/max_autonomy/actions/release_publish': 'confirm', 'policy/max_autonomy/actions/promote': 'suggest',
  'worktree/base': 'develop',
  '@releases/strategy': 'gitflow', '@releases/branches': presetBranches('gitflow'),
  '@personal/autonomy/local': 'auto', '@personal/autonomy/remote': 'confirm', '@personal/approval_window': '30m', '@personal/update/auto': true, '@personal/update/channel': 'stable', '@personal/worktree/root': '~/.worktrees',
  '@pipeline/jobs': JOBS,
};

export const JOB_TEMPLATES: [Job, ...Job[]] = [
  { name: 'security-scan', stage: 0, on: 'pr.opened', run: 'govulncheck ./...', timeout: 10, check: 'ci / security-scan', src: 'agentflow', why: 'Fails the pull request on known vulnerabilities.' },
  { name: 'docs-links', stage: 0, on: 'pr.opened', run: 'make doc-links', timeout: 5, check: 'ci / docs-links', src: 'agentflow', why: 'Catches broken links in docs.' },
  { name: 'e2e', stage: 1, on: 'pr.opened', run: 'make e2e', timeout: 30, check: 'e2e', src: 'agentflow', why: 'Drives the plugin end to end.' },
];

export const CONFLICTS: Conflict[] = [
  { id: 'timeout', job: 'test', key: 'timeout', title: 'Job test: timeout', ours: 15, theirs: 20, merged: 20, unit: ' min',
    why: 'GitHub raised the limit to 20 after two timeouts last week. Agentflow still holds 15.', pick: 'merged' },
  { id: 'run', job: 'test', key: 'run', title: 'Job test: command', ours: 'go test -race ./...', theirs: 'go test -shuffle=on ./...', merged: 'go test -race -shuffle=on ./...', unit: '',
    why: 'Agentflow runs the race detector. GitHub added shuffling and lost -race in the same edit.', pick: 'merged' },
];

export const FILES: [FileDef, ...FileDef[]] = [
  { id: 'config', path: '.agentflow/config.yml', pre: '', desc: 'Providers, commit rules, policy', dest: 'pr' },
  { id: 'releases', path: '.agentflow/releases.yml', pre: '@releases/', desc: 'Strategy, branches, rules', dest: 'pr' },
  { id: 'flowmap', path: 'flow-map.yml', pre: '@flow-map/', desc: 'Events and verbs to task statuses', dest: 'pr' },
  { id: 'pipeline', path: '.agentflow/pipeline.yml', pre: '@pipeline/', desc: 'CI jobs, kept in sync with GitHub', dest: 'pr' },
  { id: 'personal', path: '~/.agentflow/config.yml', pre: '@personal/', desc: 'Your autonomy, updates, worktrees', dest: 'local' },
  { id: 'providers', path: '.agentflow/providers/*.yml', pre: '@providers/', desc: 'Custom provider definitions', dest: 'pr', example: true },
  { id: 'templates', path: '.agentflow/task-templates.json', pre: '@templates/', desc: 'Task templates', dest: 'pr', example: true },
];

export const PERSONAL_FIELDS: FieldDef[] = [
  T('@personal/autonomy/local', 'Autonomy on this machine', 'select', { opts: LEVELS, desc: 'How far agents go for local actions such as commit.' }),
  T('@personal/autonomy/remote', 'Autonomy for remote actions', 'select', { opts: LEVELS, desc: 'How far agents go for actions that leave this machine.' }),
  T('@personal/approval_window', 'Approval stays valid for', 'text', { sug: ['15m', '30m', '1h'], ...WINDOW }),
  T('@personal/update/auto', 'Update automatically', 'toggle', { def: true }),
  T('@personal/update/channel', 'Update channel', 'select', { opts: ['stable', 'beta'] }),
  T('@personal/worktree/root', 'Worktree folder', 'text', { sug: ['~/.worktrees'] }),
];

const higher = (a: Level, b: Level) => LEVELS.indexOf(b) > LEVELS.indexOf(a);
export const POLICY_FIELDS: FieldDef[] = [
  T('policy/max_autonomy/local', 'Ceiling for local actions', 'select', { opts: LEVELS, def: 'auto', loose: higher, desc: 'No person may set a higher level in this repository.' }),
  T('policy/max_autonomy/remote', 'Ceiling for remote actions', 'select', { opts: LEVELS, def: 'auto', loose: higher }),
];

export const EXAMPLE_FIELDS: Record<string, FieldDef[]> = {
  providers: [
    T('@providers/linear/kind', 'linear: kind', 'select', { opts: ['task_management', 'knowledge_base'], def: 'task_management' }),
    T('@providers/linear/api_base', 'linear: API address', 'text', { def: 'https://api.linear.app' }),
    T('@providers/linear/credential_ref', 'linear: credential', 'cred', { def: 'LINEAR_API_KEY', sug: ['LINEAR_API_KEY'] })],
  templates: [
    T('@templates/bug/title', 'bug: title pattern', 'text', { def: 'fix: {summary}' }), T('@templates/bug/labels', 'bug: labels', 'chips', { def: ['bug'] }),
    T('@templates/feature/title', 'feature: title pattern', 'text', { def: 'feat: {summary}' }), T('@templates/feature/labels', 'feature: labels', 'chips', { def: ['enhancement'] })],
};

/** CI minutes for each step, for the Cost lens of the ci-cost plugin. */
export const COST: Record<string, number> = { start: 0, commit: 0, pr: 1, checks: 14, merge: 2, release: 6, stg: 9, prod: 11 };

export const HISTORY: HistoryRow[] = [
  { id: 'v12', when: 'Today 09:14', who: 'you', sum: 'Subject length 100 to 72', pr: '#236', patch: { 'commit/subject_max': 100 } },
  { id: 'v11', when: 'Yesterday 16:40', who: 'you', sum: 'Strategy trunk to GitFlow, base develop', pr: '#231', strategy: 'trunk' },
  { id: 'v10', when: '28 Nov 11:02', who: 'you', sum: 'Security blocks at high, was critical', pr: '#224', patch: { 'secops/settings/min_severity': 'critical' } },
  { id: 'v9', when: '21 Nov 15:27', who: 'you', sum: 'Slack channel #plat-eng to #releases', pr: '#219', patch: { 'notifications/settings/destination': '#plat-eng' } },
];

/** Shared starting points from the configuration repository. Each returns a patch of draft values. */
export const PRESET_LIST = [
  { id: 'strict-review', name: 'Strict review', desc: 'Two approvals, no agent merges, security blocks at medium.' },
  { id: 'solo-trunk', name: 'Solo trunk', desc: 'One branch, no reviews, agents merge after checks.' },
  { id: 'gitflow-rc', name: 'GitFlow with release candidates', desc: 'develop for work, release/* for candidates, main for releases.' },
  { id: 'release-train', name: 'Release train', desc: 'Main collects work. A release branch leaves on schedule.' },
];
