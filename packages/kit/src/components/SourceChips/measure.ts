// The width of a text, from a canvas: the strip of sources needs it for each chip before the chips are drawn (a strip that shows the summary draws none), and a width is measured once for a font and a text.

/** The part of a canvas 2D context the strip uses. */
export type Measuring = {
  font: string;
  measureText: (text: string) => { readonly width: number };
};

/** Pixels a character, for the strip that has no canvas (a test, an engine without one): wider than most faces, so that it errs towards the summary. */
const ESTIMATE = 7;
/** A cache that may grow without bound is a leak; names repeat, so a few thousand entries is a long memory. */
const REMEMBERED = 4096;

/** What each canvas has measured: a width is the canvas's, and a canvas that is a different object (another document, a stand-in) measures again. */
const remembered = new WeakMap<Measuring, Map<string, number>>();

/** A 2D context to measure with, or null where there is none. */
export function canvasContext(document: Document): Measuring | null {
  return document.createElement('canvas').getContext('2d');
}

/** The width of `text` in `font` (a CSS font), in whole pixels, rounded up so that a chip is never one pixel too narrow. */
export function measureText(context: Measuring | null, font: string, text: string): number {
  if (context === null) {
    return text.length * ESTIMATE;
  }

  let widths = remembered.get(context);
  if (widths === undefined) {
    widths = new Map();
    remembered.set(context, widths);
  }

  const key = `${font}\u0000${text}`;
  let width = widths.get(key);
  if (width === undefined) {
    if (context.font !== font) {
      context.font = font;
    }

    width = Math.ceil(context.measureText(text).width);
    if (widths.size >= REMEMBERED) {
      widths.clear();
    }

    widths.set(key, width);
  }

  return width;
}
