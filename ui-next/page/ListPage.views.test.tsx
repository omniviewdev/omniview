import { MenuHost, ResourceCard } from '@omniviewdev/kit';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import type { ListPageDefinition, ListSource } from '@omniviewdev/runtime/ui/pages/v1';
import { installPopover, teardown } from '../shell/notices/testing';
import { ListPage, type ListPageProps } from './ListPage';
import type { PageMemory } from './memory';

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

// A list's groups, cards and lead, against invented items.

type Item = { readonly key: string; readonly name: string; readonly family?: string };
const ITEMS: readonly Item[] = [
  { key: 'd', name: 'delta' },
  { key: 'c', name: 'gamma', family: 'two' },
  { key: 'a', name: 'alpha', family: 'one' },
  { key: 'b', name: 'beta', family: 'two' },
];

const base = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  columns: [
    {
      id: 'name',
      header: 'Name',
      fit: 'id',
      text: (row) => row.name,
      sortKey: (row) => row.name,
      cell: (row) => row.name,
    },
  ],
  lines: 1,
  getRowKey: (row) => row.key,
  searchText: (row) => row.name,
  defaultSort: { column: 'name', direction: 'ascending' },
  rowMenu: (row) => [
    { kind: 'action', id: 'x', label: `Do ${row.name}`, onSelect: () => undefined },
  ],
} satisfies ListPageDefinition<Item>;

const groups = {
  label: 'Grouping',
  flat: 'Flat',
  grouped: 'By family',
  by: (row: Item) =>
    row.family === undefined ? undefined : { id: row.family, label: `Family ${row.family}` },
};
const cards = {
  label: 'Cards',
  table: 'Table',
  first: true as const,
  Card: ({ row, menu }: { row: Item; menu?: { id: string; key: string } }) => {
    if (row.name === 'broken') {
      throw new Error('no card');
    }

    return <ResourceCard title={row.name} menu={menu} />;
  },
};

const source = (rows: readonly Item[] = ITEMS): ListSource<Item> => ({
  state: { kind: 'ready' },
  rows,
  complete: true,
  refreshing: false,
  refresh: async () => undefined,
});

const page = (
  definition: ListPageDefinition<Item>,
  extra: Partial<
    Pick<ListPageProps<Item>, 'pluginLead' | 'memory' | 'onDrawnRows' | 'onRowActivate'>
  > = {},
  rows?: readonly Item[],
) => (
  <MenuHost>
    <ListPage definition={definition} source={source(rows)} {...extra} />
  </MenuHost>
);
const lines = () =>
  screen
    .getAllByRole('row')
    .slice(1)
    .map((row) => row.textContent);
const titles = () => screen.getAllByRole('listitem').map((item) => item.textContent);
const memoryOf = (): PageMemory => {
  let held: unknown;
  const memory: PageMemory = {
    read: () => held,
    write: (next) => {
      held = next;
    },
  };
  return memory;
};

beforeAll(installPopover);
afterAll(teardown);
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('a list with groups', () => {
  it('lists flat until grouped is chosen: then headings, ordered by their first row, the rows of no group last, and the choice is kept', async () => {
    const user = userEvent.setup();
    const memory = memoryOf();
    const open = vi.fn();
    const { unmount } = render(page({ ...base, groups }, { memory, onRowActivate: open }));
    expect(lines()).toEqual(['alpha', 'beta', 'delta', 'gamma']);
    await user.click(screen.getByRole('radio', { name: 'By family' }));
    expect(lines().map((line) => line.replace(/\d+$/u, ''))).toEqual([
      'Family one',
      'alpha',
      'Family two',
      'beta',
      'gamma',
      'delta',
    ]);
    expect(document.querySelector('[data-ov-part="footer"]')?.textContent).toContain('4 Items');
    // A heading folds, is not opened as a row, and has no menu of a row.
    await user.click(screen.getByText('Family two'));
    expect(screen.queryByRole('cell', { name: 'beta' })).toBeNull();
    expect(open).not.toHaveBeenCalled();
    expect(screen.queryByRole('button', { name: /Family/u })).toBeNull();
    fireEvent.contextMenu(screen.getByRole('cell', { name: 'alpha' }).closest('tr')!, {
      button: 2,
    });
    expect(screen.getByRole('menuitem', { name: 'Do alpha' })).toBeDefined();
    await user.keyboard('{Escape}');
    unmount();
    render(page({ ...base, groups }, { memory }));
    expect(screen.getByRole<HTMLInputElement>('radio', { name: 'By family' }).ariaChecked).toBe(
      'true',
    );
  });

  it('searches in the grouped view, and lists a row whose group the page fails on with no group', async () => {
    const user = userEvent.setup();
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const by = (row: Item) => {
      if (row.name === 'alpha') {
        throw new Error('no group');
      }

      return groups.by(row);
    };
    render(page({ ...base, groups: { ...groups, by } }));
    await user.click(screen.getByRole('radio', { name: 'By family' }));
    expect(screen.getByRole('cell', { name: 'alpha' })).toBeDefined();
    expect(error.mock.calls.map(([said]) => said as unknown)).toEqual([
      '[page] the group of a row failed, so it is listed with no group',
    ]);
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'beta' } });
    fireEvent.keyDown(screen.getByRole('searchbox'), { key: 'Enter' });
    expect(lines().join()).toContain('Family two');
    expect(lines().join()).not.toContain('gamma');
    expect(lines().join()).not.toContain('delta');
  });
});

it('lists a row with no group where the words of its group are no text', async () => {
  const user = userEvent.setup();
  const by = (row: Parameters<typeof groups.by>[0]) =>
    row.name === 'beta'
      ? { id: 'odd', label: { not: 'text' } as unknown as string }
      : groups.by(row);
  render(page({ ...base, groups: { ...groups, by } }));
  await user.click(screen.getByRole('radio', { name: 'By family' }));
  expect(screen.getByRole('cell', { name: 'beta' })).toBeDefined();
});

describe('a group that is folded', () => {
  it('opens for a search, whose matches it would hide, and is folded again after it', async () => {
    const user = userEvent.setup();
    const seek = (value: string) => {
      fireEvent.change(screen.getByRole('searchbox'), { target: { value } });
      fireEvent.keyDown(screen.getByRole('searchbox'), { key: 'Enter' });
    };
    render(page({ ...base, groups }));
    await user.click(screen.getByRole('radio', { name: 'By family' }));
    await user.click(screen.getByText('Family one'));
    seek('alpha');
    expect(screen.getByRole('cell', { name: 'alpha' })).toBeDefined();
    await user.click(screen.getByText('Family one'));
    expect(screen.queryByRole('cell', { name: 'alpha' })).toBeNull();
    seek('gamma');
    await user.click(screen.getByText('Family two'));
    seek('');
    expect(screen.queryByRole('cell', { name: 'alpha' })).toBeNull();
    expect(screen.getByRole('cell', { name: 'gamma' })).toBeDefined();
    expect(screen.getByRole('cell', { name: 'delta' })).toBeDefined();
  });
});

describe('a list with cards', () => {
  it('goes on saying which rows are on screen when the table takes the place of the cards', async () => {
    const user = userEvent.setup();
    const drawn = vi.fn();
    render(page({ ...base, cards }, { onDrawnRows: drawn }));
    await user.click(screen.getByRole('radio', { name: 'Table' }));
    expect(drawn.mock.lastCall![0]).toHaveLength(4);
    await user.click(screen.getByRole('radio', { name: 'Cards' }));
    expect(drawn.mock.lastCall![0]).toHaveLength(4);
  });

  it('draws cards first, from the sorted and searched rows, with the row menu, and the table on choosing', async () => {
    const user = userEvent.setup();
    render(page({ ...base, cards }));
    expect(screen.queryByRole('table')).toBeNull();
    expect(titles()).toEqual(['alpha', 'beta', 'delta', 'gamma']);
    fireEvent.contextMenu(screen.getByText('beta'), { button: 2 });
    expect(screen.getByRole('menuitem', { name: 'Do beta' })).toBeDefined();
    await user.keyboard('{Escape}');
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'gam' } });
    fireEvent.keyDown(screen.getByRole('searchbox'), { key: 'Enter' });
    expect(titles()).toEqual(['gamma']);
    await user.click(screen.getByRole('radio', { name: 'Table' }));
    expect(lines()).toEqual(['gamma']);
  });

  it('keeps the other cards when one cannot be drawn, and holds all choices in one switch', () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    render(page({ ...base, cards, groups }, {}, [...ITEMS, { key: 'e', name: 'broken' }]));
    expect(screen.getByText('This card failed to display.')).toBeDefined();
    expect(screen.getByText('alpha')).toBeDefined();
    expect(
      within(screen.getByRole('radiogroup', { name: 'Grouping' }))
        .getAllByRole('radio')
        .map((radio) => radio.textContent),
    ).toEqual(['Cards', 'Flat', 'By family']);
  });
});

describe("a list's lead", () => {
  it('comes and goes above the toolbar while the list keeps its search and scroll, and one that fails leaves the list', () => {
    const { rerender } = render(page(base));
    const table = screen.getByRole('table');
    const region = table.closest<HTMLElement>('[role="region"]')!;
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'alp' } });
    region.scrollTop = 30;
    rerender(page(base, { pluginLead: <p>creating one</p> }));
    const note = screen.getByText('creating one');
    expect(
      note.compareDocumentPosition(screen.getByRole('searchbox')) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    rerender(page(base, { pluginLead: null }));
    expect(screen.getByRole('table')).toBe(table);
    expect(region.scrollTop).toBe(30);
    expect(screen.getByRole<HTMLInputElement>('searchbox').value).toBe('alp');
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const Broken = () => {
      throw new Error('no lead');
    };
    rerender(page(base, { pluginLead: <Broken /> }));
    expect(screen.getByRole('table')).toBe(table);
  });
});
