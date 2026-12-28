import type {
  LogFeed,
  LogFeedBatch,
  LogFeedCause,
  LogFeedSnapshot,
  LogFeedSource,
  LogFeedStats,
} from '@omniviewdev/kit';
import type {
  LogSelectionResult,
  LogSession,
  LogSessionBatch,
  LogSessionCause,
  LogSessionSnapshot,
  LogSessionSource,
  LogSessionStalled,
  LogStreamStats,
} from '@omniviewdev/runtime/ui/v2';
import { describe, expect, expectTypeOf, it } from 'vitest';
import type { LogFeedSnapshotV1, LogFeedV1 } from '@omniviewdev/runtime/ui/pages/v1';

// The second contract between the runtime and the kit: the runtime's `openLogSession` (packages/omniviewdev-runtime, LOGS-MS S2b) returns a `LogSession`, which reads a set of sources with the status of each. Like `logFeed.test.ts`, which holds the proofs for a feed a plugin
// writes itself, what this file proves is TYPES, and the proof is the compiler's: `tsc -p tsconfig.test.json` fails on any line below when the runtime's session stops being a kit feed. Vitest does not typecheck, so the runtime half of each test only
// names what the compiler checked; the controls at the end show that the check can fail (an unused `@ts-expect-error` is itself an error).

describe('the object `openLogSession` returns', () => {
  it('is a kit `LogFeed` as it is: no adapter between the runtime and the view', () => {
    expectTypeOf<LogSession>().toExtend<LogFeed>();
    const feed = (session: LogSession): LogFeed => session;
    expect(typeof feed).toBe('function');
  });

  it("is the contract's `LogFeedV1`, which the host closes when the session does, and which a plugin hands over as it is", () => {
    expectTypeOf<LogSession>().toExtend<LogFeedV1>();
    expectTypeOf<LogSession['close']>().returns.toEqualTypeOf<Promise<void>>();
    const feed = (session: LogSession): LogFeedV1 => session;
    expect(typeof feed).toBe('function');
  });

  it('gives a snapshot the kit reads: its state and its cause, the sources it lists, and the dimensions its resource declares', () => {
    expectTypeOf<LogSessionSnapshot>().toExtend<LogFeedSnapshot>();
    expectTypeOf<LogSessionSnapshot>().toExtend<LogFeedSnapshotV1>();
    expectTypeOf<LogSessionSnapshot['state']>().toEqualTypeOf<LogFeedSnapshot['state']>();
    expectTypeOf<LogSessionCause>().toExtend<LogFeedCause>();
    expectTypeOf<LogSessionSnapshot['sources']>().toExtend<LogFeedSnapshot['sources']>();
    expectTypeOf<LogSessionSnapshot['dimensions']>().toExtend<LogFeedSnapshot['dimensions']>();
    const snapshot = (given: LogSessionSnapshot): LogFeedSnapshot => given;
    expect(typeof snapshot).toBe('function');
  });

  it('says a failure of the session as a cause, which the kit shows for a feed that failed, and says why nothing streams, and how a session ended, in members of its own', () => {
    // A cause is the failure of the session: a call that failed or a session that its plugin failed or lost. That every selected source failed is not one, as the kit reads `cause` only for a feed whose state is `failed`.
    expectTypeOf<LogSessionCause['stage']>().toEqualTypeOf<'create' | 'session'>();
    expectTypeOf<keyof LogSessionCause>().toEqualTypeOf<
      'stage' | 'message' | 'failureClass' | 'error'
    >();
    expectTypeOf<LogSessionSnapshot['stalled']>().toEqualTypeOf<LogSessionStalled | undefined>();
    expectTypeOf<LogSessionStalled>().toEqualTypeOf<{
      readonly failureClass?: string | undefined;
      readonly failed: number;
      readonly message: string;
    }>();
    expectTypeOf<LogSessionSnapshot['endMessage']>().toEqualTypeOf<string | undefined>();
    const snapshot = (given: LogSessionSnapshot): LogFeedSnapshotV1 => given;
    expect(typeof snapshot).toBe('function');
  });

  it('lists sources the kit draws as they are: a state the kit knows, the values of the dimensions, the replay as the host says it', () => {
    expectTypeOf<LogSessionSource>().toExtend<LogFeedSource>();
    expectTypeOf<LogSessionSource['state']>().toEqualTypeOf<NonNullable<LogFeedSource['state']>>();
    expectTypeOf<LogSessionSource['replay']>().toEqualTypeOf<
      NonNullable<LogFeedSource['replay']>
    >();
    expectTypeOf<LogSessionSource['labels']>().toExtend<NonNullable<LogFeedSource['labels']>>();
    const source = (given: LogSessionSource): LogFeedSource => given;
    expect(typeof source).toBe('function');
  });

  it('reads in batches that say whose lines were dropped, which the kit takes as the exact split of the drop', () => {
    expectTypeOf<LogSessionBatch>().toExtend<LogFeedBatch>();
    expectTypeOf<LogSessionBatch['droppedBySource']>().toEqualTypeOf<
      LogFeedBatch['droppedBySource']
    >();
    expectTypeOf<LogSession['read']>().returns.toEqualTypeOf<LogSessionBatch>();
    const batch = (given: LogSessionBatch): LogFeedBatch => given;
    expect(typeof batch).toBe('function');
  });

  it('counts the lines a rate is made of as the kit does, with the stats the runtime gives', () => {
    expectTypeOf<LogSession['stats']>().returns.toEqualTypeOf<LogStreamStats>();
    expectTypeOf<LogStreamStats>().toExtend<LogFeedStats>();
  });

  it('is asked for a page of its sources, the values of a dimension and a new selection, which the answer to says its revision', () => {
    expectTypeOf<
      LogSession['sources']['select']
    >().returns.resolves.toEqualTypeOf<LogSelectionResult>();
    expectTypeOf<LogSelectionResult>().toEqualTypeOf<{
      readonly revision: number;
      readonly limit: number;
    }>();
    expectTypeOf<LogSession['sources']['list']>()
      .parameter(2)
      .toEqualTypeOf<AbortSignal | undefined>();
    expectTypeOf<LogSession['sources']['facetValues']>()
      .parameter(3)
      .toEqualTypeOf<AbortSignal | undefined>();
  });
});

describe('the checks above can fail', () => {
  it("a session that cannot be read is not a feed, and a session that cannot be closed is not the contract's", () => {
    // @ts-expect-error `read` is the one way lines come out of a feed
    const noRead = (session: Omit<LogSession, 'read'>): LogFeed => session;
    // @ts-expect-error the host closes a session's feed when its tab closes: a feed with no `close` would leak its listeners
    const noClose = (session: Omit<LogSession, 'close'>): LogFeedV1 => session;
    expect([typeof noRead, typeof noClose]).toEqual(['function', 'function']);
  });

  it('a state of a source the kit does not draw is not a kit source', () => {
    const odd = (
      source: Omit<LogSessionSource, 'state'> & { readonly state: 'hibernating' },
      // @ts-expect-error `hibernating` is not one of the states a feed says of a source
    ): LogFeedSource => source;
    expect(typeof odd).toBe('function');
  });

  it("a split of the drops that is not a count of lines is not the kit's", () => {
    const odd = (
      batch: Omit<LogSessionBatch, 'droppedBySource'> & {
        readonly droppedBySource: Readonly<Record<string, string>>;
      },
      // @ts-expect-error a count of the dropped lines of a source is a number
    ): LogFeedBatch => batch;
    expect(typeof odd).toBe('function');
  });

  it("a state of the session the kit does not know is not a feed's state", () => {
    type Odd = Omit<LogSession, 'getSnapshot'> & {
      readonly getSnapshot: () => {
        readonly state: 'idle';
        readonly paused: boolean;
        readonly cause: undefined;
      };
    };
    // @ts-expect-error `idle` is not one of `starting`, `streaming`, `paused`, `ended`, `failed`
    const odd = (session: Odd): LogFeed => session;
    expect(typeof odd).toBe('function');
  });

  it("a stall that does not say how many sources failed, and a cause that names a stage of the sources, are not the runtime's", () => {
    // @ts-expect-error the view says how many sources failed: a count is not optional
    const noCount = (stall: Omit<LogSessionStalled, 'failed'>): LogSessionStalled => stall;
    // @ts-expect-error a failure of the sources is a stall, and a cause is the failure of the session
    const sourceStage = (stage: 'source'): LogSessionCause['stage'] => stage;
    expect([typeof noCount, typeof sourceStage]).toEqual(['function', 'function']);
  });
});
