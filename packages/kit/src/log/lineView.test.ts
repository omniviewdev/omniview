// The lines the viewer shows: the whole buffer, or only those at or above a minimum level (All, Debug+, Info+, Warn+, Error+). A view over the whole
// buffer holds no index of its own; a filtered one holds the ordinals that pass, kept in step with the buffer as lines come and the head goes.
import { describe, expect, it } from 'vitest';
import { LineBuffer } from './lineBuffer';
import { LEVEL_RANK } from './level';
import { LineView, type SourceMask } from './lineView';
import type { GapEntry, LineEntry, LogEntry, LogLevel, MarkerEntry } from './types';

const line = (n: number, level?: LogLevel): LineEntry => ({
  kind: 'line',
  n,
  seq: n,
  source: '',
  timestamp: '',
  text: `line ${n}`,
  level,
  runs: undefined,
});
const gap = (n: number): GapEntry => ({ kind: 'gap', n, dropped: 5 });

/** Pushes entries through the buffer and the view the way the model does: the buffer first, then the view learns of the entry and of the eviction. */
function feed(buffer: LineBuffer, view: LineView, entries: ReadonlyArray<(n: number) => LogEntry>) {
  for (const make of entries) {
    const evicted = buffer.push(make(buffer.next));
    view.pushed(buffer.at(buffer.length - 1), evicted);
  }
}

const ordinals = (view: LineView) =>
  Array.from({ length: view.length }, (_, index) => view.ordinalAt(index));

describe('the ranks', () => {
  it("are the scale's own, trace 1 up to fatal 6: the numbers a log line's level has on the wire", () => {
    expect(LEVEL_RANK).toEqual({ trace: 1, debug: 2, info: 3, warn: 4, error: 5, fatal: 6 });
  });
});

describe('a view of everything', () => {
  it('mirrors the buffer, by index and by ordinal, with no index of its own', () => {
    const buffer = new LineBuffer(5);
    const view = new LineView(buffer);
    feed(buffer, view, [(n) => line(n), (n) => gap(n), (n) => line(n, 'error')]);
    expect(view.length).toBe(3);
    expect(view.indexSize).toBe(0);
    expect(ordinals(view)).toEqual([1, 2, 3]);
    expect(view.at(2).n).toBe(3);
    expect(view.lowerBound(2)).toBe(1);
    expect(view.lowerBound(99)).toBe(3);
    expect(view.lowerBound(0)).toBe(0);
  });

  it('follows the head as the ring overwrites it', () => {
    const buffer = new LineBuffer(3);
    const view = new LineView(buffer);
    feed(
      buffer,
      view,
      Array.from({ length: 10 }, () => (n: number) => line(n)),
    );
    expect(ordinals(view)).toEqual([8, 9, 10]);
    expect(view.lowerBound(9)).toBe(1);
    expect(view.lowerBound(3)).toBe(0);
  });
});

describe('a view at or above a minimum level', () => {
  const mixed: ReadonlyArray<(n: number) => LineEntry | GapEntry> = [
    (n) => line(n, 'debug'), // 1
    (n) => line(n, 'info'), // 2
    (n) => line(n), // 3  no level: counts as info, as the mock does (LEVEL_RANK[level] ?? 1)
    (n) => line(n, 'warn'), // 4
    (n) => gap(n), // 5  a marker always shows
    (n) => line(n, 'error'), // 6
    (n) => line(n, 'trace'), // 7
    (n) => line(n, 'fatal'), // 8
  ];

  it.each([
    ['All', 0, [1, 2, 3, 4, 5, 6, 7, 8]],
    ['Debug+', LEVEL_RANK.debug, [1, 2, 3, 4, 5, 6, 8]],
    ['Info+', LEVEL_RANK.info, [2, 3, 4, 5, 6, 8]],
    ['Warn+', LEVEL_RANK.warn, [4, 5, 6, 8]],
    ['Error+', LEVEL_RANK.error, [5, 6, 8]],
    ['a rank of fatal alone', LEVEL_RANK.fatal, [5, 8]],
  ])('%s shows %j', (_choice, rank, expected) => {
    const buffer = new LineBuffer(20);
    const view = new LineView(buffer);
    feed(buffer, view, mixed);
    view.setMinRank(rank);
    expect(ordinals(view)).toEqual(expected);
    expect(view.length).toBe(expected.length);
    expected.forEach((n, index) => {
      expect(view.at(index).n).toBe(n);
    });
  });

  it('learns of the lines that come after the rank was set, and ignores those below it', () => {
    const buffer = new LineBuffer(20);
    const view = new LineView(buffer);
    view.setMinRank(LEVEL_RANK.warn);
    feed(buffer, view, [
      (n) => line(n, 'info'),
      (n) => line(n, 'warn'),
      (n) => line(n, 'debug'),
      (n) => line(n, 'error'),
    ]);
    expect(ordinals(view)).toEqual([2, 4]);
  });

  it('drops the ordinals of evicted entries from its head', () => {
    const buffer = new LineBuffer(4);
    const view = new LineView(buffer);
    view.setMinRank(LEVEL_RANK.warn);
    feed(buffer, view, [
      (n) => line(n, 'error'),
      (n) => line(n, 'info'),
      (n) => line(n, 'warn'),
      (n) => line(n, 'info'),
      (n) => line(n, 'error'),
      (n) => line(n, 'info'),
    ]);
    // The buffer holds 3..6: warn(3), info(4), error(5), info(6).
    expect(ordinals(view)).toEqual([3, 5]);
    expect(view.at(0).n).toBe(3);
  });

  it('finds the index of an ordinal by binary search over what it shows', () => {
    const buffer = new LineBuffer(50);
    const view = new LineView(buffer);
    feed(
      buffer,
      view,
      Array.from(
        { length: 40 },
        (_, index) => (n: number) => line(n, index % 5 === 0 ? 'error' : 'info'),
      ),
    );
    view.setMinRank(LEVEL_RANK.error);
    // Ordinals 1, 6, 11, ... 36 pass.
    expect(view.length).toBe(8);
    expect(view.lowerBound(1)).toBe(0);
    expect(view.lowerBound(2)).toBe(1);
    expect(view.lowerBound(11)).toBe(2);
    expect(view.lowerBound(37)).toBe(8);
  });

  it('counts the lines it shows, markers left out, through evictions', () => {
    const buffer = new LineBuffer(5);
    const view = new LineView(buffer);
    view.setMinRank(LEVEL_RANK.warn);
    feed(buffer, view, [
      (n) => line(n, 'error'),
      (n) => gap(n),
      (n) => line(n, 'info'),
      (n) => line(n, 'warn'),
      (n) => line(n, 'error'),
    ]);
    expect([view.length, view.lineCount]).toEqual([4, 3]);
    feed(buffer, view, [(n) => line(n, 'error')]);
    // The first error went: three lines and a marker remain.
    expect([view.length, view.lineCount]).toEqual([4, 3]);
    feed(buffer, view, [(n) => line(n, 'info')]);
    // The marker reached the head and stayed as the lead (L1): it is not a line, so the count of lines is the same.
    expect([view.length, view.lineCount]).toEqual([4, 3]);
    view.setMinRank(0);
    expect(view.lineCount).toBe(buffer.lines);
  });

  it('goes back to the whole buffer', () => {
    const buffer = new LineBuffer(20);
    const view = new LineView(buffer);
    feed(buffer, view, mixed);
    view.setMinRank(LEVEL_RANK.error);
    view.setMinRank(0);
    expect(ordinals(view)).toEqual([1, 2, 3, 4, 5, 6, 7, 8]);
    expect(view.indexSize).toBe(0);
  });

  it('keeps its index small however many lines come: the head is compacted', () => {
    const buffer = new LineBuffer(1000);
    const view = new LineView(buffer);
    view.setMinRank(LEVEL_RANK.info);
    feed(
      buffer,
      view,
      Array.from({ length: 50_000 }, () => (n: number) => line(n, 'info')),
    );
    expect(view.length).toBe(1000);
    expect(view.at(0).n).toBe(49_001);
    expect(view.indexSize).toBeLessThan(4 * 1000 + 8192);
  });
});

describe('a view when the buffer shrinks', () => {
  it('forgets the entries the buffer gave up, and counts the lines that remain: a view of everything and a filtered one', () => {
    const buffer = new LineBuffer(10);
    const view = new LineView(buffer);
    feed(buffer, view, [
      (n) => line(n, 'info'),
      (n) => gap(n),
      (n) => line(n, 'error'),
      (n) => line(n, 'warn'),
      (n) => line(n, 'error'),
      (n) => line(n, 'info'),
    ]);
    // The first line and the marker go; the marker stays as the lead (L1), so one row left the list, and the lead is numbered one before the first line held.
    expect(view.shrunk(buffer.resize(4))).toBe(1);
    expect([ordinals(view), view.lineCount]).toEqual([[2, 3, 4, 5, 6], 4]);

    const filtered = new LineBuffer(10);
    const errors = new LineView(filtered);
    feed(filtered, errors, [
      (n) => line(n, 'info'),
      (n) => gap(n),
      (n) => line(n, 'error'),
      (n) => line(n, 'warn'),
      (n) => line(n, 'error'),
      (n) => line(n, 'info'),
    ]);
    errors.setMinRank(LEVEL_RANK.error);
    // The marker and the two errors pass; the first error and the marker go with the head, and the marker stays as the lead (L1): one row left the list, and the lead and one line remain.
    expect(errors.length).toBe(3);
    expect(errors.shrunk(filtered.resize(3))).toBe(1);
    expect([ordinals(errors), errors.lineCount]).toEqual([[3, 5], 1]);
  });

  it('drops nothing from a view for a buffer that only grew', () => {
    const buffer = new LineBuffer(3);
    const view = new LineView(buffer);
    view.setMinRank(LEVEL_RANK.warn);
    feed(buffer, view, [(n) => line(n, 'warn'), (n) => line(n, 'error')]);
    expect(view.shrunk(buffer.resize(9))).toBe(0);
    expect([ordinals(view), view.lineCount]).toEqual([[1, 2], 2]);
  });
});

// A marker that reaches the head of a full buffer is not given up with the lines: it stays as the first row of the view, for the lines it stands for, while the view holds any
// line (L1). The lines the feed dropped are lost without the reader being told, otherwise: a catch-up of a whole buffer pushes the marker out in the frame that appended it.
describe('a marker that reaches the head', () => {
  const gapOf =
    (dropped: number) =>
    (n: number): GapEntry => ({ kind: 'gap', n, dropped });

  it('stays as the first row when the lines behind it go, and says what it stood for', () => {
    const buffer = new LineBuffer(4);
    const view = new LineView(buffer);
    feed(buffer, view, [gapOf(30), (n) => line(n), (n) => line(n), (n) => line(n), (n) => line(n)]);
    // The ring pushed the marker out of its head to make room for the fourth line; the view keeps it, one row beyond the buffer's own bound.
    expect(buffer.length).toBe(4);
    expect(view.length).toBe(5);
    expect(view.at(0)).toMatchObject({ kind: 'gap', dropped: 30 });
    expect(view.at(1).n).toBe(buffer.first);
    expect(view.lineCount).toBe(4);

    feed(
      buffer,
      view,
      Array.from({ length: 10 }, () => (n: number) => line(n)),
    );
    expect([view.length, view.at(0).kind, view.at(1).kind, view.lineCount]).toEqual([
      5,
      'gap',
      'line',
      4,
    ]);
    expect(view.at(0)).toMatchObject({ dropped: 30 });
  });

  it('numbers the row one before the oldest line, so the ordinals of the view stay in a row', () => {
    const buffer = new LineBuffer(3);
    const view = new LineView(buffer);
    feed(buffer, view, [
      gapOf(9),
      (n) => line(n),
      (n) => line(n),
      (n) => line(n),
      (n) => line(n),
      (n) => line(n),
    ]);
    expect(ordinals(view)).toEqual([
      buffer.first - 1,
      ...Array.from({ length: 3 }, (_, index) => buffer.first + index),
    ]);
    expect(view.lowerBound(0)).toBe(0);
    expect(view.lowerBound(buffer.first - 1)).toBe(0);
    expect(view.lowerBound(buffer.first)).toBe(1);
    expect(view.lowerBound(buffer.next)).toBe(4);
  });

  it('is told apart by what the feed dropped: two that reach the head are one row for their sum', () => {
    const buffer = new LineBuffer(3);
    const view = new LineView(buffer);
    feed(buffer, view, [
      (n) => line(n),
      gapOf(4),
      (n) => line(n),
      gapOf(6),
      (n) => line(n),
      (n) => line(n),
      (n) => line(n),
      (n) => line(n),
    ]);
    expect(view.at(0)).toMatchObject({ kind: 'gap', dropped: 10 });
    expect(Array.from({ length: view.length }, (_, index) => view.at(index).kind)).toEqual([
      'gap',
      'line',
      'line',
      'line',
    ]);
  });

  it('leaves a marker that still has lines behind it where it is', () => {
    const buffer = new LineBuffer(5);
    const view = new LineView(buffer);
    feed(buffer, view, [
      (n) => line(n),
      (n) => line(n),
      gapOf(7),
      (n) => line(n),
      (n) => line(n),
      (n) => line(n),
    ]);
    // The first line went; the marker is second, and is no lead: the line before it is held.
    expect(Array.from({ length: view.length }, (_, index) => view.at(index).kind)).toEqual([
      'line',
      'gap',
      'line',
      'line',
      'line',
    ]);
  });

  it('says how many rows left the top of the list, the lead taking the place of the marker that became it', () => {
    const buffer = new LineBuffer(3);
    const view = new LineView(buffer);
    const left: number[] = [];
    for (const make of [
      gapOf(5),
      (n: number) => line(n),
      (n: number) => line(n),
      (n: number) => line(n),
      (n: number) => line(n),
      (n: number) => line(n),
    ]) {
      const evicted = buffer.push(make(buffer.next));
      left.push(view.pushed(buffer.at(buffer.length - 1), evicted));
    }

    // Nothing left until the ring was full; the marker became the lead (no row left: it is where it was); each line after it pushed one line out.
    expect(left).toEqual([0, 0, 0, 0, 1, 1]);
  });

  it('counts the lead in a filtered view and keeps the lines it shows', () => {
    const buffer = new LineBuffer(4);
    const view = new LineView(buffer);
    view.setMinRank(LEVEL_RANK.error);
    const left: number[] = [];
    for (const make of [
      gapOf(8),
      (n: number) => line(n, 'error'),
      (n: number) => line(n, 'info'),
      (n: number) => line(n, 'error'),
      (n: number) => line(n, 'error'),
      (n: number) => line(n, 'info'),
      (n: number) => line(n, 'error'),
    ]) {
      const evicted = buffer.push(make(buffer.next));
      left.push(view.pushed(buffer.at(buffer.length - 1), evicted));
    }

    // The ring holds the entries 4 to 7 (error, error, info, error): the view shows the lead and the three errors.
    expect(view.at(0)).toMatchObject({ kind: 'gap', dropped: 8 });
    const kinds = Array.from({ length: view.length }, (_, index) => view.at(index));
    expect(kinds.slice(1).every((entry) => entry.kind === 'line' && entry.level === 'error')).toBe(
      true,
    );
    expect(view.lineCount).toBe(kinds.length - 1);
    expect(view.ordinalAt(0)).toBe(buffer.first - 1);
    expect(view.lowerBound(buffer.first)).toBe(1);
    expect(left.every((count) => count >= 0)).toBe(true);
    // Back to everything: the lead is the first row of the whole buffer too.
    view.setMinRank(0);
    expect(view.length).toBe(buffer.length + 1);
    expect(view.at(0)).toMatchObject({ kind: 'gap', dropped: 8 });
  });

  it('takes the markers a smaller buffer gives up, as it takes those a full ring overwrites', () => {
    const buffer = new LineBuffer(10);
    const view = new LineView(buffer);
    feed(buffer, view, [
      (n) => line(n),
      gapOf(3),
      (n) => line(n),
      (n) => line(n),
      (n) => line(n),
      (n) => line(n),
    ]);
    // 1 line, a marker, 4 lines; a buffer of 3 gives up the first line, the marker and one line.
    expect(view.shrunk(buffer.resize(3))).toBe(2);
    expect(view.at(0)).toMatchObject({ kind: 'gap', dropped: 3 });
    expect(view.length).toBe(4);
    expect(view.lineCount).toBe(3);
  });
});

describe("reset (the toolbar's Clear)", () => {
  const gapOf =
    (dropped: number) =>
    (n: number): GapEntry => ({ kind: 'gap', n, dropped });

  it('shows nothing and keeps the level the reader chose', () => {
    const buffer = new LineBuffer(10);
    const view = new LineView(buffer);
    feed(buffer, view, [(n) => line(n, 'debug'), (n) => line(n, 'warn'), (n) => line(n, 'error')]);
    view.setMinRank(LEVEL_RANK.warn);
    expect(ordinals(view)).toEqual([2, 3]);
    buffer.clear();
    view.reset();
    expect([view.length, view.lineCount, view.rank, view.indexSize]).toEqual([
      0,
      0,
      LEVEL_RANK.warn,
      0,
    ]);
    // The lines that come now are filtered as before.
    feed(buffer, view, [(n) => line(n, 'info'), (n) => line(n, 'error')]);
    expect(ordinals(view)).toEqual([5]);
    expect(view.lineCount).toBe(1);
  });

  it('forgets the lead: what a marker that reached the head stood for is cleared with the lines, and says nothing after', () => {
    const buffer = new LineBuffer(3);
    const view = new LineView(buffer);
    feed(buffer, view, [gapOf(8), (n) => line(n), (n) => line(n), (n) => line(n)]);
    expect(view.at(0)).toMatchObject({ kind: 'gap', dropped: 8 });
    buffer.clear();
    view.reset();
    expect(view.length).toBe(0);
    feed(buffer, view, [(n) => line(n)]);
    expect(view.length).toBe(1);
    expect(view.at(0).kind).toBe('line');
    expect(view.ordinalAt(0)).toBe(buffer.first);
  });

  it('a view of everything is the buffer again, with no index', () => {
    const buffer = new LineBuffer(5);
    const view = new LineView(buffer);
    feed(buffer, view, [(n) => line(n), (n) => line(n)]);
    buffer.clear();
    view.reset();
    feed(buffer, view, [(n) => line(n)]);
    expect([view.length, view.indexSize, view.ordinalAt(0), view.lowerBound(3)]).toEqual([
      1, 0, 3, 0,
    ]);
  });
});

// A view without some sources (LOGS-MS 4.3): the entries of a source the reader hides are not in the list, the rest are, and the index that says so is built in one pass and kept in step as lines come and the head goes.
describe('a view without some sources', () => {
  const sourced = (n: number, index: number | undefined, level?: LogLevel): LineEntry => ({
    ...line(n, level),
    sourceIndex: index,
  });
  const marker = (n: number, index: number | undefined): MarkerEntry => ({
    kind: 'marker',
    n,
    text: 'joined',
    sourceIndex: index,
  });
  const maskOf = (...hidden: number[]): SourceMask => ({
    count: hidden.length,
    has: (index) => hidden.includes(index),
  });

  /** Sources 0, 1 and 2 write in turn; a line that names none is every fourth. */
  const turns: ReadonlyArray<(n: number) => LineEntry> = Array.from(
    { length: 8 },
    (_, index) => (n: number) => sourced(n, index % 4 === 3 ? undefined : index % 4),
  );

  it('shows the entries of the sources that are not hidden and every line that names none, in one pass over the buffer', () => {
    const buffer = new LineBuffer(20);
    const view = new LineView(buffer);
    feed(buffer, view, turns);
    expect(ordinals(view)).toEqual([1, 2, 3, 4, 5, 6, 7, 8]);
    view.setHidden(maskOf(1));
    // Source 1 wrote 2 and 6; the lines that name none (4 and 8) are nobody's to hide.
    expect(ordinals(view)).toEqual([1, 3, 4, 5, 7, 8]);
    expect(view.length).toBe(6);
    expect(view.lineCount).toBe(6);
    view.setHidden(maskOf(0, 1, 2));
    expect(ordinals(view)).toEqual([4, 8]);
    view.setHidden(undefined);
    expect(ordinals(view)).toEqual([1, 2, 3, 4, 5, 6, 7, 8]);
    expect(view.indexSize).toBe(0);
  });

  it('is the whole buffer again, with no index of its own, when the mask hides nothing', () => {
    const buffer = new LineBuffer(20);
    const view = new LineView(buffer);
    feed(buffer, view, turns);
    view.setHidden(maskOf(0));
    expect(view.indexSize).toBeGreaterThan(0);
    view.setHidden(maskOf());
    expect(view.indexSize).toBe(0);
    expect(view.length).toBe(8);
  });

  it('learns of the lines that come after the mask was set, and hides those of a hidden source', () => {
    const buffer = new LineBuffer(20);
    const view = new LineView(buffer);
    view.setHidden(maskOf(2));
    feed(buffer, view, turns);
    expect(ordinals(view)).toEqual([1, 2, 4, 5, 6, 8]);
  });

  it('drops the ordinals of evicted entries from its head, and counts the lines it shows through the evictions', () => {
    const buffer = new LineBuffer(4);
    const view = new LineView(buffer);
    view.setHidden(maskOf(1));
    feed(buffer, view, turns);
    // The buffer holds 5..8: sources 1, 2, none (7 is source 2, 8 none), and 6 is source 1, hidden.
    expect(ordinals(view)).toEqual([5, 7, 8]);
    expect(view.lineCount).toBe(3);
    expect(view.at(0).n).toBe(5);
  });

  it('shows an entry only when it passes the level and the sources together, and the marker of drops always', () => {
    const buffer = new LineBuffer(20);
    const view = new LineView(buffer);
    feed(buffer, view, [
      (n) => sourced(n, 0, 'error'),
      (n) => sourced(n, 1, 'error'),
      (n) => sourced(n, 0, 'debug'),
      (n) => gap(n),
      (n) => sourced(n, 1, 'debug'),
    ]);
    view.setMinRank(LEVEL_RANK.error);
    view.setHidden(maskOf(1));
    expect(ordinals(view)).toEqual([1, 4]);
    view.setMinRank(0);
    expect(ordinals(view)).toEqual([1, 3, 4]);
    view.setHidden(undefined);
    expect(ordinals(view)).toEqual([1, 2, 3, 4, 5]);
  });

  it('hides the marker of a source with the source, and keeps the others', () => {
    const buffer = new LineBuffer(20);
    const view = new LineView(buffer);
    feed(buffer, view, [
      (n) => sourced(n, 0),
      (n) => marker(n, 1),
      (n) => sourced(n, 1),
      (n) => marker(n, undefined),
    ]);
    view.setHidden(maskOf(1));
    expect(ordinals(view)).toEqual([1, 4]);
  });

  it('says whether it shows an entry, as the index it keeps does', () => {
    const buffer = new LineBuffer(20);
    const view = new LineView(buffer);
    view.setHidden(maskOf(1));
    view.setMinRank(LEVEL_RANK.warn);
    expect(view.shows(sourced(1, 0, 'error'))).toBe(true);
    expect(view.shows(sourced(1, 1, 'error'))).toBe(false);
    expect(view.shows(sourced(1, 0, 'info'))).toBe(false);
    expect(view.shows(gap(1))).toBe(true);
    expect(view.shows(sourced(1, undefined, 'error'))).toBe(true);
  });
});

// A list that wraps builds the rows of its layout in the pass that builds the index of the view (LOGS-MS 4.3: a change of what shows is one pass over the buffer): the view tells a visitor each entry, once, in order, and whether it shows it.
describe('a view that is built again for a visitor', () => {
  const sourced = (n: number, index: number | undefined, level?: LogLevel): LineEntry => ({
    ...line(n, level),
    sourceIndex: index,
  });

  it('tells it every entry of the buffer once, in order, with whether the view shows it, in the pass that builds its index: for a level and for a mask', () => {
    const buffer = new LineBuffer(20);
    const view = new LineView(buffer);
    feed(buffer, view, [
      (n) => sourced(n, 0, 'debug'),
      (n) => sourced(n, 1, 'error'),
      (n) => gap(n),
      (n) => sourced(n, 0, 'warn'),
      (n) => sourced(n, 1, 'info'),
    ]);
    const seen: Array<readonly [number, boolean]> = [];
    const visitor = (entry: LogEntry, shown: boolean) => {
      seen.push([entry.n, shown]);
    };

    view.setMinRank(LEVEL_RANK.warn, visitor);
    expect(seen).toEqual([
      [1, false],
      [2, true],
      [3, true],
      [4, true],
      [5, false],
    ]);
    expect(ordinals(view)).toEqual([2, 3, 4]);
    seen.length = 0;
    view.setHidden({ count: 1, has: (index) => index === 1 }, visitor);
    expect(seen).toEqual([
      [1, false],
      [2, false],
      [3, true],
      [4, true],
      [5, false],
    ]);
    expect(ordinals(view)).toEqual([3, 4]);
    expect(view.lineCount).toBe(1);
  });

  it("tells it every entry when the view shows everything, too: the pass is the visitor's, and the view still holds no index", () => {
    const buffer = new LineBuffer(20);
    const view = new LineView(buffer);
    feed(buffer, view, [(n) => line(n, 'debug'), (n) => line(n, 'error'), (n) => gap(n)]);
    view.setMinRank(LEVEL_RANK.error);
    const seen: Array<readonly [number, boolean]> = [];
    view.setMinRank(0, (entry, shown) => {
      seen.push([entry.n, shown]);
    });
    expect(seen).toEqual([
      [1, true],
      [2, true],
      [3, true],
    ]);
    expect(view.indexSize).toBe(0);
    expect(ordinals(view)).toEqual([1, 2, 3]);
    seen.length = 0;
    view.setHidden(undefined, (entry, shown) => {
      seen.push([entry.n, shown]);
    });
    expect(seen).toEqual([
      [1, true],
      [2, true],
      [3, true],
    ]);
  });

  it('is built as it was without a visitor, and a view that shows everything walks nothing', () => {
    const buffer = new LineBuffer(20);
    const view = new LineView(buffer);
    feed(buffer, view, [(n) => line(n, 'debug'), (n) => line(n, 'error')]);
    view.setMinRank(LEVEL_RANK.error);
    expect(ordinals(view)).toEqual([2]);
    view.setMinRank(0);
    expect(view.indexSize).toBe(0);
    expect(ordinals(view)).toEqual([1, 2]);
  });
});
