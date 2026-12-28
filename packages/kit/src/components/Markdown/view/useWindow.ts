// Which groups of a long document are mounted. The engine is the kit's (TanStack Virtual through the snapshot adapter, as in the timeline):
// every group is measured, and a group above the view that turns out higher or lower than was thought moves the scroll position by as much,
// in the same frame. What is added here is that the element that scrolls is not this part's (`scroller.ts`), and that a group which holds the
// focus stays mounted wherever the view goes.
import {
  measureElement as measuredSize,
  type Range,
  type Virtualizer,
} from '@tanstack/react-virtual';
import { startTransition, useEffect, useState, type RefObject } from 'react';
import { createStepRangeExtractor } from '../../../table/useVirtualRows';
import { useVirtualizerSnapshot } from '../../../table/useVirtualizerSnapshot';
import type { Group, Snapshot } from '../engine/document';
import { offsetIn, scrollerOf, scrollTarget, viewSize } from './scroller';

/** Groups above which a document is windowed: about 30 KB of text. A shorter one is mounted whole, so that the browser's own search finds all of it. */
export const WINDOW_FROM = 16;
/** The view until it has a size: more than a page shows. */
const FALLBACK = 1000;
/** Without an event for this long, the scrolling has ended. */
const SETTLED = 150;

/** The height that the first screen of a shorter document mounts. */
const FIRST_SCREEN = 1200;

function groupsOfScreen(groups: readonly Group[]): number {
  let height = 0;
  for (const [at, group] of groups.entries()) {
    height += group.height;
    if (height >= FIRST_SCREEN) {
      return at + 1;
    }
  }

  return groups.length;
}

/**
 * How many groups of a document that is not windowed are mounted. The ones past the first screen follow in a render that gives way to
 * whatever else the page has to do, so the first screen does not wait for them.
 */
export function useArrival({ text, groups }: Snapshot): number {
  const [arrived, arrive] = useState(-1);
  const first = groupsOfScreen(groups);
  const waits = first < groups.length && arrived !== text;
  useEffect(() => {
    if (waits) {
      startTransition(() => {
        arrive(text);
      });
    }
  }, [waits, text]);
  return waits ? first : groups.length;
}

type Engine = Virtualizer<Element, Element>;

/** The engine of one document, and what it is asked beside the window itself. */
class Controls {
  /** The group that has the focus. */
  held = -1;

  readonly #root: RefObject<HTMLElement | null>;
  readonly #range = createStepRangeExtractor(1);
  #window: readonly number[] = [];
  #pinned = -1;
  #answer: number[] = [];
  #engine: Engine | undefined;
  #scroller: Element | null = null;
  #look: (() => void) | undefined;

  constructor(root: RefObject<HTMLElement | null>) {
    this.#root = root;
  }

  readonly scroller = (): Element | null => {
    const root = this.#root.current;
    if (root === null || !root.isConnected) {
      return null;
    }

    if (this.#scroller?.contains(root) !== true) {
      this.#scroller = scrollerOf(root);
    }

    return this.#scroller;
  };

  /** Keeps the group that has the focus mounted, or none. */
  readonly hold = (group: number) => {
    this.held = group;
  };

  /** Reads the position again, after something that is no scrolling. */
  readonly look = () => {
    this.#look?.();
  };

  startOf(index: number): number {
    return this.#engine?.measurementsCache[index]?.start ?? 0;
  }

  readonly watchOffset = (
    engine: Engine,
    report: (offset: number, isScrolling: boolean) => void,
  ) => {
    const scroller = engine.scrollElement;
    const root = this.#root.current;
    this.#engine = engine;
    if (scroller === null || root === null) {
      return undefined;
    }

    let timer: ReturnType<typeof setTimeout> | undefined;
    const look = () => {
      report(offsetIn(scroller, root), false);
    };

    const scrolled = () => {
      report(offsetIn(scroller, root), true);
      clearTimeout(timer);
      timer = setTimeout(look, SETTLED);
    };

    const target = scrollTarget(scroller);
    this.#look = look;
    look();
    target.addEventListener('scroll', scrolled, { passive: true });
    return () => {
      clearTimeout(timer);
      this.#look = undefined;
      target.removeEventListener('scroll', scrolled);
    };
  };

  readonly watchSize = (
    engine: Engine,
    report: (size: { width: number; height: number }) => void,
  ) => {
    const scroller = engine.scrollElement;
    if (scroller === null) {
      return undefined;
    }

    // A tab that is hidden has no size, and is no reason to forget what was mounted in it.
    const measure = () => {
      const size = viewSize(scroller);
      report(size.height > 0 ? size : { ...size, height: FALLBACK });
    };

    measure();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver(measure);
    observer.observe(scroller);
    return () => {
      observer.disconnect();
    };
  };

  readonly scrollTo = (
    offset: number,
    { adjustments = 0 }: { readonly adjustments?: number | undefined },
    engine: Engine,
  ) => {
    const scroller = engine.scrollElement;
    const root = this.#root.current;
    if (scroller !== null && root !== null) {
      scroller.scrollTop += offset + adjustments - offsetIn(scroller, root);
    }
  };

  readonly extract = (range: Range): number[] => {
    const window = this.#range(range);
    const pinned = this.held < range.count && !window.includes(this.held) ? this.held : -1;
    // The same array for the same window: that is what keeps a scroll within it from rendering.
    if (window !== this.#window || pinned !== this.#pinned) {
      this.#window = window;
      this.#pinned = pinned;
      this.#answer =
        pinned < 0 ? window : pinned < (window[0] ?? 0) ? [pinned, ...window] : [...window, pinned];
    }

    return this.#answer;
  };
}

export function useWindow(root: RefObject<HTMLElement | null>, groups: readonly Group[]) {
  const [controls] = useState(() => new Controls(root));
  const enabled = groups.length > WINDOW_FROM;
  const estimateSize = (index: number) => groups[index]?.height ?? 0;
  const { virtualItems, totalSize, measureElement } = useVirtualizerSnapshot<Element, Element>({
    count: enabled ? groups.length : 0,
    // Without a window there is nothing to watch, and to ask for a size costs a layout.
    getScrollElement: enabled ? controls.scroller : () => null,
    estimateSize,
    getItemKey: (index) => groups[index]?.id ?? index,
    overscan: 1,
    // As in the table: a render inside the observer's callback changes what it observes, which WebKit reports as an error of the page. A
    // group is measured when it is mounted, in the same frame, so only a later change of its height waits.
    useAnimationFrameWithResizeObserver: true,
    initialRect: { width: 0, height: FALLBACK },
    rangeExtractor: controls.extract,
    observeElementOffset: controls.watchOffset,
    observeElementRect: controls.watchSize,
    scrollToFn: controls.scrollTo,
    measureElement: (element, entry, engine) =>
      measuredSize(element, entry, engine) ||
      (engine.measurementsCache[engine.indexFromElement(element)]?.size ?? FALLBACK),
  });
  return { controls, enabled, items: virtualItems, totalSize, measure: measureElement };
}

export type { Controls };
