import { useLayoutEffect, useState, type RefObject } from 'react';
import type { TabLabels } from './labels';
import { revealCurrent } from './tablist';

/**
 * Whether some face of the strip would be out of view in the room the strip has WITHOUT the button: the button's own room is counted back in, so its coming cannot send it away again. Read again when the
 * strip's room changes, and when its tabs, what they draw or their labels do.
 */
export function useOverflow(
  scroller: RefObject<HTMLElement | null>,
  ids: readonly string[],
  labels: TabLabels,
): boolean {
  const [overflows, setOverflows] = useState(false);
  useLayoutEffect(() => {
    const element = scroller.current;
    if (element === null) {
      return undefined;
    }

    const read = () => {
      // The button's width and the strip's 4 px gap before it.
      const button = element.parentElement?.querySelector<HTMLElement>('[data-all-tabs]');
      setOverflows(
        element.scrollWidth > element.clientWidth + (button ? button.offsetWidth + 4 : 0) + 1,
      );
    };

    read();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const resize = new ResizeObserver(read);
    resize.observe(element);
    for (const face of element.children) {
      resize.observe(face);
    }

    return () => {
      resize.disconnect();
    };
  }, [scroller, ids, labels]);
  // The button that comes takes its room from the strip: the tab on screen is brought back in the same commit.
  useLayoutEffect(() => {
    if (overflows && scroller.current !== null) {
      revealCurrent(scroller.current);
    }
  }, [overflows, scroller]);
  return overflows;
}

/** How many of the tabs have no room in the strip, from its first one: 0 where that is not asked for. */
export function useHiddenCount(
  scroller: RefObject<HTMLElement | null>,
  ids: readonly string[],
  asked: boolean,
): number {
  const [hidden, setHidden] = useState(0);
  useLayoutEffect(() => {
    const element = scroller.current;
    if (element === null || !asked) {
      return undefined;
    }

    const read = () => {
      const faces = [...element.children].filter((one) => one instanceof HTMLElement);
      const start = faces[0]?.offsetLeft ?? 0;
      const room = element.clientWidth + 1;
      setHidden(faces.filter((one) => one.offsetLeft + one.offsetWidth - start > room).length);
    };

    read();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const resize = new ResizeObserver(read);
    resize.observe(element);
    return () => {
      resize.disconnect();
    };
  }, [scroller, ids, asked]);
  return hidden;
}
