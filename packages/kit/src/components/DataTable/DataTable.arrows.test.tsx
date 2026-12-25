// The arrows move between the controls of a table's rows.
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MenuHost } from '../Menu';
import { DataTable } from './DataTable';
import type { DataTableColumn, DataTableRowButtons } from './types';

afterEach(cleanup);
Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });

type Item = { readonly key: string; readonly name: string };
const rows: readonly Item[] = ['alpha', 'beta', 'gamma'].map((name) => ({ key: name, name }));
const columns: ReadonlyArray<DataTableColumn<Item>> = [{ id: 'name', header: 'Name', fit: 'id', cell: (row) => <a href={`#${row.name}`}>{row.name}</a>, text: (row) => row.name }];
const getRowKey = (row: Item) => row.key;
const opened = vi.fn(() => [{ kind: 'action' as const, id: 'open', label: 'Open', onSelect: () => undefined }]);

function table(rowButtons?: DataTableRowButtons<Item>) {
  opened.mockClear();
  render(
    <MenuHost menus={{ rows: opened }}>
      <button type="button">Before</button>
      <DataTable label="Items" rows={rows} getRowKey={getRowKey} columns={columns} rowMenu="rows" rowMenuLabel={(row) => `Actions for ${row.name}`} rowButtons={rowButtons}
        selection={{ selected: new Set(), onToggle: () => undefined, label: (row) => `Select ${row.name}` }} />
      <button type="button">After</button>
    </MenuHost>,
  );
}

const focused = () => document.activeElement?.getAttribute('aria-label') ?? document.activeElement?.textContent;
const key = async (name: string) => {
  await userEvent.keyboard(`{${name}}`);
  return focused();
};

describe('the controls of the rows', () => {
  it('are moved between with the arrows, Home and End', async () => {
    table();
    screen.getByRole('checkbox', { name: 'Select alpha' }).focus();

    expect([await key('ArrowRight'), await key('ArrowRight'), await key('ArrowRight'), await key('ArrowDown'), await key('ArrowLeft'), await key('ArrowUp'), await key('End'), await key('Home')])
      .toEqual(['alpha', 'Actions for alpha', 'Actions for alpha', 'Actions for beta', 'beta', 'alpha', 'Actions for alpha', 'Select alpha']);
    // ArrowDown on the button that opens a row's menu moves; it opens with Enter or Space.
    expect(opened).not.toHaveBeenCalled();
  });

  it('include the row buttons: along the row to each, and up or down to the same button of the next one', async () => {
    const onPress = vi.fn();
    table({ items: [{ id: 'logs', label: 'Logs' }, { id: 'shell', label: 'Shell' }], rowName: (row) => row.name, onPress });
    screen.getByRole('link', { name: 'alpha' }).focus();

    expect([await key('ArrowRight'), await key('ArrowRight'), await key('ArrowDown'), await key('ArrowRight'), await key('ArrowUp')])
      .toEqual(['Logs for alpha', 'Shell for alpha', 'Shell for beta', 'Actions for beta', 'Actions for alpha']);
    await key('ArrowLeft');
    await key('Enter');
    expect(onPress).toHaveBeenCalledExactlyOnceWith(rows[0], 'shell', expect.anything());
  });
});
