import { act, fireEvent, render, screen } from '@testing-library/react';
import { Profiler, useLayoutEffect, useRef } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { DataTable, type DataTableColumn } from '../DataTable';
import { LaneCell } from '../LaneCell/LaneCell';
import { AxisHead } from './AxisHead';
import { useAxisCursor, type AxisCursor } from './useAxisCursor';

const START = Date.parse('2026-03-01T10:00:00Z');
const END = START + 100 * 60_000;

let held: AxisCursor;
function Table({ onRender }: { readonly onRender: () => void }) {
  const cursor = useAxisCursor([START, END], 'UTC');
  held = cursor;
  const columns: Array<DataTableColumn<string>> = [
    {
      id: 'time',
      header: 'Time',
      fit: 'fixed',
      width: 220,
      head: <AxisHead cursor={cursor} label="Time" />,
      cell: (row) => row,
    },
  ];
  return (
    <Profiler id="table" onRender={onRender}>
      <DataTable label="Items" rows={['a', 'b']} getRowKey={(row) => row} columns={columns} />
    </Profiler>
  );
}

const box = (left: number, width: number) => ({
  left,
  right: left + width,
  top: 0,
  bottom: 200,
  width,
  height: 200,
  x: left,
  y: 0,
  toJSON: () => '',
});

describe('AxisHead in a table', () => {
  let frames: FrameRequestCallback[] = [];
  beforeEach(() => {
    frames = [];
    vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) =>
      frames.push(callback),
    );
    vi.stubGlobal('cancelAnimationFrame', () => {
      frames = [];
    });
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (
      this: Element,
    ) {
      return box(
        this.getAttribute('data-ov-part') === 'axis-head' ? 100 : 0,
        this.getAttribute('data-ov-part') === 'axis-head' ? 200 : 400,
      );
    });
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(400);
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(200);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  const paint = () => {
    act(() => {
      for (const frame of frames.splice(0)) {
        frame(0);
      }
    });
  };

  it('follows the pointer once a frame without a React render, and is gone when the pointer leaves', () => {
    const renders = vi.fn();
    const { container } = render(<Table onRender={renders} />);
    const seen: Array<number | undefined> = [];
    held.subscribe((value) => seen.push(value));
    const region = screen.getByRole('region');
    const line = container.querySelector<HTMLElement>('[data-ov-part="cursor"]')!;
    renders.mockClear();
    fireEvent.pointerMove(region, { clientX: 120, clientY: 50 });
    fireEvent.pointerMove(region, { clientX: 150, clientY: 50 });
    expect(frames).toHaveLength(1);
    paint();
    expect(seen).toEqual([START + 25 * 60_000]);
    expect(line.hidden).toBe(false);
    expect(line.style.transform).toBe('translateX(50px)');
    expect(container.querySelector('[data-ov-part="readout"]')?.textContent).toBe('Mar 1, 10:25');
    fireEvent.pointerLeave(region);
    expect(held.value()).toBeUndefined();
    expect(line.hidden).toBe(true);
    expect(renders).not.toHaveBeenCalled();
  });

  it('has no time over another column, nor where a pinned column covers it', () => {
    render(<Table onRender={() => undefined} />);
    const region = screen.getByRole('region');
    fireEvent.pointerMove(region, { clientX: 50, clientY: 50 });
    paint();
    expect(held.value()).toBeUndefined();
    region.style.cssText = '--_cover-start: 160px';
    fireEvent.pointerMove(region, { clientX: 150, clientY: 50 });
    paint();
    expect(held.value()).toBeUndefined();
  });

  it('gives the keys what the pointer reaches', () => {
    render(<Table onRender={() => undefined} />);
    const slider = screen.getByRole('slider', { name: 'Time' });
    fireEvent.keyDown(slider, { key: 'ArrowRight' });
    fireEvent.keyDown(slider, { key: 'ArrowRight', shiftKey: true });
    expect(held.value()).toBe(START + 10 * 60_000);
    expect(slider.getAttribute('aria-valuetext')).toBe('Mar 1, 10:10');
    fireEvent.keyDown(slider, { key: 'End' });
    expect(held.value()).toBe(END);
    fireEvent.keyDown(slider, { key: 'Escape' });
    expect(held.value()).toBeUndefined();
  });

  it('keeps the time the keys set when the table scrolls under a resting pointer', () => {
    render(<Table onRender={() => undefined} />);
    const region = screen.getByRole('region');
    fireEvent.pointerMove(region, { clientX: 150, clientY: 50 });
    paint();
    fireEvent.keyDown(screen.getByRole('slider', { name: 'Time' }), { key: 'Home' });
    fireEvent.scroll(region);
    paint();
    expect(held.value()).toBe(START);
  });

  it('ignores a move that no hand made, and keeps a time set by keys when the pointer leaves', () => {
    render(<Table onRender={() => undefined} />);
    const region = screen.getByRole('region');
    const slider = screen.getByRole('slider', { name: 'Time' });
    fireEvent.pointerMove(region, { clientX: 150, clientY: 50 });
    paint();
    fireEvent.keyDown(slider, { key: 'Home' });
    fireEvent.pointerMove(region, { clientX: 150, clientY: 50 });
    paint();
    expect(held.value()).toBe(START);
    fireEvent.pointerLeave(region);
    expect(held.value()).toBe(START);
  });

  it('says no time when there is none', () => {
    render(<Table onRender={() => undefined} />);
    const slider = screen.getByRole('slider', { name: 'Time' });
    expect(slider.getAttribute('aria-valuetext')).toBe('No time');
    fireEvent.keyDown(slider, { key: 'End' });
    fireEvent.keyDown(slider, { key: 'Escape' });
    expect(slider.getAttribute('aria-valuetext')).toBe('No time');
  });

  it('scrolls to a line that a key moves out of sight', () => {
    render(<Table onRender={() => undefined} />);
    const region = screen.getByRole('region');
    region.style.cssText = '--_cover-start: 200px';
    fireEvent.keyDown(screen.getByRole('slider', { name: 'Time' }), { key: 'Home' });
    expect(region.scrollLeft).toBeLessThan(0 + 1);
    expect(region.scrollLeft).not.toBe(0);
  });

  it('keeps the column named by its header', () => {
    render(<Table onRender={() => undefined} />);
    expect(screen.getByRole('columnheader', { name: 'Time' })).toBeTruthy();
  });
});

describe('the keys of the axis', () => {
  it('read what stands at the time in the focused row, and take it with Enter', () => {
    const picked = vi.fn();
    function Lanes() {
      const cursor = useAxisCursor([0, 100], 'UTC');
      const columns: Array<DataTableColumn<string>> = [
        {
          id: 'name',
          header: 'Name',
          fit: 'id',
          cell: (row) => <button type="button">{row}</button>,
        },
        {
          id: 'time',
          header: 'Time',
          fit: 'flex',
          width: 220,
          head: <AxisHead cursor={cursor} label="Time" />,
          cell: (row) => (
            <LaneCell
              label={row}
              domain={cursor.domain}
              spans={[{ from: 0, to: 10, label: `${row} build`, tone: 'success' }]}
              onSelect={picked}
            />
          ),
        },
      ];
      return (
        <DataTable label="Items" rows={['a', 'b']} getRowKey={(row) => row} columns={columns} />
      );
    }

    render(<Lanes />);
    act(() => {
      screen.getByRole('button', { name: 'b' }).focus();
    });
    const slider = screen.getByRole('slider', { name: 'Time' });
    act(() => {
      slider.focus();
    });
    fireEvent.keyDown(slider, { key: 'Home' });
    expect(slider.getAttribute('aria-valuetext')).toMatch(/, b: b build$/);
    fireEvent.keyDown(slider, { key: 'Enter' });
    expect(picked).toHaveBeenCalledWith(expect.objectContaining({ label: 'b build' }));
  });
});

describe('the row the axis keys read', () => {
  const picked = vi.fn();
  function Lanes({ rows }: { readonly rows: readonly string[] }) {
    const cursor = useAxisCursor([0, 100], 'UTC');
    const columns: Array<DataTableColumn<string>> = [
      {
        id: 'name',
        header: 'Name',
        fit: 'id',
        cell: (row) => <button type="button">{row}</button>,
      },
      {
        id: 'time',
        header: 'Time',
        fit: 'flex',
        width: 220,
        head: <AxisHead cursor={cursor} label="Time" />,
        cell: (row) => (
          <LaneCell
            label={row}
            domain={cursor.domain}
            spans={[{ from: 0, to: 10, label: `${row} build`, tone: 'success' }]}
            onSelect={picked}
          />
        ),
      },
    ];
    return <DataTable label="Items" rows={rows} getRowKey={(row) => row} columns={columns} />;
  }

  const reach = () => {
    const slider = screen.getByRole('slider', { name: 'Time' });
    act(() => {
      slider.focus();
    });
    fireEvent.keyDown(slider, { key: 'Home' });
    return slider;
  };

  it('is the same row after others arrive above it, and none when it is gone', () => {
    picked.mockClear();
    const { rerender } = render(<Lanes rows={['a', 'b']} />);
    act(() => {
      screen.getByRole('button', { name: 'b' }).focus();
    });
    rerender(<Lanes rows={['new', 'a', 'b']} />);
    const slider = reach();
    fireEvent.keyDown(slider, { key: 'Enter' });
    expect(picked).toHaveBeenLastCalledWith(expect.objectContaining({ label: 'b build' }));
    picked.mockClear();
    rerender(<Lanes rows={['new', 'a']} />);
    fireEvent.keyDown(slider, { key: 'Enter' });
    expect(picked).not.toHaveBeenCalled();
  });

  it('is chosen with Up and Down, with no control of a row focused', () => {
    picked.mockClear();
    render(<Lanes rows={['a', 'b', 'c']} />);
    const slider = reach();
    fireEvent.keyDown(slider, { key: 'ArrowDown' });
    expect(slider.getAttribute('aria-valuetext')).toMatch(/, a: a build$/);
    fireEvent.keyDown(slider, { key: 'ArrowDown' });
    expect(slider.getAttribute('aria-valuetext')).toMatch(/, b: b build$/);
    fireEvent.keyDown(slider, { key: 'ArrowUp' });
    fireEvent.keyDown(slider, { key: 'Enter' });
    expect(picked).toHaveBeenLastCalledWith(expect.objectContaining({ label: 'a build' }));
  });
});

describe('the times of the axis', () => {
  const DAY = 86_400_000;
  const FROM = Date.parse('2026-11-30T00:00:00Z');
  let width = 600;

  function Head({ domain }: { readonly domain: readonly [number, number] }) {
    const cursor = useAxisCursor(domain, 'UTC');
    held = cursor;
    return <AxisHead cursor={cursor} label="Time" />;
  }

  // A column `width` px wide with times of 40 px, placed as the stylesheet places them.
  beforeEach(() => {
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (
      this: Element,
    ) {
      const element = this as HTMLElement;
      if (element.dataset.ovPart === 'tick') {
        const share = { start: 0, end: 1 }[element.dataset.ovAlign as 'start' | 'end'] ?? 0.5;
        return box(
          Number(element.style.getPropertyValue('--_at')) * width - share * 40,
          element.hidden ? 0 : 40,
        );
      }

      return box(0, element.dataset.ovPart === 'readout' ? 90 : width);
    });
  });
  afterEach(() => {
    vi.restoreAllMocks();
  });

  const times = (container: HTMLElement) => [
    ...container.querySelectorAll<HTMLElement>('[data-ov-part="tick"]'),
  ];
  const drawn = (container: HTMLElement) =>
    times(container)
      .filter((tick) => !tick.hidden && tick.style.visibility !== 'hidden')
      .map((tick) => tick.textContent);

  it('are every one where there is room, and every second or third where there is not, so that none touch', () => {
    width = 600;
    const wide = render(<Head domain={[FROM, FROM + 28 * DAY]} />);
    expect(drawn(wide.container)).toEqual(['Dec 3', 'Dec 10', 'Dec 17', 'Dec 24']);
    wide.unmount();
    width = 160;
    const narrow = render(<Head domain={[FROM, FROM + 28 * DAY]} />);
    expect(drawn(narrow.container)).toEqual(['Dec 3', 'Dec 17']);
  });

  it('give way to the time of the cursor where it covers them', () => {
    width = 600;
    const { container } = render(<Head domain={[FROM, FROM + 28 * DAY]} />);
    act(() => {
      held.set(FROM + 10 * DAY);
    });
    expect(drawn(container)).toEqual(['Dec 3', 'Dec 17', 'Dec 24']);
    act(() => {
      held.set(undefined);
    });
    expect(drawn(container)).toEqual(['Dec 3', 'Dec 10', 'Dec 17', 'Dec 24']);
  });

  it('are thinned before the first frame is painted', () => {
    width = 160;
    let atLayout: Array<string | null> = [];
    function Looked() {
      const ref = useRef<HTMLDivElement>(null);
      // Runs after the head's own layout effects and before any passive one.
      useLayoutEffect(() => {
        atLayout = drawn(ref.current!);
      });
      return (
        <div ref={ref}>
          <Head domain={[FROM, FROM + 28 * DAY]} />
        </div>
      );
    }

    render(<Looked />);
    expect(atLayout).toEqual(['Dec 3', 'Dec 17']);
  });

  it('keep the time of the cursor within the right end of a narrow column', () => {
    width = 120;
    const { container } = render(<Head domain={[FROM, FROM + 28 * DAY]} />);
    const readout = container.querySelector<HTMLElement>('[data-ov-part="readout"]')!;
    const at = (day: number) => {
      act(() => {
        held.set(FROM + day * DAY);
      });
      return readout.style.transform;
    };

    // 90 px of words in 120 px: at the line in the first half would end 30 px past the column, and at the line in the second would start before it.
    expect(at(12)).toBe('translateX(30px)');
    expect(at(16)).toBe('translateX(0px)');
    width = 60;
  });

  it('say the cursor to the minute when the ends of the axis are not round', () => {
    const { container } = render(<Head domain={[FROM + 12_345, FROM + DAY + 678]} />);
    act(() => {
      held.set(FROM + 3_600_000 + 4_567);
    });
    expect(container.querySelector('[data-ov-part="readout"]')?.textContent).toBe('Nov 30, 01:00');
  });
});

describe('a mark on the axis keys', () => {
  const at = (mark: number) => {
    const picked = vi.fn();
    function Lanes() {
      const cursor = useAxisCursor([0, 100], 'UTC');
      const spans = ['one', 'two', 'three'].map((label) => ({ from: 0, to: 50, label }));
      const columns: Array<DataTableColumn<string>> = [
        {
          id: 'time',
          header: 'Time',
          fit: 'flex',
          width: 220,
          head: <AxisHead cursor={cursor} label="Time" />,
          cell: (row) => (
            <LaneCell
              label={row}
              domain={cursor.domain}
              spans={spans}
              marks={[{ at: mark, label: 'Failed', id: 'f' }]}
              onSelect={picked}
              onSelectMark={picked}
            />
          ),
        },
      ];
      return <DataTable label="Items" rows={['a']} getRowKey={(row) => row} columns={columns} />;
    }

    render(<Lanes />);
    const slider = screen.getByRole('slider', { name: 'Time' });
    act(() => {
      slider.focus();
    });
    fireEvent.keyDown(slider, { key: 'ArrowDown' });
    fireEvent.keyDown(slider, { key: 'Home' });
    const said = slider.getAttribute('aria-valuetext')!;
    fireEvent.keyDown(slider, { key: 'Enter' });
    return { said, picked };
  };

  it('says first what Enter takes: the mark, also one a few px from the cursor', () => {
    // 2.5 of 100 on the 200 px an unmeasured lane has: 5 px.
    const { said, picked } = at(2.5);
    expect(said).toMatch(/, a: Failed; one; two and 1 more$/);
    expect(picked).toHaveBeenLastCalledWith(expect.objectContaining({ id: 'f' }));
  });

  it('takes what a click there takes, and reaches further only where that finds nothing', () => {
    // On 2,000 px half a step of the keys is 10 px. A mark 8 px from the cursor is beyond a click's reach, and a click there takes the span.
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      right: 2000,
      top: 0,
      bottom: 20,
      width: 2000,
      height: 20,
    } as DOMRect);
    const { said, picked } = at(0.4);
    vi.restoreAllMocks();
    expect(said).toMatch(/, a: one; two; three$/);
    expect(picked).toHaveBeenLastCalledWith(expect.objectContaining({ label: 'one' }));
  });

  it('says first the span, where Enter takes the span', () => {
    const { said, picked } = at(20);
    expect(said).toMatch(/, a: one; two; three$/);
    expect(picked).toHaveBeenLastCalledWith(expect.objectContaining({ label: 'one' }));
  });
});
