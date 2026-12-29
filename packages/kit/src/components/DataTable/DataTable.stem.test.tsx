import { act, fireEvent, render } from '@testing-library/react';
import { Profiler } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { DataTable } from './DataTable';
import type { DataTableColumn } from './types';

type Item = { readonly id: string; readonly name: string };
const rowsOf = (names: readonly string[]) => names.map((name, id) => ({ id: String(id), name }));
const ROWS = rowsOf(
  Array.from({ length: 200 }, (_, index) =>
    index === 150 ? `omni-${'long'.repeat(20)}` : `omni-n${index}`,
  ),
);
const read = vi.fn<(row: Item) => string>((row) => row.name);
const columns: ReadonlyArray<DataTableColumn<Item>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'fixed',
    width: 200,
    stem: 'omni-',
    text: read,
    cell: (row) => <MiddleEllipsis>{row.name}</MiddleEllipsis>,
  },
];
const getRowKey = (row: Item) => row.id;
const table = (rows: readonly Item[]) => (
  <DataTable label="T" rows={rows} getRowKey={getRowKey} columns={columns} maxHeight={240} />
);

// jsdom lays nothing out: the column is `width` px, the text `size` px, and a resize is told by hand.
function laid() {
  const watched: ResizeObserverCallback[] = [];
  const room = { width: 200, size: '13px' };
  vi.stubGlobal('ResizeObserver', function stub(callback: ResizeObserverCallback) {
    watched.push(callback);
    return { observe: vi.fn(), unobserve: vi.fn(), disconnect: vi.fn() };
  });
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function (this: Element) {
    return this.tagName === 'TH' || this.tagName === 'TD' ? room.width : 600;
  });
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(240);
  // The box of one em is as wide as the text's size.
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(() =>
    DOMRect.fromRect({ width: Number.parseFloat(room.size) }),
  );
  const style = window.getComputedStyle.bind(window);
  vi.spyOn(window, 'getComputedStyle').mockImplementation((element) => {
    const declared = style(element);
    return new Proxy(declared, {
      get: (target, key) => {
        if (key === 'fontSize') {
          return room.size;
        }

        const value: unknown = Reflect.get(target, key);
        return typeof value === 'function' ? value.bind(target) : value;
      },
    });
  });
  return {
    room,
    observed(then: () => void) {
      for (const callback of watched) {
        callback([], Object.create(null));
      }

      then();
    },
    resized() {
      act(() => {
        for (const callback of watched) {
          callback([], Object.create(null));
        }
      });
    },
  };
}
const stems = (container: Element) =>
  [...container.querySelectorAll('[data-ov-stem]')].map((name) => name.hasAttribute('data-ov-cut'));

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  read.mockClear();
});

describe('the stems of a column that says its texts', () => {
  it('give way before anything is scrolled to, from all the rows, and a scroll reads nothing', () => {
    laid();
    const view = render(table(ROWS));
    expect(stems(view.container).length).toBeGreaterThan(0);
    expect(stems(view.container)).not.toContain(false);

    read.mockClear();
    act(() => {
      fireEvent.scroll(view.container.querySelector('[role="region"]')!, {
        target: { scrollTop: 3000 },
      });
    });
    expect(stems(view.container)).not.toContain(false);
    expect(read).not.toHaveBeenCalled();
  });

  it('are judged by the widest name, not the longest', () => {
    laid();
    const view = render(table(rowsOf([`omni-${'i'.repeat(34)}`, `omni-${'W'.repeat(14)}`])));
    expect(stems(view.container)).not.toContain(false);
  });

  it('count a name that does not begin with the column stem', () => {
    laid();
    const view = render(table(rowsOf(['omni-a', 'other-'.repeat(8)])));
    expect(stems(view.container)).not.toContain(false);
  });

  it('are judged again as the column is dragged and as the text grows', () => {
    const page = laid();
    const view = render(table(rowsOf(['omni-grafana', 'omni-operator'])));
    expect(stems(view.container)).not.toContain(true);
    page.room.width = 90;
    page.resized();
    expect(stems(view.container)).not.toContain(false);
    page.room.width = 140;
    page.resized();
    expect(stems(view.container)).not.toContain(true);
    page.room.size = '20px';
    page.resized();
    expect(stems(view.container)).not.toContain(false);
  });

  it('are written on the names in the resize callback itself, which renders nothing there', () => {
    const page = laid();
    let commits = 0;
    const view = render(
      <Profiler
        id="table"
        onRender={() => {
          commits += 1;
        }}
      >
        {table(rowsOf(['omni-grafana', 'omni-operator']))}
      </Profiler>,
    );
    page.room.width = 90;
    const before = commits;
    let inside: { readonly commits: number; readonly cut: readonly boolean[] } | undefined;
    // Outside `act`: what has happened when the observer's callback returns.
    page.observed(() => {
      inside = { commits, cut: stems(view.container) };
    });
    expect(inside).toEqual({ commits: before, cut: [true, true] });
  });

  it('leave every name able to show itself whole when it is clipped', () => {
    laid();
    const view = render(table(rowsOf(['omni-grafana'])));
    const name = view.container.querySelector('[data-ov-stem]')!;
    expect(name.getAttribute('data-ov-clip')).toBe('');
    expect(name.getAttribute('data-ov-full')).toBe('omni-grafana');
  });
});
