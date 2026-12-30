import { MenuHost, type MenuItem } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { installPopover, teardown } from '../shell/notices/testing';
import type {
  ListFilterDefinition,
  ListFilterSource,
  ListPageDefinition,
  ListSource,
} from '@omniviewdev/runtime/ui/pages/v1';
import { ListPage, type ListPageProps } from './ListPage';
import type { ListSelectionBatch } from './selection';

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

// The row menu of a list page, against invented items: one registration for the table, items made for the row of an opening and for no other, and rows that cost what they cost without it.

type Item = { readonly key: string; readonly name: string };
const item = (key: string, name: string): Item => ({ key, name });
const ITEMS: readonly Item[] = [item('a', 'alpha'), item('b', 'beta'), item('c', 'gamma')];

const cellRenders: string[] = [];
const base = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  columns: [
    {
      id: 'name',
      header: 'Name',
      fit: 'id',
      text: (row) => row.name,
      cell: (row) => {
        cellRenders.push(row.key);
        return <button type="button">{row.name}</button>;
      },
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
const own = (row: Item): readonly MenuItem[] => [
  { kind: 'action', id: 'open', label: `Open ${row.name}`, onSelect: () => undefined },
];
const page = (
  definition: ListPageDefinition<Item>,
  rows?: readonly Item[],
  extra: Pick<ListPageProps<Item>, 'extendRowMenu' | 'selection'> = {},
) => (
  <MenuHost>
    <ListPage definition={definition} source={source(rows)} {...extra} />
  </MenuHost>
);
const rowOf = (name: string) => screen.getByRole('button', { name }).closest('tr')!;
const drawn = () =>
  within(screen.getByRole('menu'))
    .getAllByRole('menuitem')
    .map((entry) => entry.getAttribute('aria-label'));

beforeAll(installPopover);
afterEach(() => {
  cleanup();
  cellRenders.length = 0;
  vi.restoreAllMocks();
  vi.useRealTimers();
});
afterAll(teardown);

describe('ListPage: the menu of a row', () => {
  it("opens the page's own items for the row that was right-clicked and makes nothing for a row before that", () => {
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

  it("hands the row and the page's own items to what the host adds, and opens the menu of a page that has no items of its own", () => {
    const extendRowMenu = vi.fn((row: Item, items: readonly MenuItem[]): readonly MenuItem[] => [
      ...items,
      { kind: 'action', id: 'more', label: `More for ${row.key}`, onSelect: () => undefined },
    ]);
    const { rerender } = render(page({ ...base, rowMenu: own }, undefined, { extendRowMenu }));
    fireEvent.contextMenu(rowOf('alpha'), { button: 2 });
    expect(extendRowMenu).toHaveBeenCalledExactlyOnceWith(ITEMS[0], [
      expect.objectContaining({ id: 'page:0:open' }),
    ]);
    expect(drawn()).toEqual(['Open alpha', 'More for a']);
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    rerender(page(base, undefined, { extendRowMenu }));
    fireEvent.contextMenu(rowOf('beta'), { button: 2 });
    expect(extendRowMenu).toHaveBeenLastCalledWith(ITEMS[1], []);
    expect(drawn()).toEqual(['More for b']);
  });

  it.each<[string, () => readonly MenuItem[]]>([
    [
      'throws',
      () => {
        throw new Error('Private rowMenu failure');
      },
    ],
    ['answers what is not a list', () => 'items' as never],
  ])(
    'contains a rowMenu that %s: no items of its own, what the host adds still shows, and it is said once for the page',
    (_how, rowMenu) => {
      const say = vi.spyOn(console, 'error').mockImplementation(() => undefined);
      const extendRowMenu = (row: Item, items: readonly MenuItem[]): readonly MenuItem[] => [
        ...items,
        { kind: 'action', id: 'more', label: `More for ${row.key}`, onSelect: () => undefined },
      ];
      render(page({ ...base, rowMenu }, undefined, { extendRowMenu }));
      fireEvent.contextMenu(rowOf('alpha'), { button: 2 });
      expect(drawn()).toEqual(['More for a']);
      fireEvent.contextMenu(rowOf('beta'), { button: 2 });
      expect(drawn()).toEqual(['More for b']);
      expect(say).toHaveBeenCalledOnce();
    },
  );

  // The host draws its own items by keys of its own (`omniview.menu:…`, the id of an action, `extension:…`). A page chooses the ids of its items, and one that chose such a key,
  // or the key of another of its items, must not stand for the host's item: the items of a menu are all keyed apart, and a choice reaches the item that was chosen.
  it('keys every item of the page apart from every item of the host and from each other, whatever ids the page chose', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const chosen = {
      page: vi.fn(),
      pageDelete: vi.fn(),
      first: vi.fn(),
      second: vi.fn(),
      native: vi.fn(),
    };
    const NATIVE = 'omniview/resource.delete.v1';
    const items = (): readonly MenuItem[] => [
      { kind: 'action', id: 'omniview.menu:row', label: 'Page menu row', onSelect: chosen.page },
      {
        kind: 'action',
        id: 'page:omniview.menu:row',
        label: 'Page prefixed row',
        onSelect: () => undefined,
      },
      { kind: 'action', id: NATIVE, label: 'Page delete', onSelect: chosen.pageDelete },
      { kind: 'action', id: 'open', label: 'Open first', onSelect: chosen.first },
      { kind: 'action', id: 'open', label: 'Open second', onSelect: chosen.second },
    ];
    const rowItems: NonNullable<NonNullable<ListPageProps<Item>['selection']>['rowItems']> = () => [
      { kind: 'action', id: NATIVE, label: 'Delete', destructive: true, onSelect: chosen.native },
    ];
    const seen: string[][] = [];
    const extendRowMenu = (_row: Item, all: readonly MenuItem[]): readonly MenuItem[] => {
      seen.push(all.map((entry) => entry.id));
      return all;
    };

    render(
      page({ ...base, rowMenu: items }, undefined, {
        selection: { actions: [], rowItems },
        extendRowMenu,
      }),
    );
    fireEvent.contextMenu(rowOf('alpha'), { button: 2 });
    expect(drawn()).toEqual([
      'Page menu row',
      'Page prefixed row',
      'Page delete',
      'Open first',
      'Open second',
      'Delete',
    ]);
    const ids = seen.at(-1) ?? [];
    expect(ids).toHaveLength(6);
    expect(new Set(ids).size).toBe(6);
    expect(ids.filter((id) => id === NATIVE)).toEqual([NATIVE]);
    expect(ids.filter((id) => id.startsWith('omniview.menu:'))).toEqual([]);

    const user = userEvent.setup();
    await user.click(screen.getByRole('menuitem', { name: 'Delete' }));
    expect(chosen.native).toHaveBeenCalledOnce();
    expect(chosen.pageDelete).not.toHaveBeenCalled();
    fireEvent.contextMenu(rowOf('alpha'), { button: 2 });
    await user.click(screen.getByRole('menuitem', { name: 'Page delete' }));
    expect(chosen.pageDelete).toHaveBeenCalledOnce();
    expect(chosen.native).toHaveBeenCalledOnce();
    fireEvent.contextMenu(rowOf('alpha'), { button: 2 });
    await user.click(screen.getByRole('menuitem', { name: 'Open second' }));
    expect(chosen.second).toHaveBeenCalledOnce();
    expect(chosen.first).not.toHaveBeenCalled();
    expect(error.mock.calls.filter((call) => String(call[0]).includes('same key'))).toEqual([]);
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

it('retires the header menu when the host action revision changes within the same list scope', () => {
  const previous = vi.fn();
  const current = vi.fn();
  const ready = source();
  const draw = (menuRevision: string, onSelect: () => void) => (
    <MenuHost>
      <ListPage
        definition={base}
        source={ready}
        withMenus={(_rows, renderList) =>
          renderList({
            commands: { menu: [{ id: 'inspect', label: 'Inspect', onSelect }] },
            menuRevision,
          })
        }
      />
    </MenuHost>
  );
  const { rerender } = render(draw('first', previous));
  const trigger = screen.getByRole('button', { name: 'More actions for Items' });
  fireEvent.click(trigger);
  expect(screen.getByRole('menuitem', { name: 'Inspect' })).toBeVisible();

  rerender(draw('second', current));
  expect(screen.queryByRole('menu')).toBeNull();
  fireEvent.click(trigger);
  fireEvent.click(screen.getByRole('menuitem', { name: 'Inspect' }));
  expect(previous).not.toHaveBeenCalled();
  expect(current).toHaveBeenCalledOnce();
});

describe('ListPage: row focus', () => {
  it('follows keyboard focus without opening the row menu or publishing a row during refresh', async () => {
    const user = userEvent.setup();
    const onRowFocus = vi.fn();
    const rowMenu = vi.fn(own);
    const definition = { ...base, rowMenu };
    const draw = (refreshing: boolean) => (
      <MenuHost>
        <ListPage
          definition={definition}
          source={{ ...source(), refreshing }}
          onRowFocus={onRowFocus}
        />
      </MenuHost>
    );
    const { rerender } = render(draw(false));
    expect(onRowFocus).not.toHaveBeenCalled();

    act(() => {
      screen.getByRole('button', { name: 'alpha' }).focus();
    });
    // The arrows move between the rows' controls: the menu button after the row's own, and the same place in the next row.
    await user.keyboard('{ArrowRight}');
    expect(screen.getByRole('button', { name: 'Actions for alpha' })).toHaveFocus();
    await user.keyboard('{ArrowLeft}{ArrowDown}');
    expect(screen.getByRole('button', { name: 'beta' })).toHaveFocus();
    expect(onRowFocus.mock.calls).toEqual([
      [ITEMS[0], 'a'],
      [ITEMS[0], 'a'],
      [ITEMS[0], 'a'],
      [ITEMS[1], 'b'],
    ]);
    expect(rowMenu).not.toHaveBeenCalled();

    rerender(draw(true));
    await user.keyboard('{ArrowDown}');
    expect(screen.getByRole('button', { name: 'gamma' })).toHaveFocus();
    expect(onRowFocus).toHaveBeenLastCalledWith(undefined, undefined);
    expect(rowMenu).not.toHaveBeenCalled();
  });
});

describe('ListPage: selection and row actions', () => {
  type Selection = NonNullable<ListPageProps<Item>['selection']>;
  const filterDefinition: ListFilterDefinition<Item> = {
    ...base,
    columns: base.columns.map((column) => ({ ...column, sortKey: (row: Item) => row.name })),
    filters: {
      fields: [
        {
          id: 'state',
          label: 'State',
          kind: 'choice',
          read: (row) => (row.key === 'b' ? 'inactive' : 'active'),
          options: [
            { value: 'active', label: 'Active' },
            { value: 'inactive', label: 'Inactive' },
          ],
        },
      ],
    },
  };
  const scopedPage = (
    selection: Selection,
    filtering: Partial<ListFilterSource<Item>['filtering']> = {},
    definition = filterDefinition,
  ) => (
    <MenuHost>
      <ListPage
        kind="filter-list"
        definition={definition}
        selection={selection}
        source={{
          ...source(),
          filtering: {
            contextKey: 'east',
            access: 'readable',
            received: 'snapshot',
            enumeration: 'exhausted',
            ...filtering,
          },
        }}
      />
    </MenuHost>
  );
  const checkbox = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
  const headerCheckbox = () => checkbox('all loaded rows');
  const inspectButton = () => screen.getByRole('button', { name: 'Inspect selected' });

  // A list whose identities come with its actions names none while it may be out of date: an identity that is missing says nothing of the object.
  it('does not take a row for gone because its identity was not known while the list was out of date', () => {
    const notice = vi.fn();
    const identified: Selection = {
      actions: [{ id: 'inspect', label: 'Inspect selected', onSelect: () => undefined }],
      getRowIdentity: (row) => `object:${row.key}`,
    };
    const listed = (access: 'readable' | 'stale') => (
      <MenuHost>
        <ListPage
          kind="filter-list"
          definition={{ ...filterDefinition, rowMenu: own }}
          selection={access === 'stale' ? undefined : identified}
          onRowMenuNotice={notice}
          source={{
            ...source(),
            filtering: {
              contextKey: 'east',
              access,
              received: 'snapshot',
              enumeration: 'exhausted',
            },
          }}
        />
      </MenuHost>
    );
    const { rerender } = render(listed('readable'));
    rerender(listed('stale'));
    fireEvent.contextMenu(rowOf('alpha'), { button: 2, clientX: 40, clientY: 60 });
    rerender(listed('readable'));

    expect(screen.getByRole('menuitem', { name: 'Open alpha' })).not.toHaveAttribute(
      'aria-disabled',
    );
    expect(notice).not.toHaveBeenCalled();
  });

  it('names checkboxes from row labels or identity text without capturing action targets', () => {
    const witness = vi.fn(() => {
      throw new Error('Target resolution failed');
    });
    render(
      page(
        {
          ...base,
          rowLabel: (row) => {
            if (row.name === 'beta') {
              throw new Error('Row label failed');
            }

            return row.name === 'alpha' ? '  \u001b[31mNamed\nalpha ' : undefined;
          },
          columns: base.columns.map((column) => ({
            ...column,
            text: (row) =>
              row.name === 'gamma' ? '' : [{ text: row.name }, { text: 'Secondary text' }],
          })),
        },
        undefined,
        {
          selection: {
            actions: [{ id: 'inspect', label: 'Inspect selected', onSelect: vi.fn() }],
            capture: {
              action: 'inspect',
              max: 50,
              required: () => true,
              witness,
              reason: 'Target unavailable.',
            },
          },
        },
      ),
    );

    expect(
      within(rowOf('alpha')).getByRole('checkbox', { name: 'Select Named alpha' }),
    ).toBeVisible();
    expect(within(rowOf('beta')).getByRole('checkbox', { name: 'Select beta' })).toBeVisible();
    expect(within(rowOf('gamma')).getByRole('checkbox', { name: 'Select Item' })).toBeVisible();
    expect(witness).not.toHaveBeenCalled();
  });

  it('keeps a row menu action separate from the bulk selection and clears only its accepted row', async () => {
    const inspect = vi.fn();
    const rowItems: NonNullable<NonNullable<ListPageProps<Item>['selection']>['rowItems']> = (
      row,
      batch,
    ) => [
      {
        kind: 'action',
        id: 'archive-one',
        label: `Archive ${row.name}`,
        onSelect: () => {
          inspect(batch.rows);
          batch.clear(new Set(batch.rowKeys));
        },
      },
    ];
    render(
      page({ ...base, rowMenu: own }, undefined, {
        selection: {
          actions: [{ id: 'inspect', label: 'Inspect selected', onSelect: vi.fn() }],
          rowItems,
        },
      }),
    );
    const alpha = screen.getByRole('checkbox', { name: 'Select alpha' });
    const beta = screen.getByRole('checkbox', { name: 'Select beta' });
    fireEvent.click(alpha);
    fireEvent.click(beta);
    fireEvent.contextMenu(rowOf('beta'), { button: 2 });
    expect(drawn()).toEqual(['Open beta', 'Archive beta']);
    await userEvent.setup().click(screen.getByRole('menuitem', { name: 'Archive beta' }));
    expect(inspect).toHaveBeenCalledExactlyOnceWith([ITEMS[1]]);
    expect(alpha).toBeChecked();
    expect(beta).not.toBeChecked();
  });

  it('draws the selection in the footer and no row of its own between the toolbar and the table', () => {
    render(
      scopedPage({ actions: [{ id: 'inspect', label: 'Inspect selected', onSelect: vi.fn() }] }),
    );
    const view = document.querySelector<HTMLElement>('[data-ov-view]')!;
    const toolbarBlocks = view.querySelectorAll('[data-ov-block="toolbar"]');
    expect(toolbarBlocks).toHaveLength(1);
    fireEvent.click(checkbox('alpha'));
    expect(view.querySelectorAll('[data-ov-block="toolbar"]')).toHaveLength(1);
    expect(screen.queryByRole('group', { name: 'Row selection' })).not.toBeInTheDocument();
    const footer = within(view.querySelector<HTMLElement>('[data-ov-part="footer"]')!);
    expect(footer.getByText('1 selected')).toBeVisible();
    expect(footer.getByRole('button', { name: 'Clear selection' })).toBeVisible();
    expect(footer.getByRole('button', { name: 'Inspect selected' })).toBeVisible();
    expect(
      within(toolbarBlocks[0] as HTMLElement).queryByRole('button', {
        name: /Clear selection|Inspect selected/,
      }),
    ).not.toBeInTheDocument();
  });

  it('keeps what applied facets and search hide, while the header selects only matching rows and sort stays in force', () => {
    vi.useFakeTimers();
    const inspect = vi.fn<(batch: ListSelectionBatch<Item>) => void>();
    render(
      scopedPage({ actions: [{ id: 'inspect', label: 'Inspect selected', onSelect: inspect }] }),
    );
    fireEvent.click(checkbox('alpha'));
    fireEvent.click(checkbox('beta'));
    const nameHeader = () => screen.getByRole('columnheader', { name: 'Name' });
    const sort = within(nameHeader()).getByRole('button', { name: 'Name' });
    fireEvent.click(sort);
    fireEvent.click(sort);
    expect(checkbox('alpha')).toBeChecked();
    expect(checkbox('beta')).toBeChecked();

    fireEvent.click(screen.getByRole('button', { name: 'Add filter' }));
    const panel = within(screen.getByRole('dialog', { name: 'Filter fields' }));
    fireEvent.click(panel.getByRole('button', { name: 'State' }));
    act(() => {
      vi.advanceTimersByTime(20);
    });
    fireEvent.click(
      within(panel.getByRole('group', { name: 'State values' })).getByRole('checkbox', {
        name: 'Active',
      }),
    );
    fireEvent.click(panel.getByRole('button', { name: 'Close filter fields' }));

    expect(screen.queryByRole('checkbox', { name: 'Select beta' })).toBeNull();
    expect(checkbox('alpha')).toBeChecked();
    expect(screen.getByText('2 selected')).toBeVisible();
    expect(inspectButton()).toHaveAttribute('aria-disabled', 'true');
    expect(nameHeader()).toHaveAttribute('aria-sort', 'descending');
    fireEvent.click(headerCheckbox());
    fireEvent.click(inspectButton());
    expect(inspect).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ rows: [ITEMS[0], ITEMS[2]], rowKeys: ['a', 'c'] }),
    );
    expect(inspect.mock.calls[0][0].current()).toEqual([ITEMS[0], ITEMS[2]]);

    const search = screen.getByRole('searchbox', { name: 'Search Items' });
    fireEvent.change(search, { target: { value: 'gamma' } });
    expect(checkbox('gamma')).toBeChecked();
    fireEvent.keyDown(search, { key: 'Enter' });
    expect(checkbox('gamma')).toBeChecked();
    expect(screen.getByText('2 selected')).toBeVisible();
    expect(inspect.mock.calls[0][0].current()).toBeUndefined();
    fireEvent.click(screen.getByRole('button', { name: 'Clear selection' }));
    fireEvent.click(headerCheckbox());
    fireEvent.click(inspectButton());
    expect(inspect).toHaveBeenNthCalledWith(
      2,
      expect.objectContaining({ rows: [ITEMS[2]], rowKeys: ['c'] }),
    );

    fireEvent.click(screen.getByRole('button', { name: 'Clear search and filters' }));
    expect(headerCheckbox()).toBePartiallyChecked();
    expect(nameHeader()).toHaveAttribute('aria-sort', 'descending');
    fireEvent.click(headerCheckbox());
    fireEvent.click(screen.getByRole('button', { name: 'Clear selection' }));
    expect(search).toHaveFocus();
    expect(checkbox('beta')).not.toBeChecked();
  });

  it.each(['activate', 'retry'] as const)(
    'refuses to %s a selection action after filter-key authority is withdrawn without a publication',
    (trigger) => {
      vi.useFakeTimers();
      let mode: 'values' | 'hidden' = 'values';
      const definition: ListFilterDefinition<Item> = {
        ...filterDefinition,
        filters: {
          fields: [
            {
              id: 'labels',
              label: 'Labels',
              kind: 'keyed',
              keyMode: () => mode,
              keys: () => ({ names: ['track'], complete: true }),
              read: (row) => (row.key === 'a' ? 'stable' : undefined),
            },
          ],
        },
      };
      const inspect = vi.fn<(batch: ListSelectionBatch<Item>) => void>();
      render(
        scopedPage(
          { actions: [{ id: 'inspect', label: 'Inspect selected', onSelect: inspect }] },
          {},
          definition,
        ),
      );

      fireEvent.click(screen.getByRole('button', { name: 'Add filter' }));
      const panel = within(screen.getByRole('dialog', { name: 'Filter fields' }));
      fireEvent.click(panel.getByRole('button', { name: 'Labels' }));
      act(() => {
        vi.advanceTimersByTime(20);
      });
      fireEvent.click(
        within(panel.getByRole('group', { name: 'Labels keys' })).getByRole('button', {
          name: 'track',
        }),
      );
      fireEvent.click(panel.getByRole('button', { name: 'Close filter fields' }));
      expect(screen.queryByRole('checkbox', { name: 'Select beta' })).toBeNull();
      fireEvent.click(checkbox('alpha'));

      if (trigger === 'retry') {
        fireEvent.click(inspectButton());
        const batch = inspect.mock.calls[0][0];
        expect(batch.current()).toEqual([ITEMS[0]]);
        mode = 'hidden';
        act(() => {
          expect(batch.current()).toBeUndefined();
        });
      } else {
        mode = 'hidden';
        fireEvent.click(inspectButton());
        expect(inspect).not.toHaveBeenCalled();
      }

      expect(screen.queryByRole('table')).toBeNull();
      expect(
        screen.getByRole('button', { name: 'Remove unavailable key from Labels' }),
      ).toBeVisible();
    },
  );

  it.each(['stale', 'denied'] as const)(
    'retires row actions while %s, even if the same scope returns, and the selection only where access is denied',
    (access) => {
      const inspect = vi.fn<(batch: ListSelectionBatch<Item>) => void>();
      const captureRow = vi.fn<(batch: ListSelectionBatch<Item>) => void>();
      const selection: Selection = {
        actions: [{ id: 'inspect', label: 'Inspect selected', onSelect: inspect }],
        rowItems: (row, batch) => {
          captureRow(batch);
          return [
            { kind: 'action', id: 'open', label: `Open ${row.name}`, onSelect: () => undefined },
          ];
        },
      };
      const { rerender } = render(scopedPage(selection));
      fireEvent.click(checkbox('alpha'));
      fireEvent.click(inspectButton());
      fireEvent.contextMenu(rowOf('alpha'), { button: 2, clientX: 40, clientY: 60 });
      expect(screen.getByRole('menuitem', { name: 'Open alpha' })).toBeVisible();
      expect(captureRow.mock.calls[0][0].current()).toEqual([ITEMS[0]]);

      rerender(scopedPage(selection, { access }));
      if (access === 'stale') {
        // The menu stays with the host's item unavailable, and one opened now has it so too.
        expect(screen.getByRole('menuitem', { name: 'Open alpha' })).toHaveAttribute(
          'aria-disabled',
          'true',
        );
        fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
        fireEvent.contextMenu(rowOf('alpha'), { button: 2, clientX: 40, clientY: 60 });
        expect(screen.getByRole('menuitem', { name: 'Open alpha' })).toHaveAttribute(
          'aria-disabled',
          'true',
        );
        expect(captureRow.mock.lastCall![0].current()).toBeUndefined();
        // The rows stay with their column and what was selected, all unavailable.
        expect(checkbox('alpha')).toHaveAttribute('aria-disabled', 'true');
        expect(checkbox('alpha')).toBeChecked();
        expect(inspectButton()).toHaveAttribute('aria-disabled', 'true');
      } else {
        expect(screen.queryByRole('menu')).toBeNull();
        expect(screen.queryByRole('button', { name: 'Inspect selected' })).toBeNull();
      }

      rerender(scopedPage(selection));
      expect((checkbox('alpha') as HTMLInputElement).checked).toBe(access === 'stale');
      expect(inspect.mock.calls[0][0].current()).toBeUndefined();
      expect(captureRow.mock.calls[0][0].current()).toBeUndefined();
    },
  );
});
