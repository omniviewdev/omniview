import { Text, type DataTableColumn } from '@omniviewdev/kit';
import { useMemo } from 'react';
import type {
  ContextV1,
  FrameV1,
  ListPageV1,
  ListPageViewV1,
  ListSource,
  OverviewPageV1,
  ScopeDimensionV1,
  ShellScopeFace,
} from '@omniviewdev/runtime/ui/pages/v1';
import { connectionFace, useChosenConnection, type PageConnection } from './connection';
import {
  connectionOverviewPage,
  itemsFrame,
  itemsOf,
  type ConnectionItem,
} from './connection-pages';

// The scope fixture's list of items (SC1): the list of the connections fixture with ONE dimension, zones, whose face the page places in its lane and whose rows depend on what the host tells the page (`context.scope`). The backend lists no zone
// (`../connections-process` implements no `ScopeValues`: the host's read of the dimension is refused as unsupported, and the picker of the face takes a typed name), so the zone of each item is the page's own data, and a name no item is in lists no row.

/** The dimension the plugin declares, in neutral words. */
export const ZONES: ScopeDimensionV1 = {
  dimension: 'zone',
  label: 'Zones',
  icon: 'layers',
  words: { all: 'All zones', other: 'zones', search: 'Search zones', empty: 'No zones' },
};

/** The zone each item is in, by the item's name (the two connections' items, `../connections-process`): the page's own data. */
export const ZONE_OF: Readonly<Record<string, string>> = {
  'orders-api': 'inner',
  'ledger-sync': 'inner',
  'billing-sync': 'outer',
  'harbor-gate': 'outer',
  'tide-table': 'inner',
  'keel-check': 'outer',
};

export type ScopedItem = ConnectionItem & { readonly zone: string };

/** The rows that are in the zones the host says are chosen: every row for a scope that says none, or says every zone, or is the scope of another dimension (the dimension is read by its name). */
export function zoneItemsOf(
  rows: readonly ConnectionItem[],
  scope: ContextV1['scope'],
): readonly ScopedItem[] {
  const zones = scope?.find((each) => each.dimension === ZONES.dimension);
  return rows
    .map((row): ScopedItem => ({ ...row, zone: ZONE_OF[row.name] ?? 'none' }))
    .filter(
      (row) => zones === undefined || zones.match === 'any' || zones.values.includes(row.zone),
    );
}

/** The face of the dimension, as the plugin writes it: its own text, which only a host that predates the scope draws, and the cue that says what the choice does not do on this page. */
const ZONE_FACE: ShellScopeFace = {
  label: 'Zones',
  icon: 'layers',
  text: ZONES.words.all,
  dimension: ZONES.dimension,
  cue: 'Narrows this list, not the Overview page',
};

/** How the page sits in the frame: the list of items' own, with the face of the dimension after the face that says the connection. */
export function scopedFrame(connection: Pick<PageConnection, 'named' | 'pending'>): FrameV1 {
  return { ...itemsFrame(connection), scope: [connectionFace(connection), ZONE_FACE] };
}

const COLUMNS: ReadonlyArray<DataTableColumn<ScopedItem>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'flex',
    width: 160,
    text: (row) => row.name,
    cell: (row) => <Text>{row.name}</Text>,
    sortKey: (row) => row.name,
  },
  {
    id: 'zone',
    header: 'Zone',
    fit: 'fixed',
    width: 96,
    cell: (row) => <Text tone="muted">{row.zone}</Text>,
    sortKey: (row) => row.zone,
  },
  {
    id: 'connection',
    header: 'Connection',
    fit: 'fixed',
    width: 140,
    cell: (row) => <Text tone="muted">{row.connection}</Text>,
    sortKey: (row) => row.connection,
  },
];

const refreshNothing = async (): Promise<void> => undefined;

function useScopedItems({ plugin, route, panel, scope }: ContextV1): ListPageViewV1<ScopedItem> {
  const connection = useChosenConnection(plugin, route.connection);
  const { named, pending, source: found } = connection;
  const source = useMemo<ListSource<ScopedItem>>(
    () =>
      named === undefined
        ? {
            state: pending ? { kind: 'loading' } : { kind: 'failed', message: 'No connections' },
            rows: [],
            complete: false,
            refreshing: false,
            refresh: refreshNothing,
          }
        : {
            state: { kind: 'ready' },
            rows: zoneItemsOf(itemsOf(named, panel, found), scope),
            complete: true,
            refreshing: false,
            refresh: refreshNothing,
          },
    [named, pending, panel, found, scope],
  );
  return { frame: scopedFrame(connection), source };
}

export const scopedItemsPage = {
  kind: 'list',
  definition: {
    title: 'Items',
    nouns: { one: 'Item', other: 'Items' },
    columns: COLUMNS,
    lines: 1,
    getRowKey: (row) => row.id,
    searchText: (row) => `${row.name} ${row.zone} ${row.connection}`.toLowerCase(),
  },
  usePage: useScopedItems,
} satisfies ListPageV1<ScopedItem>;

/** The overview of the connections fixture with the face of the dimension too (SC1): the choice is the connection's, not a page's, so a second tab of the connection says what the first chose. The overview does not filter by it, and its cue says so. */
export const scopedOverviewPage = {
  ...connectionOverviewPage,
  usePage: (context: ContextV1) => {
    const view = connectionOverviewPage.usePage(context);
    return {
      ...view,
      scope: [...(view.scope ?? []), { ...ZONE_FACE, cue: 'Does not filter this page' }],
    };
  },
} satisfies OverviewPageV1;
