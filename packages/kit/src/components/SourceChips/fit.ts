// The arithmetic of the strip of sources: how wide a chip is and whether the chips fit the box. The strip's component measures the text of a chip and reads the width of the box; these decide. The numbers are the
// chip's own (SourceChips.module.css): a 1 px edge and an 8 px inset on each side, an 8 px swatch and the 4 px between it and the text, for a source with a visual a 16 px glyph and 4 px, and for a source with a state a 16 px glyph and 4 px.

/** What a chip draws round its text, in px: the edge, the inset on both sides, the swatch and its gap. */
export const CHIP_CHROME = 30;
/** What the glyph of a state adds to a chip: the glyph and its gap. */
export const MARK_WIDTH = 20;
/** What the glyph of a source's visual adds to a chip: the glyph and its gap. */
export const GLYPH_WIDTH = 20;
/** The space between two chips. */
export const CHIP_GAP = 4;
/** The most a chip is wide, whatever its text: the mock's `max-width: 240px`. A longer text is cut with an ellipsis. */
export const CHIP_MAX = 240;
/** The chips come back only when they fit with this much to spare, so a box on the edge of fitting does not flip between the chips and the summary. */
export const HYSTERESIS = 24;

export type Mode = 'chips' | 'summary';

/** How wide a chip is for a text `text` px wide, with the glyph of a state (`marked`) and the glyph of a visual (`glyphed`). */
export function chipWidth(text: number, marked: boolean, glyphed = false): number {
  return Math.min(
    CHIP_MAX,
    text + CHIP_CHROME + (marked ? MARK_WIDTH : 0) + (glyphed ? GLYPH_WIDTH : 0),
  );
}

/** How wide a row of chips is. */
export function rowWidth(widths: readonly number[]): number {
  return widths.reduce((sum, width) => sum + width, 0) + Math.max(0, widths.length - 1) * CHIP_GAP;
}

/** What the strip shows next: the chips while they fit, the summary when they do not, and the chips again only with the hysteresis to spare. A box with no width has not been measured: the mode stays. */
export function nextMode(mode: Mode, total: number, width: number): Mode {
  if (width <= 0) {
    return mode;
  }

  return total + (mode === 'chips' ? 0 : HYSTERESIS) <= width ? 'chips' : 'summary';
}
