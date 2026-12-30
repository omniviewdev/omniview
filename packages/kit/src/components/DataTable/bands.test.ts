import { describe, expect, it } from 'vitest';
import { bandPlaces, bandsAfter, isBand } from './bands';

const drawn = (places: ReturnType<typeof bandPlaces>, rows: number) =>
  Array.from({ length: rows }, (_, index) => (isBand(places, index) ? 'x' : '.')).join('');

describe('the bands of a table', () => {
  it('are every second row, from the second, by the place in the data', () => {
    expect(drawn(undefined, 6)).toBe('.x.x.x');
  });

  it('start anew under each heading, which has none', () => {
    const headings = new Set([0, 4, 5]);
    const places = bandPlaces(9, (index) => headings.has(index));
    expect(drawn(places, 9)).toBe('..x....x.');
  });

  it('go on below the last row to the end of the region, in turn', () => {
    // Three rows end without a band, so the first one below has it.
    expect(bandsAfter(undefined, 3, 28, 28 * 8)).toEqual([0, 2, 4]);
    expect(bandsAfter(undefined, 4, 28, 28 * 8)).toEqual([1, 3]);
  });

  it('are none below rows that fill the region, and none in a table without rows', () => {
    expect(bandsAfter(undefined, 100, 28, 500)).toEqual([]);
    expect(bandsAfter(undefined, 0, 28, 500)).toEqual([]);
  });
});
