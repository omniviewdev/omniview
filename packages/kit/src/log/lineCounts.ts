// The counts of a log over time (`LogFeed.countLines`), kept as new as a reader needs: asked for as lines come and never more than once a second, one question at a time. A log that no line comes to, one that is paused and one that no view shows ask nothing.
import type { LogViewModel } from './logViewModel';
import type { LogFeed, LogFeedCounts } from './types';

const EVERY_MS = 1000;

export type CountsOptions = {
  readonly feed: LogFeed;
  readonly model: Pick<LogViewModel, 'countsFrom' | 'subscribeStats'>;
  /** The sources whose lines are not counted. */
  readonly hidden: ReadonlySet<string>;
  /** Told each time. Undefined: there is nothing to show any more, as the log may no longer be read. */
  readonly onCounts: (counts: LogFeedCounts | undefined) => void;
  readonly now?: (() => number) | undefined;
};

/** Asks at once, and again as lines come, until the answer is called. */
export function followCounts({
  feed,
  model,
  hidden,
  onCounts,
  now = () => performance.now(),
}: CountsOptions): () => void {
  let stopped = false;
  let asking = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let askedAt = Number.NEGATIVE_INFINITY;
  // What was there when it was last asked: how many lines had come, and from which on they count.
  let asked: string | undefined;
  const there = () => `${String(feed.stats().received)} ${String(model.countsFrom())}`;

  const ask = async (): Promise<void> => {
    asking = true;
    askedAt = now();
    asked = there();
    try {
      const counts = await feed.countLines?.(model.countsFrom(), [...hidden]);
      if (!stopped) {
        onCounts(counts);
      }
    } catch {
      // The log is closed, or its host is away: what was counted stays, and the next lines ask again.
    }

    asking = false;
    wake();
  };

  const wake = (): void => {
    if (stopped) {
      return;
    }

    const status = feed.getSnapshot();
    if (status.revoked === true) {
      onCounts(undefined);
      return;
    }

    if (asking || timer !== undefined || status.paused || there() === asked) {
      return;
    }

    timer = setTimeout(
      () => {
        timer = undefined;
        void ask();
      },
      Math.max(0, askedAt + EVERY_MS - now()),
    );
  };

  const stops = [model.subscribeStats(wake), feed.subscribe(wake)];
  wake();
  return () => {
    stopped = true;
    clearTimeout(timer);
    for (const stop of stops) {
      stop();
    }
  };
}

/** What a strip tells apart: the lines that say nothing is wrong, the warnings and the errors, a fatal line among them. */
export type CountBar = {
  readonly quiet: number;
  readonly warnings: number;
  readonly errors: number;
};

const INFO = 3;
const WARN = 4;

/** What a step has of each, of the lines at the minimum rank or above it. A line with no level counts as `info`, as it does for the level filter. */
export function barOf(levels: readonly number[], minRank: number): CountBar {
  const bar = { quiet: 0, warnings: 0, errors: 0 };
  levels.forEach((lines, rank) => {
    if ((rank === 0 ? INFO : rank) >= minRank) {
      bar[rank < WARN ? 'quiet' : rank === WARN ? 'warnings' : 'errors'] += lines;
    }
  });
  return bar;
}

const NUMBER = new Intl.NumberFormat('en-US');
const some = (count: number, one: string, many: string): string =>
  `${NUMBER.format(count)} ${count === 1 ? one : many}`;

/** A bar in words: "1,204 lines, 3 errors, 1 warning". */
export function wordsOf({ quiet, warnings, errors }: CountBar): string {
  return [
    some(quiet + warnings + errors, 'line', 'lines'),
    ...(errors === 0 ? [] : [some(errors, 'error', 'errors')]),
    ...(warnings === 0 ? [] : [some(warnings, 'warning', 'warnings')]),
  ].join(', ');
}

/** The bars as one path for each kind, `pitch` px apart and `height` px high at the tallest. An error and a warning have 2 px at the least, so that one among thousands of lines shows. */
export function barPaths(
  bars: readonly CountBar[],
  pitch: number,
  height: number,
): Readonly<Record<keyof CountBar, string>> {
  const paths = { quiet: '', warnings: '', errors: '' };
  const most = Math.max(1, ...bars.map(({ quiet, warnings, errors }) => quiet + warnings + errors));
  bars.forEach((bar, index) => {
    const from = Math.round(index * pitch);
    const wide = Math.max(1, Math.round((index + 1) * pitch) - from - 1);
    let top = height;
    for (const [kind, least] of [
      ['quiet', 1],
      ['warnings', 2],
      ['errors', 2],
    ] as const) {
      const high = bar[kind] === 0 ? 0 : Math.max(least, Math.round((bar[kind] / most) * height));
      if (high > 0) {
        // What the least heights add is taken from the top of a full bar.
        top = Math.max(0, top - high);
        paths[kind] +=
          `M${String(from)} ${String(top)}h${String(wide)}v${String(high)}h-${String(wide)}z`;
      }
    }
  });
  return paths;
}
