/**
 * SDK part "config": the draft of every configuration file, its undo history, validation and save.
 *
 * It is headless. Interface components read `store` and call commands; nothing else may change the
 * draft. Each command names the CLI command and MCP tool that do the same thing, so the CLI log is
 * a Wire Tap over the bus and parity is part of the contract.
 *
 * GoF: Memento (undo snapshots), Command (every change). EIP: Event-Driven Consumer for its seams.
 */
import { command, createStore, definePart, event, seam, t, type CommandCall, type PartContext } from '../core';
import { BASE, BRANCH_ROLES, CONFLICTS, HISTORY, JOB_TEMPLATES, STRATS, TRANS, presetBranches, presetProtected } from './data';
import { cap, clone, dot, eq, fileFlag, fileOf, modelOf, setDeep, shq, type Model } from './model';
import { presetOf, presetPatch } from './save';
import type { Branch, Diag, DraftState, Extensions, FieldDef, Job, Outcome, ProviderDef, RevertSpec, Values } from './types';
import { effectiveValues, realConfig, realValues, type RealConfig } from './real';
import type { HostApi } from '../../console/host';

/* ── contract: events ── */
const TEXT = t.opt(t.doc(t.string, 'One line for people.'));
export const fieldChanged = event('draft.field.changed', { path: t.string, file: t.string, text: TEXT },
  { title: 'A value in the draft changed', desc: 'Nothing is saved yet.', example: { path: 'commit.subject_max', file: '.agentflow/config.yml' } });
export const draftUndone = event('draft.change.undone', { label: t.string, text: TEXT }, { title: 'A change was undone', example: { label: 'Change commit.subject_max' } });
export const draftRedone = event('draft.change.redone', { label: t.string, text: TEXT }, { title: 'A change was redone', example: { label: 'Change commit.subject_max' } });
export const saveStep = event('draft.save.step', { step: t.string, index: t.number, text: TEXT }, { title: 'One step of a save finished', example: { step: 'Build the file preview', index: 1 } });
export const draftSaved = event('draft.saved', { changes: t.number, files: t.list(t.string), pull_request: t.opt(t.number), branch: t.opt(t.string), text: TEXT },
  { title: 'The draft was saved', desc: 'Repository files go into a draft pull request. The personal file is saved on this machine.', example: { changes: 2, files: ['.agentflow/config.yml'], pull_request: 242, branch: 'agentflow/config-242' } });
export const saveUndone = event('draft.save.undone', { text: TEXT }, { title: 'A save was undone', example: {} });
export const conflictsResolved = event('draft.conflicts.resolved', { picks: t.map(t.enum('ours', 'theirs', 'merged')), text: TEXT },
  { title: 'CI conflicts were resolved in the draft', example: { picks: { timeout: 'merged', run: 'merged' } } });
export const dryStarted = event('ci.dryrun.started', { level: t.enum('static', 'local', 'branch'), jobs: t.number, text: TEXT }, { title: 'A pipeline dry run started', example: { level: 'static', jobs: 6 } });
export const dryFinished = event('ci.dryrun.finished', { level: t.enum('static', 'local', 'branch'), warnings: t.number, results: t.map(t.object({ state: t.enum('ok', 'skip', 'warn'), text: t.string })), text: TEXT },
  { title: 'A pipeline dry run finished', example: { level: 'static', warnings: 0, results: { lint: { state: 'ok', text: 'valid' } } } });
export const stepReported = event('ci.step.reported', { job: t.string, repository: t.string, text: TEXT }, { title: 'An unknown CI step was reported', desc: 'A job for the learning queue was sent with it.', example: { job: 'publish-legacy', repository: 'Helms-AI/agentflow' } });
export const pipelineImported = event('ci.pipeline.imported', { jobs: t.number, understood: t.number, text: TEXT }, { title: 'The workflow files were read again', example: { jobs: 6, understood: 5 } });

/* ── contract: seams ── */
export interface ProviderItem { role: string; id: string; def: ProviderDef }
export interface FieldItem { role: string; provider: string; field: FieldDef }
export interface RecognizerItem { name: string }
/** A save check may add findings. It can never remove one, so a plugin can only make save stricter. */
export interface SaveCheckItem { title: string; check(model: Model): Diag[] }

export const providerSeam = seam<ProviderItem>('config.provider', { title: 'Provider for a role', seam: 'contribution', desc: 'Add a provider, with its settings, to one role such as Tasks.',
  fields: { role: t.string, id: t.string, def: t.object({ name: t.string, f: t.list(t.object()) }) }, example: { role: 'task_management', id: 'linear', def: { name: 'Linear', f: [] } } });
export const fieldSeam = seam<FieldItem>('config.field', { title: 'Setting of a provider', seam: 'contribution', desc: 'Add a setting to an existing provider. It gets the same form, checks and save path.',
  fields: { role: t.string, provider: t.string, field: t.object({ p: t.string, label: t.string, w: t.enum('text', 'chips', 'toggle', 'stepper', 'select', 'cred') }) }, example: { role: 'task_management', provider: 'jira', field: { p: 'fields/story_points', label: 'Story points field', w: 'text' } } });
export const recognizerSeam = seam<RecognizerItem>('config.recognizer', { title: 'Pipeline reader', seam: 'contribution', desc: 'Read and write one more kind of CI file for the two-way sync.', fields: { name: t.string }, example: { name: 'GitLab CI' } });
export const saveCheckSeam = seam<SaveCheckItem>('config.save-check', { title: 'Check before save', seam: 'hook', desc: 'Join the checks that run before a save. A check can add a finding that blocks the save. It cannot remove one.',
  fields: { title: t.string }, example: { title: 'CI budget' } });

const NO_EXT: Extensions = { providers: [], fields: [], recognizers: [] };

const DRY_MS = { static: 280, local: 680, branch: 940 };
const wait = (ms: number) => new Promise<void>((r) => setTimeout(r, ms));

function initial(): DraftState {
  return {
    V: clone(BASE), saved: clone(BASE), undo: [], redo: [], conflicts: CONFLICTS.map((c) => c.id), notes: {}, added: {}, saves: 0,
    history: HISTORY, reported: {}, dry: null, dryLevel: 'static', ext: NO_EXT,
  };
}

export interface Notice { text: string; ms?: number; action?: { label: string; command: string; input?: unknown } }

function setup(ctx: PartContext) {
  const { port } = ctx;
  const store = createStore<DraftState>(initial());
  const model = (): Model => modelOf(store.get());
  let checks: Array<{ plug: string; item: SaveCheckItem }> = [];
  let lastSave: { saved: Values; history: DraftState['history'] } | null = null;
  // The real host starts after this part. Attach when it becomes available.
  let real: RealConfig | null = null;
  let stopRealSync: (() => void) | null = null;
  let stopHostSync: (() => void) | null = null;
  const attachReal = () => {
    if (real || !ctx.sdk.has('daemon')) return;
    const host = ctx.sdk.use<HostApi>('daemon');
    if (host.store.get().real) {
      real = realConfig(host);
      let lastDocuments: unknown, lastSettings: unknown, lastBranch = '';
      const sync = () => {
        const actual = real?.store.get();
        if (!actual) return;
        const branch = host.store.get().branch;
        const settings = host.store.get().live.settings;
        if (actual.documents === lastDocuments && branch === lastBranch && settings === lastSettings) return;
        lastDocuments = actual.documents; lastBranch = branch; lastSettings = settings;
        const V = realValues(actual.documents, branch), saved = realValues(actual.originals, branch);
        const schemas = Object.fromEntries(Object.entries(actual.documents).map(([path, doc]) => [path, doc.schema]));
        const effective = effectiveValues(host.store.get().loaded?.config?.core);
        for (const role of host.store.get().loaded?.config?.providers?.roles || []) {
          if (role.selected) effective[role.role.replace('.', '/') + '/provider'] = role.selected;
        }
        const rows = (settings as { values?: Array<{ id?: string; effective?: { set?: boolean; redacted?: boolean; json?: unknown } }> } | null)?.values;
        if (Array.isArray(rows)) for (const row of rows) {
          if (typeof row.id === 'string' && row.id.startsWith('personal:') && row.effective?.set && !row.effective.redacted) effective['@personal/' + row.id.slice(9).replace(/\./g, '/')] = row.effective.json;
        }
        store.set((current) => ({ ...current, V, saved, effective, schemas, real: true, conflicts: [], history: [] }));
      };
      stopRealSync = real.store.subscribe(sync);
      stopHostSync = host.store.subscribe(sync);
      sync();
    }
  };
  ctx.onStop(ctx.sdk.subscribe(attachReal));
  ctx.onStop(() => { stopRealSync?.(); stopHostSync?.(); real?.stop(); });
  attachReal();

  /** Tell the person, when an interface is present. The config part also runs without one. */
  const notify = (n: Notice | string) => { if (ctx.has('ui')) port.request('ui.toast', typeof n === 'string' ? { text: n } : n); };
  const UNDO = { label: 'Undo', command: 'config.undo' };

  /* Memento: whole-draft snapshots, typing coalesced by key */
  function commit(next: Partial<DraftState>, o: { label: string; key?: string | null; path?: string | null; quiet?: boolean }): void {
    const cur = store.get();
    if (real && next.V) {
      const bridge = real;
      const changed = [...new Set([...Object.keys(cur.V), ...Object.keys(next.V)])].filter((path) => !eq(cur.V[path], next.V?.[path]));
      const path = changed[0];
      if (changed.length !== 1 || path === undefined || path === '@releases/branches' || path === '@pipeline/jobs') {
        notify('This diagram action cannot be mapped to one repository field. Edit the file directly.'); return;
      }
      const file = fileOf(path), keys = path.slice(file.pre.length).split('/');
      const current = bridge.store.get();
      if (current.busy || current.status !== 'ready' || !current.files.some((f) => f.path === file.path && f.editable)) {
        notify('The repository file is not ready for editing.'); return;
      }
      const value = next.V[path];
      void bridge.edit(file.path, keys, value).catch((error: unknown) => notify(error instanceof Error ? error.message : String(error)));
      return;
    }
    const now = Date.now(), top = cur.undo[cur.undo.length - 1];
    let undo = cur.undo, redo = cur.redo;
    if (o.key && top && top.key === o.key && now - (top.t || 0) < 1500) undo = [...cur.undo.slice(0, -1), { ...top, t: now }];
    else { undo = [...cur.undo, { v: JSON.stringify(cur.V), c: cur.conflicts, label: o.label, key: o.key, t: now }].slice(-100); redo = []; }
    store.set({ ...cur, ...next, undo, redo });
    if (o.path && !o.quiet) port.publish(fieldChanged, { path: dot(o.path), file: fileOf(o.path).path, text: dot(o.path) });
  }
  const editList = <T extends { name: string }>(p: string, fn: (l: T[]) => T[] | void, label: string, key?: string | null) => {
    const l = clone((store.get().V[p] || []) as T[]);
    const V = { ...store.get().V, [p]: fn(l) || l };
    commit({ V }, { label, key: key || null, path: p });
  };
  const editBranch = (name: string, fn: (b: Branch, l: Branch[]) => void, label?: string, key?: string | null) =>
    editList<Branch>('@releases/branches', (l) => { const b = l.find((x) => x.name === name); if (b) { b.rules = b.rules || {}; fn(b, l); } }, label || 'Edit ' + name, key);
  const editJob = (name: string, fn: (j: Job, l: Job[]) => void, label?: string, key?: string | null) =>
    editList<Job>('@pipeline/jobs', (l) => { const j = l.find((x) => x.name === name); if (j) fn(j, l); }, label || 'Edit job ' + name, key);
  const patchValues = (values: Values, label: string) => {
    const V = { ...store.get().V };
    for (const p in values) { if (values[p] === undefined) delete V[p]; else V[p] = clone(values[p]); }
    commit({ V }, { label, key: null, path: Object.keys(values)[0] });
  };
  /** After a branch edit: the strategy becomes Custom when the branches no longer match its preset. */
  const markCustom = () => {
    if (real) return;
    const m = model();
    if (m.get('@releases/strategy') === 'custom') return;
    const sig = (l: Branch[]) => l.map((b) => b.name + ':' + b.role + ':' + b.pre).sort().join('|');
    if (sig(presetBranches(m.get('@releases/strategy')) || []) !== sig(m.branches())) {
      store.set((s) => ({ ...s, V: { ...s.V, '@releases/strategy': 'custom' } }));
      notify('Strategy is now Custom. The branches no longer match a preset.');
    }
  };
  const refuse = (reason: string): Outcome => { notify(reason); return { ok: false, reason }; };
  const OK: Outcome = { ok: true };

  const commands = ctx.commands({
    set: command<{ path: string; value?: unknown; label?: string; key?: string | null }, boolean>({
      title: 'Set or clear one value in the draft', write: true, cli: 'agentflow config set PATH VALUE', mcp: 'agentflow_config',
      fields: { path: t.string, value: t.opt(t.any), label: t.opt(t.string) },
      line: (i) => (i.value === undefined ? `agentflow config unset ${dot(i.path)}${fileFlag(i.path)}` : `agentflow config set ${dot(i.path)} ${shq(i.value)}${fileFlag(i.path)}`),
      run(i) {
        const cur = store.get();
        if (eq(cur.V[i.path], i.value)) return false;
        const V = { ...cur.V };
        if (i.value === undefined) delete V[i.path]; else V[i.path] = i.value;
        commit({ V }, { label: i.label || 'Change ' + dot(i.path), key: i.key === undefined ? i.path : i.key, path: i.path });
        return true;
      },
    }),
    patch: command<{ values: Values; label: string; line?: string }, void>({
      title: 'Change several values in one step', write: true, cli: 'agentflow config apply', mcp: 'agentflow_config_apply',
      fields: { values: t.map(t.any), label: t.string }, line: (i) => i.line,
      run(i) { patchValues(i.values, i.label); },
    }),
    setBase: command<{ name: string; label?: string }, boolean>({
      title: 'Change the branch that work merges into', write: true, cli: 'agentflow config set worktree.base NAME', mcp: 'agentflow_config',
      fields: { name: t.string }, line: (i) => `agentflow config set worktree.base ${i.name}`,
      run(i) {
        if (model().get('worktree/base') === i.name) return false;
        commit({ V: { ...store.get().V, 'worktree/base': i.name } }, { label: i.label || 'Merge work into ' + i.name, key: null, path: 'worktree/base' });
        return true;
      },
    }),
    setStrategy: command<{ key: string }, boolean>({
      title: 'Change the branching strategy', desc: 'Sets the branches, the protected list and the integration branch. Rules on branches that stay are kept.',
      write: true, cli: 'agentflow release strategy KEY', mcp: 'agentflow_release_strategy', fields: { key: t.string }, line: (i) => `agentflow release strategy ${i.key}`,
      run(i) {
        const s = STRATS[i.key], m = model();
        if (!s || m.get('@releases/strategy') === i.key) return false;
        const p: Values = { '@releases/strategy': i.key };
        if (s.lanes) {
          const old = m.branches(), nb = presetBranches(i.key) as Branch[];
          nb.forEach((b) => { const o = old.find((x) => x.name === b.name); if (o && o.rules && Object.keys(o.rules).length) b.rules = clone(o.rules); });
          p['@releases/branches'] = nb; p['policy/protected_branches'] = presetProtected(i.key); p['worktree/base'] = s.base;
        }
        patchValues(p, 'Strategy: ' + s.name);
        return true;
      },
    }),
    switchProvider: command<{ role: string; to: string }, boolean>({
      title: 'Change the provider of a role', desc: 'Settings the new provider also has are kept. The rest are removed from the draft.',
      write: true, cli: 'agentflow setup providers --role ROLE --provider NAME', mcp: 'agentflow_setup_providers', fields: { role: t.string, to: t.string },
      line: (i) => `agentflow setup providers --role ${i.role.replace('/', '.')} --provider ${i.to}`,
      run({ role, to }) {
        if (real) {
          const bridge = real;
          void bridge.switchProvider(role.replace('/', '.'), to).catch((error: unknown) => notify(error instanceof Error ? error.message : String(error)));
          return true;
        }
        const m = model(), V = store.get().V, from = m.prov(role);
        if (from === to) return false;
        const r = m.roleOf(role), nf = new Set((r.prov[to] || { f: [] }).f.map((f) => f.p));
        const kept: string[] = [], removed: string[] = [], p: Values = { [role + '/provider']: to }, pre = role + '/settings/';
        for (const k in V) {
          if (!k.startsWith(pre)) continue;
          const rest = k.slice(pre.length);
          if (rest.startsWith('transitions/')) {
            const keep = to !== 'none' && !TRANS[to], nm = 'status move on ' + rest.slice(12);
            if (keep) kept.push(nm); else { removed.push(nm); p[k] = undefined; }
            continue;
          }
          if (nf.has(rest)) kept.push(rest); else { removed.push(rest); p[k] = undefined; }
        }
        if (role === 'task_management') {
          const nk = to === 'none' ? null : TRANS[to] ? to : 'simple', nt = nk ? TRANS[nk] : undefined;
          for (const k in V) if (k.startsWith('@flow-map/defaults/') && (!nt || !nt.map || !nt.opts.includes(V[k]))) { removed.push('status move on ' + k.split('/').pop()); p[k] = undefined; }
        }
        store.set((s) => ({ ...s, notes: { ...s.notes, [role]: { from, to, kept, removed } } }));
        patchValues(p, `${r.name}: ${(r.prov[to] || { name: to }).name}`);
        return true;
      },
    }),
    addBranch: command<{ name: string; role: string }, Outcome>({
      title: 'Add a branch to the flow', write: true, cli: 'agentflow release branch add NAME --role ROLE', mcp: 'agentflow_release_branch',
      fields: { name: t.string, role: t.enum(...BRANCH_ROLES) }, line: (i) => `agentflow release branch add ${i.name.trim()} --role ${i.role}`,
      run(i) {
        const name = (i.name || '').trim(), m = model();
        if (!name) return refuse('Give the branch a name.');
        if (!/^[\w./*-]+$/.test(name)) return refuse('Use letters, digits, and . / * - only.');
        if (m.branches().some((b) => b.name === name)) return refuse(`${name} already exists.`);
        const d = m.defaultBranch().name;
        editList<Branch>('@releases/branches', (l) => { l.splice(l.length - 1, 0, { name, role: i.role, pre: '', from: d, target: d, rules: {} }); }, 'Add branch ' + name);
        markCustom();
        return OK;
      },
    }),
    removeBranch: command<{ name: string }, Outcome>({
      title: 'Remove a branch from the flow', write: true, cli: 'agentflow release branch remove NAME', mcp: 'agentflow_release_branch',
      fields: { name: t.string }, line: (i) => `agentflow release branch remove ${i.name}`,
      run({ name }) {
        const m = model();
        if (m.baseBranch().name === name) return refuse(`Work merges into ${name}. Move Merge to another branch first.`);
        const V = { ...store.get().V, '@releases/branches': m.branches().filter((b) => b.name !== name), 'policy/protected_branches': ((m.get('policy/protected_branches') || []) as string[]).filter((x) => x !== name) };
        commit({ V }, { label: 'Remove branch ' + name, key: null, path: '@releases/branches' });
        markCustom();
        notify({ text: `Removed ${name}.`, action: UNDO });
        return OK;
      },
    }),
    branchSet: command<{ name: string; key: string; value?: unknown; label?: string; hard?: boolean }, Outcome>({
      title: 'Change one setting or rule of a branch', desc: 'Keys: role, pre, or rules.<rule>. Leave the value out to remove a rule.', write: true,
      cli: 'agentflow release branch set NAME KEY VALUE', mcp: 'agentflow_release_branch', fields: { name: t.string, key: t.string, value: t.opt(t.any) },
      line: (i) => (i.value === undefined ? `agentflow release branch unset ${i.name} ${i.key}` : `agentflow release branch set ${i.name} ${i.key} ${shq(i.value)}`),
      run({ name, key, value, label, hard }) {
        const m = model(), b = m.branches().find((x) => x.name === name);
        if (!b) return { ok: false, reason: 'No such branch.' };
        if (key === 'role') {
          if (b.role === 'default') return refuse('A flow needs one default branch. Give another branch the default role first.');
          if (m.baseBranch() === b && value !== 'integration' && value !== 'default') return refuse(`Work merges into ${name}. Move Merge to another branch first.`);
          if (value === 'default') return refuse('There is already a default branch.');
        }
        const cur = key.startsWith('rules.') ? (b.rules || {})[key.slice(6)] : (b as any)[key];
        if (eq(cur, value)) return { ok: false };
        editBranch(name, (o) => setDeep(o as any, key, value), label || `${name}: ${key}`, hard ? null : 'b:' + name + key);
        if (key === 'role') markCustom();
        return OK;
      },
    }),
    setRequired: command<{ job: string; on: boolean }, Outcome>({
      title: 'Require a job to pass before a merge', desc: 'Adds or removes the job\'s check on the default branch and the integration branch.', write: true,
      cli: 'agentflow release branch require CHECK', mcp: 'agentflow_release_branch', fields: { job: t.string, on: t.boolean },
      line: (i) => `agentflow release branch ${i.on ? 'require' : 'unrequire'} ${shq(model().jobs().find((j) => j.name === i.job)?.check || i.job)}`,
      run({ job, on }) {
        const m = model(), j = m.jobs().find((x) => x.name === job);
        if (!j) return { ok: false, reason: 'No such job.' };
        const targets = m.requiredOn().map((b) => b.name);
        editList<Branch>('@releases/branches', (l) => {
          targets.forEach((t) => {
            const b = l.find((x) => x.name === t);
            if (!b) return;
            b.rules = b.rules || {};
            const rc = (b.rules.required_checks || []).filter((c) => c !== j.check);
            if (on) rc.push(j.check);
            b.rules.required_checks = rc;
          });
        }, `${j.name}: ${on ? 'require' : 'stop requiring'}`);
        return OK;
      },
    }),
    jobSet: command<{ name: string; key: string; value: unknown; label?: string }, Outcome>({
      title: 'Change one setting of a CI job', write: true, cli: 'agentflow ci job set NAME KEY VALUE', mcp: 'agentflow_ci_job',
      fields: { name: t.string, key: t.enum('stage', 'on', 'run', 'timeout'), value: t.any }, line: (i) => `agentflow ci job set ${i.name} ${i.key} ${shq(i.value ?? '')}`,
      run({ name, key, value, label }) {
        const j = model().jobs().find((x) => x.name === name);
        if (!j || eq(j[key], value)) return { ok: false };
        editJob(name, (o) => { o[key] = value; }, label || `${name}: ${key}`, 'j:' + name + key);
        return OK;
      },
    }),
    addJob: command<{ name: string }, Outcome>({
      title: 'Add a CI job from a template', write: true, cli: 'agentflow ci job add NAME', mcp: 'agentflow_ci_job', fields: { name: t.string }, line: (i) => `agentflow ci job add ${i.name}`,
      run({ name }) {
        const tpl = JOB_TEMPLATES.find((x) => x.name === name);
        if (!tpl || model().jobs().some((j) => j.name === name)) return { ok: false, reason: 'That job is already in the pipeline.' };
        const j = clone(tpl);
        delete j.why;
        editList<Job>('@pipeline/jobs', (l) => { l.push(j); }, 'Add job ' + j.name);
        notify({ text: `Added ${j.name}. Save writes it to ci.yml.`, action: UNDO });
        return OK;
      },
    }),
    removeJob: command<{ name: string }, Outcome>({
      title: 'Remove a CI job', write: true, cli: 'agentflow ci job remove NAME', mcp: 'agentflow_ci_job', fields: { name: t.string }, line: (i) => `agentflow ci job remove ${i.name}`,
      run({ name }) {
        const m = model(), j = m.jobs().find((x) => x.name === name);
        if (!j) return { ok: false };
        if (m.isRequired(j)) return refuse(`${j.check} is required to merge. Turn that off first.`);
        editList<Job>('@pipeline/jobs', (l) => l.filter((x) => x.name !== name), 'Remove job ' + name);
        notify({ text: `Removed job ${name}.`, action: UNDO });
        return OK;
      },
    }),
    revert: command<{ spec: RevertSpec }, void>({
      title: 'Revert one change of the draft', write: true, cli: 'agentflow config revert PATH', mcp: 'agentflow_config', fields: { spec: t.object() },
      line: (i) => `agentflow config revert ${dot(i.spec.p)}${'name' in i.spec ? `[${i.spec.name}]` : ''}`,
      run({ spec }) {
        if (spec.kind === 'value') { commands.set({ path: spec.p, value: clone(spec.value), label: 'Revert ' + dot(spec.p), key: null }); return; }
        if (spec.kind === 'remove') editList(spec.p, (l) => l.filter((x) => x.name !== spec.name), 'Remove ' + spec.name);
        else if (spec.kind === 'restore') editList(spec.p, (l) => { l.push(clone(spec.item) as { name: string }); }, 'Restore ' + spec.name);
        else editList(spec.p, (l) => { const o = l.find((x) => x.name === spec.name); if (o) setDeep(o as any, spec.key, clone(spec.value)); }, 'Revert ' + spec.key);
      },
    }),
    reveal: command<{ key: string }, void>({
      title: 'Show an optional property', desc: 'Any property a node can use can be added. It shows at once.', fields: { key: t.string },
      run({ key }) { store.set((s) => (s.added[key] ? s : { ...s, added: { ...s.added, [key]: true } })); },
    }),
    clearNote: command<{ role: string }, void>({
      title: 'Dismiss the note about a provider switch', fields: { role: t.string },
      run({ role }) { store.set((s) => { const notes = { ...s.notes }; delete notes[role]; return { ...s, notes }; }); },
    }),
    undo: command<void, string | null>({
      title: 'Undo the last change', write: true, cli: 'agentflow config undo', mcp: 'agentflow_config_undo', line: () => 'agentflow config undo --draft',
      run() {
        if (real) { void real.undo(); return null; }
        const cur = store.get(), u = cur.undo[cur.undo.length - 1];
        if (!u) return null;
        store.set({ ...cur, V: JSON.parse(u.v), conflicts: u.c, undo: cur.undo.slice(0, -1), redo: [...cur.redo, { v: JSON.stringify(cur.V), c: cur.conflicts, label: u.label }] });
        port.publish(draftUndone, { label: u.label, text: u.label });
        notify('Undid: ' + u.label);
        return u.label;
      },
    }),
    redo: command<void, string | null>({
      title: 'Redo the change that was undone', write: true, cli: 'agentflow config redo', mcp: 'agentflow_config_undo', line: () => 'agentflow config redo --draft',
      run() {
        if (real) { void real.redo(); return null; }
        const cur = store.get(), u = cur.redo[cur.redo.length - 1];
        if (!u) return null;
        store.set({ ...cur, V: JSON.parse(u.v), conflicts: u.c, redo: cur.redo.slice(0, -1), undo: [...cur.undo, { v: JSON.stringify(cur.V), c: cur.conflicts, label: u.label, t: 0 }] });
        port.publish(draftRedone, { label: u.label, text: u.label });
        notify('Redid: ' + u.label);
        return u.label;
      },
    }),
    applyPreset: command<{ id: string }, Outcome>({
      title: 'Load a shared preset into the draft', desc: 'Presets come from the configuration repository. A preset changes the draft only.', write: true,
      cli: 'agentflow config preset ID --draft', mcp: 'agentflow_config_preset', fields: { id: t.string }, line: (i) => `agentflow config preset ${i.id} --draft`,
      run({ id }) {
        if (real) return refuse('Example presets are not available for repository files.');
        const p = presetOf(id);
        if (!p) return { ok: false, reason: 'No such preset.' };
        patchValues(presetPatch(id, model()), 'Preset: ' + p.name);
        notify({ text: `${p.name} is in the draft. Review and save to keep it.`, action: UNDO });
        return OK;
      },
    }),
    restoreVersion: command<{ id: string }, Outcome>({
      title: 'Load an earlier version into the draft', write: true, cli: 'agentflow config restore ID --draft', mcp: 'agentflow_config_history', fields: { id: t.string },
      line: (i) => `agentflow config restore ${i.id} --draft`,
      run({ id }) {
        const v = store.get().history.find((x) => x.id === id);
        if (!v) return { ok: false, reason: 'No such version.' };
        if (v.strategy) commands.setStrategy({ key: v.strategy });
        else if (v.vals) commit({ V: clone(v.vals) }, { label: 'Restore ' + v.id, key: null, path: 'commit/types', quiet: true });
        else if (v.patch) patchValues(v.patch, 'Restore ' + v.id);
        notify({ text: `${v.id} is loaded into the draft. Review and save to keep it.`, action: UNDO });
        return OK;
      },
    }),
    resolveConflicts: command<{ picks: Record<string, 'ours' | 'theirs' | 'merged'> }, void>({
      title: 'Resolve CI conflicts in the draft', desc: 'For each setting that changed on GitHub and here, keep ours, theirs or the merged value.', write: true,
      cli: 'agentflow ci resolve --draft', mcp: 'agentflow_ci_resolve', fields: { picks: t.map(t.enum('ours', 'theirs', 'merged')) }, line: () => 'agentflow ci resolve --draft',
      run({ picks }) {
        const cur = store.get(), l = clone(modelOf(cur).jobs());
        CONFLICTS.filter((c) => cur.conflicts.includes(c.id)).forEach((c) => { const j = l.find((x) => x.name === c.job); if (j) j[c.key] = c[picks[c.id] || c.pick]; });
        commit({ V: { ...cur.V, '@pipeline/jobs': l }, conflicts: [], dry: null }, { label: 'Resolve CI conflicts', key: null, path: '@pipeline/jobs' });
        port.publish(conflictsResolved, { picks, text: 'CI conflicts resolved' });
        notify({ text: 'Conflicts are resolved in the draft. Save writes both files.', action: UNDO });
      },
    }),
    setDryLevel: command<{ level: 'static' | 'local' | 'branch' }, void>({
      title: 'Choose how deep the dry run goes', fields: { level: t.enum('static', 'local', 'branch') },
      run({ level }) { store.set((s) => ({ ...s, dryLevel: level })); },
    }),
    dryRun: command<void, Promise<number>>({
      title: 'Dry run the pipeline', desc: 'Static checks the files. Local runs the jobs on this machine. Branch pushes a throwaway branch and watches its checks.',
      cli: 'agentflow ci check --level LEVEL', mcp: 'agentflow_ci_check', line: () => `agentflow ci check --level ${store.get().dryLevel}`,
      async run(_i: void, call: CommandCall) {
        if (real) { notify('The example pipeline dry run is not available for repository files.'); return 0; }
        const cur = store.get();
        if (cur.dry && !cur.dry.done) return 0;
        const level = cur.dryLevel, js = modelOf(cur).jobs(), dur = DRY_MS[level];
        const setJob = (name: string, r: { state: 'run' | 'ok' | 'skip' | 'warn'; text: string }) => store.set((s) => (s.dry ? { ...s, dry: { ...s.dry, jobs: { ...s.dry.jobs, [name]: r } } } : s));
        store.set({ ...cur, dry: { level, jobs: {}, done: false } });
        port.publish(dryStarted, { level, jobs: js.length, text: `${level} dry run of ${js.length} jobs` }, { correlation_id: call.id });
        let warn = 0;
        for (const st of [...new Set(js.map((j) => j.stage))].sort((a, b) => a - b)) {
          await Promise.all(js.filter((j) => j.stage === st).map(async (j) => {
            setJob(j.name, { state: 'run', text: level === 'static' ? 'checking' : 'running' });
            await wait(dur + 60);
            const skip = j.opaque && level === 'static';
            const conf = level !== 'static' && store.get().conflicts.some((id) => CONFLICTS.find((c) => c.id === id)?.job === j.name);
            if (conf) warn++;
            setJob(j.name, skip ? { state: 'skip', text: 'skipped, cannot read' } : conf ? { state: 'warn', text: 'differs from GitHub' } : { state: 'ok', text: level === 'static' ? 'valid' : `passed in ${Math.max(1, Math.round(j.timeout * 0.45))} min` });
          }));
        }
        const results = Object.fromEntries(Object.entries(store.get().dry?.jobs || {}).map(([k, r]) => [k, { state: r.state === 'run' ? 'ok' : r.state, text: r.text }])) as Record<string, { state: 'ok' | 'skip' | 'warn'; text: string }>;
        store.set((s) => (s.dry ? { ...s, dry: { ...s.dry, done: true } } : s));
        port.publish(dryFinished, { level, warnings: warn, results, text: warn ? `${warn} job differs from GitHub` : 'all jobs passed' }, { correlation_id: call.id });
        notify(warn
          ? { text: 'Dry run finished. One job differs from GitHub. Resolve the conflicts first.', action: { label: 'Resolve', command: 'console.open', input: { dialog: 'conflicts' } } }
          : `${cap(level)} dry run passed. ${level === 'branch' ? 'The throwaway branch is gone.' : 'Nothing was pushed.'}`);
        return warn;
      },
    }),
    reimport: command<void, void>({
      title: 'Read the workflow files again', cli: 'agentflow ci import', mcp: 'agentflow_ci_import', line: () => 'agentflow ci import',
      run() {
        const s = store.get(), js = modelOf(s).jobs(), known = js.filter((j) => !j.opaque).length;
        port.publish(pipelineImported, { jobs: js.length, understood: known, text: `${known} of ${js.length} jobs understood` });
        notify(`Read 1 workflow file. ${known} of ${js.length} jobs understood. ${s.conflicts.length ? s.conflicts.length + ' settings differ.' : 'Nothing differs.'}`);
      },
    }),
    reportStep: command<{ job: string; repository: string }, void>({
      title: 'Report a CI step agentflow cannot read', desc: 'Sends a job to the learning queue. Variable values and secrets are left out.', write: true,
      cli: 'agentflow ci report JOB', mcp: 'agentflow_ci_report', fields: { job: t.string, repository: t.string }, line: (i) => `agentflow ci report ${i.job}`,
      run({ job, repository }) {
        const j = model().jobs().find((x) => x.name === job);
        store.set((s) => ({ ...s, reported: { ...s.reported, [job]: true } }));
        port.publish(stepReported, { job, repository, text: job });
        port.queue('learning').send({ job, repository, step: j ? j.run.replace(/"\$[A-Z_]+"/g, '"<variable>"') : '' }, port.source);
        notify(`Issue drafted for ${repository}.`);
      },
    }),
    saveStep: command<{ step: string; index: number; last: boolean }, string>({
      title: 'Record one step of a save', desc: 'Used by the save dialog, so each step is an event on the stream.', fields: { step: t.string, index: t.number, last: t.boolean },
      run({ step, index }) {
        const e = port.publish(saveStep, { step, index, text: step });
        return e ? (e.seq !== undefined ? '#' + e.seq : e.id.slice(-6)) : '';
      },
    }),
    save: command<void, { number: number; branch: string; changes: number; pull_request: boolean } | null>({
      title: 'Save the draft', desc: 'Same checks and same path as the command line: preview, validation, review, draft pull request.', write: true,
      cli: 'agentflow config apply --yes', mcp: 'agentflow_config_apply', line: () => 'agentflow config apply --yes',
      run() {
        if (real) { notify('Review repository changes in the save dialog.'); return null; }
        const cur = store.get(), m = modelOf(cur), ch = m.changes();
        if (!ch.length || m.diags().some((d) => d.lvl === 'bad')) return null;
        const repo = ch.filter((c) => c.file.dest === 'pr'), number = 242 + cur.saves, branch = `agentflow/config-${number}`;
        lastSave = { saved: cur.saved, history: cur.history };
        const sum = `${ch.length} change${ch.length === 1 ? '' : 's'}` + (repo.length ? `, draft pull request #${number}` : '');
        store.set({ ...cur, saved: clone(cur.V), saves: cur.saves + 1, notes: {}, history: [{ id: 'v' + (13 + cur.saves), when: 'Just now', who: 'you', sum, pr: '', vals: clone(cur.V) }, ...cur.history] });
        port.publish(draftSaved, { changes: ch.length, files: [...new Set(ch.map((c) => c.file.path))], ...(repo.length ? { pull_request: number, branch } : {}), text: sum });
        return { number, branch, changes: ch.length, pull_request: repo.length > 0 };
      },
    }),
    undoSave: command<void, boolean>({
      title: 'Undo the last save', desc: 'The draft is as it was before the save.', write: true, cli: 'agentflow config undo', mcp: 'agentflow_config_undo', line: () => 'agentflow config undo',
      run() {
        if (real) return false;
        if (!lastSave) return false;
        const prev = lastSave;
        lastSave = null;
        store.set((s) => ({ ...s, saved: prev.saved, saves: s.saves - 1, history: prev.history }));
        port.publish(saveUndone, { text: 'Save undone' });
        notify('Save undone. The draft is as it was.');
        return true;
      },
    }),
    reset: command<void, void>({
      title: 'Start the demo again', desc: 'Puts the example configuration back.',
      run() { if (real) { notify('The repository draft cannot be reset as a demo.'); return; } lastSave = null; store.set({ ...initial(), ext: store.get().ext }); },
    }),
  });

  /* Seams: plugins add providers, settings, pipeline readers and save checks. The model is rebuilt when they change. */
  let extKey = '';
  const readSeams = () => {
    const providers = port.contributions(providerSeam), fields = port.contributions(fieldSeam), recognizers = port.contributions(recognizerSeam), hooks = port.contributions(saveCheckSeam);
    const key = [providers, fields, recognizers, hooks].map((l) => l.map((c) => c.owner + '/' + c.id).join(',')).join('|');
    if (key === extKey) return;
    extKey = key;
    checks = hooks.map((c) => ({ plug: c.owner.replace(/^plugin:/, ''), item: c.item }));
    const plug = (o: string) => o.replace(/^plugin:/, '');
    store.set((s) => ({ ...s, ext: {
      providers: providers.map((c) => ({ ...c.item, plug: plug(c.owner) })),
      fields: fields.map((c) => ({ ...c.item, plug: plug(c.owner) })),
      recognizers: recognizers.map((c) => ({ name: c.item.name, plug: plug(c.owner) })),
    } }));
  };
  ctx.onStop(ctx.sdk.catalog.subscribe(readSeams));
  readSeams();

  /** Findings of the draft: the built-in checks plus every check plugged into `config.save-check`. */
  const diagCache = new WeakMap<DraftState, { n: number; list: Diag[] }>();
  const diags = (): Diag[] => {
    if (real) {
      const error = real.store.get().error;
      return error ? [{ lvl: 'bad', msg: error }] : [];
    }
    const s = store.get(), hit = diagCache.get(s);
    if (hit && hit.n === checks.length) return hit.list;
    const m = modelOf(s), list = [...m.diags()];
    for (const c of checks) {
      try { for (const d of c.item.check(m)) list.push({ ...d, msg: `${d.msg} From plugin ${c.plug}.` }); } catch { /* a failing check must not block the editor */ }
    }
    diagCache.set(s, { n: checks.length, list });
    return list;
  };

  /** Route a field edit to the command that owns it: strategy and integration branch have their own. */
  const applyField = (f: FieldDef, v: unknown) => {
    if (real && f.w === 'strategy') return commands.set({ path: f.p, value: v });
    if (f.w === 'strategy') return commands.setStrategy({ key: String(v) });
    if (f.p === 'worktree/base') return commands.setBase({ name: String(v) });
    return commands.set({ path: f.p, value: v });
  };

  return { ...commands, store, model, diags, applyField, real: () => real };
}

export type ConfigApi = ReturnType<typeof setup>;

export const configPart = definePart<ConfigApi>({
  id: 'config',
  title: 'Configuration',
  version: '0.1.0',
  desc: 'The draft of every configuration file, with undo, validation and save. Headless: it runs without an interface.',
  source: 'sdk.config',
  events: [fieldChanged, draftUndone, draftRedone, saveStep, draftSaved, saveUndone, conflictsResolved, dryStarted, dryFinished, stepReported, pipelineImported],
  seams: [providerSeam, fieldSeam, recognizerSeam, saveCheckSeam],
  setup,
});
