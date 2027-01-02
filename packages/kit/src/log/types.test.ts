// What a feed may say of a set of sources (LOGS-MS 4.1): every member is optional, so a feed written before them is still a feed. The proof is the compiler's (`tsc`, the kit's `typecheck`): vitest does not
// check types, so the bodies only name what the compiler checked.
import { describe, expect, expectTypeOf, it } from 'vitest';
import type { LogFeedLine, LogFeedSnapshot, LogFeedSource } from './types';

describe('a source a feed lists', () => {
  it('may say what it is doing, why, what it is labelled with and where its replay stands, and none of it is required', () => {
    const bare: LogFeedSource = { id: 'a' };
    const full: LogFeedSource = {
      id: 'a',
      label: 'app',
      state: 'waiting',
      message: 'limit 20 reached',
      labels: { group: 'orders', part: 'app' },
      replay: 'replaying',
    };
    expectTypeOf<LogFeedSource['state']>().toEqualTypeOf<
      | 'available'
      | 'waiting'
      | 'pending'
      | 'connecting'
      | 'streaming'
      | 'reconnecting'
      | 'ended'
      | 'failed'
      | 'removed'
      | undefined
    >();
    expectTypeOf<LogFeedSource['replay']>().toEqualTypeOf<
      'replaying' | 'live' | 'unknown' | undefined
    >();
    expectTypeOf<LogFeedSource['labels']>().toEqualTypeOf<
      Readonly<Record<string, string>> | undefined
    >();
    expectTypeOf<LogFeedSource['message']>().toEqualTypeOf<string | undefined>();
    expect([bare.state, full.state]).toEqual([undefined, 'waiting']);
  });

  it('is not a source with a state the view does not know', () => {
    // @ts-expect-error `idle` is none of the states a source has
    const odd: LogFeedSource = { id: 'a', state: 'idle' };
    expect(odd.id).toBe('a');
  });
});

describe('a line a feed gives', () => {
  it('may say where it comes from and what stands out in it, and a line that says neither is still a line', () => {
    const plain: LogFeedLine = { seq: 1, source: 'a', timestamp: '', text: 'x', level: undefined };
    const full: LogFeedLine = { ...plain, origin: 'system', spans: 'ABB', marker: true };
    expectTypeOf<LogFeedLine['origin']>().toEqualTypeOf<
      'current' | 'previous' | 'system' | undefined
    >();
    expect([plain.spans, full.spans]).toEqual([undefined, 'ABB']);
  });

  it('is not a line from an origin the view does not know', () => {
    const odd: LogFeedLine = {
      seq: 1,
      source: 'a',
      timestamp: '',
      text: 'x',
      level: undefined,
      // @ts-expect-error `elsewhere` is none of `current`, `previous` and `system`
      origin: 'elsewhere',
    };
    expect(odd.seq).toBe(1);
  });
});

describe('the snapshot of a feed', () => {
  it('lists sources that carry the new members as they are', () => {
    expectTypeOf<LogFeedSnapshot['sources']>().toEqualTypeOf<
      readonly LogFeedSource[] | undefined
    >();
  });
});
