import type { Listing } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/views/models';
import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';

/** The host's admitted view files (`backend/pkg/views`): `list` reads them all, `subscribe` calls `changed` after they changed. */
export type ViewFilesApi = {
  readonly list: () => Promise<Listing>;
  readonly subscribe: (changed: () => void) => void;
};

/** A listing as the window holds it. `stale`: the host said the views changed, and what they are now is being read. */
export type HeldViews = Listing & { readonly stale?: true };

/** What the window holds of them, for the life of the window: undefined until the host has answered once. */
export type ViewFiles = {
  readonly getSnapshot: () => HeldViews | undefined;
  readonly subscribe: (listener: () => void) => () => void;
};

/** What is held where the views could not be read: any answer of the host is newer. */
const NONE: Listing = Object.freeze({ revision: -1, views: [], refused: [], pending: [] });

/** Reads the views at once and again after each change, so that a page never waits for one. */
export function createViewFiles(api: ViewFilesApi): ViewFiles {
  let held: HeldViews | undefined;
  const listeners = new Set<() => void>();
  const hold = (listing: HeldViews) => {
    held = listing;
    for (const listener of listeners) {
      listener();
    }
  };

  // The reads asked so far: what is held is up to date only when the last of them has answered.
  let asked = 0;
  const read = () => {
    const mine = ++asked;
    api.list().then(
      (listing) => {
        // Answers may arrive out of order: of an earlier read, the revision says whether it is newer. The answer of the last read is taken whatever it says: a host that started again counts from the beginning.
        const stale = held?.stale === true;
        const last = mine === asked;
        if (
          held === undefined ||
          listing.revision > held.revision ||
          (last && (stale || listing.revision < held.revision))
        ) {
          hold(stale && !last ? { ...listing, stale } : listing);
        }
      },
      () => {
        // A read that fails leaves what is held: the next change, or the next reader, asks again. With nothing held it is an answer all the same, of no view, so that no page waits for what will not come.
        if (mine !== asked) {
          return;
        }

        if (held === undefined) {
          hold(NONE);
        } else if (held.stale === true) {
          hold({ ...held, stale: undefined });
        }
      },
    );
  };

  api.subscribe(() => {
    // Until the answer is in, what is held is not all there is: a visit that finds no file of its plugin waits for it.
    if (held !== undefined && held.stale !== true) {
      hold({ ...held, stale: true });
    }

    read();
  });
  read();
  return {
    getSnapshot: () => held,
    subscribe: (listener) => {
      listeners.add(listener);
      if (held === undefined || held.revision === NONE.revision) {
        read();
      }

      return () => {
        listeners.delete(listener);
      };
    },
  };
}

let ofWindow: ViewFiles | undefined;

/** The window's one holder of the views. The first call reads them. */
export const windowViewFiles = (): ViewFiles => {
  ofWindow ??= createViewFiles({
    // The binding and its models are a chunk of their own: the entry does not carry them.
    list: async () =>
      (
        await import('../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/views/service')
      ).List(),
    // The event carries the revision and nothing of a view. A stream that dropped may have lost one.
    subscribe: (changed) => {
      Events.On('views:changed', changed);
      onEventsReconnect(changed);
    },
  });
  return ofWindow;
};
