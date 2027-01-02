import type { AuthorityClient, Cancellable, GraphBinding } from '@omniviewdev/runtime/api';
import type { GraphShowResultV1, ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { cancellable } from '../../../graph/core/lane';
import { createKindsPort, type KindsClient } from '../../../graph/kinds';
import type { RefreshLinksRequest, RefreshLinksResult } from './graphLinksClient';
import type { KindNames } from './model';
import type { RelationshipsRequest } from './read';
import type { Refreshes } from './refreshes';

// What the Relationships section asks of the window: the binding of the neighbourhood of an object, and the names of the kinds it is made of. The section reads the hub through `useBinding`, which the host keeps current with one watch of the hub for every
// reader; what it follows is the binding's, and nothing here follows a history (a plugin's own handle, `ContextV1.history`, exists only where the person records the connection).

/** The step the section reads each way around the object, where the request names no walk of its own. */
const STEPS = 1;

/** The binding of a neighbourhood: the one read that the section binds. */
export type NeighbourhoodBinding = Extract<GraphBinding, { readonly read: 'neighbourhood' }>;

/** The person's choice of whether the probable links are listed too: read while the section is drawn, and told when it changes. */
export type WeakLinks = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => boolean;
};

export type LinkedKind = {
  /** The authority that is current for the kind: what a saved reference is read under. */
  readonly authority: string;
  /** One object of the kind is read by its ID. Any other read of it would list the collection that holds it. */
  readonly pointRead: boolean;
  /** The kind's values are not the host's to read. */
  readonly sensitive: boolean;
};

/** What the section reads. */
export type RelationshipsPort = {
  /**
   * The binding of the object's neighbourhood, made with the authority that is current for its kind: a reference that was saved under another is read under the one the plugin says now. The links that keys make are followed: the sure ones (`strong`, what an identity both
   * ends hold proves), and the probable ones as well (`all`) when the person turned them on (`weak`).
   */
  readonly binding: (
    request: RelationshipsRequest,
    weak: boolean,
  ) => Cancellable<NeighbourhoodBinding>;
  /** What a row's actions need of a kind of a connection before anything of a resource is read. Refused for a kind the connection's plugin does not name. */
  readonly kindOf: (plugin: string, connection: string, type: string) => Cancellable<LinkedKind>;
  /** Whether the person turned on the probable links. */
  readonly weakLinks: WeakLinks;
  /** Asks a connection to list again the keys that nothing keeps current, on the person's ask: the host never does it on a timer, and says what it did. */
  readonly refreshLinks: (
    plugin: string,
    connection: string,
    types?: readonly string[],
  ) => Cancellable<RefreshLinksResult>;
  /** The names of the kinds of a connection by their type token, as its plugin gives them in its catalog. Each ask is a call into the plugin: the section asks once for as long as it is drawn. */
  readonly kinds: (plugin: string, connection: string) => Cancellable<KindNames>;
};

/** What the port is made over: the plugin's resolution of the authority that is current, and its catalog. */
export type RelationshipsSource = {
  readonly authority: AuthorityClient;
  /** The connection's plugin, asked for the catalog of its kinds: the runtime's `ResourceClient.Catalog`. */
  readonly catalog: KindsClient['catalog'];
  /** What the person chose of the probable links: the setting `graphHistory.weakLinks`. */
  readonly weakLinks: WeakLinks;
  /** The host's ask for a connection to list its keys again (`graphLinksClient.ts`, which only the host's own tree makes). */
  readonly refreshLinks: (request: RefreshLinksRequest) => Cancellable<RefreshLinksResult>;
};

/** The window shares the read port across sections, but only the current page can grant navigation for its connection. */
export type RelationshipsSlotProps = {
  readonly source: RelationshipsSource;
  readonly request: RelationshipsRequest;
  /** The page's Refresh: the section reads again when it is asked. */
  readonly refreshes: Refreshes;
  /** The page has read its object and shows it now: whatever the history knows of it, it is not gone. */
  readonly present?: boolean | undefined;
  /** Shows a resource in the Graph page. Absent when this page cannot open a recorded resource. Never cache this grant with the window's reads. */
  readonly show?: ((reference: ResourceReference) => GraphShowResultV1) | undefined;
};

const ports = new WeakMap<RelationshipsSource, RelationshipsPort>();

/** The port over a window's sources: one for each, whatever number of sections the window draws. */
export function relationshipsPortOf(source: RelationshipsSource): RelationshipsPort {
  const existing = ports.get(source);
  if (existing !== undefined) {
    return existing;
  }

  const { authority, catalog, weakLinks, refreshLinks } = source;
  const catalogOf = createKindsPort({ catalog });
  const port: RelationshipsPort = {
    kindOf: (plugin, connection, type) => {
      const call = catalog(plugin, { connection });
      const kind = Promise.all([
        authority.resolve(plugin, { route: { connection }, type }),
        call,
      ]).then(([{ target }, { types }]): LinkedKind => {
        const declared = types.find((one) => one.type === type);
        if (declared === undefined) {
          throw new Error('The plugin names no such kind.');
        }

        return {
          authority: target.authority,
          pointRead: declared.queryDimensions.some(({ selectsId }) => selectsId === true),
          sensitive: declared.history?.sensitive === true,
        };
      });
      return cancellable(kind, () => {
        call.cancel();
      });
    },
    weakLinks,
    refreshLinks: (plugin, connection, types) =>
      refreshLinks({
        pluginID: plugin,
        route: { connection },
        ...(types === undefined ? {} : { types }),
      }),
    binding: ({ plugin, connection, reference, walk }, weak) => {
      const resolving = Promise.resolve(
        authority.resolve(plugin, { route: { connection }, type: reference.address.type }),
      );
      return cancellable(
        resolving.then(({ target }): NeighbourhoodBinding => ({
          source: 'graph',
          read: 'neighbourhood',
          request: {
            target: {
              pluginID: plugin,
              route: { connection },
              reference: {
                ...reference,
                address: { ...reference.address, authority: target.authority },
              },
            },
            up: walk?.up ?? STEPS,
            down: walk?.down ?? STEPS,
            ...(walk?.relationships === undefined ? {} : { relationships: walk.relationships }),
            links: weak ? 'all' : 'strong',
          },
        })),
        () => undefined,
      );
    },
    kinds: (plugin, connection) => {
      const call = catalogOf(plugin, connection);
      return cancellable(
        Promise.resolve(call).then(({ names }) => names),
        () => {
          call.cancel();
        },
      );
    },
  };

  ports.set(source, port);
  return port;
}
