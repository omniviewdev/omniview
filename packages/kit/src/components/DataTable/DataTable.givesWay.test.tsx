import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn } from './types';

type Row = { readonly name: string };

const COLUMNS: ReadonlyArray<DataTableColumn<Row>> = [
  { id: 'name', header: 'Name', fit: 'id', cell: (row) => row.name, text: (row) => row.name },
  { id: 'source', header: 'Source', fit: 'fixed', width: 144, givesWay: true, cell: () => 'rules' },
  { id: 'target', header: 'Target', fit: 'fixed', width: 200, cell: () => 'node-1' },
];

const headers = (width: number): string[] => {
  render(
    <DataTable<Row>
      label="Problems"
      columns={COLUMNS}
      rows={[{ name: 'Not ready' }]}
      getRowKey={(row) => row.name}
      initialFit={{ width, fontSize: 13, fontFamily: 'sans-serif' }}
    />,
  );
  return screen.getAllByRole('columnheader').map((header) => header.textContent);
};

describe('a column that gives way', () => {
  it('is not drawn while the table is too narrow for all its columns', () => {
    expect(headers(500)).toEqual(['Name', 'Target']);
  });

  it('is drawn while there is room', () => {
    expect(headers(600)).toEqual(['Name', 'Source', 'Target']);
  });
});
