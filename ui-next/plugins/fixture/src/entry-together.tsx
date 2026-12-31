import { Text } from '@omniviewdev/kit';
import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import type { ContributionV1, FilterListPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { useMemo } from 'react';
import { contributionV1 as connections } from './entry-connections';

// The connections fixture with one page more, whose list the host can draw over both of its connections: it says what the list reads of a record, the row of one and its columns. The page itself draws nothing, so what a check sees is the host's list.

type Row = { readonly name: string; readonly from: string };

const recordsPage: FilterListPageV1<Row> & { readonly records: unknown } = {
  kind: 'filter-list',
  resourceType: 'type:fixture-f-conn/fixture::v1::Item',
  definition: {
    title: 'Records',
    nouns: { one: 'Record', other: 'Records' },
    columns: [
      {
        id: 'name',
        header: 'Name',
        fit: 'id',
        text: (row) => row.name,
        cell: (row) => <Text>{row.name}</Text>,
        sortKey: (row) => row.name,
      },
      {
        id: 'from',
        header: 'Kept in',
        fit: 'flex',
        cell: (row) => <Text>{row.from}</Text>,
        sortKey: (row) => row.from,
      },
    ],
    defaultSort: { column: 'name', direction: 'ascending' },
    lines: 1,
    getRowKey: (row) => row.name,
    searchText: (row) => row.name,
    rowLabel: (row) => row.name,
    filters: { fields: [] },
  },
  usePage: () => ({
    frame: { tab: { title: 'Records', icon: 'box' }, path: ['Seam Connections', 'Records'] },
    source: useMemo(
      () => ({
        state: { kind: 'ready' },
        rows: [],
        complete: true,
        refreshing: false,
        refresh: async () => undefined,
        filtering: {
          contextKey: 'none',
          received: 'snapshot',
          enumeration: 'exhausted',
          access: 'readable',
        },
      }),
      [],
    ),
  }),
  records: {
    reads: ['/name', '/connection'],
    columns: ['name', 'from'],
    row: ({ record }: HostRecord): Row => {
      const body = record.body as { readonly name: string; readonly connection: string };
      return { name: body.name, from: body.connection };
    },
  },
};

export const contributionV1 = {
  ...connections,
  sidebar: {
    ...connections.sidebar,
    nodes: [...connections.sidebar.nodes, { id: 'records', label: 'Records', icon: 'box' }],
  },
  pages: { ...connections.pages, records: recordsPage },
} satisfies ContributionV1;

export { imports } from './entry-connections';
