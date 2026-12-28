import { describe, expect, it } from 'vitest';
import { geometry, HEIGHT } from './path';

// The box is 48 x 16 and holds a 2 px margin all round: the line runs from x = 2 to x = 46 and from y = 2 (the top) to y = 14 (the bottom).
const WIDTH = 48;

describe('the line of a sparkline', () => {
  it('draws no line and no dot for no sample, and for samples that are none of them numbers', () => {
    expect(geometry([], WIDTH, 'zero', undefined)).toEqual({ line: '', last: undefined });
    expect(geometry([Number.NaN, Number.POSITIVE_INFINITY], WIDTH, 'zero', undefined)).toEqual({
      line: '',
      last: undefined,
    });
  });

  it('spreads the samples evenly from edge to edge, the newest on the right, with the highest at the top and zero at the bottom', () => {
    const { line, last } = geometry([0, 5, 10], WIDTH, 'zero', undefined);

    expect(line).toBe('M2 14L24 8L46 2');
    expect(last).toEqual({ x: 46, y: 2 });
  });

  it('puts one sample alone on the right edge, as a dot, because a line of one point has no segment', () => {
    const { line, last } = geometry([5], WIDTH, 'zero', 10);

    expect(line).toBe('M46 8h0');
    expect(last).toEqual({ x: 46, y: 8 });
  });

  it('draws against the top it is given, so that two lines of one kind of load compare, and clips what is above it', () => {
    const { line } = geometry([25, 50, 400], WIDTH, 'zero', 100);

    expect(line).toBe('M2 11L24 8L46 2');
  });

  it('puts a value below zero at the bottom of a track that now reaches down to it', () => {
    const { line } = geometry([-10, 0, 10], WIDTH, 'zero', undefined);

    expect(line).toBe('M2 14L24 8L46 2');
  });

  it('draws against its own range when asked to fit, so that a slope of a value that hardly moves is a slope', () => {
    const { line } = geometry([100, 150, 200], WIDTH, 'fit', undefined);

    expect(line).toBe('M2 14L24 8L46 2');
    // The same samples against zero are held up near the top, which is what fit is for.
    expect(geometry([100, 150, 200], WIDTH, 'zero', undefined).line).toBe('M2 8L24 5L46 2');
  });

  it('never draws a change of a hair as a cliff: a fitted range is at least a tenth of the value, around its middle', () => {
    // 300 to 302 is a range of 2 against a least span of 30.1: the line moves 0.8 px of its 12.
    expect(geometry([300, 301, 302], WIDTH, 'fit', undefined).line).toBe('M2 8.4L24 8L46 7.6');
    expect(geometry([302, 301, 300], WIDTH, 'fit', undefined).line).toBe('M2 7.6L24 8L46 8.4');
  });

  it('draws samples that are all equal across the middle when fitted, and at the top when not', () => {
    expect(geometry([7, 7, 7], WIDTH, 'fit', undefined).line).toBe('M2 8L24 8L46 8');
    expect(geometry([0, 0, 0], WIDTH, 'fit', undefined).line).toBe('M2 8L24 8L46 8');
    expect(geometry([7, 7, 7], WIDTH, 'zero', undefined).line).toBe('M2 2L24 2L46 2');
    expect(geometry([0, 0, 0], WIDTH, 'zero', undefined).line).toBe('M2 14L24 14L46 14');
  });

  it('breaks the line at a value that is not a number and never reads it as zero', () => {
    const { line, last } = geometry([0, 10, Number.NaN, 10, 0], WIDTH, 'zero', undefined);

    expect(line).toBe('M2 14L13 2M35 2L46 14');
    expect(last).toEqual({ x: 46, y: 14 });
  });

  it('anchors the newest sample on the right edge at the spacing of a full line when given a capacity, so a series that is not full does not stretch', () => {
    // Five slots over the 44 px between the margins: 11 px apart.
    const { line, last } = geometry([0, 10], WIDTH, 'zero', undefined, 5);

    expect(line).toBe('M35 14L46 2');
    expect(last).toEqual({ x: 46, y: 2 });
    expect(geometry([0, 5, 10, 5, 0], WIDTH, 'zero', undefined, 5).line).toBe(
      geometry([0, 5, 10, 5, 0], WIDTH, 'zero', undefined).line,
    );
  });

  it('ignores a capacity below the samples it is given, and one that is not a number', () => {
    const plain = geometry([0, 5, 10], WIDTH, 'zero', undefined).line;

    expect(geometry([0, 5, 10], WIDTH, 'zero', undefined, 2).line).toBe(plain);
    expect(geometry([0, 5, 10], WIDTH, 'zero', undefined, Number.NaN).line).toBe(plain);
  });

  it('keeps every point inside the box, whatever the samples', () => {
    const samples = [-1e9, 3, 1e9, 0.5, 42, -7];
    for (const scale of ['zero', 'fit'] as const) {
      const { line } = geometry(samples, 96, scale, scale === 'zero' ? 10 : undefined);
      for (const [x, y] of [...line.matchAll(/[ML](-?[\d.]+) (-?[\d.]+)/g)].map(
        (match) => [Number(match[1]), Number(match[2])] as const,
      )) {
        expect(x).toBeGreaterThanOrEqual(2);
        expect(x).toBeLessThanOrEqual(94);
        expect(y).toBeGreaterThanOrEqual(2);
        expect(y).toBeLessThanOrEqual(HEIGHT - 2);
      }
    }
  });
});
