import {
  PLACEMENTS,
  type ExtensionEdge,
  type ExtensionManifest,
  type ExtensionOffer,
  type ExtensionPoint,
  type Placement,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { describe, expect, it, vi } from 'vitest';
import {
  ExtensionAuthority,
  type Arrangement,
  type ExtensionOutlet,
  type ExtensionPlacement,
  type ExtensionSource,
} from './extensionAuthority';

// What a person arranged at one place: the offers they ordered come first, the offers they hid are not selected and are never a demand, and every cap is counted over the result. The authority takes an arrangement as it takes the switches (`setArrangement`), from
// whoever keeps it (the layout store, for the detail tabs); these tests keep it in a plain object. Nothing here reads a layout store, and nothing here is told by one.

const point = 'owner/tabs';
const place = 'details/owner/scope/tabs';
const locator = { package: '@unit/points', version: '1.2.0', export: 'tabs' };
const definition = { protocol: 'owner/item@1', kind: 'view', fields: { kind: 'string' } } as const;
const tabs = {
  ...definition,
  id: 'tabs',
  placement: 'detail-tab',
  label: 'Detail tabs',
  contract: locator,
} as const satisfies ExtensionPoint;
const offer = (id: string): ExtensionOffer => ({
  ...definition,
  id,
  label: id,
  requests: ['kind'],
});
const owner: ExtensionSource = {
  id: 'owner',
  generation: 'one',
  ordinaryReady: true,
  name: 'Owner',
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: 'owner',
    points: [tabs],
    offers: [],
    bindings: [],
  } satisfies ExtensionManifest),
};

/** A contributor that offers each of `ids` at the point; an offer applies while the kind of the object is `applies`, and always when that is absent. */
function contributor(id: string, ids: readonly string[], applies?: string): ExtensionSource {
  return conditional(id, Object.fromEntries(ids.map((name) => [name, applies])));
}

/** A contributor whose offers each apply while the kind of the object is the value of the offer, and always when it is absent. */
function conditional(
  id: string,
  offers: Readonly<Record<string, string | undefined>>,
): ExtensionSource {
  const ids = Object.keys(offers);
  const bindings = ids.map((name): ExtensionEdge => {
    const applies = offers[name];
    return {
      offer: name,
      target: point,
      ...(applies === undefined ? {} : { when: [{ field: 'kind', equals: applies }] }),
    };
  });
  return {
    id,
    generation: 'one',
    ordinaryReady: false,
    name: id,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id,
      points: [],
      offers: ids.map(offer),
      bindings,
    } satisfies ExtensionManifest),
  };
}

const visit = {};
const outlet = (patch: Partial<ExtensionOutlet> = {}): ExtensionOutlet => ({
  point,
  owner: 'owner',
  placement: 'detail-tab',
  ready: true,
  visible: true,
  subject: 'item',
  connection: 'west',
  visit,
  scopeKey: 'first',
  place,
  context: { kind: 'item' },
  ...patch,
});
const arrange = (order: readonly string[], hidden: readonly string[] = []): Arrangement => ({
  order,
  hidden: new Set(hidden),
});
const shown = (a: ExtensionAuthority, token: ExtensionPlacement): string[] =>
  a.eligible(token).map((binding) => binding.offer);
/** After every microtask that a change has queued. */
async function settled(): Promise<void> {
  const { promise, resolve } = Promise.withResolvers<void>();
  queueMicrotask(resolve);
  await promise;
}

/** Four offers of one contributor, three of another and one of a third: a detail tab shows 4 in all and 3 of one contributor. */
const crowd = [
  contributor('aaa', ['x0', 'x1', 'x2', 'x3']),
  contributor('bbb', ['y0', 'y1', 'y2']),
  contributor('ccc', ['z0']),
];
const ALL = ['aaa/x0', 'aaa/x1', 'aaa/x2', 'aaa/x3', 'bbb/y0', 'bbb/y1', 'bbb/y2', 'ccc/z0'];

/** What the catalogue says a placement takes, counted by hand: of the offers that apply (`applying`, in ASCII order), the ordered ones first, then the rest, less the hidden; of those the first of each contributor up to its cap, up to the surface cap in all. */
function oracle(
  applying: readonly string[],
  order: readonly string[],
  hidden: readonly string[],
): string[] {
  const { surface, contributor: perContributor } = PLACEMENTS['detail-tab'].caps;
  const listed = order.filter((id) => applying.includes(id));
  const sequence = [...new Set([...listed, ...applying])].filter((id) => !hidden.includes(id));
  const taken = new Map<string, number>();
  const result: string[] = [];
  for (const id of sequence) {
    const source = id.slice(0, id.indexOf('/'));
    if (result.length < surface && (taken.get(source) ?? 0) < perContributor) {
      taken.set(source, (taken.get(source) ?? 0) + 1);
      result.push(id);
    }
  }

  return result;
}

async function placed(...sources: readonly ExtensionSource[]) {
  const a = new ExtensionAuthority();
  await a.replaceSources([owner, ...sources]);
  const token = a.setPlacement({}, outlet())!;
  return { a, token };
}

/** Every arrangement of `names` that a rotation, a reversal, a few offers put first and a few offers hidden make: what the placement lists is what the caps say, and a demand begins for exactly those. */
function expectAgreement(
  a: ExtensionAuthority,
  token: ExtensionPlacement,
  names: readonly string[],
  applying: readonly string[],
): void {
  const rotations = names.map((_, i) => [...names.slice(i), ...names.slice(0, i)]);
  const orders = [
    [],
    ...rotations,
    [...names].reverse(),
    [names[names.length - 1]],
    names.slice(-3).reverse(),
  ];
  const hiddens = [[], [names[0]], [names[names.length - 1], names[2]], names.slice(1, 4), names];
  for (const order of orders) {
    for (const hidden of hiddens) {
      const label = `order ${order.join(' ')}, hidden ${hidden.join(' ')}`;
      a.setArrangement(place, arrange(order, hidden));
      const wanted = oracle(applying, order, hidden);
      expect(shown(a, token), label).toEqual(wanted);
      for (const binding of a.point(point)) {
        const demand = a.beginDemand(token, binding);
        expect(demand !== undefined, `${binding.offer}: ${label}`).toBe(
          wanted.includes(binding.offer),
        );
        if (demand) {
          a.endDemand(demand);
        }
      }
    }
  }
}

describe('the order a person gave', () => {
  it("puts the offers they ordered first, in the order given, and leaves the rest in the host's order", async () => {
    const { a, token } = await placed(
      contributor('aaa', ['x']),
      contributor('bbb', ['x']),
      contributor('ccc', ['x']),
    );
    expect(shown(a, token)).toEqual(['aaa/x', 'bbb/x', 'ccc/x']);
    a.setArrangement(place, arrange(['ccc/x', 'aaa/x']));
    expect(shown(a, token)).toEqual(['ccc/x', 'aaa/x', 'bbb/x']);
    a.setArrangement(place, arrange(['bbb/x', 'bbb/x', 'ccc/x']));
    expect(shown(a, token)).toEqual(['bbb/x', 'ccc/x', 'aaa/x']); // An ID twice is ordered where it was first said.
    a.setArrangement(place, undefined);
    expect(shown(a, token)).toEqual(['aaa/x', 'bbb/x', 'ccc/x']);
    a.dispose();
  });

  it('ignores an ID that nothing offers, and arranges the offer as soon as it arrives', async () => {
    const aaa = contributor('aaa', ['x']);
    const bbb = contributor('bbb', ['x']);
    const { a, token } = await placed(aaa, bbb);
    a.setArrangement(place, arrange(['ghost/x', 'bbb/x'], ['phantom/y']));
    expect(shown(a, token)).toEqual(['bbb/x', 'aaa/x']);
    await a.replaceSources([owner, aaa, bbb, contributor('ghost', ['x'])]);
    expect(shown(a, token)).toEqual(['ghost/x', 'bbb/x', 'aaa/x']);
    a.dispose();
  });

  it('is kept for a place whose placement has not been made yet, and for an offer that was turned off and is turned on again', async () => {
    const a = new ExtensionAuthority();
    a.setArrangement(place, arrange(['bbb/x'], ['ccc/x']));
    await a.replaceSources([
      owner,
      contributor('aaa', ['x']),
      contributor('bbb', ['x']),
      contributor('ccc', ['x']),
    ]);
    const token = a.setPlacement({}, outlet())!;
    expect(shown(a, token)).toEqual(['bbb/x', 'aaa/x']);
    a.setSwitches({ enabled: true, disabled: new Set(['bbb/x']) });
    expect(shown(a, token)).toEqual(['aaa/x']);
    a.setSwitches({ enabled: true, disabled: new Set() });
    expect(shown(a, token)).toEqual(['bbb/x', 'aaa/x']);
    a.dispose();
  });

  it('is nothing for a placement with no place, and for the arrangement of another place', async () => {
    const { a, token } = await placed(contributor('aaa', ['x']), contributor('bbb', ['x']));
    const free = a.setPlacement({}, outlet({ place: undefined }))!;
    const other = a.setPlacement({}, outlet({ place: 'details/other/scope/tabs' }))!;
    a.setArrangement(place, arrange(['bbb/x'], ['aaa/x']));
    expect(shown(a, token)).toEqual(['bbb/x']);
    expect(shown(a, free)).toEqual(['aaa/x', 'bbb/x']);
    expect(shown(a, other)).toEqual(['aaa/x', 'bbb/x']);
    a.dispose();
  });
});

describe('what a person hid', () => {
  it("frees its slot, in the surface and in its contributor's, so that the next offer takes it", async () => {
    const { a, token } = await placed(...crowd);
    expect(shown(a, token)).toEqual(['aaa/x0', 'aaa/x1', 'aaa/x2', 'bbb/y0']);
    a.setArrangement(place, arrange([], ['aaa/x0']));
    expect(shown(a, token)).toEqual(['aaa/x1', 'aaa/x2', 'aaa/x3', 'bbb/y0']); // x3 was the contributor's fourth, and is its third now.
    a.setArrangement(place, arrange([], ['aaa/x0', 'aaa/x1', 'aaa/x2']));
    expect(shown(a, token)).toEqual(['aaa/x3', 'bbb/y0', 'bbb/y1', 'bbb/y2']);
    a.dispose();
  });

  it('is never selected and never a demand: nothing is read for it and no demand of another is ended for it', async () => {
    const reads: PropertyKey[] = [];
    const context = new Proxy(
      { kind: 'item' },
      {
        getOwnPropertyDescriptor(target, key) {
          reads.push(key);
          return Object.getOwnPropertyDescriptor(target, key);
        },
      },
    );
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, ...crowd]);
    const token = a.setPlacement({}, outlet({ context }))!;
    const [first, second] = a.point(point);
    const live = a.beginDemand(token, first)!;
    expect(reads).toEqual(['kind']);
    reads.length = 0;
    a.setArrangement(place, arrange([], [second.offer]));
    expect(a.beginDemand(token, second)).toBeUndefined();
    expect(reads).toEqual([]);
    expect(a.current(live)).toBe(true); // A refusal is no foreground choice: the demand that stands is not displaced by it.
    expect(a.beginDemand(token, a.point(point)[2])).toBeDefined();
    a.dispose();
  });

  it("ends the demand of the offer, as a withdrawn offer's ends, and not the demand of another", async () => {
    const { a, token } = await placed(...crowd);
    const [first, second] = a.point(point);
    const demand = a.beginDemand(token, first)!;
    a.setArrangement(place, arrange([], [second.offer]));
    expect(demand.signal.aborted).toBe(false);
    expect(a.current(demand)).toBe(true);
    a.setArrangement(place, arrange([], [first.offer]));
    expect(demand.signal.aborted).toBe(true);
    expect(a.current(demand)).toBe(false);
    expect(a.beginDemand(token, first)).toBeUndefined();
    a.dispose();
  });

  it('is the same binding when it is shown again, with the code loaded for it still its own, and the catalogue is not told', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, ...crowd]);
    const watched = vi.fn();
    a.subscribeCatalogue(watched);
    const token = a.setPlacement({}, outlet())!;
    const list = a.point(point);
    const [first] = list;
    const catalogue = a.catalogue();
    await settled();
    watched.mockClear();
    a.setArrangement(place, arrange(['bbb/y2'], [first.offer]));
    expect(shown(a, token)).not.toContain(first.offer);
    expect(
      a
        .catalogue()
        .points.find((point) => point.owner !== 'host')!
        .entries.find((entry) => entry.offer === first.offer),
    ).toMatchObject({ state: 'active', sentence: '' });
    a.setArrangement(place, undefined);
    expect(a.eligible(token)[0]).toBe(first);
    expect(a.beginDemand(token, first)).toBeDefined();
    expect(a.point(point)).toBe(list);
    expect(a.point(point)[0].viewExports).toBe(first.viewExports); // The key of the code loaded for it: a binding that was rebuilt would load it again.
    expect(a.catalogue()).toBe(catalogue);
    await settled();
    expect(watched).not.toHaveBeenCalled();
    a.dispose();
  });
});

describe('what a placement lists and what it lets begin', () => {
  it('admits an offer the person moved above a cap and refuses one they moved below it, in both', async () => {
    const { a, token } = await placed(...crowd);
    a.setArrangement(place, arrange(['bbb/y2', 'aaa/x3']));
    // aaa/x3 was beyond its contributor's cap and is the second now; aaa/x2 and bbb/y0 were within the caps and are beyond the surface's.
    expect(shown(a, token)).toEqual(['bbb/y2', 'aaa/x3', 'aaa/x0', 'aaa/x1']);
    const begun = a.point(point).map((binding) => {
      const demand = a.beginDemand(token, binding);
      if (demand) {
        a.endDemand(demand);
      }

      return [binding.offer, demand !== undefined] as const;
    });
    expect(
      begun
        .filter(([, did]) => did)
        .map(([name]) => name)
        .sort(),
    ).toEqual([...shown(a, token)].sort());
    a.dispose();
  });

  it('agree on every offer, and on the caps counted over the arranged order, for every arrangement of a set', async () => {
    const { a, token } = await placed(...crowd);
    expectAgreement(a, token, ALL, ALL);
    a.dispose();
  });

  it('agree too where the conditions leave some offers out, which take no place of a cap in any order', async () => {
    // What does not apply to the object (`never`) is before, between and after what does, in the host's order.
    const names = [
      'aaa/x0',
      'aaa/x1',
      'aaa/x2',
      'aaa/x3',
      'aaa/x4',
      'bbb/y0',
      'bbb/y1',
      'bbb/y2',
      'ccc/z0',
      'ccc/z1',
    ];
    const never = ['aaa/x0', 'bbb/y1', 'ccc/z0'];
    const { a, token } = await placed(
      conditional('aaa', { x0: 'never', x1: 'item', x2: 'item', x3: 'item', x4: 'item' }),
      conditional('bbb', { y0: 'item', y1: 'never', y2: 'item' }),
      conditional('ccc', { z0: 'never', z1: 'item' }),
    );
    expectAgreement(
      a,
      token,
      names,
      names.filter((id) => !never.includes(id)),
    );
    a.dispose();
  });

  it('ends the demand of an offer that the order pushes beyond a cap, and not the demand of one that stays within', async () => {
    const { a, token } = await placed(...crowd);
    const third = a.eligible(token)[2];
    expect(third.offer).toBe('aaa/x2');
    const demand = a.beginDemand(token, third)!;
    a.setArrangement(place, arrange(['bbb/y0']));
    expect(shown(a, token)).toEqual(['bbb/y0', 'aaa/x0', 'aaa/x1', 'aaa/x2']);
    expect(a.current(demand)).toBe(true); // Still the fourth of four.
    a.setArrangement(place, arrange(['bbb/y0', 'bbb/y1']));
    expect(shown(a, token)).toEqual(['bbb/y0', 'bbb/y1', 'aaa/x0', 'aaa/x1']);
    expect(demand.signal.aborted).toBe(true);
    expect(a.current(demand)).toBe(false);
    a.dispose();
  });

  it("ends the demand of an offer that an earlier sibling, in the person's order, pushes beyond the surface when it arrives", async () => {
    // Four offers never apply to this object and four apply, so that the fourth of them is the last the surface takes, though eight come before it. `zzz/x` is the last in the host's order and the first in the person's.
    const never = ['c1', 'c2', 'c3', 'c4'].map((id) => contributor(id, ['x'], 'never'));
    const apply = ['d1', 'd2', 'd3', 'd4'].map((id) => contributor(id, ['x']));
    const zzz = contributor('zzz', ['x']);
    const { a, token } = await placed(...never, ...apply);
    a.setArrangement(place, arrange(['zzz/x']));
    const last = a.eligible(token)[3];
    expect(last.offer).toBe('d4/x');
    const demand = a.beginDemand(token, last)!;
    await a.replaceSources([owner, ...never, ...apply, zzz]);
    expect(shown(a, token)).toEqual(['zzz/x', 'd1/x', 'd2/x', 'd3/x']);
    expect(demand.signal.aborted).toBe(true);
    a.dispose();
  });

  it("is told the same by the catalogue whatever a person arranged: the catalogue is made for no one place, in the host's order", async () => {
    const { a, token } = await placed(contributor('peer', ['x0', 'x1', 'x2', 'x3']));
    const catalogue = a.catalogue();
    const entries = () =>
      a
        .catalogue()
        .points.find((point) => point.owner !== 'host')!
        .entries.map((entry) => [entry.offer, entry.state, entry.sentence]);
    const before = entries();
    expect(before.map(([name, state]) => [name, state])).toEqual([
      ['peer/x0', 'active'],
      ['peer/x1', 'active'],
      ['peer/x2', 'active'],
      ['peer/x3', 'over'],
    ]);
    a.setArrangement(place, arrange(['peer/x3'], ['peer/x0']));
    expect(shown(a, token)).toEqual(['peer/x3', 'peer/x1', 'peer/x2']);
    expect(a.catalogue()).toBe(catalogue);
    expect(entries()).toEqual(before);
    a.dispose();
  });
});

describe('what the catalogue lets a person arrange', () => {
  // The placements of the plugins; the points the host declares have no owner to declare them, and are held to the same rules in extensionAuthority.host.test.ts.
  type Entry = Exclude<(typeof PLACEMENTS)[Placement], { readonly hostPoint: unknown }>;
  const entries = Object.values(PLACEMENTS).filter(
    (entry): entry is Entry => !('hostPoint' in entry),
  );

  /** The owner's point at a placement and a contributor's offer to it, in the smallest shape of the kind the placement takes. A kind that has no shape here fails tsc. */
  function shapeOf(entry: Entry): {
    readonly point: Record<string, unknown>;
    readonly offer: Record<string, unknown>;
  } {
    const base = { protocol: `owner/${entry.placement}@1`, fields: { tag: 'string' } };
    const read = { id: `owner/${entry.placement}-rows@1`, row: { name: 'string' } };
    switch (entry.kind) {
      case 'section': {
        const section = { ...base, kind: 'section', schema: { label: 'string', value: 'string' } };

        return { point: section, offer: { ...section, id: 'o', label: 'O', requests: ['tag'] } };
      }

      case 'menu': {
        const menu = { ...base, kind: 'menu' };

        return {
          point: menu,
          offer: { ...menu, id: 'o', label: 'O', requests: ['tag'], action: { kind: 'info' } },
        };
      }

      case 'view': {
        const view = { ...base, kind: 'view' };

        return {
          point: view,
          offer: {
            ...view,
            id: 'o',
            label: 'O',
            requests: ['tag'],
            ...(entry.linked ? { linked: { kinds: ['widgets'] } } : {}),
          },
        };
      }
    }

    return entry satisfies never;
  }

  async function authorityAt(entry: Entry) {
    const { point: declared, offer: offered } = shapeOf(entry);
    const ownerAt: ExtensionSource = {
      id: 'owner',
      generation: 'one',
      ordinaryReady: true,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id: 'owner',
        offers: [],
        bindings: [],
        points: [
          {
            ...declared,
            id: 'where',
            label: 'Where',
            placement: entry.placement,
            contract: locator,
          },
        ],
      }),
    };
    // `Zed` is before `peer` in ASCII order and after it in a locale's: what the host takes them in is the one, and never the other.
    const peers = ['Zed', 'peer'].map((id): ExtensionSource => ({
      id,
      generation: 'one',
      ordinaryReady: false,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id,
        points: [],
        offers: [offered],
        bindings: [{ offer: 'o', target: 'owner/where' }],
      }),
    }));
    const a = new ExtensionAuthority();
    await a.replaceSources([...peers, ownerAt]);
    const here = (patch: Partial<ExtensionOutlet> = {}): ExtensionOutlet => ({
      point: 'owner/where',
      owner: 'owner',
      placement: entry.placement,
      ready: true,
      visible: true,
      subject: 'item',
      connection: 'west',
      visit: {},
      ...(entry.scoped ? { scopeKey: 'first' } : {}),
      place,
      context: { tag: 'on' },
      ...patch,
    });
    return { a, here };
  }

  const HOST = ['Zed/o', 'peer/o'];

  it.each(entries)(
    "shows the offers at $placement in exactly the host's order until a person arranges them, and in theirs only where the catalogue says orderable and hideable",
    async (entry) => {
      const { a, here } = await authorityAt(entry);
      const token = a.setPlacement({}, here())!;
      const free = a.setPlacement({}, here({ place: undefined }))!;
      const catalogue = () =>
        a
          .catalogue()
          .points.find((point) => point.owner !== 'host')!
          .entries.map((row) => row.offer);
      // The offers that a demand can begin for, which the host lists in its own order: what is asked is whether they are the offers that are shown.
      const begun = () =>
        a
          .point('owner/where')
          .filter((binding) => {
            const demand = a.beginDemand(token, binding);
            if (demand) {
              a.endDemand(demand);
            }

            return demand !== undefined;
          })
          .map((binding) => binding.offer)
          .sort();
      const arranged = [
        ['ordered', arrange(['peer/o']), entry.orderable ? ['peer/o', 'Zed/o'] : HOST],
        ['hidden', arrange([], ['Zed/o']), entry.hideable ? ['peer/o'] : HOST],
        [
          'ordered and hidden',
          arrange(['peer/o'], ['peer/o']),
          (entry.orderable ? ['Zed/o'] : HOST).filter(
            (offered) => !entry.hideable || offered !== 'peer/o',
          ),
        ],
      ] as const;
      expect({ eligible: shown(a, token), begun: begun(), catalogue: catalogue() }).toEqual({
        eligible: HOST,
        begun: [...HOST].sort(),
        catalogue: HOST,
      });
      for (const [what, arrangement, wanted] of arranged) {
        a.setArrangement(place, arrangement);
        expect(shown(a, token), `${entry.placement}: ${what}`).toEqual(wanted);
        expect(begun(), `${entry.placement}: ${what}, begun`).toEqual([...wanted].sort());
        expect(shown(a, free), `${entry.placement}: ${what}, no place`).toEqual(HOST);
        expect(catalogue(), `${entry.placement}: ${what}, catalogue`).toEqual(HOST);
      }

      a.setArrangement(place, undefined);
      expect({ eligible: shown(a, token), begun: begun(), catalogue: catalogue() }).toEqual({
        eligible: HOST,
        begun: [...HOST].sort(),
        catalogue: HOST,
      });
      a.dispose();
    },
  );

  it.each(entries)(
    'tells what draws $placement of an arrangement exactly where the catalogue says it applies',
    async (entry) => {
      const { a, here } = await authorityAt(entry);
      a.setPlacement({}, here());
      const told = vi.fn();
      const slots = vi.fn();
      a.subscribePoint('owner/where', told);
      a.subscribeSlots(slots);
      a.setArrangement(place, arrange(['peer/o']));
      a.setArrangement(place, arrange(['peer/o'], ['Zed/o']));
      await settled();
      expect(told).toHaveBeenCalledTimes((entry.orderable ? 1 : 0) + (entry.hideable ? 1 : 0));
      expect(slots).toHaveBeenCalledTimes(entry.orderable || entry.hideable ? 1 : 0); // Once, in a microtask, whatever the number of changes.
      a.dispose();
    },
  );
});

describe('who is told of a change', () => {
  /** A second point of the same owner, placed with a place of its own. */
  const more = {
    ...definition,
    id: 'more',
    placement: 'detail-tab',
    label: 'More tabs',
    contract: { ...locator, export: 'more' },
  } as const satisfies ExtensionPoint;
  const second: ExtensionSource = {
    ...owner,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'owner',
      points: [tabs, more],
      offers: [],
      bindings: [],
    } satisfies ExtensionManifest),
  };
  const both = (id: string, ids: readonly string[]): ExtensionSource => ({
    ...contributor(id, ids),
    manifest: JSON.stringify({
      schemaVersion: 2,
      id,
      points: [],
      offers: ids.map(offer),
      bindings: ids.flatMap((name): ExtensionEdge[] => [
        { offer: name, target: point },
        { offer: name, target: 'owner/more' },
      ]),
    } satisfies ExtensionManifest),
  });
  const placeMore = 'details/owner/other/tabs';

  async function twoPlaces() {
    const reads = { tabs: [] as PropertyKey[], more: [] as PropertyKey[] };
    const trace = (into: PropertyKey[]) =>
      new Proxy(
        { kind: 'item' },
        {
          getOwnPropertyDescriptor(target, key) {
            into.push(key);
            return Object.getOwnPropertyDescriptor(target, key);
          },
        },
      );
    const a = new ExtensionAuthority();
    await a.replaceSources([second, both('aaa', ['x']), both('bbb', ['x'])]);
    const first = a.setPlacement({}, outlet({ context: trace(reads.tabs) }))!;
    const other = a.setPlacement(
      {},
      outlet({ point: 'owner/more', place: placeMore, context: trace(reads.more) }),
    )!;
    return { a, first, other, reads };
  }

  it('tells the points and the slots of the leases of the place once, and nothing of another place', async () => {
    const { a, first, other } = await twoPlaces();
    const onTabs = vi.fn();
    const onMore = vi.fn();
    const onSlots = vi.fn();
    const onCatalogue = vi.fn();
    a.subscribePoint(point, onTabs);
    a.subscribePoint('owner/more', onMore);
    a.subscribeSlots(onSlots);
    a.subscribeCatalogue(onCatalogue);
    await settled();
    onSlots.mockClear();
    onCatalogue.mockClear();
    a.setArrangement(place, arrange(['bbb/x']));
    a.setArrangement(place, arrange(['bbb/x'], ['aaa/x']));
    await settled();
    expect([
      onTabs.mock.calls.length,
      onMore.mock.calls.length,
      onSlots.mock.calls.length,
      onCatalogue.mock.calls.length,
    ]).toEqual([2, 0, 1, 0]);
    expect(shown(a, first)).toEqual(['bbb/x']);
    expect(shown(a, other)).toEqual(['aaa/x', 'bbb/x']);
    a.setArrangement(placeMore, arrange([], ['bbb/x']));
    expect([onTabs.mock.calls.length, onMore.mock.calls.length]).toEqual([2, 1]);
    a.dispose();
  });

  it('selects no lease again but those of the place: no fact of any other is read, and none is read to tell', async () => {
    const { a, first, other, reads } = await twoPlaces();
    const demand = a.beginDemand(other, a.point('owner/more')[0])!;
    reads.more.length = 0;
    a.setArrangement(place, arrange(['bbb/x'], ['aaa/x']));
    expect(reads).toEqual({ tabs: [], more: [] });
    expect(a.current(demand)).toBe(true); // Reads the facts for its own check only.
    expect(shown(a, first)).toEqual(['bbb/x']);
    a.dispose();
  });

  it('is nothing for the same arrangement again, an empty one where there was none, or none where there was none', async () => {
    const { a } = await twoPlaces();
    const told = vi.fn();
    a.subscribePoint(point, told);
    const hidden = new Set(['aaa/x']);
    a.setArrangement(place, arrange(['bbb/x'], ['aaa/x']));
    a.setArrangement(place, arrange(['bbb/x'], ['aaa/x']));
    a.setArrangement(place, { order: ['bbb/x', 'bbb/x'], hidden: new Set(['aaa/x']) });
    expect(told).toHaveBeenCalledTimes(1);
    a.setArrangement(place, { order: [], hidden });
    hidden.clear(); // The arrangement is a copy: what the caller does with theirs afterwards is nothing to it.
    expect(told).toHaveBeenCalledTimes(2);
    a.setArrangement(place, { order: [], hidden });
    expect(told).toHaveBeenCalledTimes(3);
    a.setArrangement(place, arrange([]));
    a.setArrangement(place, undefined);
    a.setArrangement('another/place', undefined);
    a.setArrangement('another/place', arrange([], []));
    expect(told).toHaveBeenCalledTimes(3);
    a.dispose();
  });

  it('is never polled: no timer after a placement, an arrangement, a hide or a reorder', async () => {
    vi.useFakeTimers();
    try {
      const { a, first } = await twoPlaces();
      const timers = vi.getTimerCount();
      a.setArrangement(place, arrange(['bbb/x']));
      a.setArrangement(place, arrange(['bbb/x'], ['aaa/x']));
      a.beginDemand(first, a.point(point)[1]);
      a.setArrangement(place, undefined);
      await settled();
      expect([timers, vi.getTimerCount()]).toEqual([0, 0]);
      a.dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it('tells a selection that is in the middle of its reads that the arrangement changed, so that it answers nothing from the one before', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([
      owner,
      contributor('aaa', ['x'], 'item'),
      contributor('bbb', ['x'], 'item'),
    ]);
    let changed = false;
    const context = new Proxy(
      { kind: 'item' },
      {
        getOwnPropertyDescriptor(target, key) {
          if (!changed) {
            changed = true;
            a.setArrangement(place, arrange(['bbb/x']));
          }

          return Object.getOwnPropertyDescriptor(target, key);
        },
      },
    );
    const token = a.setPlacement({}, outlet({ context }))!;
    expect(shown(a, token)).toEqual([]);
    expect(shown(a, token)).toEqual(['bbb/x', 'aaa/x']);
    a.dispose();
  });
});

describe('a placement that changes its place', () => {
  it('is the same placement, and follows the arrangement of the place it has now', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, contributor('aaa', ['x']), contributor('bbb', ['x'])]);
    const holder = {};
    const token = a.setPlacement(holder, outlet())!;
    a.setArrangement('details/owner/other/tabs', arrange(['bbb/x'], ['aaa/x']));
    const demand = a.beginDemand(token, a.point(point)[0])!;
    expect(a.setPlacement(holder, outlet({ place: 'details/owner/other/tabs' }))).toBe(token);
    expect(shown(a, token)).toEqual(['bbb/x']);
    expect(demand.signal.aborted).toBe(true); // Hidden where it is now.
    expect(a.setPlacement(holder, outlet())).toBe(token);
    expect(shown(a, token)).toEqual(['aaa/x', 'bbb/x']);
    a.dispose();
  });
});
