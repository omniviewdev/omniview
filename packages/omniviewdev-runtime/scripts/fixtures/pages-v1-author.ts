import type * as PagesV1 from '@omniviewdev/runtime/ui/pages/v1';
import { typeVisualKey, type HostRecord, type PreparedMetricResult } from '@omniviewdev/runtime/ui/v2';

type NoValues<T extends never> = T;
export type PagesV1HasNoValues = NoValues<keyof typeof PagesV1>;

type Row = { name: string; resource: HostRecord };

const count: PagesV1.ShellCount = { approximate: true, value: 12 };
const node = { id: 'items', label: 'Items', icon: 'box', count } satisfies PagesV1.ShellTreeNode;
const scope = { label: 'Workspace', icon: 'box', text: 'North', role: 'connection' } satisfies PagesV1.ShellScopeFace;

const listDefinition = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  lines: 1,
  columns: [{ id: 'name', header: 'Name', fit: 'id', cell: (row) => row.name }],
  getRowKey: (row) => row.resource.key,
  searchText: (row) => row.name.toLowerCase(),
  rowDetail: (row) => ({ page: 'item', params: { name: row.name } }),
  rowOutlet: (row): PagesV1.MenuOutlet => ({ point: 'item-menu', context: { name: row.name } }),
} satisfies PagesV1.ListPageDefinition<Row>;

const list = {
  kind: 'list',
  definition: listDefinition,
  usePage: () => ({
    frame: { tab: { title: 'Items', icon: 'box' }, path: ['Items'], scope: [scope] },
    source: { state: { kind: 'ready' }, rows: [], complete: true, refreshing: false, refresh: () => Promise.resolve() },
    summary: {
      stats: [{ label: 'Items', value: 0 }, { label: 'Running', value: null, note: 'not reported', tone: 'success', trend: { label: 'Running, last hour', values: [1, 2] } }],
      columns: 3,
      bar: { label: 'Items by state', parts: [{ label: 'Running', value: 0, valueText: '0 items', tone: 'success' }], max: 4, legend: 'column' },
    },
    record: (row) => row.resource,
  }),
} satisfies PagesV1.ListPageV1<Row>;

const stats = { id: 'totals', kind: 'stats', title: 'Totals', priority: 0, columns: 4, items: [{ label: 'Parts', value: 3, unit: 'pcs' }] } satisfies PagesV1.DetailStatsSection;
const spread = { id: 'spread', kind: 'bar', title: 'Spread', placement: 'aside', parts: [{ label: 'north', value: 2, tone: 'blue' }], legend: 'row' } satisfies PagesV1.DetailBarSection;
// A range result's points go into a chart as they are: the chart's points are the runtime's prepared metric points. Its window is a duration (`windowMs`) that ends
// when it was observed, and the chart's range is in epoch milliseconds, as the points' `timeMs` are.
declare const measured: PreparedMetricResult;
const observed = measured.observedAt ?? Date.now();
const trend = {
  id: 'trend',
  kind: 'chart',
  title: 'Throughput',
  range: { startMs: observed - measured.windowMs, endMs: observed },
  format: (value: number) => `${String(value)}/s`,
  thresholds: [{ value: 80, label: 'Alarm 80/s', tone: 'error' }],
  series: [{ id: 'out', label: 'Out', tone: 'blue', area: true, points: measured.points }],
} satisfies PagesV1.DetailChartSection;
const restarts = { id: 'restarts', kind: 'buckets', title: 'Restarts', bucketMs: 900_000, series: [{ id: 'oom', label: 'Out of memory', tone: 'red', points: [{ timeMs: observed, value: null }] }], thresholds: [{ value: 3, label: 'Budget 3' }] } satisfies PagesV1.DetailBucketsSection;
const room = { id: 'room', kind: 'meters', title: 'Room', items: [{ id: 'bins', label: 'Bins', value: 3, references: [{ role: 'ceiling', name: 'Capacity', value: 4 }], format: (value: number) => `${String(value)} bins` }, { id: 'weight', label: 'Weight', pending: true, format: String }] } satisfies PagesV1.DetailMetersSection;
const health = { id: 'health', kind: 'donut', title: 'Health', placement: 'aside', center: '3/4', centerNote: 'ready', parts: [{ label: 'Ready', value: 3, tone: 'success' }], legend: 'row' } satisfies PagesV1.DetailDonutSection;

const detailDefinition = {
  kind: 'Item',
  tile: { icon: 'box' },
  identity: { name: 'name' },
  list: { page: 'items', label: 'Items' },
  tabs: [{ id: 'overview', label: 'Overview' }],
} satisfies PagesV1.DetailPageDefinition;

const detail = {
  kind: 'detail',
  resourceType: typeVisualKey('items', 'items::v1::Item'),
  definition: detailDefinition,
  usePage: ({ route }) => ({
    scope: [scope],
    source: {
      state: { kind: 'ready' },
      view: { tabs: { overview: { kind: 'custom', content: route.params?.name }, figures: { kind: 'overview', sections: [stats, room, { ...spread, label: 'Parts by site', max: 4 }, trend, restarts, health], events: [{ id: 'release', label: 'Release 42', startMs: observed }, { id: 'window', label: 'Maintenance', startMs: observed - 60_000, endMs: observed, tone: 'warning' }] } } },
      refreshing: false,
      refresh: () => Promise.resolve(),
    },
  }),
} satisfies PagesV1.DetailPageV1;

// A custom page of one object is named by the members of a detail page's definition that name one.
const sheet = {
  kind: 'custom',
  scope: 'connection',
  title: 'Item',
  icon: 'box',
  definition: { kind: 'Item', tile: { icon: 'box', type: typeVisualKey('items', 'items::v1::Item') }, identity: { name: 'name' }, list: { page: 'items', label: 'Items' } },
  Body: ({ context }) => context.route.params.name ?? null,
} satisfies PagesV1.CustomPageV1;

// A custom page that draws its own table follows the person's choices of its columns where the host keeps them, and draws what it declares where the context has no store.
const board = {
  kind: 'custom',
  scope: 'plugin',
  title: 'Board',
  icon: 'box',
  Body: ({ context }) => {
    const { columns } = context;
    if (columns === undefined) {
      return null;
    }

    const stop = columns.subscribe(() => undefined);
    const { layout, writable } = columns.snapshot('page:board');
    if (writable && !columns.waiting() && !columns.unreadable()) {
      columns.writer('page:board')({ ...layout, hidden: ['name'] });
    }

    stop();
    return null;
  },
} satisfies PagesV1.CustomPageV1;

const orders = {
  id: 'orders',
  title: 'Orders',
  icon: 'layers',
  nodes: [{ id: 'late', label: 'Late', icon: 'clock', page: 'items', params: { late: 'Yes' } }],
  useTree: ({ open, pane }) => (open.length === 0 ? { state: 'loading' } : { state: 'ready', nodes: [{ id: 'late', label: pane, icon: 'clock', page: 'items' }], actions: [{ id: 'more', label: 'More items', icon: 'box', page: 'items' }] }),
  useHeader: () => ({
    status: { role: 'attention', label: '2 late' },
    actions: [{ id: 'all', label: 'All items', icon: 'box', page: 'items' }, { id: 'count', label: 'Count', icon: 'refresh', onSelect: () => undefined }],
  }),
  size: 60,
  collapsed: true,
} satisfies PagesV1.SidebarPaneV1;

export const contributionV1 = {
  plugin: { name: 'Items', accent: 'blue' },
  sidebar: { label: 'Workspace navigation', title: 'Workspace', nodes: [node], panes: [orders], usePanes: ({ open }) => (open.length === 0 ? undefined : open.map((key) => ({ ...orders, id: `of ${key}`, title: key }))) },
  pages: { items: list, item: detail, sheet, board },
  home: 'items',
} satisfies PagesV1.ContributionV1;
