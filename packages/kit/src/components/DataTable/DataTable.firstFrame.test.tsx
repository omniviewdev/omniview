import { render } from '@testing-library/react';
import { Profiler } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn } from './types';

type Row = { readonly name: string };

const COLUMNS: ReadonlyArray<DataTableColumn<Row>> = [
  { id: 'name', header: 'Name', fit: 'id', cell: (row) => row.name, text: (row) => row.name },
  { id: 'source', header: 'Source', fit: 'fixed', width: 144, givesWay: true, cell: () => 'rules' },
  { id: 'target', header: 'Target', fit: 'fixed', width: 200, cell: () => 'node-1' },
];
const ROWS = [{ name: 'Not ready' }];

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

// The browser paints after the resize callbacks and the microtasks they queue, and before any task: what is not on the page by then is
// painted at the width the table had.
describe('a table whose own width jumps', () => {
  it('has its columns, and those that give way, for the new width before the frame is painted', async () => {
    let room = 900;
    const observers: ResizeObserverCallback[] = [];
    vi.stubGlobal('ResizeObserver', function stub(callback: ResizeObserverCallback) {
      observers.push(callback);
      return { observe: vi.fn(), unobserve: vi.fn(), disconnect: vi.fn() };
    });
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(() => room);
    const { container } = render(
      <DataTable label="T" rows={ROWS} getRowKey={(row) => row.name} columns={COLUMNS} />,
    );
    const drawn = () =>
      [...container.querySelectorAll<HTMLElement>('col')].reduce(
        (sum, col) => sum + Number.parseFloat(col.style.getPropertyValue('--_width')),
        0,
      );
    expect(drawn()).toBe(900);

    vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', false);
    for (const [at, headers] of [
      [420, 2],
      [700, 3],
    ] as const) {
      room = at;
      for (const observer of observers) {
        observer([], Object.create(null));
      }

      await Promise.resolve();
      expect(container.querySelectorAll('th')).toHaveLength(headers);
      expect(drawn()).toBe(at);
    }
  });
});

describe('tables whose width and height jump together', () => {
  it('are rendered once, however many there are', async () => {
    let size = 900;
    const observers: ResizeObserverCallback[] = [];
    vi.stubGlobal('ResizeObserver', function stub(tell: ResizeObserverCallback) {
      observers.push(tell);

      return { observe: vi.fn(), unobserve: vi.fn(), disconnect: vi.fn() };
    });
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(() => size);
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockImplementation(() => size);
    const commits = vi.fn();
    render(
      <Profiler id="tables" onRender={commits}>
        {['a', 'b', 'c', 'd'].map((label) => (
          <DataTable
            key={label}
            label={label}
            rows={ROWS}
            getRowKey={(row) => row.name}
            columns={COLUMNS}
          />
        ))}
      </Profiler>,
    );
    commits.mockClear();

    vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', false);
    size = 700;
    // As a browser does it: each observer's callback in turn, its microtasks after it.
    for (const tell of observers) {
      tell([], Object.create(null));
      await Promise.resolve();
    }

    expect(commits).toHaveBeenCalledTimes(1);
  });
});

describe('a table that gets a sideways scrollbar as it narrows', () => {
  it('reads the height that is left after that render, before the paint', async () => {
    let width = 900;
    const observers: ResizeObserverCallback[] = [];
    vi.stubGlobal('ResizeObserver', function stub(tell: ResizeObserverCallback) {
      observers.push(tell);
      return { observe: vi.fn(), unobserve: vi.fn(), disconnect: vi.fn() };
    });
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(() => width);
    // The bar takes 15 px of the height once the table is wider than the region, which the columns say when they are drawn.
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockImplementation(function (this: Element) {
      const drawn = [...this.querySelectorAll('col')].reduce(
        (sum, col) => sum + Number.parseFloat(col.style.getPropertyValue('--_width')),
        0,
      );
      // Only the columns drawn for the narrow width are a table that scrolls: those of before are replaced, not scrolled.
      return drawn > width && drawn < 900 ? 485 : 500;
    });
    const { container } = render(
      <DataTable label="T" rows={ROWS} getRowKey={(row) => row.name} columns={COLUMNS} />,
    );

    vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', false);
    width = 200;
    for (const tell of observers) {
      tell([], Object.create(null));
      for (let turn = 0; turn < 3; turn += 1) {
        await Promise.resolve();
      }
    }

    const shades = container.querySelector<HTMLElement>('[style*="--_view-height"]')!;
    expect(shades.style.getPropertyValue('--_view-height')).toBe('485px');
  });
});

// An element that is observed while a render resizes it is one the browser cannot tell in that frame: the page error
// "ResizeObserver loop completed with undelivered notifications".
describe('what a render of a new size may resize', () => {
  it('is not observed while it is rendered, and is observed again in the next frame', async () => {
    let width = 900;
    const observers: ResizeObserverCallback[] = [];
    const watched = new Set<Element>();
    vi.stubGlobal('ResizeObserver', function stub(tell: ResizeObserverCallback) {
      observers.push(tell);
      return {
        observe: (element: Element) => {
          watched.add(element);
        },
        unobserve: (element: Element) => {
          watched.delete(element);
        },
        disconnect: vi.fn(),
      };
    });
    const frames: FrameRequestCallback[] = [];
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation((each) => frames.push(each));
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(() => width);
    const { container } = render(
      <DataTable label="T" rows={ROWS} getRowKey={(row) => row.name} columns={COLUMNS} />,
    );
    const region = container.querySelector('table')!.parentElement!;
    expect(watched.has(region)).toBe(true);

    vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', false);
    width = 420;
    for (const tell of observers) {
      tell([], Object.create(null));
    }

    expect(watched.has(region)).toBe(false);
    await Promise.resolve();
    for (const each of frames) {
      each(0);
    }

    expect(watched.has(region)).toBe(true);
  });
});
