// Which rows of a long list are mounted, when the rows are not one height. A list of changes holds rows of a line, of three lines and of
// four, and a gap whose words wrap at the width of the pane, so the table's windowing (`useVirtualRows`, one height for every row) does not
// fit: this is the same engine (TanStack Virtual through the kit's snapshot adapter, and the table's stepped range) asked to measure each row
// it mounts instead of being told one height. Two things are added to it:
//
//   - the day header that governs the first row in view is always mounted, so that it can stick to the top of the list while its day
//     scrolls (a header is `position: sticky` in the normal flow of the mounted rows; the rows between it and the window are one spacer);
//   - a box that has no size (a list in a hidden tab, a document with no layout) is not a measure: the row keeps the height it had.
//
// A short list is not windowed at all: every row is mounted, in the normal flow, and the hook does nothing.
import { useMemo } from 'react';
import {
  measureElement as measuredSize,
  observeElementRect,
  type Range,
} from '@tanstack/react-virtual';
import { createStepRangeExtractor } from '../../table/useVirtualRows';
import { useVirtualizerSnapshot } from '../../table/useVirtualizerSnapshot';

/** Entries (day headers and rows) above which the list mounts a window of them and no longer all of them. */
export const WINDOW_FROM = 300;

/** Rows mounted beyond the viewport on each side, and the step the window moves in (the table's values). */
const OVERSCAN = 8;
const STEP = 4;

/** The height of the list until it has one: more than a list shows, so that no row that may be in view is left out. */
const VIEWPORT_FALLBACK = 480;

/** One mounted entry: its place among the entries, its distance from the top of the list and its height, in px. */
export type WindowedRow = { readonly index: number; readonly start: number; readonly size: number };

/**
 * The window of the stepped extractor with the header of the first visible entry added in front of it when it lies above it. The result
 * is the same array while neither the window nor the header changes, which is what keeps the adapter's snapshot, and so React, from
 * rendering for every row the viewport crosses.
 */
export function createPinnedExtractor(
  headerOf: readonly number[],
  step: number = STEP,
): (range: Range) => number[] {
  const stepped = createStepRangeExtractor(step);
  let window: readonly number[] | undefined;
  let pinned = -1;
  let result: number[] = [];
  return (range) => {
    const indexes = stepped(range);
    const header = headerOf[range.startIndex] ?? -1;
    if (indexes !== window || header !== pinned) {
      window = indexes;
      pinned = header;
      result =
        header >= 0 && indexes.length > 0 && header < (indexes[0] ?? 0)
          ? [header, ...indexes]
          : indexes;
    }

    return result;
  };
}

type WindowedInput = {
  /** Entries in the list. */
  readonly count: number;
  /** Whether to window: false mounts every entry, and the hook returns nothing to draw. */
  readonly enabled: boolean;
  /** The element that scrolls. Read on every commit, so a ref works. */
  readonly getScrollElement: () => Element | null;
  /** What an entry is, in px, until it has been measured. */
  readonly estimateSize: (index: number) => number;
  /** Names an entry among the others, stably: a measured height follows its entry when entries come and go before it. */
  readonly getItemKey: (index: number) => string;
  /** The place of the header that governs each entry, by entry; -1 for none. */
  readonly headerOf: readonly number[];
  /** What the sticky header covers at the top of the list, in px: where a row that is scrolled to must stop below it. */
  readonly headerHeight: number;
  /** Rows mounted beyond the viewport on each side, and the step the window moves in. A list with a budget of mounted rows asks for fewer. */
  readonly overscan?: number | undefined;
  readonly step?: number | undefined;
};

export type WindowedRows = {
  /** The mounted entries in order. The same array while the window is the same. */
  readonly items: readonly WindowedRow[];
  /** The height of all entries, in px. */
  readonly totalSize: number;
  /** The ref of a mounted entry's element: it reports the entry's height. The element carries its place in `data-index`. */
  readonly measure: (element: Element | null) => void;
  readonly scrollToIndex: (
    index: number,
    options?: { readonly align?: 'start' | 'center' | 'end' | 'auto' },
  ) => void;
};

export function useWindowedRows({
  count,
  enabled,
  getScrollElement,
  estimateSize,
  getItemKey,
  headerOf,
  headerHeight,
  overscan = OVERSCAN,
  step = STEP,
}: WindowedInput): WindowedRows {
  const rangeExtractor = useMemo(() => createPinnedExtractor(headerOf, step), [headerOf, step]);
  const virtualizer = useVirtualizerSnapshot<Element, Element>({
    count: enabled ? count : 0,
    getScrollElement,
    estimateSize,
    getItemKey,
    overscan,
    rangeExtractor,
    scrollPaddingStart: headerHeight,
    // A list with no height yet (no layout, or not shown) is read as one that shows a screenful, as the picker's list is.
    observeElementRect: (instance, report) =>
      observeElementRect(instance, (rect) => {
        report(rect.height > 0 ? rect : { ...rect, height: VIEWPORT_FALLBACK });
      }),
    measureElement: (element, entry, instance) => {
      const size = measuredSize(element, entry, instance);
      if (size > 0) {
        return size;
      }

      const index = instance.indexFromElement(element);
      return instance.measurementsCache[index]?.size ?? estimateSize(index);
    },
  });
  return {
    items: virtualizer.virtualItems,
    totalSize: virtualizer.totalSize,
    measure: virtualizer.measureElement,
    scrollToIndex: virtualizer.scrollToIndex,
  };
}
