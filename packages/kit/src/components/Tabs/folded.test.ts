import { describe, expect, it } from 'vitest';
import { folded, leastWidth, MORE, wholeWidth } from './folded';

const FIVE = [80, 100, 90, 60, 70];
const WHOLE = 400 + 4 * 4;

describe('the tabs that a strip folds', () => {
  it('are none where all fit, to the pixel', () => {
    expect(wholeWidth(FIVE, 4)).toBe(WHOLE);
    expect(folded(FIVE, 4, 0, WHOLE)).toEqual([]);
    expect(folded(FIVE, 4, 0, WHOLE - 1)).not.toEqual([]);
  });

  it('are the last ones, and one that comes after a folded one never shows out of its order', () => {
    // 80 + 100 + 4 with the button; the third would need 94 more, the fourth 64.
    expect(folded(FIVE, 4, 0, 80 + MORE + 104 + 70)).toEqual([2, 3, 4]);
  });

  it('are never the selected one, wherever it stands and however little room there is', () => {
    for (const selected of FIVE.keys()) {
      for (const room of [1, leastWidth(FIVE, 4, selected), 250, 350, WHOLE - 1]) {
        const out = folded(FIVE, 4, selected, room);
        expect(out).not.toContain(selected);
        const shown = FIVE.flatMap((width, index) => (out.includes(index) ? [] : [width]));
        if (room >= leastWidth(FIVE, 4, selected)) {
          expect(wholeWidth(shown, 4) + MORE).toBeLessThanOrEqual(room);
        }
      }
    }
  });

  it('leave a strip of one tab alone', () => {
    expect(leastWidth([80], 4, 0)).toBe(80);
    expect(folded([80], 4, 0, 10)).toEqual([]);
  });
});
