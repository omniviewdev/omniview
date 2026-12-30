// A column another than the page adds: its owner's mark in the header, the three pictures of a value there is none of, the still placeholder, and the table's word of which rows it draws.
import { act, fireEvent, render, screen } from '@testing-library/react';
import { StrictMode, useSyncExternalStore } from 'react';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { MissingValue, PendingValue, type MissingValueState } from '../MissingValue';
import { DataTable } from './DataTable';
import { MenuHost } from '../Menu';
import { rowCells } from './rowCells';
import type { DataTableColumn, DataTableProps } from './types';

const VIEWPORT = { height: 480, width: 1000 };
const isRegion = (element: Element) => element.getAttribute('role') === 'region';
beforeAll(() => {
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
  // jsdom has no canvas: the table measures text with its estimate of seven pixels a character.
  HTMLCanvasElement.prototype.getContext = () => null;
});

type Item = { readonly id: string; readonly name: string };
const items = (count: number): Item[] =>
  Array.from({ length: count }, (_, index) => ({
    id: `item-${String(index)}`,
    name: `item-${String(index)}`,
  }));
const getRowKey = (row: Item) => row.id;
const name: DataTableColumn<Item> = {
  id: 'name',
  header: 'Name',
  fit: 'id',
  cell: (row) => row.name,
  sortKey: (row) => row.name,
};
const mark = { icon: 'circle-dot', image: '/plugins/acme/icon.svg' } as const;

const widths = (container: HTMLElement) =>
  [...container.querySelectorAll('col')].map((col) => col.style.getPropertyValue('--_width'));
const head = (label: string) => screen.getByRole('columnheader', { name: label });

describe("the header of another's column", () => {
  const pool = (width: number, header = 'Pool'): DataTableColumn<Item> => ({
    id: 'pool',
    header,
    fit: 'fixed',
    width,
    mark,
    note: 'from Acme',
    cell: () => 'general',
  });

  it('draws the mark before the word in a box of 16 px, and names itself by the word and whose it is, also in its tip', () => {
    render(
      <DataTable label="Items" rows={items(1)} getRowKey={getRowKey} columns={[name, pool(144)]} />,
    );
    const cell = head('Pool, from Acme');
    expect(cell.getAttribute('data-ov-tip')).toBe('Pool, from Acme');
    expect(cell.textContent).toBe('Pool');
    const icon = cell.querySelector('[data-ov-size="16"]')!;
    expect(icon.querySelector('img')?.getAttribute('src')).toBe(mark.image);
    expect(icon.getAttribute('aria-hidden')).toBe('true');
  });

  it('keeps the box of the mark when its image cannot be loaded, and no width changes', () => {
    const { container } = render(
      <DataTable label="Items" rows={items(1)} getRowKey={getRowKey} columns={[name, pool(144)]} />,
    );
    const before = widths(container);
    const cell = head('Pool, from Acme');
    fireEvent.error(cell.querySelector('img')!);
    expect(cell.querySelector('img')).toBeNull();
    expect(cell.querySelector('[data-ov-size="16"] svg')).not.toBeNull();
    expect(widths(container)).toEqual(before);
  });

  it('keeps the mark in a header that sorts, whose button is named by the word', () => {
    render(
      <DataTable
        label="Items"
        rows={items(1)}
        getRowKey={getRowKey}
        columns={[name, { ...pool(144), sortKey: () => 'general' }]}
        onSortChange={() => undefined}
      />,
    );
    const button = screen.getByRole('button', { name: 'Pool' });
    expect(button.querySelector('[data-ov-size="16"]')).not.toBeNull();
    expect(button.closest('th')?.getAttribute('aria-label')).toBe('Pool, from Acme');
  });

  it('is widened by its header before the first paint where the word and the mark do not fit, and by nothing else', () => {
    const long = 'A header of 24 units here';
    const { container } = render(
      <DataTable
        label="Items"
        rows={items(1)}
        getRowKey={getRowKey}
        columns={[name, pool(88, long), pool(144)].map((column, at) => ({
          ...column,
          id: `${column.id}-${String(at)}`,
        }))}
      />,
    );
    const [, wide, fits] = widths(container);
    // The word at seven pixels a character, the 20 px of the mark and its gap, the cell inset at one side and the edge inset at the other.
    // It is a column of words, so it takes its share of the room that is left as well.
    expect(Number.parseFloat(wide!)).toBeGreaterThanOrEqual(long.length * 7 + 20 + 10 + 10);
    expect(Number.parseFloat(fits!)).toBeGreaterThanOrEqual(144);
  });

  it('cuts the values of a marked column, which the host sizes, with the whole of a cut one in the tip, and no other fixed column', () => {
    render(
      <DataTable
        label="Items"
        rows={items(1)}
        getRowKey={getRowKey}
        columns={[
          name,
          pool(88),
          { id: 'plain', header: 'Plain', fit: 'fixed', width: 88, cell: () => 'ten' },
        ]}
      />,
    );
    const [, marked, plain] = screen.getAllByRole('cell');
    expect(marked!.getAttribute('data-ov-clip')).toBe('');
    expect(plain!.hasAttribute('data-ov-clip')).toBe(false);
  });

  it('says whose a column is to whoever reads its sort button too', () => {
    render(
      <DataTable
        label="Items"
        rows={items(1)}
        getRowKey={getRowKey}
        columns={[name, { ...pool(144), sortKey: () => 'general' }]}
        onSortChange={() => undefined}
      />,
    );
    expect(screen.getByRole('button', { name: 'Pool' }).getAttribute('aria-description')).toBe(
      'from Acme',
    );
  });

  it('takes no room for the mark of a header whose word is not drawn', () => {
    const { container } = render(
      <DataTable
        label="Items"
        rows={items(1)}
        getRowKey={getRowKey}
        columns={[
          name,
          { ...pool(28, 'A header of 24 units here'), hideHeader: true },
          { id: 'last', header: 'Last', fit: 'fixed', width: 60, cell: () => '' },
        ]}
      />,
    );
    expect(widths(container)[1]).toBe('28px');
  });

  it('leaves a fixed column with no mark at the width it declares, whatever its word', () => {
    const { container } = render(
      <DataTable
        label="Items"
        rows={items(1)}
        getRowKey={getRowKey}
        columns={[
          name,
          {
            id: 'plain',
            header: 'A header of 24 units here',
            fit: 'fixed',
            width: 88,
            cell: () => '',
          },
          { id: 'last', header: 'Last', fit: 'fixed', width: 60, cell: () => '' },
        ]}
        layout={{ widths: { name: 852 } }}
      />,
    );
    // There is no room to share.
    expect(widths(container)[1]).toBe('88px');
  });
});

type Cell = { readonly state: 'pending' | 'value' | MissingValueState };

/** A value of its own for each row, which its cell listens to: what a column that another adds does. */
function store() {
  const values = new Map<string, Cell>();
  const listeners = new Map<string, () => void>();
  const drawn = new Map<string, number>();
  function Value({ id }: { readonly id: string }) {
    const value = useSyncExternalStore(
      (changed) => {
        listeners.set(id, changed);
        return () => listeners.delete(id);
      },
      () => values.get(id),
    );
    drawn.set(id, (drawn.get(id) ?? 0) + 1);
    const state = value?.state ?? 'pending';
    return state === 'pending' ? (
      <PendingValue />
    ) : state === 'value' ? (
      <>general</>
    ) : (
      <MissingValue state={state} />
    );
  }

  const set = (id: string, state: Cell['state']) => {
    act(() => {
      values.set(id, { state });
      listeners.get(id)?.();
    });
  };

  return { Value, set, drawn };
}

describe('a cell that goes through its states', () => {
  it('draws one picture for each, changes no width, and draws no other cell', () => {
    const { Value, set, drawn } = store();
    const columns: ReadonlyArray<DataTableColumn<Item>> = [
      name,
      {
        id: 'pool',
        header: 'Pool',
        fit: 'fixed',
        width: 144,
        mark,
        cell: (row) => <Value id={row.id} />,
      },
    ];
    const { container } = render(
      <DataTable label="Items" rows={items(3)} getRowKey={getRowKey} columns={columns} />,
    );
    const cell = () => container.querySelector('tbody tr')!.lastElementChild!;
    const before = widths(container);
    const others = () => [drawn.get('item-1'), drawn.get('item-2')];
    const atFirst = others();

    expect(cell().querySelector('[role="img"]')?.getAttribute('aria-label')).toBe('Loading');
    expect(cell().querySelector('[data-ov-bar]')).not.toBeNull();
    for (const [state, label] of [
      ['value', undefined],
      ['none', 'Not applicable'],
      ['unknown', 'Not known'],
      ['refused', 'Not shared'],
      ['value', undefined],
    ] as const) {
      set('item-0', state);
      expect(cell().querySelector('[role="img"]')?.getAttribute('aria-label')).toBe(label);
      expect(cell().querySelectorAll('[data-ov-bar]')).toHaveLength(0);
      expect(widths(container)).toEqual(before);
    }

    expect(others()).toEqual(atFirst);
    expect(
      container.querySelectorAll('tbody tr')[0]!.querySelectorAll('*').length,
    ).toBeLessThanOrEqual(3);
  });

  it('draws none, not known and not shared apart: a dash, a question mark and a lock, each with a name and a reason', () => {
    const { container } = render(
      <>
        <MissingValue name="No pool" />
        <MissingValue state="unknown" reason="Resource history is off" />
        <MissingValue state="refused" />
      </>,
    );
    const [none, unknown, refused] = [...container.children];
    expect(none!.textContent).toBe('—');
    expect(screen.getByRole('img', { name: 'Not known: Resource history is off' })).toBe(unknown);
    expect(screen.getByRole('img', { name: 'Not shared' })).toBe(refused);
    expect([unknown!.textContent, refused!.textContent]).toEqual(['', '']);
    expect(unknown!.querySelector('svg')!.innerHTML).not.toBe(
      refused!.querySelector('svg')!.innerHTML,
    );
  });
});

describe('what a copy of a row says of them', () => {
  it('says not known and not shared, also of what is on its way, and leaves out what there is none of', () => {
    let trigger: Element | undefined;
    const menus = {
      rows: (_key: string | undefined, element: HTMLElement) => {
        trigger = element;
        return null;
      },
    };
    const column = (id: string, cell: DataTableColumn<Item>['cell']): DataTableColumn<Item> => ({
      id,
      header: id,
      fit: 'fixed',
      width: 80,
      cell,
    });
    render(
      <MenuHost menus={menus}>
        <DataTable
          label="Items"
          rows={items(1)}
          getRowKey={getRowKey}
          rowMenu="rows"
          rowMenuLabel={(row) => row.id}
          columns={[
            name,
            column('none', () => <MissingValue name="No pool" state="none" />),
            column('unknown', () => <MissingValue state="unknown" reason="History is off" />),
            column('refused', () => <MissingValue state="refused" />),
            column('pending', () => <PendingValue />),
            column('value', () => 'general'),
          ]}
        />
      </MenuHost>,
    );
    fireEvent.contextMenu(screen.getAllByRole('cell')[0]!, { button: 2 });
    expect(rowCells(trigger!).map(({ header, text }) => [header, text])).toEqual([
      ['Name', 'item-0'],
      ['unknown', 'Not known'],
      ['refused', 'Not shared'],
      ['pending', 'Not known'],
      ['value', 'general'],
    ]);
  });
});

describe('the rows the table says it draws', () => {
  const rows = items(500);
  const columns = [name];
  const draw = (
    told: (keys: readonly string[]) => void,
    more: Partial<DataTableProps<Item>> = {},
  ) => (
    <DataTable
      label="Items"
      rows={rows}
      getRowKey={getRowKey}
      columns={columns}
      onDrawnRows={told}
      {...more}
    />
  );
  const mounted = (container: HTMLElement) =>
    [...container.querySelectorAll('tbody tr[data-ov-index]')].map(
      (row) => `item-${row.getAttribute('data-ov-index')!}`,
    );

  it('are told as none when the table goes', async () => {
    const told = vi.fn<(keys: readonly string[]) => void>();
    const view = render(<StrictMode>{draw(told)}</StrictMode>);
    expect(told.mock.lastCall![0]).toEqual(mounted(view.container));
    expect(told.mock.lastCall![0]).not.toEqual([]);

    view.unmount();
    await Promise.resolve();

    expect(told.mock.lastCall![0]).toEqual([]);
  });

  it('are those of the table that replaces another at once, and not none', async () => {
    const told = vi.fn<(keys: readonly string[]) => void>();
    const view = render(<div key="one">{draw(told)}</div>);

    view.rerender(<div key="two">{draw(told)}</div>);
    await Promise.resolve();

    expect(told.mock.lastCall![0]).toEqual(mounted(view.container));
    expect(told.mock.lastCall![0]).not.toEqual([]);
  });

  it('are told once for the first window, and again only when the window of rows changes', () => {
    const told = vi.fn<(keys: readonly string[]) => void>();
    const view = render(draw(told));
    expect(told).toHaveBeenCalledTimes(1);
    expect(told.mock.calls[0]![0]).toEqual(mounted(view.container));
    expect(told.mock.calls[0]![0].length).toBeLessThan(60);

    // Nothing that leaves the window as it is says a word: a parent's render, a patch of a row, a selection, a width.
    view.rerender(draw(told));
    view.rerender(draw(told, { rows: [{ ...rows[0]!, name: 'renamed' }, ...rows.slice(1)] }));
    view.rerender(
      draw(told, {
        rows,
        selection: { selected: new Set(['item-1']), onToggle: () => undefined, label: getRowKey },
      }),
    );
    view.rerender(draw(told, { rows, layout: { order: ['name'], widths: { name: 300 } } }));
    expect(told).toHaveBeenCalledTimes(1);

    const region = view.getByRole('region');
    Object.defineProperty(region, 'scrollTop', { configurable: true, value: 24 * 200 });
    act(() => {
      fireEvent.scroll(region);
    });
    expect(told).toHaveBeenCalledTimes(2);
    expect(told.mock.calls[1]![0]).toEqual(mounted(view.container));
    expect(told.mock.calls[1]![0]).toContain('item-200');
    act(() => {
      fireEvent.scroll(region);
    });
    expect(told).toHaveBeenCalledTimes(2);
  });

  it('are told in the order they are drawn when the order changes, and once though React runs its effects twice', () => {
    const told = vi.fn<(keys: readonly string[]) => void>();
    const short = items(3);
    const view = render(<StrictMode>{draw(told, { rows: short })}</StrictMode>);
    expect(told.mock.calls).toEqual([[['item-0', 'item-1', 'item-2']]]);
    view.rerender(
      <StrictMode>
        {draw(told, { rows: short, sort: { column: 'name', direction: 'descending' } })}
      </StrictMode>,
    );
    expect(told.mock.calls.at(-1)).toEqual([['item-2', 'item-1', 'item-0']]);
    expect(told).toHaveBeenCalledTimes(2);
  });

  it('are none once the rows are gone, and nothing is said of a table that has drawn none', () => {
    const told = vi.fn<(keys: readonly string[]) => void>();
    const view = render(draw(told, { rows: [], pending: true }));
    expect(told).not.toHaveBeenCalled();
    view.rerender(draw(told, { rows: items(1) }));
    view.rerender(draw(told, { rows: [] }));
    expect(told.mock.calls).toEqual([[['item-0']], [[]]]);
  });

  it('leave out a line that stands for rows on their way', () => {
    const told = vi.fn<(keys: readonly string[]) => void>();
    render(
      draw(told, {
        rows: items(1),
        nest: {
          children: () => 'loading',
          open: new Set(['item-0']),
          onOpenChange: () => undefined,
        },
      }),
    );
    expect(told.mock.calls).toEqual([[['item-0']]]);
  });
});
