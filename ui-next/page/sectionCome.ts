import { useContext, useLayoutEffect } from 'react';
import { heightKey, heights, SectionPlace } from './lateSections';

// What a host section says of itself to the place it is in (`lateSections.tsx`).

/**
 * Says that the section has its first answer (`answered`) and, where it has, whether it has nothing to draw, and remembers the height it is drawn at. It answers `true` where the place was made to be kept: a section with nothing then draws its title alone
 * (`data-empty`), so that nothing under it moves. The stylesheet takes that away again where the place was not kept after all.
 */
export function useSectionCome(answered: boolean, nothing = false, layout = ''): boolean {
  const place = useContext(SectionPlace);
  // After each draw: what the section draws is what is remembered.
  useLayoutEffect(() => {
    const element = place?.ref.current;
    if (!answered || !element) {
      return;
    }

    const around = element.closest('[data-waiting]');
    // It came while the page waited for it: no first height is needed.
    if (around !== null && element.hasAttribute('data-guess')) {
      element.removeAttribute('data-held');
    }

    element.removeAttribute('data-guess');
    element.removeAttribute('data-awaited');
    if (around?.querySelector('[data-awaited]') === null) {
      around.removeAttribute('data-waiting');
    }

    const card = element.querySelector('[data-detail-section]');
    // The title that stood for the section goes once the section is there, and where no place is kept for one.
    element.querySelector('[data-placeholder]')?.toggleAttribute('hidden', element.querySelector('[data-detail-section], [data-empty]') !== null || !element.hasAttribute('data-held'));
    if (element.dataset.kind === undefined) {
      return;
    }

    const kind = heightKey(element.dataset.kind, layout);
    const object = heightKey(element.dataset.kind, layout, element.dataset.identity);

    if (nothing) {
      heights.set(object, 0);
      // One object with nothing does not take the place from the others of its kind.
      if (!heights.get(kind)) {
        heights.set(kind, 0);
      }
    } else if (card !== null) {
      // To the end of what it holds, which in a kept place is above or below the end of the card.
      const body = card.querySelector(':scope > [data-ov-part="body"]');
      const end = body === null ? card.firstElementChild!.getBoundingClientRect().bottom : body.getBoundingClientRect().top + body.scrollHeight;
      const height = Math.round(end - card.getBoundingClientRect().top) + 1;
      // A page that is not on screen has no heights.
      if (height > 1) {
        heights.set(object, height);
        heights.set(kind, height);
      }
    }
  });
  return place?.expected ?? false;
}

/** For what the person asks of a section that makes it longer or shorter: its place is its own height from then on. */
export function useSectionRelease(): () => void {
  const place = useContext(SectionPlace);
  return () => {
    place?.ref.current?.removeAttribute('data-held');
  };
}
