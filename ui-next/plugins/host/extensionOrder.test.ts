import { describe, expect, it } from 'vitest';
import { arranged, arrangedView, hostOrder, sameHidden, sameOrder, type Arrangement } from './extensionOrder';

// The order of offers at one place: the host's, and what a person did to it. What the authority does with it is in `extensionAuthority.arrangement.test.ts`; this is the part that no placement of the catalogue can show alone, because the catalogue has no placement
// that is orderable and not hideable, or the other way about.

const arrange = (order: readonly string[], hidden: readonly string[] = []): Arrangement => ({ order, hidden: new Set(hidden) });
const ids = ['aaa/x', 'bbb/x', 'ccc/x', 'ddd/x'];
const view = (held: Arrangement, flags: { readonly orderable: boolean; readonly hideable: boolean }) => {
  const kept = arranged(held);
  return kept && arrangedView(ids, id => id, kept, flags);
};

describe('the host\'s order', () => {
  it('is ASCII order of the qualified ID, which puts an uppercase letter before a lowercase one where a locale does not', () => {
    const offers = ['peer/x', 'Zed/x', 'aaa/x', 'Aaa/x'];
    expect([...offers].sort(hostOrder)).toEqual(['Aaa/x', 'Zed/x', 'aaa/x', 'peer/x']);
    expect([...offers].sort(hostOrder)).toEqual([...offers].sort());
    expect([...offers].sort((a, b) => a.localeCompare(b))).not.toEqual([...offers].sort(hostOrder));
  });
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
    expect([sameOrder(base, arranged(arrange(['aaa/x', 'bbb/x'], ['ddd/x']))), sameHidden(base, arranged(arrange(['aaa/x', 'bbb/x'], ['ddd/x'])))]).toEqual([true, false]);
    expect([sameOrder(base, arranged(arrange(['bbb/x', 'aaa/x'], ['ccc/x']))), sameHidden(base, arranged(arrange(['bbb/x', 'aaa/x'], ['ccc/x'])))]).toEqual([false, true]);
    expect([sameOrder(undefined, arranged(arrange([], ['ccc/x']))), sameHidden(undefined, arranged(arrange(['aaa/x'])))]).toEqual([true, true]);
    expect([sameOrder(undefined, base), sameHidden(undefined, base)]).toEqual([false, false]);
  });
});

describe('the items of a place', () => {
  const held = arrange(['ddd/x', 'bbb/x'], ['bbb/x', 'aaa/x']);

  it.each([
    ['orders and hides where the catalogue lets both', { orderable: true, hideable: true }, ['ddd/x', 'ccc/x']],
    ['only orders where it lets only that', { orderable: true, hideable: false }, ['ddd/x', 'bbb/x', 'aaa/x', 'ccc/x']],
    ['only hides where it lets only that', { orderable: false, hideable: true }, ['ccc/x', 'ddd/x']],
    ['changes nothing where it lets neither', { orderable: false, hideable: false }, ids],
  ])('%s', (_what, flags, expected) => {
    expect(view(held, flags)).toEqual(expected);
    expect(ids).toEqual(['aaa/x', 'bbb/x', 'ccc/x', 'ddd/x']);
  });

  it('keeps the offers that were not ordered in the order they came in, whatever their IDs', () => {
    const came = ['zzz/x', 'mmm/x', 'aaa/x', 'ggg/x'];
    expect(arrangedView(came, id => id, arranged(arrange(['ggg/x']))!, { orderable: true, hideable: true })).toEqual(['ggg/x', 'zzz/x', 'mmm/x', 'aaa/x']);
  });
});
