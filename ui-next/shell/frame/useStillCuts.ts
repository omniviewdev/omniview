import { useState } from 'react';
import { cutAlike } from '../core/title';

type Held = {
  readonly names: readonly string[];
  readonly cuts: ReadonlyMap<string, readonly string[]>;
};

/**
 * How the long names of a row are cut that would be drawn alike (`cutAlike`), by the name. Between `hold` and `free`, while the pointer is over the row, the names that were there keep the cut that they had, whichever come and go; one that comes is told
 * apart from them.
 */
export function useStillCuts(
  names: readonly string[],
  max: number,
  ends: (name: string) => string,
): { readonly cuts: Held['cuts']; readonly hold: () => void; readonly free: () => void } {
  const [held, setHeld] = useState<Held>();
  const all = new Map([...(held?.names ?? []), ...names].map((name) => [name, name]));
  const cuts = new Map(cutAlike(all, max, ends));
  for (const name of held?.names ?? []) {
    const was = held?.cuts.get(name);
    if (was === undefined) {
      cuts.delete(name);
    } else {
      cuts.set(name, was);
    }
  }

  return {
    cuts,
    hold: () => {
      setHeld({ names, cuts });
    },
    free: () => {
      setHeld(undefined);
    },
  };
}
