/**
 * Plugin agentflow-developer: works the `learning` queue. Each reported CI step becomes a drafted
 * issue in the marketplace repository, so agentflow can learn the step. The first attempt fails
 * on purpose in this demo, to show the queue retrying.
 */
import { definePart, event, t, usePart, useSdk, useStore, type Job } from '../sdk/core';
import type { ConfigApi } from '../sdk/config';
import type { StoreApi } from '../sdk/store';
import type { StreamApi } from '../sdk/stream';
import { Flag, ListRow } from '../sdk/ui';
import { Button } from '@agentflow/design-components/atoms';
import { panelSeam, type ConsoleApi } from '../console/part';

export const issueDrafted = event('plugin.agentflow-developer.issue.drafted', { job: t.string, repository: t.string, number: t.number, text: t.opt(t.string) },
  { title: 'An issue was drafted for a CI step agentflow cannot read', example: { job: 'publish-legacy', repository: 'Helms-AI/agentflow-marketplace', number: 58 } });

export function LearningPanel() {
  const cfg = usePart<ConfigApi>('config'), con = usePart<ConsoleApi>('console');
  const st = useStore(cfg.store);
  useStore(usePart<StreamApi>('stream').store, (s) => s.last);
  const sdk = useSdk();
  const jobs: Job[] = sdk.has('store') ? (sdk.use<StoreApi>('store').queues().find((q) => q.name === 'learning')?.jobs || []) : [];
  const un = cfg.model().jobs().filter((j) => j.opaque);
  return (
    <div className="plugpanel">
      <div className="bar"><Flag tone="info">Plugin</Flag><span className="su">Panel from agentflow-developer. It works the learning queue.</span></div>
      <div className="rows">
        {un.length ? un.map((j) => (
          <ListRow key={j.name} lead={<Flag tone="warn">Unknown step</Flag>}
            actions={<Button size="sm" onClick={() => con.open({ dialog: 'report', arg: j.name })}>{st.reported[j.name] ? 'Report again' : 'Report'}</Button>}>
            <span className="mono">{j.name}</span><span className="su">  {j.run}</span>
          </ListRow>
        )) : <div className="empty-line">Agentflow can read every step in this pipeline.</div>}
        {jobs.map((j) => (
          <ListRow key={j.id} lead={<Flag tone={j.state === 'done' ? 'ok' : j.state === 'dead' ? 'bad' : 'info'}>{j.state}</Flag>}>
            <span className="mono">learning</span><span className="su">  {(j.body as { job?: string }).job} from {j.source}, attempt {j.attempts}{j.note ? `, ${j.note}` : ''}</span>
          </ListRow>
        ))}
      </div>
    </div>
  );
}

export const developer = definePart({
  id: 'plugin:agentflow-developer', title: 'agentflow-developer', version: '0.3.1', kind: 'plugin', source: 'plugin:agentflow-developer',
  desc: 'Reports CI steps agentflow cannot read and tracks the issues.', requires: ['config', 'console'],
  implements: ['console.panel'], events: [issueDrafted],
  setup(ctx) {
    const { port } = ctx;
    let n = 57;
    ctx.onStop(port.queue('learning').work<{ job: string; repository: string }>(port.owner, (job) => new Promise<void>((ok, fail) => {
      setTimeout(() => {
        if (job.attempts === 1) { fail(new Error('GitHub asked to slow down, trying again')); return; }
        port.publish(issueDrafted, { job: job.body.job, repository: 'Helms-AI/agentflow-marketplace', number: ++n, text: `#${n} learn ${job.body.job}` });
        ok();
      }, 900);
    })));
    port.contribute(panelSeam, 'learning', { id: 'learning', name: 'Learning', order: 85, from: 'plugin agentflow-developer', Panel: LearningPanel });
    return {};
  },
});
