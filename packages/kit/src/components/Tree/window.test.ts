import { describe, expect, it } from 'vitest';
import { OVERSCAN, rangeOf, scrollFor, topRowOf } from './window';

describe('windowing of fixed-height rows', () => {
  it('draws the rows in view and the overscan on both sides, never past the ends', () => {
    expect(rangeOf(1000, 0, 10)).toEqual({ start: 0, end: 10 + OVERSCAN });
    expect(rangeOf(1000, 100, 10)).toEqual({ start: 100 - OVERSCAN, end: 110 + OVERSCAN });
    expect(rangeOf(1000, 995, 10)).toEqual({ start: 995 - OVERSCAN, end: 1000 });
    expect(rangeOf(5, 0, 10)).toEqual({ start: 0, end: 5 });
    expect(rangeOf(0, 0, 10)).toEqual({ start: 0, end: 0 });
  });

  it('counts a partly shown row at the top as in view', () => {
    expect(topRowOf(0, 24)).toBe(0);
    expect(topRowOf(23, 24)).toBe(0);
    expect(topRowOf(24, 24)).toBe(1);
    expect(topRowOf(100, 22)).toBe(4);
  });

  it('scrolls the least that shows a row whole', () => {
    expect(scrollFor(5, 24, 0, 240)).toBe(0);
    expect(scrollFor(10, 24, 0, 240)).toBe(24 * 11 - 240);
    expect(scrollFor(2, 24, 100, 240)).toBe(48);
    expect(scrollFor(8, 24, 100, 240)).toBe(100);
  });
});
