import { createContext, useContext, useLayoutEffect, useRef, type ReactNode, type RefObject } from 'react';

// What an Overview draws beside the page's own sections comes late: the host's sections are read after the page's first paint, and the cards of plugins stand under them. Drawn as each comes, a card is pushed down by every section above it that comes after
// it. So they are drawn together: once each of the host's sections has said what it has, or after `LATE_SECTIONS_MS` at the latest.
//
// Each part that waits is in an element with `data-late` (DetailPage.module.css): it takes no room and draws nothing while the element around them all says `data-waiting`, and is laid out at its width meanwhile, so that what it measures of itself holds. The
// place of a host section says `data-awaited` until the section in it has come. The elements are the list of what is waited for, and are shown by their attributes, not by state: a page is not drawn again for it. React sets an attribute of these when the
// element is made and never again, so what was taken away stays away.

/** How long what comes late is waited for, at the most. */
export const LATE_SECTIONS_MS = 1000;

/** The Overview that draws its late parts together. */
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

/** The place of a host section, as the section in it is given it. */
export const SectionPlace = createContext<RefObject<HTMLElement | null> | undefined>(undefined);

/** Says that the section has its first answer, in the commit that draws it, and shows what waits where it was the last. */
export function useSectionCome(answered: boolean): void {
  const place = useContext(SectionPlace);
  useLayoutEffect(() => {
    const element = answered ? place?.current : undefined;
    element?.removeAttribute('data-awaited');
    const around = element?.closest('[data-waiting]');
    if (around?.querySelector('[data-awaited]') === null) {
      around.removeAttribute('data-waiting');
    }
  }, [answered, place]);
}
