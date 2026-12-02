// What a control beside the view reads to write the log to a file (LOGS-MS 4.5, Export): the rows the list draws, fixed at the moment they are asked for and read a slice at a time. They are the rows Copy writes, in the same words: the
// level filter and the sources the reader hides apply, a search does not narrow them, a marker row and the row of dropped lines are rows, and a line the ordering stage still holds goes in first. They stay as they were when asked for
// while the log goes on, is cleared or is filtered, so that a file that is written over many turns of the event loop is one log and not a mixture of several. These tests drive the model with a feed and a clock they own, as
// logViewModel.order.test.ts does.
import { describe, expect, it } from 'vitest';
import { SyntheticFeed } from '../components/LogView/syntheticFeed';
import { LogViewModel, type LogViewRows } from './logViewModel';
import { HOLD_MS } from './orderStage';
import type { LogFeedLine, LogFeedSource } from './types';

const FRAME_MS = 16;
const BASE = Date.UTC(2024, 0, 15, 10, 30, 0);
let serial = 0;

/** A line of `source`, written `ms` after the base instant. */
function line(source: string, ms: number, text: string, extra: Partial<LogFeedLine> = {}): LogFeedLine {
  serial += 1;
  return { seq: serial, source, timestamp: new Date(BASE + ms).toISOString(), text, level: undefined, ...extra };
}

/** The clock of a test: animation frames run when it passes a multiple of 16 ms, timers when it passes their time, and nothing else moves it. */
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

  /** Moves the clock on, a frame at a time: due timers fire, then the frames that were asked for run. */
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

const SOURCES: readonly LogFeedSource[] = [
  { id: 'a', label: 'Orders A', labels: { unit: 'u1', part: 'x' } },
  { id: 'b', label: 'Orders B', labels: { unit: 'u2', part: 'x' } },
];

function setup(sources: readonly LogFeedSource[] = SOURCES, maxLines = 100_000) {
  const clock = new Clock();
  const feed = new SyntheticFeed({ rate: 0, sources });
  const model = new LogViewModel(feed, { maxLines, now: () => clock.now, schedule: clock.schedule, timer: clock.timer });
  model.setRowHeight(24);
  model.setViewport(600);
  model.attach();
  return { clock, feed, model };
}

/** The log of three lines of the two sources, shown: a one (info), b one (warn), a two (error). */
function logged(maxLines = 100_000) {
  const world = setup(SOURCES, maxLines);
  world.feed.push([line('a', 100, 'a one', { level: 'info' }), line('b', 200, 'b one', { level: 'warn' }), line('a', 300, 'a two', { level: 'error' })]);
  world.clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
  return world;
}

function rowsOf(model: LogViewModel): LogViewRows {
  const rows = model.rows();
  if (rows === undefined) {
    throw new Error('the list draws no line');
  }

  return rows;
}

const shown = (model: LogViewModel): string[] => Array.from({ length: model.getSnapshot().count }, (_, index) => {
  const entry = model.entryAt(index);
  return entry.kind === 'line' ? entry.text : entry.kind === 'gap' ? `[gap ${String(entry.dropped)}]` : `[${entry.text}]`;
});

describe('the rows of a log, for a file', () => {
  it('are none while the list draws no line', () => {
    const { model } = setup();
    expect(model.rows()).toBeUndefined();
  });

  it('are a row for each row of the list, and say how many of them are lines', () => {
    const { model } = logged();
    const rows = rowsOf(model);
    expect(rows.length).toBe(3);
    expect(rows.lines).toBe(3);
  });

  it('write the words Copy writes: the clock the caller names, the level, the full name of the source, two spaces, the text', () => {
    const { model } = logged();
    const rows = rowsOf(model);
    expect(rows.text(0, 1, 'utc')).toBe('10:30:00.100Z INFO  Orders A  a one');
    expect(rows.text(0, rows.length, 'utc')).toBe(model.copyLines('utc')?.text);
    expect(rows.text(0, rows.length)).toBe(model.copyLines()?.text);
  });

  it('write a slice of the rows, a row each, joined by line feeds: the last rows are the last lines of Copy', () => {
    const { model } = logged();
    const rows = rowsOf(model);
    const all = (model.copyLines('utc')?.text ?? '').split('\n');
    expect(rows.text(1, 3, 'utc')).toBe(all.slice(1).join('\n'));
    expect(rows.text(2, 99, 'utc')).toBe(all[2]);
    expect(rows.text(3, 3, 'utc')).toBe('');
  });

  it('say what each row is: the time the feed gave the line, its level, its source, the full name and the values the listing gave it, and the text', () => {
    const { model } = logged();
    expect(rowsOf(model).read(0, 3)).toEqual([
      { time: new Date(BASE + 100).toISOString(), level: 'info', source: 'a', label: 'Orders A', labels: { unit: 'u1', part: 'x' }, text: 'a one', system: false },
      { time: new Date(BASE + 200).toISOString(), level: 'warn', source: 'b', label: 'Orders B', labels: { unit: 'u2', part: 'x' }, text: 'b one', system: false },
      { time: new Date(BASE + 300).toISOString(), level: 'error', source: 'a', label: 'Orders A', labels: { unit: 'u1', part: 'x' }, text: 'a two', system: false },
    ]);
  });

  it('read a slice of the rows and no more than there are: a start past the end and an empty slice read nothing', () => {
    const { model } = logged();
    const rows = rowsOf(model);
    expect(rows.read(1, 2).map((row) => row.text)).toEqual(['b one']);
    expect(rows.read(2, 99).map((row) => row.text)).toEqual(['a two']);
    expect(rows.read(3, 5)).toEqual([]);
    expect(rows.read(2, 2)).toEqual([]);
  });

  it('say the text of a line without its escapes, and no level for a line that has none', () => {
    const { clock, feed, model } = setup();
    feed.push([line('a', 100, '\u001b[31mboom\u001b[0m and then quiet')]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    const [row] = rowsOf(model).read(0, 1);
    expect(row?.text).toBe('boom and then quiet');
    const plain = setup();
    plain.feed.push([line('a', 100, 'nothing to say')]);
    plain.clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(rowsOf(plain.model).read(0, 1)[0]?.level).toBeUndefined();
  });

  it('name no source for a line that names none: the id and the full name are empty, and so are the values', () => {
    const { clock, feed, model } = setup([]);
    feed.push([line('', 100, 'no source')]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(rowsOf(model).read(0, 1)[0]).toMatchObject({ source: '', label: '', labels: {}, text: 'no source' });
  });

  it('say a source that the listing does not know by its id, with no values', () => {
    const { clock, feed, model } = setup([]);
    feed.push([line('lone/app', 100, 'hello')]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(rowsOf(model).read(0, 1)[0]).toMatchObject({ source: 'lone/app', label: 'lone/app', labels: {} });
  });
});

describe('the rows that are the list\'s', () => {
  it('are the lines the level filter lets through, as Copy writes them', () => {
    const { clock, model } = logged();
    model.setMinRank(2);
    clock.advance(FRAME_MS);
    const rows = rowsOf(model);
    expect(rows.read(0, rows.length).map((row) => row.text)).toEqual(['b one', 'a two']);
    expect(rows.text(0, rows.length, 'utc')).toBe(model.copyLines('utc')?.text);
  });

  it('are the lines of the sources the reader does not hide', () => {
    const { clock, model } = logged();
    model.setHiddenSources(new Set(['a']));
    clock.advance(FRAME_MS);
    const rows = rowsOf(model);
    expect(rows.read(0, rows.length).map((row) => row.text)).toEqual(['b one']);
    expect(rows.lines).toBe(1);
  });

  it('are not narrowed by a search: the search marks the lines it finds and hides none', () => {
    const { clock, model } = logged();
    model.setSearch({ query: 'a two', regex: false, caseSensitive: false });
    clock.advance(FRAME_MS);
    expect(rowsOf(model).length).toBe(3);
  });

  it('are none when the filters hide every line', () => {
    const { clock, model } = logged();
    model.setHiddenSources(new Set(['a', 'b']));
    clock.advance(FRAME_MS);
    expect(model.rows()).toBeUndefined();
  });
});

describe('the rows once they were asked for', () => {
  it('stay as they were while the log goes on, is cleared and is filtered', () => {
    const { clock, feed, model } = logged();
    const rows = rowsOf(model);
    const before = rows.text(0, rows.length, 'utc');
    const lines = rows.read(0, rows.length);
    feed.push([line('b', 400, 'b two', { level: 'error' })]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    model.setMinRank(3);
    clock.advance(FRAME_MS);
    model.clear();
    expect(rows.length).toBe(3);
    expect(rows.lines).toBe(3);
    expect(rows.text(0, rows.length, 'utc')).toBe(before);
    expect(rows.read(0, rows.length)).toEqual(lines);
  });

  it('stay as they were when the head of the log goes to make room: the lines that were pushed out are still in them', () => {
    const { clock, feed, model } = logged(3);
    const rows = rowsOf(model);
    feed.push([line('a', 400, 'a three'), line('b', 500, 'b three')]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(shown(model).filter((text) => !text.startsWith('['))).toEqual(['a two', 'a three', 'b three']);
    expect(rows.read(0, rows.length).map((row) => row.text)).toEqual(['a one', 'b one', 'a two']);
  });
});

describe('the lines the ordering stage holds', () => {
  it('go in first, in the order of their clocks, and are in the list at once: the file has every line the view has read', () => {
    const { clock, feed, model } = setup();
    feed.push([line('a', 300, 'a late clock'), line('b', 100, 'b early clock')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual([]);
    expect(model.copyLines()).toBeUndefined();
    const rows = rowsOf(model);
    expect(rows.read(0, rows.length).map((row) => row.text)).toEqual(['b early clock', 'a late clock']);
    expect(shown(model)).toEqual(['b early clock', 'a late clock']);
  });

  it('are not held for a log of one source, which holds nothing: the rows are what it shows', () => {
    const { clock, feed, model } = setup([{ id: 'a' }]);
    feed.push([line('a', 200, 'second written first'), line('a', 100, 'first written second')]);
    clock.advance(FRAME_MS);
    expect(rowsOf(model).read(0, 2).map((row) => row.text)).toEqual(['second written first', 'first written second']);
  });
});

describe('what the log engine says', () => {
  /** The log has begun (`a` and `b` have shown a line each) and a third source joins with its replay. */
  function joined() {
    const world = setup([{ id: 'a' }, { id: 'b' }]);
    world.feed.push([line('a', 1000, 'a before'), line('b', 1010, 'b before')]);
    world.clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    const listing = (replay: LogFeedSource['replay']): readonly LogFeedSource[] => [{ id: 'a' }, { id: 'b' }, { id: 'c', state: 'connecting', replay }];
    world.feed.setSources(listing('replaying'));
    world.feed.push([
      line('c', 900, 'c started', { origin: 'system' }),
      line('c', 100, 'c r1', { replay: true }),
      line('c', 200, 'c r2', { replay: true }),
    ]);
    world.clock.advance(FRAME_MS);
    world.feed.setSources(listing('live'));
    world.clock.advance(FRAME_MS);
    return world;
  }

  it('is a line of its own source flagged as the engine\'s: a line the feed gave the origin `system`', () => {
    const { model } = joined();
    const rows = rowsOf(model);
    const all = rows.read(0, rows.length);
    expect(all.map((row) => [row.text, row.system])).toEqual([
      ['a before', false],
      ['b before', false],
      ['c started', true],
      ['c joined: its latest 2 lines follow', true],
      ['c r1', false],
      ['c r2', false],
    ]);
    expect(all[2]).toMatchObject({ source: 'c', label: 'c' });
  });

  it('is a marker row of the view: the source it is about, no time and no level, its sentence as the text, and Copy\'s own dashes around it in the text of the row', () => {
    const { model } = joined();
    const rows = rowsOf(model);
    expect(rows.read(3, 4)[0]).toEqual({ time: '', level: undefined, source: 'c', label: 'c', labels: {}, text: 'c joined: its latest 2 lines follow', system: true });
    expect(rows.text(3, 4, 'utc')).toBe('-- c joined: its latest 2 lines follow --');
    expect(rows.lines).toBe(5);
  });

  it('is the row of the lines the feed dropped: no source, its sentence as the text, and Copy\'s own dashes around it in the text of the row', () => {
    const { clock, feed, model } = logged();
    feed.drop(3);
    feed.push([line('a', 400, 'a after the gap')]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    const rows = rowsOf(model);
    const gap = rows.read(3, 4)[0];
    expect(gap).toEqual({ time: '', level: undefined, source: '', label: '', labels: {}, text: '3 lines dropped', system: true });
    expect(rows.text(3, 4, 'utc')).toBe('-- 3 lines dropped --');
    expect(rows.lines).toBe(4);
  });
});
