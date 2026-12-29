import { useLayoutEffect, useReducer, useState, useSyncExternalStore, type RefObject } from 'react';

/** The height of an element in whole pixels: what a row is, read from the probe. */
export const heightOf = (element: Element): number =>
  Math.round(element.getBoundingClientRect().height);

/** The width of an element's content box, scrollbar excluded: what the columns have to share. */
export const widthOf = (element: Element): number => element.clientWidth;

/** The height of an element's content box, scrollbar excluded: what a scroll region shows. */
export const viewHeightOf = (element: Element): number => element.clientHeight;

/** A measured value as a store React listens to. */
type Measure = {
  readonly get: () => number;
  /** Keeps `next`; true when it is another than the one held. 0 is not a measure. */
  readonly keep: (next: number) => boolean;
  /** Says that the value changed, once React listens. */
  readonly tell: () => void;
  readonly subscribe: (listener: () => void) => () => void;
};

function measureOf(fallback: number): Measure {
  let value = fallback;
  let told: (() => void) | undefined;
  return {
    get: () => value,
    keep: (next) => {
      if (next <= 0 || next === value) {
        return false;
      }

      value = next;
      return true;
    },
    tell: () => told?.(),
    subscribe: (listener) => {
      told = listener;
      return () => {
        told = undefined;
      };
    },
  };
}

// One observer for every measure on the page: what changes together is told in one callback, and so rendered once, however many
// measures and tables there are. None while nothing is measured.
let observer: ResizeObserver | undefined;
const followed = new Map<Element, Set<() => boolean>>();

function readAll(): boolean {
  let changed = false;
  for (const reads of followed.values()) {
    for (const each of reads) {
      changed = each() || changed;
    }
  }
  return changed;
}

/** Calls `read` whenever `element` changes its size, until the answer is called. */
function follow(element: Element, read: () => boolean): () => void {
  // Every measure is read, not only those of the elements that are named: layout is done and nothing is written between the reads, so
  // each costs a property, and a measure of an element that changes in the same step is told now, in this one render.
  // That render may bring a scrollbar, which takes room from what was just read: then all are read once more after it, before the paint.
  observer ??= new ResizeObserver(() => {
    if (readAll()) {
      queueMicrotask(readAll);
    }
  });
  const reads = followed.get(element) ?? new Set();
  if (reads.size === 0) {
    followed.set(element, reads);
    observer.observe(element);
  }

  reads.add(read);
  return () => {
    reads.delete(read);
    if (reads.size > 0) {
      return;
    }

    followed.delete(element);
    observer?.unobserve(element);
    if (followed.size === 0) {
      observer?.disconnect();
      observer = undefined;
    }
  };
}

/**
 * A measure of one element that follows it: read once before the first paint and again whenever the element's size changes, through the page's one
 * ResizeObserver. `fallback` stands until the element has a size (it has none before layout, nor in a test without one). A reading of 0
 * is not a measure and keeps the last one.
 *
 * A new size is rendered before the frame that has it is painted. A store's change is rendered in a microtask, which runs after the
 * resize callback and before the paint; a state set in that callback waits for a task, and the frame is painted with the old measure.
 */
export function useMeasure(
  ref: RefObject<Element | null>,
  read: (element: Element) => number,
  fallback: number,
): number {
  const [measure] = useState(() => measureOf(fallback));
  const value = useSyncExternalStore(measure.subscribe, measure.get, measure.get);
  const [, renderAgain] = useReducer((count: number) => count + 1, 0);
  useLayoutEffect(() => {
    const element = ref.current;
    if (element === null) {
      return undefined;
    }

    // Before React listens to the store: a state set in a layout effect is rendered before the paint.
    if (measure.keep(read(element))) {
      renderAgain();
    }

    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    return follow(element, () => {
      const changed = measure.keep(read(element));
      if (changed) {
        measure.tell();
      }
      return changed;
    });
  }, [ref, read, measure]);
  return value;
}
