// A person moves a column by dragging its header, in a table that can keep the order (`onLayoutChange`). The drag is `useSortable` on the header row: it writes one
// `translate` to the header it moves and nothing else, so the table commits nothing and renders no row while it runs (counts, not times), and the release tells the owner
// once, with the whole order the chooser would write. The identity, the selection column and the trailing commands never move and no column passes them; the edge
// handle has a drag of its own and the sort button keeps its click; the keyboard's way to move a column is the chooser's, so a header has no key and no new Tab stop.
// jsdom lays nothing out: the region is given a size, and each header the box a browser would give it (100 px wide, in a row).
import { act, render, type RenderResult } from '@testing-library/react';
import { Profiler, useState, type ReactElement } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn, DataTableLayout, DataTableProps, DataTableSort } from './types';

const isRegion = (element: Element) => element.getAttribute('role') === 'region';
beforeAll(() => {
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
});

// ---- the engine's side of the page: frames, pointer capture, the boxes of the headers --------------------------------------------------------------

const HEAD = { width: 100, height: 28 };

/** The frames asked for and not yet run: a test runs them when the browser would. */
let frames = new Map<number, FrameRequestCallback>();
let lastFrame = 0;
const runFrames = () => {
  const due = [...frames.values()];
  frames = new Map();
  for (const callback of due) {
    callback(0);
  }
};

beforeEach(() => {
  frames = new Map();
  lastFrame = 0;
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    lastFrame += 1;
    frames.set(lastFrame, callback);
    return lastFrame;
  });
  vi.stubGlobal('cancelAnimationFrame', (id: number) => {
    frames.delete(id);
  });
  // The handle holds the pointer while it is dragged (the resize controller); the capture is not under test.
  Object.defineProperties(Element.prototype, {
    setPointerCapture: { configurable: true, value: () => undefined },
    hasPointerCapture: { configurable: true, value: () => false },
    releasePointerCapture: { configurable: true, value: () => undefined },
  });
  // A header is 100 px wide and stands where its place in the row says; the row is as wide as its headers.
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function boxOf(
    this: HTMLElement,
  ) {
    if (this.tagName === 'TH') {
      return new DOMRect(
        [...(this.parentElement?.children ?? [])].indexOf(this) * HEAD.width,
        0,
        HEAD.width,
        HEAD.height,
      );
    }

    return this.tagName === 'TR' && this.closest('thead') !== null
      ? new DOMRect(0, 0, this.children.length * HEAD.width, HEAD.height)
      : new DOMRect();
  });
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  nameCells = 0;
});

// ---- the table -------------------------------------------------------------------------------------------------------------------------------

type Item = {
  readonly key: string;
  readonly name: string;
  readonly group: string;
  readonly owner: string;
  readonly count: number;
};
const items = (count: number): Item[] =>
  Array.from({ length: count }, (_, index) => ({
    key: `k${index}`,
    name: `item-${index}`,
    group: `group-${index % 7}`,
    owner: `owner-${index % 5}`,
    count: index % 11,
  }));
const getRowKey = (row: Item) => row.key;
const ROWS = items(400);

// The cell of the identity column is what is counted: a row that renders calls it once.
let nameCells = 0;
const name: DataTableColumn<Item> = {
  id: 'name',
  header: 'Name',
  fit: 'id',
  lead: 36,
  sortKey: (row) => row.name,
  text: (row) => row.name,
  cell: (row) => {
    nameCells += 1;
    return row.name;
  },
};
const group: DataTableColumn<Item> = {
  id: 'group',
  header: 'Group',
  fit: 'flex',
  sortKey: (row) => row.group,
  text: (row) => row.group,
  cell: (row) => row.group,
};
const owner: DataTableColumn<Item> = {
  id: 'owner',
  header: 'Owner of the work',
  fit: 'flex',
  sortKey: (row) => row.owner,
  text: (row) => row.owner,
  cell: (row) => row.owner,
};
const count: DataTableColumn<Item> = {
  id: 'count',
  header: 'Count',
  fit: 'fixed',
  width: 72,
  align: 'end',
  sortKey: (row) => row.count,
  sortKind: 'number',
  cell: (row) => String(row.count),
};
// Its header is a word and no button: nothing in it sorts.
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
const columns: ReadonlyArray<DataTableColumn<Item>> = [name, group, owner, count, note, actions];

const selection: DataTableProps<Item>['selection'] = {
  selected: new Set(),
  onToggle: () => undefined,
  label: (row) => `Select ${row.name}`,
};

type Setup = {
  readonly layout?: DataTableLayout | undefined;
  readonly columns?: ReadonlyArray<DataTableColumn<Item>>;
  readonly selection?: boolean;
  /** The table is given no `onLayoutChange`: it can only draw the layout. */
  readonly readOnly?: boolean;
};

function Harness({
  setup,
  changes,
  sorts,
  onCommit,
}: {
  readonly setup: Setup;
  readonly changes: DataTableLayout[];
  readonly sorts: DataTableSort[];
  readonly onCommit: () => void;
}): ReactElement {
  const [layout, setLayout] = useState(setup.layout);
  return (
    <Profiler id="table" onRender={onCommit}>
      <DataTable
        label="Items"
        rows={ROWS}
        getRowKey={getRowKey}
        columns={setup.columns ?? columns}
        layout={layout}
        {...(setup.readOnly === true
          ? {}
          : {
              onLayoutChange: (next: DataTableLayout) => {
                changes.push(next);
                setLayout(next);
              },
            })}
        {...(setup.selection === true ? { selection } : {})}
        onSortChange={(next) => {
          sorts.push(next);
        }}
        rowsAreImmutable
      />
    </Profiler>
  );
}

type Mounted = {
  readonly view: RenderResult;
  readonly container: HTMLElement;
  /** What the table told its owner about the layout, and about the sort, in order. */
  readonly changes: DataTableLayout[];
  readonly sorts: DataTableSort[];
  /** The commits of the table since the mount, or since `settle`. */
  readonly commits: () => number;
  readonly settle: () => void;
};

function mount(setup: Setup = {}): Mounted {
  let commits = 0;
  const changes: DataTableLayout[] = [];
  const sorts: DataTableSort[] = [];
  const view = render(
    <Harness
      setup={setup}
      changes={changes}
      sorts={sorts}
      onCommit={() => {
        commits += 1;
      }}
    />,
  );
  return {
    view,
    container: view.container,
    changes,
    sorts,
    commits: () => commits,
    settle: () => {
      commits = 0;
      nameCells = 0;
      changes.length = 0;
      sorts.length = 0;
    },
  };
}

// ---- what the table shows --------------------------------------------------------------------------------------------------------------------

const defined = <T,>(value: T | null | undefined, what: string): T => {
  if (value === null || value === undefined) {
    throw new Error(`no ${what}`);
  }

  return value;
};

const heads = (container: HTMLElement) => [...container.querySelectorAll<HTMLElement>('thead th')];
const words = (container: HTMLElement) => heads(container).map((head) => head.textContent);
const headOf = (container: HTMLElement, word: string) =>
  defined(
    heads(container).find((head) => head.textContent === word),
    `header ${word}`,
  );
const sortOf = (container: HTMLElement, word: string) =>
  defined(
    headOf(container, word).querySelector<HTMLButtonElement>('button:not([data-ov-resize])'),
    `sort button of ${word}`,
  );
const handleOf = (container: HTMLElement, id: string) =>
  defined(container.querySelector<HTMLElement>(`[data-ov-resize="${id}"]`), `handle of ${id}`);
const headerRow = (container: HTMLElement) =>
  defined(container.querySelector('thead tr'), 'header row');
const lifted = (container: HTMLElement) =>
  heads(container).map((head) => head.style.translate !== '');
const mountedRows = (container: HTMLElement) => [
  ...container.querySelectorAll('tbody > tr:not([aria-hidden])'),
];

// ---- what the person does --------------------------------------------------------------------------------------------------------------------

const Y = HEAD.height / 2;

/** One event of the pointer, and the frames it asked for run after it, as the browser would run them between two events. */
const pointer = (type: string, target: Element | Window, x: number) => {
  const event = new PointerEvent(type, {
    bubbles: true,
    cancelable: true,
    pointerId: 1,
    pointerType: 'mouse',
    isPrimary: true,
    button: 0,
    clientX: x,
    clientY: Y,
  });
  act(() => {
    target.dispatchEvent(event);
    runFrames();
  });
  return event;
};

const press = (target: Element, x: number) => pointer('pointerdown', target, x);
const moveTo = (x: number, target: Element | Window = window) => pointer('pointermove', target, x);
const release = (x: number, target: Element | Window = window) => pointer('pointerup', target, x);
const key = (target: Element, name: string, init: KeyboardEventInit = {}) => {
  const event = new KeyboardEvent('keydown', {
    key: name,
    bubbles: true,
    cancelable: true,
    ...init,
  });
  act(() => {
    target.dispatchEvent(event);
  });
  return event;
};

/** A drag that begins on `target` at `from` and is let go at `to`, with `steps` moves between. */
const drag = (target: Element, from: number, to: number, steps = 1) => {
  press(target, from);
  for (let step = 1; step <= steps; step += 1) {
    moveTo(from + ((to - from) * step) / steps);
  }

  release(to);
};

// Headers: Name 0-100, Group 100-200, Owner of the work 200-300, Count 300-400, Note 400-500, Actions 500-600 (a selection column in front shifts each by 100).
describe('a drag of a header', () => {
  it('moves only that header in 20 steps: 0 commits, 0 rows rendered, nothing told, the order of the DOM kept; the release tells once and each row in view renders once', () => {
    const table = mount();
    const rows = mountedRows(table.container);
    expect(rows.length).toBeGreaterThan(10);
    table.settle();

    press(sortOf(table.container, 'Group'), 150);
    for (let step = 1; step <= 20; step += 1) {
      moveTo(150 + step * 10);
    }

    expect(table.commits()).toBe(0);
    expect(nameCells).toBe(0);
    expect(table.changes).toEqual([]);
    // Only the header in hand moved, and the body, the order of the headers in the DOM and the rows themselves are as they were.
    expect(lifted(table.container)).toEqual([false, true, false, false, false, false]);
    expect(headerRow(table.container).hasAttribute('data-ov-sorting')).toBe(true);
    expect(headOf(table.container, 'Group').hasAttribute('data-ov-sortable-dragging')).toBe(true);
    expect(words(table.container)).toEqual([
      'Name',
      'Group',
      'Owner of the work',
      'Count',
      'Note',
      'Actions',
    ]);
    expect(mountedRows(table.container).every((row, index) => row === rows[index])).toBe(true);
    expect(table.container.querySelector('tbody [style*="translate"]')).toBeNull();

    release(350);
    expect(table.changes).toEqual([
      { order: ['name', 'owner', 'group', 'count', 'note'], hidden: [] },
    ]);
    expect(words(table.container)).toEqual([
      'Name',
      'Owner of the work',
      'Group',
      'Count',
      'Note',
      'Actions',
    ]);
    expect(lifted(table.container)).toEqual([false, false, false, false, false, false]);
    expect(headerRow(table.container).hasAttribute('data-ov-sorting')).toBe(false);
    expect(table.commits()).toBe(1);
    expect(nameCells).toBe(rows.length);
  });

  it('is a drop that changes nothing when it ends where it began: nothing is told, nothing renders', () => {
    const table = mount();
    table.settle();
    drag(sortOf(table.container, 'Group'), 150, 190, 8);
    expect(table.changes).toEqual([]);
    expect(table.commits()).toBe(0);
    expect(nameCells).toBe(0);
  });

  it('ends with Escape: nothing is told and the header is where it was', () => {
    const table = mount();
    press(sortOf(table.container, 'Group'), 150);
    moveTo(300);
    expect(lifted(table.container)).toEqual([false, true, false, false, false, false]);
    act(() => {
      document.body.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }),
      );
    });
    expect(lifted(table.container)).toEqual([false, false, false, false, false, false]);
    expect(headerRow(table.container).hasAttribute('data-ov-sorting')).toBe(false);
    release(300);
    expect(table.changes).toEqual([]);
  });

  it('leaves the click of a sort button alone: a press that does not travel sorts, and the click that ends a drag does not', () => {
    const table = mount();
    const button = sortOf(table.container, 'Group');
    // 3 px is under the 6 px a drag needs.
    press(button, 150);
    moveTo(153);
    release(153);
    act(() => {
      button.click();
    });
    expect(table.sorts).toEqual([{ column: 'group', direction: 'ascending' }]);
    expect(table.changes).toEqual([]);

    table.settle();
    // Past the middle of the header that follows: a drop before the one after it.
    drag(button, 150, 270, 4);
    // The browser sends the click after the release, to the control the pointer ends over.
    act(() => {
      button.click();
    });
    expect(table.sorts).toEqual([]);
    expect(table.changes).toHaveLength(1);
  });

  it('never begins on the edge handle: that drag sizes the column, lifts no header and moves no column', () => {
    const table = mount();
    const handle = handleOf(table.container, 'group');
    table.settle();
    press(handle, 200);
    moveTo(320, handle);
    expect(lifted(table.container)).toEqual([false, false, false, false, false, false]);
    expect(headerRow(table.container).hasAttribute('data-ov-sorting')).toBe(false);
    expect(document.querySelector('[popover]')).toBeNull();
    release(320, handle);
    expect(table.changes).toHaveLength(1);
    // A width goes with the order the table drew, nothing moved: the width of that column alone is new.
    expect(table.changes[0]).toMatchObject({
      order: ['name', 'group', 'owner', 'count', 'note'],
      hidden: [],
    });
    expect(Object.keys(table.changes[0]?.widths ?? {})).toEqual(['group']);
  });

  it('has no key of its own: Alt with an arrow moves nothing, on a sort button or on a handle', () => {
    const table = mount();
    table.settle();
    for (const target of [
      sortOf(table.container, 'Owner of the work'),
      handleOf(table.container, 'owner'),
    ]) {
      for (const arrow of ['ArrowLeft', 'ArrowRight']) {
        key(target, arrow, { altKey: true });
      }
    }

    expect(table.changes).toEqual([]);
    expect(words(table.container)).toEqual([
      'Name',
      'Group',
      'Owner of the work',
      'Count',
      'Note',
      'Actions',
    ]);
  });

  it('adds no Tab stop: a header cell is not focusable, and the stops of the header are its buttons', () => {
    const table = mount();
    expect(table.container.querySelectorAll('thead th[tabindex]')).toHaveLength(0);
    const stops = [...table.container.querySelectorAll<HTMLElement>('thead *')].filter(
      (element) => element.tabIndex >= 0,
    );
    expect(stops.length).toBeGreaterThan(0);
    expect(stops.every((element) => element.tagName === 'BUTTON')).toBe(true);
  });
});

describe('what a header drag may move', () => {
  it('is the columns between the identity and the commands: those headers are items, the selection column, the identity and the commands are not', () => {
    const table = mount({ selection: true });
    expect(
      heads(table.container).map((head) => head.getAttribute('data-ov-sortable-item')),
    ).toEqual([null, null, 'group', 'owner', 'count', 'note', null]);
  });

  it.each([
    ['the selection column', 50],
    ['the identity', 150],
    ['the trailing commands', 650],
  ])('never lifts %s: a drag that begins on it is no drag', (_, x) => {
    const table = mount({ selection: true });
    const head = defined(
      heads(table.container).find(
        (candidate) =>
          candidate.getBoundingClientRect().left <= x &&
          x < candidate.getBoundingClientRect().right,
      ),
      'header under the pointer',
    );
    table.settle();
    press(head, x);
    moveTo(x + 300);
    expect(lifted(table.container)).toEqual([false, false, false, false, false, false, false]);
    expect(headerRow(table.container).hasAttribute('data-ov-sorting')).toBe(false);
    expect(document.querySelector('[popover]')).toBeNull();
    release(x + 300);
    expect(table.changes).toEqual([]);
  });

  it('is stopped at the identity and at the commands: no column is dropped in front of the first one that moves, and none after the last', () => {
    // A selection column stands in front: Selection 0-100, Name 100-200, Group 200-300, Owner 300-400, Count 400-500, Note 500-600, Actions 600-700.
    const front = mount({ selection: true });
    // A drop over the selection column and the identity is a drop before the first column that moves.
    drag(headOf(front.container, 'Note'), 550, 20, 6);
    expect(front.changes).toEqual([
      { order: ['name', 'note', 'group', 'owner', 'count'], hidden: [] },
    ]);
    front.view.unmount();

    const back = mount({ selection: true });
    // A drop over the commands and past them is a drop after the last one that moves: the commands stay last.
    drag(sortOf(back.container, 'Group'), 250, 900, 6);
    expect(back.changes).toEqual([
      { order: ['name', 'owner', 'count', 'note', 'group'], hidden: [] },
    ]);
    expect(words(back.container)).toEqual([
      'Selection',
      'Name',
      'Owner of the work',
      'Count',
      'Note',
      'Group',
      'Actions',
    ]);
  });

  it('moves a header that is a word and no button as it moves one with a sort button', () => {
    const table = mount();
    drag(headOf(table.container, 'Note'), 450, 120, 6);
    expect(table.changes).toEqual([
      { order: ['name', 'note', 'group', 'owner', 'count'], hidden: [] },
    ]);
  });

  it('tells the whole order, as the chooser writes it: the columns the person hid in their places, the widths and the hidden list kept', () => {
    const layout: DataTableLayout = {
      order: ['name', 'group', 'owner', 'count', 'note'],
      hidden: ['owner'],
      widths: { group: 200 },
    };
    const table = mount({ layout });
    expect(words(table.container)).toEqual(['Name', 'Group', 'Count', 'Note', 'Actions']);
    // Name 0-100, Group 100-200, Count 200-300, Note 300-400, Actions 400-500: Note goes before Group, and Owner, which is not drawn, stays after Group.
    drag(headOf(table.container, 'Note'), 350, 120, 6);
    expect(table.changes).toEqual([
      {
        order: ['name', 'note', 'group', 'owner', 'count'],
        hidden: ['owner'],
        widths: { group: 200 },
      },
    ]);
    expect(words(table.container)).toEqual(['Name', 'Note', 'Group', 'Count', 'Actions']);
  });

  it('keeps a column that is hidden by default hidden: the first drop writes it into the order and into the hidden list', () => {
    const zone: DataTableColumn<Item> = {
      id: 'zone',
      header: 'Zone',
      fit: 'flex',
      defaultHidden: true,
      cell: () => 'zone-a',
      text: () => 'zone-a',
    };
    const table = mount({ columns: [name, group, owner, zone, count, note, actions] });
    expect(words(table.container)).toEqual([
      'Name',
      'Group',
      'Owner of the work',
      'Count',
      'Note',
      'Actions',
    ]);
    drag(headOf(table.container, 'Note'), 450, 120, 6);
    expect(table.changes).toEqual([
      { order: ['name', 'note', 'group', 'owner', 'zone', 'count'], hidden: ['zone'] },
    ]);
    expect(words(table.container)).toEqual([
      'Name',
      'Note',
      'Group',
      'Owner of the work',
      'Count',
      'Actions',
    ]);
  });

  it('is off for a table that cannot keep the order: no header is an item and a drag lifts nothing', () => {
    const table = mount({ readOnly: true });
    expect(table.container.querySelector('[data-ov-sortable-item]')).toBeNull();
    press(sortOf(table.container, 'Group'), 150);
    moveTo(350);
    expect(lifted(table.container)).toEqual([false, false, false, false, false, false]);
    expect(headerRow(table.container).hasAttribute('data-ov-sorting')).toBe(false);
    release(350);
    expect(table.changes).toEqual([]);
  });
});
