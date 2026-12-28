// The windowing maths of the log list: which of N rows are mounted (HLT-1, MNR-L1; register T-01, T-02).
//
// Provenance: the window of the old table's range extractor (T-02, lib #121: the mounted range is the viewport plus the overscan, rounded outwards to steps
// of four rows, so React renders a new window once per step and not once per row; a step of 2 measured +16.7% p99 and of 8 +11.2% p95 against 4,
// docs/ui-next/optimisations.md 1.3), which the kit carries for its table in table/useVirtualRows.ts on top of TanStack Virtual. The log list does not use
// TanStack Virtual: its rows are all one height, so the window is arithmetic, O(1) whatever the count, with nothing to rebuild when the count changes
// at the rate of a stream. A wrapped list, whose rows are not one height (D11), finds the rows in its height index (heightIndex.ts, O(log n)) and counts the overscan in px, as many px as the same number of rows would be at the density's height:
// a row of a wrapped list may be 924 px, and ten of them above the view and ten below it are twenty bodies of thousands of characters mounted for nothing (`windowOfPx`).
export type WindowInput = {
  /** Rows in the list. */
  readonly count: number;
  /** The one height of a row, in px. */
  readonly rowHeight: number;
  /** The height of the area the rows scroll in, in px. */
  readonly viewport: number;
  /** How far the rows have scrolled, in px. */
  readonly scrollTop: number;
  /** Rows mounted beyond the viewport on each side, before the step rounds the window outwards. */
  readonly overscan: number;
  /** The window moves in steps of this many rows: 1 moves it for every row. */
  readonly step: number;
};

/** The rows mounted: from `start` up to, and not including, `end`. */
export type RowWindow = { readonly start: number; readonly end: number };

/** The viewport ends at its bottom edge: the row that begins there is not in view, so the last row in view is the one that has the px just above it, in px. */
export const BOTTOM_EDGE = 1e-6;

/** The rows `[start, end)` to mount for the viewport at `scrollTop`. */
export function windowOf({
  count,
  rowHeight,
  viewport,
  scrollTop,
  overscan,
  step,
}: WindowInput): RowWindow {
  if (count <= 0) {
    return { start: 0, end: 0 };
  }

  const top = Math.max(0, scrollTop);
  const first = Math.min(Math.floor(top / rowHeight), count - 1);
  const last = Math.min(Math.max(Math.ceil((top + viewport) / rowHeight) - 1, first), count - 1);
  return {
    start: Math.max(0, Math.floor((first - overscan) / step) * step),
    end: Math.min(count, Math.ceil((last + 1 + overscan) / step) * step),
  };
}

export type PxWindowInput = {
  /** Rows in the list. */
  readonly count: number;
  /** The row that holds the offset `px` (the row's top at or before it): the first row for an offset before the rows, the last for one past them. */
  readonly rowAt: (px: number) => number;
  /** The height of the area the rows scroll in, in px. */
  readonly viewport: number;
  /** How far the rows have scrolled, in px. */
  readonly scrollTop: number;
  /** Px mounted beyond the viewport on each side, before the step rounds the window outwards. */
  readonly overscan: number;
  /** The window moves in steps of this many px: each edge of the mounted px is rounded outwards to a whole number of them. */
  readonly step: number;
};

/**
 * The rows `[start, end)` to mount when the rows are not one height: those that hold the px from `overscan` above the viewport to `overscan` below it, each edge rounded outwards to whole steps of px as `windowOf` rounds its rows (the window changes once per step
 * of scrolling, and not for every px). A row is mounted whole when any of it is in that range, so a row taller than the overscan is one row at each edge, whatever it is tall.
 */
export function windowOfPx({
  count,
  rowAt,
  viewport,
  scrollTop,
  overscan,
  step,
}: PxWindowInput): RowWindow {
  if (count <= 0) {
    return { start: 0, end: 0 };
  }

  const top = Math.max(0, scrollTop);
  const low = Math.floor(Math.max(0, top - overscan) / step) * step;
  const high = Math.ceil((top + viewport + overscan) / step) * step;
  return { start: rowAt(low), end: Math.min(count, rowAt(high - BOTTOM_EDGE) + 1) };
}
