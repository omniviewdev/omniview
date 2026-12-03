import type { ReactElement } from 'react';
import type { ListPageDefinition, ListPageProps } from '../../page';
import type { PlaceHost } from './detailScope';
import { useGuardedHeader } from './pageFailures';
import { useListHeaderMenu, useRowMenu } from './pageMenus';
import type { PluginEntry } from './pluginStore';

type Props<TRow> = {
  readonly definition: ListPageDefinition<TRow>;
  readonly rows: readonly TRow[] | undefined;
  readonly menuScope: string | undefined;
  readonly host: PlaceHost;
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
export function ListWithMenus<TRow>({ definition, rows, menuScope, host, entries, view, children }: Props<TRow>) {
  const commands = useGuardedHeader(rows === undefined ? undefined : definition.commands, host.entry.id);
  const extendRowMenu = useRowMenu(host, entries, definition, rows, menuScope);
  const extendMenu = useListHeaderMenu(host, entries, rows === undefined ? undefined : view, definition.title, menuScope);
  // A row's menu takes its point from the row when it opens, so the table is marked with the owner.
  const tableData = extendRowMenu === undefined ? undefined : { 'data-extension-slot': host.entry.id };
  return children({ commands, extendRowMenu, extendMenu, tableData });
}
