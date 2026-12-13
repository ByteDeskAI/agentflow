import { useState } from 'react';
import { useCatalog, usePart, useStore } from '../../sdk/core';
import { SCOPES, type GatewayApi, type Scope, type Where } from '../../sdk/gateway';
import { Code, Flag, Glyph, IconButton, ListRow, OptionSelect, SegSwitch, Section, Toggle, type UiApi } from '../../sdk/ui';
import { Button, Input } from '@agentflow/design-components/atoms';
import { CliRow, Note } from '../molecules';
import type { ConsoleApi } from '../part';

/* ── connections: the local socket, network access, tokens, apps, audit ── */
export function ConnectionsTab() {
  const gw = usePart<GatewayApi>('gateway'), ui = usePart<UiApi>('ui');
  const g = useStore(gw.store);
  const [asking, setAsking] = useState(false);
  const [draft, setDraft] = useState<{ name: string; where: Where; scopes: Scope[]; days: number }>({ name: '', where: 'local', scopes: ['events:read'], days: 30 });
  const [shown, setShown] = useState<string | null>(null);
  const flip = (sc: Scope) => setDraft((d) => ({ ...d, scopes: d.scopes.includes(sc) ? d.scopes.filter((x) => x !== sc) : [...d.scopes, sc] }));
  const create = () => { const id = gw.tokenCreate(draft); if (id) { setShown(id); setDraft((d) => ({ ...d, name: '' })); } };
  return (
    <div className="qgrid reach">
      <Section title="How apps reach the bus" right={<span className="su">Each app needs a token</span>}>
        <ListRow lead={<Flag tone="ok">on</Flag>} actions={<span className="su mono">always</span>}>
          <span className="nm">Local socket</span><span className="su">  Apps on this computer. Nothing listens on the network.</span>
        </ListRow>
        <ListRow lead={<Flag tone={g.network.on ? 'warn' : 'neutral'}>{g.network.on ? 'on' : 'off'}</Flag>}
          actions={<Toggle label="Turn network access on or off" checked={g.network.on || asking} onChange={(on) => (on ? setAsking(true) : (setAsking(false), gw.network({ on: false })))} />}>
          <span className="nm">Network</span><span className="su">  {g.network.on ? `Listening on ${g.network.addr}, TLS ${g.network.tls}.` : 'Off by default. Apps on other machines cannot connect.'}</span>
        </ListRow>
        {asking && !g.network.on ? (
          <div className="ask" role="group" aria-label="Confirm network access">
            <Note tone="warn">Apps on other machines can then connect with a network token. Events marked private never leave this machine, and every connection is logged.</Note>
            <div className="bar">
              <Button size="sm" onClick={() => { gw.network({ on: true }); setAsking(false); }}><Glyph name="check" size={12} />Turn on network access</Button>
              <Button size="sm" onClick={() => setAsking(false)}>Cancel</Button>
            </div>
          </div>
        ) : null}
        <CliRow cmd={g.network.on ? 'agentflow bus serve --network --addr 0.0.0.0:7421' : 'agentflow bus serve --local-only'} mcp="agentflow_bus_network" onCopy={() => ui.copy({ text: 'agentflow bus serve --network', what: 'Command' })} />
      </Section>

      <Section title="Connected apps" right={<span className="su">{g.clients.filter((c) => c.connected).length} of {g.clients.length} connected</span>}>
        {g.clients.map((c) => (
          <div key={c.id} className="qbox" data-client={c.id}>
            <ListRow lead={<Flag tone={c.connected ? 'ok' : 'neutral'}>{c.connected ? 'connected' : 'offline'}</Flag>}>
              <span className="nm">{c.name}</span><span className="su mono">  {c.where}, {c.token || 'no token'}</span>
            </ListRow>
            <div className="pats">
              {c.patterns.map((p) => (
                <span key={p} className="pat mono">{p}<IconButton small icon="x" label={`Stop ${c.name} following ${p}`} onClick={() => gw.follow({ client: c.id, pattern: p, on: false })} /></span>
              ))}
              {!c.connected ? <span className="su">{c.where === 'network' && !g.network.on ? 'Connects when network access is on.' : !c.token ? 'Its token was revoked.' : ''}</span> : null}
            </div>
          </div>
        ))}
      </Section>

      <Section className="wide" title="Tokens" right={<span className="su">The secret shows once. Network tokens expire within 90 days.</span>}>
        <table className="tbl tokens">
          <thead><tr><th>Token</th><th>Allows</th><th className="opt">Expires</th><th /></tr></thead>
          <tbody>
            {g.tokens.map((k) => (
              <tr key={k.id} data-token={k.id}>
                <td><div className="nm">{k.name}</div><div className="su mono">{k.id}, {k.where}</div></td>
                <td className="su">{k.scopes.map((sc) => SCOPES.find((x) => x.id === sc)?.label).join(', ')}</td>
                <td className="opt su">in {k.days} days</td>
                <td className="act"><Button size="sm" onClick={() => gw.tokenRevoke({ id: k.id })}>Revoke</Button></td>
              </tr>
            ))}
          </tbody>
        </table>
        <div className="newtok">
          <label className="cf"><span>App name</span><Input value={draft.name} aria-label="App name" placeholder="Grafana on build-01" onChange={(e) => setDraft((d) => ({ ...d, name: e.target.value }))} /></label>
          <SegSwitch label="Where the app runs" value={draft.where} onChange={(v) => setDraft((d) => ({ ...d, where: v, days: Math.min(d.days, v === 'network' ? 90 : 365) }))}
            options={[{ value: 'local', label: 'This computer' }, { value: 'network', label: 'Network' }]} />
          <div className="scopes">
            {SCOPES.map((sc) => (
              <label key={sc.id} className="chk"><input type="checkbox" checked={draft.scopes.includes(sc.id)} onChange={() => flip(sc.id)} />{sc.label}</label>
            ))}
          </div>
          <OptionSelect small fit label="Expires" value={String(draft.days)} onChange={(v) => setDraft((d) => ({ ...d, days: Number(v) }))}
            options={[7, 30, 90, ...(draft.where === 'local' ? [365] : [])].map((n) => ({ v: String(n), l: `in ${n} days` }))} />
          <Button size="sm" onClick={create}><Glyph name="plus" size={12} />Create token</Button>
        </div>
        {shown ? (
          <Note tone="ok"><b>{shown} created. </b>In the product the secret shows here once, for you to copy into the app. The demo has no real secrets.</Note>
        ) : null}
      </Section>

      <Section title="Audit" right={<span className="su">Connections and commands</span>}>
        <div className="audit">
          {g.audit.map((a, i) => (
            <ListRow key={g.audit.length - i} fresh={i === 0} lead={<span className="mono su">{a.time}</span>} actions={<span className="mono su">{a.who}</span>}>{a.text}</ListRow>
          ))}
        </div>
      </Section>
    </div>
  );
}

/* ── screen events: which leave the browser, and why ── */
export function ScreenEventsTab() {
  const gw = usePart<GatewayApi>('gateway');
  const g = useStore(gw.store);
  const cat = useCatalog();
  const rows = cat.events().filter((e) => e.delivery === 'transient' && e.owner !== 'core' && e.owner !== 'daemon' && e.owner !== 'gateway');
  const cicost = g.clients.find((c) => c.id === 'cicost');
  return (
    <div className="rows">
      <Note>Small screen events, such as a selection or a page change, stay in the browser. One leaves only when two things are true: its publisher marked it public, and a connected app subscribes to it. Stored events always go to the daemon's message store.</Note>
      <table className="tbl screen">
        <thead><tr><th>Event</th><th>Marked</th><th>Leaves the browser</th><th className="opt">Counted here</th><th /></tr></thead>
        <tbody>
          {rows.map((e) => {
            const d = gw.decide(e.type), c = g.crossing[e.type];
            const follows = !!cicost && cicost.patterns.includes(e.type);
            return (
              <tr key={e.type} data-event={e.type}>
                <td><div className="nm mono">{e.type}</div><div className="su">{e.title}. Published by {e.owner}.</div></td>
                <td><Flag tone={e.visibility === 'public' ? 'info' : 'neutral'}>{e.visibility}</Flag></td>
                <td><Flag tone={d.leaves ? 'warn' : 'ok'}>{d.leaves ? 'yes' : 'no'}</Flag><div className="su">{d.why}{d.to.length ? ` To ${d.to.join(', ')}.` : ''}</div></td>
                <td className="opt su mono">{c ? `${c.crossed} out, ${c.kept} kept` : 'none yet'}</td>
                <td className="act">
                  {e.visibility === 'public' && cicost ? (
                    <Button size="sm" onClick={() => gw.follow({ client: 'cicost', pattern: e.type, on: !follows })}>{follows ? 'Unsubscribe ci-cost' : 'Subscribe ci-cost'}</Button>
                  ) : <span className="su">{e.visibility === 'private' ? 'Nobody outside can ask' : ''}</span>}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

/* ── packages: how the SDK is published ── */
const PACKAGES = [
  { id: 'npm', name: 'npm package', lang: 'TypeScript', what: '@agentflow/sdk', install: 'npm install @agentflow/sdk@0.69.0', note: 'The console, plugins and other web or Node apps.', setup: 'Needs an npm account and a publish token saved as a repository secret.' },
  { id: 'go', name: 'Go module', lang: 'Go', what: 'github.com/Helms-AI/agentflow/sdk', install: 'go get github.com/Helms-AI/agentflow/sdk@v0.69.0', note: 'The daemon, server-side plugins and other Go apps. Uses generics for typed events.', setup: 'Nothing to set up: Go reads the version tag.' },
  { id: 'release', name: 'GitHub Release files', lang: 'Both', what: 'agentflow-sdk-ts-0.69.0.tgz, agentflow-sdk-go-0.69.0.zip, checksums.txt', install: 'gh release download v0.69.0 -p "agentflow-sdk-*"', note: 'For machines without a registry. Signed with the same build attestation as the binary.', setup: 'Added to the existing release workflow.' },
];

export function PackagesTab() {
  const ui = usePart<UiApi>('ui');
  return (
    <div className="rows">
      <Note>TypeScript and Go come first. All three share one version with the agentflow release, so a plugin built against 0.69 runs on agentflow 0.69.</Note>
      <div className="pkgs">
        {PACKAGES.map((p) => (
          <div key={p.id} className="pkg" data-pkg={p.id}>
            <div className="sub-eyebrow">{p.lang}</div>
            <div className="nm">{p.name}</div>
            <div className="mono su">{p.what}</div>
            <p>{p.note}</p>
            <div className="instl"><Code>{p.install}</Code><IconButton small icon="copy" label={'Copy: ' + p.install} onClick={() => ui.copy({ text: p.install, what: 'Command' })} /></div>
            <div className="su">{p.id === 'npm' ? <Flag tone="warn">needs setup</Flag> : <Flag tone="ok">ready</Flag>} {p.setup}</div>
          </div>
        ))}
      </div>
    </div>
  );
}
