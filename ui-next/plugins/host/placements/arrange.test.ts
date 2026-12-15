import { PLACEMENTS_BY_KIND } from '@omniviewdev/runtime/internal/extensions-v1';
import { describe, expect, it } from 'vitest';
import { arranged } from '../extensionOrder';
import { arrangeBar, arrangementOf, chromeItemsOf } from './arrange';

const ids = (items: ReadonlyArray<{ readonly id: string }>) => items.map(({ id }) => id);
const ITEMS = [
  { id: 'peer/b', hint: 50 },
  { id: 'host/profile', hint: 0 },
  { id: 'peer/a', hint: 50 },
  { id: 'host/preview', hint: 90 },
] as const;

describe('what a person arranged', () => {
  it('is the ids in order and the ids that are hidden, and an id that nothing offers stays in both', () => {
    const list = [{ id: 'peer/a' }, { id: 'peer/b', hidden: true }, { id: 'peer/c', hidden: false }, { id: 'gone/x', hidden: true }];
    const arrangement = arrangementOf(list);
    expect(arrangement.order).toEqual(['peer/a', 'peer/b', 'peer/c', 'gone/x']);
    expect([...arrangement.hidden]).toEqual(['peer/b', 'gone/x']);
  });

  it.each(PLACEMENTS_BY_KIND.item)('is read from its own member of the layout document at %s', (placement) => {
    const document = { statusBar: [{ id: 'status/x' }], topBar: [{ id: 'top/x' }] };
    expect(chromeItemsOf(document, placement)).toBe(placement === 'status-bar' ? document.statusBar : document.topBar);
  });
});

describe.each(PLACEMENTS_BY_KIND.item)('the order of the items of a bar at %s', (placement) => {
  it('is the host\'s over the host\'s items and the plugins\' together while the person arranged nothing: the hint, then the id', () => {
    expect(ids(arrangeBar(ITEMS, undefined, placement))).toEqual(['host/profile', 'peer/a', 'peer/b', 'host/preview']);
    expect(ids(arrangeBar(ITEMS, arranged(arrangementOf([])), placement))).toEqual(['host/profile', 'peer/a', 'peer/b', 'host/preview']);
  });

  it('puts first the items a person ordered, in the order they gave, whoever offers them, and leaves the rest in the host\'s order', () => {
    const held = arranged(arrangementOf([{ id: 'host/preview' }, { id: 'peer/b' }, { id: 'not/offered' }]));
    expect(ids(arrangeBar(ITEMS, held, placement))).toEqual(['host/preview', 'peer/b', 'host/profile', 'peer/a']);
  });

  it('leaves out the items a person hid, the host\'s own among them', () => {
    const held = arranged(arrangementOf([{ id: 'host/profile', hidden: true }, { id: 'peer/a', hidden: true }]));
    expect(ids(arrangeBar(ITEMS, held, placement))).toEqual(['peer/b', 'host/preview']);
  });

  it('changes none of what it is given', () => {
    const given = [...ITEMS];
    arrangeBar(given, arranged(arrangementOf([{ id: 'peer/a' }])), placement);
    expect(given).toEqual([...ITEMS]);
  });
});
