// The arithmetic of the strip of sources: how wide a chip is, and whether the chips fit the box they are in. Pure functions: the strip's component measures text and reads the box, and these decide.
import { describe, expect, it } from 'vitest';
import {
  CHIP_CHROME,
  CHIP_GAP,
  CHIP_MAX,
  GLYPH_WIDTH,
  HYSTERESIS,
  MARK_WIDTH,
  chipWidth,
  nextMode,
  rowWidth,
} from './fit';

describe('chipWidth', () => {
  it('is the width of its text and what the chip draws round it: the swatch, the edge and the inset', () => {
    expect(chipWidth(100, false)).toBe(100 + CHIP_CHROME);
  });

  it('is wider by a glyph and its gap for a source that has a state to show', () => {
    expect(chipWidth(100, true)).toBe(100 + CHIP_CHROME + MARK_WIDTH);
  });

  it('is wider by a glyph and its gap for a source that draws one, and by both for a source that has a state and a glyph; it still stops at the cap', () => {
    expect(chipWidth(100, false, true)).toBe(100 + CHIP_CHROME + GLYPH_WIDTH);
    expect(chipWidth(100, true, true)).toBe(100 + CHIP_CHROME + MARK_WIDTH + GLYPH_WIDTH);
    expect(chipWidth(10_000, false, true)).toBe(CHIP_MAX);
  });

  it('stops at the cap, whatever the text: a chip gives way with an ellipsis and never takes the row', () => {
    expect(chipWidth(10_000, false)).toBe(CHIP_MAX);
    expect(chipWidth(10_000, true)).toBe(CHIP_MAX);
    expect(chipWidth(CHIP_MAX - CHIP_CHROME, false)).toBe(CHIP_MAX);
  });
});

describe('rowWidth', () => {
  it('is the chips and the gap between each two of them', () => {
    expect(rowWidth([])).toBe(0);
    expect(rowWidth([100])).toBe(100);
    expect(rowWidth([100, 50, 70])).toBe(220 + 2 * CHIP_GAP);
  });
});

describe('nextMode', () => {
  it('shows the chips while they all fit, to the pixel', () => {
    expect(nextMode('chips', 300, 300)).toBe('chips');
    expect(nextMode('chips', 301, 300)).toBe('summary');
  });

  it('goes back to the chips only when they fit with 24 px to spare, so that a box on the edge of fitting does not flip between the two', () => {
    expect(HYSTERESIS).toBe(24);
    expect(nextMode('summary', 300, 300)).toBe('summary');
    expect(nextMode('summary', 300, 323)).toBe('summary');
    expect(nextMode('summary', 300, 324)).toBe('chips');
  });

  it('keeps the mode it has while the box has no width yet: nothing was measured', () => {
    expect(nextMode('chips', 300, 0)).toBe('chips');
    expect(nextMode('summary', 300, 0)).toBe('summary');
  });
});
