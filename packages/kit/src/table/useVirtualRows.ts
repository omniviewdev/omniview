// The windowing engine of the table: which of N fixed-height rows are mounted. It is the carried adapter (useVirtualizerSnapshot, T-05)
// plus the old table's range extractor (T-02) behind the small API the inventory proposed:
//
//   useVirtualRows({ count, getScrollElement, rowHeight, overscan, rangeStep }) -> { items, totalSize, measure, scrollToIndex }
//
// The window is not rebuilt for every row the viewport crosses: it keeps the same mounted range while the viewport moves inside the
// overscan and moves in steps of `rangeStep` rows, so React renders a new window once per step, not once per row (lib #121; the old
// team measured a step of 2 at +16.7% p99 and a step of 8 at +11.2% p95 against 4, `docs/ui-next/optimisations.md` 1.3). The items array
// keeps its identity while the window is the same, which is what keeps the snapshot, and the rows keyed by index, from rendering.
import type { Range } from '@tanstack/react-virtual';
import { useCallback, useLayoutEffect, useMemo, useRef } from 'react';
import { useVirtualizerSnapshot } from './useVirtualizerSnapshot';

/** One mounted row: its position among the rows and its distance from the top of the body, in px. */
export type VirtualRow = { readonly index: number; readonly start: number };

export type VirtualRowsOptions = {
  readonly count: number;
  /** The element that scrolls. Read on every commit, so a ref works. */
  readonly getScrollElement: () => Element | null;
  /** The one height of every row, in px. A new value rebuilds the offsets. */
  readonly rowHeight: number;
  /** Rows mounted beyond the viewport on each side, before the step rounds the window outwards. */
  readonly overscan: number;
  /** The window moves in steps of this many rows. Default: 4, or half the overscan when that is less. 1 moves it for every row. */
  readonly rangeStep?: number | undefined;
  /** Cover fast reversals and paired scroll events within a bounded moving window. */
  readonly anticipate?: boolean;
};

export type VirtualRows = {
  /** The mounted rows in order. The same array while the window is the same. */
  readonly items: readonly VirtualRow[];
  /** The height of all rows, in px: the height the body must have. */
  readonly totalSize: number;
  /** Drop what is known of the row geometry and measure again, after the row height changed from outside. */
  readonly measure: () => void;
  readonly scrollToIndex: (
    index: number,
    options?: { readonly align?: 'start' | 'center' | 'end' | 'auto' },
  ) => void;
};

/** The largest step the old table found best, in rows. */
export const DEFAULT_RANGE_STEP = 4;

/**
 * An extractor that rounds the window outwards to whole steps and returns the same array while the rounded window is the same.
 * Exported for the table's tests; the hook builds it.
 */
export function createStepRangeExtractor(
  step: number,
  anticipate = false,
): (range: Range) => number[] {
  let previous: Range | undefined;
  let lastStride = 0;
  let start = -1;
  let end = -1;
  let indices: number[] = [];
  return (range) => {
    // WebKit can scroll twice before delivering a single event. Keep the last stride
    // behind for a reversal, and allow for a pair of steps ahead during fast motion.
    let before = range.overscan;
    let after = range.overscan;
    let stride = 0;
    if (anticipate) {
      stride = previous?.count === range.count ? range.startIndex - previous.startIndex : 0;
      const viewport = range.endIndex - range.startIndex + 1;
      const distance = Math.abs(stride);
      if (distance > step / 2 && distance <= 2 * viewport) {
        // Estimate one step from consecutive events, even if one delivered a pair.
        const continuing = lastStride * stride > 0;
        const speed = continuing ? Math.min(distance, Math.abs(lastStride)) : distance;
        const lead = Math.min(
          2 * viewport,
          Math.max(distance, speed + Math.max(range.overscan, speed + step)),
        );
        const remaining = stride > 0 ? range.count - 1 - range.endIndex : range.startIndex;
        // Reuse the part of the prediction beyond the data for a bounce. During
        // braking keep already mounted rows for one event, but never fetch more behind.
        const retained = stride > 0 ? range.startIndex - start : end - range.endIndex;
        const braking = continuing && distance < Math.abs(lastStride);
        const base = Math.max(range.overscan, Math.min(viewport, speed));
        const reverse = braking ? Math.min(retained, Math.abs(lastStride), 2 * viewport) : base;
        const trail = Math.max(reverse, Math.min(lead, base + Math.max(0, lead - remaining)));
        before = stride > 0 ? trail : lead;
        after = stride > 0 ? lead : trail;
      }

      lastStride = stride;
      previous = range;
    }

    const first = range.startIndex - before;
    const last = range.endIndex + after;
    let nextStart: number;
    let nextEnd: number;
    if (anticipate && Math.abs(stride) <= step && start !== -1) {
      // Rounding both edges separately can change the window twice per step.
      // Spend the same maximum rounding allowance ahead of the reader instead.
      const slack = 2 * (step - 1);
      if (
        start <= Math.max(0, first) &&
        end >= Math.min(range.count - 1, last) &&
        end < range.count &&
        end - start <= last - first + slack
      ) {
        return indices;
      }

      nextStart = Math.max(0, first - (stride < 0 ? slack : 0));
      nextEnd = Math.min(range.count - 1, last + (stride > 0 ? slack : 0));
    } else {
      nextStart = Math.max(0, Math.floor(first / step) * step);
      nextEnd = Math.min(range.count - 1, Math.ceil((last + 1) / step) * step - 1);
    }

    if (start !== nextStart || end !== nextEnd) {
      start = nextStart;
      end = nextEnd;
      indices = Array.from({ length: Math.max(0, end - start + 1) }, (_, index) => start + index);
    }

    return indices;
  };
}

export function useVirtualRows({
  count,
  getScrollElement,
  rowHeight,
  overscan,
  rangeStep,
  anticipate,
}: VirtualRowsOptions): VirtualRows {
  const step = rangeStep ?? Math.min(DEFAULT_RANGE_STEP, Math.floor(overscan / 2));
  const rangeExtractor = useMemo(
    () => (step > 1 ? createStepRangeExtractor(step, anticipate) : undefined),
    [step, anticipate],
  );
  const estimateSize = useCallback(() => rowHeight, [rowHeight]);
  // A resize is read in the next frame: React renders a new window at once, and a render inside the observer's own callback changes what it
  // observes, which WebKit reports as "ResizeObserver loop completed with undelivered notifications".
  const virtualizer = useVirtualizerSnapshot<Element, Element>({
    count,
    getScrollElement,
    estimateSize,
    overscan,
    useAnimationFrameWithResizeObserver: true,
    ...(rangeExtractor === undefined ? {} : { rangeExtractor }),
  });
  const { measure } = virtualizer;
  const previousHeight = useRef(rowHeight);
  useLayoutEffect(() => {
    if (previousHeight.current === rowHeight) {
      return;
    }

    previousHeight.current = rowHeight;
    // Offsets are cached by row; a new height from outside (density, text size) invalidates them all.
    measure();
  }, [rowHeight, measure]);
  return {
    items: virtualizer.virtualItems,
    totalSize: virtualizer.totalSize,
    measure,
    scrollToIndex: virtualizer.scrollToIndex,
  };
}
