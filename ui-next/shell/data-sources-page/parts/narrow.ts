import { useLayoutEffect, useRef, useState } from 'react';

/** Under this width of its own, what is chosen and what it is chosen from take the page in turn. */
const ONE_COLUMN_UNDER = 700;

/** Whether an element is narrow: `undefined` until it is measured, which is before it is first painted. Nothing is drawn in it until then, so that no scroll offset is put back into a column of another width. */
export function useNarrow() {
  const ref = useRef<HTMLDivElement>(null);
  const [narrow, setNarrow] = useState<boolean>();
  useLayoutEffect(() => {
    const element = ref.current!;
    const measure = () => {
      const { width } = element.getBoundingClientRect();
      setNarrow(width > 0 && width < ONE_COLUMN_UNDER);
    };

    measure();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const watch = new ResizeObserver(measure);
    watch.observe(element);
    return () => {
      watch.disconnect();
    };
  }, []);
  return { ref, narrow };
}
