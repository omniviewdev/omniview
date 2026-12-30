import { describe, expect, it } from 'vitest';
import { bodyBox, flowPillBox, labelRect } from './geometry';

describe('the count of the connections a card leaves out', () => {
  const box = { x0: -92, y0: -32, x1: 92, y1: 32 };

  it('stands inside the upper left of a card with leaves, clear of the right half of the widest failures pip (99+), and across the lower right corner of one without', () => {
    const docked = flowPillBox(box, 999, true);
    expect(docked.x0 - box.x0).toBeGreaterThanOrEqual(24);
    expect(docked.x1).toBeLessThan(box.x1);
    expect(docked.y0).toBeGreaterThan(box.y0);
    expect(docked.y1).toBeLessThan(box.y0 + 20);

    const plain = flowPillBox(box, 999, false);
    expect(plain.x1).toBe(box.x1);
    expect(plain.y0).toBeLessThan(box.y1);
    expect(plain.y1).toBeGreaterThan(box.y1);
  });
});

describe('the name of a node below its body', () => {
  it('starts under the "+N" pill when the node has one, and where it always was when it has none', () => {
    const plain = labelRect(0, 0, true, 'below', 'Widget', '1,248');
    const pilled = labelRect(0, 0, true, 'below', 'Widget', '1,248', 22);

    // The pill hangs below and to the right of the body, over the first line of a name that is centred below it.
    expect(plain.y0).toBeLessThan(bodyBox(0, 0, true, 22).y1);
    expect(pilled.y0).toBeGreaterThanOrEqual(bodyBox(0, 0, true, 22).y1);
    expect(pilled.y1 - plain.y1).toBe(pilled.y0 - plain.y0);
  });

  it('is where it was beside the node, whatever its pill', () => {
    expect(labelRect(0, 0, false, 'right', 'Widget', undefined, 5)).toEqual(
      labelRect(0, 0, false, 'right', 'Widget', undefined),
    );
    expect(labelRect(0, 0, false, 'above', 'Widget', undefined, 5)).toEqual(
      labelRect(0, 0, false, 'above', 'Widget', undefined),
    );
  });
});
