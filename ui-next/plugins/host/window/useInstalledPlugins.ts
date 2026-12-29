import type { PluginRoleOwner } from '@omniviewdev/kit';
import { PluginManager } from '@omniviewdev/runtime/api';
import { Events } from '@omniviewdev/runtime/runtime';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useLayoutEffect, useMemo } from 'react';
import { observeEventsTransport } from '../../../../packages/omniviewdev-runtime/src/eventsReconnect';
import type { ExtensionWindow } from './extensionWindow';
import {
  describePlugins,
  pluginNames,
  pluginsOn,
  pluginsWithoutPage,
  themeRoleOwners,
} from './inventory';
import type { PluginDescriptor } from '../../loader/pluginStore';
import { isNativeWindow } from '../../../shell/core/native';
import { INVENTORY_KEY } from '../../../shell/plugins-page/host';

// The installed plugins whose interface the host should load, read from the host's own inventory. The inventory is polled until the first answer,
// because the backend may not be ready when the window opens (decision R13: startup retries that exist for that reason stay).

const POLL_UNTIL_READ_MS = 2000;

export type Inventory = {
  readonly plugins: readonly PluginDescriptor[];
  /** The ids of the plugins the host says have no page of their own: the store forgets what it holds of them (`PluginStore.retract`). */
  readonly withoutPage?: readonly string[];
  readonly roleOwners: readonly PluginRoleOwner[];
  /** What each installed plugin is called, by its id. */
  readonly names?: ReadonlyMap<string, string>;
  /** The installed plugins that are not turned off (`pluginsOn`). Absent until the host has said. */
  readonly on?: ReadonlySet<string> | undefined;
  /** A plugin that a person installed is there, also one that is turned off. */
  readonly some?: boolean;
  readonly state: 'loading' | 'ready' | 'failed';
  readonly retry: () => void;
};

export function useInstalledPlugins(window: ExtensionWindow): Inventory {
  const queryClient = useQueryClient();
  useLayoutEffect(() => {
    const invalidate = () => {
      // The first list may still be in flight when the events socket opens. Do not
      // coalesce a subscribed read with that earlier, ordinary-pages-only request.
      const filter = { queryKey: INVENTORY_KEY, exact: true };
      void queryClient
        .cancelQueries(filter)
        .then(async () => queryClient.invalidateQueries(filter));
    };

    return window.listen(Events, invalidate, (notify) => {
      if (!isNativeWindow()) {
        return observeEventsTransport(notify);
      }

      notify(true);
      return () => {
        /* The native bridge has no reconnect listener to remove. */
      };
    });
  }, [window, queryClient]);

  const query = useQuery({
    queryKey: INVENTORY_KEY,
    queryFn: async () => window.inventory(async () => (await PluginManager.ListPlugins()) ?? []),
    refetchOnMount: 'always',
    refetchInterval: (current) => (current.state.status === 'success' ? false : POLL_UNTIL_READ_MS),
  });

  // A built-in has no bundle whose load would ask for its backend: the window asks, for each that is on and not started. Until then it serves nothing, and no page lists what it serves.
  useEffect(() => {
    for (const { id, origin, enabled, phase } of query.data ?? []) {
      if (origin === 'builtin' && enabled && phase === 'Installed') {
        PluginManager.LoadPlugin(id, null).catch((error: unknown) => {
          console.warn('[plugins] a built-in did not start', error);
        });
      }
    }
  }, [query.data]);

  const plugins = useMemo(() => describePlugins(query.data ?? []), [query.data]);
  const withoutPage = useMemo(() => pluginsWithoutPage(query.data ?? []), [query.data]);
  const roleOwners = useMemo(() => themeRoleOwners(query.data ?? []), [query.data]);

  const names = useMemo(() => pluginNames(query.data ?? []), [query.data]);

  const on = useMemo(() => query.data && pluginsOn(query.data), [query.data]);
  const some = query.data?.some(({ origin }) => origin !== 'builtin') === true;
  const { refetch } = query;
  const retry = () => {
    void refetch();
  };

  // A read that failed is retried by the poll; "failed" is what the page says meanwhile, with the same retry in hand.
  return {
    plugins,
    withoutPage,
    roleOwners,
    names,
    on,
    some,
    state: query.status === 'success' ? 'ready' : query.status === 'error' ? 'failed' : 'loading',
    retry,
  };
}
