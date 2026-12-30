import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn } from './types';

type Item = { readonly id: string; readonly state?: string };
const rows = (count: number): Item[] =>
  Array.from({ length: count }, (_, index) => ({ id: `r${String(index)}` }));
const columns: ReadonlyArray<DataTableColumn<Item>> = [
  { id: 'id', header: 'Id', fit: 'id', cell: (row) => row.id },
  { id: 'state', header: 'State', fit: 'fixed', width: 80, cell: (row) => row.state ?? '' },
];
const table = (items: readonly Item[], selected: readonly string[] = []) => (
  <DataTable
    label="T"
    rows={items}
    getRowKey={(row) => row.id}
    columns={columns}
    selection={{ selected: new Set(selected), onToggle: () => undefined, label: (row) => row.id }}
  />
);
const rowOf = (id: string) => screen.getByText(id).closest('tr')!;
const banded = (count: number) =>
  Array.from({ length: count }, (_, index) =>
    rowOf(`r${String(index)}`).hasAttribute('data-ov-band'),
  );

describe('the alternating rows', () => {
  it('stay where they are when a row changes, and count the rows of the data', () => {
    const view = render(table(rows(5)));
    expect(banded(5)).toEqual([false, true, false, true, false]);
    view.rerender(table(rows(5).map((row, at) => (at === 1 ? { ...row, state: 'Failed' } : row))));
    expect(banded(5)).toEqual([false, true, false, true, false]);
  });

  it('shift with a row that comes before them', () => {
    const view = render(table(rows(3)));
    view.rerender(table([{ id: 'new' }, ...rows(3)]));
    expect(banded(3)).toEqual([true, false, true]);
  });
});

describe('chosen rows that touch', () => {
  it('say on which side, so that they are one shape', () => {
    render(table(rows(7), ['r1', 'r2', 'r3', 'r5']));
    const touches = (id: string) => rowOf(id).getAttribute('data-ov-touches');
    expect([touches('r1'), touches('r2'), touches('r3')]).toEqual(['after', 'both', 'before']);
    expect(touches('r5')).toBeNull();
    expect(touches('r4')).toBeNull();
  });
});
