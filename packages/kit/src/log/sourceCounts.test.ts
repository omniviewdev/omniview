// The counters of each source (LOGS-MS 4.3): held, evicted and dropped, by slot. The counts of a feed that runs for days are larger than a 32-bit integer: a source at 10,000 lines a second passes 2^31 in about
// 60 hours, and a counter that wrapped would tell a reader a negative number of lines.
import { describe, expect, it } from 'vitest';
import { SourceCounters } from './sourceCounts';

describe('the counters', () => {
  it('count past 2^31 lines without wrapping', () => {
    const counters = new SourceCounters();
    counters.drop(1, 2 ** 31);
    counters.drop(1, 5);
    expect(counters.at(1).dropped).toBe(2 ** 31 + 5);
    counters.drop(1, 2 ** 32);
    expect(counters.at(1).dropped).toBe(2 ** 31 + 5 + 2 ** 32);
  });

  it('keep what they count when they make room for another source: the arrays grow and nothing is lost', () => {
    const counters = new SourceCounters();
    counters.add(1);
    counters.evict(1);
    counters.drop(1, 2 ** 31);
    counters.add(500);
    expect(counters.at(1)).toEqual({ retained: 0, evicted: 1, dropped: 2 ** 31 });
    expect(counters.at(500)).toEqual({ retained: 1, evicted: 0, dropped: 0 });
  });

  it('forget everything when they are cleared, and rise in version with every change', () => {
    const counters = new SourceCounters();
    const start = counters.version;
    counters.drop(1, 3);
    counters.drop(2, 4);
    counters.clear();
    expect(counters.at(2)).toEqual({ retained: 0, evicted: 0, dropped: 0 });
    expect(counters.version).toBe(start + 3);
  });
});
