import { describe, expect, it } from 'vitest';
import { closes, movedPanes, overflows, resolvePanes, roomOf, type PaneSize } from './panes';

const pane = (id: string, weight: number, collapsed = false): PaneSize => ({
  id,
  weight,
  defaultWeight: weight,
  collapsed,
});
/** A pane that nobody sized. */
const own = (id: string, defaultWeight: number, content?: number): PaneSize => ({
  id,
  defaultWeight,
  collapsed: false,
  content,
});
const sizes = (height: number, panes: readonly PaneSize[]) =>
  Object.fromEntries(resolvePanes(height, panes));

describe('resolvePanes', () => {
  it('divides what the headers leave by the weights', () => {
    // The first header is 41 px and the other 32.
    expect(sizes(573, [pane('a', 1), pane('b', 1)])).toEqual({ a: 250, b: 250 });
    expect(sizes(573, [pane('a', 3), pane('b', 1)])).toEqual({ a: 375, b: 125 });
  });

  it("gives a closed pane's room to the others, and none to anyone when all are closed", () => {
    expect(sizes(573, [pane('a', 1), pane('b', 1, true)])).toEqual({ a: 500 });
    expect(sizes(573, [pane('a', 1, true), pane('b', 1)])).toEqual({ b: 500 });
    expect(sizes(605, [pane('a', 1), pane('b', 1, true), pane('c', 1)])).toEqual({
      a: 250,
      c: 250,
    });
    expect(sizes(573, [pane('a', 1, true), pane('b', 1, true)])).toEqual({});
  });

  it('keeps every body at its minimum and divides the rest again', () => {
    expect(sizes(573, [pane('a', 99), pane('b', 1)])).toEqual({ a: 412, b: 88 });
    expect(sizes(605, [pane('a', 1), pane('b', 49), pane('c', 50)])).toEqual({
      a: 88,
      b: 204,
      c: 208,
    });
  });

  it('gives each open body its least height where they do not fit, for the stack to scroll', () => {
    const many = Array.from({ length: 12 }, (_, at) => pane(String(at), at + 1, at > 5));
    expect(overflows(800, many)).toBe(true);
    expect(Object.values(sizes(800, many))).toEqual([88, 88, 88, 88, 88, 88]);
    expect(overflows(393 + 528, many)).toBe(false);
    expect(sizes(100, [pane('a', 1)])).toEqual({ a: 88 });
  });

  it('gives a pane that nobody sized no more than what is in it, and the rest to the others', () => {
    expect(sizes(573, [own('a', 1), own('b', 1, 120)])).toEqual({ a: 380, b: 120 });
    // A sized pane takes what it is given, whatever is in it.
    expect(sizes(573, [own('a', 1, 120), { ...pane('b', 1), content: 40 }])).toEqual({
      a: 120,
      b: 380,
    });
    // Less than four rows is drawn as four rows, and what nobody takes stays empty.
    expect(sizes(573, [own('a', 1, 30), own('b', 1, 99.2)])).toEqual({ a: 88, b: 100 });
    // What is in it is more than its share: it has its share.
    expect(sizes(573, [own('a', 3, 900), own('b', 1, 900)])).toEqual({ a: 375, b: 125 });
    expect(sizes(605, [own('a', 100, 110), own('b', 1, 400), own('c', 100, 400)])).toEqual({
      a: 110,
      b: 88,
      c: 302,
    });
  });

  it('adds up to the height at every size', () => {
    for (let height = 105 + 3 * 88; height < 900; height += 7) {
      const all = resolvePanes(height, [pane('a', 100), pane('b', 80), pane('c', 33)]);
      expect(
        [...all.values()].reduce((sum, size) => sum + size, 0),
        String(height),
      ).toBe(height - 105);
      expect(
        [...all.values()].every((size) => size >= 88),
        String(height),
      ).toBe(true);
    }
  });
});

describe('movedPanes', () => {
  it('keeps the total of the weights, so that a closed pane keeps its share', () => {
    const panes = [pane('a', 100), pane('b', 80), pane('c', 60, true)];
    const next = movedPanes(panes, resolvePanes(605, panes), 'a', 'b', 300);
    expect(next).toEqual({
      a: { weight: 108, collapsed: false },
      b: { weight: 72, collapsed: false },
      c: { weight: 60, collapsed: true },
    });
  });

  it('is drawn at the very pixel it was left at', () => {
    const panes = [pane('a', 100), pane('b', 80)];
    for (let size = 88; size <= 639 - 88; size++) {
      const next = movedPanes(panes, resolvePanes(712, panes), 'a', 'b', size);
      expect(
        resolvePanes(
          712,
          panes.map((one) => ({ ...one, ...next[one.id] })),
        ).get('a'),
      ).toBe(size);
    }
  });

  it('gives the height that no pane had to the one below, and leaves the others where they are', () => {
    const panes = [own('a', 100, 120), own('b', 80, 100), own('c', 60, 90)];
    const before = resolvePanes(605, panes);
    const spare = roomOf(605, panes) - 310;
    const next = movedPanes(panes, before, 'a', 'b', 150, spare);
    expect(
      sizes(
        605,
        panes.map((one) => ({ ...one, ...next[one.id] })),
      ),
    ).toEqual({ a: 150, b: 260, c: 90 });
  });
});

it('a pane closes under two thirds of its minimum', () => {
  expect(closes(59)).toBe(false);
  expect(closes(58)).toBe(true);
});
