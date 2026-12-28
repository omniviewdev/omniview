import { describe, expect, it } from 'vitest';
import type { ListFilterSource, ListSource, ListSummaryV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { filterListSummaryCoverage, hasSummary, listSummaryCoverage } from './summaryCoverage';

const refresh = async () => undefined;
const source = (over: Partial<ListSource<number>> = {}): ListSource<number> => ({
  state: { kind: 'ready' },
  rows: [1, 2, 3],
  complete: true,
  refreshing: false,
  refresh,
  ...over,
});
const filtered = (
  filtering: Partial<ListFilterSource<number>['filtering']> = {},
  rows: readonly number[] = [1, 2, 3],
): ListFilterSource<number> => ({
  ...source({ rows }),
  filtering: {
    contextKey: 'north',
    received: 'snapshot',
    enumeration: 'exhausted',
    access: 'readable',
    ...filtering,
  },
});

describe("listSummaryCoverage: when a list's summary is drawn, and of what", () => {
  it('is of every row once the set is whole, and of the rows loaded so far while it is arriving', () => {
    expect(listSummaryCoverage(source())).toBe('all');
    expect(listSummaryCoverage(source({ complete: false }))).toBe('loaded');
    expect(listSummaryCoverage(source({ complete: false, state: { kind: 'loading' } }))).toBe(
      'loaded',
    );
  });

  it('is not drawn while nothing is loaded, nor for a failure that left no rows: its figures would be zeros nobody read', () => {
    expect(
      listSummaryCoverage(source({ rows: [], complete: false, state: { kind: 'loading' } })),
    ).toBe('hidden');
    expect(
      listSummaryCoverage(
        source({ rows: [], complete: false, state: { kind: 'failed', message: 'no answer' } }),
      ),
    ).toBe('hidden');
    expect(
      listSummaryCoverage(source({ rows: [], complete: true, state: { kind: 'failed' } })),
    ).toBe('hidden');
  });

  it('is drawn for a whole set that holds nothing: its zeros were read', () => {
    expect(listSummaryCoverage(source({ rows: [] }))).toBe('all');
  });

  it('keeps the rows a failure came after, as the list does, and says they are the ones loaded so far', () => {
    expect(
      listSummaryCoverage(
        source({ complete: false, state: { kind: 'failed', message: 'no answer' } }),
      ),
    ).toBe('loaded');
  });
});

describe('filterListSummaryCoverage: a structured list draws figures only from readable rows', () => {
  it('is of every row once the enumeration is exhausted, and of the rows loaded so far until then', () => {
    expect(filterListSummaryCoverage(filtered())).toBe('all');
    expect(filterListSummaryCoverage(filtered({ received: 'page', enumeration: 'partial' }))).toBe(
      'loaded',
    );
    expect(filterListSummaryCoverage(filtered({ enumeration: 'unknown' }))).toBe('loaded');
    expect(filterListSummaryCoverage(filtered({}, []))).toBe('all');
  });

  it('is not drawn from rows that nothing vouches for, from rows it withholds, from nothing received, or while nothing is loaded', () => {
    expect(filterListSummaryCoverage(filtered({ access: 'stale' }))).toBe('hidden');
    expect(filterListSummaryCoverage(filtered({ access: 'denied' }))).toBe('hidden');
    expect(filterListSummaryCoverage(filtered({ access: 'unavailable' }))).toBe('hidden');
    expect(filterListSummaryCoverage(filtered({ received: 'none' }, []))).toBe('hidden');
    expect(
      filterListSummaryCoverage(filtered({ received: 'page', enumeration: 'partial' }, [])),
    ).toBe('hidden');
  });
});

describe('hasSummary: a summary with nothing to draw is not drawn', () => {
  it('is false for no summary, no values and no parts', () => {
    for (const summary of [
      undefined,
      {},
      { stats: [] },
      { bar: { label: 'Mix', parts: [] } },
      { stats: [], bar: { label: 'Mix', parts: [] } },
    ]) {
      expect(hasSummary(summary), JSON.stringify(summary)).toBe(false);
    }
  });

  it('is true for one value or one part', () => {
    expect(hasSummary({ stats: [{ label: 'Bays', value: 2 }] })).toBe(true);
    expect(
      hasSummary({ bar: { label: 'Mix', parts: [{ label: 'north', value: 1, tone: 'blue' }] } }),
    ).toBe(true);
  });

  it('does not throw for a summary that is not what its type says: one that is no summary is not drawn, and one whose values or parts are not lists is, so that it says it failed', () => {
    for (const value of [null, 7, 'stats', true]) {
      expect(hasSummary(value as unknown as ListSummaryV1), String(value)).toBe(false);
    }

    for (const broken of [
      { stats: { length: 1 } },
      { bar: null },
      { bar: { label: 'Mix' } },
      { bar: 'Mix' },
    ]) {
      expect(hasSummary(broken as unknown as ListSummaryV1), JSON.stringify(broken)).toBe(true);
    }
  });
});
