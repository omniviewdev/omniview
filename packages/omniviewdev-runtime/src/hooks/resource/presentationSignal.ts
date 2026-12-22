import { Events } from '@wailsio/runtime';
import type { QueryClient, QueryFilters } from '@tanstack/react-query';
import { observeEventsLink } from '../../eventsReconnect';
import type { Catalog, ResourceType } from '../../resource/v2/domain';

/** The host's signal that the presentation hints of a connection's types changed. It carries no hint. */
const PRESENTATION_EVENT = 'resource/catalog/presentation';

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

/** The members of a presentation that name a value of a record are the ones the host can take back. */
function withoutValueHints(type: ResourceType): ResourceType {
  if (!type.presentation) return type;
  const { columns: _columns, createdField: _created, statusField: _status, conditionsField: _conditions, ...rest } = type.presentation;
  return { ...type, presentation: rest };
}

/** The catalogs a change is about. A catalog's key is (plugin, 'resource-v2', 'catalog', route, generation): see `catalogQueryKey`. */
const catalogsOf = ({ pluginId, connectionId }: PresentationChange): QueryFilters => ({
  predicate: ({ queryKey }) => queryKey[1] === 'resource-v2' && queryKey[2] === 'catalog'
    && (!pluginId || (queryKey[0] === pluginId && (queryKey[3] as { connection?: string } | undefined)?.connection === connectionId)),
});

const drop = (client: QueryClient, change: PresentationChange) => client.setQueriesData<Catalog>(catalogsOf(change), (catalog) => catalog && {
  ...catalog,
  types: catalog.types.map((type) => change.type && type.type !== change.type ? type : withoutValueHints(type)),
});

async function apply(client: QueryClient, change: PresentationChange) {
  const filters = catalogsOf(change);
  if (!change.withdrawn) {
    // There is only more to show: a screen that is up keeps its columns, and the next visit reads the catalog again.
    await client.invalidateQueries({ ...filters, refetchType: 'none' });
    return;
  }
  drop(client, change);
  // An answer that is on its way may have been made before the change: it is not taken, and the catalog is read again.
  await client.cancelQueries(filters);
  drop(client, change);
  await client.invalidateQueries(filters);
}

const listening = new WeakSet<QueryClient>();

/**
 * Follow the signal for the catalogs that `client` caches. It is followed before the first catalog is read.
 *
 * A signal that is sent while the events connection is down is lost for good (see `eventsReconnect`). So the hints go
 * as soon as the connection does, and when it is back every catalog is read again.
 */
export function followPresentation(client: QueryClient) {
  if (listening.has(client)) return;
  listening.add(client);
  const follow = (change: PresentationChange) => {
    void apply(client, change).catch((error: unknown) => {
      console.error('Failed to apply a resource presentation change', error);
    });
  };
  Events.On(PRESENTATION_EVENT, (event) => follow(event.data as PresentationChange));
  let lost = false;
  observeEventsLink((link) => {
    if (link === 'down') {
      lost = true;
      drop(client, EVERY_CATALOG);
    } else if (link === 'up' && lost) {
      lost = false;
      follow(EVERY_CATALOG);
    }
  });
}
