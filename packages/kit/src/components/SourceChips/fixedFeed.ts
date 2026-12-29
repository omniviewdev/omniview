// The feed of the log example of the strip of sources: a fixed set of neutral lines, one for each source in turn, that a view reads once. It keeps the part of a feed's contract that a view that
// never streams meets (a snapshot that is the same object, a consumer-paced `read`, a local pause) and nothing more. Not part of the kit's surface.
import type {
  LogFeed,
  LogFeedBatch,
  LogFeedDimension,
  LogFeedLine,
  LogFeedSnapshot,
  LogFeedSource,
  LogFeedStats,
} from '@omniviewdev/kit';

const WORDS = [
  'request handled',
  'job queued',
  'batch flushed',
  'snapshot refreshed',
  'session committed',
  'task retried',
] as const;

/** A feed of `count` lines, 1 ms apart from `start` (ms since the epoch), that come from `sources` in turn; the lines are held until they are read. */
export function fixedFeed(
  sources: readonly LogFeedSource[],
  dimensions: readonly LogFeedDimension[],
  count: number,
  start: number,
): LogFeed {
  const held: LogFeedLine[] = Array.from({ length: count }, (_, index) => ({
    seq: index + 1,
    source: sources[index % sources.length]?.id ?? '',
    timestamp: new Date(start + index).toISOString(),
    text: `${WORDS[index % WORDS.length] ?? ''} in ${((index * 7) % 90) + 2}ms`,
    level: index % 10 === 9 ? 'warn' : 'info',
  }));
  const received = held.length;
  let status: LogFeedSnapshot = {
    state: 'streaming',
    paused: false,
    cause: undefined,
    sources,
    dimensions,
  };
  const listeners = new Set<() => void>();
  const set = (paused: boolean) => {
    status = { ...status, paused, state: paused ? 'paused' : 'streaming' };
    for (const listener of [...listeners]) {
      listener();
    }
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => status,
    read: (max): LogFeedBatch => {
      const lines = status.paused ? [] : held.splice(0, Math.max(0, Math.floor(max)));
      return { lines, dropped: 0, held: held.length };
    },
    stats: (): LogFeedStats => ({ received, dropped: 0, held: held.length, live: received }),
    pause: () => {
      set(true);
    },
    resume: () => {
      set(false);
    },
  };
}
