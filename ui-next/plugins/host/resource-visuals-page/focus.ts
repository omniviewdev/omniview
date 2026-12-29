import { createContext, useContext, useLayoutEffect, useRef, type RefObject } from 'react';

// Where the focus goes after a step that takes the pressed control away. The step asks, and the place takes it once it is drawn.

export type Place = 'form' | 'commands' | 'list';

export type FocusNext = {
  readonly ask: (place: Place) => void;
  /** Whether `place` was asked for: once. */
  readonly take: (place: Place) => boolean;
};

export function createFocusNext(): FocusNext {
  let asked: Place | undefined;
  return {
    ask: (place) => {
      asked = place;
    },
    take: (place) => {
      if (asked !== place) {
        return false;
      }

      asked = undefined;
      return true;
    },
  };
}

export const FocusNextContext = createContext<FocusNext>(createFocusNext());

/** The element that takes the focus for `place`: the first in it that one of `selectors` finds, tried in their order, or itself. */
export function useFocusPlace<T extends HTMLElement>(
  place: Place,
  ...selectors: readonly string[]
): RefObject<T | null> {
  const next = useContext(FocusNextContext);
  const element = useRef<T>(null);
  // After every commit: the one that draws what was asked for is any of them.
  useLayoutEffect(() => {
    const root = element.current;
    if (root === null || !next.take(place)) {
      return;
    }

    let target: HTMLElement | null = null;
    for (const selector of selectors) {
      target ??= root.querySelector<HTMLElement>(selector);
    }

    (target ?? root).focus();
  });
  return element;
}
