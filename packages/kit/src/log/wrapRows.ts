// The arithmetic of a wrapped row (LOGS-MS D11, MNR-L1: computed heights for monospace text, measured only for the rows that hold characters of another width).
//
// A log line is monospace text that breaks anywhere, so the rows it takes are its characters over the columns of the message cell, and the height of those rows is the density's row for
// the first and a line of text for each after it. The list measures a character cell and the width of the message cell once (and again when the font, the zoom or the width change),
// and nothing here reads the DOM. The list also imposes what this computes: the text is drawn in a block that is exactly `columns` cells wide, so that the browser breaks the line where
// this arithmetic says it does, whatever rounding its layout does to a width.

/** A line shows this many visual rows at most until its reader expands it (D11). */
export const WRAP_MAX_ROWS = 50;

/**
 * The most px of rows a wrapped list holds. The cap of 50 rows alone allows 100,000 lines x (24 + 49 x 18 + 18) = 92,400,000 px, which is more than an engine can lay out (Chromium and WebKit stop at
 * 33,554,428 px, Gecko at 17,895,697), and above 2^24 = 16,777,216 px a float of a scroll offset no longer keeps every whole pixel. Under this bound the content is a height that every engine scrolls to the pixel; when
 * the rows would pass it, a line that is cut shows fewer rows (the largest cap under which they fit, chosen at every build of the rows: `WrapLayout.rebuild`), and an expansion that would pass it is refused.
 */
export const WRAP_MAX_HEIGHT = 16_000_000;

/** What a character of one cell is not: anything but the printable ASCII. */
const NOT_ONE_CELL = /[^\x20-\x7e]/;

/**
 * Whether every character of `text` is one cell wide in a monospace face. The printable ASCII is, and nothing else is trusted: a tab goes to the next stop, a wide character (CJK, an emoji) is two cells, a
 * combining mark or a joiner is none, a control character may be drawn as a glyph, and a character beyond ASCII may come from a face that is not the monospace one. The rows of such a line are said by the DOM.
 */
export function everyCharacterIsOneCell(text: string): boolean {
  return !NOT_ONE_CELL.test(text);
}

/** A width that is a whole number of cells by this many cells of rounding is that number: the layout rounds a width to a 64th of a px. */
const COLUMN_EPSILON = 1e-6;

/** The whole character cells that fit in `width` px, at least one; none while the list has not measured a width or a cell. */
export function columnsOf(width: number, cellWidth: number): number {
  if (!(width > 0) || !(cellWidth > 0)) {
    return 0;
  }

  return Math.max(1, Math.floor(width / cellWidth + COLUMN_EPSILON));
}

/** The visual rows `cells` characters take at `columns` columns, breaking anywhere: at least one, and one while there is no column to break at. */
export function visualRows(cells: number, columns: number): number {
  return columns <= 0 ? 1 : Math.max(1, Math.ceil(cells / columns));
}

/** What a row's height is made of: the density's row and a line of the message, in px. */
export type RowMetrics = { readonly rowHeight: number; readonly lineHeight: number };

/** The height of a row of `rows` rows of text, with one line more for the control of a line that is cut. The first row of text sits in the density's row, and each row after it adds a line. */
export function wrappedHeight(rows: number, control: boolean, metrics: RowMetrics): number {
  return metrics.rowHeight + (rows - 1) * metrics.lineHeight + (control ? metrics.lineHeight : 0);
}
