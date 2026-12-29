import type { LogFeed, LogFeedLine, LogFeedSource, LogFeedStats } from '@omniviewdev/kit';
import type { LogLine, LogSessionSource, LogStreamStats } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, expectTypeOf, it } from 'vitest';
import type { LogFeedSnapshotV1, LogFeedV1 } from '@omniviewdev/runtime/ui/pages/v1';

// A plugin hands the host a log session as the contract's `LogFeedV1`, and the kit's `LogView` reads a `LogFeed`. What this file proves is TYPES about a feed a plugin writes itself, and about the line and the count that the runtime's session gives it (the
// session's own proofs are in `logFeedSession.test.ts`): the proof is the compiler's, `tsc -p tsconfig.test.json` (CI's typecheck) fails on any line below when a feed stops being a kit feed. Vitest does not typecheck, so the runtime half of each
// test only names what the compiler checked; the controls at the end show the check can fail (an unused `@ts-expect-error` is itself an error).

describe("the contract's `LogFeedV1`", () => {
  it('is a `LogFeed`, so the view reads what the plugin hands over', () => {
    expectTypeOf<LogFeedV1>().toExtend<LogFeed>();
    expectTypeOf<LogFeedV1['close']>().returns.toExtend<Promise<void> | void>();
    const feed = (given: LogFeedV1): LogFeed => given;
    expect(typeof feed).toBe('function');
  });

  it('keeps the sources the card names: the snapshot a feed gives lists them by id', () => {
    expectTypeOf<LogFeedSnapshotV1['sources']>().toExtend<
      ReadonlyArray<{ readonly id: string }> | undefined
    >();
  });

  // L2: the kit's Source column is drawn from what the runtime gives, with no adapter. A line's `source` is the id string the runtime's line already has; the sources a session lists satisfy the kit's `LogFeedSource` as they are.
  it('draws its Source column from what the runtime gives: its line is a kit line and its listed source is a kit source, as they are', () => {
    expectTypeOf<LogLine>().toExtend<LogFeedLine>();
    expectTypeOf<LogLine['source']>().toEqualTypeOf<LogFeedLine['source']>();
    expectTypeOf<LogSessionSource>().toExtend<LogFeedSource>();
    // A plugin that wraps the snapshot to give friendlier names adds a `label` to each listed source; the kit's `LogFeedSource` is part of the contract's snapshot, though `LogFeedSourceV1` names `labels` only.
    const source = (info: LogSessionSource): LogFeedSource => info;
    expect(typeof source).toBe('function');
  });
});

// S1-host: the count a rate is told from. The runtime's session counts the lines its backend says are live (not flagged replay, from a source whose replay is over) when it accepts them, and says `undefined` while it has no such count; the kit's view tells the
// strip's rate from it and reads no time and no gap. The member is optional in the kit's feed, so a plugin's own feed written before it is still a feed (it shows no rate).
describe('the count a rate is told from', () => {
  it("is the kit's `live`, as the runtime gives it: no adapter, no other name", () => {
    expectTypeOf<LogStreamStats>().toExtend<LogFeedStats>();
    expectTypeOf<LogStreamStats['live']>().toEqualTypeOf<number | undefined>();
    expectTypeOf<LogFeedStats['live']>().toEqualTypeOf<number | undefined>();
    const stats = (given: LogStreamStats): LogFeedStats => given;
    expect(typeof stats).toBe('function');
  });

  it('may be absent from a feed a plugin wrote: it is still a feed, and the view then shows no rate', () => {
    type Older = Omit<LogFeed, 'stats'> & {
      readonly stats: () => {
        readonly received: number;
        readonly dropped: number;
        readonly held: number;
      };
    };
    expectTypeOf<Older>().toExtend<LogFeed>();
    expectTypeOf<Older>().toExtend<
      LogFeedV1 extends infer V ? Omit<V, 'getSnapshot' | 'close'> : never
    >();
    const older = (feed: Older): LogFeed => feed;
    expect(typeof older).toBe('function');
  });

  it("carries the backend's own words about replay on the runtime's lines and sources, and the kit's line and source accept them as they are", () => {
    expectTypeOf<LogLine['replay']>().toEqualTypeOf<boolean>();
    expectTypeOf<LogSessionSource['replay']>().toEqualTypeOf<'replaying' | 'live' | 'unknown'>();
    expectTypeOf<LogLine>().toExtend<LogFeedLine>();
    expectTypeOf<LogSessionSource>().toExtend<LogFeedSource>();
  });
});

describe('the checks above can fail', () => {
  it("a feed that cannot be read is not a feed, and a feed that cannot be closed is not the contract's", () => {
    // @ts-expect-error `read` is the one way lines come out of a feed
    const noRead = (feed: Omit<LogFeedV1, 'read'>): LogFeed => feed;
    // @ts-expect-error the host closes a session's feed when its tab closes: a feed with no `close` would leak its listeners
    const noClose = (feed: Omit<LogFeedV1, 'close'>): LogFeedV1 => feed;
    expect([typeof noRead, typeof noClose]).toEqual(['function', 'function']);
  });

  it("a state the view does not know is not a feed's state", () => {
    type Odd = Omit<LogFeedV1, 'getSnapshot'> & {
      readonly getSnapshot: () => {
        readonly state: 'idle';
        readonly paused: boolean;
        readonly cause: undefined;
      };
    };
    // @ts-expect-error `idle` is not one of `starting`, `streaming`, `paused`, `ended`, `failed`
    const odd = (feed: Odd): LogFeed => feed;
    expect(typeof odd).toBe('function');
  });

  it("a count of live lines that is not a number is not the kit's", () => {
    type Odd = Omit<LogFeedV1, 'stats'> & {
      readonly stats: () => {
        readonly received: number;
        readonly dropped: number;
        readonly held: number;
        readonly live: string;
      };
    };
    // @ts-expect-error the count a rate is told from is a number of lines, or absent
    const odd = (feed: Odd): LogFeed => feed;
    expect(typeof odd).toBe('function');
  });

  it('a source with no id, or a label that is not text, is not a kit source', () => {
    // @ts-expect-error a source is named by its id: the lines say it, and the view tells sources apart by it
    const noId = (info: Omit<LogSessionSource, 'id'>): LogFeedSource => info;
    const oddLabel = (
      info: Omit<LogSessionSource, 'label'> & { readonly label: number },
      // @ts-expect-error a label is the text a row says
    ): LogFeedSource => info;
    expect([typeof noId, typeof oddLabel]).toEqual(['function', 'function']);
  });
});
