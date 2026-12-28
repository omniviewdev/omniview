import { createPushLogFeed, type LogFeedLine, type PushLogFeed } from '@omniviewdev/kit';
import type { DevPluginsClient, LogLine, LogPage, Plugin } from './core/types';
import { logPageOf } from './core/read';

// The development output of one plugin as a feed the kit's log view reads. It is read by a CURSOR: the host numbers every line of a plugin's output from 1, so a reader that holds line N asks for the lines after N (`Logs`), and the lines it
// missed while the host's buffer rolled over are the gap between two numbers, which the feed says (`drop`). The output reads nothing while nobody looks at it. The first reader makes it read: the last lines first (`Tail`), then each line the host
// sends (`plugin/devserver/log`, which the store listens for once for every output). The last reader lets go of everything, the lines it held included, and the next reader starts again from the last lines: a view that mounts again has the output
// as it is, not what came since it went.
//
// A development session that is replaced (the plugin was started again: its `generation` is another) numbers its lines from 1 again, so the output reads it from its start and puts one line, "Development restarted", where it began; what was read before it stays above. A
// plugin that is not running has no session to follow: its output is the last one the host kept, and the feed says it ended.

/** How many of the last lines the first read asks for: a screen is a few dozen, and the host keeps 5,000. */
export const TAIL_LINES = 1000;

/** How many lines one catch-up read asks for. */
export const PAGE_LINES = 1000;

/** The line that stands where a new development session begins. */
export const RESTARTED = 'Development restarted';

/** What the view says when the output could not be read. */
export const UNREADABLE = 'The output could not be read.';

export type Output = {
  /** The feed the view reads: the same object for as long as somebody reads it, and a new one after the last reader went. */
  readonly getFeed: () => PushLogFeed;
  /**
   * Starts reading while somebody listens, and answers what lets go. The listener is never called: the feed changes only while nobody listens (the last reader's leaving makes a new one), so a view that reads `getFeed` through
   * `useSyncExternalStore` finds the new feed when it subscribes again, which is when React reads the snapshot once more.
   */
  readonly subscribe: (listener: () => void) => () => void;
  /** The store hands the output the lines of its plugin that a batch of the event carried. */
  readonly deliver: (lines: readonly LogLine[]) => void;
  /** The store tells the output what its plugin is now: whether a session runs, and which one. */
  readonly observe: (plugin: Plugin | undefined) => void;
  /** The events connection came back: the lines told meanwhile are lost, and the output reads from its cursor. */
  readonly resync: () => void;
  /** Whether somebody reads the output now. */
  readonly reading: () => boolean;
};

export type OutputOptions = {
  readonly id: string;
  readonly client: Pick<DevPluginsClient, 'tail' | 'logs'>;
  /** The store's one listener for the output event: held while any output reads, and answers what lets go. */
  readonly listen: () => () => void;
  /** Where the host says what it could not do. Default: nowhere. */
  readonly warn?: ((message: string, error?: unknown) => void) | undefined;
  /** The clock for the line that marks a new session, in epoch milliseconds. Default: the platform's. */
  readonly clock?: (() => number) | undefined;
};

/** A line of the host's output as the kit's feed reads it: its own number, its own time and its level, and no source (one stream, so the view draws no source column). */
const feedLine = (line: LogLine): LogFeedLine => ({
  seq: line.seq,
  source: '',
  timestamp: line.timestamp,
  text: line.text,
  level: line.level,
});

export function createOutput({
  id,
  client,
  listen,
  warn,
  clock = () => Date.now(),
}: OutputOptions): Output {
  const readers = new Set<() => void>();
  let feed = createPushLogFeed({ state: 'starting' });
  let stopListening: (() => void) | undefined;
  // The number of the last line the feed has, from the session `seen` names. 0: nothing is read yet.
  let cursor = 0;
  // What the output was told its plugin is: whether a session runs and which, whatever readers there are.
  let current = '';
  // The session the cursor belongs to; undefined while nobody reads.
  let seen: string | undefined;
  // The number of the reading that is current (a new reader, a new session and the last reader's leaving each make another: an answer of an earlier one is let go), the one whose read is under way (0: none), and the lines the event told meanwhile.
  let epoch = 1;
  let pulled = 0;
  let pending: LogLine[] = [];
  let abort: AbortController | undefined;

  const reading = (): boolean => readers.size > 0;

  /** Whether the current reading has a read under way. */
  const pulling = (): boolean => pulled === epoch;

  const stateOf = (): void => {
    feed.setState(current === '' ? 'ended' : 'streaming');
  };

  /** Holds lines the feed has not, in order. A jump from the cursor is the host's buffer rolling over: those lines are said as dropped. */
  const take = (lines: readonly LogLine[]): void => {
    const fresh = lines.filter((line) => line.seq > cursor);
    const first = fresh[0];
    const last = fresh.at(-1);
    if (first === undefined || last === undefined) {
      return;
    }

    if (cursor > 0 && first.seq > cursor + 1) {
      feed.drop(first.seq - cursor - 1);
    }

    feed.push(fresh.map(feedLine));
    cursor = last.seq;
  };

  /** Applies lines of the event: the contiguous ones are held, and a jump is read from the host, which has the lines between. */
  const apply = (lines: readonly LogLine[], run: number): void => {
    const first = lines.find((line) => line.seq > cursor);
    if (first === undefined) {
      return;
    }

    if (cursor > 0 && first.seq > cursor + 1) {
      void pull(run);
      return;
    }

    take(lines);
  };

  const failed = (error: unknown): void => {
    warn?.(`[dev plugins] the output of ${id} could not be read`, error);
    feed.setState('failed', { stage: 'session', message: UNREADABLE });
  };

  /** Reads the lines the feed has not: the last lines when nothing is read yet, else the lines after the cursor, a page at a time. Lines the event told meanwhile are applied after. */
  async function pull(run: number): Promise<void> {
    if (pulled === run) {
      return;
    }

    pulled = run;
    const signal = abort?.signal ?? new AbortController().signal;
    try {
      let page: LogPage = logPageOf(
        await (cursor === 0
          ? client.tail(id, TAIL_LINES, signal)
          : client.logs(id, cursor, PAGE_LINES, signal)),
      );
      for (;;) {
        if (run !== epoch) {
          return;
        }

        take(page.lines);
        if (!page.more || page.lines.length === 0) {
          break;
        }

        page = logPageOf(await client.logs(id, cursor, PAGE_LINES, signal));
      }
    } catch (error: unknown) {
      if (run === epoch) {
        failed(error);
      }

      return;
    } finally {
      if (pulled === run) {
        pulled = 0;
      }
    }

    // Nothing awaits between the last check of the loop and here, so the reading is still the current one.
    stateOf();
    const held = pending;
    pending = [];
    if (held.length > 0) {
      apply(held, run);
    }
  }

  const start = (): void => {
    epoch += 1;
    abort = new AbortController();
    seen = current;
    cursor = 0;
    pending = [];
    stopListening = listen();
    void pull(epoch);
  };

  /** Lets go of everything: the read, the listener and the lines. The next reader starts from the last lines, with a feed of its own. */
  const stop = (): void => {
    epoch += 1;
    abort?.abort();
    abort = undefined;
    stopListening?.();
    stopListening = undefined;
    pending = [];
    cursor = 0;
    seen = undefined;
    feed = createPushLogFeed({ state: 'starting' });
  };

  /** A new development session: the output reads it from its start, and a line says where it began. */
  const restart = (): void => {
    epoch += 1;
    abort?.abort();
    abort = new AbortController();
    pending = [];
    cursor = 0;
    feed.push([
      {
        seq: 0,
        source: '',
        timestamp: new Date(clock()).toISOString(),
        text: RESTARTED,
        level: 'info',
        origin: 'system',
      },
    ]);
    feed.setState('starting');
    void pull(epoch);
  };

  return {
    getFeed: () => feed,
    subscribe: (listener) => {
      readers.add(listener);
      if (readers.size === 1) {
        start();
      }

      return () => {
        readers.delete(listener);
        if (readers.size === 0) {
          stop();
        }
      };
    },
    deliver: (lines) => {
      if (!reading() || lines.length === 0) {
        return;
      }

      if (pulling()) {
        for (const line of lines) {
          pending.push(line);
        }

        return;
      }

      apply(lines, epoch);
    },
    observe: (plugin) => {
      current = plugin?.generation ?? '';
      if (!reading() || seen === undefined) {
        return;
      }

      if (current !== '' && current !== seen) {
        seen = current;
        restart();
        return;
      }

      if (current !== '') {
        seen = current;
      }

      if (!pulling()) {
        stateOf();
      }
    },
    resync: () => {
      if (reading() && !pulling()) {
        void pull(epoch);
      }
    },
    reading,
  };
}
