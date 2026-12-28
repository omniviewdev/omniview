import { describe, expect, it } from 'vitest';
import { OFFER_ORDER, type ExtensionOffer } from '@omniviewdev/runtime/internal/extensions-v2';
import {
  arranged,
  arrangedView,
  hintOf,
  hostOrder,
  sameHidden,
  sameOrder,
  type Arrangement,
  type Ranked,
} from './extensionOrder';

// The order of offers at one place: the host's, and what a person did to it. What the authority does with it is in `extensionAuthority.arrangement.test.ts`; this is the part that no placement of the catalogue can show alone, because the catalogue has no placement
// that is orderable and not hideable, or the other way about.

const arrange = (order: readonly string[], hidden: readonly string[] = []): Arrangement => ({
  order,
  hidden: new Set(hidden),
});
const ids = ['aaa/x', 'bbb/x', 'ccc/x', 'ddd/x'];
const view = (
  held: Arrangement,
  flags: { readonly orderable: boolean; readonly hideable: boolean },
) => {
  const kept = arranged(held);
  return kept && arrangedView(ids, (id) => id, kept, flags);
};

describe("the host's order", () => {
  const ranked =
    (hint: number) =>
    (id: string): Ranked => ({ id, hint });

  it('is ASCII order of the qualified ID where the hints are equal, which puts an uppercase letter before a lowercase one where a locale does not', () => {
    const offers = ['peer/x', 'Zed/x', 'aaa/x', 'Aaa/x'];
    const same = offers.map(ranked(OFFER_ORDER.default));
    expect(same.sort(hostOrder).map(({ id }) => id)).toEqual(['Aaa/x', 'Zed/x', 'aaa/x', 'peer/x']);
    expect(same.sort(hostOrder).map(({ id }) => id)).toEqual([...offers].sort());
    expect([...offers].sort((a, b) => a.localeCompare(b))).not.toEqual([...offers].sort());
  });

  it('puts the lower hint first whatever the ID, and the ID decides between equal hints only', () => {
    const offers = [
      { id: 'aaa/x', hint: 90 },
      { id: 'zzz/x', hint: 10 },
      { id: 'mmm/x', hint: OFFER_ORDER.default },
      { id: 'bbb/x', hint: 10 },
    ];
    expect(offers.sort(hostOrder).map(({ id }) => id)).toEqual([
      'bbb/x',
      'zzz/x',
      'mmm/x',
      'aaa/x',
    ]);
    expect(
      hostOrder({ id: 'b', hint: OFFER_ORDER.min }, { id: 'a', hint: OFFER_ORDER.max }),
    ).toBeLessThan(0);
  });
});

describe('the hint of an offer', () => {
  it.each(['view', 'menu', 'section', 'item'] as const)(
    'is the order a %s at a point of the host gives, and the default where it gives none',
    (kind) => {
      expect(hintOf({ kind, order: 10 } as ExtensionOffer)).toBe(10);
      expect(hintOf({ kind } as ExtensionOffer)).toBe(OFFER_ORDER.default);
    },
  );
});

describe('what a person arranged', () => {
  it('is none when it orders and hides nothing, and a copy, with each ID once, when it does', () => {
    expect(arranged(undefined)).toBeUndefined();
    expect(arranged(arrange([]))).toBeUndefined();
    const order = ['bbb/x', 'aaa/x', 'bbb/x'];
    const hidden = new Set(['ccc/x']);
    const held = arranged({ order, hidden })!;
    order.length = 0;
    hidden.clear();
    expect([held.order, [...held.hidden]]).toEqual([['bbb/x', 'aaa/x'], ['ccc/x']]);
  });

  it('is the same only when the order and the hidden offers are', () => {
    const base = arranged(arrange(['aaa/x', 'bbb/x'], ['ccc/x']));
    expect([
      sameOrder(base, arranged(arrange(['aaa/x', 'bbb/x'], ['ddd/x']))),
      sameHidden(base, arranged(arrange(['aaa/x', 'bbb/x'], ['ddd/x']))),
    ]).toEqual([true, false]);
    expect([
      sameOrder(base, arranged(arrange(['bbb/x', 'aaa/x'], ['ccc/x']))),
      sameHidden(base, arranged(arrange(['bbb/x', 'aaa/x'], ['ccc/x']))),
    ]).toEqual([false, true]);
    expect([
      sameOrder(undefined, arranged(arrange([], ['ccc/x']))),
      sameHidden(undefined, arranged(arrange(['aaa/x']))),
    ]).toEqual([true, true]);
    expect([sameOrder(undefined, base), sameHidden(undefined, base)]).toEqual([false, false]);
  });
});

describe('the items of a place', () => {
  const held = arrange(['ddd/x', 'bbb/x'], ['bbb/x', 'aaa/x']);

  it.each([
    [
      'orders and hides where the catalogue lets both',
      { orderable: true, hideable: true },
      ['ddd/x', 'ccc/x'],
    ],
    [
      'only orders where it lets only that',
      { orderable: true, hideable: false },
      ['ddd/x', 'bbb/x', 'aaa/x', 'ccc/x'],
    ],
    [
      'only hides where it lets only that',
      { orderable: false, hideable: true },
      ['ccc/x', 'ddd/x'],
    ],
    ['changes nothing where it lets neither', { orderable: false, hideable: false }, ids],
  ])('%s', (_what, flags, expected) => {
    expect(view(held, flags)).toEqual(expected);
    expect(ids).toEqual(['aaa/x', 'bbb/x', 'ccc/x', 'ddd/x']);
  });

  it('keeps the offers that were not ordered in the order they came in, whatever their IDs', () => {
    const came = ['zzz/x', 'mmm/x', 'aaa/x', 'ggg/x'];
    expect(
      arrangedView(came, (id) => id, arranged(arrange(['ggg/x']))!, {
        orderable: true,
        hideable: true,
      }),
    ).toEqual(['ggg/x', 'zzz/x', 'mmm/x', 'aaa/x']);
  });
});
