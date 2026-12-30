import { useLayoutEffect, useState, type RefObject } from 'react';
import { drawnBy, slides } from './frame/useSlide';
import type { TabLabels } from './labels';
import { revealCurrent } from './tablist';

/** The width that what is in a strip takes. What it could scroll says it, but for a while in which a face slides: one that is drawn where it does not stand counts there too, and a strip that is on its way itself counts without the room at its end. So then the widths are added up. */
function needed(scroller: HTMLElement): number {
  const faces = [...scroller.children];
  if (faces.every((face) => drawnBy(face).by === 0) && !slides(scroller)) {
    return scroller.scrollWidth;
  }

  const number = (text: string): number => Number.parseFloat(text) || 0;
  const { columnGap, paddingLeft, paddingRight } = getComputedStyle(scroller);
  return faces.reduce(
    (sum, face) =>
      sum + face.getBoundingClientRect().width + number(getComputedStyle(face).marginInlineStart),
    Math.max(0, faces.length - 1) * number(columnGap) + number(paddingLeft) + number(paddingRight),
  );
}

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
      // The button's width and the strip's gap before it.
      const strip = element.parentElement;
      const button = strip?.querySelector<HTMLElement>('[data-all-tabs]');
      const gap = strip === null ? 0 : Number.parseFloat(getComputedStyle(strip).columnGap) || 0;
      setOverflows(
        needed(element) > element.clientWidth + (button ? button.offsetWidth + gap : 0) + 1,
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
