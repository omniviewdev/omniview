import { withCurrentAuthority, type AuthorityClient, type Cancellable, type GraphHistoryFollower, type GraphHistoryReads } from '@omniviewdev/runtime/api';
import { cancellable } from '../../../graph/core/lane';
import { createKindsPort, type KindsClient } from '../../../graph/kinds';
import type { KindNames } from './model';

// What the Relationships section asks of the window: the one read of the neighbourhood of an object, the names of the kinds it is made of, and what tells it that the history of the object's connection changed. The section reads the hub, which answers a
// connection that records from its history and one that does not from the connection as it is now, so what it asks does not depend on whether the person records the connection (a plugin's own handle, `ContextV1.history`, exists only where it does).

/** What the section reads and follows. */
export type RelationshipsPort = {
  /** The resources around one resource, made with the authority that is current for its kind: a reference of another provider than the connection's plugin serves its kind under is refused before anything is read. */
  readonly neighbourhood: GraphHistoryReads['neighbourhood'];
  /** The names of the kinds of a connection by their type token, as its plugin gives them in its catalog. */
  readonly kinds: (plugin: string, connection: string) => Cancellable<KindNames>;
  /** What tells the section that the history of a connection changed: the window's follower, one for every page. */
  readonly changes: GraphHistoryFollower;
};

/** The page's Refresh, told to the section it holds: the page asks, and the section, when it is drawn, reads again. A section that is not drawn hears nothing, and reads when it is. */
export type Refreshes = {
  readonly ask: () => void;
  readonly subscribe: (listener: () => void) => () => void;
};

export function createRefreshes(): Refreshes {
  const listeners = new Set<() => void>();
  return {
    ask: () => {
      for (const listener of [...listeners]) {
        listener();
      }
    },
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}

/** What the port is made over: the window's reads of the history, its follower, the plugin's resolution of the authority that is current, and its catalog. */
export type RelationshipsSource = {
  readonly reads: GraphHistoryReads;
  readonly changes: GraphHistoryFollower;
  readonly authority: AuthorityClient;
  /** The connection's plugin, asked for the catalog of its kinds: the runtime's `ResourceClient.Catalog`. */
  readonly catalog: KindsClient['catalog'];
};

/**
 * The port over a window's sources. The catalog of a connection is asked of its plugin once while the window lives: it names kinds, which do not change while a window is open, and each ask is a call into the plugin that the host observes. One that failed
 * is asked again by the next section that opens.
 */
export function relationshipsPortOf({ reads, changes, authority, catalog }: RelationshipsSource): RelationshipsPort {
  const read = withCurrentAuthority(reads, authority);
  const catalogOf = createKindsPort({ catalog });
  const named = new Map<string, Promise<KindNames>>();
  return {
    neighbourhood: read.neighbourhood,
    changes,
    kinds: (plugin, connection) => {
      const key = JSON.stringify([plugin, connection]);
      let names = named.get(key);
      if (names === undefined) {
        const asked = Promise.resolve(catalogOf(plugin, connection)).then((kinds) => kinds.names);
        named.set(key, asked);
        asked.catch(() => {
          if (named.get(key) === asked) {
            named.delete(key);
          }
        });
        names = asked;
      }

      // The promise that is kept is shared, so each section gets one of its own: ending one read ends nobody else's, and the catalog call that is under way is not ended.
      return cancellable(names.then((held) => held), () => undefined);
    },
  };
}
