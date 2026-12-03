import { MenuHost, type MenuItem } from '@omniviewdev/kit';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import type { ResourceDeleteTargetV1 } from '../plugins/contract/v1';
import { installPopover, teardown } from '../shell/notices/testing';
import type { ListFilterDefinition, ListFilterSource, ListPageDefinition, ListSource } from './definition';
import { ListPage, type ListPageProps } from './ListPage';

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 1117 : 0;
} });

// The row menu of a list page, against invented items: one registration for the table, items made for the row of an opening and for no other, and rows that cost what they cost without it.

type Item = { readonly key: string; readonly name: string };
const item = (key: string, name: string): Item => ({ key, name });
const ITEMS: readonly Item[] = [item('a', 'alpha'), item('b', 'beta'), item('c', 'gamma')];

const cellRenders: string[] = [];
const base = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  columns: [{ id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => {
    cellRenders.push(row.key);
    return <button type="button">{row.name}</button>;
  } }],
  lines: 1,
  getRowKey: (row) => row.key,
  searchText: (row) => row.name,
} satisfies ListPageDefinition<Item>;

const source = (rows: readonly Item[] = ITEMS): ListSource<Item> => ({ state: { kind: 'ready' }, rows, complete: true, refreshing: false, refresh: async () => undefined });
const own = (row: Item): readonly MenuItem[] => [{ kind: 'action', id: 'open', label: `Open ${row.name}`, onSelect: () => undefined }];
const page = (definition: ListPageDefinition<Item>, rows?: readonly Item[], extra: Pick<ListPageProps<Item>, 'extendRowMenu' | 'deletion'> = {}) => (
  <MenuHost>
    <ListPage definition={definition} source={source(rows)} {...extra} />
  </MenuHost>
);
const rowOf = (name: string) => screen.getByRole('button', { name }).closest('tr')!;
const drawn = () => within(screen.getByRole('menu')).getAllByRole('menuitem').map((entry) => entry.getAttribute('aria-label'));

beforeAll(installPopover);
afterEach(() => {
  cleanup();
  cellRenders.length = 0;
  vi.restoreAllMocks();
});
afterAll(teardown);

describe('ListPage: the menu of a row', () => {
  it('opens the page\'s own items for the row that was right-clicked and makes nothing for a row before that', () => {
    const rowMenu = vi.fn(own);
    render(page({ ...base, rowMenu }));
    expect(rowMenu).not.toHaveBeenCalled();
    fireEvent.contextMenu(rowOf('beta'), { button: 2, clientX: 40, clientY: 60 });
    expect(rowMenu).toHaveBeenCalledExactlyOnceWith(ITEMS[1]);
    expect(drawn()).toEqual(['Open beta']);
  });

  it('makes the items for the row as the source has it when the menu opens', () => {
    const rowMenu = vi.fn(own);
    const { rerender } = render(page({ ...base, rowMenu }));
    const renamed = item('c', 'gamma-two');
    rerender(page({ ...base, rowMenu }, [ITEMS[0], ITEMS[1], renamed]));
    fireEvent.contextMenu(rowOf('gamma-two'), { button: 2 });
    expect(rowMenu).toHaveBeenCalledExactlyOnceWith(renamed);
    expect(drawn()).toEqual(['Open gamma-two']);
  });

  it('hands the row and the page\'s own items to what the host adds, and opens the menu of a page that has no items of its own', () => {
    const extendRowMenu = vi.fn((row: Item, items: readonly MenuItem[]): readonly MenuItem[] => [...items, { kind: 'action', id: 'more', label: `More for ${row.key}`, onSelect: () => undefined }]);
    const { rerender } = render(page({ ...base, rowMenu: own }, undefined, { extendRowMenu }));
    fireEvent.contextMenu(rowOf('alpha'), { button: 2 });
    expect(extendRowMenu).toHaveBeenCalledExactlyOnceWith(ITEMS[0], [expect.objectContaining({ id: 'open' })]);
    expect(drawn()).toEqual(['Open alpha', 'More for a']);
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    rerender(page(base, undefined, { extendRowMenu }));
    fireEvent.contextMenu(rowOf('beta'), { button: 2 });
    expect(extendRowMenu).toHaveBeenLastCalledWith(ITEMS[1], []);
    expect(drawn()).toEqual(['More for b']);
  });

  it.each<[string, () => readonly MenuItem[]]>([
    ['throws', () => {
      throw new Error('Private rowMenu failure');
    }],
    ['answers what is not a list', () => 'items' as never],
  ])('contains a rowMenu that %s: no items of its own, what the host adds still shows, and it is said once for the page', (_how, rowMenu) => {
    const say = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const extendRowMenu = (row: Item, items: readonly MenuItem[]): readonly MenuItem[] => [...items, { kind: 'action', id: 'more', label: `More for ${row.key}`, onSelect: () => undefined }];
    render(page({ ...base, rowMenu }, undefined, { extendRowMenu }));
    fireEvent.contextMenu(rowOf('alpha'), { button: 2 });
    expect(drawn()).toEqual(['More for a']);
    fireEvent.contextMenu(rowOf('beta'), { button: 2 });
    expect(drawn()).toEqual(['More for b']);
    expect(say).toHaveBeenCalledOnce();
  });

  it('marks no row as a trigger and leaves the contextual menu alone on a page that has no menu for its rows', () => {
    render(page(base));
    expect(document.querySelector('[data-ov-menu]')).toBeNull();
    expect(fireEvent.contextMenu(rowOf('alpha'), { button: 2 })).toBe(true);
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('renders one row for a patch to one row, with a menu on the rows as without one', () => {
    const patched = [ITEMS[0], item('b', 'beta-two'), ITEMS[2]];
    const patch = (definition: ListPageDefinition<Item>) => {
      const { rerender } = render(page(definition));
      cellRenders.length = 0;
      rerender(page(definition, patched));
      const rendered = [...cellRenders];
      cleanup();
      cellRenders.length = 0;
      return rendered;
    };

    expect(patch({ ...base, rowMenu: own })).toEqual(['b']);
    expect(patch(base)).toEqual(['b']);
  });
});

describe('ListPage: resource deletion', () => {
  type DeleteActions = NonNullable<ListPageProps<Item>['deletion']>;
  const deletion = (target: DeleteActions['target']): DeleteActions => ({
    target,
    identity: (reference) => reference.address.id,
    requested: () => false,
    subscribe: () => () => undefined,
    maxTargets: 50,
    ask: vi.fn(),
  });

  const target = (row: Item): ResourceDeleteTargetV1 => ({
    name: row.name,
    kind: 'Item',
    reference: { address: { provider: 'test', authority: 'lab', type: 'item', scope: [], id: row.key } },
  });
  const filterDefinition: ListFilterDefinition<Item> = { ...base, filters: { fields: [] } };
  const scopedPage = (deletion: DeleteActions, filtering: Partial<ListFilterSource<Item>['filtering']> = {}) => (
    <MenuHost>
      <ListPage kind="filter-list" definition={filterDefinition} deletion={deletion} source={{ ...source(),
        filtering: { contextKey: 'east', access: 'readable', received: 'snapshot', enumeration: 'exhausted', ...filtering },
      }} />
    </MenuHost>
  );

  it('names checkboxes from row labels or identity text without resolving Delete targets', () => {
    const target = vi.fn(() => {
      throw new Error('Target resolution failed');
    });
    render(page({
      ...base,
      rowLabel: (row) => {
        if (row.name === 'beta') {
          throw new Error('Row label failed');
        }

        return row.name === 'alpha' ? '  \u001b[31mNamed\nalpha ' : undefined;
      },
      columns: base.columns.map(column => ({
        ...column,
        text: (row) => row.name === 'gamma' ? '' : [{ text: row.name }, { text: 'Secondary text' }],
      })),
    }, undefined, { deletion: deletion(target) }));

    expect(within(rowOf('alpha')).getByRole('checkbox', { name: 'Select Named alpha' })).toBeVisible();
    expect(within(rowOf('beta')).getByRole('checkbox', { name: 'Select beta' })).toBeVisible();
    expect(within(rowOf('gamma')).getByRole('checkbox', { name: 'Select Item' })).toBeVisible();
    expect(target).not.toHaveBeenCalled();
  });

  it('keeps selection and the row menu usable when resolving a Delete target throws', () => {
    const actions = deletion(row => {
      if (row.name !== 'beta') {
        throw new Error('Target resolution failed');
      }

      return {
        name: row.name,
        kind: 'Item',
        reference: { address: { provider: 'test', authority: 'lab', type: 'item', scope: [], id: row.key } },
      };
    });
    const definition = { ...base, rowMenu: own };
    const { rerender } = render(page(definition, undefined, { deletion: actions }));
    const bulk = screen.getByRole('button', { name: 'Delete selected' });
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select beta' }));
    expect(bulk).not.toHaveAttribute('aria-disabled');

    rerender(page(definition, [ITEMS[0], item('b', 'beta-two')], { deletion: actions }));
    expect(screen.getByRole('checkbox', { name: 'Select beta-two' })).toBeChecked();
    expect(bulk).toHaveAccessibleDescription('Some selected resources are hidden, changed, or unavailable for deletion.');

    fireEvent.click(screen.getByRole('button', { name: 'Clear selection' }));
    const alpha = screen.getByRole('checkbox', { name: 'Select alpha' });
    fireEvent.click(alpha);
    expect(alpha).toBeChecked();
    expect(bulk).toHaveAttribute('aria-disabled', 'true');
    fireEvent.contextMenu(rowOf('alpha'), { button: 2 });
    expect(screen.getByRole('menuitem', { name: 'Open alpha' })).toBeVisible();
    expect(screen.getByRole('menuitem', { name: 'Delete' })).toHaveAttribute('aria-disabled', 'true');
    expect(actions.ask).not.toHaveBeenCalled();
  });

  it('keeps hidden selections but only offers deletion for rows in the applied view', () => {
    const actions = deletion(target);
    render(scopedPage(actions));
    const bulk = screen.getByRole('button', { name: 'Delete selected' });
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select alpha' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select beta' }));

    const search = screen.getByRole('searchbox', { name: 'Search Items' });
    fireEvent.change(search, { target: { value: 'beta' } });
    fireEvent.keyDown(search, { key: 'Enter' });
    expect(screen.queryByRole('checkbox', { name: 'Select alpha' })).toBeNull();
    expect(screen.getByRole('checkbox', { name: 'Select beta' })).toBeChecked();
    expect(bulk).toHaveAccessibleDescription('Some selected resources are hidden, changed, or unavailable for deletion.');
    fireEvent.click(bulk);
    expect(actions.ask).not.toHaveBeenCalled();

    fireEvent.contextMenu(rowOf('beta'), { button: 2, clientX: 40, clientY: 60 });
    fireEvent.click(screen.getByRole('menuitem', { name: 'Delete' }));
    expect(actions.ask).toHaveBeenCalledExactlyOnceWith([target(ITEMS[1])], expect.any(Function), ['b']);

    fireEvent.change(search, { target: { value: '' } });
    expect(screen.getByRole('checkbox', { name: 'Select alpha' })).toBeChecked();
    fireEvent.click(bulk);
    expect(actions.ask).toHaveBeenNthCalledWith(2, [target(ITEMS[0]), target(ITEMS[1])], expect.any(Function), ['a', 'b']);

    fireEvent.click(screen.getByRole('button', { name: 'Clear selection' }));
    expect(search).toHaveFocus();
    expect(screen.getByRole('checkbox', { name: 'Select beta' })).not.toBeChecked();
  });

  it.each(['stale', 'denied'] as const)('withdraws deletion while %s and does not carry selection across scopes', (access) => {
    const actions = deletion(target);
    const { rerender } = render(scopedPage(actions));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select alpha' }));
    fireEvent.contextMenu(rowOf('alpha'), { button: 2, clientX: 40, clientY: 60 });
    expect(screen.getByRole('menuitem', { name: 'Delete' })).not.toHaveAttribute('aria-disabled');

    rerender(scopedPage(actions, { access }));
    expect(screen.queryByRole('menu')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Delete selected' })).toBeNull();

    rerender(scopedPage(actions, { contextKey: 'west' }));
    expect(screen.getByRole('checkbox', { name: 'Select alpha' })).not.toBeChecked();
    const bulk = screen.getByRole('button', { name: 'Delete selected' });
    expect(bulk).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(bulk);
    expect(actions.ask).not.toHaveBeenCalled();
  });
});
