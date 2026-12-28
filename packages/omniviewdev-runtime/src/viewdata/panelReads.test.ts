import { absent, notKnown } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import type { HostRecord } from '../resource/v2/host';
import type { LinkedV2 } from '../ui/extensions/v2';
import { linkedRead, readField } from './panelReads';

const record = (
  body: unknown,
  more: {
    readonly kind?: string;
    readonly paths?: readonly string[];
    readonly projectedFrom?: string;
    readonly covered?: readonly string[];
  } = {},
) =>
  ({
    covered: more.covered,
    record: {
      body,
      coverage: {
        kind: more.kind ?? 'complete',
        paths: more.paths ?? [],
        ...(more.projectedFrom ? { projectedFrom: more.projectedFrom } : {}),
      },
    },
  }) as unknown as HostRecord;

describe('readField', () => {
  const pool = { spec: { limits: { cpu: '100' }, empty: null } };

  it('tells the value, that there is none, and that it cannot be said', () => {
    expect(readField(record(pool), ['spec', 'limits'])).toEqual({ cpu: '100' });
    expect(
      readField(record(pool), ['spec', 'limits', 'cpu'], (value) => `${String(value)} cores`),
    ).toBe('100 cores');
    expect(readField(record(pool), ['spec', 'taints'])).toBe(absent);
    expect(readField(record(pool), ['spec', 'empty'])).toBe(absent);
    expect(readField(record(pool), ['spec', 'limits', 'cpu'], () => undefined)).toBe(notKnown);
    expect(readField(record(pool), ['spec', 'constructor'])).toBe(absent);
    expect(readField(undefined, ['spec'])).toBe(notKnown);
  });

  it('says not known of what was held back, cut or not read whole, and of a whole it cannot vouch for', () => {
    for (const more of [
      { covered: ['/spec/limits'] },
      { covered: ['/spec/limits/cpu'] },
      { covered: ['/spec'] },
      { kind: 'partial', paths: ['/spec/limits'] },
    ]) {
      expect(readField(record(pool, more), ['spec', 'limits'])).toBe(notKnown);
    }

    // A record that was not read whole lacks nothing for sure.
    expect(
      readField(record(pool, { kind: 'partial', paths: ['/status'] }), ['spec', 'taints']),
    ).toBe(notKnown);
    expect(readField(record(pool, { projectedFrom: 'complete' }), ['spec', 'taints'])).toBe(
      notKnown,
    );
    expect(
      readField(record(pool, { kind: 'partial', paths: ['/status'] }), ['spec', 'limits', 'cpu']),
    ).toBe('100');
  });
});

describe('linkedRead', () => {
  const row = (type: string, name: string) => ({ type, name, handle: name });
  const ready = (more: object = {}) =>
    ({
      state: 'ready',
      rows: [row('claims', 'one'), row('nodes', 'two')],
      coverage: { partial: false },
      truncated: false,
      ...more,
    }) as unknown as LinkedV2;

  it('is the rows of one type, and says what was not read and what is not shared', () => {
    expect(linkedRead(ready(), 'claims')).toEqual({
      data: [row('claims', 'one')],
      state: { phase: 'ready', freshness: 'live', coverage: 'complete' },
    });
    expect(
      linkedRead(ready({ coverage: { partial: true }, truncated: true }), { type: 'pods' }),
    ).toEqual({
      data: [],
      state: { phase: 'ready', freshness: 'live', coverage: 'partial', truncated: 'rows' },
    });
    expect(linkedRead(ready({ notLent: ['claims'] }), 'claims').state).toMatchObject({
      phase: 'denied',
      error: { reason: 'not_lent' },
    });
    expect(linkedRead({ state: 'loading' }, 'claims')).toEqual({
      data: undefined,
      state: { phase: 'loading' },
    });
    expect(linkedRead({ state: 'not-recorded' }, 'claims').state.phase).toBe('unavailable');
    expect(linkedRead({ state: 'failed' }, 'claims').state.phase).toBe('unavailable');
    // The host refused the links to this window: not a failure, and not what was not shared with the plugin.
    expect(linkedRead({ state: 'unavailable' }, 'claims').state).toMatchObject({
      phase: 'denied',
      error: { code: 'FORBIDDEN' },
    });
  });
});
