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
    const observers: Array<{ tell: ResizeObserverCallback; seen: Element[] }> = [];
    vi.stubGlobal('ResizeObserver', function stub(tell: ResizeObserverCallback) {
      const seen: Element[] = [];
      observers.push({ tell, seen });
      return {
        observe: (element: Element) => seen.push(element),
        unobserve: vi.fn(),
        disconnect: vi.fn(),
      };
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
    for (const { tell, seen } of observers) {
      tell(
        seen.map((target) => ({ target }) as ResizeObserverEntry),
        Object.create(null),
      );
      await Promise.resolve();
    }

    expect(commits).toHaveBeenCalledTimes(1);
  });
});
