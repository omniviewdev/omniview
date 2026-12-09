import { describe, expect, it } from 'vitest';
import { bodyBox, labelRect } from './geometry';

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
    expect(labelRect(0, 0, false, 'right', 'Widget', undefined, 5)).toEqual(labelRect(0, 0, false, 'right', 'Widget', undefined));
    expect(labelRect(0, 0, false, 'above', 'Widget', undefined, 5)).toEqual(labelRect(0, 0, false, 'above', 'Widget', undefined));
  });
});
