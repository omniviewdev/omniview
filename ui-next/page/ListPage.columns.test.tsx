import type * as Kit from '@omniviewdev/kit';
import type { DataTableColumn, DataTableSort } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  ListFilterDefinition,
  ListFilterSource,
  ListPageDefinition,
  ListSource,
} from '@omniviewdev/runtime/ui/pages/v1';
import {
  createColumnLayoutStore,
  FIRST_READ_MS,
  SAVE_DELAY_MS,
  type ColumnLayoutBinding,
} from './columnLayout';
import { fakeBackend } from './columnLayout/testing';
import { ListPage } from './ListPage';
import type { PageMemory } from './memory';

// What the table is handed, as the page hands it, and the kit's own table drawing it: DataView is the kit's, wrapped to say what it was given.
type Table = {
  readonly layout?: unknown;
  readonly onLayoutChange?: unknown;
  readonly sort?: DataTableSort | undefined;
};
const probe = vi.hoisted(() => ({ tables: [] as unknown[] }));
vi.mock('@omniviewdev/kit', async (importOriginal) => {
  const kit = await importOriginal<typeof Kit>();
  return {
    ...kit,
    DataView: (props: Parameters<typeof kit.DataView>[0]) => {
      if (props.table !== undefined) {
        probe.tables.push(props.table);
      }

      return kit.DataView(props);
    },
  };
});
const tables = () => probe.tables as readonly Table[];
const lastTable = () => tables().at(-1)!;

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

// The page is plugin-agnostic, so the tests are too: invented items.
type Item = {
  readonly key: string;
  readonly name: string;
  readonly state: string;
  readonly count: number;
};

const ITEMS: readonly Item[] = [
  { key: 'a', name: 'gamma', state: 'Running', count: 3 },
  { key: 'b', name: 'alpha', state: 'Failed', count: 10 },
  { key: 'c', name: 'beta', state: 'Running', count: 9 },
];

const cell = vi.fn((_row: Item) => undefined);
const COLUMNS: ReadonlyArray<DataTableColumn<Item>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    text: (row) => row.name,
    cell: (row) => {
      cell(row);
      return row.name;
    },
    sortKey: (row) => row.name,
  },
  {
    id: 'state',
    header: 'State',
    fit: 'fixed',
    width: 120,
    cell: (row) => row.state,
    sortKey: (row) => row.state,
  },
  {
    id: 'count',
    header: 'Count',
    fit: 'fixed',
    width: 80,
    align: 'end',
    cell: (row) => String(row.count),
    sortKey: (row) => row.count,
    sortKind: 'number',
  },
  { id: 'note', header: 'Note', fit: 'fixed', width: 80, cell: () => 'note' },
];

const definition: ListPageDefinition<Item> = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  columns: COLUMNS,
  lines: 1,
  getRowKey: (row) => row.key,
  searchText: (row) => row.name,
  defaultSort: { column: 'name', direction: 'ascending' },
};

const filterDefinition: ListFilterDefinition<Item> = {
  title: definition.title,
  nouns: definition.nouns,
  columns: COLUMNS,
  lines: 1,
  getRowKey: definition.getRowKey,
  searchText: definition.searchText,
  defaultSort: definition.defaultSort,
  filters: {
    fields: [
      {
        id: 'state',
        label: 'State',
        kind: 'choice',
        read: (row) => row.state,
        options: [
          { value: 'Running', label: 'Running' },
          { value: 'Failed', label: 'Failed' },
        ],
      },
    ],
  },
};

const source = (over: Partial<ListSource<Item>> = {}): ListSource<Item> => ({
  state: { kind: 'ready' },
  rows: ITEMS,
  complete: true,
  refreshing: false,
  refresh: async () => undefined,
  ...over,
});
const filterSource = (
  filtering: Partial<ListFilterSource<Item>['filtering']> = {},
): ListFilterSource<Item> => ({
  ...source(),
  filtering: {
    contextKey: 'items/east',
    access: 'readable',
    received: 'snapshot',
    enumeration: 'exhausted',
    ...filtering,
  },
});

const SCOPE = 'type:acme/res:/items';
const OTHER = 'type:acme/res:/gadgets';

/** What the owner's data holds: this list's columns, and another list's. */
const stored = (columns: unknown, other: unknown = [{ id: 'x' }]) => ({
  version: 1,
  lists: { [SCOPE]: { columns }, [OTHER]: { columns: other } },
});

function layoutOf(document: unknown) {
  const backend = fakeBackend(document);
  const store = createColumnLayoutStore({
    backend,
    lifecycle: { onHide: () => () => undefined },
    report: vi.fn(),
  });
  store.activate();
  backend.answer();
  const binding: ColumnLayoutBinding = { store, scope: SCOPE };
  return { backend, store, binding };
}

const rowNames = () =>
  within(screen.getByRole('grid'))
    .getAllByRole('row')
    .slice(1)
    .map((row) => within(row).getAllByRole('cell')[0]?.textContent);
const headers = () => screen.getAllByRole('columnheader').map((header) => header.textContent);
const slots = (root: ParentNode = document) =>
  root.querySelectorAll('[data-ov-part="columns-slot"]');

function memoryOf(initial: unknown = null) {
  let held = initial;
  const writes: unknown[] = [];
  const memory: PageMemory = {
    read: () => held,
    write: (value) => {
      held = value;
      writes.push(value);
    },
  };
  return { memory, writes };
}

beforeEach(() => {
  probe.tables.length = 0;
  cell.mockClear();
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe("ListPage: the columns are the person's", () => {
  it("hands the table the layout of the list's scope and a way to change it, and the table draws the columns the layout keeps in the order it says", () => {
    const { binding } = layoutOf(
      stored([{ id: 'name' }, { id: 'note' }, { id: 'state' }, { id: 'count', hidden: true }]),
    );
    render(<ListPage definition={definition} source={source()} columnLayout={binding} />);
    expect(lastTable().layout).toEqual({
      order: ['name', 'note', 'state', 'count'],
      hidden: ['count'],
    });
    expect(lastTable().onLayoutChange).toBeTypeOf('function');
    expect(headers()).toEqual(['Name', 'Note', 'State']);
  });

  it('writes the layout the table reports, once, for the scope of the list and no other', async () => {
    const { backend, binding } = layoutOf(stored([{ id: 'name' }]));
    render(<ListPage definition={definition} source={source()} columnLayout={binding} />);
    const change = lastTable().onLayoutChange as (next: unknown) => void;
    act(() => {
      change({ order: ['name', 'state'], widths: { state: 150 } });
      change({ order: ['name', 'state'], widths: { state: 160 } });
    });
    expect(backend.swaps).toHaveLength(0);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });
    expect(backend.swaps).toHaveLength(1);
    expect(backend.host().value).toEqual({
      version: 1,
      lists: {
        [SCOPE]: { columns: [{ id: 'name' }, { id: 'state', width: 160 }] },
        [OTHER]: { columns: [{ id: 'x' }] },
      },
    });
  });

  it('declares what it draws before the host has answered: the columns as declared, with no way to change them, until the answer comes', async () => {
    const backend = fakeBackend(stored([{ id: 'name' }, { id: 'count', hidden: true }]));
    const store = createColumnLayoutStore({
      backend,
      lifecycle: { onHide: () => () => undefined },
      report: vi.fn(),
    });
    store.activate();
    render(
      <ListPage definition={definition} source={source()} columnLayout={{ store, scope: SCOPE }} />,
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FIRST_READ_MS);
    });
    expect(lastTable().layout).toBeUndefined();
    expect(lastTable().onLayoutChange).toBeUndefined();
    expect(headers()).toEqual(['Name', 'State', 'Count', 'Note']);
    act(() => {
      backend.answer();
    });
    expect(lastTable().layout).toEqual({ order: ['name', 'count'], hidden: ['count'] });
    expect(lastTable().onLayoutChange).toBeTypeOf('function');
    expect(headers()).toEqual(['Name', 'State', 'Note']);
  });

  it('keeps no choices for a page that has no owner to keep them: the table is given neither, and no seat for a Columns command is drawn', () => {
    render(<ListPage definition={definition} source={source()} />);
    expect(lastTable().layout).toBeUndefined();
    expect(lastTable().onLayoutChange).toBeUndefined();
    expect(slots()).toHaveLength(0);
    expect(headers()).toEqual(['Name', 'State', 'Count', 'Note']);
  });
});

describe('ListPage: sizing a column moves no column', () => {
  const handle = (column: string) =>
    screen.getByRole('button', { name: `Resize ${column} column` });
  const press = (column: string, init: KeyboardEventInit = {}) => {
    fireEvent.keyDown(handle(column), { key: 'ArrowRight', ...init });
  };

  it('keeps the declared order, in what the owner holds and in what the table draws, when two columns are sized in turn', async () => {
    const { backend, binding } = layoutOf({ version: 1, lists: {} });
    render(<ListPage definition={definition} source={source()} columnLayout={binding} />);
    expect(headers()).toEqual(['Name', 'State', 'Count', 'Note']);

    // Count first, then State, which is declared before it.
    press('Count');
    press('State', { shiftKey: true });
    expect(headers()).toEqual(['Name', 'State', 'Count', 'Note']);
    expect(lastTable().layout).toMatchObject({ order: ['name', 'state', 'count', 'note'] });

    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });
    expect(backend.swaps).toHaveLength(1);
    expect(backend.host().value).toEqual({
      version: 1,
      lists: {
        [SCOPE]: {
          columns: [
            { id: 'name' },
            // A column of words has its share of the room, and is sized from there.
            { id: 'state', width: 341 },
            { id: 'count', width: 88 },
            { id: 'note' },
          ],
        },
      },
    });
    expect(headers()).toEqual(['Name', 'State', 'Count', 'Note']);
  });

  it('keeps the order the person chose, and the columns they hid, when a column is sized', async () => {
    const { backend, binding } = layoutOf(
      stored([{ id: 'name' }, { id: 'note' }, { id: 'count', hidden: true }, { id: 'state' }]),
    );
    render(<ListPage definition={definition} source={source()} columnLayout={binding} />);
    expect(headers()).toEqual(['Name', 'Note', 'State']);

    press('State');
    press('Note');
    expect(headers()).toEqual(['Name', 'Note', 'State']);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });
    expect(backend.host().value).toEqual({
      version: 1,
      lists: {
        [SCOPE]: {
          columns: [
            { id: 'name' },
            // The columns between the first and the last have the room, and are sized from there.
            { id: 'note', width: 357 },
            { id: 'count', hidden: true },
            { id: 'state', width: 128 },
          ],
        },
        [OTHER]: { columns: [{ id: 'x' }] },
      },
    });
  });
});

describe('ListPage: the sort in force follows the columns that are drawn', () => {
  // By count, ascending: gamma (3), beta (9), alpha (10); by name, ascending: alpha, beta, gamma.
  const choice = { sort: { column: 'count', direction: 'ascending' } };

  it("falls back to the default sort while the sorted column is hidden, keeps the person's choice, and gives it back when the column is shown", () => {
    const { backend, binding } = layoutOf(
      stored([{ id: 'name' }, { id: 'state' }, { id: 'count' }, { id: 'note' }]),
    );
    const { memory, writes } = memoryOf(choice);
    render(
      <ListPage definition={definition} source={source()} memory={memory} columnLayout={binding} />,
    );
    expect(lastTable().sort).toEqual({ column: 'count', direction: 'ascending' });
    expect(rowNames()).toEqual(['gamma', 'beta', 'alpha']);

    act(() => {
      backend.remote(
        stored([{ id: 'name' }, { id: 'state' }, { id: 'count', hidden: true }, { id: 'note' }]),
      );
    });
    expect(headers()).toEqual(['Name', 'State', 'Note']);
    expect(lastTable().sort).toEqual({ column: 'name', direction: 'ascending' });
    expect(screen.getByRole('columnheader', { name: 'Name' })).toHaveAttribute(
      'aria-sort',
      'ascending',
    );
    expect(rowNames()).toEqual(['alpha', 'beta', 'gamma']);

    act(() => {
      backend.remote(stored([{ id: 'name' }, { id: 'state' }, { id: 'count' }, { id: 'note' }]));
    });
    expect(lastTable().sort).toEqual({ column: 'count', direction: 'ascending' });
    expect(screen.getByRole('columnheader', { name: 'Count' })).toHaveAttribute(
      'aria-sort',
      'ascending',
    );
    expect(rowNames()).toEqual(['gamma', 'beta', 'alpha']);
    expect(writes).toEqual([]);
  });

  it('keeps a sort that names a column the layout hides from the first frame, and falls back to none when the default is hidden too', () => {
    const { backend, binding } = layoutOf(
      stored([{ id: 'name' }, { id: 'state' }, { id: 'count', hidden: true }, { id: 'note' }]),
    );
    const { memory } = memoryOf(choice);
    render(
      <ListPage
        definition={{ ...definition, defaultSort: { column: 'count', direction: 'descending' } }}
        source={source()}
        memory={memory}
        columnLayout={binding}
      />,
    );
    expect(lastTable().sort).toBeUndefined();
    expect(rowNames()).toEqual(['gamma', 'alpha', 'beta']);
    act(() => {
      backend.remote(stored([{ id: 'name' }, { id: 'state' }, { id: 'count' }, { id: 'note' }]));
    });
    expect(lastTable().sort).toEqual({ column: 'count', direction: 'ascending' });
  });

  it('takes a column that is hidden by default for hidden: its sort waits until the person shows it', () => {
    const { backend, binding } = layoutOf({ version: 1, lists: {} });
    const { memory } = memoryOf(choice);
    const columns = COLUMNS.map((column) =>
      column.id === 'count' ? { ...column, defaultHidden: true as const } : column,
    );
    render(
      <ListPage
        definition={{ ...definition, columns }}
        source={source()}
        memory={memory}
        columnLayout={binding}
      />,
    );
    expect(headers()).toEqual(['Name', 'State', 'Note']);
    expect(lastTable().sort).toEqual({ column: 'name', direction: 'ascending' });
    expect(rowNames()).toEqual(['alpha', 'beta', 'gamma']);
    act(() => {
      backend.remote(stored([{ id: 'name' }, { id: 'state' }, { id: 'count' }, { id: 'note' }]));
    });
    expect(headers()).toEqual(['Name', 'State', 'Count', 'Note']);
    expect(lastTable().sort).toEqual({ column: 'count', direction: 'ascending' });
    expect(rowNames()).toEqual(['gamma', 'beta', 'alpha']);
  });

  it('remembers a sort the person chooses while another column is hidden, as it does with no layout', () => {
    const { binding } = layoutOf(
      stored([{ id: 'name' }, { id: 'state' }, { id: 'count', hidden: true }, { id: 'note' }]),
    );
    const { memory, writes } = memoryOf();
    render(
      <ListPage definition={definition} source={source()} memory={memory} columnLayout={binding} />,
    );
    fireEvent.click(
      within(screen.getByRole('columnheader', { name: 'State' })).getByRole('button', {
        name: 'State',
      }),
    );
    expect(lastTable().sort).toEqual({ column: 'state', direction: 'ascending' });
    expect(writes).toEqual([{ sort: { column: 'state', direction: 'ascending' } }]);
  });
});

describe("ListPage: another list's choices draw nothing of this one", () => {
  it('draws no row, and not even the page again, for a change to another scope, or a write of the same content; one change to its own scope draws the page once', () => {
    const { backend, binding } = layoutOf(
      stored([{ id: 'name' }, { id: 'state' }, { id: 'count' }, { id: 'note' }]),
    );
    const commits: string[] = [];
    render(
      <Profiler id="list" onRender={(_id, phase) => commits.push(phase)}>
        <ListPage definition={definition} source={source()} columnLayout={binding} />
      </Profiler>,
    );
    expect(cell).toHaveBeenCalled();
    cell.mockClear();
    commits.length = 0;
    const mounted = tables().length;

    act(() => {
      backend.remote(
        stored(
          [{ id: 'name' }, { id: 'state' }, { id: 'count' }, { id: 'note' }],
          [{ id: 'y' }, { id: 'x' }],
        ),
      );
    });
    expect(cell).not.toHaveBeenCalled();
    expect(tables()).toHaveLength(mounted);
    expect(commits).toEqual([]);

    act(() => {
      backend.remote(
        stored(
          [{ id: 'name' }, { id: 'state' }, { id: 'count' }, { id: 'note' }],
          [{ id: 'y' }, { id: 'x' }],
        ),
      );
    });
    expect(cell).not.toHaveBeenCalled();
    expect(tables()).toHaveLength(mounted);
    expect(commits).toEqual([]);

    act(() => {
      backend.remote(
        stored(
          [{ id: 'name' }, { id: 'state' }, { id: 'count', width: 150 }, { id: 'note' }],
          [{ id: 'y' }, { id: 'x' }],
        ),
      );
    });
    expect(commits).toEqual(['update']);
    expect(tables()).toHaveLength(mounted + 1);
    expect(lastTable().layout).toEqual({
      order: ['name', 'state', 'count', 'note'],
      widths: { count: 150 },
    });
  });
});

describe('ListPage: the seat of the Columns command is drawn in every state', () => {
  const states: ReadonlyArray<readonly [string, Partial<ListSource<Item>>]> = [
    ['ready', {}],
    ['loading', { state: { kind: 'loading' }, rows: [], complete: false }],
    [
      'a failure with no rows',
      { state: { kind: 'failed', message: 'Down' }, rows: [], complete: false },
    ],
    ['no rows', { rows: [], complete: true }],
  ];

  it.each(states)('at the end of the toolbar lane of a list, %s', (_name, over) => {
    const { binding } = layoutOf(stored([{ id: 'name' }]));
    render(<ListPage definition={definition} source={source(over)} columnLayout={binding} />);
    expect(slots()).toHaveLength(1);
    const lane = screen.getByRole('group', { name: 'Search and filter Items' });
    expect(slots(lane)).toHaveLength(1);
    expect(slots(lane)[0]?.closest('[data-ov-end]')?.parentElement).toBe(lane);
  });

  const filterStates: ReadonlyArray<readonly [string, ListFilterSource<Item>]> = [
    ['ready', filterSource()],
    [
      'loading, before it has a scope',
      filterSource({ received: 'none', enumeration: 'unknown', contextKey: 'pending' }),
    ],
    ['denied, where it has no filter bar', filterSource({ access: 'denied' })],
    ['unavailable', filterSource({ access: 'unavailable', received: 'none' })],
  ];

  it.each(filterStates)('in the toolbar lane of a filter list, %s', (_name, filtering) => {
    const { binding } = layoutOf(stored([{ id: 'name' }]));
    const { container } = render(
      <ListPage
        kind="filter-list"
        definition={filterDefinition}
        source={filtering}
        columnLayout={binding}
      />,
    );
    expect(slots()).toHaveLength(1);
    expect(slots(container.querySelector('[data-ov-block="toolbar"]')!)).toHaveLength(1);
  });

  it('draws the seat inside the filter bar, at its end, where the bar is drawn', () => {
    const { binding } = layoutOf(stored([{ id: 'name' }]));
    render(
      <ListPage
        kind="filter-list"
        definition={filterDefinition}
        source={filterSource()}
        columnLayout={binding}
      />,
    );
    const bar = screen.getByRole('group', { name: 'Search and filter Items' });
    expect(slots(bar)).toHaveLength(1);
    expect(slots(bar)[0]?.closest('[data-ov-end]')?.parentElement).toBe(bar);
  });
});
