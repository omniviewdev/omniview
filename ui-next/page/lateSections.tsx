import {
  createContext,
  useContext,
  useLayoutEffect,
  useRef,
  type ReactNode,
  type RefObject,
} from 'react';

// What an Overview draws beside the page's own sections comes late: the host's sections are read after the page's first paint, and the cards of plugins stand under them.
//
// - Relationships takes long, as the cluster is read for it. It is the last card of the page, where what grows pushes nothing.
// - Findings is read from what the host already holds, so it answers at once, and it stands above the cards. The page waits for that answer alone, at most `LATE_SECTIONS_MS`, so that the cards are not pushed.
//
// While the page waits, what may not be seen yet (`data-late`) takes no room and draws nothing: the cards, the section that is waited for (`data-awaited`), and Relationships, which would show above where it will stand. All of it is said by attributes and not
// by state, so that a page is not drawn again for it; React sets one when the element is made, and what was taken away stays away (DetailPage.module.css).

/** How long a section that is waited for is waited for. */
export const LATE_SECTIONS_MS = 300;

/** The Overview that shows its late parts together. */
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
  return (
    <div ref={around} data-waiting="">
      {children}
    </div>
  );
}

/** The element a host section is drawn in. */
export const SectionPlace = createContext<RefObject<HTMLElement | null> | undefined>(undefined);

/** Says that the section has its first answer (`answered`): a page that waits for it waits no longer. */
export function useSectionCome(answered: boolean): void {
  const place = useContext(SectionPlace);
  useLayoutEffect(() => {
    const element = place?.current;
    if (!answered || !element) {
      return;
    }

    element.removeAttribute('data-awaited');
    const around = element.closest('[data-waiting]');
    if (around?.querySelector('[data-awaited]') === null) {
      around.removeAttribute('data-waiting');
    }
  }, [answered, place]);
}
