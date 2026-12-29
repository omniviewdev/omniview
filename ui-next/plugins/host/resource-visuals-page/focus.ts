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

/** How many frames a place waits for what it is to focus: a list draws its rows once it knows its height. */
export const FRAMES = 20;

/** The element that takes the focus for `place`: the first in it that one of `selectors` finds, tried in their order, or itself until there is one. */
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

    const seek = (left: number): void => {
      let target: HTMLElement | null = null;
      for (const selector of selectors) {
        target ??= root.querySelector<HTMLElement>(selector);
      }

      (target ?? root).focus();
      if (target === null && left > 0) {
        requestAnimationFrame(() => {
          // Not where the person has gone on meanwhile.
          if (document.activeElement === root) {
            seek(left - 1);
          }
        });
      }
    };

    seek(FRAMES);
  });
  return element;
}
