// The first guards that can fail a pull request for what a table costs (docs/ui-next/optimisations.md section 10: no benchmark in the
// repository can). Times drift on a shared machine; work counts do not, so each of these is an exact assertion and runs in the kit's
// own test step in CI: elements per row (B4, MNR-T1), elements at rest on 5,025 rows (B3), renders and commits per live update, per
// selection click, per hover and per parent render (B6, MNR-T4, T-06, T-09, T-12), listeners that do not grow with the rows (B6, MNR-T5),
// and no write to the document root (B7, rule 4), and for the columns a person chooses: a hidden column's cell is never called (T-17, MNR-T10),
// a toggle is one commit and one render of each row in view, a width or an equal layout renders no row, and neither a toggle nor a new list of
// the same columns costs the sort of the rows (MNR-T7). They count in jsdom, so they see React's work and the DOM's shape, not pixels; the table
// bench reads the same counts in WebKit and Chromium on real rows.
import { act, fireEvent, render } from '@testing-library/react';
import { Profiler, useState, type ReactElement, type ReactNode } from 'react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { Icon } from '../Icon';
import { DataTable } from './DataTable';
import type { DataTableColumn, DataTableLayout, DataTableProps } from './types';

const VIEWPORT = { height: 900 - 25 - 80, width: 1117 };
const isRegion = (element: HTMLElement) => element.getAttribute('role') === 'region';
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
  // jsdom has no canvas; the table measures text with an estimate and says nothing.
  HTMLCanvasElement.prototype.getContext = () => null;
});

type Job = {
  readonly key: string;
  readonly name: string;
  readonly group: string;
  readonly ready: string;
  readonly state: string;
  readonly attempts: number;
  readonly created: number;
};

const jobs = (count: number): Job[] =>
  Array.from({ length: count }, (_, index) => ({
    key: `job-${index}`,
    name: `render-${index}-x7q2z`,
    group: `team-${index % 9}`,
    ready: index % 3 === 0 ? '0/1' : '1/1',
    state: index % 3 === 0 ? 'Pending' : 'Running',
    attempts: index % 4,
    created: 1_700_000_000_000 + index * 1000,
  }));

let cellCalls = 0;
// The narrow column set of the first screen: a select column, an identity with a tile, a name, its tail and a second line, a ready count,
// a state with a glyph, a count and an age. Every cell is plain markup: what the table adds is what is counted.
const columns: ReadonlyArray<DataTableColumn<Job>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    lead: 36,
    sortKey: (row) => row.name,
    text: (row) => [{ text: row.name }, { text: row.group, font: 'small' }],
    keepEnd: () => 6,
    cell: (row) => {
      cellCalls += 1;
      return (
        <>
          <span data-tile="" />
          <span>{row.name.slice(0, -6)}</span>
          <span>{row.name.slice(-6)}</span>
          <span>{row.group}</span>
        </>
      );
    },
  },
  {
    id: 'ready',
    header: 'Ready',
    fit: 'fixed',
    width: 59,
    align: 'end',
    sortKey: (row) => row.ready,
    cell: (row) => row.ready,
  },
  {
    id: 'state',
    header: 'State',
    fit: 'fixed',
    width: 157,
    sortKey: (row) => row.state,
    cell: (row) => (
      <>
        <Icon name={row.state === 'Running' ? 'status-success' : 'status-warning'} />
        <span>{row.state}</span>
      </>
    ),
  },
  {
    id: 'attempts',
    header: 'Attempts',
    fit: 'fixed',
    width: 72,
    align: 'end',
    sortKey: (row) => row.attempts,
    sortKind: 'number',
    cell: (row) => String(row.attempts),
  },
  {
    id: 'age',
    header: 'Age',
    fit: 'fixed',
    width: 59,
    sortKey: (row) => row.created,
    sortKind: 'number',
    cell: (row) => <span>{`${row.attempts}d`}</span>,
  },
];

const getRowKey = (row: Job) => row.key;

it('commits all short-table cells once before measurement and keeps the window bounded when the list grows', () => {
  const calls = vi.fn((row: Job) => row.name);
  const list: ReadonlyArray<DataTableColumn<Job>> = [
    { id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: calls },
    {
      id: 'group',
      header: 'Group',
      fit: 'flex',
      text: (row) => row.group,
      cell: (row) => row.group,
    },
  ];
  const draw = (rows: Job[]) => (
    <DataTable label="Jobs" columns={list} rows={rows} getRowKey={getRowKey} />
  );
  const first = jobs(9);
  const atMount: number[] = [];
  const view = render(
    <Profiler
      id="jobs"
      onRender={(_, phase) => {
        if (phase === 'mount') {
          atMount.push(calls.mock.calls.length);
        }
      }}
    >
      {draw(first)}
    </Profiler>,
  );
  expect(atMount).toEqual([first.length]);
  expect(calls).toHaveBeenCalledTimes(first.length);
  const update = (rows: Job[]) => {
    view.rerender(
      <Profiler id="jobs" onRender={() => undefined}>
        {draw(rows)}
      </Profiler>,
    );
  };

  update(jobs(500));
  expect(view.getByText(first[0]!.name)).toBeTruthy();
  expect(view.queryByText('render-499-x7q2z')).toBeNull();
  update(first.slice(-2));
  expect(view.queryByText(first[0]!.name)).toBeNull();
  expect(view.getByText(first[8]!.name)).toBeTruthy();
  expect(view.container.querySelector('tbody tr[aria-hidden]')).toBeNull();
});

it('reads only replaced immutable keys and keeps the current sorted record as the activation target', () => {
  const rows = jobs(1500);
  const key = vi.fn(getRowKey);
  const activate = vi.fn();
  const draw = (data: Job[]) => (
    <DataTable
      label="Jobs"
      rows={data}
      columns={columns}
      rowsAreImmutable
      getRowKey={key}
      sort={{ column: 'name', direction: 'ascending' }}
      onRowActivate={activate}
    />
  );
  const view = render(draw(rows));
  key.mockClear();
  const changed = { ...rows[1499]!, name: 'aaa-new-first' };
  const next = rows.slice();
  next[1499] = changed;
  view.rerender(draw(next));
  fireEvent.click(view.getByText('aaa-new'));
  expect(activate.mock.calls[0]?.[0]).toBe(changed);
  expect(key).toHaveBeenCalledTimes(1);
  view.rerender(draw([]));
  expect(view.queryByText('aaa-new')).toBeNull();
  view.rerender(draw([rows[1499]!, rows[0]!]));
  expect(view.queryByText('aaa-new')).toBeNull();
  expect(view.getByText('render-1499')).toBeTruthy();
});
const selection = {
  selected: new Set<string>(),
  onToggle: () => undefined,
  label: (row: Job) => `Select ${row.name}`,
};

function Counted({
  onCommit,
  ...props
}: { onCommit: () => void } & DataTableProps<Job>): ReactElement {
  return (
    <Profiler id="table" onRender={onCommit}>
      <DataTable {...props} />
    </Profiler>
  );
}

afterEach(() => {
  cellCalls = 0;
});

const mountedRows = (container: HTMLElement) => [
  ...container.querySelectorAll('tbody > tr:not([aria-hidden])'),
];
const elementsIn = (row: Element) => 1 + row.querySelectorAll('*').length;
const rowAt = (rows: readonly Job[], index: number): Job => {
  const row = rows[index];
  if (row === undefined) {
    throw new Error(`no row ${index}`);
  }

  return row;
};

describe('elements', () => {
  it('a row has exactly the elements its cells and the table give it, never more than 40 (B4, MNR-T1)', () => {
    const { container } = render(
      <DataTable
        label="Jobs"
        rows={jobs(5025)}
        getRowKey={getRowKey}
        columns={columns}
        selection={selection}
        lines={2}
      />,
    );
    const counts = new Set(mountedRows(container).map(elementsIn));
    // tr; select td + input; name td + tile, name, tail, group; ready td; state td + svg with its two paints + word; attempts td; age td + span.
    expect([...counts]).toEqual([1 + 2 + 5 + 1 + 5 + 1 + 2]);
    expect(Math.max(...counts)).toBeLessThanOrEqual(40);
  });

  it('5,025 rows leave at most 3,000 elements in the document, and about as many as 25 rows plus the window (B3)', () => {
    const { container } = render(
      <DataTable
        label="Jobs"
        rows={jobs(5025)}
        getRowKey={getRowKey}
        columns={columns}
        selection={selection}
        lines={2}
      />,
    );
    const large = container.querySelectorAll('*').length;
    expect(large).toBeLessThanOrEqual(3000);
    const small = render(
      <DataTable
        label="Jobs"
        rows={jobs(25)}
        getRowKey={getRowKey}
        columns={columns}
        selection={selection}
        lines={2}
      />,
    ).container.querySelectorAll('*').length;
    // The window is what is mounted: 5,025 rows cost the elements of the rows in view, not of the rows there are.
    expect(large).toBeLessThan(small * 4);
  });
});

describe('renders', () => {
  type RowFocus = DataTableProps<Job>['onRowFocus'];

  function Harness({
    rows,
    onCommit,
    onRowFocus,
  }: {
    rows: Job[];
    onCommit: () => void;
    onRowFocus: RowFocus;
  }) {
    const [tick, setTick] = useState(0);
    return (
      <>
        <button
          type="button"
          data-testid="parent"
          onClick={() => {
            setTick(tick + 1);
          }}
        >{`parent ${tick}`}</button>
        <Counted
          onCommit={onCommit}
          label="Jobs"
          rows={rows}
          getRowKey={getRowKey}
          columns={columns}
          selection={selection}
          onRowActivate={() => undefined}
          onRowFocus={(row, key) => onRowFocus?.(row, key)}
          lines={2}
          rowsAreImmutable
        />
      </>
    );
  }

  const setup = (rows: Job[], onRowFocus?: RowFocus) => {
    let commits = 0;
    const onCommit = () => {
      commits += 1;
    };

    const view = render(<Harness rows={rows} onCommit={onCommit} onRowFocus={onRowFocus} />);
    return {
      view,
      commits: () => commits,
      rerender: (next: Job[]) => {
        view.rerender(<Harness rows={next} onCommit={onCommit} onRowFocus={onRowFocus} />);
      },
      settle: () => {
        commits = 0;
        cellCalls = 0;
      },
    };
  };

  // The same rows with one record replaced by a new object, as a live update delivers it.
  function patched(rows: Job[], index: number): Job[] {
    const row = rows.at(index);
    if (row === undefined) {
      throw new Error(`no row ${index}`);
    }

    const next = rows.slice();
    next[index] = { ...row, attempts: 9 };
    return next;
  }

  it('a patch to one record in view renders one row, in one commit (MNR-T4)', () => {
    const rows = jobs(5025);
    const table = setup(rows);
    table.settle();
    table.rerender(patched(rows, 3));
    expect(cellCalls).toBe(1);
    expect(table.commits()).toBe(1);
  });

  it('a patch to a record out of view renders no row', () => {
    const rows = jobs(5025);
    const table = setup(rows);
    table.settle();
    table.rerender(patched(rows, 4000));
    expect(cellCalls).toBe(0);
  });

  it('a render of the parent with the same rows renders no row (T-06, T-09)', () => {
    const rows = jobs(5025);
    const table = setup(rows);
    table.settle();
    fireEvent.click(table.view.getByTestId('parent'));
    expect(cellCalls).toBe(0);
  });

  it("hover commits nothing: it is the pointer's, not React's (T-12)", () => {
    const table = setup(jobs(5025));
    table.settle();
    const row = table.view.container.querySelector('tbody > tr:not([aria-hidden])')!;
    fireEvent.mouseOver(row);
    fireEvent.mouseEnter(row);
    fireEvent.pointerMove(row);
    expect(table.commits()).toBe(0);
    expect(cellCalls).toBe(0);
  });

  it('a scroll that moves no row boundary commits nothing, not even right after a window change (T-05, B2)', () => {
    const table = setup(jobs(5025));
    table.settle();
    const region = table.view.getByRole('region');
    let offset = 0;
    Object.defineProperty(region, 'scrollTop', {
      configurable: true,
      get: () => offset,
      set: (value: number) => (offset = value),
    });
    const scrollTo = (top: number) => {
      act(() => {
        offset = top;
        fireEvent.scroll(region);
      });
    };

    // The window moves: a real commit. The scroll handler must not leave one more render behind it: React's eager bail-out of a state
    // update that sets the value it already has holds only on a fiber that has not just rendered, so a handler that sets state on every
    // scroll event costs a render after each commit (the real engine counted two commits for every window change, bench/table/counts.mjs).
    scrollTo(2000);
    table.settle();
    // Inside that window: the next scroll events move no row boundary.
    scrollTo(2012);
    scrollTo(2024);
    scrollTo(2036);
    expect(table.commits()).toBe(0);
  });

  it('reports row focus only on interaction, without rendering the table or building a new window', () => {
    const rows = jobs(128);
    const onRowFocus = vi.fn<NonNullable<RowFocus>>();
    const table = setup(rows, onRowFocus);
    const region = table.view.getByRole('region');
    Object.defineProperty(region, 'scrollTop', { configurable: true, value: 2000 });
    act(() => {
      fireEvent.scroll(region);
    });
    expect(onRowFocus).not.toHaveBeenCalled();

    table.settle();
    const row = rows[60];
    if (row === undefined) {
      throw new Error('Missing fixture row 60 in the scrolled window');
    }

    act(() => {
      table.view.getByRole('checkbox', { name: `Select ${row.name}` }).focus();
    });
    expect(onRowFocus).toHaveBeenCalledExactlyOnceWith(row, row.key);
    expect(table.commits()).toBe(0);
    expect(cellCalls).toBe(0);
  });

  it('a click on a checkbox renders at most two rows in one commit (MNR-T4)', () => {
    const rowsOnce = jobs(5025);
    let commits = 0;
    function Selecting() {
      const [selected, setSelected] = useState<ReadonlySet<string>>(new Set(['job-1']));
      return (
        <Profiler
          id="t"
          onRender={() => {
            commits += 1;
          }}
        >
          <DataTable
            label="Jobs"
            rows={rowsOnce}
            getRowKey={getRowKey}
            columns={columns}
            lines={2}
            selection={{
              selected,
              label: selection.label,
              onToggle: (row) => {
                setSelected(new Set([row.key]));
              },
            }}
          />
        </Profiler>
      );
    }

    const view = render(<Selecting />);
    cellCalls = 0;
    commits = 0;
    fireEvent.click(view.getByRole('checkbox', { name: 'Select render-3-x7q2z' }));
    expect(cellCalls).toBeLessThanOrEqual(2);
    expect(commits).toBeLessThanOrEqual(1);
  });
});

describe('listeners and writes', () => {
  function listenersAdded(rows: number): number {
    const original = EventTarget.prototype.addEventListener;
    let added = 0;
    EventTarget.prototype.addEventListener = function (
      this: EventTarget,
      ...args: Parameters<typeof original>
    ) {
      added += 1;
      original.apply(this, args);
    };

    try {
      const view = render(
        <DataTable
          label="Jobs"
          rows={jobs(rows)}
          getRowKey={getRowKey}
          columns={columns}
          selection={selection}
          onRowActivate={() => undefined}
          onRowFocus={() => undefined}
          lines={2}
        />,
      );
      const region = view.getByRole('region');
      act(() => {
        fireEvent.scroll(region);
      });
      view.unmount();
    } finally {
      EventTarget.prototype.addEventListener = original;
    }

    return added;
  }

  it('registers the same number of listeners for 60 rows and for 5,025: one handler for the body, not one for a row (T-07, MNR-T5)', () => {
    expect(listenersAdded(5025)).toBe(listenersAdded(60));
  });

  it('writes nothing to the document root or body while it mounts, scrolls, sorts and selects (B7)', () => {
    const records: MutationRecord[] = [];
    const observer = new MutationObserver((list) => records.push(...list));
    observer.observe(document.documentElement, { attributes: true });
    observer.observe(document.body, { attributes: true });
    const before = [
      document.documentElement.getAttribute('style'),
      document.body.getAttribute('style'),
    ];
    function Sorting() {
      const [sort, setSort] = useState<DataTableProps<Job>['sort']>(undefined);
      return (
        <DataTable
          label="Jobs"
          rows={jobs(5025)}
          getRowKey={getRowKey}
          columns={columns}
          selection={selection}
          sort={sort}
          onSortChange={setSort}
          lines={2}
        />
      );
    }

    const view = render(<Sorting />);
    fireEvent.click(view.getByRole('button', { name: 'Name' }));
    fireEvent.click(view.getByRole('button', { name: 'Name' }));
    fireEvent.scroll(view.getByRole('region'));
    const first = view.getAllByRole('checkbox').at(1);
    if (first === undefined) {
      throw new Error('no row checkbox');
    }

    fireEvent.click(first);
    observer.takeRecords().forEach((record) => records.push(record));
    observer.disconnect();
    expect(records).toEqual([]);
    expect([
      document.documentElement.getAttribute('style'),
      document.body.getAttribute('style'),
    ]).toEqual(before);
  });
});

// The columns a person chose (T-17, MNR-T10, T-32). A column the layout hides is not a column of the table: its cell is never called, it is
// not measured, and a change of what is shown costs the mounted rows one render each and the table one commit. What is not a change of what
// is shown (a width, a layout object with the content it had) costs no row at all.
describe('columns the person chose', () => {
  let stateCalls = 0;
  // The same columns, with the state cell counted: a column that can be hidden. The list is built once: a list keeps its identity.
  const chosen: ReadonlyArray<DataTableColumn<Job>> = columns.map((column) =>
    column.id === 'state'
      ? {
          ...column,
          cell: (row: Job): ReactNode => {
            stateCalls += 1;
            return column.cell(row);
          },
        }
      : column,
  );
  const ALL = chosen.map((column) => column.id);
  const layoutOf = (
    hidden: readonly string[],
    more: Partial<DataTableLayout> = {},
  ): DataTableLayout => ({ order: ALL, hidden, ...more });
  const widthsOf = (container: HTMLElement) =>
    [...container.querySelectorAll('col')].map((col) =>
      Number(/--_width:\s*(\d+)px/.exec(col.getAttribute('style') ?? '')?.[1]),
    );
  const namesOf = (container: HTMLElement) =>
    mountedRows(container).map((row) =>
      row.querySelector('input')?.getAttribute('aria-label')?.replace('Select ', ''),
    );

  afterEach(() => {
    stateCalls = 0;
  });

  type Chosen = {
    layout: DataTableLayout | undefined;
    rows: Job[];
    columns: ReadonlyArray<DataTableColumn<Job>>;
  };
  function mount(start: Partial<Chosen> = {}, more: Partial<DataTableProps<Job>> = {}) {
    let commits = 0;
    const onCommit = () => {
      commits += 1;
    };

    let current: Chosen = { layout: undefined, rows: jobs(5025), columns: chosen, ...start };
    const element = () => (
      <Counted
        onCommit={onCommit}
        label="Jobs"
        rows={current.rows}
        getRowKey={getRowKey}
        columns={current.columns}
        selection={selection}
        lines={2}
        rowsAreImmutable
        layout={current.layout}
        {...more}
      />
    );
    const view = render(element());
    return {
      view,
      commits: () => commits,
      set: (next: Partial<Chosen>) => {
        current = { ...current, ...next };
        view.rerender(element());
      },
      settle: () => {
        commits = 0;
        cellCalls = 0;
        stateCalls = 0;
      },
    };
  }

  it('a column the layout hides has its cell called 0 times at mount (T-17, MNR-T10); the same column shown is read for the rows in view', () => {
    const hidden = mount({ layout: layoutOf(['state']) });
    expect(mountedRows(hidden.view.container).length).toBeGreaterThan(10);
    expect(cellCalls).toBeGreaterThanOrEqual(mountedRows(hidden.view.container).length);
    expect(stateCalls).toBe(0);
    hidden.view.unmount();

    stateCalls = 0;
    const shown = mount({ layout: layoutOf([]) });
    expect(stateCalls).toBeGreaterThanOrEqual(mountedRows(shown.view.container).length);
  });

  it('a toggle is one commit and each mounted row renders once, hiding a column and showing it again', () => {
    const table = mount({ layout: layoutOf([]) });
    const inView = mountedRows(table.view.container).length;
    table.settle();
    table.set({ layout: layoutOf(['attempts']) });
    expect(table.view.queryByRole('columnheader', { name: 'Attempts' })).toBeNull();
    expect(table.commits()).toBe(1);
    expect(cellCalls).toBe(inView);

    table.settle();
    table.set({ layout: layoutOf([]) });
    expect(table.view.queryByRole('columnheader', { name: 'Attempts' })).not.toBeNull();
    expect(table.commits()).toBe(1);
    expect(cellCalls).toBe(inView);
  });

  it('a change of widths alone renders no row, and neither does a new layout object that holds what the last one held', () => {
    const table = mount({ layout: layoutOf(['attempts']) });
    table.settle();
    table.set({ layout: layoutOf(['attempts'], { widths: { state: 200 } }) });
    // The width took effect: the state column is 200 px, in a table without the selection and attempts columns' slots (28 + name + 59 + 200 + 59).
    expect(widthsOf(table.view.container)[3]).toBe(200);
    expect(cellCalls).toBe(0);
    expect(stateCalls).toBe(0);

    table.settle();
    table.set({ layout: { order: [...ALL], hidden: ['attempts'], widths: { state: 200 } } });
    expect(table.commits()).toBe(1);
    expect(widthsOf(table.view.container)[3]).toBe(200);
    expect(cellCalls).toBe(0);
    expect(stateCalls).toBe(0);

    table.settle();
    table.set({ layout: layoutOf(['attempts'], { widths: { state: 260 } }) });
    expect(widthsOf(table.view.container)[3]).toBe(260);
    expect(cellCalls).toBe(0);
  });

  it('hiding the sorted column leaves the order the sort made, and a live patch after it keeps it: the row model still has the column', () => {
    const rows = jobs(5025);
    const sort = { column: 'attempts', direction: 'descending' } as const;
    const table = mount({ layout: layoutOf([]), rows }, { sort });
    // Descending by attempts, ties in source order: the jobs that have 3 attempts come first.
    expect(namesOf(table.view.container).slice(0, 3)).toEqual([
      'render-3-x7q2z',
      'render-7-x7q2z',
      'render-11-x7q2z',
    ]);

    table.set({ layout: layoutOf(['attempts']) });
    expect(table.view.queryByRole('columnheader', { name: 'Attempts' })).toBeNull();
    expect(namesOf(table.view.container).slice(0, 3)).toEqual([
      'render-3-x7q2z',
      'render-7-x7q2z',
      'render-11-x7q2z',
    ]);

    // A live patch: job 1 now has 9 attempts. Sorted by attempts it is the first row; a table that lost the sort with the column keeps the source order.
    const patched = rows.slice();
    patched[1] = { ...rowAt(rows, 1), attempts: 9 };
    table.set({ rows: patched });
    expect(namesOf(table.view.container).slice(0, 3)).toEqual([
      'render-1-x7q2z',
      'render-3-x7q2z',
      'render-7-x7q2z',
    ]);
  });
});

// MNR-T7 for columns: the sorted order is carried from one update to the next only while the sort is the one that made it, and a sort is the
// same sort while its column and the accessor TanStack reads it by are. Neither a toggle nor a new list of the same columns is another sort.
describe('the sort a column change leaves alone (MNR-T7)', () => {
  const originalSort = Array.prototype.sort;
  afterEach(() => {
    Array.prototype.sort = originalSort;
  });

  // Comparator calls on rows of the row model (the fit sorts a few hundred row numbers: not the sort of the rows).
  function rowComparisons(measure: () => void): number {
    let calls = 0;
    Array.prototype.sort = function (
      this: unknown[],
      compare?: (a: unknown, b: unknown) => number,
    ) {
      if (compare === undefined) {
        return originalSort.call(this);
      }

      return originalSort.call(this, (a: unknown, b: unknown) => {
        if (typeof a === 'object' && a !== null && 'original' in a) {
          calls += 1;
        }

        return compare(a, b);
      });
    } as typeof Array.prototype.sort;
    try {
      measure();
    } finally {
      Array.prototype.sort = originalSort;
    }

    return calls;
  }

  const ALL = columns.map((column) => column.id);
  type Variant = {
    readonly layout: DataTableLayout | undefined;
    readonly list: ReadonlyArray<DataTableColumn<Job>>;
  };

  /**
   * Mounts the table sorted by name, patches it twice (the order is then carried from one update to the next), applies `change`, and
   * returns the comparator calls of that change and of the next two patches, and the headers drawn at the end.
   */
  function afterwards(change: Variant | undefined): {
    readonly calls: number;
    readonly changing: number;
    readonly headers: Array<string | null>;
  } {
    let rows = jobs(5000);
    let variant: Variant = { layout: { order: ALL, hidden: [] }, list: columns };
    const element = () => (
      <DataTable
        label="Jobs"
        rows={rows}
        getRowKey={getRowKey}
        columns={variant.list}
        layout={variant.layout}
        sort={{ column: 'name', direction: 'ascending' }}
        rowsAreImmutable
        lines={2}
      />
    );
    const view = render(element());
    let serial = 0;
    const patch = () => {
      serial += 1;
      const next = rows.slice();
      for (const index of [serial * 37, serial * 91 + 5]) {
        next[index] = { ...rowAt(rows, index), attempts: 9 };
      }

      rows = next;
      view.rerender(element());
    };

    patch();
    patch();
    let changing = 0;
    if (change !== undefined) {
      variant = change;
      changing = rowComparisons(() => {
        view.rerender(element());
      });
    }

    const calls = rowComparisons(() => {
      patch();
      patch();
    });
    const headers = view.queryAllByRole('columnheader').map((header) => header.textContent);
    view.unmount();
    return { calls, changing, headers };
  }

  it('a toggle sorts nothing again, and the patches after it cost what they cost without it', () => {
    const control = afterwards(undefined);
    const toggled = afterwards({ layout: { order: ALL, hidden: ['attempts'] }, list: columns });
    expect(control.headers).toEqual(['Name', 'Ready', 'State', 'Attempts', 'Age']);
    expect(toggled.headers).toEqual(['Name', 'Ready', 'State', 'Age']);
    expect(toggled.changing).toBe(0);
    expect(toggled.calls).toBeLessThanOrEqual(control.calls);
  });

  it('a reorder sorts nothing again either', () => {
    const control = afterwards(undefined);
    const moved = afterwards({
      layout: { order: ['name', 'age', 'attempts', 'state', 'ready'], hidden: [] },
      list: columns,
    });
    expect(moved.headers).toEqual(['Name', 'Age', 'Attempts', 'State', 'Ready']);
    expect(moved.changing).toBe(0);
    expect(moved.calls).toBeLessThanOrEqual(control.calls);
  });

  it('a new list of the same column objects is not another sort: the patches after it cost what they cost without it', () => {
    const control = afterwards(undefined);
    const rebuilt = afterwards({ layout: { order: ALL, hidden: [] }, list: [...columns] });
    expect(rebuilt.changing).toBe(0);
    expect(rebuilt.calls).toBeLessThanOrEqual(control.calls);
  });
});
