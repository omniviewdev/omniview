import type { Listing } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/views/models';
import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';

/** The host's admitted view files (`backend/pkg/views`): `list` reads them all, `subscribe` calls `changed` after they changed. */
export type ViewFilesApi = {
  readonly list: () => Promise<Listing>;
  readonly subscribe: (changed: () => void) => void;
};

/** What the window holds of them, for the life of the window: undefined until the host has answered once. */
export type ViewFiles = {
  readonly getSnapshot: () => Listing | undefined;
  readonly subscribe: (listener: () => void) => () => void;
};

/** What is held where the views could not be read: any answer of the host is newer. */
const NONE: Listing = Object.freeze({ revision: -1, views: [], refused: [] });

/** Reads the views at once and again after each change, so that a page never waits for one. */
export function createViewFiles(api: ViewFilesApi): ViewFiles {
  let held: Listing | undefined;
  const listeners = new Set<() => void>();
  const hold = (listing: Listing) => {
    held = listing;
    for (const listener of listeners) {
      listener();
    }
  };

  const read = () => {
    api.list().then((listing) => {
      // Answers may arrive out of order: the revision says which is newer.
      if (held === undefined || listing.revision > held.revision) {
        hold(listing);
      }
    }, () => {
      // A read that fails leaves what is held: the next change, or the next reader, asks again. With nothing held it is an answer all the same, of no view, so that no page waits for what will not come.
      if (held === undefined) {
        hold(NONE);
      }
    });
  };

  api.subscribe(read);
  read();
  return {
    getSnapshot: () => held,
    subscribe: (listener) => {
      listeners.add(listener);
      if (held === undefined || held === NONE) {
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
    list: async () => (await import('../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/views/service')).List(),
    // The event carries the revision and nothing of a view. A stream that dropped may have lost one.
    subscribe: (changed) => {
      Events.On('views:changed', changed);
      onEventsReconnect(changed);
    },
  });
  return ofWindow;
};
