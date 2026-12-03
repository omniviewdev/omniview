import { ListPage, type ListPageProps } from '../../page';
import type { PlaceHost } from './detailScope';
import { useListHeaderMenu, useRowMenu } from './pageMenus';
import type { PluginEntry } from './pluginStore';

type Props<TRow> = Pick<ListPageProps<TRow>, 'definition' | 'source' | 'memory' | 'selection'> & {
  readonly host: PlaceHost;
  /** The installed plugins, by which a contributor is named. */
  readonly entries: readonly PluginEntry[];
  /** What the page's data hook answered: its `headerMenuOutlet` names the point of the header's menu. */
  readonly view: unknown;
};

/**
 * A list page whose owner places a menu point in its rows or its header (EX7b), drawn with the hooks that add what contributors offer. They read the window's navigation, which changes with every tab switch, so they live in this child and not in the component that calls the plugin's
 * data hook (`ListContribution`), which is then not drawn again for a switch. A list that places no point is drawn without it and subscribes to nothing.
 */
export function ListWithMenus<TRow>({ definition, source, memory, host, entries, view, selection }: Props<TRow>) {
  const extendRowMenu = useRowMenu(host, entries, definition, source.rows);
  const extendMenu = useListHeaderMenu(host, entries, view, definition.title);
  // A row's menu takes its point from the row when it opens, so the table is marked with the owner: the places are the menu points it declares.
  const tableData = definition.rowOutlet === undefined ? undefined : { 'data-extension-slot': host.entry.id };
  return <ListPage definition={definition} source={source} memory={memory} extendRowMenu={extendRowMenu} extendMenu={extendMenu} tableData={tableData} selection={selection} />;
}
