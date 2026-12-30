// A table that asks for none of the parts of a grouped list (`nest.heading`, `boxes`, `keys`, `press`, `rowMenuShown`) draws what it drew before they were there: `DataTable.plain.txt` was written by the table without them.
import { cleanup, render } from '@testing-library/react';
import { afterEach, expect, it } from 'vitest';
import { MenuHost } from '../Menu';
import { DataTable } from './DataTable';
import type { DataTableColumn } from './types';

afterEach(cleanup);

type Row = { readonly id: string; readonly kids?: readonly Row[] | 'loading' };
const columns: ReadonlyArray<DataTableColumn<Row>> = [
  { id: 'name', header: 'Name', fit: 'id', cell: (row) => <a href={`#${row.id}`}>{row.id}</a> },
  { id: 'size', header: 'Size', fit: 'fixed', width: 80, cell: (row) => row.id.length },
];
const getRowKey = (row: Row) => row.id;
const ROWS: readonly Row[] = [
  { id: 'one', kids: [{ id: 'two' }, { id: 'three', kids: 'loading' }] },
  { id: 'four' },
];

const selection = {
  selected: new Set(['two', 'four']),
  onToggle: () => undefined,
  onRange: () => undefined,
  label: (row: Row) => `Select ${row.id}`,
  all: { state: 'mixed' as const, label: 'Select all', onToggle: () => undefined },
};
const menu = {
  rowMenu: 'menu',
  rowMenuLabel: (row: Row) => `Actions for ${row.id}`,
  rowButtons: {
    items: [{ id: 'logs', label: 'Logs' }],
    rowName: getRowKey,
    onPress: () => undefined,
  },
};

/** One element a line, without the part of a class that names its stylesheet. */
const markup = (root: Element) =>
  root.innerHTML
    .replaceAll(/_([a-z]+)_[\w-]+/giu, '$1')
    .replaceAll('><', '>\n<')
    .concat('\n');

it('draws the markup it drew before a list could be grouped', async () => {
  const { container } = render(
    <MenuHost>
      <DataTable label="Plain" rows={ROWS} getRowKey={getRowKey} columns={columns} />
      <DataTable
        label="Flat"
        rows={ROWS}
        getRowKey={getRowKey}
        columns={columns}
        onRowActivate={() => undefined}
        current="one"
        selection={selection}
        {...menu}
      />
      <DataTable
        label="Nested"
        rows={ROWS}
        getRowKey={getRowKey}
        columns={columns}
        selection={selection}
        nest={{
          children: (row) => row.kids,
          open: new Set(['one', 'three']),
          onOpenChange: () => undefined,
        }}
        {...menu}
      />
    </MenuHost>,
  );
  await expect(markup(container)).toMatchFileSnapshot('./DataTable.plain.txt');
});
