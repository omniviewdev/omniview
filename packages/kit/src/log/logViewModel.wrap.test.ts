// The model of a wrapped log list (LOGS-MS D11, MNR-L1): the rows are not one height, so every place that asked how far down a row is, which row is at an offset or how many rows a page is goes through
// the height index (`wrapLayout`). What is asserted is what a reader sees: the list's height and where its window is; a reader at the end stays at the end across appends and a change of width; a reader who
// scrolled back stays on the first line they were looking at across a change of width, a change of filter, a head that is evicted and a line that is measured or expanded; Find shows its line; a page is the rows
// in view. The answers are checked against a sum of the heights the slow way, written here from the rule (a line of N characters is ceil(N / columns) rows, the density's row and a line for each row after the first).
// The feed and the clock are the test's, as in the ordering tests.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SyntheticFeed } from '../components/LogView/syntheticFeed';
import { LineBuffer } from './lineBuffer';
import { LEVEL_RANK } from './level';
import { LogViewModel, STATS_INTERVAL_MS, type ViewModelOptions } from './logViewModel';
import type { LogFeedSource } from './types';

const FRAME_MS = 16;
const BASE = Date.UTC(2024, 0, 15, 10, 30, 0);
const ROW = 24;
const LINE = 18;
const CELL = 8;
const VIEWPORT = 600;
const WIDTH = 640;

/** The clock of a test: frames run when it passes a multiple of 16 ms, timers when it passes their time. */
class Clock {
  now = 0;
  private serial = 0;
  private readonly frames = new Map<number, () => void>();
  private readonly timers = new Map<number, { readonly at: number; readonly run: () => void }>();

  readonly schedule = (callback: () => void): (() => void) => {
    const id = (this.serial += 1);
    this.frames.set(id, callback);
    return () => {
      this.frames.delete(id);
    };
  };

  readonly timer = (callback: () => void, ms: number): (() => void) => {
    const id = (this.serial += 1);
    this.timers.set(id, { at: this.now + ms, run: callback });
    return () => {
      this.timers.delete(id);
    };
  };

  advance(ms: number): void {
    const end = this.now + ms;
    while (this.now < end) {
      this.now = Math.min(end, this.now + FRAME_MS);
      for (const [id, timer] of [...this.timers]) {
        if (timer.at <= this.now) {
          this.timers.delete(id);
          timer.run();
        }
      }

      const asked = [...this.frames.values()];
      this.frames.clear();
      asked.forEach((run) => {
        run();
      });
    }
  }
}

/** The rows of a line at `columns`, the heights of rows, and the position of every row of a list: the rule, written out. */
const rowsOf = (text: string, columns: number): number =>
  Math.max(1, Math.ceil(text.length / columns));
const heightOf = (text: string, columns: number, open = false): number => {
  const rows = rowsOf(text, columns);
  const cut = rows > 50;
  return ROW + ((cut && !open ? 50 : rows) - 1) * LINE + (cut ? LINE : 0);
};

type Placed = { readonly heights: number[]; readonly tops: number[]; readonly total: number };
function place(
  texts: readonly string[],
  columns: number,
  open: ReadonlySet<number> = new Set(),
): Placed {
  const heights = texts.map((text, index) => heightOf(text, columns, open.has(index)));
  const tops: number[] = [];
  let total = 0;
  for (const height of heights) {
    tops.push(total);
    total += height;
  }

  return { heights, tops, total };
}

/** The row a scroll offset is in, and how far into it. */
function rowAt(
  placed: Placed,
  offset: number,
): { readonly index: number; readonly within: number } {
  let index = 0;
  while (
    index + 1 < placed.tops.length &&
    (placed.tops[index + 1] ?? Number.POSITIVE_INFINITY) <= offset
  ) {
    index += 1;
  }

  return { index, within: offset - (placed.tops[index] ?? 0) };
}

/** Lines of every length from a few characters to a few hundred, in an order that is not sorted: 1 to 6 rows at 80 columns. */
const varied = (count: number, from = 0): string[] =>
  Array.from(
    { length: count },
    (_, index) => `${String(from + index)}:${'x'.repeat(((from + index) * 53) % 440)}`,
  );

type Options = Partial<ViewModelOptions> & {
  readonly sources?: readonly LogFeedSource[] | undefined;
  readonly width?: number | undefined;
};

function setup(options: Options = {}) {
  const { sources, width = WIDTH, ...over } = options;
  const clock = new Clock();
  // Each line is stamped a millisecond after the one before it: lines of several sources are put in the order of their clocks, and lines that share one are put by source.
  let tick = 0;
  const feed = new SyntheticFeed({
    rate: 0,
    clock: () => BASE + (tick += 1),
    ...(sources === undefined ? {} : { sources }),
  });
  const model = new LogViewModel(feed, {
    maxLines: 100_000,
    now: () => clock.now,
    schedule: clock.schedule,
    timer: clock.timer,
    wrap: true,
    ...over,
  });
  model.setRowHeight(ROW);
  model.setViewport(VIEWPORT);
  model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width });
  const published: unknown[] = [];
  model.subscribe(() => {
    published.push(model.getSnapshot());
  });
  model.attach();
  /** Lines of one source arrive and are read in the next frame. */
  const push = (texts: readonly string[]) => {
    feed.push(texts.map((text) => feed.line(text, 'info')));
    clock.advance(FRAME_MS * 2);
  };

  return { clock, feed, model, published, push };
}

describe('a list that wraps at the bound of characters', () => {
  it('keeps a reader who scrolled back on the line they read, in px', () => {
    const { clock, model, push } = setup();
    const long = 'x'.repeat(1024 * 1024);
    push(Array.from({ length: 32 }, () => long));
    const each = (model.getSnapshot().wrap?.height ?? 0) / 32;
    model.followOff();
    model.onScroll(each * 20);
    push(Array.from({ length: 5 }, () => long));
    clock.advance(FRAME_MS * 2);

    expect(each).toBeGreaterThan(ROW);
    expect(model.getSnapshot()).toMatchObject({
      following: false,
      count: 32,
      scroll: { top: each * 15 },
    });
  });
});

/** What the list says it is: the height of its content and the offset of its window, from the snapshot. */
const wrapOf = (model: LogViewModel) => {
  const wrap = model.getSnapshot().wrap;
  if (wrap === undefined) {
    throw new Error('the snapshot of a wrapped list has a `wrap`');
  }

  return wrap;
};

/** The offset the latest scroll command asks for (`end` is the end of the content: its height less the viewport). */
function commanded(model: LogViewModel): number {
  const command = model.getSnapshot().scroll;
  if (command === undefined) {
    throw new Error('no scroll command');
  }

  return command.top === 'end' ? Math.max(0, wrapOf(model).height - VIEWPORT) : command.top;
}

describe('a wrapped list', () => {
  it('is as high as its rows together, with its window where the rows before it end: at 80 columns a line of 81 characters is two rows', () => {
    const { model, push } = setup();
    const texts = ['a', 'x'.repeat(80), 'x'.repeat(81), 'x'.repeat(161), ''];
    push(texts);
    const snapshot = model.getSnapshot();
    expect(snapshot.count).toBe(5);
    expect(snapshot.wrap).toMatchObject({ height: 24 + 24 + 42 + 60 + 24, top: 0, columns: 80 });
    expect(snapshot.rows.map((row) => row.wrap?.height)).toEqual([24, 24, 42, 60, 24]);
    expect(snapshot.rows.map((row) => row.wrap?.rows)).toEqual([1, 1, 2, 3, 1]);
  });

  it('is windowed by the rows in view and not by a count of rows: the window starts where the first mounted row is, in px', () => {
    const { model, push } = setup();
    const texts = varied(2000);
    push(texts);
    const placed = place(texts, 80);
    expect(wrapOf(model).height).toBe(placed.total);
    const { window } = model.getSnapshot();
    expect(window.end).toBe(2000);
    expect(wrapOf(model).top).toBe(placed.tops[window.start]);
    // The window covers the viewport at the end of the content: the rows of the viewport are all mounted.
    const first = rowAt(placed, placed.total - VIEWPORT).index;
    expect(window.start).toBeLessThanOrEqual(first);
    // And it is a few rows more, not the log: 600 px of rows that are 2 to 6 rows high.
    expect(window.end - window.start).toBeLessThan(60);
    expect(model.getSnapshot().rows.length).toBe(window.end - window.start);
  });

  it('mounts the rows that are in view whatever their height, and a few more at each side', () => {
    const { model, push } = setup();
    const texts = varied(500);
    push(texts);
    const placed = place(texts, 80);
    const top = placed.tops[250] ?? 0;
    model.onScroll(top);
    const { window } = model.getSnapshot();
    const first = rowAt(placed, top).index;
    const last = rowAt(placed, top + VIEWPORT - 1e-6).index;
    expect(window.start).toBeLessThanOrEqual(first);
    expect(window.end).toBeGreaterThan(last);
    expect(wrapOf(model).top).toBe(placed.tops[window.start]);
  });

  it('takes the rows of a line as one, whatever it is long, when the list has measured no width', () => {
    const { model, push } = setup({ width: 0 });
    push(['x'.repeat(500)]);
    expect(wrapOf(model)).toMatchObject({ height: 24, columns: 0 });
  });

  it('is built again, once, for another width, and not for a width that changes no column', () => {
    const { model, push, published } = setup();
    const texts = varied(300);
    push(texts);
    const before = published.length;
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: WIDTH + 5 });
    expect(published.length).toBe(before);
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: 480 });
    expect(published.length).toBe(before + 1);
    expect(wrapOf(model)).toMatchObject({ columns: 60, height: place(texts, 60).total });
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: 481 });
    expect(published.length).toBe(before + 1);
  });

  it('is built again for another density, and for another line height', () => {
    const { model, push } = setup();
    const texts = varied(100);
    push(texts);
    model.setRowHeight(32);
    expect(wrapOf(model).height).toBe(
      texts.reduce((total, text) => total + 32 + (rowsOf(text, 80) - 1) * LINE, 0),
    );
    model.setWrapMetrics({ lineHeight: 20, cellWidth: CELL, width: WIDTH });
    expect(wrapOf(model).height).toBe(
      texts.reduce((total, text) => total + 32 + (rowsOf(text, 80) - 1) * 20, 0),
    );
  });
});

describe('a wrapped list mounts its overscan in px: about ten rows of the density above the view and ten below it, whatever the height of the rows', () => {
  /** A line of more than 50 rows at 80 columns: 24 px, 49 lines of 18 and the line of its control, 924 px. */
  const TALL = 'k'.repeat(5000);

  /** The rows `[start, end)` that hold the px from `overscan` above the view to `overscan` below it, each bound rounded outwards to whole steps of 4 rows of the density: the rule, written out. */
  function mounted(placed: Placed, top: number, density: number) {
    const overscan = 10 * density;
    const step = 4 * density;
    const low = Math.floor(Math.max(0, top - overscan) / step) * step;
    const high = Math.ceil((top + VIEWPORT + overscan) / step) * step;
    return { start: rowAt(placed, low).index, end: rowAt(placed, high - 1e-6).index + 1 };
  }

  it('mounts the rows that hold the overscan and no more: lines of 924 px mount three rows, where ten rows of them above the view and ten below it were twenty-eight bodies of 4,000 characters', () => {
    const texts = Array.from({ length: 300 }, () => TALL);
    const { model, push } = setup();
    push(texts);
    const placed = place(texts, 80);
    expect(placed.heights[150]).toBe(924);
    const top = (placed.tops[150] ?? 0) + 100;
    model.onScroll(top);
    const { window } = model.getSnapshot();
    expect(window).toEqual(mounted(placed, top, ROW));
    expect(window.end - window.start).toBe(3);
    expect(model.getSnapshot().rows.length).toBe(3);
    expect(wrapOf(model).top).toBe(placed.tops[window.start]);
  });

  it('mounts the same rows at the end of the log, where the reader follows it: the last row and the one before it', () => {
    const texts = Array.from({ length: 300 }, () => TALL);
    const { model, push } = setup();
    push(texts);
    expect(model.getSnapshot().following).toBe(true);
    const placed = place(texts, 80);
    const { window } = model.getSnapshot();
    expect(window).toEqual(mounted(placed, placed.total - VIEWPORT, ROW));
    expect(window.end).toBe(300);
    expect(window.end - window.start).toBeLessThanOrEqual(3);
  });

  it('mounts the rows of a list of one row height as it always did when every line fits in a row, at any offset and any density: ten rows at each side, in steps of four', () => {
    const texts = Array.from({ length: 500 }, (_, index) => `line ${String(index)}`);
    for (const density of [24, 32, 20]) {
      const wrapped = setup();
      const plain = setup({ wrap: false });
      for (const world of [wrapped, plain]) {
        world.model.setRowHeight(density);
        world.push(texts);
      }

      const total = 500 * density;
      for (const top of [
        0,
        1,
        density - 1,
        density,
        4 * density,
        100 * density,
        100 * density + 1,
        7777,
        total - VIEWPORT - 1,
        total - VIEWPORT,
        total,
      ]) {
        wrapped.model.onScroll(top);
        plain.model.onScroll(top);
        expect(wrapped.model.getSnapshot().window).toEqual(plain.model.getSnapshot().window);
      }
    }
  });

  it('mounts rows of different heights by the px they hold: the window is the rows that touch the overscan, wherever the reader is', () => {
    const texts = varied(2000);
    const { model, push } = setup();
    push(texts);
    const placed = place(texts, 80);
    for (const top of [0, 333, 5000, 51_234, placed.total / 2, placed.total - VIEWPORT - 7]) {
      model.onScroll(top);
      expect(model.getSnapshot().window).toEqual(mounted(placed, top, ROW));
    }
  });
});

describe('a wrapped list whose message cell has no width', () => {
  /** What a list that is hidden measures: nothing has a size. */
  const HIDDEN = { lineHeight: 0, cellWidth: 0, width: 0 };
  const tabbed = (n: number) => `${String(n)}\t${'x'.repeat(100)}`;

  it('keeps its layout when the list is hidden and shown again: no snapshot is published, the list is not asked to move, and a reader is as far into a tall line as they were', () => {
    const { model, push, published } = setup();
    const texts = [...varied(30), 'k'.repeat(500), ...varied(30, 31)];
    push(texts);
    const placed = place(texts, 80);
    // The line of 7 rows (132 px) is first in view, 60 px down.
    model.onScroll((placed.tops[30] ?? 0) + 60);
    const kept = {
      published: published.length,
      scroll: model.getSnapshot().scroll?.id,
      wrap: wrapOf(model),
    };
    model.setWrapMetrics(HIDDEN);
    expect(published.length).toBe(kept.published);
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: WIDTH });
    expect(published.length).toBe(kept.published);
    expect(model.getSnapshot().scroll?.id).toBe(kept.scroll);
    expect(wrapOf(model)).toEqual(kept.wrap);
  });

  it('keeps what the DOM said of the lines that are not computed: a line with a tab is not asked to be measured again when the list is shown', () => {
    const { model, push } = setup();
    push([tabbed(1), tabbed(2)]);
    const asked = () => model.getSnapshot().rows.filter((row) => row.wrap?.measure === true).length;
    expect(asked()).toBe(2);
    // Each is 103 characters, which are 2 rows at 80 columns: the DOM says 3.
    model.measureRows([
      [1, 3 * LINE],
      [2, 3 * LINE],
    ]);
    expect(asked()).toBe(0);
    model.setWrapMetrics(HIDDEN);
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: WIDTH });
    expect(asked()).toBe(0);
    expect(model.getSnapshot().rows.map((row) => row.wrap?.rows)).toEqual([3, 3]);
  });

  it('mounts no row for lines that come before the list has a width, and mounts them when it has one: a line is not drawn whole for want of columns to break it at', () => {
    const { model, push } = setup({ width: 0 });
    push(['x'.repeat(500), 'short']);
    expect(model.getSnapshot().count).toBe(2);
    expect(model.getSnapshot().rows).toEqual([]);
    expect(model.getSnapshot().window).toEqual({ start: 0, end: 0 });
    expect(wrapOf(model)).toMatchObject({ columns: 0, height: 48 });
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: WIDTH });
    expect(model.getSnapshot().rows.map((row) => row.wrap?.height)).toEqual([132, 24]);
  });
});

describe('a list that begins to wrap over the lines it holds', () => {
  it('mounts no row until the list has told its width: the snapshot it publishes then has the rows, cut, and no snapshot had them whole', () => {
    const { model, push, published } = setup({ wrap: false });
    push(['short', 'k'.repeat(100_000), 'tail']);
    model.setWrap(true);
    expect(model.getSnapshot().rows).toEqual([]);
    expect(wrapOf(model)).toMatchObject({ columns: 0 });
    const before = published.length;
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: WIDTH });
    expect(published.length).toBe(before + 1);
    const long = model
      .getSnapshot()
      .rows.find((row) => row.entry.kind === 'line' && row.entry.text.length === 100_000);
    expect(long?.wrap).toMatchObject({ rows: 50, control: 'more', cut: 4000 });
  });
});

describe('a wrapped list that follows the end', () => {
  it('stays at the end as lines arrive: the window is the last rows and each snapshot asks for the end', () => {
    const { model, push } = setup();
    const texts = varied(400);
    push(texts.slice(0, 200));
    expect(model.getSnapshot().following).toBe(true);
    for (let from = 200; from < 400; from += 20) {
      push(texts.slice(from, from + 20));
      const snapshot = model.getSnapshot();
      expect(snapshot.following).toBe(true);
      expect(snapshot.scroll?.top).toBe('end');
      expect(snapshot.window.end).toBe(from + 20);
      expect(snapshot.wrap?.height).toBe(place(texts.slice(0, from + 20), 80).total);
    }
  });

  it('stays at the end when the width changes: the end of the content that is taller or shorter', () => {
    const { model, push } = setup();
    const texts = varied(400);
    push(texts);
    const asked = model.getSnapshot().scroll?.id ?? 0;
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: 400 });
    const snapshot = model.getSnapshot();
    expect(snapshot.following).toBe(true);
    expect(snapshot.scroll).toMatchObject({ top: 'end' });
    expect(snapshot.scroll?.id).toBeGreaterThan(asked);
    expect(snapshot.window.end).toBe(400);
    expect(snapshot.wrap).toMatchObject({ columns: 50, height: place(texts, 50).total });
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: 960 });
    expect(model.getSnapshot().following).toBe(true);
    expect(model.getSnapshot().wrap?.height).toBe(place(texts, 120).total);
  });

  it('reads the end of the content as the offset at which the viewport ends at its height', () => {
    const { model, push } = setup();
    const texts = varied(400);
    push(texts);
    const total = place(texts, 80).total;
    // A scroll event at the end of the content does not leave it; one a few rows above it does.
    model.onScroll(total - VIEWPORT);
    expect(model.getSnapshot().following).toBe(true);
    model.onScroll(total - VIEWPORT - 100);
    expect(model.getSnapshot().following).toBe(false);
    model.onScroll(total - VIEWPORT);
    expect(model.getSnapshot().following).toBe(true);
  });
});

describe('a wrapped list that was scrolled back', () => {
  /** The first line from `from` on that takes at least `rows` rows at `columns`: a line that is tall enough to be scrolled into. */
  function tallFrom(texts: readonly string[], from: number, rows: number, columns: number): number {
    const found = texts.findIndex((text, index) => index >= from && rowsOf(text, columns) >= rows);
    expect(found).toBeGreaterThanOrEqual(0);
    return found;
  }

  /** The list scrolled so that line `index` of `texts` is the first in view, `into` px down its own rows (which is a place in the line). */
  function scrolledTo(
    texts: readonly string[],
    index: number,
    into: number,
    options: Options = {},
  ) {
    const world = setup(options);
    world.push(texts);
    const columns = Math.floor((options.width ?? WIDTH) / CELL);
    expect(into).toBeLessThan(heightOf(texts[index] ?? '', columns));
    const top = (place(texts, columns).tops[index] ?? 0) + into;
    world.model.onScroll(top);
    expect(world.model.getSnapshot().following).toBe(false);
    return { ...world, top };
  }

  it('keeps the first line in view at the same place in it when the width changes: the line, and how far into it', () => {
    const texts = varied(600);
    // A line of four rows or more at 80 columns, 25 px down it (the second of its rows).
    const at = tallFrom(texts, 300, 4, 80);
    const { model } = scrolledTo(texts, at, 25);
    const asked = model.getSnapshot().scroll?.id ?? 0;
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: 320 });
    const after = place(texts, 40);
    // The 25 px into the line is where it was, if the line is that tall now, else the end of the line.
    const expected = (after.tops[at] ?? 0) + Math.min(25, (after.heights[at] ?? 0) - 1);
    expect(model.getSnapshot().scroll?.id).toBeGreaterThan(asked);
    expect(commanded(model)).toBe(expected);
    expect(rowAt(after, commanded(model)).index).toBe(at);
    expect(model.getSnapshot().following).toBe(false);
  });

  it('keeps it when the lines get shorter, and the line it was in is shorter now: at its end, when the place in it is past that', () => {
    const texts = varied(600);
    const at = tallFrom(texts, 400, 4, 40);
    const { model } = scrolledTo(texts, at, 55, { width: 320 });
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: 1600 });
    const after = place(texts, 200);
    expect(rowAt(after, commanded(model)).index).toBe(at);
    expect(commanded(model)).toBe(
      (after.tops[at] ?? 0) + Math.min(55, (after.heights[at] ?? 0) - 1),
    );
    // The line is two rows at 200 columns, or one: 55 px is past its end if it is one.
    expect(after.heights[at]).toBeLessThanOrEqual(60);
  });

  it('keeps it when the density changes', () => {
    const texts = varied(600);
    const { model } = scrolledTo(texts, 123, 10);
    model.setRowHeight(32);
    const heights = texts.map((text) => 32 + (rowsOf(text, 80) - 1) * LINE);
    const top = heights.slice(0, 123).reduce((total, height) => total + height, 0);
    expect(commanded(model)).toBe(top + 10);
  });

  it('keeps it when the reader hides a source: the line, or the next line that shows when it is hidden', () => {
    const SOURCES: readonly LogFeedSource[] = [{ id: 'a' }, { id: 'b' }];
    const world = setup({ sources: SOURCES });
    const texts = varied(400);
    world.feed.push(
      texts.map((text, index) => world.feed.line(text, 'info', index % 2 === 0 ? 'a' : 'b')),
    );
    world.clock.advance(400);
    expect(world.model.getSnapshot().count).toBe(400);
    const before = place(texts, 80);
    // The first in view is line 201 (a `b` line, written by the second source), 12 px into it.
    world.model.onScroll((before.tops[201] ?? 0) + 12);
    world.model.setHiddenSources(new Set(['a']));
    world.clock.advance(FRAME_MS * 2);
    const shown = texts.filter((_, index) => index % 2 === 1);
    const after = place(shown, 80);
    const at = shown.indexOf(texts[201] ?? '');
    expect(world.model.getSnapshot().count).toBe(200);
    expect(wrapOf(world.model).height).toBe(after.total);
    expect(commanded(world.model)).toBe(
      (after.tops[at] ?? 0) + Math.min(12, (after.heights[at] ?? 0) - 1),
    );
    // Hidden, the line it was in is gone: the next one that shows is first in view, from its top.
    world.model.setHiddenSources(new Set());
    world.clock.advance(FRAME_MS * 2);
    world.model.onScroll((before.tops[200] ?? 0) + 5);
    world.model.setHiddenSources(new Set(['a']));
    world.clock.advance(FRAME_MS * 2);
    const next = shown.indexOf(texts[201] ?? '');
    expect(commanded(world.model)).toBe(after.tops[next] ?? 0);
  });

  it('keeps it when the reader changes the level: the rows that show are built again in one pass', () => {
    const { model, feed, clock } = setup();
    const texts = varied(300);
    feed.push(texts.map((text, index) => feed.line(text, index % 3 === 0 ? 'error' : 'info')));
    clock.advance(100);
    const before = place(texts, 80);
    model.onScroll((before.tops[150] ?? 0) + 7);
    model.setMinRank(LEVEL_RANK.error);
    const errors = texts.filter((_, index) => index % 3 === 0);
    const after = place(errors, 80);
    // 150 is an error line (150 % 3 === 0).
    const at = errors.indexOf(texts[150] ?? '');
    expect(model.getSnapshot().count).toBe(100);
    expect(wrapOf(model).height).toBe(after.total);
    expect(commanded(model)).toBe(
      (after.tops[at] ?? 0) + Math.min(7, (after.heights[at] ?? 0) - 1),
    );
  });

  it('keeps it when the head goes: the offset moves up by the px of the rows that left, line for line', () => {
    const { model, feed, clock } = setup({ maxLines: 100 });
    const texts = varied(260);
    feed.push(texts.slice(0, 100).map((text) => feed.line(text, 'info')));
    clock.advance(100);
    // Line 60 is first in view, 9 px into it. 100 lines are held (0 to 99).
    model.onScroll((place(texts.slice(0, 100), 80).tops[60] ?? 0) + 9);
    for (let from = 100; from < 260; from += 10) {
      feed.push(texts.slice(from, from + 10).map((text) => feed.line(text, 'info')));
      clock.advance(FRAME_MS * 2);
      const held = texts.slice(from + 10 - 100, from + 10);
      const placed = place(held, 80);
      expect(wrapOf(model).height).toBe(placed.total);
      // Line 60 is still first in view while it is held: it is row `60 - (from + 10 - 100)` of the rows held.
      const row = 60 - (from + 10 - 100);
      if (row >= 0) {
        expect(commanded(model)).toBe((placed.tops[row] ?? 0) + 9);
        expect(model.getSnapshot().following).toBe(false);
      } else {
        // It left: the reader is at the top of what is held.
        expect(commanded(model)).toBe(0);
      }
    }
  });

  it('does not move the list for a line that arrives at the tail: the offset is the same, and the strip counts it as unseen', () => {
    const texts = varied(300);
    const { model, push, clock } = scrolledTo(texts, 100, 0);
    const id = model.getSnapshot().scroll?.id;
    push(varied(20, 300));
    clock.advance(STATS_INTERVAL_MS + FRAME_MS);
    expect(model.getSnapshot().scroll?.id).toBe(id);
    expect(model.getStats().unseen).toBe(20);
  });
});

describe('a wrapped list whose lines are measured by the DOM', () => {
  const tabbed = (n: number) => `${String(n)}\t${'x'.repeat(100)}`;

  it('asks the row of a line with a tab to measure, and asks no other', () => {
    const { model, push } = setup();
    push(['plain', tabbed(2), 'also plain', 'caf\u00e9 ok']);
    expect(model.getSnapshot().rows.map((row) => row.wrap?.measure)).toEqual([
      false,
      true,
      false,
      true,
    ]);
  });

  it('takes what the DOM says as the rows of the line, once: the list is as high as the rows say, and the row is not asked again', () => {
    const { model, push, published } = setup();
    push(['plain', tabbed(2), 'also plain', tabbed(4)]);
    const n = model.getSnapshot().rows[1]?.entry.n ?? 0;
    expect(wrapOf(model).height).toBe(24 + 42 + 24 + 42);
    expect(wrapOf(model).measure).toBe(true);
    const before = published.length;
    // The DOM drew it in four rows.
    model.measureRows([[n, 72]]);
    expect(published.length).toBe(before + 1);
    expect(wrapOf(model).height).toBe(24 + 78 + 24 + 42);
    expect(model.getSnapshot().rows[1]?.wrap).toMatchObject({
      rows: 4,
      height: 78,
      measure: false,
    });
    // Told again, it is the same: nothing changes and nothing is published.
    model.measureRows([[n, 72]]);
    expect(published.length).toBe(before + 1);
    // A line that the DOM drew in the rows that were estimated for it (two) changes no height and is not published: the snapshot that comes next says it is not asked again, and the other line is no longer asked either.
    model.measureRows([[model.getSnapshot().rows[3]?.entry.n ?? 0, 36]]);
    expect(published.length).toBe(before + 1);
    model.select(1, false);
    expect(model.getSnapshot().rows[3]?.wrap?.measure).toBe(false);
    expect(wrapOf(model).measure).toBe(false);
  });

  it('takes the rows of several lines at once, and publishes once for all of them', () => {
    const { model, push, published } = setup();
    push(['plain', tabbed(2), 'also plain', tabbed(4)]);
    const before = published.length;
    const [a, b] = [1, 3].map((row) => model.getSnapshot().rows[row]?.entry.n ?? 0);
    model.measureRows([
      [a ?? 0, 72],
      [b ?? 0, 90],
    ]);
    expect(published.length).toBe(before + 1);
    expect(wrapOf(model).height).toBe(24 + 78 + 24 + 96);
    expect(model.getSnapshot().rows.map((row) => row.wrap?.measure)).toEqual([
      false,
      false,
      false,
      false,
    ]);
  });

  it('says nothing of a row that is not in the list, a marker, or a measure of no height', () => {
    const { model, feed, clock, push, published } = setup();
    push(['plain']);
    feed.drop(5);
    feed.push([feed.line('after', 'info')]);
    clock.advance(100);
    const marker = model.getSnapshot().rows.find((row) => row.entry.kind === 'gap')?.entry.n ?? 0;
    expect(marker).toBeGreaterThan(0);
    const before = published.length;
    model.measureRows([
      [999, 72],
      [0, 72],
      [marker, 72],
      [model.getSnapshot().rows[0]?.entry.n ?? 0, 0],
    ]);
    expect(published.length).toBe(before);
  });

  it('keeps the first line in view where it is when a row above it is measured taller: the offset moves by what the row grew', () => {
    const { model, push } = setup();
    const texts = ['a', tabbed(1), 'b', 'c'.repeat(400), 'd'.repeat(400), 'e', ...varied(200)];
    push(texts);
    const placed = place(texts, 80);
    // The first line in view is line 4, 3 px into it.
    model.onScroll((placed.tops[4] ?? 0) + 3);
    const n =
      model
        .getSnapshot()
        .rows.find((row) => row.entry.kind === 'line' && row.entry.text === tabbed(1))?.entry.n ??
      0;
    expect(n).toBeGreaterThan(0);
    // The tab line was drawn in 6 rows, not the 2 that were estimated: 72 px taller.
    model.measureRows([[n, 108]]);
    expect(commanded(model)).toBe((placed.tops[4] ?? 0) + 3 + 72);
  });

  it('leaves the list where it is when the row measured is the first in view or below it', () => {
    const { model, push } = setup();
    const texts = ['a', 'b', tabbed(2), 'c', ...varied(100)];
    push(texts);
    const placed = place(texts, 80);
    model.onScroll((placed.tops[2] ?? 0) + 5);
    const id = model.getSnapshot().scroll?.id;
    const n =
      model
        .getSnapshot()
        .rows.find((row) => row.entry.kind === 'line' && row.entry.text === tabbed(2))?.entry.n ??
      0;
    model.measureRows([[n, 108]]);
    expect(model.getSnapshot().scroll?.id).toBe(id);
    expect(model.getSnapshot().wrap?.height).toBe(placed.total + 72);
  });

  it('keeps the end while following: a row measured taller asks for the end again', () => {
    const { model, push } = setup();
    push(['a', 'b', tabbed(2)]);
    const asked = model.getSnapshot().scroll?.id ?? 0;
    model.measureRows([[model.getSnapshot().rows[2]?.entry.n ?? 0, 108]]);
    expect(model.getSnapshot().scroll).toMatchObject({ top: 'end' });
    expect(model.getSnapshot().scroll?.id).toBeGreaterThan(asked);
  });

  it('asks the rows of such a line again when the columns change, and not when the filter does', () => {
    const { model, push } = setup();
    push(['plain', tabbed(2)]);
    const n = model.getSnapshot().rows[1]?.entry.n ?? 0;
    model.measureRows([[n, 72]]);
    model.setMinRank(0);
    model.setHiddenSources(new Set());
    expect(model.getSnapshot().rows[1]?.wrap?.measure).toBe(false);
    const epoch = wrapOf(model).epoch;
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: 400 });
    expect(model.getSnapshot().rows[1]?.wrap?.measure).toBe(true);
    expect(wrapOf(model).epoch).toBeGreaterThan(epoch);
  });

  describe('a measurement that is made in the commit of a measurement', () => {
    /** The rows of the window the snapshot asks to be measured, as the list reads them: each said to be one row of text, where its count says 3. */
    const measuresOf = (model: LogViewModel) =>
      model
        .getSnapshot()
        .rows.flatMap((row) => (row.wrap?.measure === true ? [[row.entry.n, LINE] as const] : []));
    const longTabs = (count: number) =>
      Array.from({ length: count }, (_, index) => `${String(index)}\t${'x'.repeat(200)}`);

    it('is taken, and published in the next frame: a frame has one commit more than its own for the rows it mounted, and the rows that came into view after it wait', () => {
      const { model, push, published, clock } = setup();
      push(longTabs(60));
      const first = model.getSnapshot();
      const asked = measuresOf(model);
      expect(asked.length).toBeGreaterThan(0);
      const before = published.length;
      // The rows of the first snapshot say one row each (24 px where 60 were counted): the list is shorter, and more rows come into the window.
      model.measureRows(asked, first.version);
      expect(published.length).toBe(before + 1);
      const second = model.getSnapshot();
      const more = measuresOf(model);
      expect(more.length).toBeGreaterThan(0);
      // The commit of that snapshot measures the rows that came in: they are taken into the layout, and not published in this frame.
      model.measureRows(more, second.version);
      expect(published.length).toBe(before + 1);
      expect(model.getSnapshot()).toBe(second);
      // The next frame publishes them, with their heights.
      clock.advance(FRAME_MS);
      expect(published.length).toBe(before + 2);
      const third = model.getSnapshot();
      expect(third.version).toBeGreaterThan(second.version);
      expect(third.rows.filter((row) => row.wrap?.measure === true).length).toBeLessThan(
        more.length + asked.length,
      );
      expect(
        third.rows
          .filter(
            (row) =>
              row.wrap !== undefined && row.entry.n >= (more[0]?.[0] ?? 0) && !row.wrap.measure,
          )
          .every((row) => row.wrap?.height === 24),
      ).toBe(true);
    });

    it('is published at once when it is not made in the commit of a measurement: a reader who scrolls, or lines that come, mount rows of their own', () => {
      const { model, push, published } = setup();
      push(longTabs(60));
      const asked = measuresOf(model);
      model.measureRows(asked, model.getSnapshot().version);
      const before = published.length;
      // Another snapshot, from a scroll, and its rows are measured: its own commit, and one more.
      model.onScroll(0);
      const scrolled = model.getSnapshot();
      const next = measuresOf(model);
      expect(next.length).toBeGreaterThan(0);
      model.measureRows(next, scrolled.version);
      expect(published.length).toBe(before + 2);
    });
  });
});

describe('a wrapped list with a line of more than 50 rows', () => {
  const long = 'y'.repeat(8000);

  /** The row of the long line, when the snapshot mounts it: a line of 924 px fills the view, and a short line beside it is more than the overscan (240 px) from the view, so it is not mounted. `model.entryAt(0)` is the first line, mounted or not. */
  const rowOfLong = (model: LogViewModel) =>
    model.getSnapshot().rows.find((row) => row.entry.kind === 'line' && row.entry.text === long);

  it('draws 50 rows of it and a control, and 100 rows and a control when it is expanded; and says how many characters are drawn while it is cut', () => {
    const { model, push } = setup();
    push(['first', long, 'last']);
    const row = rowOfLong(model);
    expect(row?.wrap).toMatchObject({ rows: 50, control: 'more', height: 924, cut: 4000 });
    expect(wrapOf(model).height).toBe(24 + 924 + 24);
    model.toggleLine(row?.entry.n ?? 0);
    expect(rowOfLong(model)?.wrap).toMatchObject({
      rows: 100,
      control: 'less',
      height: 24 + 99 * 18 + 18,
      cut: 0,
    });
    expect(wrapOf(model).height).toBe(24 + 1824 + 24);
    model.toggleLine(row?.entry.n ?? 0);
    expect(rowOfLong(model)?.wrap).toMatchObject({ rows: 50, control: 'more' });
    expect(wrapOf(model).height).toBe(24 + 924 + 24);
  });

  it('keeps the first line in view when it is expanded: the offset into it stays', () => {
    const { model, push } = setup();
    const texts = [...varied(50), long, ...varied(50, 50)];
    push(texts);
    // 700 px into the line, which is 924 px tall.
    const placed = place(texts, 80);
    model.onScroll((placed.tops[50] ?? 0) + 700);
    const n =
      model.getSnapshot().rows.find((row) => row.entry.kind === 'line' && row.entry.text === long)
        ?.entry.n ?? 0;
    expect(n).toBeGreaterThan(0);
    model.toggleLine(n);
    const open = place(texts, 80, new Set([50]));
    expect(commanded(model)).toBe((open.tops[50] ?? 0) + 700);
    // Cut again, with the reader 1,600 px into a line that is now 924 px tall: the end of the line.
    model.onScroll((open.tops[50] ?? 0) + 1600);
    model.toggleLine(n);
    expect(commanded(model)).toBe((placed.tops[50] ?? 0) + 924 - 1);
  });

  it('keeps an expansion while the line is held, and loses it with the line', () => {
    const { model, feed, clock } = setup({ maxLines: 3 });
    feed.push([feed.line('first', 'info'), feed.line(long, 'info'), feed.line('last', 'info')]);
    clock.advance(100);
    const n = rowOfLong(model)?.entry.n ?? 0;
    model.toggleLine(n);
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: 480 });
    expect(rowOfLong(model)?.wrap).toMatchObject({ control: 'less', rows: 134 });
    feed.push([feed.line('next', 'info'), feed.line('after', 'info')]);
    clock.advance(100);
    expect(model.getSnapshot().rows.map((row) => row.wrap?.control)).toEqual([
      undefined,
      undefined,
      undefined,
    ]);
  });

  it('does nothing for a line that is not cut, a row that is not there, or a list that is not wrapped', () => {
    const { model, push, published } = setup();
    push(['first', long]);
    const before = published.length;
    model.toggleLine(model.entryAt(0).n);
    model.toggleLine(999);
    expect(published.length).toBe(before);
  });

  it('refuses to be so tall that an engine cannot scroll it: the rows of a line that is cut get shorter, and an expansion that would pass the bound is refused', () => {
    const { model, push } = setup({ wrapMaxHeight: 5000 });
    push(Array.from({ length: 10 }, () => long));
    // Ten lines of 924 px are 9,240 px: over 5,000, so a line that is cut shows fewer rows.
    const snapshot = model.getSnapshot();
    expect(snapshot.wrap?.height).toBeLessThanOrEqual(5000);
    const cap = snapshot.rows[0]?.wrap?.rows ?? 0;
    expect(cap).toBeLessThan(50);
    expect(
      snapshot.rows.every((row) => row.wrap?.rows === cap && row.wrap.control === 'more'),
    ).toBe(true);
    // 100 rows would be more than the bound.
    model.toggleLine(snapshot.rows[0]?.entry.n ?? 0);
    expect(model.getSnapshot().rows[0]?.wrap?.control).toBe('more');
  });

  /** The line at the top of the view and how far into it, read from the rows the snapshot mounts: where the DOM would put them. */
  function lineAtTop(
    model: LogViewModel,
    top: number,
  ): { readonly text: string; readonly within: number } {
    const snapshot = model.getSnapshot();
    let at = snapshot.wrap?.top ?? 0;
    for (const row of snapshot.rows) {
      const height = row.wrap?.height ?? ROW;
      if (top < at + height) {
        return { text: row.entry.kind === 'line' ? row.entry.text : '', within: top - at };
      }

      at += height;
    }

    throw new Error(`the offset ${String(top)} is in no mounted row`);
  }

  it('keeps the first line in view when the cap drops, and asks for the end when it follows', () => {
    const scrolled = setup({ wrapMaxHeight: 12_000 });
    const lines = [...Array.from({ length: 10 }, () => long), ...varied(30)];
    scrolled.push(lines);
    expect(scrolled.model.getSnapshot().wrap?.height).toBeLessThan(12_000);
    // The first line in view is the 26th line, 5 px into it, below the ten lines that are cut.
    scrolled.model.onScroll((place(lines, 80).tops[25] ?? 0) + 5);
    expect(lineAtTop(scrolled.model, (place(lines, 80).tops[25] ?? 0) + 5)).toEqual({
      text: lines[25],
      within: 5,
    });
    scrolled.push(Array.from({ length: 10 }, () => long));
    const after = scrolled.model.getSnapshot();
    expect(after.wrap?.height).toBeLessThanOrEqual(12_000);
    const cap =
      after.rows.find((row) => row.entry.kind === 'line' && row.entry.text === long)?.wrap?.rows ??
      50;
    expect(cap).toBeLessThan(50);
    expect(lineAtTop(scrolled.model, commanded(scrolled.model))).toEqual({
      text: lines[25],
      within: 5,
    });
    expect(after.following).toBe(false);

    const following = setup({ wrapMaxHeight: 12_000 });
    following.push(Array.from({ length: 20 }, () => long));
    expect(following.model.getSnapshot().following).toBe(true);
    expect(following.model.getSnapshot().scroll?.top).toBe('end');
    expect(following.model.getSnapshot().wrap?.height).toBeLessThanOrEqual(12_000);
  });

  describe('expanded or cut again by a reader who follows the end', () => {
    const nOf = (model: LogViewModel) =>
      model.getSnapshot().rows.find((row) => row.entry.kind === 'line' && row.entry.text === long)
        ?.entry.n ?? 0;

    it('stops following and keeps the rows they were looking at: they are as far into the line as they were, and the rows the expansion adds are below the view', () => {
      const { model, push } = setup();
      const texts = [...varied(30), long];
      push(texts);
      expect(model.getSnapshot().following).toBe(true);
      const placed = place(texts, 80);
      const top = placed.tops[30] ?? 0;
      // At the end the view shows the last 600 px of the line, which is 924 px: from its row 19 to its control.
      model.toggleLine(nOf(model));
      expect(model.getSnapshot().following).toBe(false);
      expect(model.getSnapshot().scroll?.top).not.toBe('end');
      expect(commanded(model)).toBe(top + (placed.total - VIEWPORT - top));
      expect(
        model.getSnapshot().rows.find((row) => row.entry.n === nOf(model))?.wrap,
      ).toMatchObject({ rows: 100, control: 'less' });
      // The strip counts the lines that come from here as unseen: the reader is not at the end.
      push(['after']);
      expect(model.getSnapshot().following).toBe(false);
      expect(commanded(model)).toBe(top + (placed.total - VIEWPORT - top));
    });

    it('stops following and keeps them when it is cut again: the end of the line the reader was deep in, which is where the shorter line ends', () => {
      const { model, push } = setup();
      push([...varied(30), long]);
      const top = place([...varied(30), long], 80).tops[30] ?? 0;
      model.toggleLine(nOf(model));
      model.jumpToLatest();
      expect(model.getSnapshot().following).toBe(true);
      // At the end of the line drawn whole (1,824 px) the view is 1,224 px into it; cut again (924 px) the offset is past its end: the last 600 px of it, and not the end of the log that is followed.
      model.toggleLine(nOf(model));
      expect(model.getSnapshot().following).toBe(false);
      expect(model.getSnapshot().scroll?.top).not.toBe('end');
      expect(commanded(model)).toBe(top + 924 - VIEWPORT);
    });

    it('leaves a reader who follows the end where they are when the line is not cut: nothing changed, so they go on following', () => {
      const { model, push, published } = setup();
      push(['first', long]);
      const before = published.length;
      model.toggleLine(model.entryAt(0).n);
      expect(model.getSnapshot().following).toBe(true);
      expect(published.length).toBe(before);
    });
  });

  describe('a line that cannot be expanded', () => {
    it('says so in its row, and nothing else moves: the list is where it was, and a reader who follows goes on following', () => {
      const { model, push, published } = setup({ wrapMaxHeight: 1000 });
      push(['first', long]);
      const n = rowOfLong(model)?.entry.n ?? 0;
      const before = { published: published.length, command: model.getSnapshot().scroll?.id };
      expect(model.toggleLine(n)).toBe(true);
      expect(published.length).toBe(before.published + 1);
      expect(rowOfLong(model)?.wrap).toMatchObject({ rows: 50, control: 'more', refused: true });
      expect(model.getSnapshot().following).toBe(true);
      expect(model.getSnapshot().scroll?.id).toBe(before.command);
      // A line that is not cut has nothing to refuse: no key is taken and nothing is published.
      expect(model.toggleLine(model.entryAt(0).n)).toBe(false);
      expect(published.length).toBe(before.published + 1);
    });

    it('says it no more when the rows are laid out again', () => {
      const { model, push } = setup({ wrapMaxHeight: 1000 });
      push(['first', long]);
      model.toggleLine(rowOfLong(model)?.entry.n ?? 0);
      model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: 480 });
      expect(rowOfLong(model)?.wrap?.refused).toBe(false);
    });
  });

  describe('the cap of a line that is cut', () => {
    it('is 50 rows, and is told by `wrapCap` and in the snapshot of a list that wraps; a list that does not has none', () => {
      const { model, push } = setup();
      push(['first', long]);
      expect(model.wrapCap()).toBe(50);
      expect(wrapOf(model).cap).toBe(50);
      const plain = setup({ wrap: false });
      plain.push(['first', long]);
      expect(plain.model.wrapCap()).toBeUndefined();
      expect(plain.model.getSnapshot().wrap).toBeUndefined();
    });

    it('is the rows that fit when the content is too tall for an engine to scroll, and 50 again when it fits', () => {
      // Eight lines of 2,000 characters: 25 rows at 80 columns under the bound of 3,700 px, 200 at 10 columns, cut at the 24 that fit.
      const { model, push } = setup({ wrapMaxHeight: 3700 });
      push(Array.from({ length: 8 }, () => 'z'.repeat(2000)));
      model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: 80 });
      expect(model.wrapCap()).toBe(24);
      expect(wrapOf(model).cap).toBe(24);
      model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: WIDTH });
      expect(model.wrapCap()).toBe(50);
      expect(wrapOf(model).cap).toBe(50);
    });
  });
});

describe('a wrapped list whose rows are taller than an engine scrolls', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  /** What the rows of the window say of their lines: the rows they draw and their control. */
  const shapesOf = (model: LogViewModel) =>
    model.getSnapshot().rows.flatMap((row) => (row.wrap === undefined ? [] : [row.wrap]));

  it('shows 50 rows of a line that is cut again when the width is back: the cap is chosen from 50 at every build, and not kept from the narrowest width', () => {
    // Eight lines of 2,000 characters: 25 rows at 80 columns, 456 px each and 3,648 together under the bound of 3,700 px; at 10 columns they are 200 rows, cut at the 24 that fit.
    const { model, push } = setup({ wrapMaxHeight: 3700 });
    push(Array.from({ length: 8 }, () => 'z'.repeat(2000)));
    expect(shapesOf(model).length).toBeGreaterThan(0);
    expect(shapesOf(model).every((wrap) => wrap.rows === 25 && wrap.control === undefined)).toBe(
      true,
    );
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: 80 });
    expect(shapesOf(model).every((wrap) => wrap.rows === 24 && wrap.control === 'more')).toBe(true);
    expect(wrapOf(model).height).toBe(8 * 456);
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: WIDTH });
    expect(shapesOf(model).every((wrap) => wrap.rows === 25 && wrap.control === undefined)).toBe(
      true,
    );
    expect(wrapOf(model).height).toBe(8 * 456);
  });

  it('reads the buffer twice at most for a change of width that lowers the cap: one pass chooses it and one builds the rows, where each step of a lowering by one that changed no height was a build of its own', () => {
    const { model, push } = setup({ wrapMaxHeight: 200_000 });
    // 300 lines of 20 rows at 80 columns: 366 px, 109,800 px together. At 40 columns they are 40 rows and 726 px, 217,800 px, which is more than the bound; the cap that fits is 35.
    push(Array.from({ length: 300 }, () => 'q'.repeat(1600)));
    expect(wrapOf(model).height).toBe(300 * 366);
    const reads = vi.spyOn(LineBuffer.prototype, 'at');
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: 320 });
    // The two passes over the 300 entries, and the few rows of the window the snapshot is made of.
    expect(reads.mock.calls.length).toBeLessThanOrEqual(2 * 300 + 100);
    expect(wrapOf(model).height).toBe(300 * 654);
    expect(shapesOf(model).length).toBeGreaterThan(0);
    expect(shapesOf(model).every((wrap) => wrap.rows === 35 && wrap.control === 'more')).toBe(true);
  });
});

describe('a wrapped list asked to show a match, to move by a page, or to show the active line', () => {
  it('scrolls the line of the match to the middle of the view', () => {
    const { model, push, clock } = setup();
    const texts = varied(400);
    texts[250] = `${texts[250] ?? ''} needle`;
    push(texts);
    model.setSearch({ query: 'needle', regex: false, caseSensitive: false });
    clock.advance(100);
    model.stepMatch(1);
    const placed = place(texts, 80);
    const top = placed.tops[250] ?? 0;
    const height = placed.heights[250] ?? 0;
    expect(commanded(model)).toBe(
      Math.min(Math.max(0, top + height / 2 - VIEWPORT / 2), placed.total - VIEWPORT),
    );
    // The line is in the view.
    expect(commanded(model)).toBeLessThanOrEqual(top);
    expect(commanded(model) + VIEWPORT).toBeGreaterThanOrEqual(top + height);
    expect(model.getSnapshot().following).toBe(false);
  });

  describe('a match in a line of many rows', () => {
    const NEEDLE = { query: 'needle', regex: false, caseSensitive: false };
    /** Scrolls to the first match of a log of `texts`, and says where the list was asked to go and how the line of the match looks then. */
    function found(texts: readonly string[], options: Options = {}) {
      const world = setup(options);
      world.push(texts);
      world.model.setSearch(NEEDLE);
      world.clock.advance(100);
      expect(world.model.stepMatch(1)).toBe(true);
      const shape = world.model
        .getSnapshot()
        .rows.find((row) => row.entry.kind === 'line' && row.entry.text.includes('needle'))?.wrap;
      return { ...world, shape };
    }

    it('puts the row that holds it in the middle of the view, not the middle of the line: a match at the end of a line of 11 rows is the 11th row', () => {
      const long = `${'a'.repeat(800)} needle`;
      const texts = [...varied(60), long, ...varied(60, 60)];
      const { model } = found(texts);
      const placed = place(texts, 80);
      // The match is at the character 801, the row of the line that begins at 800: its 11th, 180 px down the rows of text, whose first is in the 3 px the density's row has over a line.
      expect(commanded(model)).toBe(
        (placed.tops[60] ?? 0) + 3 + 10 * LINE + LINE / 2 - VIEWPORT / 2,
      );
    });

    it('shows a match near the top of a line that is taller than the view: the row of the match is in view, and the middle of the line would have left it above', () => {
      const long = `${'k'.repeat(160)} needle ${'k'.repeat(7840)}`;
      const texts = [...varied(60), long, ...varied(60, 60)];
      const { model, shape } = found(texts);
      const top = place(texts, 80).tops[60] ?? 0;
      // The match is in the third row of 50 that are drawn (the line is 924 px, the middle of it 462 px down, and the 600 px view would then begin 162 px into the line).
      expect(shape).toMatchObject({ rows: 50, control: 'more' });
      expect(commanded(model)).toBe(top + 3 + 2 * LINE + LINE / 2 - VIEWPORT / 2);
      expect(commanded(model)).toBeLessThanOrEqual(top + 3 + 2 * LINE);
    });

    it('expands a line that is cut when the match is past what is drawn of it, and shows the row that holds it: a match at the character 8,001 of a line of 100 rows', () => {
      const long = `${'k'.repeat(8000)} needle`;
      const texts = [...varied(60), long, ...varied(60, 60)];
      const { model, shape } = found(texts);
      const top = place(texts, 80).tops[60] ?? 0;
      // Drawn whole the line is 8,007 characters: 101 rows, the match in the 101st (character 8,001 over 80 columns is row 100), and a control line after them.
      expect(shape).toMatchObject({ rows: 101, control: 'less', cut: 0 });
      expect(commanded(model)).toBe(top + 3 + 100 * LINE + LINE / 2 - VIEWPORT / 2);
      expect(model.getSnapshot().following).toBe(false);
    });

    it('does not expand a line whose match is in what is drawn of it: the match is in the cut, and the line stays as it is', () => {
      const long = `${'k'.repeat(3000)} needle ${'k'.repeat(5000)}`;
      const { shape } = found([...varied(60), long, ...varied(60, 60)]);
      expect(shape).toMatchObject({ rows: 50, control: 'more' });
    });

    it('leaves a line cut when an expansion would pass the height an engine scrolls: it shows the last row that is drawn, where the match would have been', () => {
      const long = `${'k'.repeat(8000)} needle`;
      const { model, shape } = found(['first', long], { wrapMaxHeight: 1000 });
      expect(shape).toMatchObject({ rows: 50, control: 'more' });
      // The content is 24 + 924 px and the view 600: the end of it.
      expect(commanded(model)).toBe(24 + 924 - VIEWPORT);
    });
  });

  it('moves by the rows in view less one: ten rows of three lines are a page of nine', () => {
    const { model, push } = setup();
    // Every line is 3 rows (60 px), so the 600 px view touches 10 of them.
    const texts = Array.from({ length: 200 }, (_, index) => `${String(index)}${'z'.repeat(170)}`);
    push(texts);
    model.onScroll(0);
    model.select(1, false);
    model.moveActive('pageDown', false);
    expect(model.getSnapshot().selection).toEqual({ anchor: 10, focus: 10 });
    model.moveActive('pageDown', false);
    expect(model.getSnapshot().selection).toEqual({ anchor: 19, focus: 19 });
    model.moveActive('pageUp', false);
    expect(model.getSnapshot().selection).toEqual({ anchor: 10, focus: 10 });
  });

  const threeRows = Array.from({ length: 200 }, (_, index) => `${String(index)}${'z'.repeat(170)}`);

  it('starts at the first line in view for a move down, and at the last for a move up, when nothing is active', () => {
    // 60 px a row: the offset 600 is the top of row 10 (ordinal 11), and the 600 px of the view end at 1,200, the end of row 19 (ordinal 20).
    const down = setup();
    down.push(threeRows);
    down.model.onScroll(600);
    down.model.moveActive(1, false);
    expect(down.model.getSnapshot().selection).toEqual({ anchor: 11, focus: 11 });
    const up = setup();
    up.push(threeRows);
    up.model.onScroll(600);
    up.model.moveActive(-1, false);
    expect(up.model.getSnapshot().selection).toEqual({ anchor: 20, focus: 20 });
  });

  it('shows the least of the active line that shows it: the bottom of a line below the view at the bottom of it, the top of a line above the view at the top', () => {
    const { model, push } = setup();
    push(threeRows);
    model.onScroll(0);
    model.select(1, false);
    // Fifteen lines down, the active line (index 15) is at 900 px and 60 px high: its bottom is at the bottom of the view, which is at 360.
    for (let step = 0; step < 15; step += 1) {
      model.moveActive(1, false);
    }

    expect(model.getSnapshot().selection?.focus).toBe(16);
    expect(commanded(model)).toBe(900 + 60 - VIEWPORT);
    // The reader scrolls on, a screen below, and steps back one line: the line above the view is at 840, and its top is at the top.
    model.onScroll(1200);
    model.moveActive(-1, false);
    expect(model.getSnapshot().selection?.focus).toBe(15);
    expect(commanded(model)).toBe(840);
  });

  it('shows the top of a line that is taller than the view, whichever way it was reached', () => {
    const { model, push } = setup({ wrapMaxHeight: 16_000_000 });
    const tall = 'q'.repeat(8000);
    push([...varied(30), tall, 'after']);
    model.toggleLine(
      model.getSnapshot().rows.find((row) => row.entry.kind === 'line' && row.entry.text === tall)
        ?.entry.n ?? 0,
    );
    const placed = place([...varied(30), tall, 'after'], 80, new Set([30]));
    model.onScroll(placed.tops[29] ?? 0);
    model.select(30, false);
    model.moveActive(1, false);
    expect(model.getSnapshot().selection?.focus).toBe(31);
    // The active line is line 30 of the log (ordinal 31): it is 1,824 px, taller than the 600 px view: its top is shown.
    expect(commanded(model)).toBe(placed.tops[30] ?? 0);
  });
});

describe('a wrapped list whose active line is taller than the view', () => {
  // 8,000 characters are 100 rows at 80 columns, cut at 50: 924 px, which is more than the 600 px view by 324 px, or 18 lines of text.
  const tall = 'q'.repeat(8000);
  const texts = [...varied(30), tall, ...varied(10, 100)];
  const TALL = 31;

  /** The list with the tall line active and its top at the top of the view (or `into` px down it). */
  function standing(into = 0) {
    const world = setup();
    world.push(texts);
    const top = place(texts, 80).tops[TALL - 1] ?? 0;
    world.model.onScroll(top + into);
    world.model.select(TALL, false);
    return { ...world, top };
  }

  const focusOf = (model: LogViewModel) => model.getSnapshot().selection?.focus;

  it('moves the view down it by a line of text for an arrow, and the active line stays until the bottom of the line is in view: then the arrow moves to the next line', () => {
    const { model, top } = standing();
    for (let step = 1; step <= 18; step += 1) {
      model.moveActive(1, false);
      expect(focusOf(model)).toBe(TALL);
      expect(commanded(model)).toBe(top + step * LINE);
    }

    model.moveActive(1, false);
    expect(focusOf(model)).toBe(TALL + 1);
  });

  it('moves the view down it by a page less a line for Page Down, to the bottom of the line and not past it, and then to the next line', () => {
    const { model, top } = standing();
    model.moveActive('pageDown', false);
    expect(focusOf(model)).toBe(TALL);
    expect(commanded(model)).toBe(top + 924 - VIEWPORT);
    model.moveActive('pageDown', false);
    expect(focusOf(model)).toBeGreaterThan(TALL);
  });

  it('moves the view up it before it moves to the previous line: by a line for an arrow and by a page for Page Up, to the top of the line and not past it', () => {
    const arrows = standing(924 - VIEWPORT);
    for (let step = 1; step <= 18; step += 1) {
      arrows.model.moveActive(-1, false);
      expect(focusOf(arrows.model)).toBe(TALL);
      expect(commanded(arrows.model)).toBe(arrows.top + 924 - VIEWPORT - step * LINE);
    }

    arrows.model.moveActive(-1, false);
    expect(focusOf(arrows.model)).toBe(TALL - 1);
    const pages = standing(924 - VIEWPORT);
    pages.model.moveActive('pageUp', false);
    expect(focusOf(pages.model)).toBe(TALL);
    expect(commanded(pages.model)).toBe(pages.top);
    pages.model.moveActive('pageUp', false);
    expect(focusOf(pages.model)).toBeLessThan(TALL);
  });

  it('does the same with Shift held: the range does not grow until the key moves to another line', () => {
    const { model, top } = standing();
    model.moveActive(1, true);
    expect(model.getSnapshot().selection).toEqual({ anchor: TALL, focus: TALL });
    expect(commanded(model)).toBe(top + LINE);
  });

  it('moves to the next line at once when the line is not in view: the keys of a list that was scrolled away from its active line are what they were', () => {
    const { model } = standing();
    model.onScroll(0);
    model.moveActive(1, false);
    expect(focusOf(model)).toBe(TALL + 1);
  });

  it('moves to the next line at once when the line is as tall as the view or shorter', () => {
    const { model, push } = setup();
    // 3 rows a line (60 px): 10 of them are the view.
    push(Array.from({ length: 40 }, (_, index) => `${String(index)}${'z'.repeat(170)}`));
    model.onScroll(0);
    model.select(1, false);
    model.moveActive(1, false);
    expect(model.getSnapshot().selection?.focus).toBe(2);
  });
});

describe('a wrapped list with markers and several sources', () => {
  it('gives a marker of dropped lines one row, in the middle of rows that are several', () => {
    const { model, feed, clock, push } = setup();
    push(['x'.repeat(300), 'y'.repeat(300)]);
    feed.drop(40);
    feed.push([feed.line('z'.repeat(300), 'info')]);
    clock.advance(100);
    const snapshot = model.getSnapshot();
    expect(snapshot.rows.map((row) => row.entry.kind)).toEqual(['line', 'line', 'gap', 'line']);
    // 300 characters at 80 columns are four rows of 18 px under the first 24: 78 px.
    expect(snapshot.rows.map((row) => row.wrap?.height)).toEqual([78, 78, undefined, 78]);
    expect(snapshot.wrap?.height).toBe(78 + 78 + 24 + 78);
  });

  it('is as high as the lines the stage let go, in the order of their clocks, after its hold of 150 ms', () => {
    const sources: readonly LogFeedSource[] = [{ id: 'a' }, { id: 'b' }];
    const { model, feed, clock } = setup({ sources });
    const texts = varied(60);
    feed.push(texts.map((text, index) => feed.line(text, 'info', index % 2 === 0 ? 'a' : 'b')));
    clock.advance(STATS_INTERVAL_MS);
    expect(model.getSnapshot().count).toBe(60);
    expect(wrapOf(model).height).toBe(place(texts, 80).total);
    expect(model.getSnapshot().sourceColumn).toBe(true);
  });

  it('is as high as the lines the filter shows', () => {
    const sources: readonly LogFeedSource[] = [{ id: 'a' }, { id: 'b' }];
    const { model, feed, clock } = setup({ sources });
    const texts = varied(40);
    feed.push(texts.map((text, index) => feed.line(text, 'info', index % 2 === 0 ? 'a' : 'b')));
    clock.advance(STATS_INTERVAL_MS);
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS * 2);
    expect(wrapOf(model).height).toBe(
      place(
        texts.filter((_, index) => index % 2 === 0),
        80,
      ).total,
    );
  });
});

describe('a wrapped list whose oldest entry is the marker of lines that were dropped, when the head of the buffer reaches it', () => {
  /** A line of 5 rows at 80 columns: 24 px and four lines of 18, 96 px. */
  const five = (n: number) => `${String(n)}:${'x'.repeat(380)}`;
  const MAX = 20;

  /** A full buffer of 20: the marker of 5 dropped lines first and 19 lines of 96 px after it, with a reader scrolled back to the 11th line of them, 10 px into it. The marker is a row of 24 px. */
  function scrolledBack() {
    const world = setup({ maxLines: MAX });
    world.feed.drop(5);
    world.push(Array.from({ length: MAX - 1 }, (_, index) => five(index)));
    expect(world.model.entryAt(0).kind).toBe('gap');
    expect(world.model.getSnapshot().count).toBe(MAX);
    const top = 24 + 10 * 96 + 10;
    world.model.onScroll(top);
    expect(world.model.getSnapshot().following).toBe(false);
    return { ...world, top };
  }

  it('keeps a reader on their line when the head goes and the marker becomes the first row of the list: the marker did not leave, and the line that went with it did', () => {
    const { model, push, top } = scrolledBack();
    // Two lines come in one frame: the first takes the place of the marker, which stays as the first row, and the second takes the place of the first line, which leaves with its 96 px.
    push([five(100), five(101)]);
    expect(model.getSnapshot().count).toBe(MAX + 1);
    expect(model.entryAt(1).kind).toBe('line');
    expect(commanded(model)).toBe(top - 96);
    // The line the reader was looking at, the 11th, is the 10th row of lines after the marker: 24 px and nine lines above it, and the 10 px into it.
    expect(commanded(model)).toBe(24 + 9 * 96 + 10);
  });

  it('keeps a reader on their line when the buffer is made smaller and the marker becomes the first row of the list', () => {
    const { model, top } = scrolledBack();
    // The two oldest entries go: the marker, which stays as the first row, and the first line.
    model.setMaxLines(MAX - 2);
    expect(model.getSnapshot().count).toBe(MAX - 1);
    expect(commanded(model)).toBe(top - 96);
    expect(commanded(model)).toBe(24 + 9 * 96 + 10);
  });
});

describe('a list that begins to wrap over lines with wide characters', () => {
  it('asks the DOM to measure the lines the list held before: a tab, a wide character and a combining mark are found when wrap is turned on, and the line of ASCII beside them is not asked', () => {
    const { model, push } = setup({ wrap: false });
    const wide = [
      `a\t${'x'.repeat(100)}`,
      `デプロイ${'x'.repeat(100)}`,
      `e\u0301${'x'.repeat(100)}`,
    ];
    push([...wide, `plain ${'x'.repeat(100)}`]);
    model.setWrap(true);
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: WIDTH });
    const asked = model
      .getSnapshot()
      .rows.filter((row) => row.wrap?.measure === true)
      .map((row) => (row.entry.kind === 'line' ? row.entry.text : ''));
    expect(asked).toEqual(wide);
  });
});

describe('a wrapped list that is built again for a change of what shows or of what it keeps', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('reads the buffer once for a change of the level: the index of the view and the rows of the layout are built in one pass (LOGS-MS 4.3), where each was a pass of its own', () => {
    const { model, feed, clock } = setup();
    const texts = varied(400);
    feed.push(texts.map((text, index) => feed.line(text, index % 3 === 0 ? 'error' : 'info')));
    clock.advance(100);
    const reads = vi.spyOn(LineBuffer.prototype, 'at');
    model.setMinRank(LEVEL_RANK.error);
    // The 400 entries, once, and the few rows of the window the snapshot is made of.
    expect(reads.mock.calls.length).toBeGreaterThanOrEqual(400);
    expect(reads.mock.calls.length).toBeLessThanOrEqual(400 + 100);
    const errors = texts.filter((_, index) => index % 3 === 0);
    expect(model.getSnapshot().count).toBe(errors.length);
    expect(wrapOf(model).height).toBe(place(errors, 80).total);
  });

  it('reads the buffer once for a change of the sources that show, in the frame that makes it', () => {
    const sources: readonly LogFeedSource[] = [{ id: 'a' }, { id: 'b' }];
    const { model, feed, clock } = setup({ sources });
    const texts = varied(400);
    feed.push(texts.map((text, index) => feed.line(text, 'info', index % 2 === 0 ? 'a' : 'b')));
    clock.advance(400);
    expect(model.getSnapshot().count).toBe(400);
    const reads = vi.spyOn(LineBuffer.prototype, 'at');
    model.setHiddenSources(new Set(['a']));
    clock.advance(FRAME_MS * 2);
    expect(reads.mock.calls.length).toBeGreaterThanOrEqual(400);
    expect(reads.mock.calls.length).toBeLessThanOrEqual(400 + 100);
    const shown = texts.filter((_, index) => index % 2 === 1);
    expect(model.getSnapshot().count).toBe(200);
    expect(wrapOf(model).height).toBe(place(shown, 80).total);
  });

  it('reads no entry of its own for a larger capacity that keeps the slots of its ring, and reads them once, to scan the lines for wide characters again, when the slots are other: a line with a tab is still asked to be measured', () => {
    const tabbed = `a\t${'x'.repeat(100)}`;
    // The line with a tab is among the last, in the view: the rows a snapshot mounts are the ones within the overscan of the view in px.
    const texts = [...varied(55), tabbed, ...varied(4, 56)];
    /** The entries read while the capacity goes to `capacity`, with the buffer's own (it moves every entry it keeps to the larger ring: a list that does not wrap reads them too). */
    const reading = (wrap: boolean, capacity: number) => {
      const world = setup({ maxLines: 100, wrap });
      world.push(texts);
      const reads = vi.spyOn(LineBuffer.prototype, 'at');
      const before = world.published.length;
      world.model.setMaxLines(capacity);
      const count = reads.mock.calls.length;
      reads.mockRestore();
      return { count, published: world.published.length - before, model: world.model };
    };

    const askedFor = (model: LogViewModel) =>
      model
        .getSnapshot()
        .rows.filter((row) => row.wrap?.measure === true)
        .map((row) => (row.entry.kind === 'line' ? row.entry.text : ''));
    // 100 and 120 are both 128 slots: the rows are the rows they were, and nothing is published.
    const same = reading(true, 120);
    expect(same.count).toBe(reading(false, 120).count);
    expect(same.published).toBe(0);
    // 300 is 512: the 60 entries are read once more, for the scan and the rows, and the line is as wide as it was.
    const other = reading(true, 300);
    expect(other.count - reading(false, 300).count).toBeGreaterThanOrEqual(60);
    expect(other.count - reading(false, 300).count).toBeLessThanOrEqual(60 + 100);
    expect(askedFor(other.model)).toEqual([tabbed]);
  });
});

describe('a wrapped list that holds as many lines as it keeps', () => {
  it('has the height of the lines it holds, after every frame, over many times round its buffer', () => {
    const { model, feed, clock } = setup({ maxLines: 50 });
    const texts = varied(400);
    for (let from = 0; from < 400; from += 17) {
      feed.push(texts.slice(from, from + 17).map((text) => feed.line(text, 'info')));
      clock.advance(FRAME_MS * 2);
      const held = texts.slice(
        Math.max(0, Math.min(from + 17, 400) - 50),
        Math.min(from + 17, 400),
      );
      expect(model.getSnapshot().count).toBe(held.length);
      expect(wrapOf(model).height).toBe(place(held, 80).total);
      const { window } = model.getSnapshot();
      expect(wrapOf(model).top).toBe(place(held, 80).tops[window.start]);
    }
  });

  it('gives up the rows of the lines a smaller cap drops, and keeps the reader on their line', () => {
    const { model, push } = setup();
    const texts = varied(200);
    push(texts);
    model.onScroll((place(texts, 80).tops[150] ?? 0) + 4);
    model.setMaxLines(100);
    const held = texts.slice(100);
    const placed = place(held, 80);
    expect(model.getSnapshot().count).toBe(100);
    expect(wrapOf(model).height).toBe(placed.total);
    expect(commanded(model)).toBe((placed.tops[50] ?? 0) + 4);
  });

  it('is laid out again for a larger cap, and holds every line it had', () => {
    const { model, push } = setup({ maxLines: 50 });
    const texts = varied(120);
    push(texts);
    model.setMaxLines(200);
    push(varied(100, 120));
    const held = [...texts.slice(70), ...varied(100, 120)];
    expect(model.getSnapshot().count).toBe(150);
    expect(wrapOf(model).height).toBe(place(held, 80).total);
  });

  it('is empty after a clear, and starts again', () => {
    const { model, push } = setup();
    push(varied(100));
    model.clear();
    expect(model.getSnapshot().count).toBe(0);
    expect(wrapOf(model).height).toBe(0);
    push(['x'.repeat(100)]);
    expect(wrapOf(model).height).toBe(42);
  });
});

describe('a list that is wrapped, and then is not, and then is again', () => {
  it('is the fixed-height list again when it is not: no `wrap` in its snapshot or its rows, and the offset of the first line in view moved to it', () => {
    const { model, push } = setup();
    const texts = varied(300);
    push(texts);
    model.onScroll((place(texts, 80).tops[120] ?? 0) + 10);
    model.setWrap(false);
    const snapshot = model.getSnapshot();
    expect(snapshot.wrap).toBeUndefined();
    expect(snapshot.rows.every((row) => row.wrap === undefined)).toBe(true);
    // 2,890 px: the first row in view is 120, the view ends in row 145; ten rows of overscan each way, in steps of four.
    expect(snapshot.window).toEqual({ start: 108, end: 156 });
    expect(commanded(model)).toBe(120 * ROW + 10);
  });

  it('is wrapped again from the rows it holds, with the first line in view kept', () => {
    const { model, push } = setup({ wrap: false });
    expect(model.getSnapshot().wrap).toBeUndefined();
    const texts = varied(300);
    push(texts);
    model.onScroll(120 * ROW + 10);
    model.setWrap(true);
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: WIDTH });
    const placed = place(texts, 80);
    expect(wrapOf(model).height).toBe(placed.total);
    expect(commanded(model)).toBe((placed.tops[120] ?? 0) + 10);
    // Told again: nothing to do.
    const id = model.getSnapshot().scroll?.id;
    model.setWrap(true);
    expect(model.getSnapshot().scroll?.id).toBe(id);
  });

  it('follows the end through the change', () => {
    const { model, push } = setup({ wrap: false });
    push(varied(100));
    model.setWrap(true);
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: WIDTH });
    expect(model.getSnapshot().following).toBe(true);
    expect(model.getSnapshot().scroll?.top).toBe('end');
  });
});

describe('a list that is not wrapped', () => {
  it('has no `wrap` in its snapshot or its rows, ignores what a list that is wrapped is told, and is windowed by its one row height as it always was', () => {
    const { model, push, published } = setup({ wrap: false });
    push(varied(500));
    const before = published.length;
    model.setWrapMetrics({ lineHeight: LINE, cellWidth: CELL, width: 320 });
    model.measureRows([[5, 72]]);
    model.toggleLine(5);
    expect(published.length).toBe(before);
    const snapshot = model.getSnapshot();
    expect(snapshot.wrap).toBeUndefined();
    expect(snapshot.rows.every((row) => row.wrap === undefined)).toBe(true);
    // 500 rows of 24 px, at the end of 600 px: the window ends at the last row.
    expect(snapshot.window.end).toBe(500);
  });
});

describe('what Copy and the selection read of a wrapped list', () => {
  it('is the lines the list holds, as it is for a list that is not wrapped: a wrap changes how a line is drawn, not what it says', () => {
    const texts = varied(60);
    const wrapped = setup();
    const plain = setup({ wrap: false });
    wrapped.push(texts);
    plain.push(texts);
    wrapped.model.select(5, false);
    wrapped.model.select(9, true);
    plain.model.select(5, false);
    plain.model.select(9, true);
    expect(wrapped.model.copyLines()).toEqual(plain.model.copyLines());
    expect(wrapped.model.copyText()).toEqual(plain.model.copyText());
    expect(wrapped.model.getSnapshot().selection).toEqual(plain.model.getSnapshot().selection);
  });
});

describe('a wrapped list renders once for each frame', () => {
  it('publishes one snapshot for any number of batches in a frame, as a list that is not wrapped does (MNR-L2)', () => {
    const { model, feed, clock, published } = setup();
    clock.advance(FRAME_MS);
    published.length = 0;
    for (let batch = 0; batch < 100; batch += 1) {
      feed.push(varied(100, batch * 100).map((text) => feed.line(text, 'info')));
    }

    clock.advance(FRAME_MS);
    expect(published.length).toBe(1);
    expect(model.getSnapshot().count).toBe(10_000);
  });
});
