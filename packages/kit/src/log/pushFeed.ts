// A feed that its producer pushes lines into: the smallest `LogFeed` for a stream that already exists somewhere (a process's output that an event carries, a file followed by the host) and has to be handed to a `LogView`. It keeps the contract of a real
// feed and nothing more: reads are the consumer's (`read` takes what is held, oldest first, at the view's pace), a bound drops the oldest lines and counts them, a pause holds the lines back and a wake-up is one call, once, between two reads.
// It numbers and stamps no line: the producer's lines carry their own `seq` and `timestamp`, as the stream's own did. It reads each as it comes: its escapes and, where the producer gave none, its level (`plainLine.ts`).
import { readPlainLine } from './plainLine';
import type {
  LogFeed,
  LogFeedBatch,
  LogFeedCause,
  LogFeedLine,
  LogFeedSnapshot,
  LogFeedState,
  LogFeedStats,
} from './types';
import { addListener, tellAll } from '../shared/listen';

export type PushLogFeedOptions = {
  /** The most lines held for a reader that is slow or paused; past it the oldest are dropped and counted. Default 100,000, the view's own default for the lines it keeps. */
  readonly maxHeld?: number | undefined;
  /** Where the feed starts. Default `streaming`. */
  readonly state?: LogFeedState | undefined;
};

/**
 * A feed the producer drives: what the view reads, and the three things only a producer does.
 *
 * It never says `revoked` (`LogFeedSnapshot.revoked`): what was pushed stays readable until the view is given another feed. A producer whose readers can lose access writes its own `LogFeed`.
 */
export type PushLogFeed = LogFeed & {
  /** Holds lines the producer has, oldest first, whose texts may have the escapes that they were written with. One wake-up for the batch, however many lines it holds, and none while the reader has not read what the last one woke it for. */
  readonly push: (lines: readonly LogFeedLine[]) => void;
  /**
   * `count` lines were lost on the way to the feed (the producer's own buffer rolled over before they could be sent): the next batch with a line in it says that many were dropped ahead of its first line. The lines are
   * counted as received, as the lines of a numbered stream are, and the `seq` of the line after them jumps over them.
   */
  readonly drop: (count: number) => void;
  /** Where the producer is: a stream that began, ended or failed. A failed one carries its cause. `paused` is the reader's and is not changed by it. */
  readonly setState: (state: LogFeedState, cause?: LogFeedCause) => void;
};

/** A feed holds at least one line. */
const MIN_HELD = 1;

/** The ring's first size: it doubles while it holds fewer than `maxHeld` lines, so its storage follows what is held and never what went through it. */
const FIRST_SLOTS = 64;

/**
 * A push feed: the producer calls `push`, the view reads. Held lines are a ring (a drop is an overwrite, so nothing that was dropped stays referenced, and a line costs the same at 50,000 a second as at ten),
 * grown by doubling to `maxHeld` and no further.
 */
export function createPushLogFeed({
  maxHeld = 100_000,
  state = 'streaming',
}: PushLogFeedOptions = {}): PushLogFeed {
  const bound = Math.max(MIN_HELD, Math.floor(maxHeld));
  const listeners = new Set<() => void>();
  let status: LogFeedSnapshot = { state, paused: state === 'paused', cause: undefined };
  // The held lines, the oldest at `oldest`, `count` of them, in `slots` (a packed array: a large sparse one is a dictionary).
  let slots: Array<LogFeedLine | undefined> = [];
  let oldest = 0;
  let count = 0;
  let received = 0;
  let droppedTotal = 0;
  let droppedSinceRead = 0;
  // Whether the reader was woken for the lines it has not read yet.
  let woken = false;

  const notify = (): void => {
    tellAll(listeners);
  };

  const publish = (next: LogFeedSnapshot): void => {
    status = next;
    notify();
  };

  /** Lines were held: the data wake-up has its own gate (a change of status does not pass through it): once until the next `read`, and not at all while nothing is held. */
  const wake = (): void => {
    if (woken || count === 0) {
      return;
    }

    woken = true;
    notify();
  };

  const grow = (): void => {
    const next = Math.min(bound, Math.max(FIRST_SLOTS, slots.length * 2));
    const laid: Array<LogFeedLine | undefined> = [];
    for (let index = 0; index < count; index += 1) {
      const slot = oldest + index;
      laid.push(slots[slot < slots.length ? slot : slot - slots.length]);
    }

    while (laid.length < next) {
      laid.push(undefined);
    }

    slots = laid;
    oldest = 0;
  };

  const push = (lines: readonly LogFeedLine[]): void => {
    if (lines.length === 0) {
      return;
    }

    // A line that comes when the ring is full takes the place of the oldest, which is dropped and counted: the same lines are kept as if all had been held and the oldest cut off after.
    let over = 0;
    for (const given of lines) {
      const line = readPlainLine(given);
      if (count < bound) {
        if (count === slots.length) {
          grow();
        }

        const slot = oldest + count;
        slots[slot < slots.length ? slot : slot - slots.length] = line;
        count += 1;
      } else {
        over += 1;
        slots[oldest] = line;
        oldest = oldest + 1 < slots.length ? oldest + 1 : 0;
      }
    }

    received += lines.length;
    droppedTotal += over;
    droppedSinceRead += over;
    wake();
  };

  const read = (maxLines: number): LogFeedBatch => {
    woken = false;
    if (status.paused) {
      return { lines: [], dropped: 0, held: count };
    }

    const take = Math.min(Math.max(0, Math.floor(maxLines)), count);
    const lines: LogFeedLine[] = [];
    for (let index = 0; index < take; index += 1) {
      const slot = oldest + index;
      const at = slot < slots.length ? slot : slot - slots.length;
      lines.push(slots[at]!);
      slots[at] = undefined;
    }

    if (take === 0) {
      return { lines, dropped: 0, held: count };
    }

    oldest = (oldest + take) % slots.length;
    count -= take;
    const dropped = droppedSinceRead;
    droppedSinceRead = 0;
    return { lines, dropped, held: count };
  };

  return {
    subscribe: (listener) => addListener(listeners, listener),
    getSnapshot: () => status,
    read,
    // The producer says nothing of which lines are live, so the feed counts none: the view's strip shows no rate, which is not a rate of 0.
    stats: (): LogFeedStats => ({ received, dropped: droppedTotal, held: count, live: undefined }),
    pause: () => {
      if (!status.paused) {
        publish({
          ...status,
          paused: true,
          state: status.state === 'streaming' ? 'paused' : status.state,
        });
      }
    },
    resume: () => {
      if (status.paused) {
        publish({
          ...status,
          paused: false,
          state: status.state === 'paused' ? 'streaming' : status.state,
        });
      }
    },
    push,
    drop: (lost) => {
      const lines = Math.max(0, Math.floor(lost));
      received += lines;
      droppedTotal += lines;
      droppedSinceRead += lines;
    },
    setState: (next, cause) => {
      const failure = next === 'failed' ? cause : undefined;
      if (next === status.state && failure === status.cause) {
        return;
      }

      publish({ state: next, paused: next === 'paused' ? true : status.paused, cause: failure });
    },
  };
}
