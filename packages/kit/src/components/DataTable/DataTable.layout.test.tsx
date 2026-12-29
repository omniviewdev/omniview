// The table draws the columns its layout names (T-17, MNR-T10) and takes a width the person gave a column as that column's width. jsdom has no
// layout: the region's size is stubbed, and the text is measured with the estimate the table uses before it has a font (7 px a character), so
// what is asserted is which columns are drawn, in what order, and the widths the plan hands the `<col>`s.
import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn, DataTableLayout, DataTableProps } from './types';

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

type Item = {
  readonly key: string;
  readonly name: string;
  readonly group: string;
  readonly count: number;
};
const items = (count: number): Item[] =>
  Array.from({ length: count }, (_, index) => ({
    key: `k${index}`,
    name: `item-${index}`,
    group: `group-${index % 7}`,
    count: index % 11,
  }));
const getRowKey = (row: Item) => row.key;

// The text of `group` is read by the fit alone: a read of it is a measure of the column.
let measured = 0;
const name: DataTableColumn<Item> = {
  id: 'name',
  header: 'Name',
  fit: 'id',
  lead: 36,
  cell: (row) => row.name,
  text: (row) => row.name,
  sortKey: (row) => row.name,
};
const group: DataTableColumn<Item> = {
  id: 'group',
  header: 'Group',
  fit: 'flex',
  cell: (row) => row.group,
  text: (row) => {
    measured += 1;
    return row.group;
  },
  sortKey: (row) => row.group,
};
const owner: DataTableColumn<Item> = {
  id: 'owner',
  header: 'Owner of the work',
  fit: 'flex',
  cell: () => 'me',
  text: () => 'me',
};
const count: DataTableColumn<Item> = {
  id: 'count',
  header: 'Count',
  fit: 'fixed',
  width: 72,
  align: 'end',
  cell: (row) => String(row.count),
  sortKey: (row) => row.count,
  sortKind: 'number',
};
const zone: DataTableColumn<Item> = {
  id: 'zone',
  header: 'Zone',
  fit: 'flex',
  defaultHidden: true,
  cell: () => 'zone-a',
  text: () => 'zone-a',
};
const note: DataTableColumn<Item> = {
  id: 'note',
  header: 'Note',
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
  cell: (row) => <button type="button">{`Open ${row.name}`}</button>,
};
const columns: ReadonlyArray<DataTableColumn<Item>> = [
  name,
  group,
  owner,
  count,
  zone,
  note,
  actions,
];
const ALL = columns.map((entry) => entry.id);

const defined = <T,>(value: T | undefined, what: string): T => {
  if (value === undefined) {
    throw new Error(`no ${what}`);
  }

  return value;
};

const headers = () => screen.getAllByRole('columnheader').map((header) => header.textContent);
const firstRow = (): HTMLElement => defined(screen.getAllByRole('row')[1], 'row in view');
const firstRowCells = () =>
  within(firstRow())
    .getAllByRole('cell')
    .map((cell) => cell.textContent);
const widths = () =>
  [...screen.getByRole('table').querySelectorAll('col')].map((col) =>
    Number(/--_width:\s*(\d+)px/.exec(col.getAttribute('style') ?? '')?.[1]),
  );
const table = (
  layout: DataTableLayout | undefined,
  more: Partial<DataTableProps<Item>> = {},
  list: ReadonlyArray<DataTableColumn<Item>> = columns,
) => (
  <DataTable
    label="Items"
    rows={items(20)}
    getRowKey={getRowKey}
    columns={list}
    layout={layout}
    {...more}
  />
);

it('corrects an obsolete slot width and leading pins before paint', () => {
  const view = render(table(undefined, { rows: items(2) }));
  const expected = widths();
  view.unmount();
  render(
    table(undefined, {
      rows: items(2),
      initialFit: { width: 120, fontFamily: 'sans-serif', fontSize: 13 },
    }),
  );
  expect(widths()).toEqual(expected);
  expect(screen.getAllByRole('columnheader')[0]?.getAttribute('data-ov-pin')).toBe('0');
});

describe('which columns are drawn', () => {
  it('are the declared ones when there is no layout, a column that is hidden by default excepted', () => {
    render(table(undefined));
    expect(headers()).toEqual(['Name', 'Group', 'Owner of the work', 'Count', 'Note', 'Actions']);
    expect(firstRowCells()).toEqual(['item-0', 'group-0', 'me', '0', 'ok', 'Open item-0']);
  });

  it('are the columns the layout shows, a hidden one drawn nowhere: not in the header, not in a row, not in the plan', () => {
    render(table({ order: ALL, hidden: ['owner', 'count', 'zone'] }));
    expect(headers()).toEqual(['Name', 'Group', 'Note', 'Actions']);
    expect(firstRowCells()).toEqual(['item-0', 'group-0', 'ok', 'Open item-0']);
    expect(screen.getByRole('table').querySelectorAll('col')).toHaveLength(4);
  });

  it('follow the order of the layout, the identity first and the commands last whatever it says', () => {
    render(table({ order: ['actions', 'note', 'count', 'name', 'zone', 'owner', 'group'] }));
    expect(headers()).toEqual([
      'Name',
      'Note',
      'Count',
      'Zone',
      'Owner of the work',
      'Group',
      'Actions',
    ]);
    expect(firstRowCells()).toEqual([
      'item-0',
      'ok',
      '0',
      'zone-a',
      'me',
      'group-0',
      'Open item-0',
    ]);
  });

  it('keep the selection column in front of them', () => {
    render(
      table(
        { order: ALL, hidden: ['group', 'zone'] },
        {
          selection: {
            selected: new Set(),
            label: (row) => `Select ${row.name}`,
            onToggle: () => undefined,
          },
        },
      ),
    );
    // The selection header has no drawn word, only its name.
    expect(headers()).toEqual([
      'Selection',
      'Name',
      'Owner of the work',
      'Count',
      'Note',
      'Actions',
    ]);
    expect(
      within(firstRow()).getAllByRole('cell')[0]?.querySelector('input[type="checkbox"]'),
    ).not.toBeNull();
    expect(screen.getByRole('table').querySelectorAll('col')).toHaveLength(6);
  });

  it('show a column the person showed, a default-hidden one included', () => {
    const { rerender } = render(
      table({ order: ['name', 'group', 'owner', 'count', 'note', 'actions'] }),
    );
    expect(headers()).not.toContain('Zone');
    rerender(table({ order: ALL, hidden: [] }));
    expect(headers()).toEqual([
      'Name',
      'Group',
      'Owner of the work',
      'Count',
      'Zone',
      'Note',
      'Actions',
    ]);
  });

  it('leave a column a plugin added after the layout was saved as its declaration says: hidden by default stays hidden, shown by default joins in its declared place', () => {
    const added: DataTableColumn<Item> = {
      id: 'region',
      header: 'Region',
      fit: 'flex',
      cell: () => 'north',
      text: () => 'north',
    };
    const hiddenByDefault: DataTableColumn<Item> = {
      id: 'rack',
      header: 'Rack',
      fit: 'flex',
      defaultHidden: true,
      cell: () => 'r1',
      text: () => 'r1',
    };
    // `region` is declared after `group`, `rack` after `count`; the person saved their choice before the plugin declared either, and put `count` first.
    const list = [name, group, added, owner, count, hiddenByDefault, note, actions];
    render(
      table(
        { order: ['name', 'count', 'group', 'owner', 'note', 'actions'], hidden: ['owner'] },
        {},
        list,
      ),
    );
    expect(headers()).toEqual(['Name', 'Count', 'Group', 'Region', 'Note', 'Actions']);
    expect(firstRowCells()).toEqual(['item-0', '0', 'group-0', 'north', 'ok', 'Open item-0']);
  });

  it('are the same at the first render as at a later one: the layout is applied before anything is drawn, not after an effect (T-17)', () => {
    const layout: DataTableLayout = { order: ALL, hidden: ['count', 'owner', 'zone'] };
    const first = render(table(layout));
    const atMount = [headers(), firstRowCells()];
    expect(atMount[0]).toEqual(['Name', 'Group', 'Note', 'Actions']);
    first.unmount();
    const { rerender } = render(table(undefined));
    rerender(table(layout));
    expect([headers(), firstRowCells()]).toEqual(atMount);
  });
});

describe('the widths the person gave', () => {
  // Name, Group, Count, Note and Actions in 1117 px; Name takes what the others leave.
  const base = (given: Record<string, number>): DataTableLayout => ({
    order: ALL,
    hidden: ['owner', 'zone'],
    widths: given,
  });

  it('are the widths of their columns, and the columns that have none share the rest of the room', () => {
    render(table(base({ group: 300 })));
    expect(widths()).toEqual([1117 - 300 - 72 - 80 - 40, 300, 72, 80, 40]);
  });

  it('are never under the floor of the column: 160 px for the identity, 72 for a text column and what its header needs, what a fixed column declares', () => {
    // With a width on every column but the commands, no column is left to share the room: the floors, the declared 40, and the last column the person sized takes the rest, so that the table still fills its container.
    render(
      table(base({ name: 50, group: 10, count: 20, note: 10 }), { onSortChange: () => undefined }),
    );
    expect(widths()).toEqual([160, 72, 72, 1117 - 160 - 72 - 72 - 40, 40]);
  });

  it('are never under what the header of the column needs, where that is more than the floor', () => {
    render(table({ order: ALL, hidden: ['zone'], widths: { owner: 10 } }));
    // "Owner of the work" is 17 characters at 7 px between two insets of 10 px.
    expect(widths()[2]).toBe(17 * 7 + 10 + 10);
  });

  it('may make a fixed column wider than it declares', () => {
    render(table(base({ note: 140, count: 100 })));
    const drawn = widths();
    expect(drawn.slice(2)).toEqual([100, 140, 40]);
    expect(drawn.reduce((sum, width) => sum + width, 0)).toBe(1117);
  });

  it('are ignored for a column that cannot be resized, for the commands column and for an id that is no column of the table', () => {
    const list = [name, { ...group, resizable: false }, count, note, actions] as const;
    const order = list.map((entry) => entry.id);
    const without = render(table({ order }, {}, list));
    const plain = widths();
    without.unmount();
    render(table({ order, widths: { group: 300, actions: 300, ghost: 300 } }, {}, list));
    expect(widths()).toEqual(plain);
    expect(plain[4]).toBe(40);
  });

  it('are ignored when they are not a width the table can use: not a number, not finite, not above zero', () => {
    const plain = render(table(base({})));
    const expected = widths();
    plain.unmount();
    render(table(base({ group: Number.NaN, count: Number.POSITIVE_INFINITY, note: -40, name: 0 })));
    expect(widths()).toEqual(expected);
  });

  it('leave the identity the identity: with a width of its own it is still the pinned column', () => {
    render(table(base({ name: 300 })));
    expect(widths()[0]).toBe(300);
    const drawn = screen.getAllByRole('columnheader');
    expect(drawn[0]?.getAttribute('data-ov-pin')).toBe('0');
    expect(drawn.slice(1).some((header) => header.hasAttribute('data-ov-pin'))).toBe(false);
  });

  it('are not measured: the text of a column that has a width of its own is read for no sample', () => {
    measured = 0;
    render(table(base({ group: 200 })));
    expect(widths()[1]).toBe(200);
    expect(measured).toBe(0);
    render(table(base({})));
    expect(measured).toBeGreaterThan(0);
  });
});
