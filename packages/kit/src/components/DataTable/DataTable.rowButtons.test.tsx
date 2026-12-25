// The buttons a row ends in beside the menu's (`rowButtons`): what they are called, who is told of a press, and one that cannot be used.
import { cleanup, render, screen, within } from '@testing-library/react';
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
const rows: readonly Item[] = [{ key: 'a', name: 'alpha' }, { key: 'b', name: 'beta' }];
const columns: ReadonlyArray<DataTableColumn<Item>> = [{ id: 'name', header: 'Name', fit: 'id', cell: (row) => row.name, text: (row) => row.name }];
const getRowKey = (row: Item) => row.key;
const menuLabel = (row: Item) => `Actions for ${row.name}`;

function table(rowButtons: DataTableRowButtons<Item>, onRowActivate = vi.fn()) {
  render(
    <MenuHost menus={{ rows: () => [] }}>
      <DataTable label="Items" rows={rows} getRowKey={getRowKey} columns={columns} rowMenu="rows" rowMenuLabel={menuLabel} rowButtons={rowButtons} onRowActivate={onRowActivate} />
    </MenuHost>,
  );
  return onRowActivate;
}

const namesOf = (row: string) => within(screen.getByText(row, { selector: 'td' }).closest('tr')!).getAllByRole('button').map((button) => button.getAttribute('aria-label'));

describe('row buttons', () => {
  it('draws each row\'s buttons in the order given, before the menu\'s, each named for its row', () => {
    table({ items: [{ id: 'logs', label: 'Logs' }, { id: 'shell', label: 'Shell' }], rowName: (row) => row.name, onPress: vi.fn() });

    expect(namesOf('beta')).toEqual(['Logs for beta', 'Shell for beta', 'Actions for beta']);
  });

  it('tells a press with the row, the button and its element, and does not activate the row', async () => {
    const onPress = vi.fn();
    const activated = table({ items: [{ id: 'logs', label: 'Logs' }], rowName: (row) => row.name, onPress });

    const button = screen.getByRole('button', { name: 'Logs for beta' });
    await userEvent.click(button);

    expect(onPress).toHaveBeenCalledExactlyOnceWith(rows[1], 'logs', button);
    expect(activated).not.toHaveBeenCalled();
  });

  it('keeps a button that cannot be used in its place, says why, and tells no press', async () => {
    const onPress = vi.fn();
    table({ items: [{ id: 'logs', label: 'Logs', disabled: 'Loading' }], rowName: (row) => row.name, onPress });

    const button = screen.getByRole('button', { name: 'Logs for alpha' });
    await userEvent.click(button);

    expect([button.getAttribute('aria-disabled'), button.getAttribute('aria-description'), onPress.mock.calls]).toEqual(['true', 'Loading', []]);
  });

  it('draws as off the buttons of the one row it is told of, with why, and still says their press', async () => {
    const onPress = vi.fn();
    table({ items: [{ id: 'logs', label: 'Logs' }], rowName: (row) => row.name, onPress, off: { key: 'b', why: { logs: 'Nothing runs.' } } });
    const [alpha, beta] = ['alpha', 'beta'].map((name) => screen.getByRole('button', { name: `Logs for ${name}` }));

    await userEvent.click(beta!);

    expect([alpha!.getAttribute('data-ov-row-off'), alpha!.getAttribute('aria-description'), beta!.getAttribute('data-ov-row-off'), beta!.getAttribute('aria-description'), beta!.getAttribute('aria-disabled')])
      .toEqual([null, null, '', 'Nothing runs.', null]);
    expect(onPress).toHaveBeenCalledExactlyOnceWith(rows[1], 'logs', beta);
  });
});

