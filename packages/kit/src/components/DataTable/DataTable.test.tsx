// The table as a person meets it: a named region holding a native table, a header whose sort is a native button with aria-sort, rows that are
import { MiddleEllipsis } from '../MiddleEllipsis';
// not Tab stops, a selection column of named checkboxes, one click handler for activation. jsdom has no layout, so the region's size is
// stubbed; what is asserted is structure, state and calls, not pixels (the probes read pixels against the mock in WebKit and Chromium).
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useMemo, useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MenuHost, type MenuAction } from '../Menu';
import { CellView } from '../CellView';
import { cssRules } from '../../../scripts/cssRules.ts';
import { DataTable } from './DataTable';
import { rowCells } from './rowCells';
import type { DataTableColumn, DataTableSort } from './types';

const VIEWPORT = { height: 600, width: 1117 };
const isRegion = (element: HTMLElement) => element.getAttribute('role') === 'region';
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return isRegion(this) ? VIEWPORT.height : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return isRegion(this) ? VIEWPORT.width : 0;
  },
});

type Item = {
  readonly key: string;
  readonly name: string;
  readonly group: string;
  readonly count: number | undefined;
};

const items = (count: number): Item[] =>
  Array.from({ length: count }, (_, index) => ({
    key: `k${index}`,
    name: `item-${index}`,
    group: `group-${index % 7}`,
    count: index % 5 === 0 ? undefined : (index * 7) % 11,
  }));

const columns: ReadonlyArray<DataTableColumn<Item>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    lead: 36,
    cell: (row) => <span>{row.name}</span>,
    sortKey: (row) => row.name,
    text: (row) => row.name,
  },
  {
    id: 'group',
    header: 'Group',
    fit: 'flex',
    cell: (row) => row.group,
    sortKey: (row) => row.group,
    text: (row) => row.group,
  },
  {
    id: 'count',
    header: 'Count',
    fit: 'fixed',
    width: 72,
    align: 'end',
    cell: (row) => (row.count === undefined ? '\u2014' : String(row.count)),
    sortKey: (row) => row.count,
    sortKind: 'number',
  },
  { id: 'note', header: 'Note', fit: 'fixed', width: 80, cell: () => 'ok' },
];

const defined = <T,>(value: T | undefined, what: string): T => {
  if (value === undefined) {
    throw new Error(`no ${what}`);
  }

  return value;
};

const getRowKey = (row: Item) => row.key;
afterEach(() => {
  VIEWPORT.height = 600;
  VIEWPORT.width = 1117;
});

const bodyRows = () => within(screen.getByRole('table')).getAllByRole('row').slice(1);
const names = () => bodyRows().map((row) => within(row).getAllByRole('cell')[0]?.textContent);
const bodyRow = (index: number): HTMLElement => defined(bodyRows()[index], `row ${index}`);
const cellOf = (row: HTMLElement, index: number): HTMLElement =>
  defined(within(row).getAllByRole('cell')[index], `cell ${index}`);

describe('structure', () => {
  it('is a named scroll region holding a native table with its header and the rows in view', () => {
    render(<DataTable label="Items" rows={items(100)} getRowKey={getRowKey} columns={columns} />);
    const region = screen.getByRole('region', { name: 'Items' });
    expect(region.getAttribute('tabindex')).toBe('0');
    // The one Tab stop of the table scrolls by keyboard and draws no ring around the whole table (base.css, the scroll-region contract).
    expect(region.hasAttribute('data-ov-scroll-region')).toBe(true);
    const table = within(region).getByRole('table');
    expect(table.tagName).toBe('TABLE');
    expect(
      within(table)
        .getAllByRole('columnheader')
        .map((header) => header.textContent),
    ).toEqual(['Name', 'Group', 'Count', 'Note']);
    expect(bodyRows().length).toBeGreaterThan(10);
    expect(bodyRows().length).toBeLessThan(40);
  });

  it('says how many rows there are and which one each mounted row is (the window is not the table)', () => {
    render(<DataTable label="Items" rows={items(5000)} getRowKey={getRowKey} columns={columns} />);
    const table = screen.getByRole('table');
    expect(table.getAttribute('aria-rowcount')).toBe('5001');
    const rows = within(table).getAllByRole('row');
    expect(rows[0]?.getAttribute('aria-rowindex')).toBe('1');
    expect(rows[1]?.getAttribute('aria-rowindex')).toBe('2');
    expect(rows[2]?.getAttribute('aria-rowindex')).toBe('3');
  });

  it('keeps every cell in its column, in order, with the content the column gives', () => {
    render(<DataTable label="Items" rows={items(10)} getRowKey={getRowKey} columns={columns} />);
    const cells = within(bodyRow(1)).getAllByRole('cell');
    expect(cells.map((cell) => cell.textContent)).toEqual(['item-1', 'group-1', '7', 'ok']);
  });

  it('is empty without rows: the header stays, there is no row', () => {
    render(<DataTable label="Items" rows={[]} getRowKey={getRowKey} columns={columns} />);
    expect(screen.getAllByRole('columnheader')).toHaveLength(4);
    expect(bodyRows()).toHaveLength(0);
  });

  it('makes no row a Tab stop: rows, cells and headers carry no tabindex (15 L2)', () => {
    render(<DataTable label="Items" rows={items(30)} getRowKey={getRowKey} columns={columns} />);
    // Inside the region (itself the one Tab stop that scrolls by keyboard) nothing carries a tabindex.
    expect([...screen.getByRole('region').querySelectorAll('[tabindex]')]).toEqual([]);
  });

  it('has no title attribute anywhere (15 L4)', () => {
    render(
      <DataTable
        label="Items"
        rows={items(30)}
        getRowKey={getRowKey}
        columns={columns}
        onSortChange={() => undefined}
      />,
    );
    expect(screen.getByRole('region').querySelectorAll('[title]')).toHaveLength(0);
  });

  it('marks its row height: two lines or one', () => {
    const { rerender } = render(
      <DataTable label="Items" rows={items(5)} getRowKey={getRowKey} columns={columns} />,
    );
    expect(screen.getByRole('region').getAttribute('data-ov-lines')).toBe('1');
    rerender(
      <DataTable label="Items" rows={items(5)} getRowKey={getRowKey} columns={columns} lines={2} />,
    );
    expect(screen.getByRole('region').getAttribute('data-ov-lines')).toBe('2');
  });

  it('passes data-* attributes through and nothing else', () => {
    const Loose = DataTable as unknown as (props: Record<string, unknown>) => React.ReactElement;
    render(
      <Loose
        label="Items"
        rows={items(3)}
        getRowKey={getRowKey}
        columns={columns}
        data-testid="probe"
        className="restyled"
        style={{ color: 'red' }}
        id="x"
        title="hint"
      />,
    );
    const region = screen.getByTestId('probe');
    expect(region.getAttribute('class')).not.toContain('restyled');
    for (const attribute of ['style', 'id', 'title']) {
      expect(region.hasAttribute(attribute), attribute).toBe(false);
    }
  });
});

describe('windowing', () => {
  it('mounts only the rows in view for 5,025 rows, and keeps the height of all of them', () => {
    render(<DataTable label="Items" rows={items(5025)} getRowKey={getRowKey} columns={columns} />);
    const region = screen.getByRole('region');
    expect(bodyRows().length).toBeLessThanOrEqual(40);
    expect(region.querySelectorAll('tr').length).toBeLessThan(80);
    // The rows above and below the window are one spacer each, so the body is as tall as all the rows.
    const spacers = [...region.querySelectorAll('tbody > tr[aria-hidden="true"]')];
    expect(spacers.length).toBeLessThanOrEqual(2);
  });

  it('moves the window with the scroll offset and never leaves a hole in the viewport', () => {
    render(<DataTable label="Items" rows={items(5025)} getRowKey={getRowKey} columns={columns} />);
    const region = screen.getByRole('region');
    let offset = 0;
    Object.defineProperty(region, 'scrollTop', { configurable: true, get: () => offset });
    const scrollTo = (top: number) => {
      act(() => {
        offset = top;
        fireEvent.scroll(region);
      });
    };

    for (const top of [0, 137, 4000, 90_000, 150_000, 200_000]) {
      scrollTo(top);
      const first = Math.floor(top / 24);
      const last = Math.min(5024, Math.ceil((top + VIEWPORT.height) / 24) - 1);
      const indexes = new Set(
        bodyRows().map((row) => Number(row.getAttribute('aria-rowindex')) - 2),
      );
      for (let index = first; index <= last; index += 1) {
        expect(indexes.has(index), `row ${index} at offset ${top}`).toBe(true);
      }
    }
  });

  it('shades each edge that has columns behind it, and no other', () => {
    const wide = columns.map((column) => ({ ...column, width: 900 }));
    let past = 100;
    const { rerender } = render(
      <DataTable label="Items" rows={items(5)} getRowKey={getRowKey} columns={wide} />,
    );
    const region = screen.getByRole('region');
    let left = 0;
    Object.defineProperty(region, 'scrollLeft', { configurable: true, get: () => left });
    Object.defineProperty(region, 'scrollWidth', {
      configurable: true,
      get: () => VIEWPORT.width + past,
    });
    const edges = (x: number) => {
      act(() => {
        left = x;
        fireEvent.scroll(region);
      });
      return [...region.querySelectorAll('[data-ov-shade]')].map((shade) =>
        shade.getAttribute('data-ov-shade'),
      );
    };

    expect(edges(0)).toEqual(['end']);
    expect(edges(50)).toEqual(['start', 'end']);
    expect(edges(100)).toEqual(['start']);
    // The columns take another width with no scroll: there is more behind the far edge again.
    past = 300;
    rerender(
      <DataTable
        label="Items"
        rows={items(5)}
        getRowKey={getRowKey}
        columns={columns.map((column) => ({ ...column, width: 1000 }))}
      />,
    );
    expect(
      [...region.querySelectorAll('[data-ov-shade]')].map((shade) =>
        shade.getAttribute('data-ov-shade'),
      ),
    ).toEqual(['start', 'end']);
  });

  it('names the axes it is scrolled on, so a sticky cell covers what passes under it only then', () => {
    render(<DataTable label="Items" rows={items(200)} getRowKey={getRowKey} columns={columns} />);
    const region = screen.getByRole('region');
    let left = 0;
    let top = 0;
    Object.defineProperty(region, 'scrollLeft', { configurable: true, get: () => left });
    Object.defineProperty(region, 'scrollTop', { configurable: true, get: () => top });
    const scrollTo = (x: number, y: number) => {
      act(() => {
        left = x;
        top = y;
        fireEvent.scroll(region);
      });
      return region.getAttribute('data-ov-scrolled');
    };

    expect(region.hasAttribute('data-ov-scrolled')).toBe(false);
    expect(scrollTo(0, 48)).toBe('block');
    expect(scrollTo(30, 48)).toBe('inline block');
    expect(scrollTo(30, 0)).toBe('inline');
    expect(scrollTo(0, 0)).toBeNull();
  });
});

describe('sort', () => {
  function Sorted({
    initial,
    onSort,
  }: {
    initial?: DataTableSort | undefined;
    onSort?: (sort: DataTableSort) => void;
  }) {
    const [sort, setSort] = useState<DataTableSort | undefined>(initial);
    const rows = useMemo(() => items(12).reverse(), []);
    return (
      <DataTable
        label="Items"
        rows={rows}
        getRowKey={getRowKey}
        columns={columns}
        sort={sort}
        onSortChange={(next) => {
          onSort?.(next);
          setSort(next);
        }}
      />
    );
  }

  const header = (name: string) => screen.getByRole('columnheader', { name });

  it('puts a native button in the header of a sortable column, and none in a column that cannot be sorted', () => {
    render(<Sorted />);
    expect(within(header('Name')).getByRole('button', { name: 'Name' }).tagName).toBe('BUTTON');
    expect(within(header('Note')).queryByRole('button')).toBeNull();
  });

  it('reads aria-sort: none until a sort is chosen, then ascending or descending on that column only', () => {
    render(<Sorted initial={{ column: 'name', direction: 'ascending' }} />);
    expect(header('Name').getAttribute('aria-sort')).toBe('ascending');
    expect(header('Group').getAttribute('aria-sort')).toBe('none');
    expect(header('Note').hasAttribute('aria-sort')).toBe(false);
  });

  it('sorts ascending on the first press, descending on the second, and back (no third state)', () => {
    const onSort = vi.fn();
    render(<Sorted onSort={onSort} />);
    const press = (name: string) => fireEvent.click(within(header(name)).getByRole('button'));
    press('Name');
    expect(onSort).toHaveBeenLastCalledWith({ column: 'name', direction: 'ascending' });
    expect(header('Name').getAttribute('aria-sort')).toBe('ascending');
    press('Name');
    expect(onSort).toHaveBeenLastCalledWith({ column: 'name', direction: 'descending' });
    press('Name');
    expect(onSort).toHaveBeenLastCalledWith({ column: 'name', direction: 'ascending' });
    press('Group');
    expect(onSort).toHaveBeenLastCalledWith({ column: 'group', direction: 'ascending' });
  });

  it('orders text naturally: item-2 before item-10', () => {
    render(<Sorted initial={{ column: 'name', direction: 'ascending' }} />);
    expect(names()).toEqual([
      'item-0',
      'item-1',
      'item-2',
      'item-3',
      'item-4',
      'item-5',
      'item-6',
      'item-7',
      'item-8',
      'item-9',
      'item-10',
      'item-11',
    ]);
  });

  it('orders numbers as numbers and puts a missing value last in either direction (13 D7)', () => {
    render(<Sorted initial={{ column: 'count', direction: 'ascending' }} />);
    const counts = () => bodyRows().map((row) => within(row).getAllByRole('cell')[2]?.textContent);
    const ascending = counts();
    expect(ascending.slice(-3)).toEqual(['\u2014', '\u2014', '\u2014']);
    const present = ascending.filter((value) => value !== '\u2014').map(Number);
    expect(present).toEqual([...present].sort((a, b) => a - b));
    fireEvent.click(within(header('Count')).getByRole('button'));
    const descending = counts();
    expect(descending.slice(-3)).toEqual(['\u2014', '\u2014', '\u2014']);
    const down = descending.filter((value) => value !== '\u2014').map(Number);
    expect(down).toEqual([...down].sort((a, b) => b - a));
  });

  it('shows the active direction as a 12 px arrow in the header, and none elsewhere', () => {
    render(<Sorted initial={{ column: 'name', direction: 'descending' }} />);
    const arrow = header('Name').querySelector('svg');
    expect(arrow?.getAttribute('data-ov-glyph')).toBe('arrow-down');
    expect(arrow?.getAttribute('data-ov-size')).toBe('12');
    expect(header('Group').querySelector('svg')).toBeNull();
  });

  it('leaves the rows in the order given when there is no sort', () => {
    render(
      <DataTable
        label="Items"
        rows={items(5).reverse()}
        getRowKey={getRowKey}
        columns={columns}
        onSortChange={() => undefined}
      />,
    );
    expect(names()).toEqual(['item-4', 'item-3', 'item-2', 'item-1', 'item-0']);
  });

  it('shows no sort button without a way to change the sort', () => {
    render(<DataTable label="Items" rows={items(5)} getRowKey={getRowKey} columns={columns} />);
    expect(screen.queryAllByRole('button')).toHaveLength(0);
  });
});

describe('selection', () => {
  function Selecting({
    onToggle,
    onActivate,
  }: {
    onToggle?: (row: Item) => void;
    onActivate?: (row: Item) => void;
  }) {
    const [selected, setSelected] = useState<ReadonlySet<string>>(new Set(['k1']));
    const rows = useMemo(() => items(20), []);
    return (
      <DataTable
        label="Items"
        rows={rows}
        getRowKey={getRowKey}
        columns={columns}
        onRowActivate={onActivate}
        selection={{
          selected,
          label: (row) => `Select ${row.name}`,
          onToggle: (row) => {
            onToggle?.(row);
            setSelected((current) => {
              const next = new Set(current);
              if (!next.delete(row.key)) {
                next.add(row.key);
              }

              return next;
            });
          },
          all: {
            state: selected.size === 0 ? false : selected.size === 20 ? true : 'mixed',
            label: 'Select all 20 rows',
            onToggle: () => {
              setSelected(new Set());
            },
          },
        }}
      />
    );
  }

  function checkbox(name: string): HTMLInputElement {
    const element = screen.getByRole('checkbox', { name });
    if (!(element instanceof HTMLInputElement)) {
      throw new TypeError(`${name} is not an input`);
    }

    return element;
  }

  it('adds a leading column of checkboxes, each named for its row, and a header checkbox for the whole', () => {
    render(<Selecting />);
    const table = screen.getByRole('table');
    expect(within(table).getAllByRole('columnheader')).toHaveLength(5);
    expect(checkbox('Select item-3').checked).toBe(false);
    expect(checkbox('Select item-1').checked).toBe(true);
    expect(checkbox('Select all 20 rows').indeterminate).toBe(true);
  });

  it('toggles a row from its checkbox, marks the row, and does not activate it', () => {
    const onToggle = vi.fn();
    const onActivate = vi.fn();
    render(<Selecting onToggle={onToggle} onActivate={onActivate} />);
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select item-3' }));
    expect(onToggle).toHaveBeenCalledTimes(1);
    expect(onToggle.mock.calls[0]?.[0]).toMatchObject({ key: 'k3' });
    expect(checkbox('Select item-3').checked).toBe(true);
    expect(
      screen
        .getByRole('checkbox', { name: 'Select item-3' })
        .closest('tr')
        ?.getAttribute('data-ov-selected'),
    ).toBe('true');
    expect(onActivate).not.toHaveBeenCalled();
  });

  it('leaves the header cell empty when the table has no select-all (no invented control)', () => {
    render(
      <DataTable
        label="Items"
        rows={items(5)}
        getRowKey={getRowKey}
        columns={columns}
        selection={{
          selected: new Set(),
          label: (row) => `Select ${row.name}`,
          onToggle: () => undefined,
        }}
      />,
    );
    const lead = defined(screen.getAllByRole('columnheader')[0], 'the selection header');
    expect(lead.textContent).toBe('');
    expect(within(lead).queryByRole('checkbox')).toBeNull();
  });
});

describe('selection that cannot be used (disabledReason)', () => {
  const REASON = 'Items may be out of date. Refresh before acting on rows.';
  const described = (element: HTMLElement) =>
    document.getElementById(element.getAttribute('aria-describedby') ?? '')?.textContent;
  const table = (
    reason: string | undefined,
    handlers: {
      readonly onToggle?: (row: Item) => void;
      readonly onAll?: () => void;
      readonly onActivate?: (row: Item) => void;
    } = {},
  ) => (
    <DataTable
      label="Items"
      rows={items(20)}
      getRowKey={getRowKey}
      columns={columns}
      onRowActivate={handlers.onActivate}
      selection={{
        selected: new Set(['k1']),
        label: (row) => `Select ${row.name}`,
        onToggle: handlers.onToggle ?? (() => undefined),
        all: {
          state: 'mixed',
          label: 'Select all 20 rows',
          onToggle: handlers.onAll ?? (() => undefined),
        },
        disabledReason: reason,
      }}
    />
  );

  it('keeps the column and every checkbox where they are, each unavailable for the reason as its description and its tip', () => {
    const { rerender } = render(table(undefined));
    const before = within(screen.getByRole('table')).getAllByRole('columnheader').length;
    const widths = [...screen.getByRole('table').querySelectorAll('col')].map((col) =>
      col.getAttribute('style'),
    );
    rerender(table(REASON));
    expect(within(screen.getByRole('table')).getAllByRole('columnheader')).toHaveLength(before);
    expect(
      [...screen.getByRole('table').querySelectorAll('col')].map((col) =>
        col.getAttribute('style'),
      ),
    ).toEqual(widths);
    for (const name of ['Select item-3', 'Select item-1', 'Select all 20 rows']) {
      const checkbox = screen.getByRole('checkbox', { name });
      expect(checkbox.getAttribute('aria-disabled'), name).toBe('true');
      // Never the native attribute: the checkbox keeps the focus it has and stays a Tab stop.
      expect(checkbox.hasAttribute('disabled'), name).toBe(false);
      expect(checkbox.getAttribute('data-ov-tip'), name).toBe(REASON);
      expect(described(checkbox), name).toBe(REASON);
    }

    // One description for the table, not one for each row.
    expect(screen.getByRole('region').querySelectorAll('[hidden]')).toHaveLength(1);
  });

  it("keeps what is selected and shows it, and changes nothing: a press or Space on a row's checkbox, or the header's, calls no one and does not activate the row", () => {
    const onToggle = vi.fn();
    const onAll = vi.fn();
    const onActivate = vi.fn();
    render(table(REASON, { onToggle, onAll, onActivate }));
    const row = screen.getByRole('checkbox', { name: 'Select item-3' });
    const selected = screen.getByRole('checkbox', { name: 'Select item-1' });
    const all = screen.getByRole('checkbox', { name: 'Select all 20 rows' });
    expect(selected).toHaveProperty('checked', true);
    for (const checkbox of [row, selected, all]) {
      fireEvent.click(checkbox);
    }

    expect(onToggle).not.toHaveBeenCalled();
    expect(onAll).not.toHaveBeenCalled();
    expect(onActivate).not.toHaveBeenCalled();
    // The marks are the ones the caller gave: the DOM state the press flipped is put back.
    expect(row).toHaveProperty('checked', false);
    expect(selected).toHaveProperty('checked', true);
    expect(all).toHaveProperty('indeterminate', true);
  });

  it('stays a Tab stop that can hold the focus', () => {
    render(table(REASON));
    const row = screen.getByRole('checkbox', { name: 'Select item-3' });
    row.focus();
    expect(document.activeElement).toBe(row);
  });

  it('works again when the reason goes, and a blank reason is none', () => {
    const onToggle = vi.fn();
    const { rerender } = render(table(REASON, { onToggle }));
    rerender(table(undefined, { onToggle }));
    expect(
      screen.getByRole('checkbox', { name: 'Select item-3' }).hasAttribute('aria-disabled'),
    ).toBe(false);
    expect(
      screen.getByRole('checkbox', { name: 'Select item-3' }).hasAttribute('data-ov-tip'),
    ).toBe(false);
    expect(screen.getByRole('region').querySelector('[hidden]')).toBeNull();
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select item-3' }));
    expect(onToggle).toHaveBeenCalledTimes(1);

    rerender(table('   ', { onToggle }));
    expect(
      screen.getByRole('checkbox', { name: 'Select item-4' }).hasAttribute('aria-disabled'),
    ).toBe(false);
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select item-4' }));
    expect(onToggle).toHaveBeenCalledTimes(2);
  });
});

describe('row activation', () => {
  it('calls back with the row for a click on a plain cell, from one handler on the body', () => {
    const onRowActivate = vi.fn();
    render(
      <DataTable
        label="Items"
        rows={items(10)}
        getRowKey={getRowKey}
        columns={columns}
        onRowActivate={onRowActivate}
      />,
    );
    fireEvent.click(cellOf(bodyRow(3), 1));
    expect(onRowActivate).toHaveBeenCalledTimes(1);
    expect(onRowActivate.mock.calls[0]?.[0]).toMatchObject({ key: 'k3' });
  });

  it('resolves the row after a sort, not by where it was', () => {
    const onRowActivate = vi.fn();
    render(
      <DataTable
        label="Items"
        rows={items(10).reverse()}
        getRowKey={getRowKey}
        columns={columns}
        sort={{ column: 'name', direction: 'ascending' }}
        onSortChange={() => undefined}
        onRowActivate={onRowActivate}
      />,
    );
    fireEvent.click(cellOf(bodyRow(0), 0));
    expect(onRowActivate.mock.calls[0]?.[0]).toMatchObject({ key: 'k0' });
  });

  it('leaves a control inside the row its own click', () => {
    const onRowActivate = vi.fn();
    const withControl: Array<DataTableColumn<Item>> = [
      ...columns,
      {
        id: 'go',
        header: 'Go',
        fit: 'fixed',
        width: 60,
        cell: (row) => <button type="button">{`Open ${row.name}`}</button>,
      },
    ];
    render(
      <DataTable
        label="Items"
        rows={items(5)}
        getRowKey={getRowKey}
        columns={withControl}
        onRowActivate={onRowActivate}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Open item-2' }));
    expect(onRowActivate).not.toHaveBeenCalled();
  });

  it('marks the table as activatable so a row paints under the pointer only when a click does something', () => {
    const { rerender } = render(
      <DataTable label="Items" rows={items(5)} getRowKey={getRowKey} columns={columns} />,
    );
    expect(screen.getByRole('table').hasAttribute('data-ov-activatable')).toBe(false);
    rerender(
      <DataTable
        label="Items"
        rows={items(5)}
        getRowKey={getRowKey}
        columns={columns}
        onRowActivate={() => undefined}
      />,
    );
    expect(screen.getByRole('table').hasAttribute('data-ov-activatable')).toBe(true);
  });
});

describe('row focus', () => {
  it('reports the pressed row in sorted order without changing selection or activating it', () => {
    const rows = items(6).reverse();
    const keyOf = vi.fn(getRowKey);
    const onRowFocus = vi.fn();
    const onRowActivate = vi.fn();
    const onToggle = vi.fn();
    render(
      <DataTable
        label="Items"
        rows={rows}
        getRowKey={keyOf}
        columns={columns}
        sort={{ column: 'name', direction: 'ascending' }}
        selection={{ selected: new Set(['k1']), label: (row) => `Select ${row.name}`, onToggle }}
        onRowFocus={onRowFocus}
        onRowActivate={onRowActivate}
      />,
    );
    expect(onRowFocus).not.toHaveBeenCalled();
    keyOf.mockClear();

    fireEvent.mouseDown(screen.getByText('item-2'), { button: 2 });
    act(() => {
      screen.getByRole('region', { name: 'Items' }).focus();
    });
    expect(onRowFocus).toHaveBeenCalledExactlyOnceWith(rows[3], 'k2');
    expect(onToggle).not.toHaveBeenCalled();
    expect(onRowActivate).not.toHaveBeenCalled();
    expect(keyOf).not.toHaveBeenCalled();

    fireEvent.mouseDown(screen.getByRole('columnheader', { name: 'Name' }));
    expect(onRowFocus).toHaveBeenLastCalledWith(undefined, undefined);
  });

  it('reports a different row that a press handler focuses in the same task', () => {
    const rows = items(3);
    const onRowFocus = vi.fn();
    let target: HTMLElement | undefined;
    const withControl: Array<DataTableColumn<Item>> = [
      ...columns,
      {
        id: 'go',
        header: 'Go',
        fit: 'fixed',
        width: 60,
        cell: (row) => (
          <button
            type="button"
            onMouseDown={row.key === 'k0' ? () => target?.focus() : undefined}
          >{`Go ${row.name}`}</button>
        ),
      },
    ];
    render(
      <DataTable
        label="Items"
        rows={rows}
        getRowKey={getRowKey}
        columns={withControl}
        onRowFocus={onRowFocus}
      />,
    );
    target = screen.getByRole('button', { name: 'Go item-1' });

    fireEvent.mouseDown(screen.getByRole('button', { name: 'Go item-0' }));
    expect(document.activeElement).toBe(target);
    expect(onRowFocus.mock.calls).toEqual([
      [rows[0], 'k0'],
      [rows[1], 'k1'],
    ]);
  });

  it.each(['unchanged', 'replaced', 'removed'] as const)(
    'restores region focus from a dialog with the pressed row %s',
    (update) => {
      vi.useFakeTimers();
      try {
        const rows = items(3);
        const onRowFocus = vi.fn();
        const draw = (shown: readonly Item[], dialog: boolean) => (
          <>
            <button type="button">Before the table</button>
            <DataTable
              label="Items"
              rows={shown}
              getRowKey={getRowKey}
              columns={columns}
              onRowFocus={onRowFocus}
            />
            {dialog ? (
              <dialog open>
                <button type="button">Inside the dialog</button>
              </dialog>
            ) : null}
          </>
        );
        const { rerender } = render(draw(rows, false));
        const region = screen.getByRole('region', { name: 'Items' });
        fireEvent.mouseDown(screen.getByText('item-0'));
        act(() => {
          region.focus();
          vi.advanceTimersByTime(1);
        });
        rerender(draw(rows, true));
        act(() => {
          screen.getByRole('button', { name: 'Inside the dialog' }).focus();
        });
        const shown =
          update === 'replaced'
            ? rows.map((row) => (row.key === 'k0' ? { ...row, name: 'New item-0' } : row))
            : update === 'removed'
              ? rows.slice(1)
              : rows;
        rerender(draw(shown, false));
        act(() => {
          region.focus();
        });

        expect(onRowFocus.mock.calls).toEqual(
          update === 'unchanged'
            ? [[rows[0], 'k0']]
            : [
                [rows[0], 'k0'],
                [undefined, undefined],
              ],
        );

        if (update === 'unchanged') {
          act(() => {
            screen.getByRole('button', { name: 'Before the table' }).focus();
            region.focus();
          });
          expect(onRowFocus).toHaveBeenLastCalledWith(undefined, undefined);
        }
      } finally {
        vi.useRealTimers();
      }
    },
  );

  it('does not keep the pressed row when it unmounts before the region takes focus', () => {
    const rows = items(3);
    const onRowFocus = vi.fn();
    const draw = (shown: readonly Item[]) => (
      <DataTable
        label="Items"
        rows={shown}
        getRowKey={getRowKey}
        columns={columns}
        onRowFocus={onRowFocus}
      />
    );
    const { rerender } = render(draw(rows));
    fireEvent.mouseDown(screen.getByText('item-0'));
    rerender(draw(rows.slice(1)));
    act(() => {
      screen.getByRole('region', { name: 'Items' }).focus();
    });

    expect(onRowFocus.mock.calls).toEqual([
      [rows[0], 'k0'],
      [undefined, undefined],
    ]);
  });
});

describe('rowMenu', () => {
  const resolver = vi.fn((key: string | undefined): MenuAction[] | null =>
    key === undefined || key === 'gone'
      ? null
      : [{ kind: 'action', id: 'open', label: `Open ${key}`, onSelect: () => undefined }],
  );
  const withMenu = (rowCount: number, extra: Array<DataTableColumn<Item>> = []) => (
    <MenuHost menus={{ rows: resolver }}>
      <DataTable
        label="Items"
        rows={items(rowCount)}
        getRowKey={getRowKey}
        columns={[...columns, ...extra]}
        rowMenu="rows"
      />
    </MenuHost>
  );

  afterEach(() => {
    resolver.mockClear();
  });

  it('opens one menu for the row that was right-clicked, resolving nothing until then', () => {
    render(withMenu(10));
    expect(resolver).not.toHaveBeenCalled();
    fireEvent.contextMenu(cellOf(bodyRow(3), 1), { button: 2, clientX: 40, clientY: 60 });
    expect(resolver).toHaveBeenCalledExactlyOnceWith('k3', expect.any(HTMLElement));
    expect(screen.getByRole('menuitem', { name: 'Open k3' })).toBeTruthy();
  });

  it('opens from Shift+F10 on a control inside the row, and keeps rows out of the Tab order', () => {
    const control: Array<DataTableColumn<Item>> = [
      {
        id: 'go',
        header: 'Go',
        fit: 'fixed',
        width: 60,
        cell: (row) => <button type="button">{`Go ${row.name}`}</button>,
      },
    ];
    render(withMenu(10, control));
    expect(bodyRow(2).hasAttribute('tabindex')).toBe(false);
    fireEvent.keyDown(screen.getByRole('button', { name: 'Go item-2' }), {
      key: 'F10',
      shiftKey: true,
    });
    expect(screen.getByRole('menuitem', { name: 'Open k2' })).toBeTruthy();
  });

  it('opens no menu for a key that names no row, and marks no row without rowMenu', () => {
    const { rerender } = render(withMenu(3));
    expect(bodyRow(0).getAttribute('data-ov-menu-key')).toBe('k0');
    const stale = bodyRow(1);
    stale.setAttribute('data-ov-menu-key', 'gone');
    fireEvent.contextMenu(cellOf(stale, 0), { button: 2 });
    expect(screen.queryByRole('menu')).toBeNull();
    rerender(<DataTable label="Items" rows={items(3)} getRowKey={getRowKey} columns={columns} />);
    expect(bodyRow(0).hasAttribute('data-ov-menu')).toBe(false);
  });
});

describe('commands at the end of the row (LH7)', () => {
  const open: DataTableColumn<Item> = {
    id: 'open',
    header: 'Open',
    hideHeader: true,
    fit: 'fixed',
    width: 80,
    cell: () => <button type="button">Open</button>,
  };
  const edit: DataTableColumn<Item> = {
    id: 'edit',
    header: 'Edit',
    fit: 'fixed',
    width: 80,
    cell: (row) => <input aria-label={row.name} />,
  };
  const atEnd = () =>
    [...screen.getByRole('region').querySelectorAll('[data-ov-pin="end"]')].map(
      (cell) => cell.tagName,
    );

  it('stay at the end edge of a table that scrolls sideways: the header cell and the cell of every row, with the room they cover set on the region', () => {
    VIEWPORT.width = 300;
    render(
      <DataTable
        label="Items"
        rows={items(3)}
        getRowKey={getRowKey}
        columns={[...columns, open]}
      />,
    );
    expect(atEnd()).toEqual(['TH', 'TD', 'TD', 'TD']);
    expect(screen.getByRole('region').style.getPropertyValue('--_cover-end')).toBe('80px');
  });

  it('are not pinned while the table fits, or when the column has a word to sort by', () => {
    const { unmount } = render(
      <DataTable
        label="Items"
        rows={items(3)}
        getRowKey={getRowKey}
        columns={[...columns, open]}
      />,
    );
    expect(atEnd()).toEqual([]);
    unmount();
    VIEWPORT.width = 300;
    render(
      <DataTable
        label="Items"
        rows={items(3)}
        getRowKey={getRowKey}
        columns={[...columns, { ...open, sortKey: (row) => row.name }]}
        onSortChange={() => undefined}
      />,
    );
    expect(atEnd()).toEqual([]);
  });

  it('moves a control clear of the pins when it takes the focus, but not for a press, the region itself or a control of a pinned cell', async () => {
    VIEWPORT.width = 400;
    render(
      <DataTable
        label="Items"
        rows={items(2)}
        getRowKey={getRowKey}
        columns={[...columns, edit, open]}
      />,
    );
    const region = screen.getByRole('region');
    const field = within(bodyRow(0)).getByRole('textbox');
    const pinned = within(bodyRow(0)).getByRole('button', { name: 'Open' });
    // The pins cover 0 to 218 and 320 to 400 of the region; the field reaches 40 px under the end pin.
    const place = (element: Element, left: number, right: number) =>
      vi.spyOn(element, 'getBoundingClientRect').mockReturnValue({ left, right } as DOMRect);
    place(region, 0, 400);
    place(field, 300, 360);
    place(pinned, 320, 400);
    const scrollAfterFocusing = (element: HTMLElement) => {
      region.scrollLeft = 90;
      fireEvent.focusIn(element);
      return region.scrollLeft;
    };

    expect(scrollAfterFocusing(field)).toBe(130);
    expect(scrollAfterFocusing(region)).toBe(90);
    expect(scrollAfterFocusing(pinned)).toBe(90);
    fireEvent.mouseDown(field);
    expect(scrollAfterFocusing(field)).toBe(90);
    await vi.waitFor(() => {
      expect(scrollAfterFocusing(field)).toBe(130);
    });
  });
});

describe('loading', () => {
  it('keeps the header as it will be and draws eight placeholder rows, as tall as rows, when there are no rows yet', () => {
    const { container } = render(
      <DataTable<Item>
        label="Items"
        rows={[]}
        getRowKey={getRowKey}
        columns={columns}
        onSortChange={() => undefined}
        pending
      />,
    );
    expect(screen.getAllByRole('columnheader').map((head) => head.textContent)).toEqual([
      'Name',
      'Group',
      'Count',
      'Note',
    ]);
    expect(screen.getByRole('button', { name: 'Name' })).toBeTruthy();
    expect(container.querySelectorAll('tbody [data-ov-placeholder]')).toHaveLength(8);
    expect(screen.getByRole('status', { name: 'Loading Items' }).getAttribute('aria-busy')).toBe(
      'true',
    );
  });

  it('gives the placeholder rows the cells and the row class of real rows, so the table keeps its height', () => {
    const { container } = render(
      <DataTable<Item> label="Items" rows={[]} getRowKey={getRowKey} columns={columns} pending />,
    );
    const row = defined<Element>(
      container.querySelector('tbody [data-ov-placeholder]') ?? undefined,
      'placeholder row',
    );
    expect(row.tagName).toBe('TR');
    expect(row.children).toHaveLength(columns.length);
    expect(row.querySelectorAll('td > span')).toHaveLength(columns.length);
  });

  it('keeps the rows it has while loading: a refresh draws no placeholder', () => {
    const { container } = render(
      <DataTable<Item>
        label="Items"
        rows={items(3)}
        getRowKey={getRowKey}
        columns={columns}
        pending
      />,
    );
    expect(container.querySelector('[data-ov-placeholder]')).toBeNull();
    expect(names()).toEqual(['item-0', 'item-1', 'item-2']);
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('is not loading unless it is told so: no rows is an empty table', () => {
    const { container } = render(
      <DataTable<Item> label="Items" rows={[]} getRowKey={getRowKey} columns={columns} />,
    );
    expect(container.querySelector('[data-ov-placeholder]')).toBeNull();
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('draws a placeholder cell for the selection column and no bar in a column that only holds commands', () => {
    const hidden: ReadonlyArray<DataTableColumn<Item>> = [
      ...columns.slice(0, 1),
      {
        id: 'menu',
        header: 'Actions',
        hideHeader: true,
        fit: 'fixed',
        width: 40,
        cell: () => null,
      },
    ];
    const { container } = render(
      <DataTable<Item>
        label="Items"
        rows={[]}
        getRowKey={getRowKey}
        columns={hidden}
        selection={{ selected: new Set(), onToggle: () => undefined, label: (row) => row.name }}
        pending
      />,
    );
    const row = defined<HTMLElement>(
      container.querySelector<HTMLElement>('tbody [data-ov-placeholder]') ?? undefined,
      'placeholder row',
    );
    expect(row.children).toHaveLength(3);
    expect(row.children[0]?.getAttribute('data-ov-kind')).toBe('select');
    expect(row.children[0]?.children).toHaveLength(0);
    expect(row.children[1]?.children).toHaveLength(1);
    expect(row.children[2]?.children).toHaveLength(0);
  });
});

describe('rows that lead with a glyph', () => {
  it("is marked only when the table declares the tile, not by a column that leads with something (a 16 px glyph keeps the density's row)", () => {
    const { rerender } = render(
      <DataTable<Item> label="Items" rows={items(2)} getRowKey={getRowKey} columns={columns} />,
    );
    expect(screen.getByRole('region', { name: 'Items' }).hasAttribute('data-ov-glyph')).toBe(false);
    rerender(
      <DataTable<Item>
        label="Items"
        rows={items(2)}
        getRowKey={getRowKey}
        columns={columns}
        rowGlyph={20}
      />,
    );
    expect(screen.getByRole('region', { name: 'Items' }).getAttribute('data-ov-glyph')).toBe('20');
  });
});

describe('a held selection column', () => {
  const held = {
    selected: new Set(['k1']),
    label: (row: Item) => `Select ${row.name}`,
    onToggle: vi.fn(),
    disabledReason: 'The rows are being read again.',
    all: { state: 'mixed' as const, label: 'Select all', onToggle: vi.fn() },
  };

  it('shows what is selected, says aria-disabled, and answers no press and no key', () => {
    render(
      <DataTable<Item>
        label="Items"
        rows={items(3)}
        getRowKey={getRowKey}
        columns={columns}
        selection={held}
      />,
    );
    const boxes = screen.getAllByRole<HTMLInputElement>('checkbox');
    expect(boxes.every((box) => box.getAttribute('aria-disabled') === 'true')).toBe(true);
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'Select item-1' }).checked).toBe(
      true,
    );
    for (const box of boxes) {
      fireEvent.click(box);
    }

    expect(held.onToggle).not.toHaveBeenCalled();
    expect(held.all.onToggle).not.toHaveBeenCalled();
  });

  it('works as before when it is not held', () => {
    const onToggle = vi.fn();
    render(
      <DataTable<Item>
        label="Items"
        rows={items(3)}
        getRowKey={getRowKey}
        columns={columns}
        selection={{ ...held, disabledReason: undefined, onToggle }}
      />,
    );
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select item-2' }));
    expect(onToggle).toHaveBeenCalledOnce();
  });
});

describe('what a row says (rowCells)', () => {
  type Named = { readonly id: string };
  const said = (
    cells: ReadonlyArray<DataTableColumn<Named>>,
    textOf?: (column: string) => string | undefined,
  ) => {
    let trigger: Element | undefined;
    const menus = {
      rows: (_key: string | undefined, element: HTMLElement) => {
        trigger = element;
        return null;
      },
    };
    render(
      <MenuHost menus={menus}>
        <DataTable
          label="Named"
          rows={[{ id: 'web-1' }]}
          getRowKey={(row) => row.id}
          columns={cells}
          rowMenu="rows"
          rowMenuLabel={(row) => row.id}
        />
      </MenuHost>,
    );
    fireEvent.contextMenu(screen.getAllByRole('cell')[0]!, { button: 2 });
    return rowCells(trigger!, textOf).map(({ header, text }) => [header, text]);
  };

  it('keeps stacked parts apart, gives every tag, the date of an age and no command', () => {
    const tags = Array.from({ length: 11 }, (_, index) => ({ text: `t${index}` }));
    const at = Date.UTC(2026, 0, 2, 3, 4, 5);
    expect(
      said([
        {
          id: 'name',
          header: 'Name',
          fit: 'id',
          cell: (row) => (
            <div>
              <span>{row.id}</span>
              <span>arn:1</span>
            </div>
          ),
        },
        {
          id: 'marked',
          header: 'Marked',
          fit: 'flex',
          cell: () => (
            <span>
              we<mark>b</mark>
            </span>
          ),
        },
        {
          id: 'tags',
          header: 'Tags',
          fit: 'flex',
          cell: () => <CellView cell={{ kind: 'tags', items: tags }} />,
        },
        {
          id: 'age',
          header: 'Age',
          fit: 'fixed',
          width: 60,
          cell: () => <CellView cell={{ kind: 'age', at }} />,
        },
        {
          id: 'commands',
          header: 'Commands',
          fit: 'fixed',
          width: 80,
          cell: () => <button type="button">Connect</button>,
        },
      ]),
    ).toEqual([
      ['Name', 'web-1\narn:1'],
      ['Marked', 'web'],
      [
        'Tags',
        `${tags
          .slice(0, 8)
          .map((tag) => tag.text)
          .join(', ')}, t8, t9, t10`,
      ],
      ['Age', '2026-01-02 03:04 UTC'],
    ]);
  });

  it('asks a column for its own words first, by the column and not by its header, and offers a name that is drawn as a button', () => {
    const at = Date.UTC(2026, 0, 2, 3, 4, 5);
    expect(
      said(
        [
          {
            id: 'name',
            header: 'Name',
            fit: 'id',
            cell: (row) => <button type="button">{row.id}</button>,
          },
          { id: 'spec', header: 'Ready', fit: 'flex', cell: () => 'drawn' },
          { id: 'status', header: 'Ready', fit: 'flex', cell: () => 'other' },
          {
            id: 'age',
            header: 'Age',
            fit: 'fixed',
            width: 60,
            cell: () => <CellView cell={{ kind: 'age', at }} />,
          },
        ],
        (column) => ({ name: 'web-1', status: 'own words', age: '3d' })[column],
      ),
    ).toEqual([
      ['Name', 'web-1'],
      ['Ready', 'drawn'],
      ['Ready', 'own words'],
      ['Age', '2026-01-02 03:04 UTC'],
    ]);
  });
});

describe('the row menu button', () => {
  const resolver = vi.fn((key: string | undefined): MenuAction[] | null =>
    key === undefined
      ? null
      : [{ kind: 'action', id: 'open', label: `Open ${key}`, onSelect: () => undefined }],
  );
  const table = (rowCount: number) => (
    <MenuHost menus={{ rows: resolver }}>
      <DataTable
        label="Items"
        rows={items(rowCount)}
        getRowKey={getRowKey}
        columns={columns}
        rowMenu="rows"
        rowMenuLabel={(row) => `Actions for ${row.name}`}
      />
    </MenuHost>
  );

  afterEach(() => {
    resolver.mockClear();
  });

  it('ends each row in one button that opens the menu of that row, by pointer and by keyboard', async () => {
    const user = userEvent.setup();
    render(table(3));
    const button = screen.getByRole('button', { name: 'Actions for item-1' });
    expect(within(bodyRow(1)).getAllByRole('button')).toEqual([button]);
    expect(button.getAttribute('aria-haspopup')).toBe('menu');
    // WebKit leaves a button out of the Tab order unless it says it is in it.
    expect(resolver).not.toHaveBeenCalled();
    await user.click(button);
    expect(screen.getByRole('menuitem', { name: 'Open k1' })).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(document.activeElement).toBe(button);
    await user.keyboard('{Enter}');
    expect(screen.getByRole('menuitem', { name: 'Open k1' })).toBe(document.activeElement);
  });

  it('keeps its column in a table with no rows yet, and draws none without a label', () => {
    const { rerender } = render(table(3));
    expect(
      screen
        .getAllByRole('columnheader')
        .map((header) => header.textContent || header.getAttribute('aria-label'))
        .at(-1),
    ).toBe('Actions');
    rerender(
      <DataTable
        label="Items"
        rows={[]}
        pending
        getRowKey={getRowKey}
        columns={columns}
        rowMenu="rows"
        rowMenuLabel={(row) => row.name}
      />,
    );
    expect(screen.getAllByRole('columnheader')).toHaveLength(columns.length + 1);
    rerender(
      <DataTable
        label="Items"
        rows={items(3)}
        getRowKey={getRowKey}
        columns={columns}
        rowMenu="rows"
      />,
    );
    expect(screen.queryByRole('button', { name: /^Actions/ })).toBeNull();
    expect(screen.getAllByRole('columnheader')).toHaveLength(columns.length);
  });

  it('stands with the commands that end a row, so that both stay at the end edge', () => {
    VIEWPORT.width = 300;
    const open: DataTableColumn<Item> = {
      id: 'open',
      header: 'Open',
      hideHeader: true,
      fit: 'fixed',
      width: 80,
      cell: () => <button type="button">Open</button>,
    };
    render(
      <DataTable
        label="Items"
        rows={items(1)}
        getRowKey={getRowKey}
        columns={[...columns, open]}
        rowMenu="rows"
        rowMenuLabel={(row) => `Actions for ${row.name}`}
      />,
    );
    const cell = screen.getByRole('button', { name: 'Open' }).closest('td')!;
    expect(cell.getAttribute('data-ov-pin')).toBe('end');
    expect(within(cell).getByRole('button', { name: 'Actions for item-0' })).toBeTruthy();
    expect(screen.getAllByRole('columnheader')).toHaveLength(columns.length + 1);
  });

  it('says what each column of a row says, without the selection, the menu or a missing value', () => {
    const extra: Array<DataTableColumn<Item>> = [
      {
        id: 'none',
        header: 'Node',
        fit: 'fixed',
        width: 80,
        cell: () => (
          <span role="img" aria-label="Not scheduled">
            —
          </span>
        ),
      },
    ];
    let trigger: HTMLElement | undefined;
    render(
      <MenuHost
        menus={{
          rows: (_key, element) => {
            trigger = element;
            return null;
          },
        }}
      >
        <DataTable
          label="Items"
          rows={items(2)}
          getRowKey={getRowKey}
          columns={[...columns, ...extra]}
          rowMenu="rows"
          rowMenuLabel={(row) => `Actions for ${row.name}`}
        />
      </MenuHost>,
    );
    fireEvent.contextMenu(cellOf(bodyRow(1), 0), { button: 2 });
    expect(rowCells(trigger!).map(({ header }) => header)).not.toContain('Node');
    expect(rowCells(trigger!)[0]).toEqual({
      header: columns[0]!.header,
      text: cellOf(bodyRow(1), 0).textContent,
    });
  });
});

describe('DataTable, stem and pending rows', () => {
  const columns = [
    {
      id: 'name',
      header: 'Name',
      fit: 'flex' as const,
      stem: 'omni-',
      cell: (row: string) => <MiddleEllipsis>{row}</MiddleEllipsis>,
    },
  ];

  it('draws as many placeholder rows as it is told', () => {
    const { container } = render(
      <DataTable
        label="T"
        rows={[]}
        getRowKey={(row) => row}
        columns={columns}
        pending
        pendingRows={3}
      />,
    );
    expect(container.querySelectorAll('[data-ov-placeholder]')).toHaveLength(3);
  });

  it('parts a stemmed name into stem and rest, and leaves a name without the stem alone', () => {
    const { container } = render(
      <DataTable
        label="T"
        rows={['omni-grafana', 'other']}
        getRowKey={(row) => row}
        columns={columns}
      />,
    );
    const stems = [...container.querySelectorAll('[data-ov-shape="stem"]')];
    expect(stems.map((node) => node.textContent)).toEqual(['omni-grafana']);
    expect(stems[0]?.querySelector('[data-ov-text="omni-"]')).not.toBeNull();
  });
});

describe('DataTable, a stem name in a cell', () => {
  it('keeps the line it was given, which is its clip box: the cell rule for a span passes it over', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'DataTable.module.css'), 'utf8');
    const guarded = cssRules(css).filter(
      (rule) => rule.declarations['line-height'] === '1' && rule.selector.includes('span'),
    );
    expect(guarded).not.toHaveLength(0);
    for (const rule of guarded) {
      expect(rule.selector).toContain('[data-ov-stem]');
    }
  });
});
