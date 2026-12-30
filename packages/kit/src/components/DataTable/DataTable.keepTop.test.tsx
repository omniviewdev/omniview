// The row at the top stays where it is when many rows come in at once.
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, expect, it } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn } from './types';

afterEach(cleanup);
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 240 : 0;
  },
});

const columns: ReadonlyArray<DataTableColumn<string>> = [
  { id: 'name', header: 'Name', fit: 'id', cell: (row) => row, sortKey: (row) => row },
];
const named = (letter: string) =>
  Array.from({ length: 100 }, (_, n) => `${letter}${String(n).padStart(3, '0')}`);
const table = (rows: readonly string[], keepTop: number) => (
  <DataTable
    label="Items"
    rows={rows}
    getRowKey={(row) => row}
    columns={columns}
    sort={{ column: 'name', direction: 'ascending' }}
    keepTop={keepTop}
  />
);

it('moves on by the rows that came in above it, once, and stays at the start where it is there', () => {
  const { rerender } = render(table(named('b'), 1));
  const region = screen.getByRole('region', { name: 'Items' });
  region.scrollTop = 24 * 10 + 5;
  rerender(table([...named('b'), ...named('a')], 2));
  expect(region.scrollTop).toBe(24 * 110 + 5);
  rerender(table([...named('b'), ...named('a'), 'a'], 2));
  expect(region.scrollTop).toBe(24 * 110 + 5);
  region.scrollTop = 0;
  rerender(table([...named('b'), ...named('a'), 'a', 'A'], 3));
  expect(region.scrollTop).toBe(0);
});

it('stays with the rows in view where the one at the top goes elsewhere or away in the same change', () => {
  const start = named('b');
  const { rerender } = render(table(start, 1));
  const region = screen.getByRole('region', { name: 'Items' });
  region.scrollTop = 24 * 50;
  // Nine come in above, and the row at the top is now 41 places on.
  const nine = Array.from({ length: 9 }, (_, n) => `a${String(n)}`);
  const moved = start.map((row) => (row === 'b050' ? 'b091+' : row));
  rerender(table([...nine, ...moved], 2));
  // One left above the others in view, nine came.
  expect(region.scrollTop).toBe(24 * 58);
});

it('is not led by a row whose own value put it elsewhere', () => {
  type Item = { readonly id: string; readonly at: number };
  const items = Array.from({ length: 100 }, (_, n): Item => ({ id: `r${String(n)}`, at: n }));
  const of = (rows: readonly Item[], keepTop: number) => (
    <DataTable
      label="Items"
      rows={rows}
      getRowKey={(row) => row.id}
      columns={[
        { id: 'at', header: 'At', fit: 'id', cell: (row) => row.id, sortKey: (row) => row.at },
      ]}
      sort={{ column: 'at', direction: 'ascending' }}
      keepTop={keepTop}
    />
  );
  const { rerender } = render(of(items, 1));
  const region = screen.getByRole('region', { name: 'Items' });
  region.scrollTop = 24 * 50;
  rerender(
    of(
      items.map((row) => (row.id === 'r50' ? { ...row, at: 91.5 } : row)),
      2,
    ),
  );
  expect(region.scrollTop).toBe(24 * 49);
});
