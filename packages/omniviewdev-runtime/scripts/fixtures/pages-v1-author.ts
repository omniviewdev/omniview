import type * as PagesV1 from '@omniviewdev/runtime/ui/pages/v1';
import type { HostRecord } from '@omniviewdev/runtime/ui/v2';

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
    actionRecord: (row) => row.resource,
  }),
} satisfies PagesV1.ListPageV1<Row>;

const detailDefinition = {
  kind: 'Item',
  tile: { icon: 'box' },
  identity: { name: 'name' },
  list: { page: 'items', label: 'Items' },
  tabs: [{ id: 'overview', label: 'Overview' }],
} satisfies PagesV1.DetailPageDefinition;

const detail = {
  kind: 'detail',
  definition: detailDefinition,
  usePage: ({ route }) => ({
    scope: [scope],
    source: {
      state: { kind: 'ready' },
      view: { tabs: { overview: { kind: 'custom', content: route.params?.name } } },
      refreshing: false,
      refresh: () => Promise.resolve(),
    },
  }),
} satisfies PagesV1.DetailPageV1;

export const contributionV1 = {
  plugin: { name: 'Items', accent: 'blue' },
  sidebar: { label: 'Workspace navigation', title: 'Workspace', nodes: [node] },
  pages: { items: list, item: detail },
  home: 'items',
} satisfies PagesV1.ContributionV1;
