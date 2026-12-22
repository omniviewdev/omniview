import { Events } from '@wailsio/runtime';
import type { QueryClient, QueryFilters } from '@tanstack/react-query';
import type { Catalog, ResourceType } from '../../resource/v2/domain';

/** The host's signal that the presentation hints of a connection's types changed. It carries no hint. */
const PRESENTATION_EVENT = 'resource/catalog/presentation';

interface PresentationChange {
  pluginId: string;
  connectionId: string;
  /** The type that changed. Without it, every type of the connection. */
  type?: string;
  /** A hint that was served no longer holds. */
  withdrawn: boolean;
}

/** The members of a presentation that name a value of a record are the ones the host can take back. */
function withoutValueHints(type: ResourceType): ResourceType {
  if (!type.presentation) return type;
  const { columns: _columns, createdField: _created, statusField: _status, conditionsField: _conditions, ...rest } = type.presentation;
  return { ...type, presentation: rest };
}

async function apply(client: QueryClient, change: PresentationChange) {
  // A catalog's key is (plugin, 'resource-v2', 'catalog', route, generation): see `catalogQueryKey`.
  const filters: QueryFilters = {
    queryKey: [change.pluginId, 'resource-v2', 'catalog'],
    predicate: (query) => (query.queryKey[3] as { connection?: string } | undefined)?.connection === change.connectionId,
  };
  if (!change.withdrawn) {
    // There is only more to show: a screen that is up keeps its columns, and the next visit reads the catalog again.
    await client.invalidateQueries({ ...filters, refetchType: 'none' });
    return;
  }
  const drop = () => client.setQueriesData<Catalog>(filters, (catalog) => catalog && {
    ...catalog,
    types: catalog.types.map((type) => change.type && type.type !== change.type ? type : withoutValueHints(type)),
  });
  drop();
  // An answer that is on its way may have been made before the change: it is not taken, and the catalog is read again.
  await client.cancelQueries(filters);
  drop();
  await client.invalidateQueries(filters);
}

const listening = new WeakSet<QueryClient>();

/** Follow the signal for the catalogs that `client` caches. It is followed before the first catalog is read. */
export function followPresentation(client: QueryClient) {
  if (listening.has(client)) return;
  listening.add(client);
  Events.On(PRESENTATION_EVENT, (event) => {
    void apply(client, event.data as PresentationChange).catch((error: unknown) => {
      console.error('Failed to apply a resource presentation change', error);
    });
  });
}
