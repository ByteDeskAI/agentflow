/**
 * The daemon, simulated. In agentflow the daemon watches git, GitHub and the deploys and publishes
 * what happens. Here a timer replays example activity on the same bus, under the owner `daemon`,
 * so the console has something live to show. Every event names the flow step it belongs to.
 */
import { createStore, definePart, event, t, type PartContext, type Store } from '../sdk/core';
import type { ConfigApi } from '../sdk/config';
import type { HostState } from './host';
import { EXAMPLE_LOADED, EXAMPLE_REQUESTS, exampleStates } from './live/example';
import { createAssistantDemo } from './live/assistant';
import { createDraftDemo } from './screens/ai/demo';
import { createSettingsDemo } from './screens/settings/demo';

/** How the console is connected to the daemon. `example` is the simulated daemon of the demo build. */
export type Link = 'example' | 'connecting' | 'live' | 'reconnecting' | 'offline' | 'signed-out';

export interface DaemonState {
  /** True when the daemon is real. The settings are still examples until the flow editor reads the repository. */
  real: boolean;
  link: Link;
  /** Why the link is not live, in words for a person. */
  note: string;
  repository: string;
  branch: string;
  head: string;
}

/** What every daemon part offers, simulated or real. */
export interface DaemonApi {
  store: Store<DaemonState>;
  /** Start delivering events. */
  run(): void;
  halt(): void;
}

const P = { text: t.doc(t.string, 'One line for people.'), step: t.doc(t.string, 'The flow step this event belongs to.') };
const ev = (type: string, title: string, step: string, text: string) => event(type, P, { title, example: { text, step } });

export const DAEMON_EVENTS = [
  ev('git.branch.created', 'A task branch was created', 'start', 'feat/482-flow-editor from develop'),
  ev('git.commit.created', 'A commit was made', 'commit', 'feat(482): add lane layout'),
  ev('gh.pr.opened', 'A pull request was opened', 'pr', '#241 into develop, draft'),
  ev('gh.checks.completed', 'Checks finished on a pull request', 'checks', '#241 ci / test passed in 3m 12s'),
  ev('gh.pr.merged', 'A pull request was merged', 'merge', '#239 merged into develop'),
  ev('release.version.published', 'A version was released', 'release', 'v0.69.1 tagged on main'),
  ev('deploy.staging.finished', 'A deploy to staging finished', 'stg', 'v0.69.1 on staging'),
  ev('deploy.production.finished', 'A deploy to production finished', 'prod', 'v0.69.0 on production'),
];

/** The example activity, in order. `{base}` and `{def}` become the integration and default branch. */
const FEED: Array<[type: string, text: string]> = [
  ['git.branch.created', 'feat/482-flow-editor from {base}'], ['git.commit.created', 'feat(482): add lane layout'],
  ['gh.pr.opened', '#241 into {base}, draft'], ['gh.checks.completed', '#241 ci / test passed in 3m 12s'],
  ['gh.pr.merged', '#239 merged into {base}'], ['release.version.published', 'v0.69.1 tagged on {def}'],
  ['deploy.staging.finished', 'v0.69.1 on staging'], ['gh.checks.completed', '#240 convention passed'],
  ['git.commit.created', 'fix(482): keep base lane next to work'], ['deploy.production.finished', 'v0.69.0 on production'],
];

export const FEED_MS = 5600;

function setup(ctx: PartContext) {
  const { port } = ctx;
  // the fields the real host fills, on example data, so the screens that read the daemon can be seen here
  const store = createStore<HostState>({
    real: false, link: 'example', note: '', repository: 'Helms-AI/agentflow', branch: 'develop', head: '',
    phase: 'connected', reason: '', signed: true, loaded: EXAMPLE_LOADED, loadedAt: Date.now(),
    stream: { state: 'live', reason: '' }, ready: true, live: exampleStates(0), commander: true, loading: false, requests: EXAMPLE_REQUESTS, commanderNote: '', navigationNote: '',
  });
  const settingsDemo = createSettingsDemo((settings: unknown) => store.patch({ live: { ...store.get().live, settings } }));
  store.patch({ live: { ...store.get().live, settings: settingsDemo.state() } });
  // Draft with AI answers on example data: the example drafts stand first in the ai state.
  const draftDemo = createDraftDemo(() => store.patch({ live: { ...store.get().live, ai: draftDemo.merge(exampleStates(frame).ai) } }));
  // The assistant on example data: a scripted AG-UI stream.
  const assistantDemo = createAssistantDemo();
  let demoHarnesses = store.get().live.harnesses as { harnesses: Array<{ id: string; [key: string]: unknown }>; [key: string]: unknown };
  let harnessTimer: ReturnType<typeof setTimeout> | undefined;
  // #connection shows the reconnect help; "Try again" goes back to the Overview
  const AWAY = 'This is the reconnect help on example data. In the real console it appears when the sign-in has expired.';
  const place = () => store.patch(location.hash === '#connection' ? { phase: 'reconnect', reason: AWAY } : { phase: 'connected', reason: '' });
  place();
  addEventListener('hashchange', place);
  ctx.onStop(() => removeEventListener('hashchange', place));
  let frame = 0;
  let i = 0;
  const stepOf = (type: string) => (DAEMON_EVENTS.find((e) => e.type === type)?.example?.step as string) || '';
  const next = () => {
    const entry = FEED[i++ % FEED.length];
    if (!entry) return;
    const [type, raw] = entry;
    let text = raw;
    if (ctx.has('config')) {
      const m = ctx.use<ConfigApi>('config').model();
      text = raw.replace('{base}', m.baseBranch().name).replace('{def}', m.defaultBranch().name);
    }
    port.publish({ type, payload: { text, step: stepOf(type) } });
    // every second event the example checkout changes too, as a delta of the stream would
    if (i % 2 === 0) { const frameStates = exampleStates(++frame); demoHarnesses = { ...demoHarnesses, checked_at: new Date().toISOString() }; store.patch({ live: { ...frameStates, ai: draftDemo.merge(frameStates.ai), settings: settingsDemo.state(), harnesses: demoHarnesses } }); }
  };
  let timer: ReturnType<typeof setInterval> | null = null;
  const run = () => { if (!timer) timer = setInterval(() => { if (!document.hidden) next(); }, FEED_MS); };
  const halt = () => { if (timer) clearInterval(timer); timer = null; };
  ctx.onStop(() => { halt(); clearTimeout(harnessTimer); draftDemo.stop(); });
  return {
    store,
    /** Publish the next example event now. */
    next,
    /** Publish a few at once, as if they had happened before the page opened. */
    warm(n: number) { for (let k = 0; k < n; k++) next(); },
    run,
    halt,
    worktree: 'main',
    /** What the assistant needs besides request: a session, the console address and the network (here, the script). */
    session: () => 'example-session',
    renew: () => Promise.resolve(false),
    base: new URL('./', location.href),
    send: (url: string, init: RequestInit) => assistantDemo.send(url, init),
    /** The requests the example assistant received, for the browser tests. */
    assistantCalls: () => assistantDemo.calls,
    assistantPosts: () => assistantDemo.posts,
    /** Loses the stream of the assistant's running turn, as a network drop would. */
    assistantDrop: () => assistantDemo.drop(),
    /** The example answers a reply as the daemon does: first a confirmation is asked, then the reply is delivered. */
    request<T>(path: string, body?: { approval?: string; content?: string; draft?: boolean; keys?: string[]; operation?: string; value?: unknown }): Promise<T> {
      // Flow editor actions use isolated example responses in the demo build.
      if (path === 'api/document') {
        const base = /^\s*base:\s*(.*)$/m.exec(body?.content || '')?.[1] || '';
        return Promise.resolve({ value: { worktree: { base } }, schema: { type: 'object', properties: { worktree: { type: 'object', properties: { base: { type: 'string' } } } } } } as T);
      }
      if (path === 'api/document/edit') {
        if (body?.keys?.join('.') !== 'worktree.base') return Promise.reject(new Error('This example supports editing worktree.base only.'));
        const content = body.operation === 'remove' ? 'worktree: {}\n' : 'worktree:\n  base: ' + String(body.value || '') + '\n';
        return Promise.resolve({ content } as T);
      }
      if (path === 'api/preview') return Promise.resolve({ before: 'worktree:\n  base: develop\n', after: body?.content || '', approval: 'example', destination: 'Example only', reason: 'Example data: nothing will be published.', plan: { diff: '', changes: [] } } as T);
      if (path === 'api/publish') return Promise.resolve({ state: 'Example only: nothing was published.' } as T);
      if (path === 'api/harnesses/check') return Promise.resolve({} as T);
      if (path === 'api/harnesses/probe') {
        const ids = (body as { ids?: string[] } | undefined)?.ids || demoHarnesses.harnesses.map(item => item.id);
        demoHarnesses = { ...demoHarnesses, probing: ids };
        store.patch({ live: { ...store.get().live, harnesses: demoHarnesses } });
        clearTimeout(harnessTimer);
        harnessTimer = setTimeout(() => {
          demoHarnesses = { ...demoHarnesses, probing: [], checked_at: new Date().toISOString(), harnesses: demoHarnesses.harnesses.map(item => ids.includes(item.id) ? { ...item, code: 'ok', probe: { status: 'ok', code: 'ok', probed_at: new Date().toISOString(), duration_ms: 500 } } : item) };
          store.patch({ live: { ...store.get().live, harnesses: demoHarnesses } });
        }, 2000);
        return Promise.resolve({} as T);
      }
      const settings = settingsDemo.request(path, body);
      if (settings !== undefined) return Promise.resolve(settings as T);
      const assisted = assistantDemo.request(path, body);
      if (assisted !== undefined) return Promise.resolve(assisted as T);
      const drafted = draftDemo.request(path, body);
      if (drafted !== undefined) return Promise.resolve(drafted as T);
      if (path !== 'api/reply') return Promise.reject(new Error('The demo has no daemon to ask.'));
      return Promise.resolve((body?.approval
        ? { state: 'answered' }
        : { approval: 'example', policy: { action: 'review_reply', level: 'confirm', source: '.agentflow/config.yml' }, reason: 'Example data: nothing is sent.' }) as T);
    },
    loadRequests() { store.patch({ requests: [] }); return Promise.resolve(); },
    retry() { location.hash = '#overview'; return Promise.resolve(); },
    /** As Resync does: the stream starts over and is live again. */
    resync() {
      store.patch({ loading: true, stream: { state: 'resyncing', reason: '' } });
      setTimeout(() => store.patch({ loading: false, loadedAt: Date.now(), stream: { state: 'live', reason: '' } }), 600);
      return Promise.resolve();
    },
  };
}

export type ExampleDaemonApi = ReturnType<typeof setup>;

export const daemonPart = definePart<ExampleDaemonApi>({
  id: 'daemon',
  title: 'Daemon (simulated)',
  version: '0.69.0',
  desc: 'Stands in for the agentflow daemon: example git, GitHub, release and deploy events.',
  kind: 'daemon',
  source: 'daemon',
  events: DAEMON_EVENTS,
  setup,
});
