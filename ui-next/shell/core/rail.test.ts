import { describe, expect, it } from 'vitest';
import type { ShellRailEntry } from '../registration';
import { beyondDrawn, fitRail, placeAfter, RAIL_ENTRY, slotsOf } from './rail';

const entry = (id: string, hidden?: boolean): ShellRailEntry => ({ id, label: id, icon: 'box', ...(hidden === undefined ? {} : { hidden }) });
const ids = (entries: readonly ShellRailEntry[]) => entries.map((one) => one.id);

describe('slotsOf', () => {
  it('is the column\'s height over an entry\'s, whole entries only', () => {
    expect(slotsOf(RAIL_ENTRY * 10)).toBe(10);
    expect(slotsOf(RAIL_ENTRY * 10 + 39)).toBe(10);
    expect(slotsOf(RAIL_ENTRY - 1)).toBe(1);
  });

  it('holds every entry while the column has not been laid out, and one at least when it is too low for any', () => {
    expect(slotsOf(0)).toBe(Number.POSITIVE_INFINITY);
    expect(slotsOf(-1)).toBe(Number.POSITIVE_INFINITY);
    expect(slotsOf(5)).toBe(1);
  });
});

describe('fitRail', () => {
  const all = ['a', 'b', 'c', 'd', 'e'].map((id) => entry(id));

  it('draws every entry that fits, and has no overflow', () => {
    const fit = fitRail(all, 5);
    expect(ids(fit.drawn)).toEqual(['a', 'b', 'c', 'd', 'e']);
    expect(fit.more).toEqual([]);
    expect(ids(fitRail(all, Number.POSITIVE_INFINITY).drawn)).toEqual(ids(all));
  });

  it('leaves a slot for the overflow button when entries do not fit: the first ones are drawn, in order, and the rest are in the menu, in order', () => {
    const fit = fitRail(all, 3);
    expect(ids(fit.drawn)).toEqual(['a', 'b']);
    expect(ids(fit.more)).toEqual(['c', 'd', 'e']);
    expect(ids(fitRail(all, 1).drawn)).toEqual([]);
    expect(ids(fitRail(all, 1).more)).toEqual(ids(all));
  });

  it('does not draw the entries the person took off the rail, and keeps them in the menu, which has its button', () => {
    const marked = [entry('a'), entry('b', true), entry('c'), entry('d', true), entry('e')];
    const fit = fitRail(marked, 10);
    expect(ids(fit.drawn)).toEqual(['a', 'c', 'e']);
    expect(ids(fit.more)).toEqual(['b', 'd']);
  });

  it('counts the overflow button when an entry was taken off the rail: it takes the last slot', () => {
    const marked = [entry('a'), entry('b', true), entry('c'), entry('d')];
    expect(ids(fitRail(marked, 4).drawn)).toEqual(['a', 'c', 'd']);
    const tight = fitRail(marked, 3);
    expect(ids(tight.drawn)).toEqual(['a', 'c']);
    expect(ids(tight.more)).toEqual(['b', 'd']);
  });

  it('lists in the menu, in the order of the rail, entries that were taken off it and entries that do not fit', () => {
    const marked = [entry('a'), entry('b', true), entry('c'), entry('d'), entry('e', true)];
    expect(ids(fitRail(marked, 3).more)).toEqual(['b', 'd', 'e']);
  });

  it('answers the same entries (not copies), so that a caller can tell what it has drawn', () => {
    const fit = fitRail(all, 3);
    expect(fit.drawn[0]).toBe(all[0]);
    expect(fit.more[0]).toBe(all[2]);
  });

  it('draws nothing from an empty rail', () => {
    expect(fitRail([], 5)).toEqual({ drawn: [], more: [] });
  });
});

describe('placeAfter', () => {
  it('counts from 1 the place an entry takes before another, and the last place for none', () => {
    const list = ['a', 'b', 'c', 'd'];
    expect(placeAfter(list, 'c', 'a')).toBe(1);
    expect(placeAfter(list, 'a', 'd')).toBe(3);
    expect(placeAfter(list, 'a', undefined)).toBe(4);
    expect(placeAfter(list, 'b', 'c')).toBe(2);
  });

  it('is the last place for a neighbour that is not in the list', () => {
    expect(placeAfter(['a', 'b'], 'a', 'zzz')).toBe(2);
  });
});

describe('beyondDrawn', () => {
  const all = ['a', 'b', 'c', 'd', 'e'].map((id) => ({ id }));

  it('is the entry after the last cell that is drawn, for a drop past the last cell: the entries of the overflow menu stand after the cells', () => {
    expect(beyondDrawn(all, all.slice(0, 2), 'a')).toBe('c');
  });

  it('is none when every entry has a cell, and none for the entry that is the last cell', () => {
    expect(beyondDrawn(all, all, 'a')).toBeUndefined();
    expect(beyondDrawn(all, all.slice(0, 2), 'b')).toBeUndefined();
  });
});
