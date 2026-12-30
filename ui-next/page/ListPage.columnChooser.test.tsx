// The Columns command in the seat at the end of the toolbar lane: where it is drawn, what it offers (the page's columns, and the keys the rows hold, filed under their field), what choosing one costs the table, and what it
// does while the person's choices cannot be kept. The page is plugin-agnostic, so the tests are too: invented items with invented tags.
import type * as Kit from '@omniviewdev/kit';
import type { DataTableColumn } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler } from 'react';
import {
  afterAll,
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  vi,
  type Mock,
} from 'vitest';
import type {
  ListFilterDefinition,
  ListFilterField,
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
import type { LinkedColumns } from './linkedColumns';
import { ListPage } from './ListPage';

// The kit's own table drawing the page's columns: DataView is the kit's, wrapped to count what the table was handed.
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
  readonly tags: Readonly<Record<string, string>>;
  readonly notes: Readonly<Record<string, string>>;
};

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
  notes: {},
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
type SpiedField = KeyedField & { readonly keys: Mock; readonly read: Mock };
function keyed(
  id: string,
  label: string,
  pick: (row: Item) => Readonly<Record<string, string>>,
  keyMode: KeyedField['keyMode'],
): SpiedField {
  const field: KeyedField = {
    id,
    label,
    kind: 'keyed',
    keys: vi.fn((row: Item) => ({ names: namesOf(pick(row)), complete: true })),
    read: vi.fn((row: Item, key: string) =>
      Object.hasOwn(pick(row), key) ? pick(row)[key] : undefined,
    ),
    keyMode,
  };
  return field as SpiedField;
}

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
let notes: SpiedField;
let filterDefinition: ListFilterDefinition<Item>;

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
const stored = (columns: unknown) => ({ version: 1, lists: { [SCOPE]: { columns } } });
const SAVED = [{ id: 'name' }, { id: 'state' }];

function backendOf(document: unknown) {
  const backend = fakeBackend(document);
  const store = createColumnLayoutStore({
    backend,
    lifecycle: { onHide: () => () => undefined },
    report: vi.fn(),
  });
  store.activate();
  const binding: ColumnLayoutBinding = { store, scope: SCOPE };
  return { backend, binding };
}

/** A store the host has answered. */
function layoutOf(document: unknown = stored(SAVED)) {
  const made = backendOf(document);
  made.backend.answer();
  return made;
}

const page = (binding: ColumnLayoutBinding | undefined) => (
  <ListPage
    kind="filter-list"
    definition={filterDefinition}
    source={filterSource()}
    ownerKey="owner/items"
    columnLayout={binding}
  />
);

const trigger = () => screen.getByRole('button', { name: 'Columns' });
const dialog = () => screen.getByRole('dialog', { name: 'Columns' });
const box = (name: string) => within(dialog()).getByRole<HTMLInputElement>('checkbox', { name });
const open = () => {
  fireEvent.click(trigger());
};

const headers = () => screen.getAllByRole('columnheader').map((header) => header.textContent);
const seats = (root: ParentNode = document) =>
  root.querySelectorAll('[data-ov-part="columns-slot"]');

// jsdom hides a `[popover]` that no rule shows (the setup's Popover API only marks the element), and a hidden element is inaccessible to the queries: this is the rule that shows the chooser's panel.
const shown = document.createElement('style');
shown.textContent = '[popover] { display: block !important; }';
beforeAll(() => {
  document.head.append(shown);
});

afterAll(() => {
  shown.remove();
});

beforeEach(() => {
  probe.tables.length = 0;
  cell.mockClear();
  tags = keyed(
    'tags',
    'Tags',
    (row) => row.tags,
    (key) => (key === 'secret' ? 'hidden' : 'values'),
  );
  notes = keyed(
    'notes',
    'Notes',
    (row) => row.notes,
    () => 'presence',
  );
  filterDefinition = { ...definitionBase, filters: { fields: [tags, notes] } };
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('ListPage: the Columns command is in its seat in every state that draws the seat', () => {
  const legacyStates: ReadonlyArray<readonly [string, Partial<ListSource<Item>>]> = [
    ['ready', {}],
    ['loading', { state: { kind: 'loading' }, rows: [], complete: false }],
    [
      'a failure with no rows',
      { state: { kind: 'failed', message: 'Down' }, rows: [], complete: false },
    ],
    ['no rows', { rows: [], complete: true }],
  ];

  it.each(legacyStates)(
    'in the lane of a list, %s: one button named Columns, a Tab stop, closed',
    (_name, over) => {
      const { binding } = layoutOf();
      render(
        <ListPage definition={legacyDefinition} source={source(over)} columnLayout={binding} />,
      );
      expect(seats()).toHaveLength(1);
      expect(within(seats()[0] as HTMLElement).getByRole('button', { name: 'Columns' })).toBe(
        trigger(),
      );
      expect(trigger().tabIndex).toBe(0);
      expect(trigger().getAttribute('aria-expanded')).toBe('false');
    },
  );

  const filterStates: ReadonlyArray<readonly [string, ListFilterSource<Item>]> = [
    ['ready', filterSource()],
    [
      'loading, before it has a scope',
      filterSource({ received: 'none', enumeration: 'unknown', contextKey: 'pending' }),
    ],
    ['denied, where it has no filter bar', filterSource({ access: 'denied' })],
    ['unavailable', filterSource({ access: 'unavailable', received: 'none' })],
  ];

  it.each(filterStates)('in the lane of a filter list, %s', (_name, filtering) => {
    const { binding } = layoutOf();
    render(
      <ListPage
        kind="filter-list"
        definition={filterDefinition}
        source={filtering}
        columnLayout={binding}
      />,
    );
    expect(seats()).toHaveLength(1);
    expect(within(seats()[0] as HTMLElement).getByRole('button', { name: 'Columns' })).toBe(
      trigger(),
    );
  });

  it('is not drawn for a list that keeps no choices: it has no seat', () => {
    render(page(undefined));
    expect(seats()).toHaveLength(0);
    expect(screen.queryByRole('button', { name: 'Columns' })).toBeNull();
  });

  it('is the same button where the list is not writable yet: Tab stop, opens, and the boxes are unavailable', () => {
    const { binding } = backendOf(stored(SAVED));
    render(
      <ListPage
        definition={legacyDefinition}
        source={source({ state: { kind: 'loading' }, rows: [], complete: false })}
        columnLayout={binding}
      />,
    );
    expect(trigger().getAttribute('aria-disabled')).toBeNull();
    open();
    expect(box('State').getAttribute('aria-disabled')).toBe('true');
  });
});

describe('ListPage: what the Columns command offers', () => {
  it("lists the page's columns with no heading, and the keys the rows hold under the label of their field, minus the keys the owner hides, and no row is read for a value", () => {
    const { binding } = layoutOf();
    render(page(binding));
    open();

    const groups = within(dialog())
      .getAllByRole('group')
      .filter((one) => one.tagName === 'FIELDSET');
    expect(groups.map((one) => one.querySelector('legend')?.textContent)).toEqual([
      'Tags',
      'Notes',
    ]);
    expect(
      within(groups[0])
        .getAllByRole('checkbox')
        .map((one) => one.getAttribute('aria-label') ?? one.closest('label')?.textContent),
    ).toEqual(['app', 'team']);
    expect(
      within(groups[1])
        .getAllByRole('checkbox')
        .map((one) => one.closest('label')?.textContent),
    ).toEqual(['owner']);
    expect(within(dialog()).queryByRole('checkbox', { name: 'secret' })).toBeNull();
    expect(box('State').checked).toBe(true);
    expect(box('team').checked).toBe(false);
    expect(tags.read).not.toHaveBeenCalled();
  });

  it('lists a field column the person chose once, under its field, drawn', () => {
    const { binding } = layoutOf(stored([...SAVED, { id: 'tags:team' }]));
    render(page(binding));
    expect(headers()).toEqual(['Name', 'State', 'team', 'Actions']);
    open();

    const group = within(dialog()).getByRole('group', { name: 'Tags' });
    expect(
      within(group)
        .getAllByRole('checkbox')
        .map((one) => one.closest('label')?.textContent),
    ).toEqual(['team', 'app']);
    expect(box('team').checked).toBe(true);
    expect(within(dialog()).getAllByRole('checkbox', { name: 'team' })).toHaveLength(1);
  });

  it('asks the rows which keys they hold once each time it opens, and never for a render', () => {
    const { binding } = layoutOf();
    const { rerender } = render(page(binding));
    expect(tags.keys).not.toHaveBeenCalled();
    open();
    expect(tags.keys).toHaveBeenCalledTimes(ITEMS.length);
    fireEvent.click(box('State'));
    rerender(page(binding));
    expect(tags.keys).toHaveBeenCalledTimes(ITEMS.length);
  });
});

describe('ListPage: choosing a field column', () => {
  it('opens with no row of the table drawn or read, and the table is not handed anything', () => {
    const { binding } = layoutOf();
    render(page(binding));
    cell.mockClear();
    const handed = probe.tables.length;

    open();

    expect(dialog()).toBeTruthy();
    expect(cell).not.toHaveBeenCalled();
    expect(tags.read).not.toHaveBeenCalled();
    expect(probe.tables).toHaveLength(handed);
  });

  it('adds the column to the table in one commit, with each row in view drawn once, and the chooser shows it drawn', () => {
    const { binding, backend } = layoutOf();
    const commits: string[] = [];
    render(
      <Profiler id="list" onRender={(_id, phase) => commits.push(phase)}>
        {page(binding)}
      </Profiler>,
    );
    open();
    cell.mockClear();
    commits.length = 0;

    fireEvent.click(box('team'));

    expect(commits).toEqual(['update']);
    expect(cell).toHaveBeenCalledTimes(ITEMS.length);
    expect(headers()).toEqual(['Name', 'State', 'team', 'Actions']);
    expect(box('team').checked).toBe(true);
    expect(backend.swaps).toHaveLength(0);
  });

  it('keeps the choice: it is written once for the scope of the list, with the column named by its id', async () => {
    const { binding, backend } = layoutOf();
    render(page(binding));
    open();
    fireEvent.click(box('team'));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });
    expect(backend.swaps).toHaveLength(1);
    expect(backend.host().value).toEqual({
      version: 1,
      lists: { [SCOPE]: { columns: [{ id: 'name' }, { id: 'state' }, { id: 'tags:team' }] } },
    });
  });

  it('hides it again, and the table draws the columns it had', () => {
    const { binding } = layoutOf(stored([...SAVED, { id: 'tags:team' }]));
    render(page(binding));
    open();
    fireEvent.click(box('team'));
    expect(headers()).toEqual(['Name', 'State', 'Actions']);
  });
});

describe('ListPage: resetting the columns', () => {
  it('draws the declared columns and keeps the widths: what is stored names the declared order and hides what is hidden by default, so that no width brings a column back or moves one', async () => {
    // A width stays with a field column the person has shown; once it is hidden by the reset, the width alone must not show it again.
    const { binding, backend } = layoutOf(
      stored([{ id: 'name' }, { id: 'state', width: 130 }, { id: 'tags:team', width: 90 }]),
    );
    render(page(binding));
    expect(headers()).toEqual(['Name', 'State', 'team', 'Actions']);

    open();
    fireEvent.click(within(dialog()).getByRole('button', { name: 'Reset columns' }));
    expect(headers()).toEqual(['Name', 'State', 'Actions']);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });
    expect(backend.host().value).toEqual({
      version: 1,
      lists: {
        [SCOPE]: {
          columns: [
            { id: 'name' },
            { id: 'state', width: 130 },
            { id: 'tags:team', hidden: true, width: 90 },
          ],
        },
      },
    });
    expect(headers()).toEqual(['Name', 'State', 'Actions']);
  });
});

describe('ListPage: while the choices cannot be kept', () => {
  it('is a Tab stop that opens and says the choices are loading, while the host has not answered: nothing is written, and the answer unlocks it', async () => {
    const { binding, backend } = backendOf(stored(SAVED));
    render(page(binding));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FIRST_READ_MS);
    });

    expect(trigger().tabIndex).toBe(0);
    open();
    const checkbox = box('State');
    expect(checkbox.getAttribute('aria-disabled')).toBe('true');
    expect(
      document.getElementById(checkbox.getAttribute('aria-describedby') ?? '')?.textContent,
    ).toBe('Column choices are loading');
    expect(
      within(dialog()).getByRole('button', { name: 'Reset columns' }).getAttribute('aria-disabled'),
    ).toBe('true');

    fireEvent.click(checkbox);
    expect(headers()).toEqual(['Name', 'State', 'Actions']);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS * 2);
    });
    expect(backend.swaps).toHaveLength(0);

    act(() => {
      backend.answer();
    });
    expect(box('State').getAttribute('aria-disabled')).toBeNull();
  });

  it('says the choices could not be read when the first read failed, and writes nothing', async () => {
    const { binding, backend } = backendOf(stored(SAVED));
    render(page(binding));
    act(() => {
      backend.fail();
    });

    open();
    const checkbox = box('State');
    expect(checkbox.getAttribute('aria-disabled')).toBe('true');
    expect(
      document.getElementById(checkbox.getAttribute('aria-describedby') ?? '')?.textContent,
    ).toBe('Column choices could not be read');
    fireEvent.click(checkbox);
    fireEvent.click(box('team'));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS * 2);
    });
    expect(headers()).toEqual(['Name', 'State', 'Actions']);
    expect(backend.swaps).toHaveLength(0);
  });

  it('says the same when the host holds a document this build does not read', async () => {
    const { binding, backend } = layoutOf();
    render(page(binding));
    act(() => {
      backend.remote({ version: 99, lists: {} });
    });

    open();
    expect(
      document.getElementById(box('State').getAttribute('aria-describedby') ?? '')?.textContent,
    ).toBe('Column choices could not be read');
    fireEvent.click(box('team'));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS * 2);
    });
    expect(backend.swaps).toHaveLength(0);
  });
});

describe('ListPage: the linked columns a list is given', () => {
  let refreshed = 0;
  const linked: LinkedColumns<Item> = {
    columns: (layout) =>
      (layout?.order?.filter((id) => id.startsWith('linked:')) ?? []).map((id) => ({
        id,
        header: id,
        group: 'Linked',
        fit: 'fixed' as const,
        width: 100,
        cell: (row: Item) => `3 · of ${row.name}`,
      })),
    offered: () => [{ id: 'linked:gears', header: 'linked:gears', group: 'Linked' }],
    follower: <output data-testid="follower" />,
    refreshing: (rows) => async () => {
      refreshed += 1;
      await rows();
    },
  };
  const linkedPage = (binding: ColumnLayoutBinding) => (
    <ListPage
      definition={legacyDefinition}
      source={source()}
      columnLayout={binding}
      linked={linked}
    />
  );
  const choose = () => {
    open();
    const chosen = box('linked:gears');
    chosen.focus();
    act(() => {
      fireEvent.click(chosen);
    });
  };

  it('offers one in the chooser, and draws it before the commands column once it is chosen, with what keeps it current', () => {
    const { binding } = layoutOf();
    render(linkedPage(binding));
    expect(headers()).not.toContain('linked:gears');
    expect(screen.getAllByTestId('follower')).toHaveLength(1);

    choose();

    expect(headers()).toEqual(['Name', 'State', 'linked:gears', 'Actions']);
    expect(screen.getAllByText('3 · of alpha')).toHaveLength(1);
    expect(within(dialog()).getAllByRole('checkbox', { name: /linked/i })).toHaveLength(1);
  });

  it('leaves the keyboard focus on the column that was chosen', () => {
    const { binding } = layoutOf();
    render(linkedPage(binding));

    choose();

    expect(document.activeElement).toBe(box('linked:gears'));
  });

  it('reads the linked columns again when the list is refreshed', () => {
    const { binding } = layoutOf();
    render(linkedPage(binding));

    act(() => {
      fireEvent.click(screen.getByRole('button', { name: /refresh/i }));
    });

    expect(refreshed).toBe(1);
  });
});
