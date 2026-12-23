import { Events } from '@wailsio/runtime';
import type { Query, QueryClient } from '@tanstack/react-query';
import { observeEventsLink } from '../../eventsReconnect';
import { CatalogType } from '../../resource/v2/client';
import type { AccessRoute, Catalog, ResourceType } from '../../resource/v2/domain';
import { fenceCatalogRevision } from './useResourceCatalog';

/** The host's signal that the presentation hints of a connection's types changed. It carries no hint. */
const PRESENTATION_EVENT = 'resource/catalog/presentation';
/** The host's signal that a connection's catalog has another revision: a type came or went. */
const REVISION_EVENT = 'resource/catalog/revision';

interface PresentationChange {
  /** Empty in what a page of a browser is told, which names nothing: every catalog may have changed. */
  pluginId: string;
  connectionId: string;
  /** The type that changed. Without it, every type of the connection. */
  type?: string;
  /** A hint that was served no longer holds. */
  withdrawn: boolean;
}

const EVERY_CATALOG: PresentationChange = { pluginId: '', connectionId: '', withdrawn: true };

/**
 * What the host can take back of a type: the members of its presentation that name a value of a record, and what it
 * found of the type's write-only values.
 */
function withoutValueHints(type: ResourceType): ResourceType {
  if (!type.presentation && !type.writeOnly) return type;
  const { writeOnly: _writeOnly, presentation, ...kept } = type;
  if (!presentation) return kept;
  const { columns: _columns, createdField: _created, statusField: _status, conditionsField: _conditions, statusConditions: _words, ...rest } = presentation;
  return { ...kept, presentation: rest };
}

/** The catalogs a change is about. A catalog's key is (plugin, 'resource-v2', 'catalog', route, generation): see `catalogQueryKey`. */
const catalogsOf = ({ pluginId, connectionId }: PresentationChange, onlyHeld = false) => ({
  predicate: ({ queryKey, state }: Query) => queryKey[1] === 'resource-v2' && queryKey[2] === 'catalog' && (!onlyHeld || state.data !== undefined)
    && (!pluginId || (queryKey[0] === pluginId && (queryKey[3] as { connection?: string } | undefined)?.connection === connectionId)),
});

const withoutHintsOf = (catalog: Catalog, only?: string): Catalog => ({
  ...catalog,
  types: catalog.types.map((type) => only && type.type !== only ? type : withoutValueHints(type)),
});

const drop = (client: QueryClient, change: PresentationChange, catalogs = catalogsOf(change)) =>
  client.setQueriesData<Catalog>(catalogs, (catalog) => catalog && withoutHintsOf(catalog, change.type));

/** The last change of each type that a catalog was told of: an answer that was asked for before it is not taken. */
const lastChanges = new WeakMap<Query, Map<string, PresentationChange>>();

/** Reads the one type that changed into the catalog that holds the others, which says the same as reading them all again. */
async function readType(client: QueryClient, query: Query, change: PresentationChange, type: string) {
  let changes = lastChanges.get(query);
  if (!changes) lastChanges.set(query, changes = new Map());
  changes.set(type, change);
  const admit = presentationAdmission(client);
  const answer = await CatalogType(change.pluginId, query.queryKey[3] as AccessRoute, type).catch(() => undefined);
  if (changes.get(type) !== change) return;
  changes.delete(type);
  // A query that the cache has let go is not written to: that would put its old catalog back under the key.
  if (client.getQueryCache().get(query.queryHash) !== query) return;
  const held = query.state.data as Catalog | undefined;
  const read = answer?.types[0];
  if (!held || !read || answer.revision !== held.revision) {
    await client.invalidateQueries({ queryKey: query.queryKey, exact: true });
    return;
  }
  client.setQueryData<Catalog>(query.queryKey, admit({ ...held, types: held.types.map((each) => each.type === type ? read : each) }));
}

async function apply(client: QueryClient, change: PresentationChange) {
  const { type, withdrawn } = change;
  if (withdrawn) drop(client, change);
  // A catalog that is held, and is not being read, needs only the type that changed.
  const oneType = new Set(type ? client.getQueryCache().findAll(catalogsOf(change, true)).filter(({ state }) => state.fetchStatus === 'idle' && !state.isInvalidated) : []);
  const { predicate } = catalogsOf(change);
  const whole = { predicate: (query: Query) => predicate(query) && !oneType.has(query) };
  // Emptied and not forgotten: a read of one type that is on its way holds the map, and finds its change gone from it.
  for (const query of client.getQueryCache().findAll(whole)) lastChanges.get(query)?.clear();
  // Asked for at once, so that this change outdates a read that is on its way, and a later one finds the read it has to outdate.
  const reads = [...oneType].map(async (query) => readType(client, query, change, type!));
  // An answer that is on its way may have been made before the change: it is not taken, and the catalog is read again.
  // What a screen does with more to show is its own to decide.
  await client.cancelQueries(whole);
  // Cancelling puts back what a query held before its read.
  if (withdrawn) drop(client, change, whole);
  await Promise.all([client.invalidateQueries(whole), ...reads]);
}

/** Another revision of a connection's catalog: what a screen shows of an older one is read again. A page of a browser is told no names, and reads whatever it shows. */
function revised(client: QueryClient, change: { pluginId: string; connectionId: string; revision: string }) {
  if (!change.pluginId) {
    void client.invalidateQueries(catalogsOf(EVERY_CATALOG));
    return;
  }
  for (const { queryKey } of client.getQueryCache().findAll(catalogsOf({ ...change, withdrawn: false }))) {
    fenceCatalogRevision(client, change.pluginId, queryKey[3] as AccessRoute, queryKey[4] as number | undefined, change.revision);
  }
}

/** What the window knows of its events connection, which is what says whether an answer's hints can be kept. */
interface Delivery {
  /** Counts the times the connection went or came back. */
  generation: number;
  connected: boolean;
}

const following = new WeakMap<QueryClient, Delivery>();

/** The signal is followed, and the connection watched, from the first catalog that `client` reads. */
function follow(client: QueryClient): Delivery {
  const followed = following.get(client);
  if (followed) return followed;
  const delivery: Delivery = { generation: 0, connected: true };
  following.set(client, delivery);
  const report = (error: unknown) => console.error('Failed to apply a resource presentation change', error);
  Events.On(PRESENTATION_EVENT, (event) => {
    void apply(client, event.data as PresentationChange).catch(report);
  });
  Events.On(REVISION_EVENT, (event) => {
    revised(client, event.data as PresentationChange & { revision: string });
  });
  observeEventsLink((link) => {
    if (link === 'down' && delivery.connected) {
      delivery.connected = false;
      delivery.generation++;
      // Reads in flight are stopped where there is something to keep showing. A first read is left to answer: its hints
      // are not taken, and it is read again with the rest.
      drop(client, EVERY_CATALOG);
      // Cancelling puts back what a query held before its read, so the hints are dropped again.
      void client.cancelQueries(catalogsOf(EVERY_CATALOG, true)).then(() => drop(client, EVERY_CATALOG)).catch(report);
    } else if (link === 'up' && !delivery.connected) {
      delivery.connected = true;
      delivery.generation++;
      void apply(client, EVERY_CATALOG).catch(report);
    }
  });
  return delivery;
}

/**
 * Called before a catalog is read, it answers what takes the value hints out of that read's answer unless the events
 * connection was up when the read was made and has stayed up since.
 *
 * A signal that is sent while the connection is down is lost for good (see `eventsReconnect`), so no hint that was read
 * under a gap can be trusted to be withdrawn. Hints come back only from a read made after the connection is back.
 */
export function presentationAdmission(client: QueryClient): (catalog: Catalog) => Catalog {
  const delivery = follow(client);
  const { generation, connected } = delivery;
  return (catalog) => connected && delivery.generation === generation ? catalog : withoutHintsOf(catalog);
}
