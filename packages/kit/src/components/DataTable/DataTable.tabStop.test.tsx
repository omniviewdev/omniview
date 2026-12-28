// The controls of a table's rows are one Tab stop: Tab enters them and leaves them.
import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MenuHost } from '../Menu';
import { DataTable } from './DataTable';
import type { DataTableColumn } from './types';

afterEach(cleanup);
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});

type Item = { readonly key: string; readonly name: string };
const rows: readonly Item[] = ['alpha', 'beta', 'gamma'].map((name) => ({ key: name, name }));
const columns: ReadonlyArray<DataTableColumn<Item>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    cell: (row) => <a href={`#${row.name}`}>{row.name}</a>,
    text: (row) => row.name,
  },
];
const getRowKey = (row: Item) => row.key;
const opened = vi.fn(() => []);

function table() {
  render(
    <MenuHost menus={{ rows: opened }}>
      <button type="button">Before</button>
      <DataTable
        label="Items"
        rows={rows}
        getRowKey={getRowKey}
        columns={columns}
        rowMenu="rows"
        rowMenuLabel={(row) => `Actions for ${row.name}`}
        selection={{
          selected: new Set(),
          onToggle: () => undefined,
          label: (row) => `Select ${row.name}`,
        }}
      />
      <button type="button">After</button>
    </MenuHost>,
  );
}

const focused = () =>
  document.activeElement?.getAttribute('aria-label') ?? document.activeElement?.textContent;
describe('the controls of the rows', () => {
  it('are one Tab stop: Tab goes from the region to one of them and then out of the table, and Shift+Tab comes back to it', async () => {
    table();
    screen.getByRole('region', { name: 'Items' }).focus();

    await userEvent.tab();
    const first = focused();
    await userEvent.tab();
    const after = focused();
    await userEvent.tab({ shift: true });

    expect([first, after, focused()]).toEqual(['Select alpha', 'After', 'Select alpha']);
  });

  it('stay one Tab stop when a cell adds a control after its row has mounted', async () => {
    let arrive: () => void = vi.fn();
    function Late() {
      const [here, setHere] = useState(false);
      arrive = () => {
        setHere(true);
      };

      return here ? <button type="button">Late</button> : null;
    }

    render(
      <>
        <DataTable
          label="Items"
          rows={rows}
          getRowKey={getRowKey}
          columns={[
            ...columns,
            {
              id: 'late',
              header: 'Late',
              fit: 'id',
              cell: (row) => (row.name === 'beta' ? <Late /> : null),
              text: () => '',
            },
          ]}
        />
        <button type="button">After</button>
      </>,
    );
    await act(async () => {
      arrive();
    });
    screen.getByRole('region', { name: 'Items' }).focus();

    await userEvent.tab();
    const first = focused();
    await userEvent.tab();

    expect([first, focused(), screen.getByRole('button', { name: 'Late' }).tabIndex]).toEqual([
      'alpha',
      'After',
      -1,
    ]);
  });
});
