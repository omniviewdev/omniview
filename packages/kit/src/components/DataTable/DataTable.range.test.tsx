// Shift takes a range of the rows as they are shown: from the last box used to the one now used.
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn, DataTableProps } from './types';

afterEach(cleanup);
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});

type Item = { readonly name: string; readonly kids?: readonly Item[] };
const items = (...names: string[]): readonly Item[] => names.map((name) => ({ name }));
const ROWS = items('delta', 'alpha', 'echo', 'charlie', 'bravo');
const columns: ReadonlyArray<DataTableColumn<Item>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    cell: (row) => <a href={`#${row.name}`}>{row.name}</a>,
    text: (row) => row.name,
    sortKey: (row) => row.name,
  },
];
const getRowKey = (row: Item) => row.name;

type Extra = Partial<Pick<DataTableProps<Item>, 'nest' | 'onRowActivate' | 'sort'>> & {
  readonly rows?: readonly Item[];
  readonly range?: boolean;
  readonly disabled?: string;
  readonly view?: string;
  readonly unsorted?: boolean;
};

function Harness({
  rows = ROWS,
  range = true,
  disabled,
  view,
  sort = { column: 'name', direction: 'ascending' },
  unsorted,
  ...extra
}: Extra) {
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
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
    <>
      <button
        type="button"
        onClick={() => {
          put(['bravo'], false);
        }}
      >
        Untick bravo elsewhere
      </button>
      <DataTable
        label="Items"
        rows={rows}
        getRowKey={getRowKey}
        columns={columns}
        sort={unsorted === true ? undefined : sort}
        onSortChange={() => undefined}
        {...extra}
        selection={{
          selected,
          disabledReason: disabled,
          view,
          label: (row) => `Select ${row.name}`,
          onToggle: (row) => {
            put([row.name], !selected.has(row.name));
          },
          onRange: range
            ? (some, on) => {
                put(some.map(getRowKey), on);
              }
            : undefined,
        }}
      />
    </>
  );
}

const box = (name: string) =>
  screen.getByRole<HTMLInputElement>('checkbox', { name: `Select ${name}` });
const checked = () =>
  screen
    .getAllByRole<HTMLInputElement>('checkbox')
    .filter((one) => one.checked)
    .map((one) => one.getAttribute('aria-label')!.slice('Select '.length));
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
    const rows: readonly Item[] = [
      { name: 'a', kids: items('a-1') },
      { name: 'b', kids: items('b-1') },
      { name: 'c' },
    ];
    render(
      <Harness
        rows={rows}
        nest={{ children: (row) => row.kids, open: new Set(['a']), onOpenChange: () => undefined }}
      />,
    );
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

  it('is taken by a Shift press beside the box and one on the row, which open nothing', () => {
    const opened = vi.fn();
    render(<Harness onRowActivate={opened} />);
    fireEvent.click(box('alpha'));
    shiftClick(box('charlie').closest('td')!);
    expect(checked()).toEqual(['alpha', 'bravo', 'charlie']);
    expect(opened).not.toHaveBeenCalled();
    shiftClick(screen.getByRole('link', { name: 'delta' }).closest('td')!);
    expect(opened).not.toHaveBeenCalled();
    expect(checked()).toEqual(['alpha', 'bravo', 'charlie', 'delta']);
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

// In doubt one row, never a range: rows that the person did not see between the two presses are not theirs.
describe('where a range starts', () => {
  const press = (name: string) => {
    shiftClick(box(name));
    return checked();
  };

  it('is forgotten when its row has moved from between its neighbours, as a live update moves it', () => {
    const view = render(<Harness unsorted rows={items('a', 'b', 'c', 'd', 'e', 'f')} />);
    fireEvent.click(box('a'));
    view.rerender(<Harness unsorted rows={items('b', 'c', 'd', 'e', 'a', 'f')} />);
    expect(press('c')).toEqual(['c', 'a']);
    // The row pressed is where the next range starts.
    expect(press('e')).toEqual(['c', 'd', 'e', 'a']);
  });

  // Rows of one kind move together: the row beside the start says nothing of where the pair now stands.
  it('is forgotten when it has moved together with the row beside it', () => {
    const view = render(<Harness unsorted rows={items('a', 'b', 'c', 'd', 'e', 'f')} />);
    fireEvent.click(box('a'));
    view.rerender(<Harness unsorted rows={items('c', 'd', 'e', 'a', 'b', 'f')} />);
    expect(press('c')).toEqual(['c', 'a']);
  });

  it('takes one row where a row has come between it and the row pressed since it was taken', () => {
    const view = render(<Harness unsorted rows={items('a', 'b', 'c')} />);
    fireEvent.click(box('a'));
    view.rerender(<Harness unsorted rows={items('a', 'b', 'new', 'c')} />);
    expect(press('c')).toEqual(['a', 'c']);
  });

  it('is kept where every row from it to the row pressed stood between the two before', () => {
    const view = render(<Harness unsorted rows={items('a', 'b', 'c', 'd')} />);
    fireEvent.click(box('b'));
    view.rerender(<Harness unsorted rows={items('new', 'b', 'c', 'd')} />);
    expect(press('d')).toEqual(['b', 'c', 'd']);
  });

  it.each([
    ['another column', { column: 'age', direction: 'ascending' }],
    [
      'the same column the other way, which keeps both neighbours',
      { column: 'name', direction: 'descending' },
    ],
  ] as const)(
    'is forgotten when the rows are sorted by %s, also when the sort comes back',
    (_name, sort) => {
      const view = render(<Harness />);
      fireEvent.click(box('bravo'));
      view.rerender(<Harness sort={sort} />);
      view.rerender(<Harness />);
      expect(press('delta')).toEqual(['bravo', 'delta']);
    },
  );

  it('is forgotten when what chooses the rows changes', () => {
    const view = render(<Harness view="all" />);
    fireEvent.click(box('alpha'));
    view.rerender(<Harness view="search" />);
    view.rerender(<Harness view="all" />);
    expect(press('charlie')).toEqual(['alpha', 'charlie']);
  });

  it('is forgotten once it is no longer checked, also when it is checked again', () => {
    render(<Harness />);
    fireEvent.click(box('alpha'));
    fireEvent.click(box('bravo'));
    fireEvent.click(screen.getByRole('button', { name: 'Untick bravo elsewhere' }));
    expect(press('delta')).toEqual(['alpha', 'delta']);
  });

  it('is forgotten when the person unchecks it', () => {
    render(<Harness />);
    fireEvent.click(box('echo'));
    fireEvent.click(box('alpha'));
    fireEvent.click(box('alpha'));
    expect(press('charlie')).toEqual(['charlie', 'echo']);
  });

  it('gives a key step only the row in hand and the next, where the row in hand has moved since the last one', async () => {
    const view = render(<Harness unsorted rows={items('a', 'b', 'c', 'd', 'e', 'f')} />);
    box('a').focus();
    await userEvent.keyboard('{Shift>}{ArrowDown}{/Shift}');
    expect(checked()).toEqual(['a', 'b']);
    view.rerender(<Harness unsorted rows={items('a', 'c', 'd', 'e', 'b', 'f')} />);
    box('b').focus();
    await userEvent.keyboard('{Shift>}{ArrowDown}{/Shift}');
    expect(checked()).toEqual(['a', 'b', 'f']);
  });

  it('is the row in hand for the arrows once it has moved', async () => {
    const view = render(<Harness unsorted rows={items('a', 'b', 'c', 'd', 'e')} />);
    fireEvent.click(box('a'));
    view.rerender(<Harness unsorted rows={items('b', 'c', 'd', 'a', 'e')} />);
    box('c').focus();
    await userEvent.keyboard('{Shift>}{ArrowDown}{/Shift}');
    expect(checked()).toEqual(['c', 'd', 'a']);
  });
});
