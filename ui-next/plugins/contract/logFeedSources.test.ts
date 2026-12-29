import type { LogFeed, LogFeedSource, LogFeedSourceState } from '@omniviewdev/kit';
import type {
  LogFacet,
  LogFacetValuePage,
  LogSelectionResult,
  LogSession,
  LogSessionDimension,
  LogSessionSnapshot,
  LogSessionSource,
  LogSessionStalled,
  LogSessionSummary,
  LogSessionSupportedOptions,
  LogSourcePage,
  LogSourceQuery,
  LogSourceRow,
  LogSourceSelection,
} from '@omniviewdev/runtime/ui/v2';
import { describe, expect, expectTypeOf, it } from 'vitest';
import type {
  LogFeedHandle,
  LogOpenOptions,
  LogSourceCatalog,
  LogSourceSelection as HostSelection,
  LogTarget,
} from '../../shell';
import type {
  LogFacetV1,
  LogFacetValuePageV1,
  LogFeedOptionsV1,
  LogFeedSnapshotV1,
  LogFeedSourcesV1,
  LogFeedSourceV1,
  LogFeedStalledV1,
  LogFeedSummaryV1,
  LogFeedV1,
  LogOpenOptionsV1,
  LogSelectionResultV1,
  LogSourcePageV1,
  LogSourceQueryV1,
  LogSourceRowV1,
  LogSourceSelectionV1,
  LogTargetV1,
} from '@omniviewdev/runtime/ui/pages/v1';

// LOGS-MS S4b: the contract's feed says what a feed of a SET of sources says (the state of each source, the counts, the dimensions, why nothing streams, how the session ended) and has the calls that page its
// catalog and change its selection, and a target opens with the options the host reopens it with. Every member is new and optional, so a plugin written before them is still a plugin. Like `logFeed.test.ts`, what this
// file proves is TYPES, and the proof is the compiler's: `tsc -p tsconfig.test.json` fails on any line below when the runtime's session stops being the contract's feed, when the contract and the host's own types come
// apart, or when a plugin written before the members stops type-checking. Vitest does not typecheck, so the runtime half of each test only names what the compiler checked; the controls at the end show the check can fail.

describe("the runtime's session is the widened contract's feed", () => {
  it('is a `LogFeedV1` with the catalog calls, as it is: a plugin hands over what `openLogSession` returns', () => {
    expectTypeOf<LogSession>().toExtend<LogFeedV1>();
    expectTypeOf<LogSession['sources']>().toExtend<LogFeedSourcesV1>();
    expectTypeOf<LogFeedV1['sources']>().toEqualTypeOf<LogFeedSourcesV1 | undefined>();
    const feed = (session: LogSession): LogFeedV1 => session;
    expect(typeof feed).toBe('function');
  });

  it("says what the contract's snapshot reads: the dimensions, the counts, what the resource supports, why nothing streams and how it ended", () => {
    expectTypeOf<LogSessionSnapshot>().toExtend<LogFeedSnapshotV1>();
    expectTypeOf<LogSessionSnapshot['dimensions']>().toExtend<
      readonly LogSessionDimension[] | undefined
    >();
    expectTypeOf<LogSessionSummary>().toExtend<LogFeedSummaryV1>();
    expectTypeOf<LogSessionSupportedOptions>().toExtend<LogFeedOptionsV1>();
    expectTypeOf<LogSessionStalled>().toExtend<LogFeedStalledV1>();
    expectTypeOf<LogSessionSnapshot['endMessage']>().toExtend<string | undefined>();
    const summary = (given: LogSessionSummary): LogFeedSummaryV1 => given;
    expect(typeof summary).toBe('function');
  });

  it('lists sources with what the host draws of them: their state and the words behind it, whether the selection takes them, whether it names them', () => {
    expectTypeOf<LogSessionSource>().toExtend<LogFeedSourceV1>();
    expectTypeOf<LogSessionSource>().toExtend<LogFeedSource>();
    expectTypeOf<LogFeedSourceV1['state']>().toEqualTypeOf<LogFeedSourceState | undefined>();
    expectTypeOf<LogFeedSourceV1['selected']>().toEqualTypeOf<boolean | undefined>();
    expectTypeOf<LogFeedSourceV1['pinned']>().toEqualTypeOf<boolean | undefined>();
    expectTypeOf<LogFeedSourceV1['waitingReason']>().toEqualTypeOf<string | undefined>();
    expectTypeOf<LogFeedSourceV1['code']>().toEqualTypeOf<string | undefined>();
    expectTypeOf<LogFeedSourceV1['label']>().toEqualTypeOf<string | undefined>();
    expectTypeOf<LogFeedSourceV1['message']>().toEqualTypeOf<string | undefined>();
    const source = (given: LogSessionSource): LogFeedSourceV1 => given;
    expect(typeof source).toBe('function');
  });

  it('answers the catalog calls in the shapes the contract has for them: a page of rows with facets, a page of values of a dimension, and what a new selection did', () => {
    expectTypeOf<LogSourceQueryV1>().toExtend<LogSourceQuery>();
    expectTypeOf<LogSourcePage>().toExtend<LogSourcePageV1>();
    expectTypeOf<LogSourceRow>().toExtend<LogSourceRowV1>();
    expectTypeOf<LogFacet>().toExtend<LogFacetV1>();
    expectTypeOf<LogFacetValuePage>().toExtend<LogFacetValuePageV1>();
    expectTypeOf<LogSelectionResult>().toExtend<LogSelectionResultV1>();
    expectTypeOf<LogSourceSelectionV1>().toExtend<LogSourceSelection>();
    expectTypeOf<LogSourceSelection>().toExtend<LogSourceSelectionV1>();
    expectTypeOf<LogFeedSourcesV1['list']>().parameter(2).toEqualTypeOf<AbortSignal | undefined>();
    expectTypeOf<LogFeedSourcesV1['facetValues']>()
      .parameter(3)
      .toEqualTypeOf<AbortSignal | undefined>();
    expectTypeOf<
      LogFeedSourcesV1['select']
    >().returns.resolves.toEqualTypeOf<LogSelectionResultV1>();
    expectTypeOf<LogSourceRowV1['kind']>().toEqualTypeOf<string | undefined>();
    expectTypeOf<LogSourcePageV1['revision']>().toEqualTypeOf<number | undefined>();
    const selection = (given: LogSourceSelection): LogSourceSelectionV1 => given;
    expect(typeof selection).toBe('function');
  });

  it('is satisfied by a page that says no revision and rows that name no kind, which the host reads neither of: a plugin that writes its own feed need not invent them', () => {
    type Bare = Omit<LogSourcePageV1, 'revision' | 'sources'> & {
      readonly sources: ReadonlyArray<Omit<LogSourceRowV1, 'kind'>>;
    };
    expectTypeOf<Bare>().toExtend<LogSourcePageV1>();
    const page = (bare: Bare): LogSourcePageV1 => bare;
    expect(typeof page).toBe('function');
  });
});

describe("the feed written before the members is still the contract's feed", () => {
  it('is a `LogFeedV1` with no catalog calls: the host gives its sources the view-only filter', () => {
    expectTypeOf<Omit<LogSession, 'sources'>>().toExtend<LogFeedV1>();
    const feed = (given: Omit<LogSession, 'sources'>): LogFeedV1 => given;
    expect(typeof feed).toBe('function');
  });

  it('is a feed with none of the new members at all: a feed that lists no source, says no count and has no calls is a `LogFeedV1` as it was', () => {
    type Plain = Pick<
      LogFeed,
      'subscribe' | 'read' | 'stats' | 'pause' | 'resume' | 'getSnapshot'
    > & { readonly close: () => void };
    expectTypeOf<Plain>().toExtend<LogFeedV1>();
    const feed = (plain: Plain): LogFeedV1 => plain;
    expect(typeof feed).toBe('function');
  });
});

describe('a target opens with the options the host reopens it with', () => {
  it('takes an optional argument: the selection and the limit the session had, and the time to start from and whether to read the previous instance', () => {
    expectTypeOf<LogTargetV1['open']>().parameters.toEqualTypeOf<
      [options?: LogOpenOptionsV1 | undefined]
    >();
    expectTypeOf<LogTargetV1['open']>().returns.toEqualTypeOf<LogFeedV1>();
    expectTypeOf<LogOpenOptionsV1['selection']>().toEqualTypeOf<LogSourceSelectionV1 | undefined>();
    expectTypeOf<LogOpenOptionsV1['limit']>().toEqualTypeOf<number | undefined>();
    expectTypeOf<LogOpenOptionsV1['since']>().toEqualTypeOf<Date | undefined>();
    expectTypeOf<LogOpenOptionsV1['previous']>().toEqualTypeOf<boolean | undefined>();
    const options: LogOpenOptionsV1 = {
      selection: { rules: [{ defaultsOnly: true }], include: [], exclude: ['a'] },
      limit: 40,
      since: new Date(0),
      previous: true,
    };
    expect(options.limit).toBe(40);
  });

  it('is still written as a function with no parameter by a plugin that wrote it before: it is a `LogTargetV1`', () => {
    type Older = Omit<LogTargetV1, 'open'> & { readonly open: () => LogFeedV1 };
    expectTypeOf<Older>().toExtend<LogTargetV1>();
    const target = (older: Older): LogTargetV1 => older;
    expect(typeof target).toBe('function');
  });
});

describe("the contract and the host's own types say the same", () => {
  // The shell never imports the contract (the contract imports the shell), so the host's descriptor and feed are written again in its terms. The host takes what the plugin hands over, as it is.
  it("takes a plugin's feed as the feed of a session, and a plugin's target as its own", () => {
    expectTypeOf<LogFeedV1>().toExtend<LogFeedHandle>();
    expectTypeOf<LogFeedSourcesV1>().toExtend<LogSourceCatalog>();
    expectTypeOf<LogSourceCatalog>().toExtend<LogFeedSourcesV1>();
    expectTypeOf<LogSourceSelectionV1>().toExtend<HostSelection>();
    expectTypeOf<HostSelection>().toExtend<LogSourceSelectionV1>();
    expectTypeOf<LogOpenOptionsV1>().toExtend<LogOpenOptions>();
    expectTypeOf<LogOpenOptions>().toExtend<LogOpenOptionsV1>();
    expectTypeOf<LogTargetV1['open']>().toExtend<LogTarget['open']>();
    const feed = (given: LogFeedV1): LogFeedHandle => given;
    expect(typeof feed).toBe('function');
  });
});

describe('the checks above can fail', () => {
  it('a session whose selection cannot be changed has no catalog the contract knows', () => {
    // @ts-expect-error the catalog's calls are three, and `select` is the one that changes which sources stream
    const noSelect = (sources: Omit<LogFeedSourcesV1, 'select'>): LogFeedSourcesV1 => sources;
    // @ts-expect-error a page of the catalog is asked for by a cursor and answered with the next
    const noList = (sources: Omit<LogFeedSourcesV1, 'list'>): LogFeedSourcesV1 => sources;
    expect([typeof noSelect, typeof noList]).toEqual(['function', 'function']);
  });

  it('counts with no number of the sources that stream, or with no limit, are not a summary', () => {
    // @ts-expect-error a summary says how many sources stream, and a count the plugin does not know is left out and never 0, but this one is not optional
    const noStreaming = (summary: Omit<LogFeedSummaryV1, 'streaming'>): LogFeedSummaryV1 => summary;
    const noLimit = (summary: Omit<LogFeedSummaryV1, 'limit' | 'ceiling'>): LogFeedSummaryV1 =>
      // @ts-expect-error the limit and its ceiling bound the field that changes it
      summary;
    // @ts-expect-error the revision is what a page of the catalog and a selection are told apart by
    const noRevision = (summary: Omit<LogFeedSummaryV1, 'revision'>): LogFeedSummaryV1 => summary;
    expect([typeof noStreaming, typeof noLimit, typeof noRevision]).toEqual([
      'function',
      'function',
      'function',
    ]);
  });

  it("a state of a source the kit does not draw, and a start time that is not a time, are not the contract's", () => {
    const odd = (
      source: Omit<LogFeedSourceV1, 'state'> & { readonly state: 'hibernating' },
      // @ts-expect-error `hibernating` is not one of the states a feed says of a source
    ): LogFeedSourceV1 => source;
    const text = (
      options: Omit<LogOpenOptionsV1, 'since'> & { readonly since: string },
      // @ts-expect-error a start time is a time, not text
    ): LogOpenOptionsV1 => options;
    expect([typeof odd, typeof text]).toEqual(['function', 'function']);
  });

  it("a page that says its revision as text, a row that names its kind with a number, and a rule that is not a rule, are not the contract's", () => {
    const text = (
      page: Omit<LogSourcePageV1, 'revision'> & { readonly revision: string },
      // @ts-expect-error a page's revision, when it has one, is the number of the catalog it was read at
    ): LogSourcePageV1 => page;
    const kind = (row: Omit<LogSourceRowV1, 'kind'> & { readonly kind: number }): LogSourceRowV1 =>
      // @ts-expect-error a row's kind, when it has one, is the word its feed names it with
      row;
    const words = (
      selection: Omit<LogSourceSelectionV1, 'rules'> & { readonly rules: readonly string[] },
      // @ts-expect-error a selection's rules are rules (a text, a filter, the default sources) and not words
    ): LogSourceSelectionV1 => selection;
    expect([typeof text, typeof kind, typeof words]).toEqual(['function', 'function', 'function']);
  });
});
