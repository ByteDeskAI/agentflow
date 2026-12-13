import { usePart, useStore } from '../../sdk/core';
import type { Manifest, PluginsApi } from '../../sdk/plugins';
import { Flag, Glyph, IconButton, SegSwitch, Toggle } from '../../sdk/ui';
import { Button } from '@agentflow/design-components/atoms';
import { Note } from '../molecules';
import type { ConsoleApi } from '../part';

const KIND_TIP = { code: 'Runs its own code in the console', process: 'Runs as a separate program', declarative: 'A YAML file, no code' } as const;

/** Installed plugins and the marketplace. Turning on a code plugin asks first, in a dialog. */
export function PluginsPage() {
  const pl = usePart<PluginsApi>('plugins'), con = usePart<ConsoleApi>('console');
  const ps = useStore(pl.store);
  const tab = useStore(con.store, (s) => s.plugTab);
  const inst = tab === 'installed';
  const installed = pl.installedList(), market = pl.marketList();
  const toggle = (p: Manifest & { on: boolean }) => {
    if (p.on) { pl.disable({ id: p.id }); return; }
    if (p.kind === 'code') con.open({ dialog: 'plugin-on', arg: p.id });
    else pl.enable({ id: p.id });
  };
  const list: Array<Manifest & { on?: boolean }> = inst ? installed : market;
  return (
    <div className="pg">
      <div className="ph">
        <h1 tabIndex={-1}>Plugins</h1>
        <SegSwitch label="Plugin list" value={tab} onChange={(v) => con.put({ plugTab: v })}
          options={[{ value: 'installed', label: `Installed ${installed.length}` }, { value: 'market', label: `Marketplace ${market.length}` }]} />
        <span className="su">{inst ? 'Plugins belong to you. A repository can only turn one off.' : 'From Helms-AI/agentflow-marketplace. Example listing.'}</span>
        <div className="r">
          <Toggle label="Safe mode" checked={ps.safe} onChange={(on) => pl.safeMode({ on })} />
          <span className="su" data-tip="Turn every plugin off for this session">Safe mode</span>
        </div>
      </div>
      <div className="pb" tabIndex={-1}>
        <Note tone="warn"><b>A plugin runs as you and is not sandboxed. </b>Install only what you trust. Each one is checked against its published hash and build attestation, and starts off.</Note>
        <table className="tbl plg">
          <thead><tr><th>Plugin</th><th>Kind</th><th className="opt">Version</th><th className="opt">Adds</th><th className="opt">Permissions</th><th /></tr></thead>
          <tbody>
            {list.length ? list.map((p) => (
              <tr key={p.id} data-plugin={p.id}>
                <td><div className="nm">{p.id}</div><div className="su">{p.desc}</div></td>
                <td><Flag tone={p.kind === 'code' ? 'warn' : undefined} title={KIND_TIP[p.kind]}>{p.kind}</Flag></td>
                <td className="mono opt">{p.ver}</td>
                <td className="opt"><div className="perm">{p.adds.map((a) => <Flag key={a}>{a}</Flag>)}</div></td>
                <td className="opt"><div className="perm">{p.perm.map((a) => <Flag key={a}>{a}</Flag>)}</div></td>
                <td className="act">
                  {inst ? (
                    <>
                      <span className="su">{ps.safe ? 'safe mode' : p.on ? 'on' : 'off'}</span>
                      <Toggle label={`Turn ${p.id} on or off`} checked={!!p.on && !ps.safe} disabled={ps.safe} onChange={() => toggle(p as Manifest & { on: boolean })} />
                      <IconButton small icon="trash" label={'Remove ' + p.id} onClick={() => pl.remove({ id: p.id })} />
                    </>
                  ) : (
                    <Button size="sm" onClick={() => con.open({ dialog: 'install', arg: p.id })}><Glyph name="dl" size={12} />Install</Button>
                  )}
                </td>
              </tr>
            )) : (
              <tr><td colSpan={6}>{inst ? 'No plugins installed.' : 'Everything in the marketplace is installed.'}</td></tr>
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
