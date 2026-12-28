import { useLayoutEffect, type RefObject } from 'react';

type Frame = {
  readonly root: RefObject<HTMLElement | null>;
  readonly header: RefObject<HTMLElement | null>;
  readonly scroller: RefObject<HTMLElement | null>;
};

// The window is as tall as the page's content. The scroller takes whatever the header and footer leave, so the
// content's height is the page's own height less the scroller's slack: more than the viewport when the details do
// not fit, less when they do. It is read after every commit, since a line that
// comes later (how long ago an agent asked) needs its room too, and again once fonts are in, as they change where lines break. The content is everything in the scroller, from the top of its first element to the bottom of its last.
export function useContentHeight(
  { root, header, scroller }: Frame,
  onContentHeight: ((height: number) => void) | undefined,
): void {
  useLayoutEffect(() => {
    const frame = root.current;
    const area = scroller.current;
    const top = header.current;
    const first = area?.firstElementChild;
    const last = area?.lastElementChild;
    if (frame === null || area === null || top === null || !first || !last || !onContentHeight) {
      return undefined;
    }

    let isCurrent = true;
    const report = () => {
      // A header that the window is too short for scrolls, and what it does not show counts as well.
      const height = Math.ceil(
        frame.clientHeight +
          Math.max(0, top.scrollHeight - top.clientHeight) -
          area.clientHeight +
          last.getBoundingClientRect().bottom -
          first.getBoundingClientRect().top,
      );
      // Without a layout there is nothing to say.
      if (isCurrent && height > 0) {
        onContentHeight(height);
      }
    };

    report();
    void document.fonts?.ready.then(report);

    return () => {
      isCurrent = false;
    };
  });
}
