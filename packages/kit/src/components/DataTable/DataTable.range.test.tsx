// Shift takes a range of the rows as they are shown: from the last box used to the one now used.
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn, DataTableProps, DataTableSort } from './types';

afterEach(cleanup);
Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });

type Item = { readonly name: string; readonly kids?: readonly Item[] };
const items = (...names: string[]): readonly Item[] => names.map((name) => ({ name }));
const ROWS = items('delta', 'alpha', 'echo', 'charlie', 'bravo');
const columns: ReadonlyArray<DataTableColumn<Item>> = [{ id: 'name', header: 'Name', fit: 'id', cell: (row) => <a href={`#${row.name}`}>{row.name}</a>, text: (row) => row.name, sortKey: (row) => row.name }];
const getRowKey = (row: Item) => row.name;

type Extra = Partial<Pick<DataTableProps<Item>, 'nest' | 'onRowActivate'>> & { readonly rows?: readonly Item[]; readonly range?: boolean; readonly disabled?: string };

function Harness({ rows = ROWS, range = true, disabled, ...extra }: Extra) {
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [sort] = useState<DataTableSort>({ column: 'name', direction: 'ascending' });
  const put = (names: readonly string[], on: boolean) => {
    setSelected((before) => {
      const next = new Set(before);
      for (const name of names) {
        next[on ? 'add' : 'delete'](name);
      }

      return next;
    });
  };

  return (
    <DataTable label="Items" rows={rows} getRowKey={getRowKey} columns={columns} sort={sort} onSortChange={() => undefined} {...extra} selection={{
      selected,
      disabledReason: disabled,
      label: (row) => `Select ${row.name}`,
      onToggle: (row) => {
        put([row.name], !selected.has(row.name));
      },
      onRange: range ? (some, on) => {
        put(some.map(getRowKey), on);
      } : undefined,
    }} />
  );
}

const box = (name: string) => screen.getByRole<HTMLInputElement>('checkbox', { name: `Select ${name}` });
const checked = () => screen.getAllByRole<HTMLInputElement>('checkbox').filter((one) => one.checked).map((one) => one.getAttribute('aria-label')!.slice('Select '.length));
const shiftClick = (element: Element) => fireEvent.click(element, { shiftKey: true });
const focused = () => document.activeElement?.getAttribute('aria-label');

describe('a range of rows', () => {
  it('is taken with Shift from the last box used to this one, in the order shown', () => {
    render(<Harness />);
    fireEvent.click(box('bravo'));
    shiftClick(box('delta'));
    expect(checked()).toEqual(['bravo', 'charlie', 'delta']);
  });

  it('is taken back where the box that ends it is checked', () => {
    render(<Harness />);
    fireEvent.click(box('alpha'));
    shiftClick(box('echo'));
    shiftClick(box('charlie'));
    expect(checked()).toEqual(['alpha', 'bravo']);
  });

  it('holds only rows that are shown', () => {
    const view = render(<Harness />);
    fireEvent.click(box('alpha'));
    view.rerender(<Harness rows={items('delta', 'alpha', 'charlie')} />);
    shiftClick(box('delta'));
    view.rerender(<Harness />);
    expect(checked()).toEqual(['alpha', 'charlie', 'delta']);
  });

  it('starts anew where the last box used is not shown', () => {
    const view = render(<Harness />);
    fireEvent.click(box('alpha'));
    view.rerender(<Harness rows={items('delta', 'bravo', 'charlie')} />);
    shiftClick(box('delta'));
    expect(checked()).toEqual(['delta']);
  });

  it('holds the rows under an open row, and none under a closed one', () => {
    const rows: readonly Item[] = [{ name: 'a', kids: items('a-1') }, { name: 'b', kids: items('b-1') }, { name: 'c' }];
    render(<Harness rows={rows} nest={{ children: (row) => row.kids, open: new Set(['a']), onOpenChange: () => undefined }} />);
    fireEvent.click(box('a'));
    shiftClick(box('c'));
    expect(checked()).toEqual(['a', 'a-1', 'b', 'c']);
  });

  it('is one box where the table is given no way to take more', () => {
    render(<Harness range={false} />);
    fireEvent.click(box('alpha'));
    shiftClick(box('delta'));
    expect(checked()).toEqual(['alpha', 'delta']);
  });

  it('is taken by a Shift press beside the box, which opens nothing; a Shift press on the row still opens it', () => {
    const opened = vi.fn();
    render(<Harness onRowActivate={opened} />);
    fireEvent.click(box('alpha'));
    shiftClick(box('charlie').closest('td')!);
    expect(checked()).toEqual(['alpha', 'bravo', 'charlie']);
    expect(opened).not.toHaveBeenCalled();
    shiftClick(screen.getByRole('link', { name: 'delta' }).closest('td')!);
    expect(opened).toHaveBeenCalledOnce();
  });

  it('grows and shrinks with Shift and an arrow, and the focus goes along', async () => {
    render(<Harness />);
    box('bravo').focus();
    await userEvent.keyboard('{Shift>}{ArrowDown}{ArrowDown}{/Shift}');
    expect(checked()).toEqual(['bravo', 'charlie', 'delta']);
    expect(focused()).toBe('Select delta');
    await userEvent.keyboard('{Shift>}{ArrowUp}{/Shift}');
    expect(checked()).toEqual(['bravo', 'charlie']);
    await userEvent.keyboard('{Shift>}{ArrowUp}{ArrowUp}{/Shift}');
    expect(checked()).toEqual(['alpha', 'bravo']);
    expect(focused()).toBe('Select alpha');
  });

  it('begins at the row in hand, not where a box was used before the arrows left it', async () => {
    render(<Harness />);
    await userEvent.click(box('alpha'));
    box('alpha').focus();
    await userEvent.keyboard('{ArrowDown}{ArrowDown}{Shift>}{ArrowDown}{/Shift}');
    expect(checked()).toEqual(['alpha', 'charlie', 'delta']);
  });

  it('is taken with Shift and Space', async () => {
    render(<Harness />);
    await userEvent.click(box('alpha'));
    box('charlie').focus();
    await userEvent.keyboard('{Shift>} {/Shift}');
    expect(checked()).toEqual(['alpha', 'bravo', 'charlie']);
  });

  it('is not taken while the selection cannot be used', async () => {
    render(<Harness disabled="Out of date." />);
    shiftClick(box('delta'));
    box('alpha').focus();
    await userEvent.keyboard('{Shift>}{ArrowDown}{/Shift}');
    expect(checked()).toEqual([]);
  });
});
