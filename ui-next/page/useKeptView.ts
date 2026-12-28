import { useLayoutEffect, useRef, type RefObject } from 'react';

// Keeps what a person reads where it is when a section comes or goes above it. Not every engine holds the scroll to what is read (WebKit does not).

/** Where the sections that take most of the view stood, below the top of the region, and which sections there were. A section is held by its id: its element may be drawn anew when one comes above it. */
type Held = {
  readonly sections: string;
  readonly places: ReadonlyArray<readonly [string | null, number]>;
};

/** The sections that are drawn: one that is still waited for (lateSections.tsx) has a height in the page and shows nothing. */
const sectionsOf = (root: Element) =>
  [...root.querySelectorAll('[data-detail-section]')].filter(
    (section) => section.closest('[data-waiting] [data-late]') === null,
  );
const idOf = (section: Element) => section.getAttribute('data-detail-section');

/**
 * The two sections that take most of the view, the larger first; the second stands in for one that goes. What is read is what fills the view: a section that stands above it may go while another comes back between
 * the two, and holding the topmost would move what is read.
 */
function placesOf(root: Element, region: Element): Held['places'] {
  const view = region.getBoundingClientRect();
  return sectionsOf(root)
    .map((section) => {
      const box = section.getBoundingClientRect();
      return {
        section,
        place: box.top - view.top,
        seen: Math.min(box.bottom, view.bottom) - Math.max(box.top, view.top),
      };
    })
    .filter(({ seen }) => seen > 0)
    .sort((a, b) => b.seen - a.seen)
    .slice(0, 2)
    .map(({ section, place }) => [idOf(section), place] as const);
}

/** How far the first of the held sections that is still there has moved. */
function movedBy(root: Element, region: Element, places: Held['places']): number {
  const drawn = sectionsOf(root);
  for (const [id, place] of places) {
    const section = drawn.find((each) => idOf(each) === id);
    if (section !== undefined) {
      return section.getBoundingClientRect().top - region.getBoundingClientRect().top - place;
    }
  }

  return 0;
}

/** `sections` names the sections of the page, in order; those under `root` are what may be held. At the start of a page nothing is held: what comes there is meant to be seen. */
export function useKeptView(root: RefObject<HTMLElement | null>, sections: string): void {
  const held = useRef<Held | undefined>(undefined);
  useLayoutEffect(() => {
    const drawn = root.current;
    // The body of the view's frame is what scrolls; the tab's panel in it is named a scroll region too and is not.
    const region = drawn?.closest<HTMLElement>('[data-ov-part="view-frame-body"]');
    if (!drawn || !region) {
      return undefined;
    }

    const before = held.current;
    if (before !== undefined && before.sections !== sections && region.scrollTop > 0) {
      region.scrollTop += movedBy(drawn, region, before.places);
    }

    const hold = () => {
      held.current = { sections, places: region.scrollTop > 0 ? placesOf(drawn, region) : [] };
    };

    hold();
    region.addEventListener('scroll', hold, { passive: true });
    return () => {
      region.removeEventListener('scroll', hold);
    };
  });
}
