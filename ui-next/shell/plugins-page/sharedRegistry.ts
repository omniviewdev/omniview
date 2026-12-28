import { skipToken, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useMemo, useRef } from 'react';
import type { ConfiguredRegistry, SharedSignIn } from '../registryDirectory';
import type { CatalogPlugin, RegistryClient } from './core/catalog';
import {
  registryQueryScope,
  registryReadOptions,
  useRefreshRegistry,
  type Catalog,
} from './registry';

// The registry of plugins shared with the person: private ones, that they were invited to test. The host holds the sign-in; the page reads what it says.

export type SharedClient = RegistryClient & {
  readonly listing: () => Promise<{
    readonly plugins: readonly CatalogPlugin[];
    readonly signInRequired: boolean;
  }>;
};

/** What the page asks of the host's sign-in. That it ended is told by `REGISTRIES_CHANGED`. */
export type SharedSource = {
  readonly client: (registry: ConfiguredRegistry) => SharedClient;
  readonly start: () => Promise<SharedSignIn>;
  readonly cancel: () => Promise<void>;
  readonly signOut: () => Promise<void>;
};

export type SharedCatalog = Catalog & {
  /** A member of a publisher sees more after signing in again. */
  readonly signInRequired: boolean;
};

const IDLE = ['plugins-registry-idle', 'shared'] as const;
const EMPTY: ReadonlyMap<string, CatalogPlugin> = new Map();

export function useSharedCatalog(client: SharedClient | undefined): SharedCatalog {
  const queryClient = useQueryClient();
  const { data, error, isPending, isFetching, isError, dataUpdatedAt } = useQuery({
    ...registryReadOptions,
    queryKey: client === undefined ? IDLE : [...registryQueryScope(client.registry), 'catalog'],
    queryFn: client === undefined ? skipToken : client.listing,
  });
  const entries = useMemo(
    () => (data === undefined ? EMPTY : new Map(data.plugins.map((plugin) => [plugin.id, plugin]))),
    [data],
  );
  // Every sign-in has a source of its own. What the last one could read is not kept once it has ended.
  const source = client?.registry?.source;
  const last = useRef(source);
  useEffect(() => {
    if (last.current !== undefined && last.current !== source) {
      queryClient.removeQueries({
        queryKey: registryQueryScope({
          id: '',
          name: '',
          url: '',
          builtin: false,
          source: last.current,
        }),
      });
    }

    last.current = source;
  }, [queryClient, source]);
  const refresh = useRefreshRegistry();
  return {
    entries,
    loading: client !== undefined && isPending,
    fetching: isFetching,
    failed: isError,
    fetchedAt: dataUpdatedAt,
    reason: error instanceof Error ? error.message : undefined,
    signInRequired: data?.signInRequired === true,
    refresh,
  };
}
