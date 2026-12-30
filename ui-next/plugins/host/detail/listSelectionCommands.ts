import { useLayoutEffect, useMemo, useRef } from 'react';
import { getConnectionReadinessGeneration } from '../../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';
import type { ListSelectionAction } from '../../../page/selection';
import type { ListSelectionActionV1, ScopeSelectionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { PluginSource } from '../../loader/pluginSource';
import { placeNow, type PlaceHost } from './detailScope';
import { useRunPageCommand } from './pageFailures';

/** Publish command metadata without reading selected rows. A press or retry reads the committed page and visit. */
export function useListSelectionCommands<TRow>(
  actions: ReadonlyArray<ListSelectionActionV1<TRow>> | undefined,
  host: PlaceHost,
  plugins: PluginSource,
  readIn: string | undefined,
  scope: readonly ScopeSelectionV1[] | undefined,
) {
  const { entry, route, tabs, tabId, connections } = host;
  const held = useRef<{
    actions: ReadonlyMap<string, ListSelectionActionV1<TRow>>;
    readIn: typeof readIn;
    scope: typeof scope;
  } | null>(null);
  const run = useRunPageCommand(entry.id);
  const offered = useMemo(() => {
    if (!actions?.length) {
      return undefined;
    }

    const unique = new Map<string, ListSelectionActionV1<TRow>>();
    for (const action of actions) {
      if (!unique.has(action.id)) {
        unique.set(action.id, action);
      }
    }

    return unique;
  }, [actions]);

  useLayoutEffect(() => {
    held.current = offered === undefined ? null : { actions: offered, readIn, scope };
    return () => {
      held.current = null;
    };
  }, [offered, readIn, scope]);

  return useMemo<ReadonlyArray<ListSelectionAction<TRow>> | undefined>(() => {
    if (offered === undefined) {
      return undefined;
    }

    return Array.from(offered.values(), ({ id, label, icon, disabledReason, busy }) => ({
      id: `@plugin/${id}`,
      label,
      icon,
      disabledReason,
      busy,
      onSelect(batch) {
        // Generic commands are not Delete: the page decides whether its ready rows need a connection.
        const place = placeNow({ entry, route, tabs, tabId, connections }, true);
        if (place === undefined) {
          return;
        }

        const generation =
          readIn === undefined ? undefined : getConnectionReadinessGeneration(entry.id, readIn);
        const enabled = ():
          | { readonly onSelect: (rows: readonly TRow[]) => unknown }
          | undefined => {
          const latest = held.current;
          if (
            latest === null ||
            latest.scope !== scope ||
            latest.readIn !== readIn ||
            !place.current() ||
            !plugins.getSnapshot().includes(entry) ||
            tabs.getSnapshot().tabs[tabId]?.location !== place.visit.location ||
            (readIn !== undefined &&
              getConnectionReadinessGeneration(entry.id, readIn) !== generation)
          ) {
            return undefined;
          }

          const action = latest.actions.get(id);
          return (action?.disabledReason?.trim() ?? '') === '' ? action : undefined;
        };

        const { current } = batch;
        let first: readonly TRow[] | undefined = batch.rows;
        run(
          {
            id,
            label,
            onSelect: () => {
              const action = enabled();
              if (action === undefined) {
                return;
              }

              const rows = first ?? current();
              first = undefined;
              return rows === undefined ? undefined : action.onSelect(rows);
            },
          },
          () => enabled() !== undefined && current() !== undefined,
        );
      },
    }));
  }, [offered, entry, route, tabs, tabId, connections, plugins, readIn, scope, run]);
}
