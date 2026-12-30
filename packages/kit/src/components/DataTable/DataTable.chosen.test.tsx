// The one cell of a table that is shown elsewhere (`DataTableColumn.chosen`): which cell says it, and that it follows the columns.
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn, DataTableProps } from './types';

type Repo = { readonly id: string; readonly kids?: readonly Repo[] };

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get: function get(this: HTMLElement) {
      return this.getAttribute('role') === 'region' ? 600 : 0;
    },
  });
  HTMLCanvasElement.prototype.getContext = () => null;
});
afterEach(cleanup);

const rows: readonly Repo[] = [{ id: 'payments', kids: [{ id: 'worker' }] }, { id: 'checkout' }];
const getRowKey = (row: Repo) => row.id;
const columns = (chosen: string): ReadonlyArray<DataTableColumn<Repo>> => [
  { id: 'name', header: 'Repository', fit: 'id', cell: (row) => row.id, text: (row) => row.id },
  ...['staging', 'production'].map((environment): DataTableColumn<Repo> => ({
    id: environment,
    header: environment,
    fit: 'fixed',
    width: 120,
    cell: (row) => <button type="button">{`${row.id} ${environment}`}</button>,
    chosen: (row) => `${row.id} ${environment}` === chosen,
  })),
];
const current = () =>
  Array.from(
    document.querySelectorAll('[aria-current]'),
    (element) =>
      `${element.tagName} ${element.getAttribute('aria-current') ?? ''} ${element.textContent}`,
  );
const table = (chosen: string, extra: Partial<DataTableProps<Repo>> = {}) => (
  <DataTable
    label="Environments"
    rows={rows}
    getRowKey={getRowKey}
    columns={columns(chosen)}
    {...extra}
  />
);

describe('a chosen cell', () => {
  it('says it is the current one, that cell alone, and follows what is chosen', () => {
    const { rerender } = render(table('payments production'));
    expect(current()).toEqual(['TD true payments production']);
    rerender(table('checkout staging'));
    expect(current()).toEqual(['TD true checkout staging']);
    rerender(table('nothing'));
    expect(current()).toEqual([]);
  });

  it('is a cell of a table, not a selected one, with its control as it was', () => {
    render(table('payments production'));
    expect(screen.getByRole('grid')).not.toBeNull();
    expect(document.querySelector('[aria-selected="true"]')).toBeNull();
    expect(
      screen.getByRole('button', { name: 'payments production' }).getAttribute('aria-current'),
    ).toBeNull();
  });

  it('is marked in a nested row, in a selected one and with two lines', () => {
    render(
      table('worker staging', {
        lines: 2,
        nest: {
          children: (row) => row.kids,
          open: new Set(['payments']),
          onOpenChange: () => undefined,
        },
        selection: { selected: new Set(['worker']), onToggle: () => undefined, label: getRowKey },
      }),
    );
    expect(current()).toEqual(['TD true worker staging']);
    expect(
      document.querySelector('[aria-current]')!.closest('tr')!.getAttribute('aria-selected'),
    ).toBe('true');
  });
});
