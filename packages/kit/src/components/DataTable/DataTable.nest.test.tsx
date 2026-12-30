// A table that nests (`nest`): what is drawn, what the keys and the pointer do, where the focus and the scroll stay, and what a change costs.
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { MenuHost } from '../Menu';
import { DataTable } from './DataTable';
import type { DataTableColumn, DataTableProps, DataTableSort } from './types';

type Node = {
  readonly id: string;
  readonly rank?: number;
  readonly kids?: readonly Node[] | 'loading' | undefined;
};

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get: function get(this: HTMLElement) {
      return this.getAttribute('role') === 'region' ? 600 : 0;
    },
  });
  HTMLCanvasElement.prototype.getContext = () => null;
});
afterEach(cleanup);

const columns: ReadonlyArray<DataTableColumn<Node>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    cell: (row) => row.id,
    text: (row) => row.id,
    sortKey: (row) => row.id,
  },
  {
    id: 'rank',
    header: 'Rank',
    fit: 'fixed',
    width: 80,
    cell: (row) => row.rank ?? null,
    sortKey: (row) => row.rank,
    sortKind: 'number',
  },
];
const getRowKey = (row: Node) => row.id;
const children = (row: Node) => row.kids;

const tree = (): readonly Node[] => [
  {
    id: 'repo-b',
    kids: [{ id: 'flow-2', kids: [{ id: 'job-10' }, { id: 'job-9' }] }, { id: 'flow-1' }],
  },
  { id: 'repo-a', kids: [{ id: 'flow-3' }] },
];

type Handle = {
  rows: (rows: readonly Node[]) => void;
  open: (keys: readonly string[]) => void;
  sort: (sort: DataTableSort | undefined) => void;
};

function mount(
  initial: readonly Node[],
  opened: readonly string[] = [],
  extra: Partial<DataTableProps<Node>> = {},
) {
  const handle: Partial<Handle> = {};
  const changes = vi.fn();
  function Outline() {
    const [rows, setRows] = useState(initial);
    const [open, setOpen] = useState<ReadonlySet<string>>(new Set(opened));
    const [sort, setSort] = useState<DataTableSort | undefined>(extra.sort);
    Object.assign(handle, {
      rows: setRows,
      open: (keys: readonly string[]) => {
        setOpen(new Set(keys));
      },
      sort: setSort,
    });
    return (
      <DataTable
        label="Outline"
        getRowKey={getRowKey}
        columns={columns}
        {...extra}
        rows={rows}
        sort={sort}
        onSortChange={setSort}
        nest={{
          children,
          open,
          onOpenChange: (next) => {
            changes([...next].sort());
            setOpen(next);
          },
        }}
      />
    );
  }

  const view = render(<Outline />);
  const update = (run: () => void) => {
    act(run);
  };

  return { view, changes, update, handle: handle as Handle };
}

const bodyRows = () => [
  ...document.querySelectorAll<HTMLTableRowElement>('tbody tr[data-ov-nest]'),
];
const names = () => bodyRows().map((row) => row.cells[0]?.textContent);
const rowOf = (name: string) => bodyRows().find((row) => row.cells[0]?.textContent === name)!;
const key = (name: string) => {
  act(() => {
    fireEvent.keyDown(document.activeElement!, { key: name });
  });
};

const focused = () => (document.activeElement as HTMLTableRowElement).cells?.[0]?.textContent;
const focus = (name: string) => {
  act(() => {
    rowOf(name).focus();
  });
};

describe('a nested table', () => {
  it('is a treegrid whose rows say their level, place and state, with closed rows not drawn', () => {
    mount(tree(), ['repo-b']);

    expect(screen.getByRole('treegrid', { name: 'Outline' })).toBeTruthy();
    const said = bodyRows().map((row) => [
      row.cells[0]?.textContent,
      row.getAttribute('aria-level'),
      row.getAttribute('aria-posinset'),
      row.getAttribute('aria-setsize'),
      row.getAttribute('aria-expanded'),
    ]);
    expect(said).toEqual([
      ['repo-b', '1', '1', '2', 'true'],
      ['flow-2', '2', '1', '2', 'false'],
      ['flow-1', '2', '2', '2', null],
      ['repo-a', '1', '2', '2', 'false'],
    ]);
  });

  it('opens and closes by the chevron without activating the row', () => {
    const activate = vi.fn();
    const { changes } = mount(tree(), [], { onRowActivate: activate });

    fireEvent.click(rowOf('repo-b').querySelector('[data-ov-toggle]')!);

    expect(changes).toHaveBeenLastCalledWith(['repo-b']);
    expect(activate).not.toHaveBeenCalled();
    expect(names()).toEqual(['repo-b', 'flow-2', 'flow-1', 'repo-a']);
    fireEvent.doubleClick(rowOf('flow-1').cells[0]!);
    expect(activate).toHaveBeenCalledWith({ id: 'flow-1' }, expect.anything());
  });

  const linked: ReadonlyArray<DataTableColumn<Node>> = [
    columns[0]!,
    {
      id: 'go',
      header: 'Go',
      fit: 'fixed',
      width: 60,
      cell: (row) => <a href={`#${row.id}`} tabIndex={0}>{`go ${row.id}`}</a>,
    },
  ];

  it('takes Left, Right, Home and End as a tree does', () => {
    mount(tree(), [], { columns: linked });
    focus('repo-b');

    key('ArrowRight');
    expect(rowOf('repo-b').getAttribute('aria-expanded')).toBe('true');
    expect(focused()).toBe('repo-b');
    key('ArrowRight');
    expect(focused()).toBe('flow-2');
    key('ArrowDown');
    expect(focused()).toBe('flow-1');
    // A leaf has no child to go to, as in Tree.
    key('ArrowRight');
    expect(focused()).toBe('flow-1');
    key('ArrowLeft');
    expect(focused()).toBe('repo-b');
    key('ArrowLeft');
    expect(rowOf('repo-b').getAttribute('aria-expanded')).toBe('false');
    key('End');
    expect(focused()).toBe('repo-a');
    key('Home');
    expect(focused()).toBe('repo-b');
  });

  it('gives Tab the focused row and its own controls alone, and Left on a control returns to the row', () => {
    mount(tree(), ['repo-b'], { columns: linked });
    const stops = () =>
      [...document.querySelectorAll('tbody [tabindex="0"]')].map((element) =>
        element.tagName === 'TR' ? element.firstElementChild!.textContent : element.textContent,
      );
    expect(stops()).toEqual(['repo-b', 'go repo-b']);

    focus('flow-1');
    expect(stops()).toEqual(['flow-1', 'go flow-1']);
    act(() => {
      screen.getByRole('link', { name: 'go flow-1' }).focus();
    });
    key('ArrowLeft');

    expect(focused()).toBe('flow-1');
  });

  it('keeps the column on Up and Down from a control', () => {
    const list: ReadonlyArray<DataTableColumn<Node>> = [
      columns[0]!,
      {
        id: 'go',
        header: 'Go',
        fit: 'fixed',
        width: 60,
        cell: (row) => <a href={`#${row.id}`} tabIndex={0}>{`go ${row.id}`}</a>,
      },
    ];
    mount(tree(), [], { columns: list });
    act(() => {
      screen.getByRole('link', { name: 'go repo-b' }).focus();
    });

    key('ArrowDown');

    expect(document.activeElement?.textContent).toBe('go repo-a');
  });

  it('activates the focused row on Enter, and opens it where a click does nothing', () => {
    const activate = vi.fn();
    mount(tree(), [], { onRowActivate: activate });
    focus('repo-a');
    key('Enter');
    expect(activate).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'repo-a' }),
      expect.anything(),
    );
    cleanup();

    const { changes } = mount(tree());
    focus('repo-a');
    key('Enter');
    expect(changes).toHaveBeenLastCalledWith(['repo-a']);
  });

  it('opens a loading row at once with one placeholder line, and fills it when the children arrive', () => {
    const { update, handle, changes } = mount([{ id: 'repo', kids: 'loading' }, { id: 'zzz' }]);

    fireEvent.click(rowOf('repo').querySelector('[data-ov-toggle]')!);

    expect(changes).toHaveBeenLastCalledWith(['repo']);
    expect(rowOf('repo').getAttribute('aria-expanded')).toBe('true');
    expect(document.querySelectorAll('tbody tr[data-ov-loading]')).toHaveLength(1);
    expect(screen.getByRole('treegrid').getAttribute('aria-rowcount')).toBe('4');
    // Right on a loading row has nowhere to go.
    focus('repo');
    key('ArrowRight');
    expect(focused()).toBe('repo');

    update(() => {
      handle.rows([{ id: 'repo', kids: [{ id: 'flow' }] }, { id: 'zzz' }]);
    });

    expect(document.querySelectorAll('tbody tr[data-ov-loading]')).toHaveLength(0);
    expect(names()).toEqual(['repo', 'flow', 'zzz']);
  });

  it('closes a row that turns into a leaf, and ignores keys in `open` that no row has', () => {
    const { update, handle } = mount([{ id: 'repo', kids: [{ id: 'flow' }] }], ['repo', 'gone']);

    update(() => {
      handle.rows([{ id: 'repo' }]);
    });

    expect(names()).toEqual(['repo']);
    expect(rowOf('repo').getAttribute('aria-expanded')).toBeNull();
  });

  it('sorts each set of siblings by the same key, stably, with missing values last', () => {
    const rows: readonly Node[] = [
      {
        id: 'b',
        rank: 2,
        kids: [
          { id: 'b-none' },
          { id: 'b-9', rank: 9 },
          { id: 'b-1', rank: 1 },
          { id: 'b-1b', rank: 1 },
        ],
      },
      { id: 'a', rank: 1 },
    ];
    const { update, handle } = mount(rows, ['b']);
    update(() => {
      handle.sort({ column: 'rank', direction: 'ascending' });
    });
    expect(names().map(String)).toEqual(['a', 'b', 'b-1', 'b-1b', 'b-9', 'b-none']);
    update(() => {
      handle.sort({ column: 'rank', direction: 'descending' });
    });
    expect(names()).toEqual(['b', 'b-9', 'b-1', 'b-1b', 'b-none', 'a']);
    update(() => {
      handle.sort({ column: 'name', direction: 'ascending' });
    });
    expect(names()).toEqual(['a', 'b', 'b-1', 'b-1b', 'b-9', 'b-none']);
  });

  it('orders values no comparison can order as the flat table does, through new sorts and new values', () => {
    const pool = [3, Number.NaN, 1, 'a', 2, undefined, 0, 'b', null] as unknown as number[];
    const rowsAt = (step: number): readonly Node[] =>
      Array.from({ length: 12 }, (_, index) => ({
        id: `r${index}`,
        rank: pool[(index * 7 + Math.floor(step / 2) * (index % 3)) % pool.length]!,
      }));
    const drawn = (skip: number) =>
      [...document.querySelectorAll('tbody tr[data-ov-index]')]
        .slice(skip)
        .map((row) => row.querySelector('td')!.textContent);
    const run = (nest: boolean) => {
      const draw = (rows: readonly Node[], sort: DataTableSort) => (
        <DataTable
          label="Outline"
          rows={nest ? [{ id: 'group', kids: rows }] : rows}
          getRowKey={getRowKey}
          columns={columns}
          sort={sort}
          rowsAreImmutable
          {...(nest
            ? { nest: { children, open: new Set(['group']), onOpenChange: () => undefined } }
            : {})}
        />
      );
      let rows = rowsAt(0);
      const view = render(draw(rows, { column: 'name', direction: 'descending' }));
      const seen: Array<ReturnType<typeof drawn>> = [];
      for (let step = 1; step < 12; step++) {
        rows = step % 2 === 0 ? rowsAt(step) : rows;
        view.rerender(
          draw(rows, {
            column: step % 5 === 0 ? 'name' : 'rank',
            direction: step % 3 === 0 ? 'descending' : 'ascending',
          }),
        );
        seen.push(drawn(nest ? 1 : 0));
      }

      view.unmount();
      return seen;
    };

    expect(run(true)).toEqual(run(false));
  });

  it('reads sort keys only of the siblings that are opened or changed', () => {
    const read = vi.fn((row: Node) => row.id);
    const list: ReadonlyArray<DataTableColumn<Node>> = [{ ...columns[0]!, sortKey: read }];
    const group = (name: string): Node => ({
      id: name,
      kids: [{ id: `${name}-2` }, { id: `${name}-1` }],
    });
    const one = group('one');
    const two = group('two');
    const { update, handle } = mount([one, two], ['one'], {
      columns: list,
      rowsAreImmutable: true,
      sort: { column: 'name', direction: 'ascending' },
    });
    const readIds = () => read.mock.calls.map(([row]) => row.id).sort();

    read.mockClear();
    update(() => {
      handle.open(['one', 'two']);
    });
    expect(readIds()).toEqual(['two-1', 'two-2']);

    read.mockClear();
    const changed: Node = { id: 'two', kids: [(two.kids as Node[])[0]!, { id: 'two-1', rank: 5 }] };
    update(() => {
      handle.rows([one, changed]);
    });
    // The roots and the changed group, never the group that did not change.
    expect(readIds().filter((id) => id.startsWith('one-'))).toEqual([]);
    expect(names()).toEqual(['one', 'one-1', 'one-2', 'two', 'two-1', 'two-2']);
  });

  it('sends the focus of a row that goes to its parent', () => {
    const { update, handle } = mount(tree(), ['repo-b', 'flow-2']);
    focus('job-9');

    update(() => {
      handle.open([]);
    });

    expect(focused()).toBe('repo-b');
  });

  it('sends the focus of a removed row to its parent, not to the row in its place', () => {
    const { update, handle } = mount(tree(), ['repo-b']);
    focus('flow-2');

    update(() => {
      handle.rows([{ id: 'repo-b', kids: [{ id: 'flow-1' }] }, { id: 'repo-a' }]);
    });

    expect(focused()).toBe('repo-b');
  });

  it('keeps the rows in view where they are when rows above them are added or removed', () => {
    const leaf = (index: number): Node => ({ id: `n${index}` });
    const rows = Array.from({ length: 100 }, (_, index) => leaf(index));
    const { update, handle } = mount(rows);
    const region = screen.getByRole('region', { name: 'Outline' });
    let top = 0;
    Object.defineProperty(region, 'scrollTop', {
      configurable: true,
      get: () => top,
      set: (value: number) => {
        top = value;
      },
    });
    vi.useFakeTimers();
    act(() => {
      region.scrollTop = 24 * 10 + 5;
      fireEvent.scroll(region);
      vi.advanceTimersByTime(500);
    });
    vi.useRealTimers();

    update(() => {
      handle.rows([leaf(1000), leaf(1001), ...rows]);
    });
    expect(top).toBe(24 * 12 + 5);

    update(() => {
      handle.rows(rows.slice(3));
    });
    expect(top).toBe(24 * 7 + 5);
  });

  it('does not move when the row at the top of the view is closed over all the rows in view', () => {
    const rows: readonly Node[] = [
      ...Array.from({ length: 30 }, (_, index) => ({ id: `n${index}` })),
      { id: 'big', kids: Array.from({ length: 60 }, (_, index) => ({ id: `k${index}` })) },
      ...Array.from({ length: 30 }, (_, index) => ({ id: `m${index}` })),
    ];
    const { update, handle } = mount(rows, ['big']);
    const region = screen.getByRole('region', { name: 'Outline' });
    let top = 0;
    Object.defineProperty(region, 'scrollTop', {
      configurable: true,
      get: () => top,
      set: (value: number) => {
        top = value;
      },
    });
    vi.useFakeTimers();
    act(() => {
      region.scrollTop = 24 * 30;
      fireEvent.scroll(region);
      vi.advanceTimersByTime(500);
    });
    vi.useRealTimers();

    update(() => {
      handle.open([]);
    });

    expect(top).toBe(24 * 30);
  });

  const many = (count: number, rank: (index: number) => number): readonly Node[] => [
    {
      id: 'group',
      kids: Array.from({ length: count }, (_, index) => ({ id: `k${index}`, rank: rank(index) })),
    },
  ];
  /** A region that keeps a scroll position, as a browser does. */
  const scrollable = () => {
    const region = screen.getByRole('region', { name: 'Outline' });
    const at = { top: 0, writes: 0 };
    Object.defineProperty(region, 'scrollTop', {
      configurable: true,
      get: () => at.top,
      set: (value: number) => {
        at.top = value;
        at.writes += 1;
      },
    });
    const scroll = (top: number) => {
      vi.useFakeTimers();
      act(() => {
        at.top = top;
        fireEvent.scroll(region);
        vi.advanceTimersByTime(500);
      });
      vi.useRealTimers();
    };

    return { region, at, scroll };
  };

  it('stays where it is while a live sort shuffles the rows in view, and never goes to the parent', () => {
    const { update, handle } = mount(
      many(200, (index) => index),
      ['group'],
      { sort: { column: 'rank', direction: 'ascending' }, rowsAreImmutable: true },
    );
    const { at, scroll } = scrollable();
    scroll(24 * 50);

    update(() => {
      handle.rows(many(200, (index) => 1000 - index));
    });

    expect(at.top).toBe(24 * 50);
  });

  it('does not move for a focused row that is removed far from the view', () => {
    const { update, handle } = mount(
      many(200, (index) => index),
      ['group'],
    );
    const { at, scroll } = scrollable();
    focus('k2');
    scroll(24 * 150);

    update(() => {
      handle.rows([
        {
          id: 'group',
          kids: (many(200, (index) => index)[0]!.kids as Node[]).filter((row) => row.id !== 'k2'),
        },
      ]);
    });

    // One row above the view went: the rows in view are where they were.
    expect(at.top).toBe(24 * 149);
  });

  it.each([
    ['the wheel moves the view', (region: Element) => fireEvent.wheel(region)],
    [
      'a paging key moves the view',
      (region: Element) => fireEvent.keyDown(region, { key: 'PageDown' }),
    ],
    ['the view scrolls by itself', (region: Element) => fireEvent.scroll(region)],
    ['the scrollbar is held', (region: Element) => fireEvent.pointerDown(region)],
  ])('writes no scroll position while %s, and owes none afterwards', (_, move) => {
    const rows = many(200, (index) => index);
    const { update, handle } = mount(rows, ['group']);
    const { region, at, scroll } = scrollable();
    scroll(24 * 100);
    vi.useFakeTimers();
    act(() => {
      move(region);
    });
    const writes = at.writes;

    update(() => {
      handle.rows([{ id: 'new' }, ...rows]);
    });
    act(() => {
      fireEvent.pointerUp(region);
      vi.advanceTimersByTime(500);
    });

    expect([at.writes, at.top]).toEqual([writes, 24 * 100]);
    vi.useRealTimers();
  });

  it.each([
    ['is cancelled', (region: Element) => fireEvent.pointerCancel(region)],
    ['loses its capture', (region: Element) => fireEvent.lostPointerCapture(region)],
    ['ends in another window', () => fireEvent.blur(window)],
  ])('holds the view again once a press on the scrollbar whose release is lost %s', (_, end) => {
    const rows = many(200, (index) => index);
    const { update, handle } = mount(rows, ['group']);
    const { region, at, scroll } = scrollable();
    scroll(24 * 100);
    vi.useFakeTimers();
    act(() => {
      fireEvent.pointerDown(region);
      end(region);
      vi.advanceTimersByTime(500);
    });

    update(() => {
      handle.rows([{ id: 'new' }, ...rows]);
    });

    expect(at.top).toBe(24 * 101);
    vi.useRealTimers();
  });

  it('holds the first row in view when rows come in between all of them, in their order', () => {
    const groups = Array.from({ length: 100 }, (_, index): Node => ({
      id: `r${index}`,
      kids: [{ id: `r${index}-a` }, { id: `r${index}-b` }, { id: `r${index}-c` }],
    }));
    const { update, handle } = mount(groups);
    const { at, scroll } = scrollable();
    scroll(24 * 50);

    update(() => {
      handle.open(groups.map((row) => row.id));
    });

    expect(at.top).toBe(24 * 200);
  });

  it('does not follow the one row in view that a sort took far away', () => {
    const { update, handle } = mount(
      many(200, (index) => index),
      ['group'],
      { sort: { column: 'rank', direction: 'ascending' }, rowsAreImmutable: true },
    );
    const { at, scroll } = scrollable();
    scroll(24 * 50);

    // The row at the top of the view is `k49`: it alone stays, and goes to the end.
    update(() => {
      handle.rows([
        {
          id: 'group',
          kids: (many(200, (index) => index)[0]!.kids as Node[])
            .filter((_, index) => index === 49 || index < 40 || index > 90)
            .map((row) => (row.id === 'k49' ? { ...row, rank: 1000 } : row)),
        },
      ]);
    });

    expect(at.top).toBe(24 * 50);
  });

  it('gives the focus to the parent when the focused row is closed away from outside', () => {
    const leaves = (name: string, count: number) =>
      Array.from({ length: count }, (_, index): Node => ({ id: `${name}${index}` }));
    const { update, handle } = mount(
      [...leaves('a', 50), ...many(200, (index) => index), ...leaves('z', 200)],
      ['group'],
    );
    const { region, scroll } = scrollable();
    scroll(24 * 150);
    focus('k100');

    update(() => {
      handle.open([]);
    });
    scroll(region.scrollTop);

    expect(focused()).toBe('group');
  });

  it('forgets the place of a focus the person takes away', async () => {
    const rows = many(20, (index) => index);
    const { update, handle } = mount(rows, ['group']);
    focus('k2');
    await act(async () => {
      (document.activeElement as HTMLElement).blur();
    });

    update(() => {
      handle.rows([{ id: 'new' }, ...rows]);
    });

    expect(document.activeElement).toBe(document.body);
  });

  it('goes from the region to the person\u2019s row on Tab', () => {
    mount(
      many(200, (index) => index),
      ['group'],
    );
    const { region, scroll } = scrollable();
    focus('k2');
    scroll(24 * 150);

    expect(fireEvent.keyDown(region, { key: 'Tab' })).toBe(false);
    scroll(region.scrollTop);

    expect(focused()).toBe('k2');
  });

  it('parks the focus on the region when its row scrolls out, and the arrows go on from that row', () => {
    mount(
      many(200, (index) => index),
      ['group'],
    );
    const { region, scroll } = scrollable();
    focus('k2');

    scroll(24 * 150);
    expect(document.activeElement).toBe(region);

    key('ArrowDown');
    scroll(region.scrollTop);
    expect(focused()).toBe('k3');
  });

  it('parks the focus when a sort takes its row out of the window', () => {
    const { update, handle } = mount(
      many(200, (index) => index),
      ['group'],
      { sort: { column: 'rank', direction: 'ascending' } },
    );
    const { region } = scrollable();
    focus('k2');

    update(() => {
      handle.rows(many(200, (index) => (index === 2 ? 1000 : index)));
    });

    expect(document.activeElement).toBe(region);
  });

  it('draws data that holds itself, and does not open a row inside itself', () => {
    const a = { id: 'a', kids: [] as Node[] };
    a.kids.push({ id: 'b', kids: [a] });
    mount([a], ['a', 'b']);

    expect(names()).toEqual(['a', 'b', 'a']);
    expect(bodyRows()[2]!.getAttribute('aria-expanded')).toBeNull();
  });

  /** 100 groups of 50 rows, and two more groups above them: one closed, one whose rows are still on their way. */
  const outline = (late: Node['kids']): readonly Node[] => [
    { id: 'closed', kids: Array.from({ length: 300 }, (_, index) => ({ id: `c${index}` })) },
    { id: 'late', kids: late },
    ...Array.from({ length: 100 }, (_, group): Node => ({
      id: `g${group}`,
      kids: Array.from({ length: 50 }, (_, index) => ({ id: `g${group}-${index}` })),
    })),
  ];
  const firstInView = (top: number) =>
    bodyRows().find((row) => Number(row.getAttribute('data-ov-index')) === Math.floor(top / 24))
      ?.cells[0]?.textContent;
  const groupKeys = Array.from({ length: 100 }, (_, group) => `g${group}`);

  it.each([
    [
      'a group above the view opens',
      (handle: Handle) => {
        handle.open([...groupKeys, 'late', 'closed']);
      },
    ],
    [
      'the children of a group above the view arrive late',
      (handle: Handle) => {
        handle.rows(outline(Array.from({ length: 40 }, (_, index) => ({ id: `l${index}` }))));
      },
    ],
  ])('does not move the rows of 5,000 in view when %s', (_, change) => {
    const { update, handle } = mount(outline('loading'), [...groupKeys, 'late']);
    const { at, scroll } = scrollable();
    scroll(24 * 2500);
    const read = firstInView(at.top);
    expect(bodyRows().length).toBeLessThan(80);

    update(() => {
      change(handle);
    });
    scroll(at.top);

    expect(read).toMatch(/^g\d+-\d+$/);
    expect(firstInView(at.top)).toBe(read);
    expect(at.top).not.toBe(24 * 2500);
  });

  it('tells a reader where each mounted row stands in the whole, what is selected and what is loading', () => {
    mount(
      [
        { id: 'repo', kids: 'loading' },
        { id: 'other', kids: [{ id: 'flow' }] },
      ],
      ['repo', 'other'],
      {
        selection: {
          selected: new Set(['flow']),
          onToggle: () => undefined,
          label: (row) => `Select ${row.id}`,
        },
      },
    );
    const grid = screen.getByRole('treegrid', { name: 'Outline' });

    expect(grid.getAttribute('aria-rowcount')).toBe('5');
    expect(screen.getByRole('checkbox', { name: 'Select flow', checked: true })).toBeDefined();
    expect(
      [...grid.querySelectorAll('tbody tr')].map((row) => [
        row.getAttribute('aria-rowindex'),
        row.getAttribute('aria-level'),
        row.getAttribute('aria-selected'),
        row.getAttribute('aria-busy'),
      ]),
    ).toEqual([
      ['2', '1', 'false', null],
      ['3', '2', null, 'true'],
      ['4', '1', 'false', null],
      ['5', '2', 'false', null],
    ]);
    expect(grid.querySelector('tr[aria-busy]')!.textContent).toBe('Loading');
  });

  it('draws the placeholders of a pending table that nests while it has no rows, and its rows when they come', () => {
    const { update, handle } = mount([], [], { pending: true });
    expect(document.querySelectorAll('tbody tr[data-ov-placeholder]')).toHaveLength(8);

    update(() => {
      handle.rows(tree());
    });

    expect(document.querySelectorAll('tbody tr[data-ov-placeholder]')).toHaveLength(0);
    expect(names()).toEqual(['repo-b', 'repo-a']);
  });

  it('draws rows that share a key under different parents, without a warning', () => {
    const error = vi.spyOn(console, 'error');
    mount(
      [
        { id: 'a', kids: [{ id: 'build' }] },
        { id: 'b', kids: [{ id: 'build' }] },
      ],
      ['a', 'b'],
    );

    expect(names()).toEqual(['a', 'build', 'b', 'build']);
    expect(error).not.toHaveBeenCalled();
    error.mockRestore();
  });

  it('opens the row menu from Shift+F10 on a focused row', () => {
    const resolver = vi.fn(() => [
      { kind: 'action' as const, id: 'open', label: 'Open', onSelect: () => undefined },
    ]);
    render(
      <MenuHost menus={{ rows: resolver }}>
        <DataTable
          label="Outline"
          rows={tree()}
          getRowKey={getRowKey}
          columns={columns}
          rowMenu="rows"
          nest={{ children, open: new Set(), onOpenChange: () => undefined }}
        />
      </MenuHost>,
    );
    focus('repo-a');

    act(() => {
      fireEvent.keyDown(document.activeElement!, { key: 'F10', shiftKey: true });
    });

    expect(resolver).toHaveBeenCalledWith('repo-a', expect.anything());
  });

  it('selects the row that is pressed and none of its children', () => {
    const toggle = vi.fn();
    mount(tree(), ['repo-b'], {
      selection: {
        selected: new Set(['repo-b']),
        onToggle: toggle,
        label: (row) => `Select ${row.id}`,
      },
    });

    fireEvent.click(screen.getByRole('checkbox', { name: 'Select repo-b' }));

    expect(toggle).toHaveBeenCalledTimes(1);
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'Select flow-2' }).checked).toBe(
      false,
    );
  });
});
