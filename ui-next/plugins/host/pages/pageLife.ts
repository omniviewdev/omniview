import { useInsertionEffect, useState } from 'react';
import { addListener } from '../../../listen';

/** What a page left with the window, which goes with the page. */
export type PageLife = {
  /** Calls `drop` when the page is gone, at once if it is already; answers what takes it back. */
  readonly onGone: (drop: () => void) => () => void;
};

export function createPageLife(): PageLife & {
  readonly begin: () => void;
  readonly end: () => void;
} {
  const drops = new Set<() => void>();
  let gone = false;
  return {
    onGone: (drop) => {
      if (gone) {
        drop();
        return () => undefined;
      }

      return addListener(drops, drop);
    },
    begin: () => {
      gone = false;
    },
    end: () => {
      gone = true;
      for (const drop of drops) {
        drop();
      }

      drops.clear();
    },
  };
}

/** The life of the page that is drawn here. A page in a tab that is not on screen is kept, and lives: `Activity` runs the cleanups of its other effects, and not those of an insertion effect. */
export function usePageLife(): PageLife {
  const [life] = useState(createPageLife);
  useInsertionEffect(() => {
    life.begin();
    return life.end;
  }, [life]);
  return life;
}
