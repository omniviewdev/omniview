// The fit measures a column of words that gives no text by its key to sort by. A sort hands it the same rows in another order: it must not read every key again.
import { render } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn, DataTableSort } from './types';

type Row = { readonly id: string; readonly state: string; readonly size: number };
const rows = Array.from({ length: 500 }, (_, index): Row => ({
  id: `row-${index}`,
  state: `state-${index % 7}`,
  size: index,
}));

const rowKey = (row: Row) => row.id;

it('reads the key of a row once, however often the table is sorted', () => {
  const state = vi.fn((row: Row) => row.state);
  const size = vi.fn((row: Row) => row.size);
  const keys = vi.fn((row: Row) => row.id);
  const columns: ReadonlyArray<DataTableColumn<Row>> = [
    { id: 'name', header: 'Name', fit: 'id', text: (row) => row.id, cell: (row) => row.id },
    { id: 'state', header: 'State', fit: 'fixed', width: 90, sortKey: state, cell: () => null },
    {
      id: 'size',
      header: 'Size',
      fit: 'fixed',
      width: 60,
      sortKind: 'number',
      sortKey: size,
      cell: () => null,
    },
    { id: 'keys', header: 'Keys', fit: 'flex', sortKey: keys, cell: () => null },
    { id: 'age', header: 'Age', fit: 'fixed', width: 60, cell: () => null },
  ];
  const table = (sort?: DataTableSort) => (
    <DataTable
      label="Rows"
      rows={rows}
      columns={columns}
      getRowKey={rowKey}
      sort={sort}
      onSortChange={() => undefined}
    />
  );
  const { rerender } = render(table());
  rerender(table({ column: 'size', direction: 'ascending' }));
  rerender(table({ column: 'size', direction: 'descending' }));
  rerender(table({ column: 'state', direction: 'ascending' }));
  expect(state).toHaveBeenCalledTimes(rows.length);
  expect(size).toHaveBeenCalledTimes(rows.length);
  expect(keys).toHaveBeenCalledTimes(rows.length);
});
