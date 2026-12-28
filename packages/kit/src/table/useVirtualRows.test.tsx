// The windowing engine of the table (register T-01, T-02, T-05; MNR-T1, MNR-T2). jsdom has no layout, so the viewport and the scroll
// offset are stubbed on the one element the hook watches; what is asserted is which rows are mounted and how often React renders.
import { act, fireEvent, render } from '@testing-library/react';
import { Profiler, useRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { useVirtualRows, type VirtualRows, type VirtualRowsOptions } from './useVirtualRows';

type Probe = Omit<VirtualRowsOptions, 'getScrollElement'> & { viewport: number };

let commits = 0;
let latest: VirtualRows | undefined;

function Rows({ viewport, ...options }: Probe) {
  const ref = useRef<HTMLDivElement>(null);
  const rows = useVirtualRows({ ...options, getScrollElement: () => ref.current });
  latest = rows;
  return (
    <div ref={ref} data-testid="scroll" data-viewport={viewport}>
      <div data-testid="items">{rows.items.map((item) => item.index).join(',')}</div>
      <div data-testid="size">{rows.totalSize}</div>
    </div>
  );
}

// The hook reads clientHeight at mount and scrollTop on every scroll event.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get(this: HTMLElement) {
    return Number(this.getAttribute('data-viewport') ?? 0);
  },
});
afterEach(() => {
  commits = 0;
  latest = undefined;
});

function mount(probe: Probe) {
  const view = render(
    <Profiler id="rows" onRender={() => (commits += 1)}>
      <Rows {...probe} />
    </Profiler>,
  );
  const scroll = view.getByTestId('scroll');
  let offset = 0;
  Object.defineProperty(scroll, 'scrollTop', {
    configurable: true,
    get: () => offset,
    set: (value: number) => (offset = value),
  });
  return {
    view,
    items: () =>
      (view.getByTestId('items').textContent ?? '').split(',').filter(Boolean).map(Number),
    size: () => Number(view.getByTestId('size').textContent),
    scrollTo: (top: number) => {
      act(() => {
        offset = top;
        fireEvent.scroll(scroll);
      });
    },
    rerender: (next: Probe) => {
      view.rerender(
        <Profiler id="rows" onRender={() => (commits += 1)}>
          <Rows {...next} />
        </Profiler>,
      );
    },
  };
}

const base: Probe = { count: 5000, rowHeight: 40, overscan: 8, rangeStep: 4, viewport: 600 };

describe('windowing', () => {
  it('moves the two edges together while reading slowly in either direction', () => {
    const rows = mount({ ...base, anticipate: true });
    rows.scrollTo(100 * 40);
    const initial = commits;
    for (let index = 101; index <= 140; index++) {
      rows.scrollTo(index * 40);
      expect(rows.items()[0]).toBeLessThanOrEqual(index - 8);
      expect(rows.items().at(-1)).toBeGreaterThanOrEqual(index + 14 + 8);
    }

    expect(commits - initial).toBeLessThanOrEqual(7);
    const reverse = commits;
    for (let index = 139; index >= 100; index--) {
      rows.scrollTo(index * 40);
      expect(rows.items()[0]).toBeLessThanOrEqual(index - 8);
      expect(rows.items().at(-1)).toBeGreaterThanOrEqual(index + 14 + 8);
    }

    expect(commits - reverse).toBeLessThanOrEqual(7);
  });

  it('keeps fractional reading steps covered without retaining deleted rows or growing the window', () => {
    const options = { ...base, anticipate: true, rowHeight: 28, viewport: 600 };
    const rows = mount(options);
    let top = 0;
    for (const delta of [7, 14, 28, 56, 84, 112, -84, -56, -28, -14, -7]) {
      for (let i = 0; i < 12; i++) {
        top += delta;
        rows.scrollTo(top);
        const mounted = rows.items();
        expect(mounted[0]).toBeLessThanOrEqual(Math.max(0, Math.floor(top / 28) - 8));
        expect(mounted.at(-1)).toBeGreaterThanOrEqual(Math.ceil((top + 600) / 28) - 1 + 8);
        // Up to 23 visible, eight behind, at most twelve ahead, six rounding rows.
        expect(mounted.length).toBeLessThanOrEqual(49);
      }
    }

    rows.rerender({ ...options, count: 72 });
    expect(rows.items().at(-1)).toBe(71);
    rows.rerender({ ...options, count: 0 });
    expect(rows.items()).toEqual([]);
    rows.rerender(options);
    expect(rows.items()).toContain(Math.floor(top / 28));
  });

  it('covers the next fast stride and drops speculation on a distant jump', () => {
    const rows = mount({ ...base, anticipate: true });
    expect(rows.items().at(-1)).toBe(23);
    for (const [top, next] of [
      [480, 960],
      [960, 1440],
      [1440, 1920],
      [960, 480],
      [480, 0],
    ] as const) {
      rows.scrollTo(top);
      expect(rows.items()[0]).toBeLessThanOrEqual(next / 40);
      expect(rows.items().at(-1)).toBeGreaterThanOrEqual(next / 40 + 14);
      expect(rows.items().length).toBeLessThanOrEqual(15 + 3 * 12 + 4 + 6);
    }

    rows.scrollTo(150_000);
    expect(rows.items().length).toBeLessThanOrEqual(15 + 2 * 8 + 6);
  });

  it('covers paired native wheel steps, the following step and a mid-list reversal', () => {
    const rows = mount({ ...base, viewport: 600, rowHeight: 28, anticipate: true });
    rows.scrollTo(100 * 28);
    rows.scrollTo(120 * 28);
    for (const index of [160, 180, 160, 120, 100, 120]) {
      const mounted = rows.items();
      expect(mounted[0]).toBeLessThanOrEqual(index);
      expect(mounted.at(-1)).toBeGreaterThanOrEqual(index + 21);
      expect(mounted.length).toBeLessThanOrEqual(22 + 2 * 22 + 40 + 6);
      rows.scrollTo(index * 28);
    }
  });

  it('keeps the previous trailing rows through braking and allows acceleration inside a pair', () => {
    const rows = mount({ ...base, viewport: 600, rowHeight: 28, anticipate: true });
    for (const index of [102, 117, 132]) {
      rows.scrollTo(index * 28);
    }

    expect(rows.items().at(-1)).toBeGreaterThanOrEqual(132 + 35 + 20);
    for (const sign of [1, -1]) {
      for (const step of [20, 40, 45]) {
        rows.scrollTo((200 + sign * step) * 28);
      }

      expect(rows.items()).toContain(200 + sign * 30);
      expect(rows.items()).toContain(200 + sign * 30 + 21);
    }
  });

  it('uses unused leading space at either limit for a paired reversal', () => {
    const rows = mount({ ...base, viewport: 886, rowHeight: 28, count: 315, anticipate: true });
    for (const index of [36, 21, 6]) {
      rows.scrollTo(index * 28);
    }

    expect(rows.items().at(-1)).toBeGreaterThanOrEqual(36 + 30);
    for (const index of [216, 236, 256]) {
      rows.scrollTo(index * 28);
    }

    expect(rows.items()[0]).toBeLessThanOrEqual(216);
  });

  it('covers acceleration and a bounce at either limit without growing the window on every lap', () => {
    const rows = mount({ ...base, viewport: 886, rowHeight: 28, count: 315, anticipate: true });
    let top = 0;
    let direction = 1;
    for (const stride of [3, 10, 15, 20, 15, 10, 3]) {
      for (let i = 0; i < 36; i += 1) {
        if (top + stride > 315 - 32) {
          direction = -1;
        } else if (top < stride) {
          direction = 1;
        }

        top += direction * stride;
        const mounted = rows.items();
        expect(mounted[0]).toBeLessThanOrEqual(top);
        expect(mounted.at(-1)).toBeGreaterThanOrEqual(top + 31);
        rows.scrollTo(top * 28);
        const lead = stride + Math.max(8, stride + 4);
        expect(rows.items().length).toBeLessThanOrEqual(
          32 + lead + (i === 0 ? 20 : Math.max(8, stride)) + 6,
        );
      }
    }
  });

  it('mounts the rows in view plus the overscan, in order, and knows the total height', () => {
    const rows = mount(base);
    const items = rows.items();
    // 600 px of 40 px rows is 15 rows (0 to 14); eight more below, and the window ends on a step boundary.
    expect(items[0]).toBe(0);
    expect(items.at(-1)).toBe(23);
    expect(items).toEqual(Array.from({ length: items.length }, (_, index) => index));
    expect(rows.size()).toBe(5000 * 40);
  });

  it('mounts a small, bounded window whatever the row count: the viewport, the overscan twice and at most a step less one on each side (MNR-T1)', () => {
    const rows = mount({ ...base, count: 5025 });
    const bound = 15 + 2 * 8 + 2 * (4 - 1);
    expect(rows.items().length).toBeLessThanOrEqual(bound);
    rows.scrollTo(100_000);
    expect(rows.items().length).toBeLessThanOrEqual(bound);
    rows.scrollTo(100_013);
    expect(rows.items().length).toBeLessThanOrEqual(bound);
  });

  it('never leaves a hole in the viewport while the offset moves forward and back (MNR-T2)', () => {
    const rows = mount(base);
    const covered = (top: number) => {
      const first = Math.floor(top / 40);
      const last = Math.ceil((top + 600) / 40) - 1;
      const mounted = new Set(rows.items());
      for (let index = first; index <= last; index += 1) {
        expect(mounted.has(index), `row ${index} at offset ${top}`).toBe(true);
      }
    };

    for (let top = 0; top <= 8000; top += 13) {
      rows.scrollTo(top);
      covered(top);
    }

    for (let top = 8000; top >= 0; top -= 37) {
      rows.scrollTo(top);
      covered(top);
    }
  });
});

describe('the range moves in steps (T-02, T-05)', () => {
  it('a scroll that stays inside a step renders nothing', () => {
    const rows = mount(base);
    // The window is rounded to whole steps and stays while the viewport moves inside the overscan. Move to the first window change
    // (row 2), then three more rows go by without React being asked to render.
    rows.scrollTo(80);
    const before = commits;
    rows.scrollTo(120);
    rows.scrollTo(160);
    rows.scrollTo(200);
    expect(commits).toBe(before);
  });

  it('renders a new window at most twice a step and at least once every two steps, not once a row', () => {
    const rows = mount(base);
    const before = commits;
    for (let row = 1; row <= 40; row += 1) {
      rows.scrollTo(row * 40);
    }

    const renders = commits - before;
    // Each edge of the window snaps to the step grid on its own phase: the top edge and the bottom edge each move once a step.
    expect(renders).toBeGreaterThanOrEqual(10);
    expect(renders).toBeLessThanOrEqual(2 * (40 / 4));
  });

  it('a step of one renders for every row (the control that shows the step does the work)', () => {
    const rows = mount({ ...base, rangeStep: 1 });
    const before = commits;
    for (let row = 1; row <= 40; row += 1) {
      rows.scrollTo(row * 40);
    }

    expect(commits - before).toBeGreaterThanOrEqual(35);
  });

  it('keeps the window array when the range does not change, so a list of rows keyed by index keeps its elements', () => {
    const rows = mount(base);
    const first = latest?.items;
    rows.scrollTo(40);
    expect(latest?.items).toBe(first);
  });
});

describe('changes of the inputs', () => {
  it('follows the row count and a new row height (a density or text size change)', () => {
    const rows = mount(base);
    rows.rerender({ ...base, count: 5001 });
    expect(rows.size()).toBe(5001 * 40);
    rows.rerender({ ...base, count: 5001, rowHeight: 48 });
    expect(rows.size()).toBe(5001 * 48);
    const starts = latest?.items.map((item) => item.start) ?? [];
    expect(starts.slice(0, 3)).toEqual([0, 48, 96]);
  });

  it('is empty for no rows', () => {
    const rows = mount({ ...base, count: 0 });
    expect(rows.items()).toEqual([]);
    expect(rows.size()).toBe(0);
  });
});
