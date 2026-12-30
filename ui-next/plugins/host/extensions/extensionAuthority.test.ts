import { describe, expect, it, vi } from 'vitest';
import type {
  ExtensionEdge,
  ExtensionManifest,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import {
  EXTENSION_INPUT_CHANGED,
  ExtensionAuthority,
  type ExtensionBinding,
  type ExtensionOutlet,
  type ExtensionSource,
} from './extensionAuthority';

const point = 'owner/tabs';
const offer = 'peer/detail';
const locator = { package: '@unit/points', version: '1.2.0', export: 'tabs' };
const definition = {
  protocol: 'owner/item@1',
  kind: 'view',
  fields: { kind: 'string', tag: 'string', count: 'number' },
  optional: ['tag'],
} as const;
const tabs = {
  ...definition,
  id: 'tabs',
  placement: 'detail-tab',
  label: 'Detail',
  contract: locator,
} as const satisfies ExtensionPoint;
const detail = {
  ...definition,
  id: 'detail',
  label: 'Shared label',
  requests: ['kind', 'tag', 'count'],
} as const satisfies ExtensionOffer;
const edge: ExtensionEdge = { offer: 'detail', target: point };

function source(
  id: string,
  points: readonly ExtensionPoint[],
  offers: readonly ExtensionOffer[],
  bindings: readonly ExtensionEdge[],
): ExtensionSource {
  const manifest: ExtensionManifest = { schemaVersion: 2, id, points, offers, bindings };
  return {
    id,
    generation: 'one',
    manifest: JSON.stringify(manifest),
    ordinaryReady: points.length > 0,
  };
}

const owner = source('owner', [tabs], [], []);
const peer = source('peer', [], [detail], [edge]);
// The contributor asks for one scalar only, so a changed `count` is not a change to what it receives.
const kindOnly = source('peer', [], [{ ...detail, requests: ['kind'] }], [edge]);

const visit = {};
function outlet(patch: Partial<ExtensionOutlet> = {}): ExtensionOutlet {
  return {
    point,
    owner: 'owner',
    placement: 'detail-tab',
    ready: true,
    visible: true,
    subject: 'item',
    connection: 'west',
    visit,
    scopeKey: 'first-incarnation',
    context: { kind: 'item', count: 1 },
    ...patch,
  };
}

async function admitted(contributor: ExtensionSource = peer) {
  const a = new ExtensionAuthority();
  await a.replaceSources([contributor, owner]);
  const binding = a.point(point)[0];
  const holder = {};
  const placement = a.setPlacement(holder, outlet())!;
  return { a, binding, holder, placement };
}

describe('static admission from the actual wire decoder', () => {
  it('parks an absent owner; exposes the declared point without loading pages', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([peer]);
    expect(a.point(point)).toEqual([]);
    await a.replaceSources([peer, owner]);
    const info = a.declaredPoint(point)!;
    expect(info.sourceGeneration).toBe('one');
    expect(Object.isFrozen(info.declaration.fields)).toBe(true);
    a.setOrdinaryReady('owner', false);
    expect(a.declaredPoint(point)).toBe(info);
    expect(a.point(point)).toEqual([]);
    a.setOrdinaryReady('owner', true);
    expect(a.point(point).map((b) => b.offer)).toEqual([offer]); // Route-less peer never passed ordinary admission.
  });

  it('makes a compatible installed edge eligible with no policy, and an incompatible protocol not', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([
      owner,
      peer,
      source('other', [], [{ ...detail, protocol: 'owner/item@2' }], [edge]),
    ]);
    const bindings = a.point(point);
    expect(bindings.map((b) => b.offer)).toEqual([offer]);
    expect(bindings[0].fields).toEqual(['kind', 'tag', 'count']); // owner-declared and offer-requested
  });

  it('matches by full private definition, not protocol name, npm locator, label, or map/optional order', async () => {
    const otherPoint: ExtensionPoint = { ...tabs, optional: ['kind', 'tag'] };
    const valid = {
      ...detail,
      optional: ['tag', 'kind'],
      fields: { tag: 'string', count: 'number', kind: 'string' },
    } as const satisfies ExtensionOffer;
    const variants: ExtensionOffer[] = [
      valid,
      { ...valid, protocol: 'owner/item@2' },
      { ...valid, fields: { kind: 'string', count: 'string', tag: 'string' } },
      { ...valid, optional: ['tag'] },
      {
        kind: 'menu',
        protocol: valid.protocol,
        id: 'detail',
        label: valid.label,
        fields: valid.fields,
        optional: valid.optional,
        action: { kind: 'info' },
        requests: valid.requests,
      },
    ];
    const peers = variants.map((v, i) => source(`peer${i}`, [], [v], [edge]));
    const a = new ExtensionAuthority();
    await a.replaceSources([...peers, source('owner', [otherPoint], [], [])]);
    expect(a.point(point).map((b) => b.offer)).toEqual(['peer0/detail']);
  });

  it('withdraws only the bad replacement immediately; no duplicate JSON member or changed bytes under one generation can publish', async () => {
    const a = new ExtensionAuthority();
    const sibling = source('sibling', [], [detail], [edge]);
    await a.replaceSources([owner, peer, sibling]);
    const [old, survivor] = a.point(point);
    const l = a.setPlacement({}, outlet())!;
    const d = a.beginDemand(l, old)!;
    const malformed = {
      ...peer,
      generation: 'two',
      manifest: peer.manifest.replace('"id":"peer"', '"id":"wrong","id":"peer"'),
    };
    const switched = a.replaceSources([owner, malformed, sibling]);
    expect(d.signal.aborted).toBe(true);
    expect(a.point(point)).toEqual([survivor]);
    await switched;
    expect(a.point(point)[0]).toBe(survivor);
    expect(a.point(point)).toHaveLength(1); // The decoder rejected the duplicate member: the new generation alone publishes nothing.
    const restored = { ...peer, generation: 'three' };
    await a.replaceSources([owner, restored, sibling]);
    expect(a.point(point).map((b) => b.offer)).toEqual([offer, 'sibling/detail']);
    await a.replaceSources([owner, { ...restored, manifest: `${restored.manifest} ` }, sibling]);
    expect(a.point(point).map((b) => b.offer)).toEqual(['sibling/detail']);
    await a.replaceSources([owner, restored, sibling]);
    expect(a.point(point).map((b) => b.offer)).toEqual(['sibling/detail']);
  });

  it('cannot install a source after its pending preparation was retired, replaced, or disposed', async () => {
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

  it('applies the surface cap to what is eligible, and withdraws a live selection that a returning earlier sibling pushes beyond it', async () => {
    const match = [{ field: 'kind', equals: 'match' }];
    const kind = { ...detail, requests: ['kind'] } as const satisfies ExtensionOffer;
    // Three siblings live in their own sources, so each can leave and return without rebuilding the others.
    const first = source(
      'a-first',
      [],
      [{ ...kind, id: 'x' }],
      [{ target: point, offer: 'x', when: match }],
    );
    const second = source(
      'a-second',
      [],
      [{ ...kind, id: 'x' }],
      [{ target: point, offer: 'x', when: match }],
    );
    const last = source(
      'zzz',
      [],
      [{ ...kind, id: 'x' }],
      [{ target: point, offer: 'x', when: match }],
    );
    const offers = Array.from({ length: 31 }, (_, i) => ({
      ...kind,
      id: `a${String(i + 2).padStart(2, '0')}`,
    }));
    const edges = offers.map((o, i) => ({
      target: point,
      offer: o.id,
      ...(i === 30 ? {} : { when: match }),
    }));
    const rest = source('peer', [], [...offers].reverse(), [...edges].reverse());
    const names = ['a-first/x', 'a-second/x', ...offers.map((o) => `peer/${o.id}`), 'zzz/x'];
    const a = new ExtensionAuthority();
    await a.replaceSources([rest, owner, last, second, first]);
    expect(a.point(point).map((b) => b.offer)).toEqual(names);
    const holder = {};
    const l = a.setPlacement(holder, outlet())!;
    expect(a.eligible(l).map((b) => b.offer)).toEqual(['peer/a32']); // Only the unconditional offer applies to this object.
    await a.replaceSources([rest, owner, last, second]);
    a.setPlacement(holder, outlet({ context: { kind: 'match' } }));
    // Everything applies. The contributor with 31 offers shows three of them, and the surface is full at four.
    expect(a.eligible(l).map((b) => b.offer)).toEqual([
      'a-second/x',
      'peer/a02',
      'peer/a03',
      'peer/a04',
    ]);
    expect(a.beginDemand(l, a.point(point).at(-1)!)).toBeUndefined();
    await a.replaceSources([rest, owner, last]);
    const fourth = a.eligible(l)[3];
    expect(fourth.offer).toBe('zzz/x');
    const active = a.beginDemand(l, fourth)!;
    await a.replaceSources([rest, owner, last, second]);
    expect(a.point(point)).toContain(fourth);
    expect(active.signal.aborted).toBe(true); // Still statically admitted, but no longer visible.
  });

  it('does not let unavailable menu destinations displace an actionable row at listing, selection or settlement', async () => {
    const target = 'owner/actions';
    const proto = { kind: 'menu', protocol: 'owner/menu@1', fields: { kind: 'string' } } as const;
    const actions = {
      ...proto,
      id: 'actions',
      label: 'Actions',
      placement: 'context-menu',
      contract: { ...locator, export: 'actions' },
    } as const;
    const open = {
      ...proto,
      label: 'Open',
      requests: ['kind'],
      action: { kind: 'openView', point, offer: 'detail' },
    } as const;
    const offers: ExtensionOffer[] = [
      ...Array.from({ length: 12 }, (_, i) => ({ ...open, id: `open-${i}` })),
      {
        ...proto,
        id: 'show',
        label: 'Info',
        requests: ['kind'],
        action: { kind: 'info' },
      } as const,
    ];
    const a = new ExtensionAuthority();
    await a.replaceSources([
      source('owner', [tabs, actions], [], []),
      source(
        'peer',
        [],
        [detail, ...offers],
        [edge, ...offers.map((o) => ({ target, offer: o.id }))],
      ),
    ]);
    let mounted = false; // The host's destination screen: no view destination is available yet.
    const read = vi.fn((record: { kind: string }, key: PropertyKey) =>
      Object.getOwnPropertyDescriptor(record, key),
    );
    const holder = {};
    const here = outlet({
      point: target,
      placement: 'context-menu',
      context: new Proxy({ kind: 'item' }, { getOwnPropertyDescriptor: read }),
    });
    const placement = a.setPlacement(holder, here)!;
    const rows = a.point(target);
    const last = rows.at(-1)!;
    const screen = (b: ExtensionBinding) =>
      b.declaration.kind === 'menu' && (b.declaration.action.kind === 'info' || mounted);
    expect(a.eligible(placement)).toEqual(rows.slice(0, 3)); // The three of a contributor that one placement shows.
    expect(a.eligible(placement, screen)).toEqual([last]);
    expect(a.beginDemand(placement, rows[0], screen)).toBeUndefined();
    expect(read).not.toHaveBeenCalled();
    const active = a.beginDemand(placement, last, screen)!;
    expect(active.input).toEqual({ kind: 'item' });
    mounted = true; // The destination appears: the earlier rows are actionable and take the contributor's three places.
    expect(a.eligible(placement, screen)).toEqual(rows.slice(0, 3));
    expect(a.current(active)).toBe(false);
    expect(active.signal.aborted).toBe(true);
    read.mockClear();
    const stale = vi.fn(() => {
      a.setPlacement(holder, here);
      return true;
    });
    expect(a.eligible(placement, stale)).toEqual([]);
    expect(stale).toHaveBeenCalledOnce();
    expect(a.beginDemand(placement, rows[0], stale)).toBeUndefined();
    expect(read).not.toHaveBeenCalled();
    a.dispose();
  });

  it('does not inspect the remaining projection on nonmatch, and reads predicate facts in order', async () => {
    const tested = source(
      'peer',
      [],
      [detail],
      [
        {
          ...edge,
          when: [
            { field: 'kind', equals: 'item' },
            { field: 'tag', equals: 'ok' },
          ],
        },
      ],
    );
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, tested]);
    const reads: PropertyKey[] = [];
    const target = { kind: 'different', tag: 'ok', count: 3 };
    const context = new Proxy(target, {
      ownKeys() {
        throw Error('enumerated');
      },
      get() {
        throw Error('accessed a value');
      },
      getOwnPropertyDescriptor(obj, key) {
        reads.push(key);
        return Object.getOwnPropertyDescriptor(obj, key);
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
    for (const patch of [
      { visible: false },
      { ready: false },
      { owner: 'not-owner' },
      { placement: 'sidebar' as const },
      { scopeKey: undefined },
      { scopeKey: '' },
      { scopeKey: 'x'.repeat(257) },
    ]) {
      expect(a.setPlacement(holder, outlet(patch))).toBeUndefined();
      expect(a.beginDemand(again, binding)).toBeUndefined();
    }

    const west = a.setPlacement(holder, outlet())!;
    const east = a.setPlacement(holder, outlet({ connection: 'east' }))!;
    const other = a.setPlacement(holder, outlet({ connection: 'east', scopeKey: 'replacement' }))!;
    const newVisit = a.setPlacement(
      holder,
      outlet({ connection: 'east', scopeKey: 'replacement', visit: {} }),
    )!;
    expect(new Set([west, east, other, newVisit]).size).toBe(4);
    expect(a.beginDemand(newVisit, { ...binding })).toBeUndefined();
    expect(a.beginDemand({ ...newVisit }, binding)).toBeUndefined();
  });

  it('never reads the outlet context of a context-free sidebar and gives its contributor empty input', async () => {
    const p: ExtensionPoint = {
      id: 'tools',
      label: 'Tools',
      kind: 'view',
      placement: 'sidebar',
      protocol: 'owner/tools@1',
      fields: {},
      contract: locator,
    };
    const o: ExtensionOffer = {
      id: 'tool',
      label: 'Tool',
      kind: 'view',
      protocol: p.protocol,
      fields: {},
      requests: [],
    };
    const target = 'owner/tools';
    const a = new ExtensionAuthority();
    await a.replaceSources([
      source('owner', [p], [], []),
      source('peer', [], [o], [{ offer: o.id, target }]),
    ]);
    const neverRead = vi.fn(() => {
      throw Error('sidebar context inspected');
    });
    const l = a.setPlacement(
      {},
      outlet({
        point: target,
        placement: 'sidebar',
        scopeKey: undefined,
        subject: 'workspace',
        context: new Proxy(
          {},
          { ownKeys: neverRead, get: neverRead, getOwnPropertyDescriptor: neverRead },
        ),
      }),
    )!;
    const [binding] = a.eligible(l);
    expect(a.beginDemand(l, binding)?.input).toEqual({});
    expect(neverRead).not.toHaveBeenCalled();
  });

  it('screens only menu bindings of the admitted ordinary owner generation, without accessing an outlet', async () => {
    const proto = { kind: 'menu', protocol: 'owner/menu@1', fields: { item: 'string' } } as const;
    const menu = {
      ...proto,
      id: 'actions',
      label: 'Actions',
      placement: 'context-menu',
      contract: { ...locator, export: 'actions' },
    } as const;
    const item = {
      ...proto,
      id: 'info',
      label: 'Info',
      requests: ['item'],
      action: { kind: 'info' },
    } as const;
    const withMenu = source('owner', [tabs, menu], [], []);
    const a = new ExtensionAuthority();
    await a.replaceSources([withMenu, peer]);
    expect(a.hasMenuBindings('owner', 'one')).toBe(false);
    await a.replaceSources([
      withMenu,
      source('menu-peer', [], [detail, item], [edge, { target: 'owner/actions', offer: 'info' }]),
    ]);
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
    expect(a.setPlacement(holder, outlet({ context: { kind: 'item', count: 999 } }))).toBe(
      placement,
    );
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

  it('retires both incoming and outgoing work on either source lifetime, with the same bytes and the same effective fields', async () => {
    const { a, binding, placement } = await admitted();
    const d = a.beginDemand(placement, binding)!;
    const restart = a.replaceSources([owner, { ...peer, generation: 'two' }]);
    expect(d.signal.aborted).toBe(true);
    await restart;
    const afterPeer = a.point(point)[0];
    expect(afterPeer.contributorGeneration).toBe('two');
    const second = a.beginDemand(placement, afterPeer)!;
    const ownerRestart = a.replaceSources([
      { ...owner, generation: 'two' },
      { ...peer, generation: 'two' },
    ]);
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
    const context = new Proxy(
      { kind: 'item', count: 9 },
      {
        getOwnPropertyDescriptor(target, key) {
          read.push(key);
          a.setOrdinaryReady('owner', false);
          a.setOrdinaryReady('owner', true);
          return Object.getOwnPropertyDescriptor(target, key);
        },
      },
    );
    a.setPlacement(holder, outlet({ context }));
    expect(a.beginDemand(placement, binding)).toBeUndefined();
    expect(read).toEqual(['kind']);
    expect(a.point(point)[0]).not.toBe(binding);
  });
});

describe('what one contributor can place at one point', () => {
  const kind = { ...detail, requests: ['kind'] } as const satisfies ExtensionOffer;
  /** A contributor binding each offer of `offers` to the point; an offer applies while the kind of the object is the value, and always when the value is absent. */
  function crowd(
    id: string,
    offers: Readonly<Record<string, string | undefined>>,
    generation = 'one',
  ): ExtensionSource {
    const ids = Object.keys(offers);
    return {
      ...source(
        id,
        [],
        ids.map((offerId) => ({ ...kind, id: offerId })),
        ids.map((offerId) => {
          const applies = offers[offerId];
          return {
            target: point,
            offer: offerId,
            ...(applies === undefined ? {} : { when: [{ field: 'kind', equals: applies }] }),
          };
        }),
      ),
      generation,
    };
  }

  const numbered = (count: number, applies?: string) =>
    Object.fromEntries(
      Array.from({ length: count }, (_, i) => [`x${String(i).padStart(2, '0')}`, applies]),
    );

  it('does not let one contributor’s offers that never apply hide another’s', async () => {
    // `aaa` sorts first and binds 32 offers whose condition never holds. Under one window of 32 for the whole point they filled it and `zzz` had no tab.
    const a = new ExtensionAuthority();
    await a.replaceSources([
      owner,
      crowd('aaa', numbered(32, 'never')),
      crowd('zzz', { x00: undefined }),
    ]);
    const l = a.setPlacement({}, outlet())!;
    expect(a.point(point)).toHaveLength(33);
    expect(a.eligible(l).map((b) => b.offer)).toEqual(['zzz/x00']);
    a.dispose();
  });

  it('considers the first 32 bindings of a contributor, in ASCII order of the qualified offer ID', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, crowd('zzz', { x00: undefined }), crowd('aaa', numbered(40))]);
    expect(a.point(point).map((b) => b.offer)).toEqual([
      ...Object.keys(numbered(32)).map((id) => `aaa/${id}`),
      'zzz/x00',
    ]);
    a.dispose();
  });

  it('shows at most three offers of a contributor, counted after the conditions, and leaves a place for the next contributor', async () => {
    // `aaa` has seven offers: `n1` and `n2` do not apply to this object and take no place; `m1` to `m5` apply, and the fourth and fifth are over the limit.
    const a = new ExtensionAuthority();
    await a.replaceSources([
      owner,
      crowd('zzz', { x00: undefined }),
      crowd('aaa', {
        n1: 'never',
        n2: 'never',
        m1: 'match',
        m2: 'match',
        m3: 'match',
        m4: 'match',
        m5: 'match',
      }),
    ]);
    const holder = {};
    const l = a.setPlacement(holder, outlet({ context: { kind: 'match' } }))!;
    expect(a.eligible(l).map((b) => b.offer)).toEqual(['aaa/m1', 'aaa/m2', 'aaa/m3', 'zzz/x00']);
    a.setPlacement(holder, outlet({ context: { kind: 'never' } }));
    expect(a.eligible(l).map((b) => b.offer)).toEqual(['aaa/n1', 'aaa/n2', 'zzz/x00']);
    a.dispose();
  });

  it('withdraws a live selection that an earlier offer of the same contributor now pushes over the limit', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([
      owner,
      crowd('peer', { x00: 'early', x01: undefined, x02: undefined, x03: undefined }),
    ]);
    const holder = {};
    const l = a.setPlacement(holder, outlet())!;
    const third = a.eligible(l)[2];
    expect(third.offer).toBe('peer/x03');
    const active = a.beginDemand(l, third)!;
    a.setPlacement(holder, outlet({ context: { kind: 'early' } })); // `x00` applies now, and takes the first of the three places.
    expect(a.eligible(l).map((b) => b.offer)).toEqual(['peer/x00', 'peer/x01', 'peer/x02']);
    expect(a.current(active)).toBe(false);
    expect(active.signal.aborted).toBe(true);
    expect(a.beginDemand(l, third)).toBeUndefined();
    a.dispose();
  });

  it('shows the rows of at most sixteen contributors at a sidebar, and at most eight of each', async () => {
    const tools: ExtensionPoint = {
      id: 'tools',
      label: 'Tools',
      kind: 'view',
      placement: 'sidebar',
      protocol: 'owner/tools@1',
      fields: {},
      contract: locator,
    };
    const roles = Array.from({ length: 9 }, (_, i) => `r${String(i)}`);
    const contributor = (id: string) =>
      source(
        id,
        [],
        roles.map((role): ExtensionOffer => ({
          id: role,
          label: role,
          kind: 'view',
          protocol: tools.protocol,
          fields: {},
          requests: [],
        })),
        roles.map((role) => ({ offer: role, target: 'owner/tools' })),
      );
    const a = new ExtensionAuthority();
    // Each contributor's rows are a tree of their own, so one that has many takes no other's place.
    const ids = Array.from({ length: 17 }, (_, i) => `p${String(i).padStart(2, '0')}`);
    await a.replaceSources([source('owner', [tools], [], []), ...ids.map(contributor)]);
    const l = a.setPlacement(
      {},
      outlet({
        point: 'owner/tools',
        placement: 'sidebar',
        scopeKey: undefined,
        subject: 'workspace',
      }),
    )!;
    expect(a.eligible(l).map((b) => b.offer)).toEqual(
      ids.slice(0, 16).flatMap((id) => roles.slice(0, 8).map((role) => `${id}/${role}`)),
    );
    a.dispose();
  });
});

describe('a condition on a list fact', () => {
  // The owner publishes a list of strings at a point of each kind, and the contributor's offer is listed only where the list includes 'on'.
  const kinds: Readonly<Record<string, Record<string, unknown>>> = {
    'detail-tab': { kind: 'view' },
    'overview-section': { kind: 'section', schema: { label: 'string', value: 'string' } },
    'context-menu': { kind: 'menu' },
    sidebar: { kind: 'view' },
  };

  function gated(placement: string, shape: Record<string, unknown>): ExtensionSource[] {
    const shared = {
      id: 'p',
      label: 'P',
      protocol: `owner/${placement}@1`,
      fields: { tags: 'list' },
      ...shape,
    };
    const published = {
      ...shared,
      placement,
      contract: { ...locator, export: 'p' },
    } as unknown as ExtensionPoint;
    const wanted = {
      ...shared,
      id: 'o',
      requests: ['tags'],
      ...(shape.kind === 'menu' ? { action: { kind: 'info' } } : {}),
    } as unknown as ExtensionOffer;
    const edge: ExtensionEdge = {
      offer: 'o',
      target: 'owner/p',
      when: [{ field: 'tags', includes: 'on' }],
    };
    return [source('owner', [published], [], []), source('peer', [], [wanted], [edge])];
  }

  const at = (placement: string, context: unknown) =>
    outlet({
      point: 'owner/p',
      placement: placement as ExtensionOutlet['placement'],
      scopeKey: placement === 'sidebar' ? undefined : 'first',
      context,
    });

  it('lists a binding of each kind only while the owner’s list includes its value', async () => {
    for (const [placement, shape] of Object.entries(kinds)) {
      const a = new ExtensionAuthority();
      await a.replaceSources(gated(placement, shape));
      const holder = {};
      const token = a.setPlacement(holder, at(placement, { tags: ['off', 'on'] }))!;
      expect(
        a.eligible(token).map((b) => b.offer),
        placement,
      ).toEqual(['peer/o']);
      a.setPlacement(holder, at(placement, { tags: ['off'] }));
      expect(a.eligible(token), placement).toEqual([]);
    }
  });

  it('keeps a live view for an equal copy of its list, and ends it for a changed one or a list without its value', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources(gated('detail-tab', kinds['detail-tab']));
    const holder = {};
    const token = a.setPlacement(holder, at('detail-tab', { tags: ['on'] }))!;
    const live = a.beginDemand(token, a.eligible(token)[0])!;
    expect(a.setPlacement(holder, at('detail-tab', { tags: ['on'] }))).toBe(token);
    expect(a.current(live)).toBe(true);
    a.setPlacement(holder, at('detail-tab', { tags: ['on', 'more'] }));
    expect(a.current(live)).toBe(false);
    expect(live.signal.reason).toBe(EXTENSION_INPUT_CHANGED);
    const next = a.beginDemand(token, a.eligible(token)[0])!;
    a.setPlacement(holder, at('detail-tab', { tags: ['off'] }));
    expect(next.signal.aborted).toBe(true);
    expect(next.signal.reason).not.toBe(EXTENSION_INPUT_CHANGED);
  });
});

describe('an offer with a test of the resource or of the connection', () => {
  const asked = [
    { type: [{ provider: 'acme', type: 'widgets:/cogs' }] },
    { label: 'tier', equals: 'web' },
    {
      serves: [
        { provider: 'acme', type: 'widgets:acme.io/*' },
        { provider: 'acme', type: '*' },
      ],
    },
  ];

  it('is not drawn at a point of the host where nothing is answered, and is listed with what it asks said as words', async () => {
    const item = {
      id: 'pulse',
      label: 'Pulse',
      kind: 'item',
      protocol: 'host/status-item@1',
      requests: [],
    } as const satisfies ExtensionOffer;
    const a = new ExtensionAuthority();
    await a.replaceSources([
      source('peer', [], [item], [{ offer: 'pulse', target: 'host/status-bar', when: asked }]),
    ]);
    const token = a.setPlacement(
      {},
      {
        point: 'host/status-bar',
        owner: 'host',
        placement: 'status-bar',
        ready: true,
        visible: true,
        connection: 'west',
        visit: {},
        subject: 'item',
        context: {},
      },
    )!;
    expect(a.eligible(token)).toEqual([]);
    const entry = a.catalogue().points.find((one) => one.point === 'host/status-bar')!.entries[0];
    expect(entry.state).toBe('active');
    expect(entry.when).toBe(
      'type is acme widgets:/cogs and label tier equals web and serves acme widgets:acme.io/* or acme *',
    );
  });
});

describe('a test of a label, as words', () => {
  it.each([
    [{ label: 'tier' }, 'has label tier'],
    [{ label: 'tier', equals: '' }, 'label tier equals ""'],
    [{ label: 'tier', equals: 'web' }, 'label tier equals web'],
  ])('says %o as "%s"', async (test, words) => {
    const item = {
      id: 'pulse',
      label: 'Pulse',
      kind: 'item',
      protocol: 'host/status-item@1',
      requests: [],
    } as const satisfies ExtensionOffer;
    const a = new ExtensionAuthority();
    await a.replaceSources([
      source('peer', [], [item], [{ offer: 'pulse', target: 'host/status-bar', when: [test] }]),
    ]);
    expect(
      a.catalogue().points.find((one) => one.point === 'host/status-bar')!.entries[0].when,
    ).toBe(words);
  });
});
