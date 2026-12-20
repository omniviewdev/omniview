import { useLayoutEffect, useRef, useState, type RefObject } from 'react';

/**
 * Whether the element is narrower than `limit` pixels, and the ref to put on it. It follows the element through one `ResizeObserver`, so a pane that is dragged or a window that is resized
 * is followed with nothing in between. Until the element has a width (before layout, or in a test without one) it is not narrow: a reading of 0 is no measure and keeps the last one.
 */
export function useNarrow<Box extends HTMLElement>(limit: number): readonly [RefObject<Box | null>, boolean] {
  const ref = useRef<Box>(null);
  const [narrow, setNarrow] = useState(false);
  useLayoutEffect(() => {
    const element = ref.current;
    if (element === null) {
      return undefined;
    }

    const update = () => {
      const width = element.clientWidth;
      if (width > 0) {
        setNarrow(width < limit);
      }
    };

    update();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver(update);
    observer.observe(element);
    return () => {
      observer.disconnect();
    };
  }, [limit]);
  return [ref, narrow];
}
