import { describe, expect, it } from 'vitest';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';

const item = (id: string, later: Record<string, unknown> = {}) => ({
  id,
  label: id,
  kind: 'item',
  protocol: 'host/status-item@1',
  requests: [],
  ...later,
});
const rows = {
  id: 'rows',
  label: 'Rows',
  kind: 'view',
  protocol: 'acme/rows@1',
  fields: {},
  placement: 'holodeck',
  contract: { package: '@acme/contract', version: '1.0.0', export: 'rows' },
};
const panel = {
  id: 'panel',
  label: 'Panel',
  kind: 'view',
  protocol: 'acme/rows@1',
  fields: {},
  requests: [],
};

function source(
  id: string,
  offers: ReadonlyArray<{ readonly id: string }>,
  targets: Readonly<Record<string, string>>,
  points: readonly unknown[] = [],
): ExtensionSource {
  const manifest = {
    schemaVersion: 2,
    id,
    points,
    offers,
    bindings: offers.map((offer) => ({
      offer: offer.id,
      target: targets[offer.id] ?? 'host/status-bar',
    })),
  };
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
    expect(
      catalogue.points
        .find((one) => one.point === 'host/status-bar')
        ?.entries.map((entry) => entry.offer),
    ).toEqual(['acme/pulse']);
    expect([...a.refusals().refusedSources]).toEqual([]);
    expect([...catalogue.newer]).toEqual([
      ['acme', 'Left out: points.rows.placement, offers.next.badge'],
    ]);
    expect(catalogue.waiting.map((entry) => [entry.offer, entry.sentence])).toEqual([
      ['other/panel', 'other › Panel is waiting for a newer Omniview to read rows of acme.'],
    ]);
  });

  it('shows the first ten places and how many more, and to the author of a plugin in development what was wrong at each, also in the Problems', async () => {
    const offers = Array.from({ length: 12 }, (_, i) =>
      item(`n${String(i).padStart(2, '0')}`, { badge: 1 }),
    );
    const wrong = item('wrong', { kind: 'view' });
    const a = new ExtensionAuthority();
    await a.replaceSources([
      source('many', offers, {}),
      { ...source('mine', [wrong], {}), dev: true },
    ]);
    const newer = a.catalogue().newer;
    expect(newer.get('many')).toBe(
      `Left out: ${offers
        .slice(0, 10)
        .map((one) => `offers.${one.id}.badge`)
        .join(', ')} and 2 more`,
    );
    expect(newer.get('mine')).toBe(
      'Left out: offers.wrong.kind (kind of offer "wrong": expected item, the kind of host/status-item@1)',
    );
    expect([...a.refusals().newer]).toEqual([['mine', newer.get('mine')]]);
    a.dispose();
  });
});
