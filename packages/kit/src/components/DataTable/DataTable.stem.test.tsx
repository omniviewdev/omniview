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
function laid(declaredStyle: Record<string, string> = {}) {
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

        if (typeof key === 'string' && key in declaredStyle) {
          return declaredStyle[key];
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

// A name the estimate calls 231 px wide at 13 px, in a column of 200: what a canvas says of it is asked then, and only then.
const NEAR = `omni-${'n'.repeat(24)}`;

// jsdom has no canvas and no fonts: a canvas of so many px a character, and a face that has arrived or not.
const canvas = {
  perCharacter: 6,
  font: '',
  measureText: vi.fn<(text: string) => { width: number }>(),
};
canvas.measureText.mockImplementation((text) => ({ width: text.length * canvas.perCharacter }));

// The table measures other words with its canvas too (its headers): these are the names.
const asked = () =>
  canvas.measureText.mock.calls.map(([text]) => text).filter((text) => text.startsWith('omni-'));

function measured({
  ready = true,
  style = {},
}: { ready?: boolean; style?: Record<string, string> } = {}) {
  const face = { ready };
  // jsdom says every element is in a monospace face.
  const layout = laid({ fontFamily: 'Some Sans', ...style });
  canvas.perCharacter = 6;
  canvas.measureText.mockClear();
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(canvas as never);
  Object.defineProperty(document, 'fonts', {
    configurable: true,
    value: {
      check: () => face.ready,
      load: vi.fn().mockResolvedValue([]),
      ready: new Promise(vi.fn()),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    },
  });
  return { ...layout, face };
}

describe('the stems of a column near its room', () => {
  afterEach(() => {
    Reflect.deleteProperty(document, 'fonts');
  });

  it('stay when the canvas says the widest name fits, though the estimate does not', () => {
    measured();
    const { container } = render(table(rowsOf([NEAR, 'omni-a'])));
    expect(stems(container)).toEqual([false, false]);
    expect(asked()).toEqual([NEAR]);
  });

  it('give way when the name is within 3 px of the room, so that canvas and drawn text may differ', () => {
    measured();
    // 29 characters: 197 px fits a room of 200, 198.5 does not.
    canvas.perCharacter = 198.5 / NEAR.length;
    const { container } = render(table(rowsOf([`${NEAR.slice(0, -1)}m`, 'omni-a'])));
    expect(stems(container)).toEqual([true, true]);
  });

  it('measure nothing for a name far too wide, or when more than 64 names would have to be', () => {
    measured();
    const far = render(table(rowsOf([`omni-${'n'.repeat(60)}`])));
    expect(stems(far.container)).toEqual([true]);
    far.unmount();

    const many = render(
      table(rowsOf(Array.from({ length: 65 }, (_, index) => `${NEAR.slice(0, -2)}${10 + index}`))),
    );
    expect(stems(many.container)).not.toContain(false);
    expect(asked()).toEqual([]);
  });

  it('keep the estimate while the face has not arrived, until the width changes', () => {
    const { face, room, resized } = measured({ ready: false });
    const { container, rerender } = render(table(rowsOf([NEAR])));
    expect(stems(container)).toEqual([true]);
    face.ready = true;
    resized();
    rerender(table(rowsOf([NEAR, 'omni-a'])));
    expect(stems(container)).toEqual([true, true]);
    expect(asked()).toEqual([]);

    room.width = 210;
    resized();
    expect(stems(container)).toEqual([false, false]);
  });

  it('keep the estimate in a code face and with tabular figures', () => {
    const faces: ReadonlyArray<Record<string, string>> = [
      { fontFamily: 'Some Mono' },
      { fontVariantNumeric: 'tabular-nums' },
    ];
    for (const style of faces) {
      measured({ style });
      const { container, unmount } = render(table(rowsOf([`${NEAR.slice(0, -6)}`, NEAR])));
      expect(stems(container)).toEqual([true, true]);
      expect(asked()).toEqual([]);
      unmount();
      vi.restoreAllMocks();
      vi.unstubAllGlobals();
    }
  });

  it('measure a name once, however the rows are patched', () => {
    measured();
    const first = `${NEAR.slice(0, -1)}a`;
    const { container, rerender } = render(table(rowsOf([first, 'omni-a'])));
    rerender(table(rowsOf([first, 'omni-b', `${NEAR.slice(0, -1)}b`])));
    expect(stems(container)).toEqual([false, false, false]);
    expect(asked()).toEqual([first, `${NEAR.slice(0, -1)}b`]);
  });
});
