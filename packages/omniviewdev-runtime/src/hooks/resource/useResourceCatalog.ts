import { skipToken, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { Catalog } from '../../resource/v2/client';
import type { AccessRoute, Catalog as CatalogResult } from '../../resource/v2/domain';
import { presentationAdmission } from './presentationSignal';
import { useConnectionReadiness } from '../connection/useConnectionReadiness';
import { useConnectionGeneration } from './useConnectionGeneration';
import { useConnectionQueryGuard } from './useConnectionQueryGuard';
import { useInResourcePrefetchScope } from './prefetchScope';

/**
 * Who may start a refresh of a catalog that every observer of a route shares.
 *
 * `whenStale` is for a screen that presents or depends on the catalog. A stale
 * or failed catalog is refreshed when such a screen mounts, when the window
 * regains focus and when the network reconnects. The app's QueryClient turns
 * focus refetching off globally, so each observer has to state it.
 *
 * `explicitOnly` is for cells that mount per virtualized row. They load a
 * missing catalog once, and otherwise follow refreshes that something else
 * starts: an invalidation, an explicit refetch, a screen, or a new connection
 * generation. Row mounts never refresh a stale catalog and never retry a failed
 * one, so scrolling cannot turn a slow or failing catalog into a request storm.
 */
export type CatalogRefresh = 'whenStale' | 'explicitOnly';

/** The catalog's cache key: one entry per route and connection generation. */
export const catalogQueryKey = (
  pluginID: string,
  route: AccessRoute,
  generation: number | undefined,
) => [pluginID, 'resource-v2', 'catalog', route, generation] as const;

// Revisions that resolves reported while their catalog was still being fetched, by client and query hash.
const awaitedRevisions = new WeakMap<
  QueryClient,
  Map<string, { revision: string; unsubscribe: () => void }>
>();

/**
 * A resolved target names the catalog revision it was admitted under. A cached catalog of another
 * revision is out of date: mark it stale, and refetch it when a screen observes it. Within one
 * revision the cached catalog is never refetched, so opening pages reads no catalog.
 *
 * A catalog still being fetched when the resolve reports its revision may have been read before
 * that revision existed. The revision is remembered, and the catalog is invalidated if the fetch
 * settles on another one, so a stale result never sticks.
 */
export function fenceCatalogRevision(
  client: QueryClient,
  pluginID: string,
  route: AccessRoute,
  generation: number | undefined,
  revision: string,
) {
  const queryKey = catalogQueryKey(pluginID, route, generation);
  const cache = client.getQueryCache();
  const query = cache.find<CatalogResult>({ queryKey, exact: true });
  const cached = query?.state.data;
  if (cached) {
    if (cached.revision !== revision) void client.invalidateQueries({ queryKey, exact: true });
    return;
  }
  if (!query || query.state.fetchStatus !== 'fetching') return;
  let awaited = awaitedRevisions.get(client);
  if (!awaited) awaitedRevisions.set(client, (awaited = new Map()));
  const pending = awaited.get(query.queryHash);
  if (pending) {
    pending.revision = revision;
    return;
  }
  const entry = {
    revision,
    unsubscribe: cache.subscribe((event) => {
      if (event.query !== query) return;
      if (event.type === 'removed') {
        entry.unsubscribe();
        awaited.delete(query.queryHash);
      } else if (event.type === 'updated' && event.action.type === 'success') {
        entry.unsubscribe();
        awaited.delete(query.queryHash);
        if (query.state.data?.revision !== entry.revision)
          void client.invalidateQueries({ queryKey, exact: true });
      }
    }),
  };
  awaited.set(query.queryHash, entry);
}

/**
 * One catalog query per route and connection generation.
 *
 * The readiness generation changes whenever the connection is restarted,
 * reconfigured or lost, which is when the native client behind a route can be
 * replaced. A cached catalog is therefore never served across such a change, even
 * though the connection ID stays the same, and a response that is still in flight
 * across one is rejected by the connection query guard.
 *
 * Within a generation a loaded catalog stays fresh until its revision is fenced (see
 * `fenceCatalogRevision`) or something invalidates it, so switching pages never refetches it.
 */
export function useResourceCatalog<TData>({
  pluginID,
  route,
  enabled,
  refresh,
  select,
}: {
  /** The plugin whose catalog is read, already resolved. */
  pluginID: string;
  route: AccessRoute;
  enabled: boolean;
  refresh: CatalogRefresh;
  select: (catalog: CatalogResult) => TData;
}) {
  const client = useQueryClient();
  const readiness = useConnectionReadiness({ pluginID, connectionID: route.connection, enabled });
  const guardQuery = useConnectionQueryGuard(pluginID, route.connection);
  const generation = useConnectionGeneration(pluginID, route.connection, enabled);
  const queryEnabled =
    enabled &&
    !!pluginID &&
    !!route.connection &&
    readiness.phase === 'connected' &&
    generation !== undefined;
  // A cell never starts a refresh by mounting, regaining focus or reconnecting, and never retries a failed catalog.
  const startsRefresh = refresh === 'whenStale';
  const speculative = useInResourcePrefetchScope();
  return useQuery({
    queryKey: catalogQueryKey(pluginID, route, generation),
    queryFn: queryEnabled
      ? async ({ signal, queryKey }) => {
          // Taken before the read is made: what it takes out of the answer is decided by what happened since.
          const admit = presentationAdmission(client);
          return admit(await guardQuery(queryKey, signal, () => Catalog(pluginID, { route })));
        }
      : skipToken,
    select,
    enabled: queryEnabled,
    retry: false,
    staleTime: Infinity,
    refetchOnMount: startsRefresh,
    refetchOnWindowFocus: startsRefresh,
    refetchOnReconnect: startsRefresh,
    // Retrying a failed initial load clears the visible screen's error while the shared query is pending.
    retryOnMount: startsRefresh && !speculative,
  });
}
