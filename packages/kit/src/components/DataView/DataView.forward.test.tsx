// A part's props are closed, so the view hands each prop of its table to the `DataTable` by name (the table's `data-*` excepted). A prop the table
// gains is dropped on the way until someone writes the line for it: `groupStart` was, and a layout would be. The check is of the table's whole
// vocabulary: the object below must name every prop the table has (the compiler says which one is missing), and each must arrive as it was given.
import { render } from '@testing-library/react';
import { createElement, type ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import type * as TableModule from '../DataTable';
import type { DataTableColumn, DataTableLayout, DataTableProps } from '../DataTable';
import { DataView } from './DataView';

type Item = { readonly key: string; readonly name: string };

const seen = vi.hoisted(() => ({ props: [] as Array<Record<string, unknown>> }));

// The real table, recorded: what it was rendered with is what the view gave it.
vi.mock('../DataTable', async (importOriginal) => {
  const actual = await importOriginal<typeof TableModule>();
  const Recorded = (props: Record<string, unknown>) => {
    seen.props.push(props);
    return createElement(
      actual.DataTable as (props: Record<string, unknown>) => ReactElement,
      props,
    );
  };

  return { ...actual, DataTable: Recorded };
});

const ITEMS: readonly Item[] = [
  { key: 'a', name: 'orders-api' },
  { key: 'b', name: 'orders-db' },
];
const columns: ReadonlyArray<DataTableColumn<Item>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    cell: (row) => row.name,
    text: (row) => row.name,
    sortKey: (row) => row.name,
  },
];
const layout: DataTableLayout = { order: ['name'], hidden: [], widths: { name: 240 } };

/** Every prop of the table but the name the view gives it and its `data-*`: a prop added to `DataTableProps` is an error here until it is given a value. */
type Forwarded = Exclude<keyof DataTableProps<Item>, 'label' | `data-${string}`>;
const table = {
  rows: ITEMS,
  nest: { children: () => undefined, open: new Set<string>(), onOpenChange: () => undefined },
  getRowKey: (row: Item) => row.key,
  columns,
  lines: 2,
  rowGlyph: 20,
  sort: { column: 'name', direction: 'ascending' },
  onSortChange: () => undefined,
  selection: {
    selected: new Set<string>(),
    onToggle: () => undefined,
    label: (row: Item) => `Select ${row.name}`,
  },
  onRowActivate: () => undefined,
  onRowFocus: () => undefined,
  rowsAreImmutable: true,
  initialFit: { width: 640, fontFamily: 'sans-serif', fontSize: 13 },
  maxHeight: 300,
  rowMenu: 'row-menu',
  rowMenuLabel: (row) => `Actions for ${row.name}`,
  rowMenuKey: (row) => row.key,
  rowMenuShown: 'always',
  rowButtons: {
    items: [{ id: 'logs', label: 'Logs' }],
    rowName: (row) => row.name,
    onPress: () => undefined,
  },
  pending: false,
  pendingRows: 8,
  current: 'a',
  groupStart: (row: Item) => row.key === 'b',
  isSection: (row: Item) => row.key === 'c',
  onDrawnRows: () => undefined,
  handle: { current: null },
  layout,
  onLayoutChange: () => undefined,
  keepTop: 0,
} as const satisfies Required<Pick<DataTableProps<Item>, Forwarded>>;

describe('DataView hands its table to the DataTable', () => {
  it('gives it every prop the table has, as it was given: the same value, not a copy', () => {
    seen.props.length = 0;
    render(
      <DataView<Item>
        label="Items"
        table={table}
        footer={{ shown: 2, total: { kind: 'exact', value: 2 }, noun: 'item', plural: 'items' }}
      />,
    );
    const received = seen.props.at(-1);
    expect(received).toBeDefined();
    expect(received?.label).toBe('Items');
    for (const [key, value] of Object.entries(table)) {
      expect(received?.[key], key).toBe(value);
    }
  });
});
