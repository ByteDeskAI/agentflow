import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useCatalog, usePart, useSdk, useStore, type AfEvent } from '../../sdk/core';
import {
  FILES, PRESET_LIST, STEPS, STRATS, conflictsOf, dot, eq, laneName, pls, presetPatch, savePlan,
  type ConfigApi, type Conflict,
} from '../../sdk/config';
import type { DiagramApi } from '../../sdk/diagram';
import type { PluginsApi } from '../../sdk/plugins';
import { Code, Dialog, Flag, Glyph, IconButton, ListHead, SegSwitch, StepList, type StepRow, type UiApi } from '../../sdk/ui';
import { cx } from '../../sdk/ui/cx';
import { Button, Input } from '@agentflow/design-components/atoms';
import { ChangeRow, KeyHint, Note } from '../molecules';
import type { ConsoleApi } from '../part';
import { RealSaveDialog } from './RealSaveDialog';

const wait = (ms: number) => new Promise<void>((r) => setTimeout(r, ms));
const reduced = () => { try { return matchMedia('(prefers-reduced-motion: reduce)').matches; } catch { return false; } };

function Foot({ note, children }: { note?: ReactNode; children: ReactNode }) {
  return <div className="dfoot">{note ? <span className="su">{note}</span> : <span />}<div className="r">{children}</div></div>;
}

/* ── review and save ── */
function SaveDialog({ close }: { close: () => void }) {
  const real = usePart<ConfigApi>('config').real();
  return real ? <RealSaveDialog real={real} close={close} /> : <ExampleSaveDialog close={close} />;
}

function ExampleSaveDialog({ close }: { close: () => void }) {
  const cfg = usePart<ConfigApi>('config'), con = usePart<ConsoleApi>('console');
  useStore(cfg.store);
  const [plan] = useState(() => savePlan(cfg.store.get()));
  const [ack, setAck] = useState(!plan.loose.length);
  const [rows, setRows] = useState<StepRow[] | null>(null);
  const [done, setDone] = useState<{ number: number; branch: string; pull_request: boolean } | null>(null);
  const bad = cfg.diags().filter((d) => d.lvl === 'bad');
  const nfiles = new Set(plan.changes.map((c) => c.file)).size;
  async function run() {
    const r: StepRow[] = plan.steps.map((text) => ({ text, state: 'todo' }));
    setRows(r);
    for (const [i, row] of r.entries()) {
      r[i] = { ...row, state: 'on' }; setRows([...r]);
      await wait(reduced() ? 40 : 400);
      const ref = i === r.length - 1 ? '' : cfg.saveStep({ step: row.text, index: i, last: false });
      r[i] = { ...row, state: 'done', ref }; setRows([...r]);
    }
    const out = cfg.save();
    if (out) setDone(out);
  }
  if (!plan.changes.length) return <Dialog id="save" title="Review and save" onClose={close} width={460}><Note>The draft has no changes.</Note></Dialog>;
  if (rows) {
    return (
      <Dialog id="save" title="Review and save" sub="Each step is an event on the stream." onClose={close} width={700}
        footer={done ? <Foot><Button onClick={() => { cfg.undoSave(); close(); }}><Glyph name="undo" size={12} />Undo save</Button><Button variant="primary" data-autofocus onClick={close}>Done</Button></Foot> : <Foot note="Saving." ><span /></Foot>}>
        <StepList steps={rows} />
        {done ? <Note tone="info" icon="check">{done.pull_request ? `Draft pull request #${done.number} is open on ${done.branch}. ${plan.protection.length ? 'Branch protection changes when it merges. ' : ''}` : 'Saved on this machine. '}This is a demo, so nothing was written.</Note> : null}
      </Dialog>
    );
  }
  return (
    <Dialog id="save" title="Review and save" sub={`${pls(plan.changes.length, 'change')} in ${pls(nfiles, 'file')}. Same checks and same path as the command line.`} onClose={close} width={700} tall
      footer={<Foot note="Demo. Nothing is written."><Button onClick={close}>Cancel</Button><Button variant="primary" disabled={!!bad.length || !ack} onClick={() => { void run(); }}>{plan.repo.length ? 'Open draft pull request' : 'Save'}</Button></Foot>}>
      <div className="dscroll">
        {bad.length ? (
          <Note tone="warn" icon="bad">
            <b>Save is refused until {bad.length > 1 ? 'these are' : 'this is'} fixed.</b>
            {bad.map((d, i) => (
              <span key={i} className="dline">{d.msg} {d.fix ? <Button variant="link" onClick={() => con.run(d.fix!.command, d.fix!.input)}>{d.fix.label}</Button> : null}</span>
            ))}
          </Note>
        ) : null}
        <Note tone="info" icon="chat">{plan.summary}</Note>
        {plan.repo.length ? (
          <>
            <div className="eyebrow">Draft pull request into {plan.base}</div>
            <div className="rows boxed">
              {plan.files.map((f) => (
                <div key={f.id}>
                  <ListHead right={pls(plan.repo.filter((c) => c.file === f).length, 'change')}><span className="mono">{f.path}</span></ListHead>
                  {plan.repo.filter((c) => c.file === f).map((c, i) => <ChangeRow key={i} c={c} plain />)}
                </div>
              ))}
              {plan.pipeline ? <ListHead right="written from pipeline.yml"><span className="mono">.github/workflows/ci.yml</span></ListHead> : null}
            </div>
          </>
        ) : null}
        {plan.protection.length ? (
          <><div className="eyebrow">GitHub branch protection</div>
            <Note icon="lock">{pls(plan.protection.length, 'rule change')} {plan.protection.length === 1 ? 'is' : 'are'} applied on GitHub when the pull request merges. Preview with agentflow release protect --dry-run.</Note></>
        ) : null}
        {plan.local.length ? (
          <><div className="eyebrow">This machine</div><div className="rows boxed">{plan.local.map((c, i) => <ChangeRow key={i} c={c} plain />)}</div></>
        ) : null}
        {plan.loose.length ? (
          <label className="ack">
            <input type="checkbox" checked={ack} onChange={(e) => setAck(e.target.checked)} />
            <span>I understand that {pls(plan.loose.length, 'change')} {plan.loose.length === 1 ? 'loosens' : 'loosen'} policy.</span>
          </label>
        ) : null}
      </div>
    </Dialog>
  );
}

/* ── presets from the shared configuration repository ── */
function PresetsDialog({ close }: { close: () => void }) {
  const cfg = usePart<ConfigApi>('config'), con = usePart<ConsoleApi>('console');
  useStore(cfg.store);
  const [cur, setCur] = useState(PRESET_LIST[0]?.id ?? '');
  const m = cfg.model();
  const d = m.diffVals(m.V, { ...m.V, ...presetPatch(cur, m) });
  const lo = d.filter((c) => c.loose).length;
  return (
    <Dialog id="presets" title="Load a preset" sub="Shared starting points. A preset changes the draft only." onClose={close} width={800} tall flush
      footer={<Foot><Button onClick={close}>Cancel</Button><Button variant="primary" disabled={!d.length} onClick={() => { cfg.applyPreset({ id: cur }); close(); con.go({ view: 'flow' }); con.select({}); }}>Apply to draft</Button></Foot>}>
      <div className="two rev">
        <div className="col">
          <div className="radio" role="radiogroup" aria-label="Presets">
            {PRESET_LIST.map((p) => (
              <button key={p.id} type="button" role="radio" aria-checked={p.id === cur} className="tallopt" onClick={() => setCur(p.id)}>
                <span className="grow"><b>{p.name}</b><span className="su blk">{p.desc}</span></span>
              </button>
            ))}
          </div>
        </div>
        <div className="col side">
          <div className="eyebrow">{d.length ? `${pls(d.length, 'change')} to the draft${lo ? `, ${lo} loosen policy` : ''}` : 'No change'}</div>
          {d.length ? <div className="rows boxed">{d.map((c, i) => <ChangeRow key={i} c={c} plain />)}</div> : <Note icon="check">The draft already matches this preset.</Note>}
          <p className="fh">Source: Helms-AI/agentflow-config, presets/{cur}.yml. Example. That repository does not exist yet.</p>
        </div>
      </div>
    </Dialog>
  );
}

/* ── conflict resolver ── */
function ConflictsDialog({ close }: { close: () => void }) {
  const cfg = usePart<ConfigApi>('config');
  const st = useStore(cfg.store);
  const list = useMemo(() => conflictsOf(st.conflicts), []); // eslint-disable-line react-hooks/exhaustive-deps
  const [pick, setPick] = useState<Record<string, 'ours' | 'theirs' | 'merged'>>(() => Object.fromEntries(list.map((c) => [c.id, c.pick])) as Record<string, 'ours' | 'theirs' | 'merged'>);
  const same = list.every((c) => { const k = pick[c.id]; return eq(k ? c[k] : undefined, c.ours); });
  if (!list.length) return <Dialog id="conflicts" title="Resolve CI conflicts" onClose={close} width={460}><Note icon="check">GitHub and agentflow agree. Nothing to resolve.</Note></Dialog>;
  return (
    <Dialog id="conflicts" title="Resolve CI conflicts" sub=".github/workflows/ci.yml and .agentflow/pipeline.yml both changed since the last sync." onClose={close} width={940} tall flush
      footer={<Foot note={same ? 'Agentflow keeps its values. GitHub is overwritten on save.' : 'The draft changes. Nothing is written until you save.'}><Button onClick={close}>Cancel</Button><Button variant="primary" onClick={() => { cfg.resolveConflicts({ picks: pick }); close(); }}>Apply to draft</Button></Foot>}>
      <div className="two">
        <div className="col">
          {list.map((c) => (
            <div key={c.id} className="cfl" data-conflict={c.id}>
              <h3>{c.title}</h3>
              <p className="fh">{c.why}</p>
              <div className="cf3">
                {([['ours', 'Agentflow'], ['theirs', 'GitHub'], ['merged', 'Merged']] as const).map(([k, l]) => (
                  <button key={k} type="button" aria-pressed={pick[c.id] === k} onClick={() => { if (pick[c.id] === k) return; setPick({ ...pick, [c.id]: k }); }}>
                    <span className="eyebrow">{l}{k === c.pick ? ', suggested' : ''}</span>
                    <pre>{String(c[k]) + c.unit}</pre>
                  </button>
                ))}
              </div>
            </div>
          ))}
        </div>
      </div>
    </Dialog>
  );
}

/* ── report an unknown CI step ── */
function ReportDialog({ close, job }: { close: () => void; job: string }) {
  const cfg = usePart<ConfigApi>('config'), con = usePart<ConsoleApi>('console'), sdk = useSdk();
  useStore(cfg.store);
  const [repo, setRepo] = useState('Helms-AI/agentflow');
  const j = cfg.model().jobs().find((x) => x.name === job);
  const dev = sdk.has('plugin:agentflow-developer');
  if (!j) return null;
  if (!dev) {
    const pl = sdk.has('plugins') ? sdk.use<PluginsApi>('plugins') : null;
    const inst = !!pl && pl.installedList().some((x) => x.id === 'agentflow-developer');
    return (
      <Dialog id="report" title="Report an unknown step" onClose={close} width={480}
        footer={<Foot><Button onClick={close}>Close</Button><Button variant="primary" onClick={() => { con.put({ plugTab: inst ? 'installed' : 'market' }); con.go({ view: 'plugins' }); close(); }}>Open plugins</Button></Foot>}>
        <Note tone="warn">{inst ? 'Reporting needs the agentflow-developer plugin. It is installed but off.' : 'Reporting needs the agentflow-developer plugin from the marketplace.'}</Note>
      </Dialog>
    );
  }
  return (
    <Dialog id="report" title="Report an unknown step" sub="Drafted by plugin agentflow-developer. You send it." onClose={close} width={580}
      footer={<Foot note="Demo. Nothing is sent."><Button onClick={close}>Cancel</Button><Button variant="primary" onClick={() => { cfg.reportStep({ job, repository: repo }); close(); }}>Draft the issue</Button></Foot>}>
      <div className="kv">
        <span className="k">title</span><span>Recognize CI step: {j.run.split(' ')[0]}</span>
        <span className="k">repository</span><SegSwitch label="Target repository" value={repo} onChange={setRepo} options={[{ value: 'Helms-AI/agentflow', label: 'agentflow' }, { value: 'Helms-AI/agentflow-marketplace', label: 'agentflow-marketplace' }]} />
        <span className="k">labels</span><span>ci-recognizer, learned</span>
      </div>
      <Code block>{`Workflow: .github/workflows/ci.yml\nJob: ${j.name}\nStep: run: ${j.run.replace(/"\$[A-Z_]+"/g, '"<variable>"')}\n\nAgentflow could not tell what this script publishes, or where.`}</Code>
      <Note>Variable values and secrets are left out. The work goes to the learning queue, which the plugin works. Which repository receives these issues is still an open decision in the plan.</Note>
    </Dialog>
  );
}

/* ── install a plugin ── */
function InstallDialog({ close, id }: { close: () => void; id: string }) {
  const pl = usePart<PluginsApi>('plugins'), con = usePart<ConsoleApi>('console'), ui = usePart<UiApi>('ui');
  const p = pl.manifest(id);
  const [rows, setRows] = useState<StepRow[] | null>(null);
  if (!p) return null;
  async function run() {
    const r: StepRow[] = ([['Download from ' + p!.src, p!.ver], ['Check the published hash', p!.hash], ['Check the build attestation', 'signed build'], ['Install, switched off', '']] as const).map(([text, ref]) => ({ text, ref, state: 'todo' as const }));
    setRows(r);
    for (const [i, row] of r.entries()) { r[i] = { ...row, state: 'on' }; setRows([...r]); await wait(reduced() ? 40 : 440); r[i] = { ...row, state: 'done' }; setRows([...r]); }
    if (pl.install({ id })) {
      con.put({ plugTab: 'installed' });
      close();
      ui.toast({ text: `${id} is installed and off.`, ms: 6000, action: p!.kind === 'code' ? { label: 'Turn on', command: 'console.open', input: { dialog: 'plugin-on', arg: id } } : { label: 'Turn on', command: 'plugins.enable', input: { id } } });
    }
  }
  return (
    <Dialog id="install" title={`Install ${p.id}`} sub={p.desc} onClose={close} width={520}
      footer={<Foot note="Same as agentflow plugin install."><Button onClick={close}>Cancel</Button><Button variant="primary" disabled={!!rows} onClick={() => { void run(); }}><Glyph name="dl" size={12} />Install</Button></Foot>}>
      <div className="kv">
        <span className="k">source</span><span className="mono">{p.src}</span>
        <span className="k">kind</span><span>{p.kind}</span>
        <span className="k">adds</span><span>{p.adds.join('; ')}</span>
        <span className="k">may</span><span className="perm">{p.perm.map((a) => <Flag key={a}>{a}</Flag>)}</span>
      </div>
      <Note tone="warn">{p.kind === 'code' ? 'This plugin runs its own code inside the console, as you. It is not sandboxed.' : 'A plugin runs as you and is not sandboxed.'}</Note>
      {rows ? <StepList steps={rows} /> : null}
    </Dialog>
  );
}

/* ── turn on a code plugin ── */
function PluginOnDialog({ close, id }: { close: () => void; id: string }) {
  const pl = usePart<PluginsApi>('plugins');
  const p = pl.manifest(id);
  if (!p) return null;
  return (
    <Dialog id="plugin-on" title={`Turn on ${p.id}?`} sub="This plugin runs its own code inside the console." onClose={close} width={460}
      footer={<Foot><Button onClick={close}>Cancel</Button><Button variant="primary" onClick={() => { close(); pl.enable({ id }); }}>Turn on</Button></Foot>}>
      <Note tone="warn">It runs as you and is not sandboxed. It can read what the console shows and call the same API you can.</Note>
      <div className="kv">
        <span className="k">source</span><span className="mono">{p.src}</span>
        <span className="k">version</span><span className="mono">{p.ver}</span>
        <span className="k">hash</span><span className="mono">{p.hash}, verified</span>
        <span className="k">adds</span><span>{p.adds.join('; ')}</span>
      </div>
    </Dialog>
  );
}

/* ── save a layout ── */
function LayoutDialog({ close }: { close: () => void }) {
  const con = usePart<ConsoleApi>('console');
  const [name, setName] = useState(''), [scope, setScope] = useState<'mine' | 'shared'>('mine');
  const ok = () => { const n = name.trim(); if (n && con.saveLayout({ name: n, scope })) close(); };
  return (
    <Dialog id="layout" title="Save this layout" sub="Keeps which panels are open, pinned, and how large they are." onClose={close} width={440}
      footer={<Foot><Button onClick={close}>Cancel</Button><Button variant="primary" disabled={!name.trim()} onClick={ok}>Save</Button></Foot>}>
      <form className="stack" onSubmit={(e) => { e.preventDefault(); ok(); }}>
        <Input data-autofocus value={name} placeholder="Layout name" aria-label="Layout name" onChange={(e) => setName(e.target.value)} />
        <SegSwitch label="Who can use it" value={scope} onChange={setScope} options={[{ value: 'mine', label: 'Only me' }, { value: 'shared', label: 'Everyone in this repository' }]} />
        <p className="fh">Personal layouts stay in this browser. Shared layouts are saved with the repository settings.</p>
      </form>
    </Dialog>
  );
}

/* ── keyboard help ── */
function HelpDialog({ close }: { close: () => void }) {
  const keys: Array<[string, string]> = [['⌘K', 'Search settings and commands'], ['⌘S', 'Review and save'], ['⌘Z, ⇧⌘Z', 'Undo, redo'], ['1 to 6', 'Flow, Pipeline, Files, Plugins, SDK, Components'],
    ['I, B, A', 'Inspector, bottom panel, assistant'], ['F', 'Fit the graph'], ['R', 'Walk one task through the draft'], ['.', 'Focus mode'], ['Arrow keys', 'Move between steps and providers'],
    ['Esc', 'Close, then clear the selection'], ['Wheel', 'Pan. Hold Ctrl or ⌘ to zoom'], ['Drag Merge', 'Change the branch work merges into']];
  return (
    <Dialog id="help" title="Keyboard and pointer" onClose={close} width={480}>
      <div className="keys">{keys.map(([k, t]) => <KeyHint key={k} keys={k}>{t}</KeyHint>)}</div>
      <Note>Each panel has tabs on its edge. A pinned panel sits beside the page; unpin it and its tabs open it over the page until you click away or press Esc. Drag a panel edge to resize it and double-click it for the default size; from the keyboard, use the grip in the panel's header.</Note>
    </Dialog>
  );
}

/* ── one event, as JSON ── */
function EnvelopeDialog({ close, e }: { close: () => void; e: AfEvent }) {
  const ui = usePart<UiApi>('ui'), cat = useCatalog();
  const spec = cat.event(e.type);
  const text = JSON.stringify(e, null, 2);
  return (
    <Dialog id="envelope" title={e.type} sub={spec ? `${spec.title}. ${spec.visibility}, ${spec.delivery}, from ${spec.owner}.` : 'Not in the catalog.'} onClose={close} width={620}
      footer={<Foot note="The same envelope the daemon sends over server-sent events."><Button onClick={() => ui.copy({ text, what: 'Event' })}><Glyph name="copy" size={12} />Copy</Button><Button variant="primary" onClick={close}>Close</Button></Foot>}>
      <Code block>{text}</Code>
    </Dialog>
  );
}

/* ── command palette ── */
interface PalItem { g: string; label: string; d?: string; kw?: string; run: () => void }
function Palette() {
  const con = usePart<ConsoleApi>('console'), cfg = usePart<ConfigApi>('config'), ui = usePart<UiApi>('ui'), sdk = useSdk();
  const cs = useStore(con.store);
  const [q, setQ] = useState(''), [cur, setCur] = useState(0);
  const lst = useRef<HTMLDivElement>(null);
  const close = () => con.palette({ open: false });
  const items = useMemo(() => {
    const m = cfg.model(), it: PalItem[] = [];
    const C = (label: string, d: string, run: () => void) => it.push({ g: 'Commands', label, d, run });
    C('Review and save', '⌘S', () => con.open({ dialog: 'save' }));
    C('Undo', '⌘Z', () => cfg.undo()); C('Redo', '⇧⌘Z', () => cfg.redo());
    C('Walk one task through the draft', 'R', () => { con.go({ view: 'flow' }); con.walk(); });
    if (sdk.has('diagram')) C('Fit the graph to the screen', 'F', () => { con.go({ view: 'flow' }); sdk.use<DiagramApi>('diagram').fit(); });
    C('Focus mode', '.', () => con.focus({}));
    C('Switch light and dark', '', () => ui.toggleTheme());
    C('Resolve CI conflicts', 'agentflow ci resolve', () => con.open({ dialog: 'conflicts' }));
    C('Load a preset', 'agentflow config preset', () => con.open({ dialog: 'presets' }));
    if (sdk.has('assistant')) C('Open the assistant', 'A', () => con.openDock({ side: 'right', tab: 'assistant' }));
    C('Save this panel layout', '', () => con.open({ dialog: 'layout' }));
    C('Keyboard shortcuts', '?', () => con.open({ dialog: 'help' }));
    C('Start the demo again', '', () => { cfg.reset(); con.select({}); });
    con.screens().forEach((v, i) => it.push({ g: 'Views', label: v.name, d: String(i + 1), run: () => con.go({ view: v.id }) }));
    STEPS.forEach((s) => it.push({ g: 'Steps', label: s.name, d: s.ev, run: () => { con.go({ view: 'flow' }); con.select({ kind: 'step', id: s.id }); } }));
    m.roles.forEach((r) => it.push({ g: 'Providers', label: r.name, d: m.provDef(r.id).name, kw: Object.values(r.prov).map((p) => p.name).join(' '), run: () => { con.go({ view: 'flow' }); con.select({ kind: 'role', id: r.id }); } }));
    m.branches().forEach((b) => it.push({ g: 'Branches', label: laneName(b), d: b.role, run: () => { con.go({ view: 'flow' }); con.select({ kind: 'branch', id: b.name }); } }));
    m.allFields().forEach((f) => it.push({ g: 'Settings', label: (f.ownName ? f.ownName + ': ' : '') + f.label, d: dot(f.p), kw: f.p + ' ' + (f.desc || ''), run: () => con.jump({ path: f.p }) }));
    Object.entries(STRATS).forEach(([k, s]) => it.push({ g: 'Strategies', label: 'Use ' + s.name, d: 'agentflow release strategy ' + k, run: () => { cfg.setStrategy({ key: k }); con.go({ view: 'flow' }); } }));
    con.layouts().forEach((l) => it.push({ g: 'Layouts', label: 'Layout: ' + l.name, d: l.scope, run: () => con.applyLayout({ name: l.name }) }));
    if (con.screens().some((v) => v.id === 'sdk')) sdk.catalog.commands().filter((c) => c.cli).forEach((c) => it.push({ g: 'SDK commands', label: c.title, d: c.cli, kw: c.name + ' ' + c.owner, run: () => { con.put({ sdkTab: 'contracts' }); con.go({ view: 'sdk' }); } }));
    FILES.forEach((f) => it.push({ g: 'Files', label: f.path, d: f.desc, run: () => { con.put({ file: f.id }); con.go({ view: 'files' }); } }));
    return it;
  }, []); // eslint-disable-line react-hooks/exhaustive-deps
  const words = q.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const shown = items.filter((i) => {
    if (!words.length) return ['Commands', 'Views', 'Steps', 'Providers', 'Layouts'].includes(i.g);
    const t = (i.label + ' ' + i.g + ' ' + (i.d || '') + ' ' + (i.kw || '')).toLowerCase();
    return words.every((w) => t.includes(w));
  }).slice(0, 60);
  const at = Math.min(cur, Math.max(0, shown.length - 1));
  const run = (n: number) => { const i = shown[n]; close(); if (i) i.run(); };
  useEffect(() => { lst.current?.querySelector('.cur')?.scrollIntoView({ block: 'nearest' }); }, [at]);
  let g = '';
  return (
    <>
      <div className="palbg" onClick={close} />
      <div className="pal" role="dialog" aria-label="Command palette">
        <input autoFocus type="text" value={q} placeholder="Search settings, steps and commands" aria-label="Search settings and commands" autoComplete="off" spellCheck={false}
          onChange={(e) => { setQ(e.target.value); setCur(0); }}
          onKeyDown={(e) => {
            if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && shown.length) { e.preventDefault(); setCur((at + (e.key === 'ArrowDown' ? 1 : -1) + shown.length) % shown.length); }
            else if (e.key === 'Enter') { e.preventDefault(); run(at); }
            else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); }
          }} />
        <div className="lst" role="listbox" ref={lst}>
          {shown.length ? shown.map((i, n) => {
            const head = i.g !== g ? <div className="gh">{i.g}</div> : null;
            g = i.g;
            return (
              <div key={i.g + i.label + n} className="pi">
                {head}
                <button type="button" role="option" aria-selected={n === at} className={cx(n === at && 'cur')} onClick={() => run(n)} onPointerMove={() => { if (cur !== n) setCur(n); }}>
                  <span>{i.label}</span>{i.d ? <span className="d">{i.d}</span> : null}
                </button>
              </div>
            );
          }) : <div className="gh">Nothing matches.</div>}
        </div>
        <div className="ft"><span>Up and down to move</span><span>Enter to run</span><span>Esc to close</span></div>
      </div>
    </>
  );
}

/** Every dialog of the console, chosen by the console state. One at a time. */
export function Dialogs() {
  const con = usePart<ConsoleApi>('console');
  const dialog = useStore(con.store, (s) => s.dialog);
  const palette = useStore(con.store, (s) => s.palette);
  const close = () => con.close();
  let body: ReactNode = null;
  if (dialog) {
    const arg = dialog.arg;
    switch (dialog.id) {
      case 'save': body = <SaveDialog close={close} />; break;
      case 'presets': body = <PresetsDialog close={close} />; break;
      case 'conflicts': body = <ConflictsDialog close={close} />; break;
      case 'report': body = <ReportDialog close={close} job={String(arg)} />; break;
      case 'install': body = <InstallDialog close={close} id={String(arg)} />; break;
      case 'plugin-on': body = <PluginOnDialog close={close} id={String(arg)} />; break;
      case 'layout': body = <LayoutDialog close={close} />; break;
      case 'help': body = <HelpDialog close={close} />; break;
      case 'envelope': body = <EnvelopeDialog close={close} e={arg as AfEvent} />; break;
      default: body = null;
    }
  }
  return <>{palette ? <Palette /> : null}{body}</>;
}

