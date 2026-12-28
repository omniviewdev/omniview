// The columns a list's keyed fields offer, as the page draws them: a column the person saved is on the screen from the first frame and was built from its id (no key was
// listed to find it), a row patch lists nothing and renders the one row, the table is handed the same columns while the choice is the same, and what a field column sorts
// by is a sort like any other. The page is plugin-agnostic, so the tests are too: invented items with invented tags.
import type * as Kit from '@omniviewdev/kit';
import type { DataTableColumn, DataTableSort } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import type {
  ListFilterDefinition,
  ListFilterField,
  ListFilterSource,
  ListPageDefinition,
  ListSource,
} from '@omniviewdev/runtime/ui/pages/v1';
import { createColumnLayoutStore, type ColumnLayoutBinding } from './columnLayout';
import { fakeBackend } from './columnLayout/testing';
import { ListPage } from './ListPage';
import type { PageMemory } from './memory';

// What the table is handed, as the page hands it, and the kit's own table drawing it: DataView is the kit's, wrapped to say what it was given.
type Table = {
  readonly columns?: ReadonlyArray<DataTableColumn<Item>>;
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
const lastColumns = () => tables().at(-1)?.columns;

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
HTMLCanvasElement.prototype.getContext = () => null;

type Item = {
  readonly key: string;
  readonly name: string;
  readonly tags: Readonly<Record<string, string>> | null;
  readonly notes: Readonly<Record<string, string>> | null;
};

// By name: alpha, beta, gamma. By the team tag as text: blue (beta), green (gamma), red (alpha), so that a sort by it is not the order of the names.
const alpha: Item = {
  key: 'a',
  name: 'alpha',
  tags: { team: 'red', app: 'web' },
  notes: { owner: 'me' },
};
const beta: Item = { key: 'b', name: 'beta', tags: { team: 'blue' }, notes: {} };
const gamma: Item = {
  key: 'c',
  name: 'gamma',
  tags: { team: 'green', app: 'db', secret: 'x' },
  notes: null,
};
const ITEMS: readonly Item[] = [gamma, alpha, beta];

function* namesOf(map: Readonly<Record<string, string>>): Iterable<string> {
  for (const key in map) {
    if (Object.hasOwn(map, key)) {
      yield key;
    }
  }
}

type KeyedField = Extract<ListFilterField<Item>, { readonly kind: 'keyed' }>;
/** A keyed field whose readers are spies. */
type SpiedField = KeyedField & { readonly keys: Mock; readonly read: Mock };
function tagField(): SpiedField {
  const field: KeyedField = {
    id: 'tags',
    label: 'Tags',
    kind: 'keyed',
    keys: vi.fn((row: Item) =>
      row.tags === null ? null : { names: namesOf(row.tags), complete: true },
    ),
    read: vi.fn((row: Item, key: string) =>
      row.tags === null ? null : Object.hasOwn(row.tags, key) ? row.tags[key] : undefined,
    ),
    keyMode: (key: string) => (key === 'secret' ? 'hidden' : 'values'),
  };
  return field as SpiedField;
}

const noteField: ListFilterField<Item> = {
  id: 'notes',
  label: 'Notes',
  kind: 'keyed',
  keys: (row) => (row.notes === null ? null : { names: namesOf(row.notes), complete: true }),
  read: (row, key) =>
    row.notes === null ? null : Object.hasOwn(row.notes, key) ? row.notes[key] : undefined,
  keyMode: () => 'presence',
};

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
  { id: 'state', header: 'State', fit: 'fixed', width: 100, cell: () => 'on', sortKey: () => 'on' },
  {
    id: 'actions',
    header: 'Actions',
    hideHeader: true,
    fit: 'fixed',
    width: 40,
    cell: () => 'open',
  },
];

const definitionBase = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  columns: COLUMNS,
  lines: 1,
  getRowKey: (row: Item) => row.key,
  searchText: (row: Item) => row.name,
  defaultSort: { column: 'name', direction: 'ascending' },
} as const;

const legacyDefinition: ListPageDefinition<Item> = definitionBase;
let tags: SpiedField;
let filterDefinition: ListFilterDefinition<Item>;

const source = (rows: readonly Item[] = ITEMS): ListSource<Item> => ({
  state: { kind: 'ready' },
  rows,
  complete: true,
  refreshing: false,
  refresh: async () => undefined,
});
const filterSource = (rows: readonly Item[] = ITEMS): ListFilterSource<Item> => ({
  ...source(rows),
  filtering: {
    contextKey: 'items/east',
    access: 'readable',
    received: 'snapshot',
    enumeration: 'exhausted',
  },
});

const SCOPE = 'type:acme/res:/items';
const stored = (columns: unknown) => ({ version: 1, lists: { [SCOPE]: { columns } } });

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
  return { backend, binding };
}

const page = (
  binding: ColumnLayoutBinding | undefined,
  rows: readonly Item[] = ITEMS,
  memory?: PageMemory,
) => (
  <ListPage
    kind="filter-list"
    definition={filterDefinition}
    source={filterSource(rows)}
    memory={memory}
    ownerKey="owner/items"
    columnLayout={binding}
  />
);

const headers = () => screen.getAllByRole('columnheader').map((header) => header.textContent);
const bodyRows = () => within(screen.getByRole('table')).getAllByRole('row').slice(1);
const rowNames = () => bodyRows().map((row) => within(row).getAllByRole('cell')[0]?.textContent);
const cellsOf = (row: HTMLElement) => within(row).getAllByRole('cell');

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
  tags = tagField();
  filterDefinition = { ...definitionBase, filters: { fields: [tags, noteField] } };
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const SAVED = [{ id: 'name' }, { id: 'state' }, { id: 'tags:team' }, { id: 'notes:owner' }];

describe('ListPage: the field columns the person saved', () => {
  it('are on the screen from the first frame, built from their ids: the commands column stays last, and no key was listed to find them', () => {
    const { binding } = layoutOf(stored(SAVED));
    render(page(binding));
    expect(headers()).toEqual(['Name', 'State', 'team', 'owner', 'Actions']);
    // By name: alpha, beta, gamma.
    expect(rowNames()).toEqual(['alpha', 'beta', 'gamma']);
    const [alphaRow, betaRow, gammaRow] = bodyRows();
    expect(cellsOf(alphaRow).map((entry) => entry.textContent)).toEqual([
      'alpha',
      'on',
      'red',
      '\u2713',
      'open',
    ]);
    expect(within(cellsOf(betaRow)[3]).getByRole('img', { name: 'No value' })).toBeDefined();
    expect(within(cellsOf(gammaRow)[3]).getByRole('img', { name: /^Not available/ })).toBeDefined();
    expect(tags.keys).not.toHaveBeenCalled();
  });

  it('are not on the screen of a page that keeps no choices, whatever its fields offer: it draws the columns it declares', () => {
    render(page(undefined));
    expect(headers()).toEqual(['Name', 'State', 'Actions']);
    expect(lastColumns()).toBe(COLUMNS);
  });

  it('and a list with no keyed field draws the columns it declares, as the same array', () => {
    const { binding } = layoutOf(stored(SAVED));
    render(<ListPage definition={legacyDefinition} source={source()} columnLayout={binding} />);
    expect(headers()).toEqual(['Name', 'State', 'Actions']);
    expect(lastColumns()).toBe(COLUMNS);
  });

  it('are not drawn for a key the owner hides, and the layout that names one is not an error', () => {
    const { binding } = layoutOf(stored([...SAVED, { id: 'tags:secret' }, { id: 'gone:key' }]));
    render(page(binding));
    expect(headers()).toEqual(['Name', 'State', 'team', 'owner', 'Actions']);
    expect(lastColumns()?.map((column) => column.id)).toEqual([
      'name',
      'state',
      'tags:team',
      'notes:owner',
      'actions',
    ]);
  });

  it('are hidden when the person hid them, and the table keeps them in its columns so that the chooser can show them again', () => {
    const { binding } = layoutOf(
      stored([{ id: 'name' }, { id: 'state' }, { id: 'tags:team', hidden: true }]),
    );
    render(page(binding));
    expect(headers()).toEqual(['Name', 'State', 'Actions']);
    expect(lastColumns()?.map((column) => column.id)).toContain('tags:team');
    // A hidden column is not drawn and so not read: its cells are never made.
    expect(tags.read).not.toHaveBeenCalled();
  });
});

describe('ListPage: a change of the rows with field columns on the screen', () => {
  it('lists no key and makes no column: the table is handed the columns it had, and the one row that changed is the one row drawn and read', () => {
    const { binding } = layoutOf(stored(SAVED));
    const { rerender } = render(page(binding));
    const columns = lastColumns();
    cell.mockClear();
    tags.keys.mockClear();
    tags.read.mockClear();
    const patched: Item = { ...beta, tags: { team: 'cyan' } };
    rerender(page(binding, [gamma, alpha, patched]));
    expect(lastColumns()).toBe(columns);
    expect(tags.keys).not.toHaveBeenCalled();
    expect(cell.mock.calls.map(([row]) => row)).toEqual([patched]);
    expect(tags.read.mock.calls.map(([row]) => row)).toEqual([patched]);
    expect(cellsOf(bodyRows()[1])[2].textContent).toBe('cyan');
  });

  it('is the same for a change of every row that leaves the same columns: no key is listed and the table has the same columns', () => {
    const { binding } = layoutOf(stored(SAVED));
    const { rerender } = render(page(binding));
    const columns = lastColumns();
    tags.keys.mockClear();
    rerender(
      page(
        binding,
        ITEMS.map((row) => ({ ...row })),
      ),
    );
    expect(lastColumns()).toBe(columns);
    expect(tags.keys).not.toHaveBeenCalled();
  });

  it('is the same for a change of the layout that is a width: the same columns, and no row drawn', () => {
    const { binding, backend } = layoutOf(stored(SAVED));
    render(page(binding));
    const columns = lastColumns();
    cell.mockClear();
    tags.read.mockClear();
    act(() => {
      backend.remote(
        stored([
          { id: 'name' },
          { id: 'state' },
          { id: 'tags:team', width: 180 },
          { id: 'notes:owner' },
        ]),
      );
    });
    expect(lastColumns()).toBe(columns);
    expect(cell).not.toHaveBeenCalled();
    expect(tags.read).not.toHaveBeenCalled();
  });

  it('draws the rows in view once each, in one commit, when the person adds a field column: the list is derived in the render and not after it', () => {
    const { binding, backend } = layoutOf(stored(SAVED));
    const commits: string[] = [];
    render(
      <Profiler id="list" onRender={(_id, phase) => commits.push(phase)}>
        {page(binding)}
      </Profiler>,
    );
    cell.mockClear();
    commits.length = 0;
    act(() => {
      backend.remote(stored([...SAVED, { id: 'tags:app' }]));
    });
    expect(commits).toEqual(['update']);
    expect(cell).toHaveBeenCalledTimes(ITEMS.length);
    expect(headers()).toEqual(['Name', 'State', 'team', 'owner', 'app', 'Actions']);
  });

  it('is a new choice of columns when the layout names another field column: the list changes once, and the columns that stayed are the objects they were', () => {
    const { binding, backend } = layoutOf(stored(SAVED));
    render(page(binding));
    const before = lastColumns();
    act(() => {
      backend.remote(stored([...SAVED, { id: 'tags:app' }]));
    });
    const after = lastColumns();
    expect(after).not.toBe(before);
    expect(after?.map((column) => column.id)).toEqual([
      'name',
      'state',
      'tags:team',
      'notes:owner',
      'tags:app',
      'actions',
    ]);
    expect(after?.[2]).toBe(before?.[2]);
    expect(headers()).toEqual(['Name', 'State', 'team', 'owner', 'app', 'Actions']);
    expect(tags.keys).not.toHaveBeenCalled();
  });
});

describe('ListPage: the sort by a field column', () => {
  const press = (name: string) => {
    fireEvent.click(
      within(screen.getByRole('columnheader', { name })).getByRole('button', { name }),
    );
  };

  it('is a sort like any other: pressing the header sorts the rows by what the field reads, and the page remembers the choice', () => {
    const { binding } = layoutOf(stored(SAVED));
    const { memory, writes } = memoryOf();
    render(page(binding, ITEMS, memory));
    press('team');
    // blue (beta), green (gamma), red (alpha).
    expect(rowNames()).toEqual(['beta', 'gamma', 'alpha']);
    expect(writes).toEqual([{ sort: { column: 'tags:team', direction: 'ascending' } }]);
    press('team');
    expect(rowNames()).toEqual(['alpha', 'gamma', 'beta']);
  });

  it("is kept from the person's last visit when the layout names its column, and is in force from the first frame", () => {
    const { binding } = layoutOf(stored(SAVED));
    const { memory } = memoryOf({ sort: { column: 'tags:team', direction: 'ascending' } });
    render(page(binding, ITEMS, memory));
    expect(tables().at(-1)?.sort).toEqual({ column: 'tags:team', direction: 'ascending' });
    expect(rowNames()).toEqual(['beta', 'gamma', 'alpha']);
  });

  it('waits while its column is hidden and is in force again when the column is shown: the sort the person chose stays', () => {
    const { binding, backend } = layoutOf(stored(SAVED));
    const { memory } = memoryOf({ sort: { column: 'tags:team', direction: 'ascending' } });
    render(page(binding, ITEMS, memory));
    act(() => {
      backend.remote(stored([{ id: 'name' }, { id: 'state' }, { id: 'tags:team', hidden: true }]));
    });
    expect(tables().at(-1)?.sort).toEqual({ column: 'name', direction: 'ascending' });
    expect(rowNames()).toEqual(['alpha', 'beta', 'gamma']);
    act(() => {
      backend.remote(stored(SAVED));
    });
    expect(tables().at(-1)?.sort).toEqual({ column: 'tags:team', direction: 'ascending' });
    expect(rowNames()).toEqual(['beta', 'gamma', 'alpha']);
  });

  it('is not in force when the layout does not name the column: the default sort holds', () => {
    const { binding } = layoutOf(stored([{ id: 'name' }, { id: 'state' }]));
    const { memory } = memoryOf({ sort: { column: 'tags:team', direction: 'ascending' } });
    render(page(binding, ITEMS, memory));
    expect(tables().at(-1)?.sort).toEqual({ column: 'name', direction: 'ascending' });
  });
});
