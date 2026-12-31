import { addListener, tellAll } from '../../../listen';
import { ownKey } from '../../../shell/ownKey';

// What a person put away of what needs them: of each thing, which failure of it. One that fails again is another. It is kept where every window finds it, and the next one that loads.

/** `of` is what waits, and `as` what was wrong with it then. `here`: only this window knows it, and another one may have it otherwise. */
export type Mark = { readonly of: string; readonly as: string; readonly here?: true | undefined };
export type Away = ReadonlyMap<string, string>;

export const isAway = (away: Away, { of, as }: Mark): boolean => away.get(of) === as;

const KEY = ownKey('ov.home.away');
const NONE: Away = new Map();

const listeners = new Set<() => void>();
let raw = '';
let kept = NONE;
/** What only this window knows, or could not hand on. It goes before what is kept. */
let here = NONE;
let all = NONE;

function textNow(): string {
  try {
    return window.localStorage.getItem(KEY) ?? '';
  } catch {
    return raw;
  }
}

const isPair = (one: unknown): one is [string, string] =>
  Array.isArray(one) && one.length === 2 && one.every((part) => typeof part === 'string');

function marksOf(text: string): Away {
  try {
    const read: unknown = JSON.parse(text);
    return Array.isArray(read) ? new Map(read.filter(isPair)) : NONE;
  } catch {
    return NONE;
  }
}

function read(): void {
  const now = textNow();
  if (now !== raw) {
    raw = now;
    kept = marksOf(now);
    all = new Map([...kept, ...here]);
  }
}

function hold(next: Away): void {
  here = next;
  all = new Map([...kept, ...here]);
}

const told = ({ key }: StorageEvent): void => {
  if (key === KEY || key === null) {
    tellAll(listeners);
  }
};

export const putAway = {
  /** The same for as long as it holds the same. */
  getSnapshot: (): Away => {
    read();
    return all;
  },
  subscribe: (listener: () => void): (() => void) => {
    if (listeners.size === 0) {
      window.addEventListener('storage', told);
    }

    const stop = addListener(listeners, listener);
    return () => {
      stop();
      if (listeners.size === 0) {
        window.removeEventListener('storage', told);
      }
    };
  },
  /** Puts away. What was put away before is kept for as long as that is there (`isThere`), so that it does not grow for ever and no press is undone. */
  add: (some: readonly Mark[], isThere: (of: string) => boolean): void => {
    read();
    const next = new Map(here);
    const shared = new Map(some.filter((mark) => mark.here !== true).map(({ of, as }) => [of, as]));
    for (const { of, as } of some) {
      next.set(of, as);
    }

    if (shared.size > 0) {
      const text = JSON.stringify([
        ...new Map([...[...kept].filter(([of]) => isThere(of)), ...shared]),
      ]);
      try {
        window.localStorage.setItem(KEY, text);
        raw = text;
        kept = marksOf(text);
        for (const of of shared.keys()) {
          next.delete(of);
        }
      } catch {
        // Kept by this window alone, for as long as it lives.
      }
    }

    hold(next);
    tellAll(listeners);
  },
  /** Forgets those of this window that are over. */
  dropHere: (isOver: (of: string) => boolean): void => {
    const next = new Map([...here].filter(([of]) => !isOver(of)));
    if (next.size !== here.size) {
      hold(next);
      tellAll(listeners);
    }
  },
};
