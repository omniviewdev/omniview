import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { DataTable } from './DataTable';
import { sortRows } from './useNestRows';
import type { DataTableColumn, DataTableSort } from './types';

type Row = { readonly key: string; readonly size?: number; readonly under?: readonly Row[] };

const columns: ReadonlyArray<DataTableColumn<Row>> = [
  {
    id: 'size',
    header: 'Size',
    fit: 'id',
    cell: (row) => row.key,
    sortKey: (row) => row.size,
    sortKind: 'number',
  },
];
const rows: readonly Row[] = [
  {
    key: 'one',
    under: [
      { key: 'b', size: 5 },
      { key: 'a', size: 9 },
    ],
  },
  {
    key: 'two',
    under: [
      { key: 'd', size: 7 },
      { key: 'c', size: 1 },
    ],
  },
  { key: 'loose', size: 0 },
  { key: 'looser', size: 3 },
];
const open = new Set(['one', 'two']);
const nest = {
  children: (row: Row) => row.under,
  open,
  onOpenChange: () => undefined,
  groupsFirst: true as const,
};

const drawn = (sort: DataTableSort | undefined) => {
  render(
    <DataTable
      label="Rows"
      rows={rows}
      columns={columns}
      getRowKey={(row) => row.key}
      sort={sort}
      nest={nest}
    />,
  );
  return screen
    .getAllByRole('row')
    .slice(1)
    .map((row) => row.textContent);
};

afterEach(cleanup);

describe('a sort of rows gathered under headings (groupsFirst)', () => {
  it('sorts within each group, orders the groups by their first row and keeps the rest after them', () => {
    expect(drawn({ column: 'size', direction: 'ascending' })).toEqual([
      'two',
      'c',
      'd',
      'one',
      'b',
      'a',
      'loose',
      'looser',
    ]);
    cleanup();
    expect(drawn({ column: 'size', direction: 'descending' })).toEqual([
      'one',
      'a',
      'b',
      'two',
      'd',
      'c',
      'looser',
      'loose',
    ]);
  });

  it('keeps the order given with no sort', () => {
    expect(drawn(undefined)).toEqual(['one', 'b', 'a', 'two', 'd', 'c', 'loose', 'looser']);
  });

  it('gives the same order to what draws the rows another way', () => {
    const flat = rows.slice(2);
    expect(sortRows(flat, columns, { column: 'size', direction: 'descending' })).toEqual([
      flat[1],
      flat[0],
    ]);
    expect(sortRows(flat, columns, undefined)).toBe(flat);
  });
});
