import { MenuHost, type MenuItem } from '@omniviewdev/kit';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { installPopover, teardown } from '../shell/notices/testing';
import type { ListPageDefinition, ListSource } from '@omniviewdev/runtime/ui/pages/v1';
import { ListPage, type ListPageProps } from './ListPage';

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 1117 : 0;
} });

type Item = { readonly key: string; readonly name: string; readonly address: string };
const item = (key: string, name: string, address: string): Item => ({ key, name, address });
const ITEMS: readonly Item[] = [item('a', 'alpha', '10.0.0.1'), item('b', 'beta', '10.0.0.2'), item('c', 'gamma', '')];

const definition = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  columns: [
    { id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => <span>{row.name}</span> },
    { id: 'address', header: 'Address', fit: 'fixed', width: 120, cell: (row) => (row.address === '' ? <span role="img" aria-label="No address">—</span> : row.address) },
  ],
  lines: 1,
  getRowKey: (row) => row.key,
  searchText: (row) => row.name,
} satisfies ListPageDefinition<Item>;

const source = (rows: readonly Item[] = ITEMS): ListSource<Item> => ({ state: { kind: 'ready' }, rows, complete: true, refreshing: false, refresh: async () => undefined });
type Extra = Pick<ListPageProps<Item>, 'onCopyValue' | 'onRowMenuClosed' | 'selection'>;
const page = (extra: Extra = {}, rows?: readonly Item[], shown: ListPageDefinition<Item> = definition) => (
  <MenuHost>
    <ListPage definition={shown} source={source(rows)} {...extra} />
  </MenuHost>
);
const button = (name: string) => screen.getByRole('button', { name: `Actions for ${name}` });
const labels = () => within(screen.getAllByRole('menu').at(-1)!).getAllByRole('menuitem').map((entry) => entry.getAttribute('aria-label'));

beforeAll(installPopover);
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});
afterAll(teardown);

describe('ListPage: the button of a row and copying from it', () => {
  it('has one menu button on each row that opens the menu a right click opens', async () => {
    const rowMenu = vi.fn((row: Item): readonly MenuItem[] => [{ kind: 'action', id: 'open', label: `Open ${row.name}`, onSelect: () => undefined }]);
    render(page({}, undefined, { ...definition, rowMenu }));
    await userEvent.setup().click(button('beta'));
    expect(labels()).toEqual(['Open beta']);
    expect(rowMenu).toHaveBeenCalledExactlyOnceWith(ITEMS[1]);
  });

  it('copies what a column of the row says, from the keyboard alone, and offers no value that is missing', async () => {
    const user = userEvent.setup();
    const onCopyValue = vi.fn();
    render(page({ onCopyValue }));
    button('alpha').focus();
    await user.keyboard('{Enter}');
    expect(labels()).toEqual(['Copy']);
    await user.keyboard('{ArrowRight}');
    expect(labels()).toEqual(['Name', 'Address']);
    await user.keyboard('{ArrowDown}{Enter}');
    expect(onCopyValue).toHaveBeenCalledExactlyOnceWith('10.0.0.1');
    await user.click(button('gamma'));
    await user.click(screen.getByRole('menuitem', { name: 'Copy' }));
    expect(labels()).toEqual(['Name']);
  });

  it('copies the names of the selected rows from the menu of one of them, and of no other row', async () => {
    const user = userEvent.setup();
    const onCopyValue = vi.fn();
    render(page({ onCopyValue, selection: { actions: [{ id: 'inspect', label: 'Inspect selected', onSelect: vi.fn() }] } }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select alpha' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select gamma' }));
    await user.click(button('beta'));
    expect(labels()).toEqual(['Copy']);
    await user.keyboard('{Escape}');
    await user.click(button('gamma'));
    await user.click(screen.getByRole('menuitem', { name: 'Copy 2 names' }));
    expect(onCopyValue).toHaveBeenCalledExactlyOnceWith('alpha\ngamma');
  });

  it('says which row went while its menu was open, and says nothing of a row that only changed', async () => {
    const onRowMenuClosed = vi.fn();
    const onCopyValue = vi.fn();
    const props = { onCopyValue, onRowMenuClosed };
    const { rerender } = render(page(props));
    await userEvent.setup().click(button('beta'));
    rerender(page(props, [ITEMS[0], { ...ITEMS[1], address: '10.0.0.9' }, ITEMS[2]]));
    expect(onRowMenuClosed).not.toHaveBeenCalled();
    rerender(page(props, [ITEMS[0], ITEMS[2]]));
    expect(screen.queryByRole('menu')).toBeNull();
    expect(onRowMenuClosed).toHaveBeenCalledExactlyOnceWith('beta', true);
  });

  it('says that a menu bound to its row closed because the row changed', async () => {
    const onRowMenuClosed = vi.fn();
    const selection = { actions: [], rowItems: (row: Item): readonly MenuItem[] => [{ kind: 'action', id: 'remove', label: `Remove ${row.name}`, onSelect: () => undefined }] };
    const { rerender } = render(page({ onRowMenuClosed, selection }));
    await userEvent.setup().click(button('beta'));
    rerender(page({ onRowMenuClosed, selection }, [ITEMS[0], { ...ITEMS[1], address: '10.0.0.9' }, ITEMS[2]]));
    expect(screen.queryByRole('menu')).toBeNull();
    expect(onRowMenuClosed).toHaveBeenCalledExactlyOnceWith('beta', false);
  });
});
