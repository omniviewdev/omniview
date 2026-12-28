// The model of a log that follows several sources puts what it reads in the order of the lines' clocks before it shows it (LOGS-MS 4.2, D6 and D6a): a hold of 150 ms, a first screen held until the sources
// have caught up, a replay that joins late shown as one block, and the same lines in the same order whatever the frames do. These tests drive the model with a feed and a clock they own: a frame runs when the
// clock reaches it and a timer fires when the clock reaches it, so every assertion is about which lines are shown when the clock says so, never about time passing.
import { describe, expect, it } from 'vitest';
import { SyntheticFeed } from '../components/LogView/syntheticFeed';
import {
  FEED_BUDGET_MS,
  LogViewModel,
  READ_SLICE_LINES,
  STATS_INTERVAL_MS,
  type ViewModelOptions,
} from './logViewModel';
import { OPENING_MS } from './openingHold';
import { HOLD_MS, REPLAY_BLOCK_MS } from './orderStage';
import type { LogFeedLine, LogFeedSource } from './types';

const FRAME_MS = 16;
const BASE = Date.UTC(2024, 0, 15, 10, 30, 0);
let serial = 0;

/** A line of `source`, written `ms` after the base instant ('' time when `ms` is undefined). */
function line(
  source: string,
  ms: number | undefined,
  text: string,
  extra: Partial<LogFeedLine> = {},
): LogFeedLine {
  serial += 1;
  return {
    seq: serial,
    source,
    timestamp: ms === undefined ? '' : new Date(BASE + ms).toISOString(),
    text,
    level: undefined,
    ...extra,
  };
}

/** The clock of a test: animation frames run when it passes a multiple of 16 ms, timers when it passes their time, and nothing else moves it. */
class Clock {
  now = 0;
  private serial = 0;
  private readonly frames = new Map<number, () => void>();
  private readonly timers = new Map<
    number,
    { readonly at: number; readonly ms: number; readonly run: () => void }
  >();

  readonly schedule = (callback: () => void): (() => void) => {
    const id = (this.serial += 1);
    this.frames.set(id, callback);
    return () => {
      this.frames.delete(id);
    };
  };

  readonly timer = (callback: () => void, ms: number): (() => void) => {
    const id = (this.serial += 1);
    this.timers.set(id, { at: this.now + ms, ms, run: callback });
    return () => {
      this.timers.delete(id);
    };
  };

  /** Frames that were asked for and have not run. */
  get framesAsked(): number {
    return this.frames.size;
  }

  /** The delays of the timers that are armed, less the strip's own: the timers that hold lines. */
  get holdTimers(): number[] {
    return [...this.timers.values()]
      .map((timer) => timer.ms)
      .filter((ms) => ms !== STATS_INTERVAL_MS);
  }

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

/**
 * A model on a clock of its own. With a `cost`, every reading of the clock by the model also costs that many ms inside the frame it is read in (the clock is back at the frame's time in the next), which is how a
 * test makes work expensive without a real clock.
 */
function setup(over: Partial<ViewModelOptions> = {}, sources?: readonly LogFeedSource[], cost = 0) {
  const clock = new Clock();
  const feed = new SyntheticFeed({ rate: 0, ...(sources === undefined ? {} : { sources }) });
  let frameOf = Number.NaN;
  let spent = 0;
  const now = () => {
    if (clock.now !== frameOf) {
      frameOf = clock.now;
      spent = 0;
    }

    spent += cost;
    return clock.now + spent;
  };

  const model = new LogViewModel(feed, {
    maxLines: 100_000,
    now,
    schedule: clock.schedule,
    timer: clock.timer,
    ...over,
  });
  model.setRowHeight(24);
  model.setViewport(600);
  const published: unknown[] = [];
  model.subscribe(() => {
    published.push(model.getSnapshot());
  });
  model.attach();
  return { clock, feed, model, published };
}

/** What the list draws, a row each: a line's text, a marker's sentence in brackets, a gap as its count. */
function shown(model: LogViewModel): string[] {
  return model
    .getSnapshot()
    .rows.map(({ entry }) =>
      entry.kind === 'line'
        ? entry.text
        : entry.kind === 'gap'
          ? `[gap ${String(entry.dropped)}]`
          : `[${entry.text}]`,
    );
}

/** Every row of the list, not the window the snapshot carries: the same words as `shown`. */
function everyRow(model: LogViewModel): string[] {
  return Array.from({ length: model.getSnapshot().count }, (_, index) => {
    const entry = model.entryAt(index);
    return entry.kind === 'line'
      ? entry.text
      : entry.kind === 'gap'
        ? `[gap ${String(entry.dropped)}]`
        : `[${entry.text}]`;
  });
}

const two: readonly LogFeedSource[] = [{ id: 'a' }, { id: 'b' }];

describe('a log of one source', () => {
  it('shows what it reads in the frame that reads it, in the order it came, and holds nothing', () => {
    const { clock, feed, model } = setup();
    feed.push([
      line('a', 300, 'third by the clock'),
      line('a', 100, 'first by the clock, written second'),
      line('a', 200, 'second'),
    ]);
    clock.advance(FRAME_MS);
    // A source's own lines are never reordered, and a single source has no delay at all.
    expect(shown(model)).toEqual([
      'third by the clock',
      'first by the clock, written second',
      'second',
    ]);
    expect(clock.holdTimers).toEqual([]);
  });
});

describe('a listing whose labels are not a record (LOGS-MS review notes)', () => {
  it('is read as a listing of sources with no values: the view does not throw, and draws the lines of the sources by their names', () => {
    const sources = [
      { id: 'a', labels: null },
      { id: 'b', labels: null },
    ] as unknown as LogFeedSource[];
    const { clock, feed, model } = setup({}, sources);
    feed.push([line('a', 100, 'a1'), line('b', 200, 'b1')]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(shown(model)).toEqual(['a1', 'b1']);
    expect(model.getSnapshot().rows.map((row) => row.source?.text)).toEqual(['a', 'b']);
  });
});

describe('a catalog that lists sources nobody selected (LOGS-MS review finding 1)', () => {
  const available = (id: string): LogFeedSource => ({ id, state: 'available' });
  const catalog = (): LogFeedSource[] => [
    { id: 'a', state: 'streaming' },
    ...Array.from({ length: 9 }, (_, index) => available(`x${String(index)}`)),
  ];

  it('shows the lines of the one source that streams at once, with no Source column and no hold, whatever else the catalog lists', () => {
    const { clock, feed, model } = setup({}, catalog());
    feed.push([line('a', 100, 'the only stream')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['the only stream']);
    expect(model.getSnapshot().sourceColumn).toBe(false);
    expect(clock.holdTimers).toEqual([]);
  });

  it('holds and draws the column from the moment a second source is selected: its state moves on from available', () => {
    const { clock, feed, model } = setup({}, catalog());
    feed.push([line('a', 100, 'before')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['before']);
    feed.setSources([
      { id: 'a', state: 'streaming' },
      { id: 'x0', state: 'connecting' },
      ...Array.from({ length: 8 }, (_, index) => available(`x${String(index + 1)}`)),
    ]);
    feed.push([line('a', 200, 'after')]);
    clock.advance(FRAME_MS);
    expect(model.getSnapshot().sourceColumn).toBe(true);
    expect(shown(model)).toEqual(['before']);
    clock.advance(HOLD_MS + FRAME_MS);
    expect(shown(model)).toEqual(['before', 'after']);
  });

  it('hears of a listed source when its line comes, though the listing says it is available', () => {
    const { clock, feed, model } = setup({}, catalog());
    feed.push([line('x3', 100, 'it spoke')]);
    clock.advance(FRAME_MS);
    expect(model.getSnapshot().sourceColumn).toBe(true);
    clock.advance(HOLD_MS + FRAME_MS);
    expect(shown(model)).toEqual(['it spoke']);
  });
});

describe('a log of several sources', () => {
  it('holds a line for 150 ms after the frame that read it, then shows the lines in the order of their clocks, numbered in that order', () => {
    const { clock, feed, model, published } = setup({}, two);
    feed.push([line('a', 200, 'a, later clock'), line('b', 100, 'b, earlier clock')]);
    clock.advance(FRAME_MS);
    // The frame that read them is at 16 ms: they are due at 166 ms.
    expect(shown(model)).toEqual([]);
    expect(model.getSnapshot().sourceColumn).toBe(true);
    clock.advance(HOLD_MS - FRAME_MS);
    expect(shown(model)).toEqual([]);
    const before = published.length;
    clock.advance(2 * FRAME_MS);
    expect(shown(model)).toEqual(['b, earlier clock', 'a, later clock']);
    expect(model.getSnapshot().rows.map((row) => row.entry.n)).toEqual([1, 2]);
    expect(published.length).toBe(before + 1);
  });

  it('releases a quiet feed within 150 ms and one frame of the frame that read it, with nothing else to wake the view', () => {
    const { clock, feed, model } = setup({}, two);
    clock.advance(1000);
    feed.push([line('b', 5000, 'the only line')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual([]);
    clock.advance(HOLD_MS);
    expect(shown(model)).toEqual(['the only line']);
    expect(clock.holdTimers).toEqual([]);
  });

  it('puts a pair that arrives inside the hold in the order of the clocks, the one read second first when its clock is earlier', () => {
    const { clock, feed, model } = setup({}, two);
    feed.push([line('a', 200, 'a')]);
    clock.advance(FRAME_MS);
    feed.push([line('b', 100, 'b')]);
    clock.advance(HOLD_MS);
    expect(shown(model)).toEqual(['b', 'a']);
  });

  it('appends a line that comes too late for its place, in its own time, and moves nothing that was shown', () => {
    const { clock, feed, model } = setup({}, two);
    feed.push([line('a', 1000, 'on time')]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(shown(model)).toEqual(['on time']);
    feed.push([line('b', 500, 'late')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['on time']);
    clock.advance(HOLD_MS + FRAME_MS);
    expect(shown(model)).toEqual(['on time', 'late']);
  });

  it('never reorders the lines of a source, and keeps a line that has no time next to the line before it', () => {
    const { clock, feed, model } = setup({}, two);
    feed.push([
      line('a', 100, 'a1'),
      line('a', 50, 'a2, older than a1'),
      line('b', 75, 'b1'),
      line('a', undefined, 'a3, no time'),
      line('a', 200, 'a4'),
    ]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(shown(model)).toEqual(['b1', 'a1', 'a2, older than a1', 'a3, no time', 'a4']);
  });

  it('keeps the lines of the sources that are not skewed in order when a source runs five seconds ahead and another lags', () => {
    const { clock, feed, model } = setup({}, [
      { id: 'x' },
      { id: 'y' },
      { id: 'ahead' },
      { id: 'lag' },
    ]);
    const written: string[] = [];
    for (let step = 0; step < 8; step += 1) {
      const t = 10_000 + step * 40;
      feed.push([
        line('x', t, `x${String(step)}`),
        line('y', t + 10, `y${String(step)}`),
        line('ahead', t + 5000, `ahead${String(step)}`),
        line('lag', t - 2000, `lag${String(step)}`),
      ]);
      written.push(`x${String(step)}`, `y${String(step)}`);
      clock.advance(40);
    }

    clock.advance(10 * HOLD_MS);
    const rows = shown(model);
    // Every line is shown, and the sources that keep time are in the order of their clocks.
    expect(rows).toHaveLength(32);
    expect(rows.filter((text) => text.startsWith('x') || text.startsWith('y'))).toEqual(written);
    // The source that runs ahead does not wait for the others: its first line is shown when it is due, long before the last lines of the others are.
    expect(rows.indexOf('ahead0')).toBeLessThan(rows.indexOf('y7'));
  });

  it('shows a line of a source whose clock is ten minutes ahead when it is due, though the others go on writing: it waits the hold and a frame, and the others are not held up by it', () => {
    const { clock, feed, model } = setup({}, [{ id: 'x' }, { id: 'y' }, { id: 'ahead' }]);
    for (let step = 0; step < 16; step += 1) {
      const t = 10_000 + step * FRAME_MS;
      feed.push([
        line('x', t, `x${String(step)}`),
        line('y', t + 4, `y${String(step)}`),
        ...(step === 0 ? [line('ahead', t + 600_000, 'ahead0')] : []),
      ]);
      clock.advance(FRAME_MS);
    }

    // The frame that read it was at 16 ms: it is due at 166 ms, and the clock is at 256.
    expect(shown(model)).toContain('ahead0');
    expect(
      shown(model)
        .filter((text) => text !== 'ahead0')
        .slice(0, 4),
    ).toEqual(['x0', 'y0', 'x1', 'y1']);
  });

  it('wakes with one timer when lines are held and no frame is coming, and with none when nothing is held', () => {
    const { clock, feed, model } = setup({}, two);
    expect(clock.holdTimers).toEqual([]);
    feed.push([line('a', 100, 'one')]);
    clock.advance(FRAME_MS);
    expect(clock.holdTimers).toEqual([HOLD_MS]);
    feed.push([line('b', 120, 'two')]);
    clock.advance(FRAME_MS);
    expect(clock.holdTimers.length).toBe(1);
    // The first line is due at 166 ms and the second, read a frame later, at 182: the timer that is armed goes on to the second when the first has gone.
    clock.advance(HOLD_MS - FRAME_MS);
    expect(shown(model)).toEqual(['one']);
    expect(clock.holdTimers.length).toBe(1);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['one', 'two']);
    expect(clock.holdTimers).toEqual([]);
  });

  it('holds from the moment the feed lists a second source, though only one of them speaks', () => {
    const { clock, feed, model } = setup({}, [{ id: 'a' }]);
    feed.push([line('a', 100, 'before')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['before']);
    feed.setSources([{ id: 'a' }, { id: 'b' }]);
    feed.push([line('a', 200, 'after')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['before']);
    clock.advance(HOLD_MS + FRAME_MS);
    expect(shown(model)).toEqual(['before', 'after']);
  });
});

describe('catching up', () => {
  it('skips the hold while the feed holds more: a backlog is shown at once, in the order of the clocks, and the lines of the last slice wait', () => {
    const { clock, feed, model } = setup({}, two);
    const total = READ_SLICE_LINES + 500;
    const lines: LogFeedLine[] = [];
    for (let index = 0; index < total; index += 1) {
      // The sources alternate, and the lines of `b` are written a little before the lines of `a` that arrived with them.
      lines.push(
        index % 2 === 0
          ? line('a', index * 10 + 5, `line ${String(index)}`)
          : line('b', index * 10 - 15, `line ${String(index)}`),
      );
    }

    feed.push(lines);
    clock.advance(FRAME_MS);
    expect(model.getSnapshot().count).toBe(READ_SLICE_LINES);
    const entries = Array.from({ length: READ_SLICE_LINES }, (_, index) => model.entryAt(index));
    const clocks = entries.map((entry) =>
      entry.kind === 'line' ? Date.parse(entry.timestamp) : 0,
    );
    expect(clocks).toEqual([...clocks].sort((left, right) => left - right));
    clock.advance(HOLD_MS + FRAME_MS);
    expect(model.getSnapshot().count).toBe(total);
  });

  it('counts the work of the merge against the budget of a frame: a frame that has spent it leaves the rest of what goes to the next', () => {
    // Every reading of the clock costs 2 ms inside a frame, so a frame that reads it three times has spent the 4 ms.
    const { clock, feed, model } = setup({}, two, 2);
    expect(FEED_BUDGET_MS).toBeLessThan(2 * 3);
    const lines: LogFeedLine[] = [];
    for (let index = 0; index < READ_SLICE_LINES; index += 1) {
      lines.push(line(index % 2 === 0 ? 'a' : 'b', index * 10, `line ${String(index)}`));
    }

    // The feed holds more than a slice, so the lines are due at once; with the budget spent after a chunk of them, the first frame does not show all.
    feed.push([...lines, line('a', 1_000_000, 'one more')]);
    clock.advance(FRAME_MS);
    const first = model.getSnapshot().count;
    expect(first).toBeGreaterThan(0);
    expect(first).toBeLessThan(READ_SLICE_LINES);
    expect(clock.framesAsked).toBe(1);
    for (let frames = 0; frames < 40 && clock.framesAsked > 0; frames += 1) {
      clock.advance(FRAME_MS);
    }

    clock.advance(HOLD_MS * 4);
    expect(model.getSnapshot().count).toBe(READ_SLICE_LINES + 1);
    // The lines that were due at once are in the order of their clocks, whichever frame showed them.
    const first2000 = Array.from({ length: READ_SLICE_LINES }, (_, index) =>
      model.entryAt(index),
    ).map((entry) => (entry.kind === 'line' ? entry.text : ''));
    expect(first2000).toEqual(lines.map((entry) => entry.text));
  });
});

describe('what the stage does when something else happens', () => {
  it('releases everything it holds when the feed is paused, in the order of the clocks, and nothing after it: what comes while it is paused waits in the feed', () => {
    const { clock, feed, model } = setup({}, two);
    feed.push([line('a', 200, 'a'), line('b', 100, 'b')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual([]);
    model.setPaused(true);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['b', 'a']);
    feed.push([line('b', 300, 'while paused')]);
    clock.advance(10 * HOLD_MS);
    expect(shown(model)).toEqual(['b', 'a']);
    expect(feed.stats().held).toBe(1);
    expect(clock.holdTimers).toEqual([]);
    model.setPaused(false);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['b', 'a']);
    clock.advance(HOLD_MS + FRAME_MS);
    expect(shown(model)).toEqual(['b', 'a', 'while paused']);
  });

  it('forgets what it holds when the view is cleared: the lines held were made before it', () => {
    const { clock, feed, model } = setup({}, two);
    feed.push([line('a', 100, 'before the clear')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual([]);
    model.clear();
    expect(clock.holdTimers).toEqual([]);
    feed.push([line('b', 200, 'after the clear')]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(shown(model)).toEqual(['after the clear']);
  });

  it('shows what it holds, then the marker, then the lines of a batch that tells of dropped lines: the gap is where they were', () => {
    const { clock, feed, model } = setup({}, two);
    feed.push([line('a', 100, 'held before the gap')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual([]);
    feed.drop(7);
    feed.push([line('b', 200, 'after the gap')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['held before the gap', '[gap 7]']);
    clock.advance(HOLD_MS + FRAME_MS);
    expect(shown(model)).toEqual(['held before the gap', '[gap 7]', 'after the gap']);
  });

  describe('when the lines it holds before a gap are more than a frame can give up', () => {
    // Every reading of the clock costs 2 ms inside a frame, so a frame that gives up two chunks of what it holds has spent the 4 ms: the rest goes in the frames after it, and the gap and the lines after it wait for it.
    const total = 1800;
    const before = Array.from({ length: total }, (_, index) =>
      line(index % 2 === 0 ? 'a' : 'b', index * 10, `before ${String(index)}`),
    );

    function gapped() {
      const world = setup({}, two, 2);
      world.feed.push(before);
      world.clock.advance(FRAME_MS);
      expect(world.model.getSnapshot().count).toBe(0);
      world.feed.drop(7);
      world.feed.push([line('a', 100_000, 'after the gap')]);
      world.clock.advance(FRAME_MS);
      return world;
    }

    it('gives them up within the budget of a frame, and shows the gap and the lines after it when it has: the order holds across the frames it takes', () => {
      const { clock, model } = gapped();
      // The frame that read the gap gave up part of what it held, and not all of it: the gap is not drawn yet.
      const first = model.getSnapshot().count;
      expect(first).toBeGreaterThan(0);
      expect(first).toBeLessThan(total);
      expect(everyRow(model)).not.toContain('[gap 7]');
      clock.advance(10 * HOLD_MS);
      expect(everyRow(model)).toEqual([
        ...before.map((entry) => entry.text),
        '[gap 7]',
        'after the gap',
      ]);
      expect(model.getStats().unread).toBe(7);
    });

    it('forgets the gap and what waited for it when the view is cleared in between: they were made before the clear', () => {
      const { clock, feed, model } = gapped();
      model.clear();
      clock.advance(10 * HOLD_MS);
      expect(everyRow(model)).toEqual([]);
      expect(model.getStats().unread).toBe(0);
      feed.push([line('b', 200_000, 'after the clear')]);
      clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
      expect(everyRow(model)).toEqual(['after the clear']);
    });
  });

  it('shows everything at once when the feed ends or fails: nothing more can come to be waited for', () => {
    const ended = setup({}, two);
    ended.feed.push([line('a', 200, 'a'), line('b', 100, 'b')]);
    ended.clock.advance(FRAME_MS);
    ended.feed.setState('ended');
    ended.clock.advance(FRAME_MS);
    expect(shown(ended.model)).toEqual(['b', 'a']);

    const failed = setup({}, two);
    failed.feed.push([line('a', 200, 'a'), line('b', 100, 'b')]);
    failed.clock.advance(FRAME_MS);
    failed.feed.setState('failed', { stage: 'session', message: 'it went away' });
    failed.clock.advance(FRAME_MS);
    expect(shown(failed.model)).toEqual(['b', 'a']);
  });

  it('cancels its timer when the view detaches, loses no line, and shows what was held when the view attaches again', () => {
    const { clock, feed, model } = setup({}, two);
    feed.push([line('a', 200, 'a'), line('b', 100, 'b')]);
    clock.advance(FRAME_MS);
    expect(clock.holdTimers).toEqual([HOLD_MS]);
    model.detach();
    expect(clock.holdTimers).toEqual([]);
    expect(clock.framesAsked).toBe(0);
    clock.advance(5000);
    expect(shown(model)).toEqual([]);
    model.attach();
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['b', 'a']);
  });
});

describe('the first screen', () => {
  const connecting = (id: string, over: Partial<LogFeedSource> = {}): LogFeedSource => ({
    id,
    state: 'connecting',
    replay: 'replaying',
    ...over,
  });
  const caughtUp = (id: string): LogFeedSource => ({ id, state: 'streaming', replay: 'live' });

  it('holds every line until each source that was started has caught up, says how far it is, and then shows the lines in the order of their clocks in one snapshot', () => {
    const { clock, feed, model, published } = setup({}, [
      connecting('a'),
      connecting('b'),
      connecting('c'),
    ]);
    expect(model.getSnapshot().opening).toEqual({ ready: 0, of: 3 });
    feed.push([line('a', 300, 'a1'), line('b', 100, 'b1')]);
    clock.advance(1000);
    expect(shown(model)).toEqual([]);
    feed.push([line('c', 200, 'c1')]);
    feed.setSources([caughtUp('a'), connecting('b'), connecting('c')]);
    clock.advance(FRAME_MS);
    expect(model.getSnapshot().opening).toEqual({ ready: 1, of: 3 });
    expect(shown(model)).toEqual([]);
    feed.setSources([caughtUp('a'), caughtUp('b'), connecting('c')]);
    clock.advance(FRAME_MS);
    expect(model.getSnapshot().opening).toEqual({ ready: 2, of: 3 });
    const before = published.length;
    feed.setSources([caughtUp('a'), caughtUp('b'), caughtUp('c')]);
    clock.advance(FRAME_MS);
    expect(model.getSnapshot().opening).toBeUndefined();
    expect(shown(model)).toEqual(['b1', 'c1', 'a1']);
    expect(published.length).toBe(before + 1);
  });

  it('shows what it holds at 3 s though a source never caught up, with nothing else to wake the view', () => {
    const { clock, feed, model } = setup({}, [connecting('a'), connecting('b')]);
    feed.push([line('a', 200, 'a1'), line('b', 100, 'b1')]);
    clock.advance(FRAME_MS);
    expect(clock.holdTimers).toEqual([OPENING_MS - FRAME_MS]);
    clock.advance(OPENING_MS - 2 * FRAME_MS);
    expect(shown(model)).toEqual([]);
    clock.advance(2 * FRAME_MS);
    expect(shown(model)).toEqual(['b1', 'a1']);
    expect(model.getSnapshot().opening).toBeUndefined();
    expect(clock.holdTimers).toEqual([]);
  });

  it('stops waiting for a source that ended or failed, and for one that says nothing of its replay', () => {
    const { clock, feed, model } = setup({}, [connecting('a'), connecting('b'), connecting('c')]);
    feed.push([line('a', 200, 'a1'), line('b', 100, 'b1')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual([]);
    feed.setSources([
      caughtUp('a'),
      { id: 'b', state: 'failed', message: 'denied' },
      { id: 'c', state: 'streaming', replay: 'unknown' },
    ]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['b1', 'a1']);
  });

  it('is not held for a feed that does not say which sources are replaying: its lines wait the 150 ms of any several sources, and the snapshot says nothing of a first screen', () => {
    const { clock, feed, model } = setup({}, two);
    expect(model.getSnapshot().opening).toBeUndefined();
    feed.push([line('a', 200, 'a1'), line('b', 100, 'b1')]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(shown(model)).toEqual(['b1', 'a1']);
  });

  it('is not held for a single source, though it is replaying', () => {
    const { clock, feed, model } = setup({}, [connecting('a')]);
    expect(model.getSnapshot().opening).toBeUndefined();
    feed.push([line('a', 100, 'a1')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['a1']);
  });

  it('is decided by the lines and not before: sources that were listed with no word of their replay are waited for when the listing says it before their first line comes', () => {
    const started = (id: string): LogFeedSource => ({ id, state: 'connecting' });
    const { clock, feed, model } = setup({}, [started('a'), started('b')]);
    expect(model.getSnapshot().opening).toBeUndefined();
    feed.setSources([connecting('a'), connecting('b')]);
    feed.push([line('a', 200, 'a1'), line('b', 100, 'b1')]);
    clock.advance(FRAME_MS + HOLD_MS + 2 * FRAME_MS);
    // Both are replaying: after the 150 ms of the hold nothing is drawn, and the list says how far the first screen is.
    expect(shown(model)).toEqual([]);
    expect(model.getSnapshot().opening).toEqual({ ready: 0, of: 2 });
    feed.setSources([caughtUp('a'), caughtUp('b')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['b1', 'a1']);
  });

  it('is decided once the first lines are taken in: a source that says it replays after them is not waited for', () => {
    const started = (id: string): LogFeedSource => ({ id, state: 'connecting' });
    const { clock, feed, model } = setup({}, [started('a'), started('b')]);
    feed.push([line('a', 200, 'a1'), line('b', 100, 'b1')]);
    clock.advance(FRAME_MS);
    feed.setSources([connecting('a'), connecting('b')]);
    clock.advance(HOLD_MS + FRAME_MS);
    expect(model.getSnapshot().opening).toBeUndefined();
    expect(shown(model)).toEqual(['b1', 'a1']);
  });

  it('ends when the feed is paused, and what it held is shown', () => {
    const { clock, feed, model } = setup({}, [connecting('a'), connecting('b')]);
    feed.push([line('a', 200, 'a1'), line('b', 100, 'b1')]);
    clock.advance(FRAME_MS);
    model.setPaused(true);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['b1', 'a1']);
    expect(model.getSnapshot().opening).toBeUndefined();
  });

  it('ends when the view is cleared, and what it held is forgotten', () => {
    const { clock, feed, model } = setup({}, [connecting('a'), connecting('b')]);
    feed.push([line('a', 200, 'a1')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual([]);
    expect(model.getSnapshot().opening).toEqual({ ready: 0, of: 2 });
    model.clear();
    expect(model.getSnapshot().opening).toBeUndefined();
    feed.push([line('b', 300, 'b1')]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(shown(model)).toEqual(['b1']);
  });
});

describe('a source that joins after the log began', () => {
  /** The log has begun: `a` and `b` have shown a line each. */
  function begun() {
    const world = setup({}, [{ id: 'a' }, { id: 'b' }]);
    world.feed.push([line('a', 1000, 'a before'), line('b', 1010, 'b before')]);
    world.clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(shown(world.model)).toEqual(['a before', 'b before']);
    return world;
  }

  const joining = (replay: LogFeedSource['replay']): readonly LogFeedSource[] => [
    { id: 'a' },
    { id: 'b' },
    { id: 'c', state: 'connecting', replay },
  ];
  const replay = (ms: number, text: string) => line('c', ms, text, { replay: true });

  it('shows its replay as one block after a marker row, and what it writes live merges with the others', () => {
    const { clock, feed, model } = begun();
    feed.setSources(joining('replaying'));
    feed.push([replay(100, 'c replay 1'), replay(200, 'c replay 2'), line('a', 5000, 'a live')]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    // The replay is held while it comes: the lines of the others go on.
    expect(shown(model)).toEqual(['a before', 'b before', 'a live']);
    feed.setSources(joining('live'));
    clock.advance(FRAME_MS);
    const rows = shown(model);
    expect(rows.slice(0, 3)).toEqual(['a before', 'b before', 'a live']);
    expect(rows[3]).toMatch(/^\[c joined.*2 lines/);
    expect(rows.slice(4)).toEqual(['c replay 1', 'c replay 2']);
    const marker = model.getSnapshot().rows[3]?.entry;
    expect(marker?.kind).toBe('marker');
    feed.push([line('c', 5100, 'c live')]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(shown(model).slice(4)).toEqual(['c replay 1', 'c replay 2', 'c live']);
  });

  it('shows it when the first line that is live comes, with no word from the listing', () => {
    const { clock, feed, model } = begun();
    feed.push([replay(100, 'c replay 1'), line('c', 4000, 'c live')]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    const rows = shown(model);
    expect(rows[2]).toMatch(/^\[c joined.*1 line/);
    expect(rows.slice(3)).toEqual(['c replay 1', 'c live']);
  });

  it('shows it after 3 s when the source never says its replay is over', () => {
    const { clock, feed, model } = begun();
    feed.push([replay(100, 'c replay 1')]);
    clock.advance(FRAME_MS);
    expect(clock.holdTimers).toEqual([REPLAY_BLOCK_MS]);
    clock.advance(REPLAY_BLOCK_MS - 2 * FRAME_MS);
    expect(shown(model)).toEqual(['a before', 'b before']);
    clock.advance(2 * FRAME_MS);
    expect(shown(model).slice(2)[1]).toBe('c replay 1');
  });

  it('shows it when the source ends', () => {
    const { clock, feed, model } = begun();
    feed.setSources(joining('replaying'));
    feed.push([replay(100, 'c replay 1')]);
    clock.advance(FRAME_MS);
    feed.setSources([{ id: 'a' }, { id: 'b' }, { id: 'c', state: 'ended', replay: 'replaying' }]);
    clock.advance(FRAME_MS);
    expect(shown(model).slice(3)).toEqual(['c replay 1']);
  });

  it('counts its block from its first flagged line: what the source says of itself before its replay, and that is not flagged, is an ordinary row ahead of the marker', () => {
    const { clock, feed, model } = begun();
    feed.setSources(joining('replaying'));
    feed.push([
      line('c', 900, 'c started', { origin: 'system' }),
      replay(100, 'c r1'),
      replay(200, 'c r2'),
      replay(300, 'c r3'),
    ]);
    clock.advance(FRAME_MS);
    feed.setSources(joining('live'));
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual([
      'a before',
      'b before',
      'c started',
      '[c joined: its latest 3 lines follow]',
      'c r1',
      'c r2',
      'c r3',
    ]);
  });

  describe('that is on the screen already', () => {
    // The source that streams with the log is not one that joined: another source being listed after its first lines are shown does not make its replay a block, and each source that is new has its block and its marker.
    const replaying = (id: string): LogFeedSource => ({
      id,
      state: 'streaming',
      replay: 'replaying',
    });
    const live = (id: string): LogFeedSource => ({ id, state: 'streaming', replay: 'live' });
    const flagged = (source: string, ms: number, text: string) =>
      line(source, ms, text, { replay: true });

    it('is no joined source: its replay goes on as lines, and the sources the listing adds one frame after its first line have each a marker and a block', () => {
      const { clock, feed, model } = setup({}, [replaying('a')]);
      feed.push([flagged('a', 100, 'a1')]);
      clock.advance(FRAME_MS);
      expect(shown(model)).toEqual(['a1']);
      feed.setSources([replaying('a'), replaying('b'), replaying('c')]);
      feed.push([flagged('a', 150, 'a2')]);
      clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
      expect(shown(model)).toEqual(['a1', 'a2']);
      feed.push([flagged('b', 60, 'b1'), flagged('c', 70, 'c1')]);
      clock.advance(FRAME_MS);
      expect(shown(model)).toEqual(['a1', 'a2']);
      feed.setSources([live('a'), live('b'), live('c')]);
      clock.advance(FRAME_MS);
      expect(shown(model)).toEqual([
        'a1',
        'a2',
        '[b joined: its latest 1 line follows]',
        'b1',
        '[c joined: its latest 1 line follows]',
        'c1',
      ]);
    });

    it('is no joined source when the other sources lines have pushed all of its own out of the buffer: it has had lines in the log', () => {
      const { clock, feed, model } = setup({ maxLines: 2 }, [replaying('a')]);
      feed.push([flagged('a', 100, 'a1'), flagged('a', 110, 'a2')]);
      clock.advance(FRAME_MS);
      feed.setSources([replaying('a'), live('b')]);
      feed.push([line('b', 200, 'b1'), line('b', 210, 'b2')]);
      clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
      expect(shown(model)).toEqual(['b1', 'b2']);
      feed.push([flagged('a', 120, 'a3')]);
      clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
      expect(shown(model)).toEqual(['b2', 'a3']);
    });
  });
});

describe('the words the log engine says of a source (origin system)', () => {
  // The view writes the marker of a source that joined late itself, and a feed sends no line for it. What the engine says of a source otherwise (it restarted, it failed) is a line of that source, as any other.
  const system = (source: string, ms: number | undefined, text: string) =>
    line(source, ms, text, { origin: 'system' });

  it('is an ordinary row: placed by its time among the lines of the other sources, and by the previous time of its source when it has none', () => {
    const { clock, feed, model } = setup({}, two);
    feed.push([
      line('a', 100, 'a1'),
      system('b', 250, 'b restarted'),
      line('b', 300, 'b1'),
      system('b', undefined, 'b note, no time'),
      line('a', 400, 'a2'),
    ]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(shown(model)).toEqual(['a1', 'b restarted', 'b1', 'b note, no time', 'a2']);
  });

  it('is hidden with its source and shown with it', () => {
    const { clock, feed, model } = setup({}, two);
    feed.push([
      line('a', 100, 'a1'),
      system('b', 250, 'b restarted'),
      line('b', 300, 'b1'),
      line('a', 400, 'a2'),
    ]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['a1', 'a2']);
    model.setHiddenSources(new Set());
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['a1', 'b restarted', 'b1', 'a2']);
  });
});

describe('what the model keeps to its own rules (LOGS-MS review finding 7)', () => {
  const connecting = (id: string): LogFeedSource => ({
    id,
    state: 'connecting',
    replay: 'replaying',
  });
  const caughtUp = (id: string): LogFeedSource => ({ id, state: 'streaming', replay: 'live' });
  const joining = (replay: LogFeedSource['replay']): readonly LogFeedSource[] => [
    { id: 'a' },
    { id: 'b' },
    { id: 'c', state: 'connecting', replay },
  ];
  const flagged = (source: string, ms: number, text: string) =>
    line(source, ms, text, { replay: true });

  /** The log has begun: `a` and `b` have shown a line each. */
  function begun() {
    const world = setup({}, [{ id: 'a' }, { id: 'b' }]);
    world.feed.push([line('a', 1000, 'a before'), line('b', 1010, 'b before')]);
    world.clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(shown(world.model)).toEqual(['a before', 'b before']);
    return world;
  }

  it('shows the lines the sources that were there at the start flag as their replay as lines, in the order of their clocks and with no marker: they are not sources that joined', () => {
    const { clock, feed, model } = setup({}, [connecting('a'), connecting('b')]);
    feed.push([
      flagged('a', 300, 'a1'),
      flagged('b', 100, 'b1'),
      flagged('a', 400, 'a2'),
      flagged('b', 200, 'b2'),
    ]);
    clock.advance(FRAME_MS);
    feed.setSources([caughtUp('a'), caughtUp('b')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['b1', 'b2', 'a1', 'a2']);
  });

  it("does not start a first screen for a source that is listed as replaying after lines were shown: its lines go with the others'", () => {
    const { clock, feed, model } = setup({}, [{ id: 'a', state: 'streaming', replay: 'live' }]);
    feed.push([line('a', 100, 'a1')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['a1']);
    feed.setSources([{ id: 'a', state: 'streaming', replay: 'live' }, connecting('b')]);
    feed.push([line('a', 200, 'a2')]);
    clock.advance(FRAME_MS + HOLD_MS + FRAME_MS);
    expect(model.getSnapshot().opening).toBeUndefined();
    expect(shown(model)).toEqual(['a1', 'a2']);
  });

  it('hides the marker of a source that joined with the source, and shows it with it', () => {
    const { clock, feed, model } = begun();
    feed.setSources(joining('replaying'));
    feed.push([flagged('c', 100, 'c replay 1'), flagged('c', 200, 'c replay 2')]);
    clock.advance(FRAME_MS);
    feed.setSources(joining('live'));
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual([
      'a before',
      'b before',
      '[c joined: its latest 2 lines follow]',
      'c replay 1',
      'c replay 2',
    ]);
    model.setHiddenSources(new Set(['c']));
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['a before', 'b before']);
    model.setHiddenSources(new Set());
    clock.advance(FRAME_MS);
    expect(shown(model)).toHaveLength(5);
  });

  it('shows the block of a source that joined when it says it will say nothing of its replay', () => {
    const { clock, feed, model } = begun();
    feed.setSources(joining('replaying'));
    feed.push([flagged('c', 100, 'c replay 1')]);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['a before', 'b before']);
    feed.setSources(joining('unknown'));
    clock.advance(FRAME_MS);
    expect(shown(model).slice(2)).toEqual(['[c joined: its latest 1 line follows]', 'c replay 1']);
  });
});
