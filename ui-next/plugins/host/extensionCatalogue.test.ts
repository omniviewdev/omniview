import type { ExtensionEdge, ExtensionManifest, ExtensionOffer, ExtensionPoint } from '@omniviewdev/runtime/internal/extensions-v1';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ExtensionAuthority, SOURCE_LIMIT, type CatalogueEntry, type ExtensionOutlet, type ExtensionSource } from './extensionAuthority';

const point = 'owner/tabs';
const locator = { package: '@unit/points', version: '1.2.0', export: 'tabs' };
const definition = { protocol: 'owner/item@1', kind: 'view', fields: { kind: 'string', tag: 'string' }, optional: ['tag'], read: { id: 'owner/rows@1', row: { title: 'string' } } } as const;
const tabs = { ...definition, id: 'tabs', placement: 'detail-tab', label: 'Detail tabs', contract: locator } as const satisfies ExtensionPoint;
const offer = { ...definition, id: 'detail', label: 'Detail', requests: ['kind'], requestRead: true } as const satisfies ExtensionOffer;
const edge: ExtensionEdge = { offer: 'detail', target: point };

type Named = Partial<Pick<ExtensionSource, 'name' | 'version' | 'ordinaryReady' | 'generation'>>;
function source(id: string, points: readonly ExtensionPoint[], offers: readonly ExtensionOffer[], bindings: readonly ExtensionEdge[], named: Named = {}): ExtensionSource {
  const manifest: ExtensionManifest = { schemaVersion: 1, id, points, offers, bindings };
  return { id, generation: 'one', manifest: JSON.stringify(manifest), ordinaryReady: points.length > 0, ...named };
}

const owner = source('owner', [tabs], [], [], { name: 'Owner', version: '2.0.0' });
const peer = source('peer', [], [offer], [edge], { name: 'Peer', version: '0.4.0' });
const visit = {};
const outlet = (patch: Partial<ExtensionOutlet> = {}): ExtensionOutlet => ({ point, owner: 'owner', placement: 'detail-tab', ready: true, visible: true, subject: 'item',
  connection: 'west', visit, scopeKey: 'first-incarnation', context: { kind: 'item' }, ...patch });
const entriesOf = (a: ExtensionAuthority, name = point): readonly CatalogueEntry[] => a.catalogue().points.find(p => p.point === name)?.entries ?? [];
const states = (entries: readonly CatalogueEntry[]) => entries.map(e => [e.offer, e.state]);

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});
afterEach(() => {
  vi.restoreAllMocks();
});

describe('the catalogue', () => {
  it('lists every point a running plugin declares with its owner, version and published fields, and each offer bound to it in host order', async () => {
    const a = new ExtensionAuthority();
    const second = source('aaa', [], [{ ...offer, label: 'Other' }], [edge], { name: 'Aaa' });
    await a.replaceSources([peer, owner, second]);
    expect(a.catalogue()).toEqual({
      points: [{ point, owner: 'owner', version: '2.0.0', label: 'Detail tabs', placement: 'detail-tab', protocol: 'owner/item@1', fields: ['kind', 'tag'], read: 'owner/rows@1', entries: [
        { point, offer: 'aaa/detail', label: 'Other', state: 'active', sentence: '' },
        { point, offer: 'peer/detail', label: 'Detail', version: '0.4.0', state: 'active', sentence: '' },
      ] }],
      waiting: [],
      refusedSources: new Map(),
    });
    a.dispose();
  });

  it('refuses an offer built for another definition than its owner declares, with a sentence that names both sides', async () => {
    const a = new ExtensionAuthority();
    const sameId = source('older', [], [{ ...offer, fields: { kind: 'string' }, optional: undefined, read: undefined, requestRead: undefined }], [edge], { name: 'Older' });
    const otherId = source('newer', [], [{ ...offer, protocol: 'owner/item@2' }], [edge], { name: 'Newer' });
    await a.replaceSources([owner, sameId, otherId]);
    expect(entriesOf(a).map(e => [e.offer, e.state, e.sentence])).toEqual([
      ['newer/detail', 'refused', 'Newer › Detail was built for owner/item@2; Owner now declares owner/item@1.'],
      ['older/detail', 'refused', 'Older › Detail was built for a different definition of owner/item@1 than Owner declares. Rebuild Older against Owner\'s current contract.'],
    ]);
    expect(a.point(point)).toEqual([]);
    a.dispose();
  });

  it('waits for an owner whose page is not ready and for a point that no running plugin declares', async () => {
    const a = new ExtensionAuthority();
    // The second offer is built for a point of a plugin that is not installed.
    const away = { ...offer, id: 'away', label: 'Away', protocol: 'absent/item@1', read: { ...definition.read, id: 'absent/rows@1' } };
    const elsewhere = source('peer', [], [offer, away], [edge, { offer: 'away', target: 'absent/panel' }], { name: 'Peer' });
    await a.replaceSources([{ ...owner, ordinaryReady: false }, elsewhere]);
    expect(entriesOf(a).map(e => [e.offer, e.state, e.sentence])).toEqual([['peer/detail', 'waiting', 'Peer › Detail is waiting for Owner to finish loading its pages.']]);
    expect(a.catalogue().waiting).toEqual([{ point: 'absent/panel', offer: 'peer/away', label: 'Away', state: 'waiting', sentence: 'Peer › Away is waiting for absent to declare panel.' }]);
    a.setOrdinaryReady('owner', true);
    expect(states(entriesOf(a))).toEqual([['peer/detail', 'active']]);
    a.dispose();
  });

  it('lists a plugin whose manifest was refused with the host’s sentence, whoever refused it', async () => {
    const a = new ExtensionAuthority();
    const rows: ExtensionSource[] = [
      { ...peer, id: 'undecodable', manifest: '{"schemaVersion":2}' },
      { id: 'unreadable', generation: 'one', manifest: '', ordinaryReady: false, error: 'extensions.v1.json could not be read.' },
      owner, peer,
    ];
    await a.replaceSources(rows);
    expect([...a.catalogue().refusedSources]).toEqual([
      ['undecodable', 'Extension manifest schemaVersion: expected 1'],
      ['unreadable', 'extensions.v1.json could not be read.'],
    ]);
    await a.replaceSources([owner, { ...peer, manifest: JSON.stringify({ ...JSON.parse(peer.manifest) as Record<string, unknown>, bindings: [] }) }]);
    expect([...a.catalogue().refusedSources]).toEqual([['peer', 'Its extension manifest changed without a reload.']]);
    await a.replaceSources([owner, { ...peer, generation: 'two' }]);
    expect(a.catalogue().refusedSources.size).toBe(0);
    expect(states(entriesOf(a))).toEqual([['peer/detail', 'active']]);
    a.dispose();
  });

  it('says that an offer failed, from the diagnostics, until its step completes or it is replaced', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peer]);
    const [binding] = a.point(point);
    a.diagnostics.failed(binding, 'render', new Error('boom'));
    expect(entriesOf(a)).toMatchObject([{ offer: 'peer/detail', state: 'failed', sentence: 'Peer › Detail failed in Owner › Detail tabs: boom' }]);
    a.diagnostics.timed(binding, 'render', 3);
    expect(states(entriesOf(a))).toEqual([['peer/detail', 'active']]);
    a.diagnostics.failed(binding, 'load', undefined, 'Its views module could not be read.');
    await a.replaceSources([owner, { ...peer, generation: 'two' }]);
    expect(states(entriesOf(a))).toEqual([['peer/detail', 'active']]);
    expect(a.diagnostics.getSnapshot().records.size).toBe(0);
    a.dispose();
  });
});

describe('what a limit left out', () => {
  const kind = { ...offer, requests: ['kind'] } as const satisfies ExtensionOffer;
  const crowd = (id: string, ids: readonly string[], applies?: string): ExtensionSource => source(id, [], ids.map(offerId => ({ ...kind, id: offerId })),
    ids.map(offerId => ({ target: point, offer: offerId, ...(applies === undefined ? {} : { when: [{ field: 'kind', equals: applies }] }) })));

  it('records the offers beyond a contributor’s first 32 as over the limit', async () => {
    const a = new ExtensionAuthority();
    const ids = Array.from({ length: 34 }, (_, i) => `x${String(i).padStart(2, '0')}`);
    await a.replaceSources([owner, crowd('crowd', ids)]);
    const over = entriesOf(a).filter(e => e.state === 'over');
    expect(over.map(e => e.offer)).toEqual(['crowd/x32', 'crowd/x33']);
    expect(over[0].sentence).toBe('crowd › Detail is over the limit for Owner › Detail tabs: a plugin shows at most 3 of its offers there at a time, taken in order from the first 32 it binds to it.');
    a.dispose();
  });

  it('records the offers a placement drops because their contributor already shows three, and forgets them when the placement ends', async () => {
    const a = new ExtensionAuthority();
    const watcher = vi.fn();
    a.subscribeCatalogue(watcher);
    await a.replaceSources([owner, crowd('peer', ['a', 'b', 'c', 'd', 'e'], 'match')]);
    await Promise.resolve();
    expect(entriesOf(a).every(e => e.state === 'active')).toBe(true);
    const holder = {};
    const placement = a.setPlacement(holder, outlet({ context: { kind: 'match' } }))!;
    expect(a.eligible(placement)).toHaveLength(SOURCE_LIMIT);
    await Promise.resolve();
    expect(states(entriesOf(a))).toEqual([['peer/a', 'active'], ['peer/b', 'active'], ['peer/c', 'active'], ['peer/d', 'over'], ['peer/e', 'over']]);
    expect(watcher).toHaveBeenCalledTimes(2);
    a.setPlacement(holder, outlet({ context: { kind: 'other' } }));
    expect(a.eligible(placement)).toEqual([]);
    await Promise.resolve();
    expect(entriesOf(a).every(e => e.state === 'active')).toBe(true);
    a.setPlacement(holder, outlet({ context: { kind: 'match' } }));
    a.eligible(placement);
    expect(entriesOf(a).filter(e => e.state === 'over')).toHaveLength(2);
    a.endPlacement(placement);
    expect(entriesOf(a).every(e => e.state === 'active')).toBe(true);
    a.dispose();
  });
});

describe('the catalogue as a store', () => {
  it('is the same object until something in it changes, and a timing is nothing in it', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peer]);
    const first = a.catalogue();
    const [binding] = a.point(point);
    a.diagnostics.timed(binding, 'render', 12);
    a.diagnostics.timed(binding, 'load', 300);
    await a.replaceSources([owner, peer]);
    expect(a.catalogue()).toBe(first);
    a.diagnostics.failed(binding, 'render', new Error('boom'));
    expect(a.catalogue()).not.toBe(first);
    a.dispose();
  });

  it('tells a subscriber once, in a microtask, of each change to the catalogue and of none that is not', async () => {
    const a = new ExtensionAuthority();
    const watcher = vi.fn();
    const stop = a.subscribeCatalogue(watcher);
    await a.replaceSources([owner, peer]);
    await Promise.resolve();
    expect(watcher).toHaveBeenCalledOnce();
    const [binding] = a.point(point);
    a.diagnostics.timed(binding, 'render', 12);
    a.diagnostics.failed(binding, 'render', new Error('boom'));
    a.diagnostics.failed(binding, 'render', new Error('boom'));
    await Promise.resolve();
    expect(watcher).toHaveBeenCalledTimes(2);
    a.retireSource('peer');
    a.diagnostics.timed(binding, 'render', 20);
    await Promise.resolve();
    expect(watcher).toHaveBeenCalledTimes(3);
    expect(entriesOf(a)).toEqual([]);
    stop();
    a.retireSource('owner');
    await Promise.resolve();
    expect(watcher).toHaveBeenCalledTimes(3);
    a.dispose();
  });

  it('is made only when it is asked for while nobody watches', async () => {
    const a = new ExtensionAuthority();
    const spy = vi.spyOn(a, 'catalogue');
    await a.replaceSources([owner, peer]);
    await Promise.resolve();
    expect(spy).not.toHaveBeenCalled();
    a.dispose();
  });

  it('is made without evaluating a condition, whatever the placement’s context would say', async () => {
    const a = new ExtensionAuthority();
    const touched = vi.fn();
    const context = new Proxy({ kind: 'item' }, { get: touched, getOwnPropertyDescriptor: touched, ownKeys: touched, has: touched });
    const conditional = source('peer', [], [offer], [{ ...edge, when: [{ field: 'kind', equals: 'item' }] }], { name: 'Peer' });
    await a.replaceSources([owner, conditional]);
    const placement = a.setPlacement({}, outlet({ context }))!;
    expect(states(entriesOf(a))).toEqual([['peer/detail', 'active']]);
    expect(touched).not.toHaveBeenCalled();
    a.eligible(placement);
    expect(touched).toHaveBeenCalled();
    a.dispose();
  });
});
