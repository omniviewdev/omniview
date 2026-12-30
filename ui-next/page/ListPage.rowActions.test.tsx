import {
  IdentityCell,
  LinkProvider,
  MenuHost,
  type LinkHandler,
  type MenuItem,
} from '@omniviewdev/kit';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { installPopover, teardown } from '../shell/notices/testing';
import type { ListPageDefinition, ListSource } from '@omniviewdev/runtime/ui/pages/v1';
import { ListPage, type ListPageProps } from './ListPage';

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

type Item = { readonly key: string; readonly name: string; readonly address: string };
const item = (key: string, name: string, address: string): Item => ({ key, name, address });
const ITEMS: readonly Item[] = [
  item('a', 'alpha', '10.0.0.1'),
  item('b', 'beta', '10.0.0.2'),
  item('c', 'gamma', ''),
];

const definition = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  columns: [
    {
      id: 'name',
      header: 'Name',
      fit: 'id',
      text: (row) => row.name,
      cell: (row) => <span>{row.name}</span>,
    },
    {
      id: 'address',
      header: 'Address',
      fit: 'fixed',
      width: 120,
      cell: (row) =>
        row.address === '' ? (
          <span role="img" aria-label="No address">
            —
          </span>
        ) : (
          row.address
        ),
    },
  ],
  lines: 1,
  getRowKey: (row) => row.key,
  searchText: (row) => row.name,
} satisfies ListPageDefinition<Item>;

const source = (rows: readonly Item[] = ITEMS): ListSource<Item> => ({
  state: { kind: 'ready' },
  rows,
  complete: true,
  refreshing: false,
  refresh: async () => undefined,
});
type Extra = Pick<
  ListPageProps<Item>,
  'onCopyValue' | 'opensRowsIn' | 'onRowMenuNotice' | 'selection'
>;
const page = (
  extra: Extra = {},
  rows?: readonly Item[],
  shown: ListPageDefinition<Item> = definition,
) => (
  <MenuHost>
    <ListPage definition={shown} source={source(rows)} {...extra} />
  </MenuHost>
);
const button = (name: string) => screen.getByRole('button', { name: `Actions for ${name}` });
const labels = () =>
  Array.from(
    screen.getAllByRole('menu').at(-1)!.querySelectorAll('[role="menuitem"], [role="separator"]'),
    (entry) =>
      entry.getAttribute('role') === 'separator' ? '—' : entry.getAttribute('aria-label'),
  );

beforeAll(installPopover);
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});
afterAll(teardown);

describe('ListPage: the button of a row and copying from it', () => {
  it('has one menu button on each row that opens the menu a right click opens', async () => {
    const rowMenu = vi.fn((row: Item): readonly MenuItem[] => [
      { kind: 'action', id: 'open', label: `Open ${row.name}`, onSelect: () => undefined },
    ]);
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

  it('opens the page the name of a row leads to in a tab behind, and in a window where the app has them', async () => {
    const user = userEvent.setup();
    const onOpen = vi.fn<LinkHandler['onOpen']>();
    const linked = {
      ...definition,
      rowMenu: (): readonly MenuItem[] => [
        { kind: 'action', id: 'name', label: 'Copy name', onSelect: () => undefined },
      ],
      columns: definition.columns.map((column) =>
        column.id === 'name'
          ? {
              ...column,
              cell: (row: Item) => (
                <IdentityCell name={row.name} to={{ page: 'item', params: { name: row.name } }} />
              ),
            }
          : column,
      ),
    };
    const drawn = (opensRowsIn: 'tab' | 'window') => (
      <LinkProvider handler={{ hrefOf: ({ page: to }) => `/${to}`, onOpen }}>
        {page({ opensRowsIn, onCopyValue: vi.fn() }, undefined, linked)}
      </LinkProvider>
    );
    const view = render(drawn('tab'));
    await user.click(button('beta'));
    expect(labels()).toEqual(['Open in new tab', '—', 'Copy name', 'Copy']);
    await user.click(screen.getByRole('menuitem', { name: 'Open in new tab' }));
    expect(onOpen).toHaveBeenLastCalledWith(
      { page: 'item', params: { name: 'beta' } },
      expect.objectContaining({ metaKey: true, ctrlKey: true, shiftKey: false }),
    );

    view.rerender(drawn('window'));
    await user.click(button('beta'));
    expect(labels()).toEqual(['Open in new tab', 'Open in new window', '—', 'Copy name', 'Copy']);
    await user.click(screen.getByRole('menuitem', { name: 'Open in new window' }));
    expect(onOpen).toHaveBeenLastCalledWith(
      { page: 'item', params: { name: 'beta' } },
      expect.objectContaining({ metaKey: false, ctrlKey: false, shiftKey: true }),
    );
    expect(onOpen).toHaveBeenCalledTimes(2);
  });

  it('copies the names of the selected rows from the menu of one of them, and of no other row', async () => {
    const user = userEvent.setup();
    const onCopyValue = vi.fn();
    render(
      page({
        onCopyValue,
        selection: { actions: [{ id: 'inspect', label: 'Inspect selected', onSelect: vi.fn() }] },
      }),
    );
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select alpha' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select gamma' }));
    await user.click(button('beta'));
    expect(labels()).toEqual(['Copy']);
    await user.keyboard('{Escape}');
    await user.click(button('gamma'));
    await user.click(screen.getByRole('menuitem', { name: 'Copy 2 names' }));
    expect(onCopyValue).toHaveBeenCalledExactlyOnceWith('alpha\ngamma');
  });

  it('stays open while its row is the same object, and acts on the newest one at the click', async () => {
    const onCopyValue = vi.fn();
    const onRowMenuNotice = vi.fn();
    const chosen = vi.fn();
    const rowMenu = (row: Item): readonly MenuItem[] => [
      { kind: 'action', id: 'open', label: 'Open', onSelect: () => chosen('own', row.address) },
    ];
    const selection: Extra['selection'] = {
      actions: [],
      getRowIdentity: (row) => row.key,
      rowItems: (row) => [
        {
          kind: 'action',
          id: 'remove',
          label: 'Remove',
          onSelect: () => chosen('host', row.address),
        },
      ],
    };
    const props = { onCopyValue, onRowMenuNotice, selection };
    const shown = { ...definition, rowMenu };
    const user = userEvent.setup();
    const { rerender } = render(page(props, undefined, shown));
    for (const [item, address] of [
      ['Open', '10.0.0.7'],
      ['Remove', '10.0.0.8'],
    ] as const) {
      await user.click(button('beta'));
      rerender(page(props, [ITEMS[0], { ...ITEMS[1], address }, ITEMS[2]], shown));
      await user.click(screen.getByRole('menuitem', { name: item }));
    }

    expect(chosen.mock.calls).toEqual([
      ['own', '10.0.0.7'],
      ['host', '10.0.0.8'],
    ]);
    await user.click(button('beta'));
    await user.click(screen.getByRole('menuitem', { name: 'Copy' }));
    rerender(page(props, [ITEMS[0], { ...ITEMS[1], address: '10.0.0.9' }, ITEMS[2]], shown));
    await user.click(screen.getByRole('menuitem', { name: 'Address' }));
    expect(onCopyValue).toHaveBeenCalledExactlyOnceWith('10.0.0.9');
    expect(onRowMenuNotice).not.toHaveBeenCalled();
  });

  it.each<[string, readonly Item[]]>([
    ['went', [ITEMS[0], ITEMS[2]]],
    ['was replaced under its key', [ITEMS[0], { ...ITEMS[1], address: 'another' }, ITEMS[2]]],
  ])('closes and says so when its object %s', async (_how, rows) => {
    const onRowMenuNotice = vi.fn();
    // An object's identity: here its address says which object it is.
    const selection: Extra['selection'] = { actions: [], getRowIdentity: (row) => row.address };
    const props = { onRowMenuNotice, selection, onCopyValue: vi.fn() };
    const { rerender } = render(page(props));
    await userEvent.setup().click(button('beta'));
    rerender(page(props, rows));
    expect(screen.queryByRole('menu')).toBeNull();
    expect(onRowMenuNotice).toHaveBeenCalledExactlyOnceWith('beta is no longer in the list');
  });

  it('acts on the newest row from inside a group too, and says so when that row no longer allows the item', async () => {
    const onRowMenuNotice = vi.fn();
    const chosen = vi.fn();
    const rowMenu = (row: Item): readonly MenuItem[] =>
      row.address === 'locked'
        ? []
        : [
            {
              kind: 'group',
              id: 'tools',
              items: [
                { kind: 'action', id: 'open', label: 'Open', onSelect: () => chosen(row.address) },
              ],
            },
          ];
    const shown = { ...definition, rowMenu };
    const user = userEvent.setup();
    const { rerender } = render(page({ onRowMenuNotice }, undefined, shown));
    for (const address of ['10.0.0.7', 'locked']) {
      await user.click(button('beta'));
      rerender(page({ onRowMenuNotice }, [ITEMS[0], { ...ITEMS[1], address }, ITEMS[2]], shown));
      await user.click(screen.getByRole('menuitem', { name: 'Open' }));
    }

    expect(chosen.mock.calls).toEqual([['10.0.0.7']]);
    expect(onRowMenuNotice).toHaveBeenCalledExactlyOnceWith('beta changed, so nothing was done.');
  });

  it('runs on the newest row the item of its own submenu, where another submenu has the same id', async () => {
    const run = vi.fn<(what: string) => void>();
    const rowMenu = (row: Item): readonly MenuItem[] =>
      ['Logs', 'Shell'].map((of) => ({
        kind: 'submenu',
        id: of,
        label: of,
        items: [
          {
            kind: 'action',
            id: 'app',
            label: `${of} app`,
            onSelect: () => {
              run(`${of} ${row.address}`);
            },
          },
        ],
      }));
    const user = userEvent.setup();
    const shown = { ...definition, rowMenu };
    const { rerender } = render(page({}, undefined, shown));
    await user.click(button('beta'));
    screen.getByRole('menuitem', { name: 'Shell' }).focus();
    await user.keyboard('{ArrowRight}');
    rerender(page({}, [ITEMS[0], { ...ITEMS[1], address: '10.0.0.9' }, ITEMS[2]], shown));
    expect(labels()).toEqual(['Shell app']);
    await user.click(screen.getByRole('menuitem', { name: 'Shell app' }));
    expect(run.mock.calls).toEqual([['Shell 10.0.0.9']]);
  });

  it('says in the open menu what the newest row allows', async () => {
    const chosen = vi.fn();
    const rowMenu = (row: Item): readonly MenuItem[] => [
      {
        kind: 'group',
        id: 'tools',
        items: [
          {
            kind: 'action',
            id: 'open',
            label: 'Open',
            disabled: row.address === 'starting' && 'Not running',
            onSelect: () => chosen(row.address),
          },
        ],
      },
    ];
    const shown = { ...definition, rowMenu };
    const user = userEvent.setup();
    const starting = [ITEMS[0], { ...ITEMS[1], address: 'starting' }, ITEMS[2]];
    const { rerender } = render(page({ onRowMenuNotice: vi.fn() }, starting, shown));
    await user.click(button('beta'));
    expect(screen.getByRole('menuitem', { name: 'Open' })).toHaveAttribute('aria-disabled', 'true');
    rerender(page({ onRowMenuNotice: vi.fn() }, ITEMS, shown));
    expect(screen.getByRole('menuitem', { name: 'Open' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
    await user.click(screen.getByRole('menuitem', { name: 'Open' }));
    expect(chosen).toHaveBeenCalledExactlyOnceWith(ITEMS[1].address);
  });

  it('takes the newer entry of its own that became another kind, and finds one that moved', async () => {
    const chosen = vi.fn();
    const onRowMenuNotice = vi.fn();
    const shell = (id: string, label: string): MenuItem => ({
      kind: 'action',
      id,
      label,
      onSelect: () => chosen(label),
    });
    const rowMenu = (row: Item): readonly MenuItem[] =>
      row.address === 'starting'
        ? [
            shell('logs', 'Logs'),
            {
              kind: 'action',
              id: 'shell',
              label: 'Shell',
              disabled: 'Not running',
              onSelect: () => undefined,
            },
          ]
        : [
            {
              kind: 'submenu',
              id: 'shell',
              label: 'Shell',
              items: [shell('app', 'app'), shell('agent', 'agent')],
            },
            shell('logs', 'Logs'),
          ];
    const shown = { ...definition, rowMenu };
    const user = userEvent.setup();
    const starting = [ITEMS[0], { ...ITEMS[1], address: 'starting' }, ITEMS[2]];
    const { rerender } = render(page({ onRowMenuNotice }, starting, shown));
    await user.click(button('beta'));
    rerender(page({ onRowMenuNotice }, ITEMS, shown));
    await user.click(screen.getByRole('menuitem', { name: 'Shell' }));
    await user.click(screen.getByRole('menuitem', { name: 'agent' }));
    await user.click(button('beta'));
    rerender(page({ onRowMenuNotice }, starting, shown));
    rerender(page({ onRowMenuNotice }, ITEMS, shown));
    await user.click(screen.getByRole('menuitem', { name: 'Logs' }));
    expect(chosen.mock.calls).toEqual([['agent'], ['Logs']]);
    expect(onRowMenuNotice).not.toHaveBeenCalled();
  });

  it('copies the text a column says of the row, where it says one', async () => {
    const onCopyValue = vi.fn();
    const stacked = {
      ...definition,
      columns: [
        {
          id: 'name',
          header: 'Name',
          fit: 'id' as const,
          text: (row: Item) => row.name,
          cell: (row: Item) => <button type="button">{row.name}</button>,
        },
      ],
    };
    render(page({ onCopyValue }, undefined, stacked));
    const user = userEvent.setup();
    await user.click(button('alpha'));
    await user.click(screen.getByRole('menuitem', { name: 'Copy' }));
    await user.click(screen.getByRole('menuitem', { name: 'Name' }));
    expect(onCopyValue).toHaveBeenCalledExactlyOnceWith('alpha');
  });
});
