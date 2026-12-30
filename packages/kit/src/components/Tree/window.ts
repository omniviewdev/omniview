/** How many rows beyond the edge of the view are drawn on each side, so a scroll or an arrow key lands on a row that is already there. */
export const OVERSCAN = 8;

/** The rows to draw: from `start` (inclusive) to `end` (exclusive). */
export type RowRange = { readonly start: number; readonly end: number };

/** The first row that is at least partly in view. */
export function topRowOf(scrollTop: number, rowHeight: number): number {
  return Math.floor(scrollTop / rowHeight);
}

/** The rows to draw for a view that starts at row `topRow` and holds `inView` rows (a partly shown row counts): those, and `OVERSCAN` more on each side. */
export function rangeOf(total: number, topRow: number, inView: number): RowRange {
  return {
    start: Math.max(0, topRow - OVERSCAN),
    end: Math.min(total, topRow + inView + OVERSCAN),
  };
}

/** The `scrollTop` that shows row `index` whole with the least movement: the one given when it is whole already. */
export function scrollFor(
  index: number,
  rowHeight: number,
  scrollTop: number,
  viewport: number,
): number {
  const top = index * rowHeight;
  if (top < scrollTop) {
    return top;
  }

  const bottom = top + rowHeight;
  return bottom > scrollTop + viewport ? bottom - viewport : scrollTop;
}
