import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn } from './types';

// The rows of one group read together: the first row of each group after the first draws a rule above itself. jsdom has no layout, so the region's size is stubbed (as the table's own tests do); what is asserted is which rows are marked.
const isRegion = (element: HTMLElement) => element.getAttribute('role') === 'region';
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return isRegion(this) ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return isRegion(this) ? 1117 : 0;
  },
});

type Handle = { readonly key: string; readonly file: string; readonly first: boolean };

const ROWS: readonly Handle[] = [
  { key: 'a#1', file: 'a', first: true },
  { key: 'a#2', file: 'a', first: false },
  { key: 'b#1', file: 'b', first: true },
  { key: 'c#1', file: 'c', first: true },
  { key: 'c#2', file: 'c', first: false },
];

const COLUMNS: ReadonlyArray<DataTableColumn<Handle>> = [
  {
    id: 'file',
    header: 'File',
    fit: 'id',
    text: (row) => row.file,
    cell: (row) => row.file,
    sortKey: (row) => row.file,
  },
];

const groups = () =>
  within(screen.getByRole('table'))
    .getAllByRole('row')
    .slice(1)
    .map((row) => row.getAttribute('data-ov-group'));

describe('groupStart', () => {
  it('marks the first row of each group after the first row of the table, which the header is above', () => {
    render(
      <DataTable
        label="Handles"
        rows={ROWS}
        getRowKey={(row) => row.key}
        columns={COLUMNS}
        groupStart={(row) => row.first}
      />,
    );
    expect(groups()).toEqual([null, null, 'start', 'start', null]);
  });

  it('marks nothing without it', () => {
    render(
      <DataTable label="Handles" rows={ROWS} getRowKey={(row) => row.key} columns={COLUMNS} />,
    );
    expect(groups()).toEqual([null, null, null, null, null]);
  });

  it('marks nothing while the rows are sorted: a sort scatters the groups', () => {
    render(
      <DataTable
        label="Handles"
        rows={ROWS}
        getRowKey={(row) => row.key}
        columns={COLUMNS}
        sort={{ column: 'file', direction: 'descending' }}
        onSortChange={() => undefined}
        groupStart={(row) => row.first}
      />,
    );
    expect(groups()).toEqual([null, null, null, null, null]);
  });
});
