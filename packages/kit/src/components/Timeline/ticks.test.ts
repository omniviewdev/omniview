import { describe, expect, it } from 'vitest';
import { evenTicks, niceTicks } from './ticks';

describe('niceTicks', () => {
  it.each([
    [
      [0, 160],
      [0, 50, 100, 150],
    ],
    [
      [0, 30],
      [0, 10, 20, 30],
    ],
    [
      [0, 10],
      [0, 5, 10],
    ],
    [
      [0, 100],
      [0, 50, 100],
    ],
    [
      [0, 120],
      [0, 50, 100],
    ],
    [
      [0, 40],
      [0, 10, 20, 30, 40],
    ],
    [
      [0, 90],
      [0, 20, 40, 60, 80],
    ],
    [
      [0, 8],
      [0, 2, 4, 6, 8],
    ],
    [
      [0, 60],
      [0, 20, 40, 60],
    ],
    [
      [10, 20],
      [10, 15, 20],
    ],
    [
      [0, 1],
      [0, 0.5, 1],
    ],
    [
      [0, 0.3],
      [0, 0.1, 0.2, 0.3],
    ],
    [
      [0, 100000],
      [0, 50000, 100000],
    ],
  ] as const)(
    'stands on 1, 2 and 5 times a power of ten, at most five of them, for %j',
    ([from, to], expected) => {
      expect(niceTicks(from, to)).toEqual(expected);
    },
  );

  it('gives three to five ticks for every whole range from 1 to 1000, so that no axis is left with two', () => {
    for (let to = 1; to <= 1000; to += 1) {
      const count = niceTicks(0, to).length;
      expect(count, `0 to ${String(to)}`).toBeGreaterThanOrEqual(3);
      expect(count, `0 to ${String(to)}`).toBeLessThanOrEqual(5);
    }
  });

  it('never gives more than five ticks, nor one outside the range, whatever the range', () => {
    for (const [from, to] of [
      [0, 7],
      [3, 91],
      [0, 1234567],
      [-50, 50],
      [0, 0.0042],
      [1e9, 1e9 + 77],
    ] as const) {
      const ticks = niceTicks(from, to);
      expect(ticks.length).toBeLessThanOrEqual(5);
      expect(ticks.length).toBeGreaterThan(0);
      for (const tick of ticks) {
        expect(tick).toBeGreaterThanOrEqual(from);
        expect(tick).toBeLessThanOrEqual(to);
      }
    }
  });

  it('gives no tick for a range that is not a range', () => {
    expect(niceTicks(5, 5)).toEqual([]);
    expect(niceTicks(9, 3)).toEqual([]);
    expect(niceTicks(Number.NaN, 3)).toEqual([]);
    expect(niceTicks(0, Number.POSITIVE_INFINITY)).toEqual([]);
  });
});

describe('evenTicks', () => {
  it('stands at the distance given, both ends included', () => {
    expect(evenTicks(0, 24, 6)).toEqual([0, 6, 12, 18, 24]);
    expect(evenTicks(10, 24, 6)).toEqual([10, 16, 22]);
  });

  it.each([undefined, 0, -6, Number.NaN, 0.1, 3])(
    'leaves the ticks to the axis for a distance of %s',
    (every) => {
      expect(evenTicks(0, 24, every)).toBeUndefined();
    },
  );

  it('has none for a domain that is not a range', () => {
    expect(evenTicks(9, 3, 1)).toBeUndefined();
    expect(evenTicks(0, Number.POSITIVE_INFINITY, 1)).toBeUndefined();
  });
});
