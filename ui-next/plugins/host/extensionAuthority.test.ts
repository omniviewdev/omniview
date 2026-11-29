import { createHash, webcrypto } from 'node:crypto';
import { TextEncoder } from 'node:util';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import type { ExtensionEdge, ExtensionManifest, ExtensionOffer, ExtensionPoint } from '@omniviewdev/runtime/internal/extensions-v1';
import { ExtensionAuthority, type ExtensionBinding, type ExtensionOutlet, type ExtensionSource } from './extensionAuthority';

// JSDOM does not implement Web Crypto digests. Exercise the real SHA-256 and UTF-8 implementations, not a canned pin.
beforeAll(() => {
  vi.stubGlobal('crypto', webcrypto);
  vi.stubGlobal('TextEncoder', TextEncoder);
});
afterAll(() => vi.unstubAllGlobals());

const point = 'owner/tabs';
const offer = 'peer/detail';
const locator = { package: '@unit/points', version: '1.2.0', export: 'tabs' };
const definition = {
  protocol: 'owner/item@1', kind: 'view', fields: { kind: 'string', tag: 'string', count: 'number' }, optional: ['tag'],
  read: { id: 'owner/rows@1', row: { title: 'string', rank: 'number' } },
} as const;
const tabs = { ...definition, id: 'tabs', placement: 'detail-tab', label: 'Detail', contract: locator } as const satisfies ExtensionPoint;
const detail = { ...definition, id: 'detail', label: 'Shared label', requests: ['kind', 'tag', 'count'], requestRead: true } as const satisfies ExtensionOffer;
const edge: ExtensionEdge = { offer: 'detail', target: point };
const digest = (text: string) => createHash('sha256').update(text, 'utf8').digest('hex');
const pin = (id: string) => `sha256:${digest(id)}`;

function source(id: string, points: readonly ExtensionPoint[], offers: readonly ExtensionOffer[], bindings: readonly ExtensionEdge[]): ExtensionSource {
  const manifest: ExtensionManifest = { schemaVersion: 1, id, points, offers, bindings };
  return { id, pin: pin(id), generation: 'one', manifest: JSON.stringify(manifest), ordinaryReady: points.length > 0,
    features: offers.filter(o => o.kind === 'section' || (o.kind === 'menu' && o.action.kind === 'info')).map(o => o.id).sort(),
    views: offers.filter(o => o.kind === 'view').map(o => o.id).sort() };
}

const owner = source('owner', [tabs], [], []);
const peer = source('peer', [], [detail], [edge]);
// The contributor asks for one scalar only, so a changed `count` is not a change to what it receives.
const kindOnly = source('peer', [], [{ ...detail, requests: ['kind'] }], [edge]);

const visit = {};
function outlet(patch: Partial<ExtensionOutlet> = {}): ExtensionOutlet {
  return { point, owner: 'owner', placement: 'detail-tab', ready: true, visible: true, subject: 'item', connection: 'west',
    visit, scopeKey: 'first-incarnation', context: { kind: 'item', count: 1 }, ...patch };
}

async function admitted(contributor: ExtensionSource = peer) {
  const a = new ExtensionAuthority();
  await a.replaceSources([contributor, owner]);
  const binding = a.point(point)[0];
  const holder = {};
  const placement = a.setPlacement(holder, outlet())!;
  return { a, binding, holder, placement };
}

describe('static admission from the actual wire decoder and native pins', () => {
  it('parks an absent owner; exposes exact reproducible contract/read digests without loading pages', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([peer]);
    expect(a.point(point)).toEqual([]);
    await a.replaceSources([peer, owner]);
    const read = ['owner/rows@1', [['rank', 'number'], ['title', 'string']]];
    const canonical = ['detail-tab', 'owner/item@1', 'view', [['count', 'number'], ['kind', 'string'], ['tag', 'string']], ['tag'], null, read];
    const info = a.declaredPoint(point)!;
    expect(info.contract).toBe(digest(JSON.stringify(canonical)));
    expect(info.read).toBe(digest(JSON.stringify(read)));
    expect(Object.isFrozen(info.declaration.fields)).toBe(true);
    expect(a.point(point)[0].read).toBe(info.read);
    a.setOrdinaryReady('owner', false);
    expect(a.declaredPoint(point)).toBe(info);
    expect(a.point(point)).toEqual([]);
    a.setOrdinaryReady('owner', true);
    expect(a.point(point).map(b => b.offer)).toEqual([offer]); // Route-less peer never passed ordinary admission.
  });

  it('makes a compatible installed edge eligible with no policy, and an incompatible protocol not', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peer, source('other', [], [{ ...detail, protocol: 'owner/item@2' }], [edge])]);
    const bindings = a.point(point);
    expect(bindings.map(b => b.offer)).toEqual([offer]);
    expect(bindings[0].fields).toEqual(['kind', 'tag', 'count']); // owner-declared and offer-requested
  });

  it('matches by full private definition, not protocol name, npm locator, label, or map/optional order', async () => {
    const otherPoint: ExtensionPoint = { ...tabs, optional: ['kind', 'tag'] };
    const valid = { ...detail, optional: ['tag', 'kind'], fields: { tag: 'string', count: 'number', kind: 'string' },
      read: { id: definition.read.id, row: { rank: 'number', title: 'string' } } } as const satisfies ExtensionOffer;
    const variants: ExtensionOffer[] = [valid, { ...valid, protocol: 'owner/item@2' }, { ...valid, fields: { kind: 'string', count: 'string', tag: 'string' } },
      { ...valid, optional: ['tag'] }, { ...valid, read: { ...definition.read, id: 'owner/rows@2' } },
      { ...valid, read: { ...definition.read, row: { rank: 'string', title: 'string' } as const } },
      { kind: 'menu', protocol: valid.protocol, id: 'detail', label: valid.label, fields: valid.fields, optional: valid.optional,
        action: { kind: 'info' }, requests: valid.requests }];
    const peers = variants.map((v, i) => source(`peer${i}`, [], [v], [edge]));
    const a = new ExtensionAuthority();
    await a.replaceSources([...peers, source('owner', [otherPoint], [], [])]);
    expect(a.point(point).map(b => b.offer)).toEqual(['peer0/detail']);
  });

  it('uses the SDK publication without accepting an inline shadow or a surplus named export', async () => {
    const p: ExtensionPoint = { id: 'facts', label: 'Facts', protocol: 'visuals/utilization@1', kind: 'section', placement: 'overview-section', contract: locator };
    const o: ExtensionOffer = { id: 'fact', label: 'Fact', protocol: p.protocol, kind: 'section', requests: ['used', 'capacity'] };
    const e = { offer: o.id, target: 'owner/facts' };
    const good = source('good', [], [o], [e]);
    const shadow = source('bad', [], [{ ...o, fields: { used: 'number' }, schema: { label: 'string', value: 'string' } }], [e]);
    const extra = { ...source('extra', [], [o], [e]), features: ['extra', 'fact'] };
    const missing = { ...source('missing', [], [o], [e]), features: [] };
    const a = new ExtensionAuthority();
    await a.replaceSources([source('owner', [p], [], []), good, shadow, extra, missing]);
    const bindings = a.point(e.target);
    expect(bindings.map(b => b.offer)).toEqual(['good/fact']);
    const l = a.setPlacement({}, outlet({ point: e.target, placement: p.placement, context: { capacity: 3, used: 0 } }))!;
    expect(a.beginDemand(l, bindings[0])!.input).toEqual({ capacity: 3, used: 0 });
  });

  it('withdraws only the bad replacement immediately; no duplicate JSON member or changed evidence under an old pin can publish', async () => {
    const a = new ExtensionAuthority();
    const sibling = source('sibling', [], [detail], [edge]);
    await a.replaceSources([owner, peer, sibling]);
    const [old, survivor] = a.point(point);
    const l = a.setPlacement({}, outlet())!;
    const d = a.beginDemand(l, old)!;
    const malformed = { ...peer, pin: pin('new'), manifest: peer.manifest.replace('"id":"peer"', '"id":"wrong","id":"peer"') };
    const switched = a.replaceSources([owner, malformed, sibling]);
    expect(d.signal.aborted).toBe(true);
    expect(a.point(point)).toEqual([survivor]);
    await switched;
    expect(a.point(point)[0]).toBe(survivor);
    expect(a.point(point)).toHaveLength(1); // The decoder rejected the duplicate member: the new pin alone publishes nothing.
    await a.replaceSources([owner, peer, sibling]);
    expect(a.point(point).map(b => b.offer)).toEqual([offer, 'sibling/detail']);
    await a.replaceSources([owner, { ...peer, manifest: `${peer.manifest} ` }, sibling]);
    expect(a.point(point).map(b => b.offer)).toEqual(['sibling/detail']);
    await a.replaceSources([owner, peer, sibling]);
    expect(a.point(point).map(b => b.offer)).toEqual(['sibling/detail']);
  });

  it('cannot install a source after its pending digest was retired, replaced, or disposed', async () => {
    const a = new ExtensionAuthority();
    const beforeStop = a.replaceSources([owner, peer]);
    a.retireSource('owner');
    await beforeStop;
    expect(a.declaredPoint(point)).toBeUndefined();
    const beforeReload = a.replaceSources([owner, peer]);
    const reload = a.replaceSources([{ ...owner, generation: 'two' }, peer]);
    await Promise.all([reload, beforeReload]);
    expect(a.declaredPoint(point)?.sourceGeneration).toBe('two');
    const beforeDispose = a.replaceSources([{ ...owner, generation: 'three' }, peer]);
    a.dispose();
    await beforeDispose;
    expect(a.declaredPoint(point)).toBeUndefined();
  });
});

describe('stable ordered, point-local authority', () => {
  it('keeps bindings, notifications and a live demand stable when an unrelated source arrives or the same inventory is read again', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peer]);
    const list = a.point(point);
    const changed = vi.fn();
    a.subscribePoint(point, changed);
    const l = a.setPlacement({}, outlet())!;
    const d = a.beginDemand(l, list[0])!;
    const unrelated = source('unrelated', [], [], []);
    await a.replaceSources([owner, peer, unrelated]);
    await a.replaceSources([owner, peer, unrelated]);
    expect(a.point(point)).toBe(list);
    expect(changed).not.toHaveBeenCalled();
    expect(a.current(d)).toBe(true);
  });

  it('takes the first 32 statically eligible bindings in ASCII order before predicates, then applies the actual surface cap', async () => {
    const match = [{ field: 'kind', equals: 'match' }];
    const kind = { ...detail, requests: ['kind'] } as const satisfies ExtensionOffer;
    // Two earlier siblings live in their own sources, so each can leave and return without rebuilding the 31 others.
    const first = source('a-first', [], [{ ...kind, id: 'x' }], [{ target: point, offer: 'x', when: match }]);
    const second = source('a-second', [], [{ ...kind, id: 'x' }], [{ target: point, offer: 'x', when: match }]);
    const offers = Array.from({ length: 31 }, (_, i) => ({ ...kind, id: `a${String(i + 2).padStart(2, '0')}` }));
    const edges = offers.map((o, i) => ({ target: point, offer: o.id, ...(i === 30 ? {} : { when: match }) }));
    const rest = source('peer', [], [...offers].reverse(), [...edges].reverse());
    const names = ['a-first/x', 'a-second/x', ...offers.map(o => `peer/${o.id}`)];
    const a = new ExtensionAuthority();
    await a.replaceSources([rest, owner, second, first]);
    expect(a.point(point).map(b => b.offer)).toEqual(names.slice(0, 32));
    const holder = {};
    const l = a.setPlacement(holder, outlet())!;
    expect(a.eligible(l)).toEqual([]); // Do not visit the unconditional 33rd offer on 32 nonmatches.
    await a.replaceSources([rest, owner, second]);
    expect(a.eligible(l).map(b => b.offer)).toEqual([names[32]]);
    a.setPlacement(holder, outlet({ context: { kind: 'match' } }));
    expect(a.eligible(l)).toEqual(a.point(point).slice(0, 4));
    expect(a.beginDemand(l, a.point(point)[4])).toBeUndefined();
    await a.replaceSources([rest, owner]);
    const fourth = a.eligible(l)[3];
    const active = a.beginDemand(l, fourth)!;
    await a.replaceSources([rest, owner, second]);
    expect(a.point(point)).toContain(fourth);
    expect(active.signal.aborted).toBe(true); // Still statically admitted, but no longer visible.
  });

  it('does not let unavailable menu destinations displace an actionable row at listing, selection or settlement', async () => {
    const target = 'owner/actions';
    const proto = { kind: 'menu', protocol: 'owner/menu@1', fields: { kind: 'string' } } as const;
    const actions = { ...proto, id: 'actions', label: 'Actions', placement: 'context-menu', contract: { ...locator, export: 'actions' } } as const;
    const open = { ...proto, label: 'Open', requests: ['kind'], action: { kind: 'openView', point, offer: 'detail' } } as const;
    const offers: ExtensionOffer[] = [
      ...Array.from({ length: 12 }, (_, i) => ({ ...open, id: `open-${i}` })),
      { ...proto, id: 'show', label: 'Info', requests: ['kind'], action: { kind: 'info' } } as const,
    ];
    const a = new ExtensionAuthority();
    await a.replaceSources([source('owner', [tabs, actions], [], []),
      source('peer', [], [detail, ...offers], [edge, ...offers.map(o => ({ target, offer: o.id }))])]);
    let mounted = false; // The host's destination screen: no view destination is available yet.
    const read = vi.fn((record: { kind: string }, key: PropertyKey) => Object.getOwnPropertyDescriptor(record, key));
    const holder = {};
    const here = outlet({ point: target, placement: 'context-menu', context: new Proxy({ kind: 'item' }, { getOwnPropertyDescriptor: read }) });
    const placement = a.setPlacement(holder, here)!;
    const rows = a.point(target);
    const last = rows.at(-1)!;
    const screen = (b: ExtensionBinding) => b.declaration.kind === 'menu' && (b.declaration.action.kind === 'info' || mounted);
    expect(a.eligible(placement)).toEqual(rows.slice(0, 12));
    expect(a.eligible(placement, screen)).toEqual([last]);
    expect(a.beginDemand(placement, rows[0], screen)).toBeUndefined();
    expect(read).not.toHaveBeenCalled();
    const active = a.beginDemand(placement, last, screen)!;
    expect(active.input).toEqual({ kind: 'item' });
    mounted = true; // The destination appears: all twelve earlier rows are actionable.
    expect(a.eligible(placement, screen)).toEqual(rows.slice(0, 12));
    expect(a.current(active)).toBe(false);
    expect(active.signal.aborted).toBe(true);
    read.mockClear();
    const stale = vi.fn(() => {
      a.setPlacement(holder, here); return true;
    });
    expect(a.eligible(placement, stale)).toEqual([]);
    expect(stale).toHaveBeenCalledOnce();
    expect(a.beginDemand(placement, rows[0], stale)).toBeUndefined();
    expect(read).not.toHaveBeenCalled();
    a.dispose();
  });

  it('does not inspect the remaining projection on nonmatch, and reads predicate facts in order', async () => {
    const tested = source('peer', [], [detail], [{ ...edge, when: [{ field: 'kind', equals: 'item' }, { field: 'tag', equals: 'ok' }] }]);
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, tested]);
    const reads: PropertyKey[] = [];
    const target = { kind: 'different', tag: 'ok', count: 3 };
    const context = new Proxy(target, {
      ownKeys() {
        throw Error('enumerated'); 
      }, get() {
        throw Error('accessed a value'); 
      },
      getOwnPropertyDescriptor(obj, key) {
        reads.push(key); return Object.getOwnPropertyDescriptor(obj, key); 
      },
    });
    const l = a.setPlacement({}, outlet({ context }))!;
    const binding = a.point(point)[0];
    expect(a.beginDemand(l, binding)).toBeUndefined();
    expect(reads).toEqual(['kind']);
    reads.length = 0;
    target.kind = 'item';
    expect(a.eligible(l)).toEqual([binding]);
    expect(reads).toEqual(['kind', 'tag']);
    reads.length = 0;
    const d = a.beginDemand(l, binding)!;
    expect(reads).toEqual(['kind', 'tag', 'count']);
    expect(Object.getPrototypeOf(d.input)).toBeNull();
    expect(Object.isFrozen(d.input)).toBe(true);
    expect(d.input).toEqual(target);
    target.tag = 'changed';
    expect(a.current(d)).toBe(false);
    expect(d.signal.aborted).toBe(true);
  });
});

describe('placement and demand lifetimes', () => {
  it('requires this ready visible owner/placement and exact incarnation; a stale disposer cannot close the replacement', async () => {
    const { a, binding, holder, placement } = await admitted();
    const d = a.beginDemand(placement, binding)!;
    const b = a.setPlacement(holder, outlet({ subject: 'B' }))!;
    const again = a.setPlacement(holder, outlet())!;
    expect(new Set([placement.generation, b.generation, again.generation]).size).toBe(3);
    expect(a.current(d)).toBe(false);
    a.endPlacement(placement);
    expect(a.beginDemand(again, binding)).toBeDefined();
    for (const patch of [{ visible: false }, { ready: false }, { owner: 'not-owner' }, { placement: 'sidebar' as const },
      { scopeKey: undefined }, { scopeKey: '' }, { scopeKey: 'x'.repeat(257) }]) {
      expect(a.setPlacement(holder, outlet(patch))).toBeUndefined();
      expect(a.beginDemand(again, binding)).toBeUndefined();
    }

    const west = a.setPlacement(holder, outlet())!;
    const east = a.setPlacement(holder, outlet({ connection: 'east' }))!;
    const other = a.setPlacement(holder, outlet({ connection: 'east', scopeKey: 'replacement' }))!;
    const newVisit = a.setPlacement(holder, outlet({ connection: 'east', scopeKey: 'replacement', visit: {} }))!;
    expect(new Set([west, east, other, newVisit]).size).toBe(4);
    expect(a.beginDemand(newVisit, { ...binding })).toBeUndefined();
    expect(a.beginDemand({ ...newVisit }, binding)).toBeUndefined();
  });

  it('never reads the outlet context of a context-free sidebar and gives its contributor empty input', async () => {
    const p: ExtensionPoint = { id: 'tools', label: 'Tools', kind: 'view', placement: 'sidebar', protocol: 'owner/tools@1', fields: {}, contract: locator };
    const o: ExtensionOffer = { id: 'tool', label: 'Tool', kind: 'view', protocol: p.protocol, fields: {}, requests: [] };
    const target = 'owner/tools';
    const a = new ExtensionAuthority();
    await a.replaceSources([source('owner', [p], [], []), source('peer', [], [o], [{ offer: o.id, target }])]);
    const neverRead = vi.fn(() => {
      throw Error('sidebar context inspected'); 
    });
    const l = a.setPlacement({}, outlet({ point: target, placement: 'sidebar', scopeKey: undefined, subject: 'workspace',
      context: new Proxy({}, { ownKeys: neverRead, get: neverRead, getOwnPropertyDescriptor: neverRead }) }))!;
    const [binding] = a.eligible(l);
    expect(a.beginDemand(l, binding)?.input).toEqual({});
    expect(neverRead).not.toHaveBeenCalled();
  });

  it('screens only menu bindings of the admitted ordinary owner generation, without accessing an outlet', async () => {
    const proto = { kind: 'menu', protocol: 'owner/menu@1', fields: { item: 'string' } } as const;
    const menu = { ...proto, id: 'actions', label: 'Actions', placement: 'context-menu', contract: { ...locator, export: 'actions' } } as const;
    const item = { ...proto, id: 'info', label: 'Info', requests: ['item'], action: { kind: 'info' } } as const;
    const withMenu = source('owner', [tabs, menu], [], []);
    const a = new ExtensionAuthority();
    await a.replaceSources([withMenu, peer]);
    expect(a.hasMenuBindings('owner', 'one')).toBe(false);
    await a.replaceSources([withMenu, source('menu-peer', [], [detail, item], [edge, { target: 'owner/actions', offer: 'info' }])]);
    expect(a.hasMenuBindings('owner', 'one')).toBe(true);
    expect(a.hasMenuBindings('owner', 'other')).toBe(false);
    const notify = vi.fn();
    const stop = a.subscribeMenuBindings('owner', 'one', notify);
    a.setOrdinaryReady('owner', false);
    expect(a.hasMenuBindings('owner', 'one')).toBe(false);
    expect(notify).toHaveBeenCalledOnce();
    stop();
    a.setOrdinaryReady('owner', true);
    expect(notify).toHaveBeenCalledOnce();
  });

  it('preserves equal effective scalars, fences changed ones and suppresses a late success AND failure across a source reload', async () => {
    const { a, binding, holder, placement } = await admitted(kindOnly);
    const one = a.beginDemand(placement, binding)!;
    const two = a.beginDemand(placement, binding)!;
    expect(one.signal.aborted).toBe(true);
    expect(two.generation).not.toBe(one.generation);
    expect(a.setPlacement(holder, outlet({ context: { kind: 'item', count: 999 } }))).toBe(placement);
    expect(a.current(two)).toBe(true);
    a.setPlacement(holder, outlet({ context: { kind: 'changed' } }));
    expect(two.signal.aborted).toBe(true);
    const three = a.beginDemand(placement, binding)!;
    const shown = vi.fn();
    const success = Promise.resolve().then(() => {
      if (a.current(three)) {
        shown('value');
      } 
    });
    const failure = Promise.reject(new Error('stale failure')).catch(() => {
      if (a.current(three)) {
        shown('failure');
      } 
    });
    a.retireSource('peer');
    await a.replaceSources([owner, kindOnly]);
    expect(three.signal.aborted).toBe(true);
    expect(a.point(point)[0]).not.toBe(binding);
    expect(a.beginDemand(placement, binding)).toBeUndefined();
    await Promise.all([success, failure]);
    expect(shown).not.toHaveBeenCalled();
  });

  it('retires both incoming and outgoing work on either source lifetime, even when pins stay identical', async () => {
    const { a, binding, placement } = await admitted();
    const d = a.beginDemand(placement, binding)!;
    const restart = a.replaceSources([owner, { ...peer, generation: 'two' }]);
    expect(d.signal.aborted).toBe(true);
    await restart;
    const afterPeer = a.point(point)[0];
    expect(afterPeer.contributorGeneration).toBe('two');
    const second = a.beginDemand(placement, afterPeer)!;
    const ownerRestart = a.replaceSources([{ ...owner, generation: 'two' }, { ...peer, generation: 'two' }]);
    expect(second.signal.aborted).toBe(true);
    await ownerRestart;
    expect(a.beginDemand(placement, a.point(point)[0])).toBeUndefined();
    const next = a.setPlacement({}, outlet())!;
    const last = a.beginDemand(next, a.point(point)[0])!;
    a.dispose();
    expect(last.signal.aborted).toBe(true);
    expect(a.current(last)).toBe(false);
  });

  it('rechecks after a reentrant descriptor trap, without touching another field under the old authority', async () => {
    const { a, holder, placement, binding } = await admitted();
    const read: PropertyKey[] = [];
    const context = new Proxy({ kind: 'item', count: 9 }, {
      getOwnPropertyDescriptor(target, key) {
        read.push(key);
        a.setOrdinaryReady('owner', false);
        a.setOrdinaryReady('owner', true);
        return Object.getOwnPropertyDescriptor(target, key);
      },
    });
    a.setPlacement(holder, outlet({ context }));
    expect(a.beginDemand(placement, binding)).toBeUndefined();
    expect(read).toEqual(['kind']);
    expect(a.point(point)[0]).not.toBe(binding);
  });
});
