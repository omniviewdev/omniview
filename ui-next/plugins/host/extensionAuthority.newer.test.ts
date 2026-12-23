import { describe, expect, it } from 'vitest';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';

const item = (id: string, later: Record<string, unknown> = {}) => ({ id, label: id, kind: 'item', protocol: 'host/status-item@1', requests: [], ...later });
const rows = { id: 'rows', label: 'Rows', kind: 'view', protocol: 'acme/rows@1', fields: {}, placement: 'holodeck', contract: { package: '@acme/contract', version: '1.0.0', export: 'rows' } };
const panel = { id: 'panel', label: 'Panel', kind: 'view', protocol: 'acme/rows@1', fields: {}, requests: [] };

function source(id: string, offers: ReadonlyArray<{ readonly id: string }>, targets: Readonly<Record<string, string>>, points: readonly unknown[] = []): ExtensionSource {
  const manifest = { schemaVersion: 2, id, points, offers, bindings: offers.map(offer => ({ offer: offer.id, target: targets[offer.id] ?? 'host/status-bar' })) };
  return { id, generation: 'one', manifest: JSON.stringify(manifest), ordinaryReady: true };
}

describe('a plugin built for a later Omniview', () => {
  it('loads what this version understands, lists the rest by its place, and says why an offer at a newer point waits', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([
      source('acme', [item('pulse'), item('next', { badge: 'new' })], {}, [rows]),
      source('other', [panel], { panel: 'acme/rows' }),
    ]);
    const catalogue = a.catalogue();
    expect(catalogue.points.find(one => one.point === 'host/status-bar')?.entries.map(entry => entry.offer)).toEqual(['acme/pulse']);
    expect([...a.refusals().refusedSources]).toEqual([]);
    expect([...catalogue.newer]).toEqual([['acme', 'Left out: points.rows.placement, offers.next.badge']]);
    expect(catalogue.waiting.map(entry => [entry.offer, entry.sentence])).toEqual([['other/panel', 'other › Panel is waiting. acme declares rows in a way that needs a newer Omniview.']]);
  });
});
