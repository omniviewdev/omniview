import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ListPageDefinition, ListSource } from '@omniviewdev/runtime/ui/pages/v1';
import { ListPage } from './ListPage';
import type { SelectedRows } from './selection';

// What the list tells the host of its selection (`onSelected`): the rows that are checked, in the list's order, found from where the selection already knows them, and whether the rows may be acted on.

type Item = { readonly key: string; readonly name: string };
const items = (count: number): readonly Item[] =>
  Array.from({ length: count }, (_, at) => ({ key: `k${at}`, name: `item-${at}` }));

let keyReads = 0;
const definition: ListPageDefinition<Item> = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  columns: [
    { id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => row.name },
  ],
  lines: 1,
  getRowKey: (row) => {
    keyReads += 1;
    return row.key;
  },
  searchText: (row) => row.name,
};

const source = (rows: readonly Item[], over: Partial<ListSource<Item>> = {}): ListSource<Item> => ({
  state: { kind: 'ready' },
  rows,
  complete: true,
  refreshing: false,
  refresh: async () => undefined,
  ...over,
});
const selection = {
  actions: [{ id: 'inspect', label: 'Inspect selected', onSelect: () => undefined }],
  getRowIdentity: (row: Item) => row.name,
};

/** What each call of `onSelected` was given, read at once: the count, whether the rows may be acted on, the names of the first rows asked for, and the key reads it cost to find them. */
type Told = {
  readonly count: number;
  readonly ready: boolean;
  readonly names: readonly string[];
  readonly keyReads: number;
};

function drawn(rows: readonly Item[], over: Partial<ListSource<Item>> = {}, take = 20) {
  const told: Told[] = [];
  const onSelected = (selected: SelectedRows<Item>) => {
    const before = keyReads;
    const names: string[] = [];
    for (const row of selected.rows) {
      names.push(row.name);
      if (names.length === take) {
        break;
      }
    }

    told.push({ count: selected.count, ready: selected.ready, names, keyReads: keyReads - before });
  };

  const page = (next: readonly Item[], patch: Partial<ListSource<Item>> = over) => (
    <ListPage
      definition={definition}
      source={source(next, patch)}
      selection={selection}
      onSelected={onSelected}
    />
  );
  return { told, page, ...render(page(rows)) };
}

beforeEach(() => {
  keyReads = 0;
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(100_000);
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1000);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('ListPage: what the host is told of the selection', () => {
  it('finds one checked row near the end of a long list without reading the key of every row, on the check and on a live patch of another row', () => {
    const rows = items(400);
    const { told, page, rerender } = drawn(rows);
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select item-399' }));
    expect(told.at(-1)).toMatchObject({ count: 1, names: ['item-399'] });
    expect(told.at(-1)!.keyReads).toBeLessThan(10);
    // A patch of a row that is not selected: a new array, the checked row the same object.
    rerender(page([{ ...rows[0], name: 'item-0 patched' }, ...rows.slice(1)]));
    expect(told.at(-1)).toMatchObject({ count: 1, names: ['item-399'] });
    expect(told.at(-1)!.keyReads).toBeLessThan(10);
  });

  it("gives the checked rows in the list's order, whatever the order they were checked in", () => {
    const { told } = drawn(items(10));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select item-7' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select item-2' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select item-5' }));
    expect(told.at(-1)).toMatchObject({ count: 3, names: ['item-2', 'item-5', 'item-7'] });
  });

  it('stops at the rows asked for when most of a long list is checked', () => {
    const { told } = drawn(items(400), {}, 20);
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select all loaded rows' }));
    expect(told.at(-1)!.count).toBe(400);
    expect(told.at(-1)!.names).toEqual(items(20).map((row) => row.name));
    expect(told.at(-1)!.keyReads).toBeLessThan(60);
  });

  it('says whether the rows may be acted on: not while the list is read again', () => {
    const rows = items(3);
    const { told, page, rerender } = drawn(rows);
    expect(told.at(-1)).toMatchObject({ count: 0, ready: true });
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select item-1' }));
    expect(told.at(-1)).toMatchObject({ count: 1, ready: true, names: ['item-1'] });
    rerender(page(rows, { refreshing: true }));
    expect(told.at(-1)).toMatchObject({ count: 1, ready: false });
    rerender(page(rows, { refreshing: false }));
    expect(told.at(-1)).toMatchObject({ count: 1, ready: true, names: ['item-1'] });
  });
});
