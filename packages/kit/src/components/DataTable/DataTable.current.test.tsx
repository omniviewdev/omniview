import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn } from './types';

type Item = { readonly id: string };
const ROWS: readonly Item[] = Array.from({ length: 200 }, (_, index) => ({ id: `r${index}` }));
const drawn = vi.fn<(id: string) => void>();
const columns: ReadonlyArray<DataTableColumn<Item>> = [
  {
    id: 'id',
    header: 'Id',
    fit: 'id',
    cell: (row) => {
      drawn(row.id);
      return row.id;
    },
  },
];
const getRowKey = (row: Item) => row.id;
const table = (current: string | undefined, rows: readonly Item[] = ROWS.slice(0, 5)) => (
  <DataTable label="T" rows={rows} getRowKey={getRowKey} columns={columns} current={current} />
);
const rowOf = (id: string) => screen.getByText(id).closest('tr')!;

describe('the current row', () => {
  it('marks the whole row, without a checkbox column, and draws only the two rows concerned on a change', () => {
    const view = render(table('r1'));
    expect(rowOf('r1').getAttribute('aria-current')).toBe('true');
    expect(rowOf('r1').hasAttribute('data-ov-selected')).toBe(true);
    expect(screen.queryByRole('checkbox')).toBeNull();

    drawn.mockClear();
    view.rerender(table('r2'));
    expect(drawn.mock.calls.map(([id]) => id).sort()).toEqual(['r1', 'r2']);
    expect(rowOf('r1').hasAttribute('aria-current')).toBe(false);
    expect(rowOf('r2').getAttribute('aria-current')).toBe('true');
  });

  it('is still marked when the row comes back after it left the window', () => {
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(240);
    const view = render(table('r1', ROWS));
    const region = view.container.querySelector<HTMLElement>('[role="region"]')!;
    fireEvent.scroll(region, { target: { scrollTop: 3000 } });
    expect(screen.queryByText('r1')).toBeNull();
    fireEvent.scroll(region, { target: { scrollTop: 0 } });
    expect(rowOf('r1').getAttribute('aria-current')).toBe('true');
    vi.restoreAllMocks();
  });

  it('is the selected row of a tree grid', () => {
    render(
      <DataTable
        label="T"
        rows={ROWS.slice(0, 2)}
        getRowKey={getRowKey}
        columns={columns}
        current="r1"
        nest={{ children: () => undefined, open: new Set(), onOpenChange: () => undefined }}
      />,
    );
    expect(rowOf('r1').getAttribute('aria-selected')).toBe('true');
    expect(rowOf('r0').getAttribute('aria-selected')).toBe('false');
  });
});

describe('the current row and the Tab key', () => {
  const linked: ReadonlyArray<DataTableColumn<Item>> = [
    { id: 'id', header: 'Id', fit: 'id', cell: (row) => <a href={`#${row.id}`}>{row.id}</a> },
  ];
  const nest = {
    children: () => undefined,
    open: new Set<string>(),
    onOpenChange: () => undefined,
  };

  it.each([
    ['a control of a flat row', undefined, 'A'],
    ['a row of a tree grid', nest, 'TR'],
  ])('enters the table at %s, which is the current one', async (_, tree, tag) => {
    const focused = vi.fn();
    const shown = (current: string) => (
      <>
        <button type="button">Before</button>
        <DataTable
          label="T"
          rows={ROWS.slice(0, 5)}
          getRowKey={getRowKey}
          columns={linked}
          current={current}
          nest={tree}
          onRowFocus={(_row, key) => {
            focused(key);
          }}
        />
      </>
    );
    const view = render(shown('r1'));
    const enter = async () => {
      screen.getByRole('region', { name: 'T' }).focus();
      await userEvent.tab();
      return document.activeElement!;
    };
    expect((await enter()).closest('tr')).toBe(rowOf('r1'));
    expect(document.activeElement!.tagName).toBe(tag);
    expect(focused).toHaveBeenLastCalledWith('r1');

    // Another row was last focused, then another one became current from outside: Tab goes to the current one.
    screen.getByRole('button', { name: 'Before' }).focus();
    view.rerender(shown('r3'));
    await waitFor(async () => {
      expect((await enter()).closest('tr')).toBe(rowOf('r3'));
    });
  });
});
