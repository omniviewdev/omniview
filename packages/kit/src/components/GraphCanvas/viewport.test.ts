import { describe, expect, it } from 'vitest';
import { FIT_PADDING, fitContent, READABLE_MIN_SCALE, readableStart } from './viewport';

const size = { width: 800, height: 400 };

describe('the first view of a flow that opens to be read', () => {
  it('is the fit where the whole of it can be read', () => {
    const small = { x0: 0, y0: 0, x1: 300, y1: 200 };
    expect(readableStart(small, size, undefined)).toEqual(fitContent(small, size, false));
  });

  it('centres on its centre along an axis that overflows, never past an edge, and on the drawing along one that has room', () => {
    const tall = { x0: 0, y0: 0, x1: 500, y1: 4000 };
    const at = (y: number) => ({ x0: 0, y0: y - 20, x1: 180, y1: y + 20 });
    const k = READABLE_MIN_SCALE;
    expect(readableStart(tall, size, at(2000))).toEqual({ x: 400 - k * 250, y: 200 - k * 2000, k });
    expect(readableStart(tall, size, at(20)).y).toBe(FIT_PADDING);
    expect(readableStart(tall, size, at(3980)).y).toBe(400 - FIT_PADDING - k * 4000);
  });

  it('starts at the first corner where it has no centre', () => {
    expect(readableStart({ x0: -50, y0: 10, x1: 5000, y1: 4000 }, size, undefined)).toEqual({
      x: FIT_PADDING + READABLE_MIN_SCALE * 50,
      y: FIT_PADDING - READABLE_MIN_SCALE * 10,
      k: READABLE_MIN_SCALE,
    });
  });
});
