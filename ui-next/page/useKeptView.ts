import { useLayoutEffect, useRef, type RefObject } from 'react';

// Keeps what a person reads where it is when a section comes or goes above it. Not every engine holds the scroll to what is read (WebKit does not).

/** Where the first sections in view stood, below the top of the region, and which sections there were. A section is held by its id: its element may be drawn anew when one comes above it. */
type Held = { readonly sections: string; readonly places: ReadonlyArray<readonly [string | null, number]> };

const sectionsOf = (root: Element) => [...root.querySelectorAll('[data-detail-section]')];
const idOf = (section: Element) => section.getAttribute('data-detail-section');

/** The first two sections that reach into view: the second stands in for one that goes. */
function placesOf(root: Element, region: Element): Held['places'] {
  const places: Array<readonly [string | null, number]> = [];
  const top = region.getBoundingClientRect().top;
  for (const section of sectionsOf(root)) {
    const box = section.getBoundingClientRect();
    if (box.bottom > top && places.push([idOf(section), box.top - top]) === 2) {
      break;
    }
  }

  return places;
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

/** `sections` names the sections drawn under `root`, in order. At the start of a page nothing is held: what comes there is meant to be seen. */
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
