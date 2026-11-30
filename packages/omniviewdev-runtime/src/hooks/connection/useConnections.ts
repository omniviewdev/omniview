import { useQuery, useQueryClient, keepPreviousData, type QueryClient } from '@tanstack/react-query';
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

/**
 * The plugins whose connection sync a window's query client follows. It is followed for as long as the client lives, not while a component that reads the list is drawn: the shell keeps a page alive while it is hidden, with none of its
 * effects running, and a rename (the host tells every window the plugin's list when a person gives a connection a name) or a refresh that the host tells then must be in what the page reads when it is shown again.
 */
const followed = new WeakMap<QueryClient, Set<string>>();

function follow(queryClient: QueryClient, plugin: string): void {
  const plugins = followed.get(queryClient) ?? new Set<string>();
  followed.set(queryClient, plugins);
  if (plugins.has(plugin)) {
    return;
  }

  plugins.add(plugin);
  Events.On(`${plugin}/connection/sync`, (ev: Events.WailsEvent) => {
    const connections = ev.data as Connection[];
    console.log('got update to connections', connections);
    queryClient.setQueryData(connectionListQueryKey(plugin), connections);
  });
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

  return {
    connections,
  };
};
