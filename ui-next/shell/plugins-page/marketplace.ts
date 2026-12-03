import { skipToken, useInfiniteQuery, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { useCallback, useMemo } from 'react';
import type { EventSource } from '../../plugins/host/lifecycle';
import { releaseId, type CatalogPlugin, type Marketplace } from './core/catalog';

const FRESH_FOR = 5 * 60_000;
export const marketplaceReadOptions = { staleTime: FRESH_FOR, retry: false, refetchOnWindowFocus: false, networkMode: 'always' } as const;
export const marketplaceKey = ['plugins-marketplace'] as const;
export const catalogKey = [...marketplaceKey, 'catalog'] as const;
const EMPTY_CATALOG: ReadonlyMap<string, CatalogPlugin> = new Map();
// A disabled observer must not attach to the previous listing's populated cache entry.
const IDLE_RECOMMENDATION = ['plugins-marketplace-idle', 'recommendation'] as const;
const IDLE_HISTORY = ['plugins-marketplace-idle', 'versions'] as const;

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

export function useRecommendation(client: Marketplace | undefined, id: string, installedChannel: string) {
  return useQuery({
    ...marketplaceReadOptions,
    queryKey: client === undefined ? IDLE_RECOMMENDATION : [...marketplaceKey, 'recommendation', id, installedChannel],
    queryFn: client === undefined ? skipToken : async ({ signal }) => client.releases(id, '', 0, signal),
  });
}

export function useReleaseHistory(client: Marketplace | undefined, id: string, installedChannel: string, channel = '') {
  return useInfiniteQuery({
    ...marketplaceReadOptions,
    queryKey: client === undefined ? IDLE_HISTORY : [...marketplaceKey, 'versions', id, installedChannel, channel],
    queryFn: client === undefined ? skipToken : async ({ pageParam, signal }) => client.releases(id, channel, pageParam, signal),
    initialPageParam: 1,
    getNextPageParam: (last, pages, page) => {
      const versions = last.versions;
      if (last.more !== true || versions.length === 0) {
        return undefined;
      }

      const repeated = pages.some((earlier, i) => i < pages.length - 1 && earlier.versions.length === versions.length &&
        earlier.versions.every((release, index) => {
          const candidate = versions[index];
          return candidate !== undefined && releaseId(release) === releaseId(candidate);
        }));
      return repeated ? undefined : page + 1;
    },
    select: ({ pages: [first, ...rest] }) => {
      if (first === undefined || rest.length === 0) {
        return first;
      }

      const versions = new Map(first.versions.map((release) => [releaseId(release), release] as const));
      for (const page of rest) {
        for (const release of page.versions) {
          versions.set(releaseId(release), release);
        }
      }

      return { ...first, versions: Array.from(versions.values()) };
    },
  });
}

export function usePluginReadme(client: Marketplace, id: string) {
  return useQuery({ ...marketplaceReadOptions, queryKey: [...marketplaceKey, 'readme', id], queryFn: async () => client.readme(id) });
}
