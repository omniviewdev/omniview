// A person sizes a column by dragging the end edge of its header, or with the keys of the handle that stands there (T-30, MNR-T10, B7). A drag is
// the planner's arithmetic written to the DOM a frame at a time: React hears of it once, at the release, and a drag renders no row (counts, not
// times). jsdom lays nothing out and has no pointer capture: the region is given a width, the text is measured with the estimate the table uses
// before it has a font (7 px a character), the frames and the capture are the test's.
import { act, fireEvent, render, type RenderResult } from '@testing-library/react';
import axe from 'axe-core';
import { Profiler, useState, type ReactElement } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn, DataTableLayout, DataTableProps } from './types';

let regionWidth = 1117;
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
      return isRegion(this) ? regionWidth : 0;
    },
  });
  HTMLCanvasElement.prototype.getContext = () => null;
});

// ---- the engine's side of the page: frames, pointer capture, the observer of the region's size ------------------------------------------------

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

// A fit measures the text of the rendered cells of its column with a range: jsdom lays nothing out, so a range of text is 7 px a character from the start edge of its cell, as the estimate the table measures with.
const rangeRect = Object.getOwnPropertyDescriptor(Range.prototype, 'getBoundingClientRect');
beforeEach(() => {
  Object.defineProperty(Range.prototype, 'getBoundingClientRect', {
    configurable: true,
    value(this: Range) {
      const width = (this.startContainer.nodeValue ?? '').length * 7;
      return {
        x: 0,
        y: 0,
        left: 0,
        top: 0,
        right: width,
        bottom: 16,
        width,
        height: 16,
        toJSON: () => ({}),
      };
    },
  });
});
afterEach(() => {
  if (rangeRect === undefined) {
    Reflect.deleteProperty(Range.prototype, 'getBoundingClientRect');
  } else {
    Object.defineProperty(Range.prototype, 'getBoundingClientRect', rangeRect);
  }
});

/** Who holds the pointer: `[element, pointer]` pairs, and what was let go. */
let captured: Array<[Element, number]> = [];
let released: Array<[Element, number]> = [];
let observers: Array<{ readonly callback: () => void; readonly target: Element }> = [];

beforeEach(() => {
  regionWidth = 1117;
  frames = new Map();
  lastFrame = 0;
  captured = [];
  released = [];
  observers = [];
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    lastFrame += 1;
    frames.set(lastFrame, callback);
    return lastFrame;
  });
  vi.stubGlobal('cancelAnimationFrame', (id: number) => {
    frames.delete(id);
  });
  // The size of the region is what the table measures with an observer; the fit's other observers are of no interest here.
  vi.stubGlobal(
    'ResizeObserver',
    vi.fn(function observer(callback: () => void) {
      return {
        observe: (target: Element) => {
          observers.push({ callback, target });
        },
        unobserve: vi.fn(),
        disconnect: vi.fn(),
      };
    }),
  );
  Object.defineProperties(Element.prototype, {
    setPointerCapture: {
      configurable: true,
      value(this: Element, id: number) {
        captured.push([this, id]);
      },
    },
    hasPointerCapture: {
      configurable: true,
      value(this: Element, id: number) {
        return (
          captured.some(([element, pointer]) => element === this && pointer === id) &&
          !released.some(([element, pointer]) => element === this && pointer === id)
        );
      },
    },
    releasePointerCapture: {
      configurable: true,
      value(this: Element, id: number) {
        released.push([this, id]);
      },
    },
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  nameCells = 0;
});

/** The page's frame loop, once: what a handler asked a frame for runs now. */
const frame = () => {
  act(() => {
    runFrames();
  });
};

/** The size of the region changed: the table's one observer of it tells the table. */
const resizeRegion = (width: number) => {
  regionWidth = width;
  act(() => {
    for (const { callback, target } of observers) {
      // The table's measure takes no entries; the virtualizer's observer does, and is not told.
      if (isRegion(target) && callback.length === 0) {
        callback();
      }
    }
  });
};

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

// The cell of the identity column is what is counted: a row that renders calls it once.
let nameCells = 0;
const name: DataTableColumn<Item> = {
  id: 'name',
  header: 'Name',
  fit: 'id',
  lead: 36,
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
  cell: (row) => String(row.count),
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
const columns: ReadonlyArray<DataTableColumn<Item>> = [name, group, owner, count, note, actions];

type Setup = {
  readonly layout?: DataTableLayout | undefined;
  readonly columns?: ReadonlyArray<DataTableColumn<Item>>;
  readonly rows?: readonly Item[];
  readonly selection?: boolean;
  /** The table is given no `onLayoutChange`: it can only draw the layout. */
  readonly readOnly?: boolean;
  /** The owner does not take what the table tells it (it keeps the layout it has). */
  readonly ignore?: boolean;
  readonly sorting?: boolean;
  /** Another window changed the layout: the table is given this, over the layout its owner holds. */
  readonly remote?: DataTableLayout | undefined;
};

const selection: DataTableProps<Item>['selection'] = {
  selected: new Set(),
  onToggle: () => undefined,
  label: (row) => `Select ${row.name}`,
};

function Harness({
  setup,
  changes,
  onCommit,
}: {
  readonly setup: Setup;
  readonly changes: DataTableLayout[];
  readonly onCommit: () => void;
}): ReactElement {
  const [layout, setLayout] = useState(setup.layout);
  return (
    <Profiler id="table" onRender={onCommit}>
      <DataTable
        label="Items"
        rows={setup.rows ?? ROWS}
        getRowKey={getRowKey}
        columns={setup.columns ?? columns}
        layout={setup.remote ?? layout}
        {...(setup.readOnly === true
          ? {}
          : {
              onLayoutChange: (next: DataTableLayout) => {
                changes.push(next);
                if (setup.ignore !== true) {
                  setLayout(next);
                }
              },
            })}
        {...(setup.selection === true ? { selection } : {})}
        {...(setup.sorting === true
          ? {
              sort: { column: 'name', direction: 'ascending' as const },
              onSortChange: () => undefined,
            }
          : {})}
        rowsAreImmutable
      />
    </Profiler>
  );
}

const ROWS = items(400);
/** The rows with one group whose name is longer than the rest, in a row that is mounted: 29 characters, 203 px, and the 10 px inset after it. */
const LONG_GROUP = 'group-with-a-rather-long-name';
const LONG_ROWS = ROWS.map((row, index) => (index === 2 ? { ...row, group: LONG_GROUP } : row));
const LONG_FIT = LONG_GROUP.length * 7 + 10;

type Mounted = {
  readonly view: RenderResult;
  /** What the table told its owner, in order. */
  readonly changes: DataTableLayout[];
  readonly container: HTMLElement;
  /** The commits of the table since the mount, or since `settle`. */
  readonly commits: () => number;
  /** What has happened so far is the mount's: the counts start again. */
  readonly settle: () => void;
  readonly set: (next: Setup) => void;
};

function mount(setup: Setup = {}): Mounted {
  let commits = 0;
  const changes: DataTableLayout[] = [];
  const onCommit = () => {
    commits += 1;
  };

  const view = render(<Harness setup={setup} changes={changes} onCommit={onCommit} />);
  return {
    view,
    changes,
    container: view.container,
    commits: () => commits,
    settle: () => {
      commits = 0;
      nameCells = 0;
      changes.length = 0;
    },
    set: (next: Setup) => {
      view.rerender(<Harness setup={next} changes={changes} onCommit={onCommit} />);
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

const cols = (container: HTMLElement) => [...container.querySelectorAll<HTMLElement>('col')];
const tableOf = (container: HTMLElement) =>
  defined(container.querySelector<HTMLElement>('table'), 'table');
const committed = (col: Element) =>
  Number(/--_width:\s*(\d+)px/.exec(col.getAttribute('style') ?? '')?.[1]);
/** What the screen shows of each column: the width a drag wrote by hand, else the one the last commit gave. */
const shown = (container: HTMLElement) =>
  cols(container).map((col) =>
    col.style.width === '' ? committed(col) : Number.parseFloat(col.style.width),
  );
const drawn = (container: HTMLElement) => cols(container).map(committed);
const written = (container: HTMLElement) => cols(container).map((col) => col.style.width);
const sum = (values: readonly number[]) => values.reduce((total, value) => total + value, 0);
const headerIds = ['name', 'group', 'owner', 'count', 'note', 'actions'] as const;
/** The slot of a column among the `<col>`s: the selection column, when there is one, is slot 0. */
const slotOf = (id: (typeof headerIds)[number], withSelection = false) =>
  headerIds.indexOf(id) + (withSelection ? 1 : 0);
const handleOf = (container: HTMLElement, id: string) =>
  defined(container.querySelector<HTMLElement>(`[data-ov-resize="${id}"]`), `handle of ${id}`);
const handles = (container: HTMLElement) =>
  [...container.querySelectorAll<HTMLElement>('[data-ov-resize]')].map((handle) =>
    handle.getAttribute('data-ov-resize'),
  );
const status = (container: HTMLElement) => container.querySelector('[aria-live]')?.textContent;
const pinsOf = (container: HTMLElement) =>
  [...container.querySelectorAll('thead th')].map((header) => header.getAttribute('data-ov-pin'));

// ---- what the person does --------------------------------------------------------------------------------------------------------------------

const pointer = (
  type: string,
  target: Element,
  init: PointerEventInit = {},
  { run = true }: { run?: boolean } = {},
) => {
  const event = new PointerEvent(type, {
    bubbles: true,
    cancelable: true,
    pointerId: 1,
    pointerType: 'mouse',
    isPrimary: true,
    button: 0,
    ...init,
  });
  act(() => {
    target.dispatchEvent(event);
    if (run) {
      runFrames();
    }
  });
  return event;
};

const press = (handle: Element, x: number) => pointer('pointerdown', handle, { clientX: x });
const moveTo = (handle: Element, x: number, options?: { run?: boolean }) =>
  pointer('pointermove', handle, { clientX: x }, options);
/** The release: React commits at the end of the event; the frame that follows it is the next the page draws. */
const release = (handle: Element, x: number) =>
  pointer('pointerup', handle, { clientX: x }, { run: false });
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

const widthsOf = (change: DataTableLayout | undefined) => change?.widths;
/** A `style` attribute as React wrote it: with the `width` a drag writes by hand left out (`--_width` is a custom property, a different name). */
const unwritten = (style: string | null) =>
  (style ?? '')
    .split(';')
    .map((entry) => entry.trim())
    .filter((entry) => entry !== '' && !entry.startsWith('width:'))
    .join('; ');

describe('the handles', () => {
  it('are drawn only for a table that can keep what they change: with `onLayoutChange`; `layout` alone is read-only', () => {
    const readOnly = mount({ layout: { widths: { group: 200 } }, readOnly: true });
    expect(handles(readOnly.container)).toEqual([]);
    expect(readOnly.container.querySelector('[aria-live]')).toBeNull();
    readOnly.view.unmount();

    const resizable = mount();
    expect(handles(resizable.container)).not.toEqual([]);
  });

  it('are on the columns the person may size: not the selection column, not the commands that end the row, not a column that says it cannot be resized', () => {
    const locked: DataTableColumn<Item> = {
      ...group,
      id: 'locked',
      header: 'Locked',
      resizable: false,
    };
    const list = [name, group, locked, owner, count, note, actions];
    const table = mount({ columns: list, selection: true });
    expect(handles(table.container)).toEqual(['name', 'group', 'owner', 'count', 'note']);
    // The selection column's header cell has no handle; every other handle is inside the header cell of its column.
    const [first] = table.container.querySelectorAll('thead th');
    expect(first?.querySelector('[data-ov-resize]')).toBeNull();
    for (const id of handles(table.container)) {
      expect(handleOf(table.container, defined(id, 'id')).closest('th')?.tagName).toBe('TH');
    }
  });

  it('are named for their column and say how the keys work, each a button that is a Tab stop', () => {
    const table = mount();
    for (const id of handles(table.container)) {
      const handle = handleOf(table.container, defined(id, 'id'));
      expect(handle.tagName).toBe('BUTTON');
      expect(handle.getAttribute('type')).toBe('button');
      expect(handle.tabIndex).toBe(0);
      expect(handle.hasAttribute('disabled')).toBe(false);
      expect(handle.getAttribute('aria-description')).toBe(
        'Left and Right adjust width by 8 pixels. Shift changes by 32 pixels. Enter, Home or a double click fits the column to its content. Delete or Backspace returns it to its automatic width.',
      );
    }

    expect(handleOf(table.container, 'group').getAttribute('aria-label')).toBe(
      'Resize Group column',
    );
    expect(handleOf(table.container, 'owner').getAttribute('aria-label')).toBe(
      'Resize Owner of the work column',
    );
  });

  it('follow the control that sorts, in the header cell, so that Tab reaches the sort and then the edge', () => {
    const table = mount({ sorting: true });
    const cell = defined(handleOf(table.container, 'group').closest('th'), 'header cell');
    const order = [...cell.querySelectorAll('button')].map(
      (button) => button.getAttribute('data-ov-resize') ?? 'sort',
    );
    expect(order).toEqual(['sort', 'group']);
  });

  it('keep the name of the header cell they are in: a cell is named from what is in it, and the handle is not part of the name of its column', () => {
    const table = mount({ sorting: true });
    expect(table.container.querySelector('th[aria-label="Group"]')?.getAttribute('aria-sort')).toBe(
      'none',
    );
    const read = mount({ readOnly: true, sorting: true });
    expect(read.container.querySelector('th[aria-label]')).toBeNull();
  });

  it('leave a table with no accessibility violation', async () => {
    const table = mount({ sorting: true, layout: { widths: { group: 200 } } });
    const result = await axe.run(table.container, {
      rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
    });
    expect(
      result.violations.map(
        (violation) =>
          `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`,
      ),
    ).toEqual([]);
  });

  it('have one live region for the table that tells what a key did, and one set of listeners however many columns there are', () => {
    const listeners = (list: ReadonlyArray<DataTableColumn<Item>>) => {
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
        const table = mount({ columns: list });
        expect(table.container.querySelectorAll('[aria-live]')).toHaveLength(1);
        table.view.unmount();
      } finally {
        EventTarget.prototype.addEventListener = original;
      }

      return added;
    };

    expect(listeners([name, group, actions])).toBe(listeners(columns));
  });
});

describe('a drag with the pointer', () => {
  it('commits nothing and renders no row in 30 steps: the plan is written to the columns of the table, a frame at a time', () => {
    const table = mount();
    const start = drawn(table.container);
    const handle = handleOf(table.container, 'group');
    table.settle();

    press(handle, 500);
    for (let step = 1; step <= 30; step += 1) {
      moveTo(handle, 500 + step * 4);
    }

    expect(table.commits()).toBe(0);
    expect(nameCells).toBe(0);
    expect(table.changes).toEqual([]);
    const during = shown(table.container);
    expect(during[slotOf('group')]).toBe((start[slotOf('group')] ?? 0) + 120);
    // The text columns that were not dragged give up what the dragged one took, and the table still fits its container.
    expect(during[slotOf('name')]).toBeLessThan(start[slotOf('name')] ?? 0);
    expect(during[slotOf('owner')]).toBeLessThan(start[slotOf('owner')] ?? 0);
    expect(sum(during)).toBe(1117);
    // The columns that are fixed did not move; what the last commit drew is what React still holds.
    expect([during[slotOf('count')], during[slotOf('note')], during[slotOf('actions')]]).toEqual([
      72, 80, 40,
    ]);
    expect(drawn(table.container)).toEqual(start);
    release(handle, 620);
  });

  it('writes widths and nothing else: no custom property, no pin offset, nothing on the page or the body (B7)', () => {
    const table = mount({ selection: true });
    const styles = () => [
      unwritten(tableOf(table.container).getAttribute('style')),
      ...cols(table.container).map((col) => unwritten(col.getAttribute('style'))),
    ];
    const before = styles();
    const setProperty = vi.spyOn(CSSStyleDeclaration.prototype, 'setProperty');
    const records: MutationRecord[] = [];
    const observer = new MutationObserver((list) => records.push(...list));
    observer.observe(document.documentElement, { attributes: true });
    observer.observe(document.body, { attributes: true });
    const handle = handleOf(table.container, 'name');
    press(handle, 300);
    moveTo(handle, 360);
    moveTo(handle, 420);
    expect(written(table.container).some((width) => width !== '')).toBe(true);
    // The custom properties React wrote, the pin offsets among them, are as they were, and none was written.
    expect(styles()).toEqual(before);
    expect(setProperty.mock.calls.filter(([property]) => property.startsWith('--'))).toEqual([]);
    setProperty.mockRestore();
    observer.takeRecords().forEach((record) => records.push(record));
    observer.disconnect();
    expect(records).toEqual([]);
    expect(document.body.style.cursor).toBe('');
    release(handle, 420);
  });

  it('holds the pointer with the handle from the press to the release: the moves and the release reach it wherever the pointer goes', () => {
    const table = mount();
    const handle = handleOf(table.container, 'group');
    press(handle, 500);
    expect(captured).toEqual([[handle, 1]]);
    expect(released).toEqual([]);
    moveTo(handle, 540);
    release(handle, 540);
    expect(released).toEqual([[handle, 1]]);
  });

  it('draws the last position of the pointer once a frame, not every move', () => {
    const table = mount();
    const start = drawn(table.container);
    const handle = handleOf(table.container, 'group');
    press(handle, 500);
    moveTo(handle, 510, { run: false });
    moveTo(handle, 530, { run: false });
    moveTo(handle, 560, { run: false });
    expect(written(table.container).every((width) => width === '')).toBe(true);
    expect(frames.size).toBe(1);
    frame();
    expect(shown(table.container)[slotOf('group')]).toBe((start[slotOf('group')] ?? 0) + 60);
    release(handle, 560);
  });

  it('commits once at the release, tells the owner the new width with the rest of its layout, and still renders no row', () => {
    const layout: DataTableLayout = {
      order: ['name', 'group', 'owner', 'count', 'note', 'actions'],
      hidden: ['note'],
      widths: { owner: 260 },
    };
    const table = mount({ layout });
    const start = drawn(table.container);
    const handle = handleOf(table.container, 'group');
    table.settle();
    press(handle, 500);
    moveTo(handle, 560);
    moveTo(handle, 620);
    const during = shown(table.container);
    release(handle, 620);

    // The order is told as the chooser writes it: the commands column that ends the row is not one of the ids.
    expect(table.changes).toEqual([
      {
        ...layout,
        order: ['name', 'group', 'owner', 'count', 'note'],
        widths: { owner: 260, group: (start[slotOf('group')] ?? 0) + 120 },
      },
    ]);
    expect(table.commits()).toBe(1);
    expect(nameCells).toBe(0);
    // What the commit drew is what the drag showed: nothing jumps when the hand-written widths go.
    expect(written(table.container).every((width) => width === '')).toBe(true);
    expect(tableOf(table.container).style.width).toBe('');
    expect(drawn(table.container).filter((_, slot) => slot !== slotOf('note') - 1)).toEqual(
      during.filter((_, slot) => slot !== slotOf('note') - 1),
    );
  });

  it('shows at the release the width the pointer is at, though no frame has run since it moved', () => {
    const table = mount();
    const start = drawn(table.container);
    const handle = handleOf(table.container, 'group');
    press(handle, 500);
    moveTo(handle, 540, { run: false });
    release(handle, 575);
    expect(widthsOf(table.changes[0])).toEqual({ group: (start[slotOf('group')] ?? 0) + 75 });
    expect(drawn(table.container)[slotOf('group')]).toBe((start[slotOf('group')] ?? 0) + 75);
  });

  it('enables sticky cells when a drag overflows, then restores fitting cells on cancel or resize', () => {
    const { container } = mount({ selection: true });
    const table = tableOf(container);
    const fits = () => table.matches('[data-ov-fits]:not([data-ov-drag-overflow])');
    expect(fits()).toBe(true);
    const handle = handleOf(container, 'owner');
    press(handle, 400);
    moveTo(handle, 1800);
    expect(sum(shown(container))).toBeGreaterThan(regionWidth);
    expect(fits()).toBe(false);
    fireEvent.keyDown(handle, { key: 'Escape' });
    expect(fits()).toBe(true);
    resizeRegion(400);
    expect(fits()).toBe(false);
    resizeRegion(1500);
    expect(fits()).toBe(true);
  });

  it('writes the width of the table too, when the columns no longer fit and it scrolls', () => {
    regionWidth = 700;
    const table = mount({ selection: true });
    const handle = handleOf(table.container, 'owner');
    const start = drawn(table.container);
    const props = unwritten(tableOf(table.container).getAttribute('style'));
    press(handle, 400);
    moveTo(handle, 800);
    const during = shown(table.container);
    expect(during[slotOf('owner', true)]).toBe((start[slotOf('owner', true)] ?? 0) + 400);
    expect(sum(during)).toBeGreaterThan(700);
    expect(tableOf(table.container).style.width).toBe(`${sum(during)}px`);
    // The table's own custom properties, its pin offsets among them, are what the last commit wrote: the pinned columns do not move until the release.
    expect(unwritten(tableOf(table.container).getAttribute('style'))).toBe(props);
    release(handle, 800);
    expect(tableOf(table.container).style.width).toBe('');
    expect(tableOf(table.container).getAttribute('style')).toContain(
      `--_table-width: ${sum(during)}px`,
    );
    expect(drawn(table.container)).toEqual(during);
  });

  it('leaves no width written by hand once the commit of the release has come, and none after the container changes size either', () => {
    const table = mount();
    const handle = handleOf(table.container, 'group');
    press(handle, 500);
    moveTo(handle, 600);
    release(handle, 600);
    expect(written(table.container).every((width) => width === '')).toBe(true);

    resizeRegion(900);
    expect(written(table.container).every((width) => width === '')).toBe(true);
    expect(sum(drawn(table.container))).toBe(900);
  });

  it('puts the table back as the commit drew it when the owner does not take the width: at the next frame, with no commit, and a later resize of the container still reaches every column', () => {
    const table = mount({ ignore: true });
    const start = drawn(table.container);
    const handle = handleOf(table.container, 'group');
    table.settle();
    press(handle, 500);
    moveTo(handle, 600);
    release(handle, 600);
    expect(table.changes).toHaveLength(1);
    expect(table.commits()).toBe(0);
    frame();
    expect(written(table.container).every((width) => width === '')).toBe(true);
    expect(shown(table.container)).toEqual(start);

    resizeRegion(900);
    expect(written(table.container).every((width) => width === '')).toBe(true);
    expect(sum(drawn(table.container))).toBe(900);
  });

  it('is not taken back by a commit that comes in the middle of it: the rows of the table change while the pointer is down', () => {
    const table = mount();
    const handle = handleOf(table.container, 'group');
    press(handle, 500);
    moveTo(handle, 560);
    const during = shown(table.container);
    table.set({ rows: items(401) });
    expect(shown(table.container)).toEqual(during);
    moveTo(handle, 580);
    expect(shown(table.container)[slotOf('group')]).toBe((during[slotOf('group')] ?? 0) + 20);
    release(handle, 580);
  });

  it('ends when the table stops being resizable in the middle of it: the handles go, the columns are as the last commit drew them and nothing is told', () => {
    const table = mount();
    const start = drawn(table.container);
    const handle = handleOf(table.container, 'group');
    press(handle, 500);
    moveTo(handle, 600);
    expect(written(table.container).some((width) => width !== '')).toBe(true);
    table.set({ readOnly: true });
    expect(handles(table.container)).toEqual([]);
    expect(written(table.container).every((width) => width === '')).toBe(true);
    expect(shown(table.container)).toEqual(start);
    expect(table.changes).toEqual([]);
    expect(frames.size).toBe(0);
  });

  it('takes a second drag after the first, from the width the first left', () => {
    const table = mount();
    const handle = handleOf(table.container, 'group');
    const start = drawn(table.container);
    press(handle, 500);
    moveTo(handle, 560);
    release(handle, 560);
    frame();
    press(handle, 560);
    moveTo(handle, 600);
    release(handle, 600);
    expect(table.changes.map(widthsOf)).toEqual([
      { group: (start[slotOf('group')] ?? 0) + 60 },
      { group: (start[slotOf('group')] ?? 0) + 100 },
    ]);
  });

  it('has the width of the column given a layout with no `layout` of its own: the table tells the owner what it knows', () => {
    const table = mount({ layout: undefined });
    const start = drawn(table.container);
    const handle = handleOf(table.container, 'owner');
    press(handle, 500);
    moveTo(handle, 530);
    release(handle, 530);
    // What the table knows of the choice is the order it draws and what is hidden by default: a width goes with them, never alone (see "a width is not a place").
    expect(table.changes).toEqual([
      {
        order: ['name', 'group', 'owner', 'count', 'note'],
        hidden: [],
        widths: { owner: (start[slotOf('owner')] ?? 0) + 30 },
      },
    ]);
  });

  it('is only for the primary button: a press with another is not a drag, and is left to the browser (a menu)', () => {
    const table = mount();
    const handle = handleOf(table.container, 'group');
    expect(pointer('pointerdown', handle, { clientX: 500, button: 2 }).defaultPrevented).toBe(
      false,
    );
    expect(
      pointer('pointerdown', handle, { clientX: 500, isPrimary: false, pointerId: 2 })
        .defaultPrevented,
    ).toBe(false);
    expect(captured).toEqual([]);
    moveTo(handle, 560);
    expect(written(table.container).every((width) => width === '')).toBe(true);
  });

  it('cancels the press, as every handle of the kit does (base.css): the drag does not select the text beside it', () => {
    const table = mount();
    expect(press(handleOf(table.container, 'group'), 500).defaultPrevented).toBe(true);
  });
});

describe('a drag whose column or pointer goes', () => {
  const escapeOn = (target: EventTarget) => {
    const seen = vi.fn();
    document.body.addEventListener('keydown', seen);
    act(() => {
      target.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }),
      );
    });
    document.body.removeEventListener('keydown', seen);
    return seen;
  };

  it('ends when a commit hides the column in the middle of it (another window did): the widths written by hand go, nothing is told, and the next Escape on the page is not taken', () => {
    const table = mount();
    const handle = handleOf(table.container, 'group');
    table.settle();
    press(handle, 500);
    moveTo(handle, 600);
    expect(written(table.container).some((width) => width !== '')).toBe(true);

    table.set({
      remote: { order: ['name', 'group', 'owner', 'count', 'note'], hidden: ['group'] },
    });
    expect(handle.isConnected).toBe(false);
    expect(handles(table.container)).toEqual(['name', 'owner', 'count', 'note']);
    expect(written(table.container).every((width) => width === '')).toBe(true);
    expect(tableOf(table.container).style.width).toBe('');
    expect(table.changes).toEqual([]);
    expect(frames.size).toBe(0);

    // The drag does not hold the Escape key any more: the next one goes where it was meant to.
    expect(escapeOn(document.body)).toHaveBeenCalledTimes(1);
    // Nor does a container that changes size find the old plan's widths: every column follows the commit.
    resizeRegion(900);
    expect(written(table.container).every((width) => width === '')).toBe(true);
    expect(sum(drawn(table.container))).toBe(900);
  });

  it('ends when the browser takes the pointer from the handle (lostpointercapture): like a cancelled pointer, the table is as the last commit drew it and nothing is told', () => {
    const table = mount();
    const start = drawn(table.container);
    const handle = handleOf(table.container, 'group');
    table.settle();
    press(handle, 500);
    moveTo(handle, 620);
    expect(shown(table.container)).not.toEqual(start);

    pointer('lostpointercapture', handle, { clientX: 620 });
    expect(shown(table.container)).toEqual(start);
    expect(written(table.container).every((width) => width === '')).toBe(true);
    expect(tableOf(table.container).style.width).toBe('');
    expect(table.changes).toEqual([]);
    expect(table.commits()).toBe(0);
    expect(frames.size).toBe(0);

    // What follows is not a drag: the handle moves nothing, and the next Escape on the page is not taken.
    moveTo(handle, 700);
    release(handle, 700);
    expect(shown(table.container)).toEqual(start);
    expect(table.changes).toEqual([]);
    expect(escapeOn(document.body)).toHaveBeenCalledTimes(1);
  });

  it('is not ended by the loss of the capture that follows its own release: the owner is told once', () => {
    const table = mount();
    const handle = handleOf(table.container, 'group');
    table.settle();
    press(handle, 500);
    moveTo(handle, 620);
    release(handle, 620);
    pointer('lostpointercapture', handle, { clientX: 620 });
    expect(table.changes).toHaveLength(1);
    expect(table.commits()).toBe(1);
  });
});

describe('a commit in the middle of a drag', () => {
  it('is drawn again at the next frame, though the pointer is still: a container that changes size leaves no width of the plan before it beside the ones of the commit', () => {
    const table = mount();
    const start = drawn(table.container);
    const handle = handleOf(table.container, 'group');
    press(handle, 500);
    moveTo(handle, 600);
    const dragged = (start[slotOf('group')] ?? 0) + 100;
    expect(shown(table.container)[slotOf('group')]).toBe(dragged);

    resizeRegion(900);
    frame();
    const during = shown(table.container);
    expect(during[slotOf('group')]).toBe(dragged);
    // The table still fits its container: the columns that were not dragged took what is left, from the plan the commit drew.
    expect(sum(during)).toBe(900);
    expect([during[slotOf('count')], during[slotOf('note')], during[slotOf('actions')]]).toEqual([
      72, 80, 40,
    ]);

    release(handle, 600);
    expect(widthsOf(table.changes[0])).toEqual({ group: dragged });
    expect(written(table.container).every((width) => width === '')).toBe(true);
    expect(sum(drawn(table.container))).toBe(900);
  });

  it('is drawn again when a column before the dragged one leaves: what was written for the slots of the plan before is not taken for the ones of the plan after', () => {
    const table = mount();
    const start = drawn(table.container);
    const handle = handleOf(table.container, 'owner');
    press(handle, 500);
    moveTo(handle, 600);
    const dragged = (start[slotOf('owner')] ?? 0) + 100;

    // Another window hides Group, which is before the column that is dragged: every slot after it is one earlier.
    table.set({
      remote: { order: ['name', 'group', 'owner', 'count', 'note'], hidden: ['group'] },
    });
    frame();
    const during = shown(table.container);
    expect(during).toHaveLength(5);
    expect(during[1]).toBe(dragged);
    expect(sum(during)).toBe(1117);

    release(handle, 600);
    expect(widthsOf(table.changes[0])).toEqual({ owner: dragged });
    // The layout the table is given is the other window's, which does not take the width: the next frame puts the table back as the last commit drew it.
    frame();
    expect(written(table.container).every((width) => width === '')).toBe(true);
    expect(sum(drawn(table.container))).toBe(1117);
  });

  it("is drawn again when the pointer moves after the commit, and the widths it draws are those of the commit's plan", () => {
    const table = mount();
    const start = drawn(table.container);
    const handle = handleOf(table.container, 'group');
    press(handle, 500);
    moveTo(handle, 560);
    resizeRegion(900);
    moveTo(handle, 600);
    const during = shown(table.container);
    expect(during[slotOf('group')]).toBe((start[slotOf('group')] ?? 0) + 100);
    expect(sum(during)).toBe(900);
    release(handle, 600);
  });
});

describe('a drag that ends where it began', () => {
  it('is a press and a release in one place: nothing is told to the owner, nothing is committed and no width stays written', () => {
    const table = mount();
    const handle = handleOf(table.container, 'group');
    table.settle();
    press(handle, 500);
    release(handle, 500);
    expect(table.changes).toEqual([]);
    expect(table.commits()).toBe(0);
    expect(written(table.container).every((width) => width === '')).toBe(true);
  });

  it('is a drag that goes out and comes back to the width it started at', () => {
    const table = mount();
    const handle = handleOf(table.container, 'group');
    table.settle();
    press(handle, 500);
    moveTo(handle, 600);
    expect(written(table.container).some((width) => width !== '')).toBe(true);
    moveTo(handle, 500);
    release(handle, 500);
    expect(table.changes).toEqual([]);
    expect(table.commits()).toBe(0);
    expect(written(table.container).every((width) => width === '')).toBe(true);
  });
});

describe('Escape and a cancelled pointer', () => {
  const escape = () => {
    act(() => {
      document.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }),
      );
    });
  };

  it('put the columns back as they were drawn and tell the owner nothing: not now, and not when the pointer is let go after', () => {
    const table = mount();
    const start = drawn(table.container);
    const handle = handleOf(table.container, 'group');
    table.settle();
    press(handle, 500);
    moveTo(handle, 620);
    expect(shown(table.container)).not.toEqual(start);
    escape();
    expect(shown(table.container)).toEqual(start);
    expect(written(table.container).every((width) => width === '')).toBe(true);
    expect(tableOf(table.container).style.width).toBe('');
    expect(released).toEqual([[handle, 1]]);

    moveTo(handle, 700);
    release(handle, 700);
    expect(shown(table.container)).toEqual(start);
    expect(table.changes).toEqual([]);
    expect(table.commits()).toBe(0);
    expect(frames.size).toBe(0);
  });

  it('are the same for a pointer the browser took back (pointercancel)', () => {
    const table = mount();
    const start = drawn(table.container);
    const handle = handleOf(table.container, 'group');
    table.settle();
    press(handle, 500);
    moveTo(handle, 620);
    pointer('pointercancel', handle, { clientX: 620 });
    expect(shown(table.container)).toEqual(start);
    expect(table.changes).toEqual([]);
    expect(table.commits()).toBe(0);
    expect(frames.size).toBe(0);
  });

  it('are nothing when no drag runs: Escape on a handle changes no width', () => {
    const table = mount();
    const handle = handleOf(table.container, 'group');
    table.settle();
    key(handle, 'Escape');
    expect(table.changes).toEqual([]);
    expect(table.commits()).toBe(0);
  });

  it('leave nothing pending when the table goes in the middle of a drag', () => {
    const table = mount();
    const handle = handleOf(table.container, 'group');
    press(handle, 500);
    moveTo(handle, 620, { run: false });
    expect(frames.size).toBe(1);
    table.view.unmount();
    expect(frames.size).toBe(0);
    escape();
  });
});

describe('the floors', () => {
  const dragTo = (table: Mounted, id: string, x: number) => {
    const handle = handleOf(table.container, id);
    press(handle, 600);
    moveTo(handle, x);
    const during = shown(table.container);
    release(handle, x);
    return during;
  };

  it('stop a text column at 72 px, and the identity column at 160 px', () => {
    const table = mount();
    const during = dragTo(table, 'group', -400);
    expect(during[slotOf('group')]).toBe(72);
    expect(table.changes.map(widthsOf)).toEqual([{ group: 72 }]);
    const identity = mount();
    const narrowed = dragTo(identity, 'name', -400);
    expect(narrowed[slotOf('name')]).toBe(160);
  });

  it('stop a column at what its header needs when that is more: a header is never cut', () => {
    const table = mount();
    dragTo(table, 'owner', -400);
    // "Owner of the work" is 17 characters at 7 px between two insets of 10 px.
    expect(widthsOf(table.changes[0])).toEqual({ owner: 17 * 7 + 10 + 10 });
  });

  it('let a fixed column grow and never shrink: it is the width it declares at the least', () => {
    const table = mount();
    const handle = handleOf(table.container, 'count');
    press(handle, 600);
    moveTo(handle, 300);
    expect(shown(table.container)[slotOf('count')]).toBe(72);
    release(handle, 300);
    expect(table.changes).toEqual([]);

    table.settle();
    press(handle, 600);
    moveTo(handle, 650);
    release(handle, 650);
    expect(table.changes.map(widthsOf)).toEqual([{ count: 122 }]);
  });
});

describe('the identity column', () => {
  it('is held to the width that keeps it pinned: dragged past it, it stops there, and the pinned set the commit draws is the one it had', () => {
    regionWidth = 700;
    const table = mount({ selection: true });
    const before = pinsOf(table.container);
    expect(before.slice(0, 3)).toEqual(['0', '1', null]);
    const handle = handleOf(table.container, 'name');
    press(handle, 400);
    moveTo(handle, 2400);
    const during = shown(table.container);
    release(handle, 2400);
    const given = defined(widthsOf(table.changes[0])?.name, 'width given');
    // 700 px, less the 96 px a pinned group leaves, the selection column (30) and the commands that end the row (40): the table scrolls at this width.
    expect(given).toBe(700 - 96 - 30 - 40);
    expect(during[slotOf('name', true)]).toBe(given);
    expect(pinsOf(table.container).slice(0, 3)).toEqual(before.slice(0, 3));
  });

  it('is unpinned one pixel past that width: what the cap is for', () => {
    regionWidth = 700;
    const table = mount({ selection: true });
    const handle = handleOf(table.container, 'name');
    press(handle, 400);
    moveTo(handle, 2400);
    release(handle, 2400);
    const cap = defined(widthsOf(table.changes[0])?.name, 'width given');
    table.view.unmount();

    const over = mount({ selection: true, layout: { widths: { name: cap + 1 } } });
    expect(pinsOf(over.container).slice(0, 3)).toEqual([null, null, null]);
  });

  it('is held at 800 px where the pinned group would hold more', () => {
    const table = mount();
    const handle = handleOf(table.container, 'name');
    press(handle, 400);
    moveTo(handle, 2400);
    release(handle, 2400);
    expect(widthsOf(table.changes[0])).toEqual({ name: 800 });
  });

  it('may turn the end pin on and the rows draw again for it: a release that makes the table scroll is one commit and each mounted row once', () => {
    const table = mount();
    const handle = handleOf(table.container, 'owner');
    const mounted = table.container.querySelectorAll('tbody > tr[data-ov-index]').length;
    expect(mounted).toBeGreaterThan(10);
    table.settle();
    press(handle, 500);
    moveTo(handle, 1300);
    release(handle, 1300);
    expect(table.commits()).toBe(1);
    expect(nameCells).toBe(mounted);
    expect(table.container.querySelector('thead th[data-ov-pin="end"]')).not.toBeNull();
  });
});

// The identity is the one text column, as in a list of objects whose other columns are fixed: once the person sizes it, no flexible column is left to take the room it gives up.
describe('a table whose identity is its only text column', () => {
  const lone: ReadonlyArray<DataTableColumn<Item>> = [name, count, note, actions];

  it('still fills its container after the first drag narrows the identity: the column between takes the room, and the last goes on ending the row, during the drag and after the commit', () => {
    const table = mount({ columns: lone });
    const start = drawn(table.container);
    expect(sum(start)).toBe(1117);
    const pins = pinsOf(table.container);
    const handle = handleOf(table.container, 'name');
    table.settle();
    press(handle, 600);
    moveTo(handle, 300);
    const during = shown(table.container);
    expect(during).toEqual([(start[0] ?? 0) - 300, (start[1] ?? 0) + 300, start[2], 40]);
    expect(sum(during)).toBe(1117);
    expect(tableOf(table.container).hasAttribute('data-ov-drag-overflow')).toBe(false);
    release(handle, 300);
    frame();
    expect(table.changes.map(widthsOf)).toEqual([{ name: (start[0] ?? 0) - 300 }]);
    expect(table.commits()).toBe(1);
    // The commit draws what the drag drew: nothing jumps at the release, and nothing is left empty at the end of the table.
    expect(drawn(table.container)).toEqual(during);
    expect(written(table.container)).toEqual(['', '', '', '']);
    expect(pinsOf(table.container)).toEqual(pins);
  });

  it('scrolls when the identity is dragged wider than the container, as before: the table is written wider and the drag overflows', () => {
    regionWidth = 900;
    const table = mount({ columns: lone });
    const pins = pinsOf(table.container);
    const handle = handleOf(table.container, 'name');
    press(handle, 400);
    moveTo(handle, 1400);
    const during = shown(table.container);
    expect(sum(during)).toBeGreaterThan(900);
    expect(tableOf(table.container).style.width).toBe(`${String(sum(during))}px`);
    expect(tableOf(table.container).hasAttribute('data-ov-drag-overflow')).toBe(true);
    release(handle, 1400);
    expect(table.changes.map(widthsOf)).toEqual([{ name: during[0] }]);
    expect(pinsOf(table.container).slice(0, 1)).toEqual(pins.slice(0, 1));
  });
});

describe('the identity column, with a column before it that narrowing it would pin', () => {
  const kind: DataTableColumn<Item> = {
    id: 'kind',
    header: 'Kind',
    fit: 'fixed',
    width: 60,
    cell: () => 'k',
  };
  const lead = [kind, name, group, owner, count, actions];
  // The selection column, then the column before the identity, then the identity.
  const NAME = 2;
  // 900 px: the selection column, 60 px of kind and 400 px of identity are over half of it, so only the selection column and the identity are pinned.
  const wide = () => {
    regionWidth = 900;
    return mount({ columns: lead, selection: true, layout: { widths: { name: 400 } } });
  };

  it('is sized from the width it has: a key moves it 8 px, it is not snapped to 160', () => {
    const table = wide();
    expect(pinsOf(table.container).slice(0, 4)).toEqual(['0', null, '2', null]);
    const handle = handleOf(table.container, 'name');
    table.settle();
    key(handle, 'ArrowRight');
    key(handle, 'ArrowLeft', { shiftKey: true });
    expect(table.changes.map(widthsOf)).toEqual([{ name: 408 }, { name: 376 }]);
  });

  it('is dragged from the width it has, and stops where narrowing it would pin the column before it: not at 160', () => {
    const table = wide();
    const handle = handleOf(table.container, 'name');
    press(handle, 600);
    moveTo(handle, 580);
    expect(shown(table.container)[NAME]).toBe(380);
    moveTo(handle, -400);
    // Half of 900 px holds the selection column, the column before the identity, which has its share of the room, and the identity down to 324 px.
    expect(shown(table.container)[NAME]).toBe(324);
    release(handle, -400);
    expect(table.changes.map(widthsOf)).toEqual([{ name: 324 }]);
    expect(pinsOf(table.container).slice(0, 4)).toEqual(['0', null, '2', null]);
  });
});

// The owner files what it is told column by column, and a column it names is one the person has SEEN: the table draws the ones it names first, in the order it names them, and the ones it does not name after the
// column declared before them. A width that names a column without the order names it first among the ones the person has seen, and the next column sized is put after it: sizing two columns moved them.
describe('a width is not a place', () => {
  const sizeBy = (table: Mounted, id: string, by: number) => {
    const handle = handleOf(table.container, id);
    press(handle, 500);
    moveTo(handle, 500 + by);
    release(handle, 500 + by);
    frame();
  };

  it('tells the owner the whole choice of columns with a width: the order the table draws, and what is hidden by default, hidden', () => {
    const hiddenByDefault: DataTableColumn<Item> = { ...note, defaultHidden: true };
    const table = mount({ columns: [name, group, owner, count, hiddenByDefault, actions] });
    sizeBy(table, 'owner', 30);
    expect(table.changes).toHaveLength(1);
    expect(table.changes[0]).toMatchObject({
      order: ['name', 'group', 'owner', 'count', 'note'],
      hidden: ['note'],
    });
    expect(Object.keys(table.changes[0]?.widths ?? {})).toEqual(['owner']);
    expect(handles(table.container)).toEqual(['name', 'group', 'owner', 'count']);
  });

  it('leaves every column where it was when two are sized in turn with the pointer: what the owner is told and what the table draws', () => {
    const table = mount();
    sizeBy(table, 'owner', 30);
    sizeBy(table, 'group', 40);
    expect(table.changes.map((change) => change.order)).toEqual([
      ['name', 'group', 'owner', 'count', 'note'],
      ['name', 'group', 'owner', 'count', 'note'],
    ]);
    expect(table.changes.map((change) => change.hidden)).toEqual([[], []]);
    expect(Object.keys(table.changes[1]?.widths ?? {}).sort()).toEqual(['group', 'owner']);
    expect(handles(table.container)).toEqual(['name', 'group', 'owner', 'count', 'note']);
  });

  it('is the same for the keys of a handle, and for a fit', () => {
    const table = mount();
    const group = handleOf(table.container, 'group');
    const count = handleOf(table.container, 'count');
    key(count, 'ArrowRight');
    key(group, 'ArrowRight', { shiftKey: true });
    key(count, 'Enter');
    expect(table.changes.map((change) => change.order)).toEqual([
      ['name', 'group', 'owner', 'count', 'note'],
      ['name', 'group', 'owner', 'count', 'note'],
      ['name', 'group', 'owner', 'count', 'note'],
    ]);
    // The fit gives the commands of the row the width their content needs, held to the width they declare: a fixed column only grows.
    expect(table.changes.at(-1)?.widths).toEqual({ group: expect.any(Number), count: 72 });
    expect(handles(table.container)).toEqual(['name', 'group', 'owner', 'count', 'note']);
  });

  it('keeps the order and the hidden columns the person chose, ids the table does not declare among them', () => {
    const layout: DataTableLayout = {
      order: ['name', 'owner', 'gone', 'group', 'note', 'count'],
      hidden: ['gone', 'count'],
    };
    const table = mount({ layout });
    sizeBy(table, 'group', 40);
    expect(table.changes).toHaveLength(1);
    expect(table.changes[0]).toMatchObject(layout);
    expect(table.changes[0]?.order).toBe(layout.order);
    expect(table.changes[0]?.hidden).toBe(layout.hidden);
    expect(handles(table.container)).toEqual(['name', 'owner', 'group', 'note']);
  });
});

describe('the keys of a handle', () => {
  it('move the edge 8 px with Left and Right and 32 with Shift, one change for each press, with no drag in it', () => {
    const table = mount();
    const start = drawn(table.container)[slotOf('group')] ?? 0;
    const handle = handleOf(table.container, 'group');
    table.settle();
    handle.focus();
    key(handle, 'ArrowRight');
    expect(table.changes.map(widthsOf)).toEqual([{ group: start + 8 }]);
    key(handle, 'ArrowRight', { shiftKey: true });
    key(handle, 'ArrowLeft');
    key(handle, 'ArrowLeft', { shiftKey: true });
    expect(table.changes.map(widthsOf)).toEqual([
      { group: start + 8 },
      { group: start + 40 },
      { group: start + 32 },
      { group: start },
    ]);
    expect(table.commits()).toBe(4);
    // A width the person gave by key is a width of the table's drawing like any: no row renders for it.
    expect(nameCells).toBe(0);
    expect(frames.size).toBe(0);
    expect(captured).toEqual([]);
    // The handle keeps the focus, so that the next key goes on from here.
    expect(document.activeElement).toBe(handle);
  });

  it('stop at the floor and at 800 px: a press that moves nothing tells the owner nothing', () => {
    const table = mount({ layout: { widths: { group: 76 } } });
    const handle = handleOf(table.container, 'group');
    table.settle();
    key(handle, 'ArrowLeft', { shiftKey: true });
    expect(table.changes.map(widthsOf)).toEqual([{ group: 72 }]);
    key(handle, 'ArrowLeft');
    expect(table.changes).toHaveLength(1);

    const wide = mount({ layout: { widths: { group: 792 } } });
    const other = handleOf(wide.container, 'group');
    wide.settle();
    key(other, 'ArrowRight', { shiftKey: true });
    expect(wide.changes.map(widthsOf)).toEqual([{ group: 800 }]);
    key(other, 'ArrowRight');
    expect(wide.changes).toHaveLength(1);
  });

  it('fit the column to its widest rendered cell with Enter, with Home and with a double click: the width the person gave becomes it, the others are kept', () => {
    const layout: DataTableLayout = { widths: { group: 300, owner: 260 } };
    for (const act of [
      (handle: Element) => key(handle, 'Enter'),
      (handle: Element) => key(handle, 'Home'),
      (handle: Element) => fireEvent.doubleClick(handle),
    ]) {
      const table = mount({ layout, rows: LONG_ROWS });
      const handle = handleOf(table.container, 'group');
      table.settle();
      act(handle);
      expect(table.changes).toEqual([
        {
          order: ['name', 'group', 'owner', 'count', 'note'],
          hidden: [],
          widths: { owner: 260, group: LONG_FIT },
        },
      ]);
      expect(table.commits()).toBe(1);
      table.view.unmount();
    }
  });

  it('fit a column the person never sized: one change with the width its content needs, the pinned set kept, and a second fit finds the same width and tells nothing', () => {
    const table = mount({ rows: LONG_ROWS, selection: true });
    const pins = pinsOf(table.container);
    const handle = handleOf(table.container, 'group');
    table.settle();
    fireEvent.doubleClick(handle);
    expect(table.changes.map(widthsOf)).toEqual([{ group: LONG_FIT }]);
    expect(table.commits()).toBe(1);
    expect(nameCells).toBe(0);
    expect(drawn(table.container)[slotOf('group', true)]).toBe(LONG_FIT);
    expect(pinsOf(table.container)).toEqual(pins);
    fireEvent.doubleClick(handle);
    key(handle, 'Enter');
    expect(table.changes).toHaveLength(1);
  });

  it('fit a column no narrower than its floor, which holds its header: short content does not cut the header', () => {
    const table = mount();
    fireEvent.doubleClick(handleOf(table.container, 'owner'));
    // "Owner of the work" is 17 characters at 7 px between two insets of 10 px; every owner is 7 characters.
    expect(table.changes.map(widthsOf)).toEqual([{ owner: 17 * 7 + 10 + 10 }]);
  });

  it('say the new width and the fit in the live region of the table', () => {
    const table = mount({ layout: { widths: { group: 200 } } });
    const handle = handleOf(table.container, 'group');
    key(handle, 'ArrowRight', { shiftKey: true });
    expect(status(table.container)).toBe('Group column width 232 pixels');
    key(handle, 'ArrowLeft');
    expect(status(table.container)).toBe('Group column width 224 pixels');
    key(handle, 'Enter');
    expect(status(table.container)).toBe('Group column fitted to its content, 72 pixels');
  });

  it('leave a key that is something else alone: a modifier, another key, a press on a column that has no handle', () => {
    const table = mount();
    const handle = handleOf(table.container, 'group');
    table.settle();
    for (const init of [{ ctrlKey: true }, { metaKey: true }, { altKey: true }]) {
      const event = key(handle, 'ArrowRight', init);
      expect(event.defaultPrevented).toBe(false);
    }

    expect(key(handle, 'ArrowUp').defaultPrevented).toBe(false);
    expect(key(handle, ' ').defaultPrevented).toBe(false);
    expect(table.changes).toEqual([]);
    // A handled key is not the browser's: the arrow would scroll the region sideways.
    expect(key(handle, 'ArrowRight').defaultPrevented).toBe(true);
  });
});

// A fit that measures boxes: each node says its own rect in `data-box` ("left width height") and the rect of its text in `data-text`, and a cell is as wide as the column is drawn.
describe('what a fit measures', () => {
  const own = Object.getOwnPropertyDescriptor(Element.prototype, 'getBoundingClientRect');
  const rect = (spec: string | null | undefined, height = 16) => {
    const [left = 0, width = 0, tall = width > 0 ? height : 0] = (spec ?? '')
      .split(' ')
      .filter(Boolean)
      .map(Number);
    return {
      x: left,
      y: 0,
      left,
      top: 0,
      right: left + width,
      bottom: tall,
      width,
      height: tall,
      toJSON: () => ({}),
    };
  };

  beforeEach(() => {
    Object.defineProperty(Element.prototype, 'getBoundingClientRect', {
      configurable: true,
      value(this: Element) {
        if (this.tagName === 'TD') {
          const at = [...(this.parentElement?.children ?? [])].indexOf(this);
          const col = this.closest('table')?.querySelectorAll('col')[at];
          return rect(`0 ${col === undefined ? 0 : committed(col)}`);
        }

        return rect(this.getAttribute('data-box'));
      },
    });
    Object.defineProperty(Range.prototype, 'getBoundingClientRect', {
      configurable: true,
      value(this: Range) {
        return rect(this.startContainer.parentElement?.getAttribute('data-text'));
      },
    });
  });
  afterEach(() => {
    if (own === undefined) {
      Reflect.deleteProperty(Element.prototype, 'getBoundingClientRect');
    } else {
      Object.defineProperty(Element.prototype, 'getBoundingClientRect', own);
    }
  });

  const fitted = (column: DataTableColumn<Item>) => {
    const table = mount({ columns: [name, column, note, actions] });
    fireEvent.doubleClick(handleOf(table.container, column.id));
    return table.changes.map(widthsOf);
  };

  it('adds what a clipped text hides to what stands after it: a mark keeps its width and its gap', () => {
    const cell = () => (
      <span data-box="10 80">
        <span data-box="10 60" data-text="10 200">
          a long name
        </span>
        <svg data-box="74 12" />
      </span>
    );
    // The name hides 140 px; the mark ends at 86 and so at 226 once the name is whole.
    expect(fitted({ ...group, cell })).toEqual([{ group: 236 }]);
  });

  it('takes no room for a word that is visually hidden', () => {
    const cell = () => (
      <>
        <span data-box="10 100" data-text="10 100">
          a name
        </span>
        <span data-box="500 1 1" data-text="500 600">
          said aloud
        </span>
      </>
    );
    expect(fitted({ ...group, cell })).toEqual([{ group: 120 }]);
  });

  it('grows an end-aligned column whose line is too long, which the engine starts at the start edge', () => {
    const cell = () => <span data-text="10 180">1,234,567,890,123,456</span>;
    expect(fitted({ ...count, cell })).toEqual([{ count: 200 }]);
  });

  it('counts a meter at the least its track takes, not at the width the column has now', () => {
    const cell = () => (
      <div data-ov-part="meter" data-box="10 280">
        <span data-ov-part="track" data-box="10 244" style={{ minWidth: 60 }}>
          <span data-box="10 244" />
        </span>
        <span data-ov-part="value" data-box="262 28" data-text="262 28">
          4 Gi
        </span>
      </div>
    );
    // 60 px of track, 8 px of gap, 28 px of value and two insets.
    expect(fitted({ ...group, width: undefined, cell })).toEqual([{ group: 116 }]);
  });

  it('counts the hidden part of a name drawn by the stylesheet', () => {
    const cell = () => (
      <span data-box="10 90">
        <span
          ref={(element) => {
            if (element !== null) {
              Object.defineProperties(element, {
                scrollWidth: { configurable: true, value: 150 },
                clientWidth: { configurable: true, value: 50 },
              });
            }
          }}
          data-box="10 50"
        />
        <span data-box="60 40" />
      </span>
    );
    expect(fitted({ ...group, cell })).toEqual([{ group: 210 }]);
  });
});

describe('a fit with nothing to measure', () => {
  it('changes nothing while no row is mounted, and says so', () => {
    const table = mount({ rows: [] });
    fireEvent.doubleClick(handleOf(table.container, 'group'));
    expect(table.changes).toEqual([]);
    expect(status(table.container)).toBe('Group column has no content to fit');
  });
});

describe('back to an automatic width', () => {
  it('drops the stored width with Delete or Backspace on the handle, says so, and keeps the others', () => {
    for (const pressed of ['Delete', 'Backspace']) {
      const table = mount({ layout: { widths: { group: 300, owner: 260 } } });
      const handle = handleOf(table.container, 'group');
      table.settle();
      expect(key(handle, pressed).defaultPrevented).toBe(true);
      expect(table.changes.map(widthsOf)).toEqual([{ owner: 260 }]);
      expect(status(table.container)).toBe('Group column width is automatic');
      key(handle, pressed);
      expect(table.changes).toHaveLength(1);
      table.view.unmount();
    }
  });

  it('is named in the hint of the handle', () => {
    expect(handleOf(mount().container, 'group').getAttribute('aria-description')).toContain(
      'Delete or Backspace returns it to its automatic width.',
    );
  });
});

describe('a column that fills the table', () => {
  // Every column is sized, so the last of them takes the rest: 1117 - 300 - 150 - 150 - 72 - 40 = 405 for Note, stored as 150.
  const layout: DataTableLayout = {
    widths: { name: 300, group: 150, owner: 150, count: 72, note: 150 },
  };

  it('keeps the stored width for a key, a fit or a drag that would change nothing drawn, and says what is drawn', () => {
    const table = mount({ layout });
    const handle = handleOf(table.container, 'note');
    table.settle();
    key(handle, 'ArrowLeft');
    expect(status(table.container)).toBe('Note column fills the table at 405 pixels');
    key(handle, 'Enter');
    expect(status(table.container)).toBe('Note column fills the table at 405 pixels');
    press(handle, 500);
    moveTo(handle, 400);
    release(handle, 400);
    frame();
    expect(table.changes).toEqual([]);
    expect(written(table.container).every((width) => width === '')).toBe(true);
  });

  it('is made wider from the width it is drawn at', () => {
    const table = mount({ layout });
    key(handleOf(table.container, 'note'), 'ArrowRight');
    expect(table.changes.map((change) => change.widths?.note)).toEqual([413]);
    expect(status(table.container)).toBe('Note column width 413 pixels');
  });
});

describe('a column that cannot be resized', () => {
  it('is not the one that takes the rest of the table', () => {
    const locked: DataTableColumn<Item> = { ...note, resizable: false };
    const table = mount({
      columns: [name, count, locked, actions],
      layout: { widths: { name: 300 } },
    });
    // Count takes it: 1117 - 300 - 80 - 40.
    expect(drawn(table.container)).toEqual([300, 697, 80, 40]);
  });
});
