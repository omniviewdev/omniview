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
  /** The names of the kinds of a connection by their type token, as its plugin gives them in its catalog. Each ask is a call into the plugin: the section asks once for as long as it is drawn (`read.ts`). */
  readonly kinds: (plugin: string, connection: string) => Cancellable<KindNames>;
  /** What tells the section that the history of a connection changed: the window's follower, one for every page. */
  readonly changes: GraphHistoryFollower;
};

/** What the port is made over: the window's reads of the history, its follower, the plugin's resolution of the authority that is current, and its catalog. */
export type RelationshipsSource = {
  readonly reads: GraphHistoryReads;
  readonly changes: GraphHistoryFollower;
  readonly authority: AuthorityClient;
  /** The connection's plugin, asked for the catalog of its kinds: the runtime's `ResourceClient.Catalog`. */
  readonly catalog: KindsClient['catalog'];
};

const ports = new WeakMap<RelationshipsSource, RelationshipsPort>();

/** The port over a window's sources: one for each, whatever number of sections the window draws. */
export function relationshipsPortOf(source: RelationshipsSource): RelationshipsPort {
  const existing = ports.get(source);
  if (existing !== undefined) {
    return existing;
  }

  const { reads, changes, authority, catalog } = source;
  const read = withCurrentAuthority(reads, authority);
  const catalogOf = createKindsPort({ catalog });
  const port: RelationshipsPort = {
    neighbourhood: read.neighbourhood,
    changes,
    kinds: (plugin, connection) => {
      const call = catalogOf(plugin, connection);
      return cancellable(Promise.resolve(call).then(({ names }) => names), () => {
        call.cancel();
      });
    },
  };

  ports.set(source, port);
  return port;
}
