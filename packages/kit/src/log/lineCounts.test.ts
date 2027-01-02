// The counts of a log over time: when a feed is asked for them, and what a strip makes of the answer. Time is the test's.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { barOf, barPaths, followCounts, wordsOf } from './lineCounts';
import type { LogFeed, LogFeedCounts, LogFeedSnapshot } from './types';

const answer = (lines: number): LogFeedCounts => ({
  fromUs: 0,
  stepUs: 1_000_000,
  steps: [[lines, 0, 0, 0, 0, 0, 0]],
});

/** A feed that counts what the test says it received, and a view that says when its numbers changed. */
class Log {
  received = 0;
  from = 0;
  readonly asked: Array<readonly [number, readonly string[]]> = [];
  status: LogFeedSnapshot = { state: 'streaming', paused: false, cause: undefined };

  readonly feed = {
    subscribe: (listener: () => void) => this.listen(this.told, listener),
    getSnapshot: () => this.status,
    stats: () => ({ received: this.received, dropped: 0, held: 0 }),
    countLines: async (from: number, hidden: readonly string[]) => {
      this.asked.push([from, hidden]);
      return this.count();
    },
  } as unknown as LogFeed;

  readonly model = {
    countsFrom: () => this.from,
    subscribeStats: (listener: () => void) => this.listen(this.listeners, listener),
  };

  private readonly listeners = new Set<() => void>();
  private readonly told = new Set<() => void>();

  count = async (): Promise<LogFeedCounts> => answer(this.received);

  lines(count: number): void {
    this.received += count;
    this.tell(this.listeners);
  }

  set(status: Partial<LogFeedSnapshot>): void {
    this.status = { ...this.status, ...status };
    this.tell(this.told);
  }

  get listening(): number {
    return this.listeners.size + this.told.size;
  }

  private tell(listeners: ReadonlySet<() => void>): void {
    for (const listener of listeners) {
      listener();
    }
  }

  private listen(listeners: Set<() => void>, listener: () => void): () => void {
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  }
}

const NONE: ReadonlySet<string> = new Set();

function follow(log: Log, hidden = NONE) {
  const heard: Array<LogFeedCounts | undefined> = [];
  const stop = followCounts({
    feed: log.feed,
    model: log.model,
    hidden,
    onCounts: (counts) => {
      heard.push(counts);
    },
  });
  return { heard, stop };
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance'] });
});

afterEach(() => {
  vi.useRealTimers();
});

const pass = async (ms: number) => vi.advanceTimersByTimeAsync(ms);

describe('the counts of a log', () => {
  it('are asked for at once, with what is hidden, and then once a second at the most while lines come', async () => {
    const log = new Log();
    log.received = 3;
    const { heard } = follow(log, new Set(['a']));
    await pass(0);
    expect(log.asked).toEqual([[0, ['a']]]);
    expect(heard).toEqual([answer(3)]);

    for (let tenth = 0; tenth < 30; tenth += 1) {
      await pass(100);
      log.lines(1);
    }

    await pass(1000);
    expect(log.asked).toHaveLength(5);
    expect(heard.at(-1)).toEqual(answer(33));
  });

  it('are not asked for again while no line comes', async () => {
    const log = new Log();
    follow(log);
    await pass(0);
    log.set({});
    await pass(60_000);
    expect(log.asked).toHaveLength(1);
  });

  it('wait while the log is paused, and for the answer that is under way', async () => {
    const log = new Log();
    follow(log);
    await pass(0);
    log.set({ paused: true });
    log.lines(5);
    await pass(5000);
    expect(log.asked).toHaveLength(1);

    let say: ((counts: LogFeedCounts) => void) | undefined;
    log.count = async () =>
      new Promise((resolve) => {
        say = resolve;
      });
    log.set({ paused: false });
    await pass(0);
    log.lines(5);
    await pass(5000);
    expect(log.asked).toHaveLength(2);
    say?.(answer(5));
    await pass(0);
    expect(log.asked).toHaveLength(3);
  });

  it('are of the lines after those that the reader cleared', async () => {
    const log = new Log();
    log.received = 9;
    follow(log);
    await pass(0);
    log.from = 10;
    log.set({});
    await pass(1000);
    expect(log.asked).toEqual([
      [0, []],
      [10, []],
    ]);
  });

  it('keep what they were when the feed cannot answer, and ask again when more lines come', async () => {
    const log = new Log();
    log.received = 1;
    const { heard } = follow(log);
    await pass(0);
    const { count } = log;
    log.count = async () => {
      throw new Error('gone');
    };
    log.lines(1);
    await pass(1000);
    expect(heard).toEqual([answer(1)]);

    log.count = count;
    await pass(5000);
    expect(log.asked).toHaveLength(2);
    log.lines(1);
    await pass(0);
    expect(heard).toEqual([answer(1), answer(3)]);
  });

  it('are gone when the log may not be read any more', async () => {
    const log = new Log();
    const { heard } = follow(log);
    await pass(0);
    log.set({ revoked: true });
    log.lines(1);
    await pass(5000);
    expect(heard.at(-1)).toBeUndefined();
    expect(log.asked).toHaveLength(1);
  });

  it('say nothing after they are stopped', async () => {
    const log = new Log();
    const { heard, stop } = follow(log);
    stop();
    log.lines(1);
    await pass(5000);
    expect(heard).toEqual([]);
    expect(log.asked).toEqual([]);
    expect(log.listening).toBe(0);
  });
});

describe('a bar', () => {
  // None, then trace to fatal.
  const LEVELS = [1, 2, 4, 8, 16, 32, 64];

  it('tells the warnings and the errors from the rest, and has the lines at the level or above it', () => {
    expect(barOf(LEVELS, 0)).toEqual({ quiet: 15, warnings: 16, errors: 96 });
    // A line that says no level counts as info.
    expect(barOf(LEVELS, 3)).toEqual({ quiet: 9, warnings: 16, errors: 96 });
    expect(barOf(LEVELS, 4)).toEqual({ quiet: 0, warnings: 16, errors: 96 });
    expect(barOf(LEVELS, 5)).toEqual({ quiet: 0, warnings: 0, errors: 96 });
  });

  it('says what it has in words', () => {
    expect(wordsOf({ quiet: 1200, warnings: 1, errors: 3 })).toBe(
      '1,204 lines, 3 errors, 1 warning',
    );
    expect(wordsOf({ quiet: 1, warnings: 0, errors: 0 })).toBe('1 line');
    expect(wordsOf({ quiet: 0, warnings: 0, errors: 0 })).toBe('0 lines');
  });

  it('is as high as its share of the tallest, with the errors on top, and one error among many lines shows', () => {
    const paths = barPaths(
      [
        { quiet: 9999, warnings: 0, errors: 1 },
        { quiet: 0, warnings: 0, errors: 0 },
        { quiet: 2500, warnings: 2500, errors: 0 },
      ],
      10,
      32,
    );
    expect(paths.quiet).toBe('M0 0h9v32h-9zM20 24h9v8h-9z');
    expect(paths.errors).toBe('M0 0h9v2h-9z');
    expect(paths.warnings).toBe('M20 16h9v8h-9z');
  });
});
