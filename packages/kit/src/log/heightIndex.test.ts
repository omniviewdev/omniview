// The height index of a wrapped log list (LOGS-MS D11, MNR-L1): the heights of the rows the buffer holds, oldest first, with the two questions a list that is not
// one height asks all the time: how far down is row `i` (`offsetOf`), and which row is at `offset` px (`rowAt`). Both are O(log n); a row is added at the tail and
// taken from the head in O(log n); the whole index is built again in one pass. Each answer is checked against a plain array of heights, summed the slow way.
import { describe, expect, it } from 'vitest';
import { HeightIndex } from './heightIndex';

/** A small seeded generator (mulberry32): a number in [0, 1). */
function seeded(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/** What the index must say, the slow way: the heights in an array, the oldest first. */
const sum = (heights: readonly number[], to: number) =>
  heights.slice(0, to).reduce((total, height) => total + height, 0);

/** The row that holds `offset`: the one whose span [start, start + height) has it; before the first row the first, past the last row the last (a row of no height holds nothing). */
function rowAtSlow(heights: readonly number[], offset: number): number {
  const positive = heights.flatMap((height, index) => (height > 0 ? [index] : []));
  const first = positive[0];
  const last = positive.at(-1);
  if (first === undefined || last === undefined) {
    return 0;
  }

  if (offset < 0) {
    return first;
  }

  for (const index of positive) {
    if (offset < sum(heights, index + 1)) {
      return index;
    }
  }

  return last;
}

const filled = (heights: readonly number[], capacity = 64): HeightIndex => {
  const index = new HeightIndex(capacity);
  for (const height of heights) {
    index.push(height);
  }

  return index;
};

describe('an index of row heights', () => {
  it('is empty at first: no row, no height, and an offset that is where the first row would begin', () => {
    const index = new HeightIndex(8);
    expect(index.length).toBe(0);
    expect(index.total).toBe(0);
    expect(index.offsetOf(0)).toBe(0);
    expect(index.rowAt(100)).toBe(0);
  });

  it('says how far down each row is and how high all of them are', () => {
    const index = filled([24, 42, 24, 60]);
    expect(index.length).toBe(4);
    expect([0, 1, 2, 3, 4].map((row) => index.offsetOf(row))).toEqual([0, 24, 66, 90, 150]);
    expect(index.total).toBe(150);
    expect([0, 1, 2, 3].map((row) => index.heightAt(row))).toEqual([24, 42, 24, 60]);
  });

  it("says which row an offset is in: a row begins at its offset and ends before the next row's", () => {
    const index = filled([24, 42, 24, 60]);
    expect([0, 23.9, 24, 65.9, 66, 89, 90, 149.9].map((offset) => index.rowAt(offset))).toEqual([
      0, 0, 1, 1, 2, 2, 3, 3,
    ]);
  });

  it('puts an offset before the first row in the first, and one past the end in the last', () => {
    const index = filled([24, 42, 24]);
    expect(index.rowAt(-10)).toBe(0);
    expect(index.rowAt(90)).toBe(2);
    expect(index.rowAt(1e9)).toBe(2);
  });

  it('never puts an offset in a row of no height: a row the filter hides takes no room, and an offset is in the row that shows', () => {
    const index = filled([24, 0, 0, 42, 0]);
    expect(index.rowAt(23.9)).toBe(0);
    expect(index.rowAt(24)).toBe(3);
    expect(index.rowAt(65.9)).toBe(3);
    expect(index.rowAt(500)).toBe(3);
    expect(index.offsetOf(3)).toBe(24);
    expect(index.offsetOf(5)).toBe(66);
  });

  it('refuses a row past its capacity, and a capacity that is not a positive integer', () => {
    const index = filled([1, 1, 1, 1], 4);
    expect(() => {
      index.push(1);
    }).toThrow(RangeError);
    expect(() => new HeightIndex(0)).toThrow(RangeError);
    expect(() => new HeightIndex(2.5)).toThrow(RangeError);
  });

  it('takes rows from the head and says how high they were, and the rows after them are the first', () => {
    const index = filled([24, 42, 24, 60]);
    expect(index.shift()).toBe(24);
    expect(index.length).toBe(3);
    expect([0, 1, 2, 3].map((row) => index.offsetOf(row))).toEqual([0, 42, 66, 126]);
    expect(index.shift(2)).toBe(66);
    expect(index.length).toBe(1);
    expect(index.total).toBe(60);
    expect(index.rowAt(10)).toBe(0);
    expect(index.shift(5)).toBe(60);
    expect(index.length).toBe(0);
    expect(index.total).toBe(0);
  });

  it('changes the height of one row, and the offsets after it move by the difference', () => {
    const index = filled([24, 42, 24, 60]);
    index.set(1, 78);
    expect(index.heightAt(1)).toBe(78);
    expect([0, 1, 2, 3, 4].map((row) => index.offsetOf(row))).toEqual([0, 24, 102, 126, 186]);
    expect(index.total).toBe(186);
    index.set(1, 0);
    expect(index.rowAt(24)).toBe(2);
  });

  it('is built again in one pass: one question for each row, and nothing of what it held before', () => {
    const index = filled([24, 42, 24, 60]);
    const asked: number[] = [];
    index.rebuild(3, (row) => {
      asked.push(row);
      return 10 * (row + 1);
    });
    expect(asked).toEqual([0, 1, 2]);
    expect(index.length).toBe(3);
    expect([0, 1, 2, 3].map((row) => index.offsetOf(row))).toEqual([0, 10, 30, 60]);
    expect(index.total).toBe(60);
    index.rebuild(0, () => 1);
    expect(index.length).toBe(0);
    expect(index.total).toBe(0);
  });

  it('is built again by a start, the height of each row told in order and an end, as `rebuild` does it for a caller that is told its rows one at a time: the same sums, and nothing of what it held before', () => {
    const heights = [24, 0, 42, 18, 60, 0, 24];
    const built = filled([1, 2, 3]);
    built.begin(heights.length);
    for (const height of heights) {
      built.next(height);
    }

    built.end();
    const whole = filled([]);
    whole.rebuild(heights.length, (row) => heights[row] ?? 0);
    expect(built.length).toBe(7);
    expect(built.total).toBe(whole.total);
    expect([0, 1, 2, 3, 4, 5, 6, 7].map((row) => built.offsetOf(row))).toEqual([
      0, 24, 24, 66, 84, 144, 144, 168,
    ]);
    expect([0, 23, 24, 65, 66, 83, 84, 143, 144, 167].map((offset) => built.rowAt(offset))).toEqual(
      [0, 0, 2, 2, 3, 3, 4, 4, 6, 6],
    );
    expect(() => {
      built.begin(65);
    }).toThrow(RangeError);
  });

  it('is emptied by clear, and a larger capacity keeps every row it held', () => {
    const index = filled([24, 42, 24, 60], 4);
    index.shift(1);
    index.push(30);
    index.grow(16);
    expect([0, 1, 2, 3].map((row) => index.heightAt(row))).toEqual([42, 24, 60, 30]);
    expect([0, 1, 2, 3, 4].map((row) => index.offsetOf(row))).toEqual([0, 42, 66, 126, 156]);
    for (let row = 0; row < 12; row += 1) {
      index.push(1);
    }

    expect(index.length).toBe(16);
    index.clear();
    expect(index.length).toBe(0);
    expect(index.total).toBe(0);
  });
});

describe('an index of row heights, against the slow sum over random heights', () => {
  /** Every offset and every row of the index, against the array. */
  function agree(
    index: HeightIndex,
    heights: readonly number[],
    random: () => number,
    label: string,
  ): void {
    expect(index.length, label).toBe(heights.length);
    expect(index.total, label).toBeCloseTo(sum(heights, heights.length), 6);
    for (let row = 0; row <= heights.length; row += 1) {
      expect(index.offsetOf(row), `${label}: offset of ${String(row)}`).toBeCloseTo(
        sum(heights, row),
        6,
      );
    }

    for (let row = 0; row < heights.length; row += 1) {
      expect(index.heightAt(row), `${label}: height of ${String(row)}`).toBe(heights[row]);
    }

    const total = sum(heights, heights.length);
    const probes = [-1, 0, total / 2, total - 0.5, total, total + 7];
    for (let probe = 0; probe < 12; probe += 1) {
      probes.push(random() * total * 1.05);
    }

    // Every start of a row and the last pixel before it: the offsets at which a row begins and ends are where a mistake of one hides.
    for (let row = 0; row < heights.length; row += 1) {
      probes.push(sum(heights, row), sum(heights, row) - 1e-3);
    }

    for (const offset of probes) {
      expect(index.rowAt(offset), `${label}: row at ${String(offset)}`).toBe(
        rowAtSlow(heights, offset),
      );
    }
  }

  it('answers the same as the sum for whole-pixel heights, with some rows of no height, over a ring that wraps many times', () => {
    const random = seeded(20261202);
    const capacity = 37;
    const index = new HeightIndex(capacity);
    const heights: number[] = [];
    for (let step = 0; step < 600; step += 1) {
      const roll = random();
      if (roll < 0.7 || heights.length === 0) {
        if (heights.length === capacity) {
          index.shift(1);
          heights.shift();
        }

        const height = random() < 0.15 ? 0 : 6 + 18 * Math.floor(1 + random() * 50);
        index.push(height);
        heights.push(height);
      } else if (roll < 0.8) {
        const count = Math.min(heights.length, 1 + Math.floor(random() * 5));
        const removed = index.shift(count);
        expect(removed).toBe(sum(heights, count));
        heights.splice(0, count);
      } else if (roll < 0.95) {
        const row = Math.floor(random() * heights.length);
        const height = 6 + 18 * Math.floor(random() * 80);
        index.set(row, height);
        heights[row] = height;
      } else {
        const length = Math.floor(random() * (capacity + 1));
        const next = Array.from({ length }, () => 6 + 18 * Math.floor(1 + random() * 30));
        index.rebuild(length, (row) => next[row] ?? 0);
        heights.splice(0, heights.length, ...next);
      }

      agree(index, heights, random, `step ${String(step)}`);
    }
  });

  it('answers the same as the sum for fractional heights (a density that is not a whole pixel), to a millionth of a pixel', () => {
    const random = seeded(7);
    const capacity = 20;
    const index = new HeightIndex(capacity);
    const heights: number[] = [];
    for (let step = 0; step < 400; step += 1) {
      if (heights.length === capacity) {
        index.shift(1);
        heights.shift();
      }

      const height = 23.5 + 18.25 * Math.floor(random() * 20);
      index.push(height);
      heights.push(height);
      agree(index, heights, random, `step ${String(step)}`);
    }
  });

  it('holds 100,000 rows: a full ring that has gone round, with the offset of the last row the sum of the others', () => {
    const capacity = 100_000;
    const index = new HeightIndex(capacity);
    const random = seeded(99);
    const all: number[] = [];
    for (let row = 0; row < capacity + 3_333; row += 1) {
      const height = 6 + 18 * Math.floor(1 + random() * 3);
      if (index.length === capacity) {
        index.shift(1);
      }

      index.push(height);
      all.push(height);
    }

    // The slow answer is made once, from the 100,000 rows the ring holds: the sum up to each row.
    const held = all.slice(all.length - capacity);
    const before = [0];
    for (const height of held) {
      before.push((before.at(-1) ?? 0) + height);
    }

    expect(index.length).toBe(capacity);
    expect(index.total).toBe(before[capacity]);
    expect(index.offsetOf(capacity - 1)).toBe(before[capacity - 1]);
    for (const offset of [0, 1, 12_345, 1_000_000, index.total - 1]) {
      let row = 0;
      while ((before[row + 1] ?? 0) <= offset) {
        row += 1;
      }

      expect(index.rowAt(offset)).toBe(row);
    }
  });
});
