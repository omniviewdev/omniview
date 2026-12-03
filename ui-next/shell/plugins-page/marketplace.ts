import { skipToken, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { useCallback, useMemo } from 'react';
import type { EventSource } from '../../plugins/host/lifecycle';
import type { CatalogPlugin, Marketplace } from './core/catalog';

const FRESH_FOR = 5 * 60_000;
export const marketplaceReadOptions = { staleTime: FRESH_FOR, retry: false, refetchOnWindowFocus: false, networkMode: 'always' } as const;
export const marketplaceKey = ['plugins-marketplace'] as const;
export const catalogKey = [...marketplaceKey, 'catalog'] as const;
const EMPTY_CATALOG: ReadonlyMap<string, CatalogPlugin> = new Map();

export type Catalog = {
  readonly entries: ReadonlyMap<string, CatalogPlugin>;
  readonly loading: boolean;
  readonly fetching: boolean;
  readonly failed: boolean;
  readonly fetchedAt: number;
  readonly refresh: () => void;
};

/** Cache ownership follows the window, including when the Plugins tab is closed. */
export function watchMarketplaceCache(queryClient: QueryClient, events: EventSource): () => void {
  return events.On('settings/changed', ({ data }) => {
    if (typeof data === 'object' && data !== null && 'kind' in data && data.kind === 'host') {
      void queryClient.resetQueries({ queryKey: marketplaceKey });
    }
  });
}

export function useMarketplace(client: Marketplace): Catalog {
  const queryClient = useQueryClient();
  const { data, isPending, isFetching, isError, dataUpdatedAt } = useQuery({ ...marketplaceReadOptions, queryKey: catalogKey, queryFn: client.catalog });
  const entries = useMemo(() => {
    if (data === undefined || data.length === 0) {
      return EMPTY_CATALOG;
    }

    return new Map(data.map((entry) => [entry.id, entry]));
  }, [data]);
  const refresh = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: marketplaceKey }, { cancelRefetch: false });
  }, [queryClient]);
  return { entries, loading: isPending, fetching: isFetching, failed: isError, fetchedAt: dataUpdatedAt, refresh };
}

export function useReleaseHistory(client: Marketplace | undefined, id: string, installedChannel: string, channel = '') {
  return useQuery({
    ...marketplaceReadOptions,
    queryKey: [...marketplaceKey, 'versions', id, installedChannel, channel],
    queryFn: client === undefined ? skipToken : async () => client.releases(id, channel),
  });
}

export function usePluginReadme(client: Marketplace, id: string) {
  return useQuery({ ...marketplaceReadOptions, queryKey: [...marketplaceKey, 'readme', id], queryFn: async () => client.readme(id) });
}
