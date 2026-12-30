import { act, fireEvent, render } from '@testing-library/react';
import { Profiler } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { DataTable } from './DataTable';
import { KERNED, NAME_CHARACTERS } from './faceWidths';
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

// A name the cautious estimate calls 231 px wide at 13 px, in a column of 200.
const NEAR = `omni-${'n'.repeat(24)}`;

// jsdom has no canvas and no fonts: a canvas of so many px a character, which sets `rf` further apart, and the kit's face, arrived or
// not. Each test has a fallback of its own in the family list, so that none reads what another measured.
const canvas = {
  perCharacter: 6,
  kern: 0,
  font: '',
  measureText: vi.fn<(this: { font: string }, text: string) => { width: number }>(),
};
canvas.measureText.mockImplementation((text) => ({
  width: text.length * canvas.perCharacter + (text === 'rf' ? canvas.kern : 0),
}));
let tests = 0;
/** The calls that read a face: one character or one pair. The table measures its headers with its canvas too. */
const asked = () =>
  canvas.measureText.mock.calls.filter(
    ([text]) => (text.length === 1 && NAME_CHARACTERS.includes(text)) || KERNED.includes(text),
  ).length;

function measured({
  status = 'loaded',
  perCharacter = 6,
  kern = 0,
  style = {},
}: { status?: string; perCharacter?: number; kern?: number; style?: Record<string, string> } = {}) {
  // A test may lay out more than once: the spies of the last one go first.
  vi.restoreAllMocks();
  tests += 1;
  const face = { family: '"Int UI Inter"', weight: '400', style: 'normal', status };
  const layout = laid({
    fontFamily: `"Int UI Inter", f${tests}`,
    fontWeight: '400',
    fontStyle: 'normal',
    ...style,
  });
  Object.assign(canvas, { perCharacter, kern });
  canvas.measureText.mockClear();
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(canvas as never);
  Object.defineProperty(document, 'fonts', {
    configurable: true,
    value: {
      [Symbol.iterator]: () => [face][Symbol.iterator](),
      load: vi.fn().mockResolvedValue([]),
      ready: new Promise(vi.fn()),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    },
  });
  return { ...layout, face };
}

const cutOf = (names: readonly string[]) => {
  const { container, unmount } = render(table(rowsOf(names)));
  const cut = stems(container).every(Boolean);
  unmount();
  return cut;
};

describe("the stems of a column in the kit's face", () => {
  afterEach(() => {
    Reflect.deleteProperty(document, 'fonts');
  });

  it('stay when the sum of its characters fits, though the cautious estimate does not', () => {
    measured();
    expect(cutOf([NEAR, 'omni-a'])).toBe(false);
  });

  it('give way within 1.02 px of the room, and by a pair the face sets further apart', () => {
    measured({ perCharacter: 196.5 / NEAR.length });
    expect(cutOf([NEAR])).toBe(false);
    measured({ perCharacter: 197.5 / NEAR.length });
    expect(cutOf([NEAR])).toBe(true);
    measured({ kern: 30 });
    expect(cutOf([NEAR])).toBe(false);
    expect(cutOf([`${NEAR.slice(0, -2)}rf`])).toBe(true);
  });

  it('are decided by the widest name alone, however many rows come and go', () => {
    const { room, resized } = measured();
    const names = (count: number) =>
      rowsOf(
        Array.from({ length: count }, (_, index) => `omni-settlement-cron-28943-${1000 + index}`),
      );
    const { container, rerender } = render(table(names(62)));
    const widths = new Set<boolean>();
    for (let width = 150; width < 260; width += 1) {
      room.width = width;
      resized();
      const decided = [62, 66, 62].map((count) => {
        rerender(table(names(count)));
        return stems(container)[0]!;
      });
      expect(new Set(decided).size).toBe(1);
      widths.add(decided[0]!);
    }

    expect(widths.size).toBe(2);
  });

  it('use a face that arrives late from the next change of the width or the rows, and not before', () => {
    const { face, room, resized } = measured({ status: 'loading' });
    const rows = rowsOf([NEAR]);
    const { container, rerender } = render(table(rows));
    expect(stems(container)).toEqual([true]);
    expect(asked()).toBe(0);
    face.status = 'loaded';
    resized();
    expect(stems(container)).toEqual([true]);

    room.width = 210;
    resized();
    expect(stems(container)).toEqual([false]);

    room.width = 200;
    rerender(table(rowsOf([NEAR, 'omni-a'])));
    resized();
    expect(stems(container)).toEqual([false, false]);
  });

  it('keep the cautious estimate for a name with any other character', () => {
    measured();
    expect(cutOf([NEAR.replace('nn', '->')])).toBe(true);
    expect(cutOf([`${NEAR.slice(0, -1)}é`])).toBe(true);
    expect(cutOf([`${NEAR.slice(0, -1)}N`])).toBe(false);
  });

  it('keep it in any other family, a code face and tabular figures', () => {
    const others: ReadonlyArray<Record<string, string>> = [
      { fontFamily: 'Arial, "Int UI Inter"' },
      { fontFamily: '"Int UI Mono", monospace' },
      { fontVariantNumeric: 'tabular-nums' },
    ];
    for (const style of others) {
      measured({ style });
      expect(cutOf([NEAR])).toBe(true);
      expect(asked()).toBe(0);
    }
  });

  it('measure each character once for a face, and no name', () => {
    measured();
    const { container, rerender } = render(table(rowsOf([NEAR])));
    const once = asked();
    expect(once).toBe(NAME_CHARACTERS.length + KERNED.length);
    rerender(table(rowsOf([NEAR, 'omni-b', `${NEAR}b`])));
    expect(stems(container)).toEqual([false, false, false]);
    expect(asked()).toBe(once);
  });
});

type Held = { readonly id: string; readonly name: string; readonly beside: number | undefined };
const held = (rows: ReadonlyArray<readonly [name: string, beside?: number]>): readonly Held[] =>
  rows.map(([name, beside], id) => ({ id: String(id), name, beside }));
/** The name, and a mark of the row's own width beside it, which the column says as the run's `extra`. */
const marked: ReadonlyArray<DataTableColumn<Held>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'fixed',
    width: 200,
    stem: 'omni-',
    text: (row) => [{ text: row.name, extra: row.beside }],
    cell: (row) => (
      <>
        <MiddleEllipsis>{row.name}</MiddleEllipsis>
        <span data-beside={row.beside ?? 90}>kind</span>
      </>
    ),
  },
];
const markedTable = (rows: readonly Held[]) => (
  <DataTable label="T" rows={rows} getRowKey={(row) => row.id} columns={marked} maxHeight={240} />
);
// 'omni-a' is under 50 px and the long name 186 px by the cautious estimate (jsdom has no canvas).
const LONG = `omni-${'n'.repeat(18)}`;

describe('the stems of a column whose rows say what stands beside their names', () => {
  const marks = () =>
    vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockImplementation(function (
      this: HTMLElement,
    ) {
      return Number(this.dataset.beside ?? 0);
    });

  it('judge each row by its own, not the widest name with the widest mark', () => {
    laid();
    marks();
    const { container } = render(
      markedTable(
        held([
          ['omni-a', 140],
          [LONG, 0],
        ]),
      ),
    );
    expect(stems(container)).toEqual([false, false]);
  });

  it('give way when one row with its own mark does not fit', () => {
    laid();
    marks();
    const { container } = render(
      markedTable(
        held([
          ['omni-a', 180],
          ['omni-b', 0],
        ]),
      ),
    );
    expect(stems(container)).toEqual([true, true]);
  });

  it('do not change with the rows that are drawn', () => {
    const { room, resized } = laid();
    marks();
    const rows: ReadonlyArray<readonly [string, number]> = [
      ['omni-a', 140],
      [LONG, 0],
    ];
    const { container, rerender } = render(markedTable(held(rows)));
    // Another size of text has the drawn cells read again, now in another order.
    rerender(markedTable(held([...rows].reverse().slice(0, 1))));
    room.size = '12px';
    resized();
    expect(stems(container)).toEqual([false]);
  });

  it('keep the widest drawn mark for a row that says none', () => {
    laid();
    marks();
    const { container } = render(markedTable(held([['omni-a']])));
    expect(stems(container)).toEqual([false]);
    const wide = render(markedTable(held([[LONG]])));
    expect(stems(wide.container)).toEqual([true]);
  });
});
