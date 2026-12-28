// The columns a list's keyed fields offer: one for each key a row holds, named `<field>:<key>` and drawn from the field's own reader. What these hold is that
// discovery is a pass over the rows that only the Columns chooser asks for, never a render's (a row patch must not cost one: docs/ui-next/optimisations.md T-17,
// T-32), that a column the person saved is built from its id with no pass at all, that a key the owner hides is never offered or drawn, and that a key the owner allows
// only as present is never drawn with its value. The page is plugin-agnostic, so the tests are too: invented items.
import { resolveColumns, type DataTableColumn, type DataTableLayout } from '@omniviewdev/kit';
import { render, renderHook, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi, type Mock } from 'vitest';
import type { ListFilterCatalog, ListFilterField } from '@omniviewdev/runtime/ui/pages/v1';
import { MAX_ID } from './columnLayout';
import {
  availableFieldColumns,
  fieldColumnId,
  MAX_OFFERED_KEYS,
  namedFieldColumns,
  useFieldColumns,
} from './fieldColumns';

type Item = {
  readonly key: string;
  readonly tags?: Readonly<Record<string, string>> | null;
  readonly notes?: Readonly<Record<string, string>> | null;
};
type KeyedField = Extract<ListFilterField<Item>, { readonly kind: 'keyed' }>;
/** A keyed field whose readers are spies. */
type Spied = KeyedField & { readonly keys: Mock; readonly read: Mock };

const item = (key: string, tags?: Item['tags'], notes?: Item['notes']): Item => ({
  key,
  tags,
  notes,
});

function* namesOf(map: Readonly<Record<string, string>>): Iterable<string> {
  for (const name in map) {
    if (Object.hasOwn(map, name)) {
      yield name;
    }
  }
}

/** A keyed field of the item's `tags`: values allowed, one key hidden. */
function tagField(over: Partial<KeyedField> = {}): Spied {
  const field: KeyedField = {
    id: 'tags',
    label: 'Tags',
    kind: 'keyed',
    keys: vi.fn((row: Item) =>
      row.tags == null ? null : { names: namesOf(row.tags), complete: true },
    ),
    read: vi.fn((row: Item, key: string) =>
      row.tags == null ? null : Object.hasOwn(row.tags, key) ? row.tags[key] : undefined,
    ),
    keyMode: (key: string) => (key === 'secret' ? 'hidden' : 'values'),
    ...over,
  };
  return field as Spied;
}

/** A keyed field of the item's `notes`, which the owner allows as present only: its reader still answers the text it holds, which the host must never draw. */
function noteField(): KeyedField {
  return {
    id: 'notes',
    label: 'Notes',
    kind: 'keyed',
    keys: (row) => (row.notes == null ? null : { names: namesOf(row.notes), complete: true }),
    read: (row, key) =>
      row.notes == null ? null : Object.hasOwn(row.notes, key) ? row.notes[key] : undefined,
    keyMode: () => 'presence',
  };
}

const state: ListFilterField<Item> = {
  id: 'state',
  label: 'State',
  kind: 'choice',
  options: [{ value: 'on', label: 'On' }],
  read: () => 'on',
};
const catalogOf = (...fields: ReadonlyArray<ListFilterField<Item>>): ListFilterCatalog<Item> => ({
  fields,
});

const name: DataTableColumn<Item> = {
  id: 'name',
  header: 'Name',
  fit: 'id',
  cell: (row) => row.key,
  text: (row) => row.key,
  sortKey: (row) => row.key,
};
const status: DataTableColumn<Item> = {
  id: 'status',
  header: 'Status',
  fit: 'fixed',
  width: 80,
  cell: () => 'ok',
};
const actions: DataTableColumn<Item> = {
  id: 'actions',
  header: 'Actions',
  hideHeader: true,
  fit: 'fixed',
  width: 40,
  cell: () => 'open',
};
const declared: ReadonlyArray<DataTableColumn<Item>> = [name, status, actions];

const ids = (list: ReadonlyArray<DataTableColumn<Item>>) => list.map((column) => column.id);

/** What a cell draws for a row, as the table puts it in its cell. */
function cellOf(column: DataTableColumn<Item>, row: Item): HTMLTableCellElement {
  const { container } = render(
    <table>
      <tbody>
        <tr>
          <td>{column.cell(row)}</td>
        </tr>
      </tbody>
    </table>,
  );
  const cell = container.querySelector('td');
  if (cell === null) {
    throw new Error('no cell');
  }

  return cell;
}

/** The one column a layout names, for the tests of what it draws. */
function only(catalog: ListFilterCatalog<Item>, id: string): DataTableColumn<Item> {
  const [column] = namedFieldColumns(declared, catalog, [id]);
  if (column === undefined) {
    throw new Error(`no column ${id}`);
  }

  return column;
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('the id of a field column', () => {
  it('is the field and the key, joined by a colon', () => {
    expect(fieldColumnId('tags', 'app.example/name')).toBe('tags:app.example/name');
  });
});

describe('the columns a layout names', () => {
  it('are built from their ids, in the order the layout gives, with no pass over any rows: no key is listed and no value is read', () => {
    const tags = tagField();
    const named = namedFieldColumns(declared, catalogOf(state, tags), [
      'name',
      'tags:team',
      'status',
      'tags:app',
      'actions',
    ]);
    expect(ids(named)).toEqual(['tags:team', 'tags:app']);
    expect(named.map((column) => column.header)).toEqual(['team', 'app']);
    expect(tags.keys).not.toHaveBeenCalled();
    expect(tags.read).not.toHaveBeenCalled();
  });

  it('are hidden by default: only the person shows one, a field column is never a declared column', () => {
    expect(only(catalogOf(tagField()), 'tags:app').defaultHidden).toBe(true);
  });

  it('are never made for a key the owner hides, a policy that throws, a key with no name, or a field that is not keyed', () => {
    const throwing = tagField({
      id: 'broken',
      keyMode: () => {
        throw new Error('policy');
      },
    });
    const named = namedFieldColumns(declared, catalogOf(state, tagField(), throwing), [
      'tags:secret',
      'broken:any',
      'tags:',
      'tags',
      'state:on',
      'nothing:here',
      'tags:ok',
    ]);
    expect(ids(named)).toEqual(['tags:ok']);
  });

  it('leave a declared column to the declaration: an id the page declares is not made again, and an id that names nothing is kept by the layout and ignored here', () => {
    const shadow: DataTableColumn<Item> = {
      id: 'tags:team',
      header: 'Team',
      fit: 'flex',
      cell: () => 'declared',
    };
    expect(
      ids(
        namedFieldColumns([...declared, shadow], catalogOf(tagField()), [
          'tags:team',
          'tags:app',
          'gone',
        ]),
      ),
    ).toEqual(['tags:app']);
  });

  it('are made once: the same id is the same column however the layout is spelled again, so the table is handed the same object while the choice is the same', () => {
    const catalog = catalogOf(tagField());
    const first = namedFieldColumns(declared, catalog, ['tags:app', 'tags:team']);
    const second = namedFieldColumns(declared, catalog, ['tags:team', 'tags:app', 'tags:app']);
    expect(second).toHaveLength(2);
    expect(second[0]).toBe(first[1]);
    expect(second[1]).toBe(first[0]);
  });

  it("belong to the field with the longest id that starts the column's id, so that a key may hold a colon and one field id may extend another's", () => {
    const short = tagField({ id: 'a' });
    const long = tagField({ id: 'a:b' });
    const named = namedFieldColumns(declared, catalogOf(short, long), ['a:b:c', 'a:x:y']);
    expect(named.map((column) => column.header)).toEqual(['c', 'x:y']);
    const row = item('r', { c: 'from-long', 'x:y': 'from-short' });
    expect(named.map((column) => cellOf(column, row).textContent)).toEqual([
      'from-long',
      'from-short',
    ]);
    expect(long.read).toHaveBeenCalledWith(row, 'c');
    expect(short.read).toHaveBeenCalledWith(row, 'x:y');
  });

  it('draw the value the field reads for a key the owner allows values for: the text, the dash where it is not there, and the dash named as unknown where the row was read in part', () => {
    const column = only(catalogOf(tagField()), 'tags:app');
    expect(column.cell(item('a', { app: 'web' }))).toBe('web');
    expect(column.text?.(item('a', { app: 'web' }))).toBe('web');
    expect(
      within(cellOf(column, item('b', {}))).getByRole('img', { name: 'No value' }),
    ).toBeDefined();
    expect(
      within(cellOf(column, item('c', null))).getByRole('img', { name: /^Not available/ }),
    ).toBeDefined();
  });

  it('draw a mark and no text where the owner allows presence only, whatever the field reads: the value of such a key is never on the screen, in a cell, a sort or a measure', () => {
    const column = only(catalogOf(noteField()), 'notes:owner');
    const row = item('a', null, { owner: 'a secret value' });
    expect(within(cellOf(column, row)).getByRole('img', { name: 'Present' })).toBeDefined();
    expect(column.cell(row)).not.toBe('a secret value');
    expect(column.text?.(row)).toBe('');
    expect(column.sortKey?.(row)).toBe('');
    expect(
      within(cellOf(column, item('b', null, {}))).getByRole('img', { name: 'No value' }),
    ).toBeDefined();
  });

  it('draw the dash named as unknown for a reader that throws or answers what is no value, and say so once for the field, not for each cell', () => {
    const said = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const broken = tagField({
      read: vi.fn((row: Item): string => {
        if (row.key.startsWith('throws')) {
          throw new Error('reader');
        }

        // What a plugin that does not keep the contract answers: a number is no value of a field.
        return 7 as unknown as string;
      }),
    });
    const column = only(catalogOf(broken), 'tags:app');
    for (const key of ['throws', 'number', 'throws-too']) {
      expect(
        within(cellOf(column, item(key))).getByRole('img', { name: /^Not available/ }),
      ).toBeDefined();
    }

    expect(said).toHaveBeenCalledTimes(1);
  });
});

describe('the columns the rows could offer', () => {
  const rows = [
    item('a', { team: 'x', app: 'web' }),
    item('b', { app: 'db', 'z-10': '1', 'z-2': '2' }),
    item('c', { team: 'y', secret: 'no' }),
  ];

  it("are the keys the rows hold, each once, as `<field>:<key>` in the fields' order and the keys' natural order, with the words of their field", () => {
    const offered = availableFieldColumns(
      catalogOf(state, tagField(), noteField()),
      [...rows, item('d', null, { owner: 'me', 'a-1': 'x' })],
      undefined,
    );
    expect(offered.columns.map((column) => column.id)).toEqual([
      'tags:app',
      'tags:team',
      'tags:z-2',
      'tags:z-10',
      'notes:a-1',
      'notes:owner',
    ]);
    expect(offered.columns[0]).toEqual({
      id: 'tags:app',
      field: 'tags',
      key: 'app',
      group: 'Tags',
      presence: false,
    });
    expect(offered.columns.at(-1)).toEqual({
      id: 'notes:owner',
      field: 'notes',
      key: 'owner',
      group: 'Notes',
      presence: true,
    });
  });

  it('never include a key the owner hides, or one whose policy throws', () => {
    const broken = tagField({
      id: 'broken',
      keyMode: (key: string) => {
        if (key === 'team') {
          throw new Error('policy');
        }

        return 'values';
      },
    });
    const offered = availableFieldColumns(
      catalogOf(tagField(), broken),
      rows,
      undefined,
    ).columns.map((column) => column.id);
    expect(offered).toEqual([
      'tags:app',
      'tags:team',
      'tags:z-2',
      'tags:z-10',
      'broken:app',
      'broken:secret',
      'broken:z-2',
      'broken:z-10',
    ]);
  });

  it('list the keys of each row once and read no value: it is a pass over names, one call for each row', () => {
    const tags = tagField();
    availableFieldColumns(catalogOf(tags), rows, undefined);
    expect(tags.keys).toHaveBeenCalledTimes(rows.length);
    expect(tags.read).not.toHaveBeenCalled();
  });

  it('say so when a row could not tell its keys, and still offer the keys of the rows that could', () => {
    const offered = availableFieldColumns(
      catalogOf(tagField()),
      [item('a', { app: 'web' }), item('b', null), item('c', { team: 'x' })],
      undefined,
    );
    expect(offered.columns.map((column) => column.id)).toEqual(['tags:app', 'tags:team']);
    expect(offered.partial).toBe(true);
    expect(availableFieldColumns(catalogOf(tagField()), rows, undefined).partial).toBe(false);
    const incomplete = tagField({
      keys: (row: Item) =>
        row.tags == null ? null : { names: namesOf(row.tags), complete: false },
    });
    expect(availableFieldColumns(catalogOf(incomplete), rows, undefined).partial).toBe(true);
  });

  it('count a list of keys that throws, or one whose names do, as a row that could not tell, and go on', () => {
    const failing = tagField({
      keys: (row: Item) => {
        if (row.key === 'a') {
          throw new Error('keys');
        }

        if (row.key === 'b') {
          return {
            names: (function* () {
              yield 'before';
              throw new Error('iterator');
            })(),
            complete: true,
          };
        }

        return { names: namesOf(row.tags ?? {}), complete: true };
      },
    });
    const offered = availableFieldColumns(catalogOf(failing), rows, undefined);
    expect(offered.columns.map((column) => column.id)).toEqual(['tags:before', 'tags:team']);
    expect(offered.partial).toBe(true);
  });

  it('stop at a bound for a field with more keys than a person could choose from, say so, and close the list of keys it left', () => {
    let closed = false;
    const names = {
      [Symbol.iterator]: () => {
        let index = 0;
        return {
          next: () => ({ done: false as const, value: `key-${index++}` }),
          return: () => {
            closed = true;
            return { done: true as const, value: undefined };
          },
        };
      },
    };
    const tags = tagField({ keys: vi.fn(() => ({ names, complete: true })) });
    const offered = availableFieldColumns(
      catalogOf(tags),
      [item('a'), item('b'), item('c')],
      undefined,
    );
    expect(offered.columns).toHaveLength(MAX_OFFERED_KEYS);
    expect(offered.more).toBe(true);
    expect(closed).toBe(true);
    expect(tags.keys).toHaveBeenCalledTimes(1);
  });

  it('leave out what the table has: the columns it declares and the ones the layout already names are not offered again, and do not count against the bound', () => {
    const taken = new Set(['tags:app', 'name']);
    const offered = availableFieldColumns(catalogOf(tagField()), rows, taken);
    expect(offered.columns.map((column) => column.id)).toEqual([
      'tags:team',
      'tags:z-2',
      'tags:z-10',
    ]);
  });

  it("leave out a key whose column id is longer than a layout keeps: the person's choice of it would be dropped, so offering it would be a button that does nothing", () => {
    const fits = 'k'.repeat(MAX_ID - 'tags:'.length);
    const long = item('a', { [fits]: '1', [`${fits}!`]: '2' });
    expect(
      availableFieldColumns(catalogOf(tagField()), [long], undefined).columns.map(
        (column) => column.key,
      ),
    ).toEqual([fits]);
  });

  it('offer nothing for a catalog with no keyed field, or no catalog, and read no row for it', () => {
    const scalar: ListFilterField<Item> = {
      id: 'state',
      label: 'State',
      kind: 'string',
      suggest: 'observed',
      read: vi.fn(),
    };
    expect(availableFieldColumns(catalogOf(scalar), rows, undefined)).toEqual({
      columns: [],
      partial: false,
      more: false,
    });
    expect(availableFieldColumns(undefined, rows, undefined)).toEqual({
      columns: [],
      partial: false,
      more: false,
    });
    expect(scalar.read).not.toHaveBeenCalled();
  });
});

describe('the columns of a table with field columns', () => {
  type Props = {
    readonly layout: DataTableLayout | undefined;
    readonly rows: readonly Item[];
    readonly catalog: ListFilterCatalog<Item> | undefined;
  };
  const layoutOf = (
    order: readonly string[],
    more: Partial<DataTableLayout> = {},
  ): DataTableLayout => ({ order, ...more });
  const both = catalogOf(tagField(), noteField());
  const hook = (initial: Partial<Props>, list: ReadonlyArray<DataTableColumn<Item>> = declared) =>
    renderHook(({ layout, rows, catalog }: Props) => useFieldColumns(list, catalog, layout, rows), {
      initialProps: { layout: undefined, rows: [], catalog: both, ...initial },
    });

  it('are the declared columns themselves when the page has no keyed field or the layout names no field column', () => {
    const layout = layoutOf(['name', 'status', 'actions']);
    expect(hook({ layout, catalog: undefined }).result.current.columns).toBe(declared);
    expect(hook({ layout }).result.current.columns).toBe(declared);
    expect(hook({ layout: undefined }).result.current.columns).toBe(declared);
  });

  it('put the field columns the layout names after the declared ones and ahead of the commands that end the row, so that the commands stay last in whatever order the person gave', () => {
    const layout = layoutOf(['actions', 'tags:team', 'name', 'notes:owner', 'status']);
    const { result } = hook({ layout });
    expect(ids(result.current.columns)).toEqual([
      'name',
      'status',
      'tags:team',
      'notes:owner',
      'actions',
    ]);
    expect(ids(resolveColumns(result.current.columns, layout))).toEqual([
      'name',
      'tags:team',
      'notes:owner',
      'status',
      'actions',
    ]);
  });

  it('end the list with them when the page has no commands column, and when its last column has a word to show or a key to sort by', () => {
    const layout = layoutOf(['name', 'tags:team']);
    expect(ids(hook({ layout }, [name, status]).result.current.columns)).toEqual([
      'name',
      'status',
      'tags:team',
    ]);
    const sortable: DataTableColumn<Item> = {
      id: 'sortable',
      header: 'Sortable',
      hideHeader: true,
      fit: 'fixed',
      width: 40,
      cell: () => 'x',
      sortKey: () => 1,
    };
    expect(ids(hook({ layout }, [name, sortable]).result.current.columns)).toEqual([
      'name',
      'sortable',
      'tags:team',
    ]);
    expect(
      ids(hook({ layout }, [name, { ...actions, hideHeader: undefined }]).result.current.columns),
    ).toEqual(['name', 'actions', 'tags:team']);
  });

  it('keep a column a person has hidden in the list, for the chooser to show again, and leave it undrawn', () => {
    const layout = layoutOf(['name', 'status', 'tags:team', 'actions'], { hidden: ['tags:team'] });
    const { result } = hook({ layout });
    expect(ids(result.current.columns)).toEqual(['name', 'status', 'tags:team', 'actions']);
    expect(ids(resolveColumns(result.current.columns, layout))).toEqual([
      'name',
      'status',
      'actions',
    ]);
  });

  it('are the same list for the same choice: a patch to the rows, or a layout that is another object and holds the same columns, hands the table the list it had', () => {
    const { result, rerender } = hook({
      layout: layoutOf(['name', 'tags:team', 'actions']),
      rows: [item('a')],
    });
    const first = result.current.columns;
    rerender({
      layout: layoutOf(['name', 'tags:team', 'actions']),
      rows: [item('a'), item('b')],
      catalog: both,
    });
    expect(result.current.columns).toBe(first);
    rerender({
      layout: layoutOf(['name', 'tags:team', 'actions'], {
        widths: { 'tags:team': 150 },
        hidden: ['status'],
      }),
      rows: [item('a'), item('b')],
      catalog: both,
    });
    expect(result.current.columns).toBe(first);
    rerender({ layout: layoutOf(['tags:team', 'name', 'actions']), rows: [], catalog: both });
    expect(result.current.columns).toBe(first);
  });

  it('are another list when the choice changes, the columns that stay are the objects they were, and a choice with no field column is the declared list again', () => {
    const { result, rerender } = hook({ layout: layoutOf(['name', 'tags:team', 'actions']) });
    const first = result.current.columns;
    rerender({
      layout: layoutOf(['name', 'tags:team', 'tags:app', 'actions']),
      rows: [],
      catalog: both,
    });
    expect(result.current.columns).not.toBe(first);
    expect(ids(result.current.columns)).toEqual([
      'name',
      'status',
      'tags:team',
      'tags:app',
      'actions',
    ]);
    expect(result.current.columns[2]).toBe(first[2]);
    rerender({ layout: layoutOf(['name', 'actions']), rows: [], catalog: both });
    expect(result.current.columns).toBe(declared);
  });

  it('list no keys while the page draws: not at the first render, not for a patch, not for a layout that names a column', () => {
    const tags = tagField();
    const catalog = catalogOf(tags);
    const { rerender } = hook({
      layout: layoutOf(['name', 'tags:team', 'actions']),
      rows: [item('a', { team: 'x' })],
      catalog,
    });
    rerender({
      layout: layoutOf(['name', 'tags:team', 'actions']),
      rows: [item('a', { team: 'x' }), item('b', { team: 'y' })],
      catalog,
    });
    rerender({
      layout: layoutOf(['name', 'tags:team', 'tags:app', 'actions']),
      rows: [item('b', { team: 'y' })],
      catalog,
    });
    expect(tags.keys).not.toHaveBeenCalled();
  });

  it("offer, when asked, the keys of the rows as they are now and not as they were when the function was made: it is one function for the page's life", () => {
    const tags = tagField();
    const catalog = catalogOf(tags);
    const { result, rerender } = hook({
      layout: layoutOf(['name', 'actions']),
      rows: [item('a', { team: 'x' })],
      catalog,
    });
    const available = result.current.available;
    rerender({
      layout: layoutOf(['name', 'actions']),
      rows: [item('b', { app: 'y' }), item('c', { app: 'z', zone: 'q' })],
      catalog,
    });
    expect(result.current.available).toBe(available);
    expect(tags.keys).not.toHaveBeenCalled();
    expect(available().columns.map((column) => column.id)).toEqual(['tags:app', 'tags:zone']);
    expect(tags.keys).toHaveBeenCalledTimes(2);
  });

  it('do not offer a column the table has: the one the layout names, hidden or not, is not offered again', () => {
    const { result } = hook({
      layout: layoutOf(['name', 'tags:app', 'tags:team', 'actions'], { hidden: ['tags:team'] }),
      rows: [item('a', { team: 'x', app: 'y', zone: 'z' })],
    });
    expect(result.current.available().columns.map((column) => column.id)).toEqual(['tags:zone']);
  });
});
