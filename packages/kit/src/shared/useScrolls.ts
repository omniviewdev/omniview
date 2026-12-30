import { useLayoutEffect, useState, type RefObject } from 'react';

/**
 * Whether `box` scrolls what `content`, its one child, holds: a Tab stop while it does, so that the keys scroll it. What it holds changes of itself (a read that answers inside it), so what is in it is watched for size, and not the props
 * alone: `children` and `size` are what else changes it. With `focusable`, not while something in it matches: the keys scroll it from there.
 */
export function useScrolls(
  box: RefObject<HTMLElement | null>,
  content: RefObject<HTMLElement | null>,
  {
    children,
    size,
    focusable,
  }: { readonly children: unknown; readonly size?: unknown; readonly focusable?: string },
): boolean {
  const [scrolls, setScrolls] = useState(false);
  useLayoutEffect(() => {
    const element = box.current!;
    const measure = () => {
      setScrolls(
        (element.scrollHeight > element.clientHeight ||
          element.scrollWidth > element.clientWidth) &&
          (focusable === undefined || element.querySelector(focusable) === null),
      );
    };

    measure();
    // What comes wider than the box may leave the size of the content's own box as it was: what it holds is watched as it changes.
    const changes = new MutationObserver(measure);
    changes.observe(content.current!, {
      childList: true,
      subtree: true,
      // A control that only becomes one, or stops being one, adds and removes nothing.
      ...(focusable === undefined ? undefined : { attributeFilter: ['tabindex', 'disabled'] }),
    });
    const observer =
      typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(measure);
    observer?.observe(element);
    observer?.observe(content.current!);
    return () => {
      observer?.disconnect();
      changes.disconnect();
    };
  }, [box, content, children, size, focusable]);
  return scrolls;
}
