import { useCallback, useLayoutEffect, useMemo, useRef, type ReactElement } from 'react';
import type { ListPageDefinition, ListPageProps } from '../../page';
import type { ContextV1 } from '../contract/v1';
import type { PluginSource } from './contributions';
import { placeNow, type PlaceHost } from './detailScope';
import { useGuardedHeader } from './pageFailures';
import { useListHeaderMenu, useRowMenu } from './pageMenus';
import type { PluginEntry } from './pluginStore';

type Props<TRow> = {
  readonly definition: ListPageDefinition<TRow>;
  readonly rows: readonly TRow[] | undefined;
  readonly menuScope: string | undefined;
  readonly host: PlaceHost;
  readonly plugins: PluginSource;
  readonly context: ContextV1;
  readonly verifyFilter: (() => boolean) | undefined;
  /** The installed plugins, by which a contributor is named. */
  readonly entries: readonly PluginEntry[];
  /** What the page's data hook answered: its `headerMenuOutlet` names the point of the header's menu. */
  readonly view: unknown;
  readonly children: (menus: Pick<ListPageProps<TRow>, 'extendMenu' | 'extendRowMenu' | 'tableData'> & { readonly commands: ListPageDefinition<TRow>['commands'] }) => ReactElement;
};

/**
 * Keep the list frame mounted while authorization changes. Menu hooks read window navigation here,
 * below the plugin's data hook. Outlets see no rows or header view while blocked.
 */
export function ListWithMenus<TRow>({ definition, rows, menuScope, host, plugins, context, verifyFilter, entries, view, children }: Props<TRow>) {
  const { entry, route, tabs, tabId, connections } = host;
  const readable = rows !== undefined;
  const scope = useMemo(() => readable ? { menuScope, entry, route, context } : undefined, [readable, menuScope, entry, route, context]);
  const committed = useRef<{ readonly scope: NonNullable<typeof scope>; readonly verifyFilter: Props<TRow>['verifyFilter'] } | undefined>(undefined);
  useLayoutEffect(() => {
    committed.current = scope === undefined ? undefined : { scope, verifyFilter };
    return () => {
      committed.current = undefined;
    };
  }, [scope, verifyFilter]);

  // A toast can outlive its visit. Its Retry must stay bound to the scope that admitted it.
  const capture = useCallback(() => {
    if (scope === undefined || committed.current?.scope !== scope) {
      return undefined;
    }

    const place = placeNow({ entry, route, tabs, tabId, connections }, true);
    return place === undefined ? undefined : () => {
      const latest = committed.current;
      return latest?.scope === scope && place.current() && tabs.getSnapshot().tabs[tabId]?.location === place.visit.location
        && plugins.getSnapshot().includes(entry) && latest.verifyFilter?.() !== false;
    };
  }, [scope, entry, route, tabs, tabId, connections, plugins]);
  const commands = useGuardedHeader(readable ? definition.commands : undefined, entry.id, capture);
  const extendRowMenu = useRowMenu(host, entries, definition, rows, menuScope);
  const extendMenu = useListHeaderMenu(host, entries, rows === undefined ? undefined : view, definition.title, menuScope);
  // A row's menu takes its point from the row when it opens, so the table is marked with the owner.
  const tableData = extendRowMenu === undefined ? undefined : { 'data-extension-slot': host.entry.id };
  return children({ commands, extendRowMenu, extendMenu, tableData });
}
