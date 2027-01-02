import type {
  LogFeedBatch,
  LogFeedCause,
  LogFeedLine,
  LogFeedSource,
  LogFeedState,
  LogFeedStats,
} from '@omniviewdev/kit';
import type { LogSourceCatalog } from './catalog';
import type { LogFeedHandle, LogFeedStatus, LogSourceListing } from './feed';
import { tellAll } from '../../../listen';

// A feed for the tests of the Logs tool: it has the contract of a real one (consumer-paced `read`, a wake-up between two reads, a status that is the same object until it changes, a pause that is
// the reader's) and the counters a test asks for: how many listeners it has, how many times it was closed and read. Invented lines; nothing here is a plugin's.

/** What a status holds besides the kit's state, pause and cause: the members of a feed of a set of sources. Each is told with `set` and left alone when it is not given. */
export type FakeSourcesStatus = Pick<
  LogFeedStatus,
  'dimensions' | 'summary' | 'options' | 'stalled' | 'retrying' | 'endMessage'
>;

export type FakeFeed = LogFeedHandle & {
  /** Listeners now: every `subscribe` not yet answered by its unsubscribe. */
  readonly listeners: () => number;
  /** How many times `close` was called. */
  readonly closed: () => number;
  /** How many times `read` was called. */
  readonly reads: () => number;
  /** How many times `pause` and `resume` were called. */
  readonly controls: () => number;
  /** A new status: only what is given changes, and every listener is told. */
  readonly set: (
    change: {
      readonly state?: LogFeedState;
      readonly paused?: boolean;
      readonly cause?: LogFeedCause | undefined;
      readonly sources?: ReadonlyArray<LogFeedSource | LogSourceListing>;
    } & Partial<FakeSourcesStatus>,
  ) => void;
  /** Holds `count` lines for the reader, written by `source` (default `source/main`) at `timestamp` (an RFC 3339 text; default: none), and wakes the listeners once, until the next read. */
  readonly push: (count: number, source?: string, timestamp?: string) => void;
  /** Holds the lines given, as they are written (the text, source, time, level and origin each says, the rest as `push` makes them), and wakes the listeners once, until the next read. */
  readonly lines: (given: ReadonlyArray<Partial<Omit<LogFeedLine, 'seq'>>>) => void;
  /** Tells the listeners without changing anything: what a feed does when held lines became readable. */
  readonly wake: () => void;
};

export type FakeFeedOptions = {
  readonly state?: LogFeedState | undefined;
  readonly sources?: ReadonlyArray<LogFeedSource | LogSourceListing> | undefined;
  /**
   * Whether the feed's producer says which of its lines are live. True, the default: every line pushed is live and `stats().live` counts it, as a stream that marks its replays does. False: the producer says nothing, `live` is
   * undefined, and the strip of a view of the feed shows no rate.
   */
  readonly marked?: boolean | undefined;
  /** What `close` does; default: nothing. */
  readonly close?: (() => Promise<void> | void) | undefined;
  /** The calls that page the feed's catalog and change its selection: the feed's `sources`. Absent: the feed has none. */
  readonly catalog?: LogSourceCatalog | undefined;
  /** How many lines were written when. Absent: the feed cannot count its lines. */
  readonly countLines?: LogFeedHandle['countLines'];
} & Partial<FakeSourcesStatus>;

/** A feed that is `starting` (or in the state asked for), holds no line and lists no source. */
export function fakeFeed(options: FakeFeedOptions = {}): FakeFeed {
  const listeners = new Set<() => void>();
  let subscribed = 0;
  let closed = 0;
  let reads = 0;
  let controls = 0;
  let status: LogFeedStatus = {
    state: options.state ?? 'starting',
    paused: false,
    cause: undefined,
    ...(options.sources === undefined ? {} : { sources: options.sources }),
    ...(options.dimensions === undefined ? {} : { dimensions: options.dimensions }),
    ...(options.summary === undefined ? {} : { summary: options.summary }),
    ...(options.options === undefined ? {} : { options: options.options }),
    ...(options.stalled === undefined ? {} : { stalled: options.stalled }),
    ...(options.endMessage === undefined ? {} : { endMessage: options.endMessage }),
  };
  let held: LogFeedLine[] = [];
  let seq = 0;
  let woken = false;
  let received = 0;
  const marked = options.marked ?? true;

  const tell = () => {
    tellAll(listeners);
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      subscribed += 1;
      let live = true;
      return () => {
        if (live) {
          live = false;
          listeners.delete(listener);
          subscribed -= 1;
        }
      };
    },
    getSnapshot: () => status,
    read: (max): LogFeedBatch => {
      reads += 1;
      woken = false;
      if (closed > 0) {
        return { lines: [], dropped: 0, held: 0 };
      }

      if (status.paused) {
        return { lines: [], dropped: 0, held: held.length };
      }

      const lines = held.slice(0, Math.max(0, max));
      held = held.slice(lines.length);
      return { lines, dropped: 0, held: held.length };
    },
    stats: (): LogFeedStats => ({
      received,
      dropped: 0,
      held: held.length,
      live: marked ? received : undefined,
    }),
    pause: () => {
      controls += 1;
      status = {
        ...status,
        paused: true,
        state: status.state === 'streaming' ? 'paused' : status.state,
      };
      tell();
    },
    resume: () => {
      controls += 1;
      status = {
        ...status,
        paused: false,
        state: status.state === 'paused' ? 'streaming' : status.state,
      };
      tell();
    },
    close: (): Promise<void> | void => {
      closed += 1;
      held = [];
      return options.close?.();
    },
    ...(options.catalog === undefined ? {} : { sources: options.catalog }),
    ...(options.countLines === undefined ? {} : { countLines: options.countLines }),
    listeners: () => subscribed,
    closed: () => closed,
    reads: () => reads,
    controls: () => controls,
    set: (change) => {
      // A member of a set of sources that is given as `undefined` is taken away; one that is not given stays. The listing keeps its older rule: `undefined` is no change.
      const pick = <Key extends keyof FakeSourcesStatus>(
        key: Key,
      ): Partial<Record<Key, NonNullable<LogFeedStatus[Key]>>> => {
        const value: unknown = key in change ? Reflect.get(change, key) : status[key];
        return (value === undefined ? {} : { [key]: value }) as Partial<
          Record<Key, NonNullable<LogFeedStatus[Key]>>
        >;
      };

      const sources = change.sources ?? status.sources;
      status = {
        state: change.state ?? status.state,
        paused: change.paused ?? status.paused,
        cause: 'cause' in change ? change.cause : status.cause,
        ...(sources === undefined ? {} : { sources }),
        ...pick('dimensions'),
        ...pick('summary'),
        ...pick('options'),
        ...pick('stalled'),
        ...pick('retrying'),
        ...pick('endMessage'),
      };
      tell();
    },
    push: (count, source = 'source/main', timestamp = '') => {
      for (let index = 0; index < count; index += 1) {
        seq += 1;
        received += 1;
        held.push({ seq, source, timestamp, text: `line ${String(seq)}`, level: undefined });
      }

      if (!woken && held.length > 0) {
        woken = true;
        tell();
      }
    },
    lines: (given) => {
      for (const line of given) {
        seq += 1;
        received += 1;
        held.push({
          seq,
          source: 'source/main',
          timestamp: '',
          text: `line ${String(seq)}`,
          level: undefined,
          ...line,
        });
      }

      if (!woken && held.length > 0) {
        woken = true;
        tell();
      }
    },
    wake: tell,
  };
}
