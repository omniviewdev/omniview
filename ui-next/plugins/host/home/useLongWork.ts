import { useEffect, useRef, useState } from 'react';

/** After so long a change is said to be under way. */
const LONG_MS = 500;

type Work = { readonly words: string; readonly isLong: boolean };

/** One change at a time that was asked for in a menu, which is gone by then: `isBusy` until it has ended, and `said` once it takes long, which `tell` hears too. */
export function useLongWork(tell: (words: string) => void): {
  readonly isBusy: boolean;
  readonly said: string | undefined;
  readonly during: (words: string, change: () => Promise<unknown>) => void;
} {
  const [work, setWork] = useState<Work>();
  /** The change that goes on. It may have ended although nothing was drawn since. */
  const running = useRef<Work>(undefined);
  useEffect(() => {
    if (work === undefined || work.isLong) {
      return undefined;
    }

    const timer = setTimeout(() => {
      if (running.current === work) {
        setWork({ ...work, isLong: true });
        tell(work.words);
      }
    }, LONG_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [work, tell]);
  return {
    isBusy: work !== undefined,
    said: work?.isLong === true ? work.words : undefined,
    during: (words, change) => {
      if (running.current !== undefined) {
        return;
      }

      const next: Work = { words, isLong: false };
      running.current = next;
      setWork(next);
      const end = (): void => {
        running.current = undefined;
        setWork(undefined);
      };

      change().then(end, end);
    },
  };
}
