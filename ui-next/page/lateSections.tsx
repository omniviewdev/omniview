import { createContext, useLayoutEffect, useRef, type ReactNode, type RefObject } from 'react';

// What an Overview draws beside the page's own sections comes late: the host's sections are read after the page's first paint, and the cards of plugins stand under them. A card is to be on screen at once and stay where it is, so:
//
// - A section that takes long, as the cluster is read for it, and that nearly every object has (Relationships) keeps its place: the height the window last drew it at, for this object or else for its kind of page, from the first frame and under its title.
//   The section fills it: what is longer scrolls inside, what is shorter leaves the place its height, until the person asks the section for more or leaves the page. An object whose section had nothing has no place the next time.
// - A section that answers at once, from what the host holds (Findings), and a place of a kind the window has not drawn, are waited for: what waits (`data-late`) takes no room and draws nothing while the element around it says `data-waiting`, until each
//   `data-awaited` section is there or `LATE_SECTIONS_MS` are over. A place of an unseen kind then keeps its first height (`data-guess`), unless its section came before.
//
// All of it is said by attributes and not by state, so that a page is not drawn again for it; React sets one when the element is made, and what was taken away stays away (DetailPage.module.css). This module is carried by the entry of the window; what a
// section says of itself (`sectionCome.ts`) comes with the section.

/** How long what comes late is waited for. */
export const LATE_SECTIONS_MS = 300;

/** The heights the host's sections that keep a place were last drawn at in this window, by object and by kind of page: 0 where one drew nothing. */
export const heights = new Map<string, number>();

/** What a height is remembered by. Without an `identity` it is that of the kind of page. */
export const heightKey = (kind: string, layout: string, identity = ''): string => `${kind} ${layout} ${identity}`;

/** The Overview that draws its late parts together where it must wait for them. */
export function LateSections({ children }: { readonly children: ReactNode }) {
  'use no memo';

  const around = useRef<HTMLDivElement>(null);
  // After the children's own effects: the places of the sections are there by then.
  useLayoutEffect(() => {
    const element = around.current!;
    const show = () => {
      element.removeAttribute('data-waiting');
    };

    if (element.querySelector('[data-awaited]') === null) {
      show();
      return undefined;
    }

    const timer = setTimeout(show, LATE_SECTIONS_MS);
    return () => {
      clearTimeout(timer);
    };
  }, []);
  return <div ref={around} data-waiting="">{children}</div>;
}

/** The place of a host section, as the section in it is given it: its element, and whether it was made with a height to keep. */
export type Place = { readonly ref: RefObject<HTMLDivElement | null>; readonly expected: boolean };

export const SectionPlace = createContext<Place | undefined>(undefined);
