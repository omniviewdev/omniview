import { useLayoutEffect, useReducer, useState, useSyncExternalStore, type RefObject } from 'react';

/** The height of an element in whole pixels: what a row is, read from the probe. */
export const heightOf = (element: Element): number =>
  Math.round(element.getBoundingClientRect().height);

/** The width of an element's content box, scrollbar excluded: what the columns have to share. */
export const widthOf = (element: Element): number => element.clientWidth;

/** The height of an element's content box, scrollbar excluded: what a scroll region shows. */
export const viewHeightOf = (element: Element): number => element.clientHeight;

type Measure = {
  value: number;
  /** Says that the value changed, once React listens. */
  tell: () => void;
  readonly get: () => number;
  readonly subscribe: (listener: () => void) => () => void;
};

const nothing = () => {};

function measureOf(fallback: number): Measure {
  const measure: Measure = {
    value: fallback,
    tell: nothing,
    get: () => measure.value,
    subscribe: (listener) => {
      measure.tell = listener;
      return () => {
        measure.tell = nothing;
      };
    },
  };
  return measure;
}

/**
 * A measure of one element that follows it: read once before the first paint and again whenever the element's size changes, through one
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

    const changed = () => {
      const next = read(element);
      if (next <= 0 || next === measure.value) {
        return false;
      }

      measure.value = next;
      return true;
    };

    // Before React listens to the store: a state set in a layout effect is rendered before the paint.
    if (changed()) {
      renderAgain();
    }

    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver(() => {
      if (changed()) {
        measure.tell();
      }
    });
    observer.observe(element);
    return () => {
      observer.disconnect();
    };
  }, [ref, read, measure]);
  return value;
}
