// The counters of each source (LOGS-MS 4.3): held, evicted and dropped, by slot. The counts of a feed that runs for days are larger than a 32-bit integer: a source at 10,000 lines a second passes 2^31 in about
// 60 hours, and a counter that wrapped would tell a reader a negative number of lines.
import { describe, expect, it } from 'vitest';
import { SourceCounters } from './sourceCounts';

describe('the counters', () => {
  it('count past 2^31 lines without wrapping', () => {
    const counters = new SourceCounters();
    counters.drop(1, 2 ** 31, true);
    counters.drop(1, 5, true);
    expect(counters.at(1).dropped).toBe(2 ** 31 + 5);
    counters.drop(1, 2 ** 32, true);
    expect(counters.at(1).dropped).toBe(2 ** 31 + 5 + 2 ** 32);
  });

  it('keep what they count when they make room for another source: the arrays grow and nothing is lost', () => {
    const counters = new SourceCounters();
    counters.add(1);
    counters.evict(1);
    counters.drop(1, 2 ** 31, true);
    counters.add(500);
    expect(counters.at(1)).toEqual({ retained: 0, evicted: 1, dropped: 2 ** 31, exact: true });
    expect(counters.at(500)).toEqual({ retained: 1, evicted: 0, dropped: 0, exact: true });
  });

  it('say a count is an estimate from the first drop the feed did not account for until they are cleared, and rise in version with every change', () => {
    const counters = new SourceCounters();
    const start = counters.version;
    counters.drop(1, 3, true);
    expect(counters.at(1).exact).toBe(true);
    counters.drop(2, 4, false);
    expect(counters.at(1).exact).toBe(false);
    expect(counters.at(2).exact).toBe(false);
    counters.clear();
    expect(counters.at(2)).toEqual({ retained: 0, evicted: 0, dropped: 0, exact: true });
    expect(counters.version).toBe(start + 3);
  });

  it('know a source has had a line from the first it takes, though it gave every one up, until they are cleared', () => {
    const counters = new SourceCounters();
    expect(counters.seen(1)).toBe(false);
    counters.add(1);
    counters.evict(1);
    expect(counters.seen(1)).toBe(true);
    counters.clear();
    expect(counters.seen(1)).toBe(false);
  });
});
