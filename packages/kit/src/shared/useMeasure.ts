import {
  useLayoutEffect,
  useReducer,
  useRef,
  useState,
  useSyncExternalStore,
  type RefObject,
} from 'react';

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

/** Reads every measure; the elements of those that changed. */
function readAll(): Element[] {
  const changed: Element[] = [];
  for (const [element, reads] of followed) {
    let moved = false;
    for (const each of reads) {
      moved = each() || moved;
    }

    if (moved) {
      changed.push(element);
    }
  }

  return changed;
}

/** Calls `read` whenever `element` changes its size, until the answer is called. */
function follow(element: Element, read: () => boolean): () => void {
  // Every measure is read, not only those of the elements that are named: layout is done and nothing is written between the reads, so
  // each costs a property, and a measure of an element that changes in the same step is told now, in this one render.
  // That render may bring a scrollbar, which takes room from what was just read: then all are read once more after it, before the paint.
  // A render may resize the element that called for it: a sideways scrollbar takes height from a table as its columns are drawn. An element
  // that is still observed then is one the browser cannot tell in this frame, which it says as a page error ("ResizeObserver loop"). So what
  // changed is not observed while it is rendered, and is observed again in the next frame, where the observer's first call reads it once
  // more, before that frame is painted.
  observer ??= new ResizeObserver(() => {
    const changed = readAll();
    if (changed.length === 0) {
      return;
    }

    for (const each of changed) {
      observer?.unobserve(each);
    }

    queueMicrotask(readAll);
    requestAnimationFrame(() => {
      for (const each of changed) {
        if (followed.has(each)) {
          observer?.observe(each);
        }
      }
    });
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

type Following = {
  readonly element: Element;
  readonly read: (element: Element) => number;
  readonly measure: Measure;
  readonly stop: (() => void) | undefined;
};

/**
 * Calls `read` when one of `elements` has changed size, before the frame is painted, until the answer is called. `read` may draw, which may resize what is watched: an element that is watched as that happens is one the
 * browser cannot tell in that frame (the page error "ResizeObserver loop"). So a size is told once a frame, and what is watched, also what a draw begins to watch, is watched from the next frame on.
 */
export function watchSizes(
  elements: readonly Element[],
  read: () => void,
): (() => void) | undefined {
  if (typeof ResizeObserver === 'undefined') {
    return undefined;
  }

  const sizes = new Map<Element, string>();
  const sizeOf = (element: Element) => {
    const { width, height } = element.getBoundingClientRect();
    return `${String(width)} ${String(height)}`;
  };
  let frame = 0;
  const watcher = new ResizeObserver(() => {
    // Its first call says what is known already.
    const changed = elements.filter((element) => sizes.get(element) !== sizeOf(element));
    if (changed.length === 0) {
      return;
    }

    watcher.disconnect();
    watch();
    read();
  });
  const watch = () => {
    for (const element of elements) {
      sizes.set(element, sizeOf(element));
    }

    frame = requestAnimationFrame(() => {
      for (const element of elements) {
        watcher.observe(element);
      }
    });
  };
  watch();
  return () => {
    cancelAnimationFrame(frame);
    watcher.disconnect();
  };
}

/** Tells `report` the `clientWidth` and `clientHeight` of `element` now and whenever they change, until the answer is called: what a virtualiser asks of its scroll element. */
export function followSize(
  element: HTMLElement,
  report: (rect: { width: number; height: number }) => void,
): (() => void) | undefined {
  let width = -1;
  let height = -1;
  const read = () => {
    if (element.clientWidth === width && element.clientHeight === height) {
      return false;
    }

    width = element.clientWidth;
    height = element.clientHeight;
    report({ width, height });
    return true;
  };
  read();
  return typeof ResizeObserver === 'undefined' ? undefined : follow(element, read);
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
  // What is followed now. A ref says nothing when it is given another element, so every render of its owner looks at it.
  const followedRef = useRef<Following | undefined>(undefined);
  useLayoutEffect(() => {
    const element = ref.current;
    const following = followedRef.current;
    if (
      (following?.element ?? null) === element &&
      (following === undefined || (following.read === read && following.measure === measure))
    ) {
      return;
    }

    following?.stop?.();
    followedRef.current = undefined;
    if (element === null) {
      return;
    }

    // Before React listens to the store: a state set in a layout effect is rendered before the paint.
    if (measure.keep(read(element))) {
      renderAgain();
    }

    const stop =
      typeof ResizeObserver === 'undefined'
        ? undefined
        : follow(element, () => {
            const changed = measure.keep(read(element));
            if (changed) {
              measure.tell();
            }

            return changed;
          });
    followedRef.current = { element, read, measure, stop };
  });
  // Stops at the end alone. With StrictMode this runs and the effect above follows again.
  useLayoutEffect(
    () => () => {
      followedRef.current?.stop?.();
      followedRef.current = undefined;
    },
    [],
  );
  return value;
}

/**
 * The width of an element that follows it, ready in the same frame: use this instead of setting state from a `ResizeObserver`.
 *
 * In px, its `clientWidth`: the padding is in it, a scrollbar is not. `fallback` stands until a first size is read. After that an element
 * without one, hidden, removed or new and not yet laid out, keeps the last width, which may be another element's, so a measured 0 is
 * never the answer. An element the ref is given later, or in place of another, is followed from the next render of the component that
 * calls this.
 * @category Hooks
 */
export function useWidth(ref: RefObject<Element | null>, fallback: number): number {
  return useMeasure(ref, widthOf, fallback);
}
