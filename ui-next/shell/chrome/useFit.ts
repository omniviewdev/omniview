import { useCallback, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import { flushSync } from 'react-dom';
import { fitCount } from './overflow';

/** The keys of what a bar measures besides its items, which have their ids. They are not ids of any item: an id is `<plugin>/<offer>` or `host/<name>`. */
const YIELDS = '\u0000yields';
const GROUP = '\u0000group';
const MORE = '\u0000more';

const atOnce = (change: () => void) => {
  change();
};

/** The rule of a bar: what its yielding part keeps, and the most items that stand in it before the rest are in More. */
export type FitRule = { readonly floor: number; readonly most?: number | undefined };

/**
 * How many items stand in a bar. The box of everything that takes part is measured by one `ResizeObserver`, which reports each size when it changes and costs nothing in between: the part that yields (the status bar's path, the top row's drag lane), the group,
 * each item (its width is kept until it is drawn again, so an item that left the bar is not measured by being drawn to be measured) and More. What is left for the group is what it holds now and the yielding part holds beyond its floor; `fitCount` says how many
 * items that is. A change is applied before the frame is painted (`flushSync` in the observer, the layout effect for a render), so no frame shows an overflowing bar.
 */
export function useFit(
  ids: readonly string[],
  yields: RefObject<HTMLElement | null>,
  { floor, most }: FitRule,
) {
  // Before anything is measured the cap is all a bar knows: no more than `most` items are drawn, whatever room there is.
  const [count, setCount] = useState(most ?? Number.POSITIVE_INFINITY);
  const sizes = useRef(new Map<string, number>());
  const elements = useRef(new Map<string, HTMLElement>());
  const keys = useRef(new Map<Element, string>());
  const watcher = useRef<ResizeObserver | null>(null);
  /** While what the observer called for is drawn: what is attached then is read, not observed. */
  const drawing = useRef(false);
  const latest = useRef({ ids, count, floor, most });

  const settle = useCallback((draw: (change: () => void) => void) => {
    const { ids: current, count: shown, floor: kept, most: cap } = latest.current;
    const known = sizes.current;
    const yielding = known.get(YIELDS);
    const groupWidth = known.get(GROUP);
    if (yielding === undefined || groupWidth === undefined) {
      return;
    }

    const next = fitCount(
      current.map((id) => known.get(id)),
      yielding + groupWidth - kept,
      known.get(MORE) ?? 0,
      cap,
    );
    if (next !== Math.min(shown, current.length)) {
      latest.current.count = next;
      draw(() => {
        setCount(next);
      });
    }
  }, []);

  const measure = useCallback((key: string, element: HTMLElement | null) => {
    const before = elements.current.get(key);
    if (before === (element ?? undefined)) {
      return;
    }

    if (before !== undefined) {
      watcher.current?.unobserve(before);
      elements.current.delete(key);
      keys.current.delete(before);
    }

    if (element !== null) {
      elements.current.set(key, element);
      keys.current.set(element, key);
      if (drawing.current) {
        sizes.current.set(key, element.getBoundingClientRect().width);
      } else {
        watcher.current?.observe(element);
      }
    }
  }, []);

  useLayoutEffect(() => {
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    measure(YIELDS, yields.current);
    let frame = 0;
    let gone = false;
    const watch = () => {
      watcher.current = observer;
      for (const element of elements.current.values()) {
        observer.observe(element);
      }
    };
    // What is drawn anew resizes boxes that are observed (the group, and what yields to it), and an observer cannot be told of that in the frame it is telling in: the engine writes a page error ("ResizeObserver loop"). So nothing is observed while
    // the bar is drawn, what it draws anew is read as it is attached, and all is observed again in the next frame.
    const drawNow = (change: () => void) => {
      watcher.current = null;
      observer.disconnect();
      drawing.current = true;
      flushSync(change);
      drawing.current = false;
      // The draw runs whatever else waited to be drawn, which may be the removal of the bar: then there is nothing to observe again.
      if (!gone) {
        frame = requestAnimationFrame(watch);
      }
    };
    const observer = new ResizeObserver((changes) => {
      for (const change of changes) {
        const key = keys.current.get(change.target);
        if (key !== undefined) {
          sizes.current.set(key, change.borderBoxSize[0]?.inlineSize ?? change.contentRect.width);
        }
      }

      settle(drawNow);
    });
    watch();

    return () => {
      gone = true;
      cancelAnimationFrame(frame);
      observer.disconnect();
      watcher.current = null;
    };
  }, [yields, measure, settle]);

  // After every render: what the bar holds is what the host said, and an item that is gone has no width worth keeping.
  useLayoutEffect(() => {
    latest.current = { ids, count, floor, most };
    const held = new Set(ids);
    for (const key of sizes.current.keys()) {
      if (key !== YIELDS && key !== GROUP && key !== MORE && !held.has(key)) {
        sizes.current.delete(key);
      }
    }

    settle(atOnce);
  });

  const group = useCallback(
    (element: HTMLElement | null) => {
      measure(GROUP, element);
    },
    [measure],
  );
  const more = useCallback(
    (element: HTMLElement | null) => {
      measure(MORE, element);
    },
    [measure],
  );
  return { count, measure, group, more };
}
