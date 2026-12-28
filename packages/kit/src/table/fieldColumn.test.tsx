// The column of one field of a row (`fieldColumn`): what the cell, the sort and the fit's sample each see of a value, and the one read of a row that serves
// all three. A table asks the same column about every row three times over (the fit samples the text of all of them, the sort reads all their keys, the cells
// of the rows in view are drawn), so what is counted here is `read`: once for each row object, however many questions there are (docs/ui-next/optimisations.md
// T-21: decode once, T-32: the columns keep their identity). jsdom has no layout, so the region's size is stubbed and the text is measured with the estimate.
import { render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { DataTable } from '../components/DataTable/DataTable';
import type {
  DataTableColumn,
  DataTableLayout,
  DataTableSort,
} from '../components/DataTable/types';
import { fieldColumn, type FieldColumnValue } from './fieldColumn';

const isRegion = (element: HTMLElement) => element.getAttribute('role') === 'region';
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return isRegion(this) ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return isRegion(this) ? 1117 : 0;
  },
});
HTMLCanvasElement.prototype.getContext = () => null;

type Item = { readonly key: string; readonly value: FieldColumnValue };
const item = (key: string, value: FieldColumnValue): Item => ({ key, value });
const valueOf = (row: Item) => row.value;

const defined = <T,>(value: T | null | undefined, what: string): T => {
  if (value === undefined || value === null) {
    throw new Error(`no ${what}`);
  }

  return value;
};

/** What a cell draws, in the cell of a row, as the table puts it there. */
function drawn(column: DataTableColumn<Item>, row: Item): HTMLTableCellElement {
  const { container } = render(
    <table>
      <tbody>
        <tr>
          <td>{column.cell(row)}</td>
        </tr>
      </tbody>
    </table>,
  );
  return defined(container.querySelector('td'), 'cell');
}

describe('one read for each row object', () => {
  it('serves the text of the sample, the key of the sort and the cell: however often each is asked for, a row is read once', () => {
    const read = vi.fn(valueOf);
    const column = fieldColumn<Item>({ id: 'note', header: 'Note', read });
    const rows = [
      item('a', 'alpha'),
      item('b', 7),
      item('c', true),
      item('d', null),
      item('e', undefined),
    ];
    for (let pass = 0; pass < 3; pass += 1) {
      for (const row of rows) {
        column.text?.(row);
        column.sortKey?.(row);
        void column.cell(row);
      }
    }

    expect(read).toHaveBeenCalledTimes(rows.length);
    expect(read.mock.calls.map(([row]) => row)).toEqual(rows);
  });

  it('reads nothing until a row is asked about: building the column costs no pass over any rows', () => {
    const read = vi.fn(valueOf);
    fieldColumn<Item>({ id: 'note', header: 'Note', read });
    expect(read).not.toHaveBeenCalled();
  });

  it('remembers a row by its object and not by what it holds: a row that was replaced is read again, and the one that was kept is not', () => {
    const read = vi.fn(valueOf);
    const column = fieldColumn<Item>({ id: 'note', header: 'Note', read });
    const kept = item('a', 'old');
    const replaced = { ...kept, value: 'new' };
    expect(column.cell(kept)).toBe('old');
    expect(column.cell(replaced)).toBe('new');
    expect(column.cell(kept)).toBe('old');
    expect(read).toHaveBeenCalledTimes(2);
  });

  it('keeps what it remembers for each column apart: two columns read the same row for themselves', () => {
    const first = vi.fn(valueOf);
    const second = vi.fn((row: Item) => `${String(row.value)}!`);
    const one = fieldColumn<Item>({ id: 'one', header: 'One', read: first });
    const two = fieldColumn<Item>({ id: 'two', header: 'Two', read: second });
    const row = item('a', 'x');
    expect([one.cell(row), two.cell(row), one.cell(row), two.cell(row)]).toEqual([
      'x',
      'x!',
      'x',
      'x!',
    ]);
    expect([first.mock.calls.length, second.mock.calls.length]).toEqual([1, 1]);
  });
});

describe('what a value is', () => {
  const column = fieldColumn<Item>({ id: 'note', header: 'Note', read: valueOf });

  it('is the text itself for a string: the same string for the sample, the sort and the cell, and no element around it', () => {
    const row = item('a', 'item-10');
    expect(column.text?.(row)).toBe('item-10');
    expect(column.sortKey?.(row)).toBe('item-10');
    const cell = drawn(column, row);
    expect(cell.textContent).toBe('item-10');
    expect(cell.querySelectorAll('*')).toHaveLength(0);
  });

  it('is its digits for a number in a text column, and sorts as the number', () => {
    const row = item('a', 42);
    expect(column.text?.(row)).toBe('42');
    expect(column.sortKey?.(row)).toBe(42);
    expect(drawn(column, row).textContent).toBe('42');
  });

  it('is a mark of presence for true: one element named Present, no text to measure, and it sorts ahead of the values that are absent', () => {
    const row = item('a', true);
    expect(column.text?.(row)).toBe('');
    expect(column.sortKey?.(row)).toBe('');
    const cell = drawn(column, row);
    expect(cell.querySelectorAll('*')).toHaveLength(1);
    expect(within(cell).getByRole('img', { name: 'Present' })).toBeDefined();
  });

  it('is the dash for a value that is not there: named No value, and it has no key, so the table puts it last in either direction', () => {
    const row = item('a', undefined);
    expect(column.text?.(row)).toBe('');
    expect(column.sortKey?.(row)).toBeUndefined();
    const cell = drawn(column, row);
    expect(cell.querySelectorAll('*')).toHaveLength(1);
    expect(within(cell).getByRole('img', { name: 'No value' }).textContent).toBe('\u2014');
  });

  it('is the dash with its reason for a value that is not known: null is not absence, and it is named so, without a hover', () => {
    const row = item('a', null);
    expect(column.text?.(row)).toBe('');
    expect(column.sortKey?.(row)).toBeUndefined();
    const cell = drawn(column, row);
    expect(cell.querySelectorAll('*')).toHaveLength(1);
    const dash = within(cell).getByRole('img', { name: /^Not available: .+/ });
    expect(dash.textContent).toBe('\u2014');
    expect(dash.getAttribute('aria-label')).not.toBe(
      within(drawn(column, item('b', undefined)))
        .getByRole('img')
        .getAttribute('aria-label'),
    );
  });

  it('takes a number that is not a number for no value: it has no digits to draw and would break the order of the rows', () => {
    for (const value of [Number.NaN, Number.POSITIVE_INFINITY, Number.NEGATIVE_INFINITY]) {
      const row = item('a', value);
      expect(column.text?.(row)).toBe('');
      expect(column.sortKey?.(row)).toBeUndefined();
      expect(within(drawn(column, row)).getByRole('img', { name: 'No value' })).toBeDefined();
    }
  });

  it('shows an empty string as the empty cell it is: a value that is there, not a dash', () => {
    const row = item('a', '');
    expect(column.sortKey?.(row)).toBe('');
    expect(drawn(column, row).querySelectorAll('*')).toHaveLength(0);
  });
});

describe('a number column', () => {
  const column = fieldColumn<Item>({
    id: 'count',
    header: 'Count',
    kind: 'number',
    read: (row) => (typeof row.value === 'number' ? row.value : undefined),
  });

  it('aligns to the end and sorts as numbers, so that 9 comes before 10', () => {
    expect(column.align).toBe('end');
    expect(column.sortKind).toBe('number');
    expect(column.sortKey?.(item('a', 9))).toBe(9);
    expect(column.sortKey?.(item('b', 10))).toBe(10);
    expect(column.text?.(item('a', 9))).toBe('9');
    expect(drawn(column, item('a', 9)).textContent).toBe('9');
  });

  it('keeps zero: it is a number, and not a missing value', () => {
    expect(column.sortKey?.(item('a', 0))).toBe(0);
    expect(drawn(column, item('a', 0)).textContent).toBe('0');
  });

  it('leaves a text column to align at the start and to sort as text', () => {
    const text = fieldColumn<Item>({ id: 'note', header: 'Note', read: valueOf });
    expect(text.align).toBeUndefined();
    expect(text.sortKind).toBeUndefined();
  });
});

describe('the column it makes', () => {
  it('is a flexible column by default, named as it was given, and is shown unless it says it is hidden by default', () => {
    const column = fieldColumn<Item>({ id: 'note', header: 'Note', read: valueOf });
    expect(column).toMatchObject({ id: 'note', header: 'Note', fit: 'flex' });
    expect(column.defaultHidden).toBeUndefined();
    expect(
      fieldColumn<Item>({ id: 'note', header: 'Note', read: valueOf, defaultHidden: true })
        .defaultHidden,
    ).toBe(true);
  });

  it('is a fixed column of the width it was given, with no text to measure for a width that is declared', () => {
    const column = fieldColumn<Item>({
      id: 'note',
      header: 'Note',
      read: valueOf,
      fit: 'fixed',
      width: 90,
    });
    expect(column).toMatchObject({ fit: 'fixed', width: 90 });
    expect(column.text).toBeUndefined();
  });

  it('measures a flexible column by the text its cells show', () => {
    const column = fieldColumn<Item>({ id: 'note', header: 'Note', read: valueOf });
    expect(column.text?.(item('a', 'a long value'))).toBe('a long value');
  });

  it('refuses at compile time what has no meaning: a fixed column with no width, the identity fit, a number column that reads words', () => {
    // Types only: these are never built.
    const specs = [
      // @ts-expect-error a fixed column is as wide as it says: it needs a width
      fieldColumn<Item>({ id: 'a', header: 'A', read: valueOf, fit: 'fixed' }),
      // @ts-expect-error the identity column is the page's own, never a field's
      fieldColumn<Item>({ id: 'a', header: 'A', read: valueOf, fit: 'id' }),
      // @ts-expect-error a number column reads numbers
      fieldColumn<Item>({ id: 'a', header: 'A', kind: 'number', read: () => 'ten' }),
      // @ts-expect-error a flexible column takes the width its text asks for: a width is for a fixed one
      fieldColumn<Item>({ id: 'a', header: 'A', read: valueOf, width: 90 }),
    ];
    expect(specs).toHaveLength(4);
  });
});

describe('in a table', () => {
  const rowsOf = (count: number): Item[] =>
    Array.from({ length: count }, (_, index) =>
      item(
        `k${index}`,
        index % 4 === 0 ? undefined : index % 4 === 1 ? true : `value-${(index * 7) % 23}`,
      ),
    );
  const name: DataTableColumn<Item> = {
    id: 'name',
    header: 'Name',
    fit: 'id',
    cell: (row) => row.key,
    text: (row) => row.key,
    sortKey: (row) => row.key,
  };
  const getRowKey = (row: Item) => row.key;
  const noop = () => undefined;
  const byField: DataTableSort = { column: 'note', direction: 'ascending' };

  it('reads each row once through the whole table: the fit samples all the text, the sort reads all the keys and the rows in view draw their cells', () => {
    const rows = rowsOf(60);
    const read = vi.fn(valueOf);
    const columns = [name, fieldColumn<Item>({ id: 'note', header: 'Note', read })];
    const { rerender } = render(
      <DataTable
        label="Items"
        rows={rows}
        getRowKey={getRowKey}
        columns={columns}
        sort={byField}
        onSortChange={noop}
        rowsAreImmutable
      />,
    );
    expect(read).toHaveBeenCalledTimes(rows.length);
    // The same rows drawn again, and the same rows with one of them replaced: the table asks the column again and only the replacement is read.
    rerender(
      <DataTable
        label="Items"
        rows={rows}
        getRowKey={getRowKey}
        columns={columns}
        sort={byField}
        onSortChange={noop}
        rowsAreImmutable
      />,
    );
    expect(read).toHaveBeenCalledTimes(rows.length);
    const patched = rows.map((row, index) => (index === 3 ? { ...row, value: 'patched' } : row));
    rerender(
      <DataTable
        label="Items"
        rows={patched}
        getRowKey={getRowKey}
        columns={columns}
        sort={byField}
        onSortChange={noop}
        rowsAreImmutable
      />,
    );
    expect(read).toHaveBeenCalledTimes(rows.length + 1);
  });

  it('reads no row for a column the person has hidden: it is not drawn, not sampled and not what the rows are sorted by', () => {
    const read = vi.fn(valueOf);
    const columns = [name, fieldColumn<Item>({ id: 'note', header: 'Note', read })];
    const layout: DataTableLayout = { order: ['name', 'note'], hidden: ['note'] };
    render(
      <DataTable
        label="Items"
        rows={rowsOf(60)}
        getRowKey={getRowKey}
        columns={columns}
        layout={layout}
      />,
    );
    expect(screen.getAllByRole('columnheader').map((header) => header.textContent)).toEqual([
      'Name',
    ]);
    expect(read).not.toHaveBeenCalled();
  });

  it('sorts the rows by the field in both directions: the values in natural order, the marks ahead of them, and the dash and the unknown last either way', () => {
    const rows = [
      item('a', 'item-10'),
      item('b', undefined),
      item('c', 'item-2'),
      item('d', null),
      item('e', true),
      item('f', 'item-1'),
    ];
    const column = fieldColumn<Item>({ id: 'note', header: 'Note', read: valueOf });
    const orders = (direction: DataTableSort['direction']) => {
      const { unmount } = render(
        <DataTable
          label="Items"
          rows={rows}
          getRowKey={getRowKey}
          columns={[name, column]}
          sort={{ column: 'note', direction }}
          onSortChange={noop}
          rowsAreImmutable
        />,
      );
      const keys = within(screen.getByRole('table'))
        .getAllByRole('row')
        .slice(1)
        .map((row) => within(row).getAllByRole('cell')[0]?.textContent);
      unmount();
      return keys;
    };

    // Ascending: '' (the mark), item-1, item-2, item-10; descending reverses them. The two that have no key keep the order the rows came in, after the others.
    expect(orders('ascending')).toEqual(['e', 'f', 'c', 'a', 'b', 'd']);
    expect(orders('descending')).toEqual(['a', 'c', 'f', 'e', 'b', 'd']);
  });
});
