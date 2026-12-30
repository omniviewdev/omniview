import {
  skipToken,
  useInfiniteQuery,
  useQuery,
  useQueryClient,
  type QueryClient,
} from '@tanstack/react-query';
import { useCallback, useMemo } from 'react';
import type { EventSource } from '../../plugins/loader/lifecycle';
import { onHostCategories } from '../settings/changes';
import {
  REGISTRIES_CHANGED,
  REGISTRY_DIRECTORY_KEY,
  REGISTRY_SETTINGS_CATEGORY,
} from '../registryDirectory';
import {
  channelOf,
  releaseId,
  type CatalogPlugin,
  type RegistryClient,
  type RegistryRef,
} from './core/catalog';

const FRESH_FOR = 5 * 60_000;
export const registryReadOptions = {
  staleTime: FRESH_FOR,
  retry: false,
  refetchOnWindowFocus: false,
  networkMode: 'always',
} as const;
export const registryKey = ['plugins-registry'] as const;
export const catalogKey = [...registryKey, 'catalog'] as const;
const IDLE_CATALOG = ['plugins-registry-idle', 'catalog'] as const;

export function registryQueryScope(registry: RegistryRef | undefined) {
  return registry === undefined || registry.builtin
    ? registryKey
    : ([...registryKey, 'registry', registry.source] as const);
}

const EMPTY_CATALOG: ReadonlyMap<string, CatalogPlugin> = new Map();
// A disabled observer must not attach to the previous listing's populated cache entry.
const IDLE_RECOMMENDATION = ['plugins-registry-idle', 'recommendation'] as const;
const IDLE_HISTORY = ['plugins-registry-idle', 'versions'] as const;
const IDLE_OFFERED = ['plugins-registry-idle', 'offered'] as const;

export type Catalog = {
  readonly entries: ReadonlyMap<string, CatalogPlugin>;
  readonly loading: boolean;
  readonly fetching: boolean;
  readonly failed: boolean;
  /** What the host says of why a configured registry could not be read, where it failed. */
  readonly reason: string | undefined;
  readonly fetchedAt: number;
  readonly refresh: () => void;
};

/** Cache ownership follows the window, including when the Plugins tab is closed. */
export function watchRegistryCache(queryClient: QueryClient, events: EventSource): () => void {
  const refreshDirectory = () => {
    void queryClient.invalidateQueries(
      { queryKey: REGISTRY_DIRECTORY_KEY },
      { cancelRefetch: false },
    );
  };

  // The new source stamp gives edited registries fresh query keys. Do not
  // refetch the stale stamp while the directory update is still in flight.
  const stopRegistries = events.On(REGISTRIES_CHANGED, refreshDirectory);
  const stopSettings = onHostCategories(events, [REGISTRY_SETTINGS_CATEGORY], () => {
    void queryClient.resetQueries({ queryKey: registryKey });
    refreshDirectory();
  });
  return () => {
    stopRegistries();
    stopSettings();
  };
}

export function useRefreshRegistry(): () => void {
  const queryClient = useQueryClient();
  return useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: registryKey }, { cancelRefetch: false });
    void queryClient.invalidateQueries(
      { queryKey: REGISTRY_DIRECTORY_KEY },
      { cancelRefetch: false },
    );
  }, [queryClient]);
}

export function useRegistryCatalog(
  client: RegistryClient | undefined,
  capability?: string,
): Catalog {
  const scope = registryQueryScope(client?.registry);
  const { data, error, isPending, isFetching, isError, dataUpdatedAt } = useQuery({
    ...registryReadOptions,
    queryKey:
      client === undefined
        ? IDLE_CATALOG
        : scope === registryKey
          ? catalogKey
          : [...scope, 'catalog'],
    queryFn: client === undefined ? skipToken : client.catalog,
  });
  const entries = useMemo(() => {
    if (data === undefined || data.length === 0) {
      return EMPTY_CATALOG;
    }

    const matches = new Map<string, CatalogPlugin>();
    for (const entry of data) {
      if (capability === undefined || entry.capabilities?.includes(capability) === true) {
        matches.set(entry.id, entry);
      }
    }

    return matches;
  }, [data, capability]);
  const refresh = useRefreshRegistry();
  // A configured registry is refused in fixed sentences of the host (`registryReadError`). What the primary one throws can quote a response, and is never shown.
  const reason =
    client?.registry !== undefined && !client.registry.builtin && error instanceof Error
      ? error.message
      : undefined;
  return {
    entries,
    loading: client !== undefined && isPending,
    fetching: isFetching,
    failed: isError,
    reason,
    fetchedAt: dataUpdatedAt,
    refresh,
  };
}

export function useRecommendation(
  client: RegistryClient | undefined,
  id: string,
  installedChannel: string,
  channel = '',
) {
  return useQuery({
    ...registryReadOptions,
    queryKey:
      client === undefined
        ? IDLE_RECOMMENDATION
        : [...registryQueryScope(client.registry), 'recommendation', id, installedChannel, channel],
    queryFn:
      client === undefined
        ? skipToken
        : async ({ signal }) => client.releases(id, channel, 0, signal),
  });
}

export function useReleaseHistory(
  client: RegistryClient | undefined,
  id: string,
  installedChannel: string,
  channel = '',
) {
  return useInfiniteQuery({
    ...registryReadOptions,
    queryKey:
      client === undefined
        ? IDLE_HISTORY
        : [...registryQueryScope(client.registry), 'versions', id, installedChannel, channel],
    queryFn:
      client === undefined
        ? skipToken
        : async ({ pageParam, signal }) => client.releases(id, channel, pageParam, signal),
    initialPageParam: 1,
    getNextPageParam: (last, pages, page) => {
      const versions = last.versions;
      if (last.more !== true || versions.length === 0) {
        return undefined;
      }

      const repeated = pages.some(
        (earlier, i) =>
          i < pages.length - 1 &&
          earlier.versions.length === versions.length &&
          earlier.versions.every((release, index) => {
            const candidate = versions[index];
            return candidate !== undefined && releaseId(release) === releaseId(candidate);
          }),
      );
      return repeated ? undefined : page + 1;
    },
    select: ({ pages: [first, ...rest] }) => {
      if (first === undefined || rest.length === 0) {
        return first;
      }

      const versions = new Map(
        first.versions.map((release) => [releaseId(release), release] as const),
      );
      for (const page of rest) {
        for (const release of page.versions) {
          versions.set(releaseId(release), release);
        }
      }

      return { ...first, versions: Array.from(versions.values()) };
    },
  });
}

/** A release named from outside the page: an update a review asks about. */
export type OfferedRelease = { readonly version: string; readonly channel: string };

// The batch update check searches all history; the page does not follow it further than this.
const OFFERED_PAGES = 10;

/** Reads pages of the release's channel until the release is found; null when the registry does not list it. */
export function useOfferedRelease(
  client: RegistryClient | undefined,
  id: string,
  offered: OfferedRelease | undefined,
) {
  return useQuery({
    ...registryReadOptions,
    queryKey:
      client === undefined || offered === undefined
        ? IDLE_OFFERED
        : [...registryQueryScope(client.registry), 'offered', id, offered.channel, offered.version],
    queryFn:
      client === undefined || offered === undefined
        ? skipToken
        : async ({ signal }) => {
            for (let page = 1; page <= OFFERED_PAGES; page += 1) {
              const history = await client.releases(id, offered.channel, page, signal);
              const release = history.versions.find(
                (item) => item.version === offered.version && channelOf(item) === offered.channel,
              );
              if (release !== undefined) {
                return release;
              }

              if (history.more !== true || history.versions.length === 0) {
                break;
              }
            }

            return null;
          },
  });
}

/** The feature channels of a plugin that are active. `now` asks again, for what is promised of them. */
export function useActiveChannels(client: RegistryClient, id: string, now = false) {
  return useQuery({
    ...registryReadOptions,
    queryKey: [...registryQueryScope(client.registry), 'channels', id],
    queryFn: async () => client.channels(id),
    refetchOnMount: now ? 'always' : true,
  });
}

export function usePluginReadme(client: RegistryClient, id: string) {
  return useQuery({
    ...registryReadOptions,
    queryKey: [...registryQueryScope(client.registry), 'readme', id],
    queryFn: async () => client.readme(id),
  });
}
