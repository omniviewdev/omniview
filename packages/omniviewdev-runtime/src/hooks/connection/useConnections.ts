import {
  useQuery,
  useQueryClient,
  keepPreviousData,
  hashKey,
  type QueryClient,
} from '@tanstack/react-query';
import { ListConnections } from '../../resource/v2/client';
import type { Connection } from '../../bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';
import { useNotifications } from '../../activity/context';
import { createErrorHandler } from '../../errors/parseAppError';
import { Events } from '@wailsio/runtime';
import React from 'react';
import { useResolvedPluginId } from '../useResolvedPluginId';

export type UseConnectionsOptions = {
  /**
   * The name of the plugin we're interacting with
   */
  plugin?: string;
};

/** Stable query key factory for connection list queries. */
export const connectionListQueryKey = (plugin: string) => [plugin, 'connection', 'list'];

/** The plugins whose connection sync a query client follows. */
const followed = new WeakMap<QueryClient, Set<string>>();

/**
 * Keeps the cached list of a plugin's connections in step with the host for as long as the client holds it, not only while a component that reads it is drawn: the shell keeps a page alive and hidden with its effects off, and a
 * rename the host tells then must be what the page reads when it is shown again. The listener goes when the client drops the list.
 */
function follow(client: QueryClient, plugin: string): void {
  const plugins = followed.get(client) ?? new Set<string>();
  followed.set(client, plugins);
  if (plugins.has(plugin)) {
    return;
  }

  const key = connectionListQueryKey(plugin);
  const hash = hashKey(key);
  const stopEvents = Events.On(`${plugin}/connection/sync`, (event: Events.WailsEvent) => {
    // A read that began before the host told this list would answer after it with the older one.
    void client.cancelQueries({ queryKey: key, exact: true });
    client.setQueryData(key, event.data as Connection[]);
  });
  const stopCache = client.getQueryCache().subscribe((event) => {
    if (event.type === 'removed' && event.query.queryHash === hash) {
      stopEvents();
      stopCache();
      plugins.delete(plugin);
    }
  });
  plugins.add(plugin);
}

/**
 * Get and retreive connections from a plugin's connection manager..
 */
export const useConnections = ({ plugin: explicitPlugin }: UseConnectionsOptions) => {
  const plugin = useResolvedPluginId(explicitPlugin);
  const queryClient = useQueryClient();
  const { notify } = useNotifications();

  const queryKey = connectionListQueryKey(plugin);

  // Follow the sync of connections from the backend.
  React.useEffect(() => {
    follow(queryClient, plugin);
  }, [queryClient, plugin]);

  // === Queries === //

  const connections = useQuery({
    queryKey,
    queryFn: async () => {
      try {
        const result = await ListConnections(plugin);
        return result;
      } catch (error) {
        console.log(error);
        createErrorHandler(notify, 'Failed to load connections')(error);
      }

      return [];
    },
    staleTime: 30_000,
    placeholderData: keepPreviousData,
  });

  return { connections };
};
