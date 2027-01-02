// The entry the view keeps for a line of a feed: made once at ingest from what the feed says of it, so nothing after it reads a line again (HLT-5).
import { describe, expect, it } from 'vitest';
import { makeLineEntry } from './entry';
import type { LogFeedLine } from './types';

const line: LogFeedLine = {
  seq: 7,
  source: 'source-a/app',
  timestamp: '2024-01-15T10:30:00.123Z',
  text: 'ERROR hello world',
  level: undefined,
};

describe('makeLineEntry', () => {
  it('numbers the entry and keeps what the feed says, and makes up nothing that it does not', () => {
    expect(makeLineEntry(line, 42)).toEqual({ kind: 'line', n: 42, ...line });
    expect(makeLineEntry({ ...line, level: 'warn', spans: 'AFI', atUs: 5 }, 1, 3)).toMatchObject({
      level: 'warn',
      spans: 'AFI',
      atUs: 5,
      sourceIndex: 3,
    });
  });

  it("says a line of the log engine's own words apart from a source's", () => {
    expect(makeLineEntry({ ...line, origin: 'system' }, 1).system).toBe(true);
    expect(makeLineEntry({ ...line, origin: 'previous' }, 1).system).toBeUndefined();
    expect(makeLineEntry(line, 1).system).toBeUndefined();
  });
});
