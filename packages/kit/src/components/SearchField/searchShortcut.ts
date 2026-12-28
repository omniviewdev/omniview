import { createContext, type RefObject } from 'react';
import { searchTarget } from '../../shared/entry';

/** Which field of a surface is its search field, kept current while fields are registered. */
export type TargetStore = {
  readonly get: () => HTMLInputElement | null;
  readonly subscribe: (listener: () => void) => () => void;
  /** A field is on the page. Returns what takes it off again. */
  readonly register: () => () => void;
};

/** The attributes `searchTarget`'s filter reads. Which fields exist is told by `register`. */
const WATCHED = ['disabled', 'hidden', 'inert', 'aria-hidden', 'role', 'popover'];

export function createTargetStore(
  root: RefObject<Element | null>,
  parent: TargetStore | undefined,
): TargetStore {
  let target: HTMLInputElement | null = null;
  let fields = 0;
  let observer: MutationObserver | undefined;
  const listeners = new Set<() => void>();
  const update = () => {
    const next = root.current === null ? null : searchTarget(root.current);
    if (next !== target) {
      target = next;
      for (const listener of listeners) {
        listener();
      }
    }
  };

  return {
    get: () => target,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    register: () => {
      // A field of a nested provider can be the outer surface's first, so the outer provider reads again too.
      const leaveParent = parent?.register();
      fields += 1;
      if (observer === undefined && root.current !== null) {
        observer = new MutationObserver(update);
        observer.observe(root.current, {
          subtree: true,
          attributes: true,
          attributeFilter: WATCHED,
        });
      }

      update();
      return () => {
        fields -= 1;
        if (fields === 0) {
          observer?.disconnect();
          observer = undefined;
        }

        update();
        leaveParent?.();
      };
    },
  };
}

export const SearchShortcutContext = createContext<
  { readonly keys: string | undefined; readonly store: TargetStore } | undefined
>(undefined);
