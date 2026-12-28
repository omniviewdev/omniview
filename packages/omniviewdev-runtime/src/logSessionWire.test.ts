// The wire of log contract v2 as the runtime reads and writes it: what a payload's numbers and names become, and what the window sends. Pure functions, so no transport here; `logSession.test.ts` drives them through a session.
import { describe, expect, it } from 'vitest';
import {
  endOf,
  labelsOf,
  NO_LABELS,
  parseSource,
  parseSummary,
  refOf,
  selectionWire,
  sourceIdOf,
  timestampOf,
} from './logSessionWire';

/** Epoch microseconds of a UTC time, as the host writes `ts`. */
const micros = (
  year: number,
  month: number,
  day: number,
  hour: number,
  minute: number,
  second: number,
  fraction = 0,
): number => Date.UTC(year, month - 1, day, hour, minute, second) * 1000 + fraction;

describe('timestampOf', () => {
  it('writes epoch microseconds as RFC 3339 text with the microseconds, which the kit reads', () => {
    expect(timestampOf(micros(2026, 11, 19, 10, 0, 0, 123_456))).toBe(
      '2026-11-19T10:00:00.123456Z',
    );
    expect(timestampOf(micros(2026, 11, 19, 10, 0, 1, 7))).toBe('2026-11-19T10:00:01.000007Z');
    expect(timestampOf(micros(2026, 12, 31, 23, 59, 59, 999_999))).toBe(
      '2026-12-31T23:59:59.999999Z',
    );
  });

  it('is right when the second changes and when it changes back, whatever it keeps for the second it has seen', () => {
    const first = micros(2026, 11, 19, 10, 0, 0, 5);
    const next = micros(2026, 11, 19, 10, 0, 1, 5);
    expect([
      timestampOf(first),
      timestampOf(next),
      timestampOf(first),
      timestampOf(first + 1),
    ]).toEqual([
      '2026-11-19T10:00:00.000005Z',
      '2026-11-19T10:00:01.000005Z',
      '2026-11-19T10:00:00.000005Z',
      '2026-11-19T10:00:00.000006Z',
    ]);
  });

  it('is empty for a line that has no time: 0, a number that is no time, and what is not a number', () => {
    for (const none of [
      0,
      -1,
      Number.NaN,
      Number.POSITIVE_INFINITY,
      Number.MAX_SAFE_INTEGER + 2,
      '1764000000123456',
      null,
      undefined,
      {},
    ]) {
      expect(timestampOf(none), String(none)).toBe('');
    }
  });
});

describe('labelsOf', () => {
  it('gives the one shared empty object for none, for null (a Go nil map) and for what is no record', () => {
    expect(labelsOf({})).toBe(NO_LABELS);
    expect(labelsOf(null)).toBe(NO_LABELS);
    expect(labelsOf(undefined)).toBe(NO_LABELS);
    expect(labelsOf('pod')).toBe(NO_LABELS);
    expect(Object.isFrozen(NO_LABELS)).toBe(true);
  });

  it('gives the labels it was given, frozen, so that a source and the snapshot can share them', () => {
    const labels = labelsOf({ pod: 'web-0', container: 'app' });
    expect(labels).toEqual({ pod: 'web-0', container: 'app' });
    expect(Object.isFrozen(labels)).toBe(true);
  });
});

describe('sourceIdOf and refOf', () => {
  it('name a source by its id alone for one origin, and by origin and id for several', () => {
    expect(sourceIdOf(0, 'ns/web-0/app', false)).toBe('ns/web-0/app');
    expect(sourceIdOf(0, 'ns/web-0/app', true)).toBe('0/ns/web-0/app');
    expect(sourceIdOf(2, 'a', true)).toBe('2/a');
  });

  it('read a name back the way it was made, and an id may hold slashes and digits', () => {
    expect(refOf('ns/web-0/app', false)).toEqual({ origin: 0, id: 'ns/web-0/app' });
    expect(refOf('0/1/2', false)).toEqual({ origin: 0, id: '0/1/2' });
    expect(refOf('1/ns/web-0/app', true)).toEqual({ origin: 1, id: 'ns/web-0/app' });
    expect(refOf('12/7/x', true)).toEqual({ origin: 12, id: '7/x' });
  });

  it('refuse a name of several origins that does not begin with its origin', () => {
    for (const bad of ['ns/web-0/app', '/app', 'x/1', '-1/app', '1.5/app', '1']) {
      expect(() => refOf(bad, true), bad).toThrow(TypeError);
    }
  });
});

describe('parseSource', () => {
  const info = (over: Record<string, unknown> = {}): Record<string, unknown> => ({
    origin: 0,
    id: 'ns/web-0/app',
    kind: 'container',
    label: 'web-0 · app',
    labels: { pod: 'web-0', container: 'app' },
    default: true,
    state: 'streaming',
    selected: true,
    pinned: false,
    ...over,
  });

  it('reads a source the way the host writes it', () => {
    expect(parseSource(info(), false)).toEqual({
      id: 'ns/web-0/app',
      origin: 0,
      plain: 'ns/web-0/app',
      kind: 'container',
      default: true,
      label: 'web-0 · app',
      labels: { pod: 'web-0', container: 'app' },
      state: 'streaming',
      message: undefined,
      code: undefined,
      waitingReason: undefined,
      selected: true,
      pinned: false,
    });
  });

  it('names it by origin and id when the session has several origins, and keeps the id the plugin gave', () => {
    expect(parseSource(info({ origin: 1 }), true)).toMatchObject({
      id: '1/ns/web-0/app',
      origin: 1,
      plain: 'ns/web-0/app',
    });
  });

  it("takes the failure's words for a failed source and the plugin's own for an ended one", () => {
    expect(
      parseSource(
        info({
          state: 'failed',
          failure_code: 'FORBIDDEN',
          failure_message: 'pods/log is forbidden',
          ended_message: 'x',
        }),
        false,
      ),
    ).toMatchObject({ state: 'failed', code: 'FORBIDDEN', message: 'pods/log is forbidden' });
    expect(
      parseSource(info({ state: 'ended', ended_message: 'No previous instance' }), false),
    ).toMatchObject({ state: 'ended', message: 'No previous instance', code: undefined });
    expect(
      parseSource(info({ state: 'reconnecting', failure_message: 'connection reset' }), false),
    ).toMatchObject({ message: 'connection reset' });
  });

  it('says why a waiting source waits, when it is a reason it knows', () => {
    expect(parseSource(info({ state: 'waiting', waiting_reason: 'limit' }), false)).toMatchObject({
      state: 'waiting',
      waitingReason: 'limit',
    });
    expect(parseSource(info({ state: 'waiting', waiting_reason: 'breaker' }), false)).toMatchObject(
      { waitingReason: 'breaker' },
    );
    expect(parseSource(info({ state: 'waiting', waiting_reason: 'quota' }), false)).toMatchObject({
      state: 'waiting',
      waitingReason: undefined,
    });
    expect(parseSource(info({ state: 'waiting', waiting_reason: 'unknown' }), false)).toMatchObject(
      { waitingReason: undefined },
    );
  });

  it('names a source with no label by its id, and one with no labels (a Go nil map arrives as null) by none', () => {
    expect(parseSource(info({ label: '', labels: null }), false)).toMatchObject({
      label: 'ns/web-0/app',
      labels: NO_LABELS,
    });
    expect(parseSource(info({ label: '', labels: undefined }), true)).toMatchObject({
      label: '0/ns/web-0/app',
      labels: NO_LABELS,
    });
  });

  it('takes a flag that is absent for false', () => {
    const bare = info();
    delete bare.selected;
    delete bare.pinned;
    delete bare.default;
    expect(parseSource(bare, false)).toMatchObject({
      selected: false,
      pinned: false,
      default: false,
    });
  });

  it('is nothing for a state it does not know (the host\'s "unknown" is one), for a source with no id, and for what is no record', () => {
    expect(parseSource(info({ state: 'unknown' }), false)).toBeUndefined();
    expect(parseSource(info({ state: 'hibernating' }), false)).toBeUndefined();
    expect(parseSource(info({ state: undefined }), false)).toBeUndefined();
    expect(parseSource(info({ id: undefined }), false)).toBeUndefined();
    expect(parseSource(info({ id: 7 }), false)).toBeUndefined();
    expect(parseSource(null, false)).toBeUndefined();
    expect(parseSource('web-0', false)).toBeUndefined();
  });

  it('knows all nine states', () => {
    for (const state of [
      'available',
      'waiting',
      'pending',
      'connecting',
      'streaming',
      'reconnecting',
      'ended',
      'failed',
      'removed',
    ]) {
      expect(parseSource(info({ state }), false)?.state, state).toBe(state);
    }
  });
});

describe('parseSummary', () => {
  it('reads the counts of a session the way the host writes them', () => {
    expect(
      parseSummary({
        total: 340,
        selected: 20,
        streaming: 18,
        waiting: 2,
        pending: 0,
        failed: 1,
        failure_class: 'FORBIDDEN',
        limit: 20,
        ceiling: 100,
        revision: 4,
        catalog_stopped: true,
      }),
    ).toEqual({
      total: 340,
      selected: 20,
      streaming: 18,
      waiting: 2,
      pending: 0,
      failed: 1,
      failureClass: 'FORBIDDEN',
      limit: 20,
      ceiling: 100,
      revision: 4,
      catalogStopped: true,
    });
  });

  it('leaves a count the plugin does not know absent, never zero, and a failure class that is absent empty', () => {
    const summary = parseSummary({ streaming: 0, limit: 20, ceiling: 100, revision: 1 });
    expect(summary).toEqual({
      streaming: 0,
      failureClass: '',
      limit: 20,
      ceiling: 100,
      revision: 1,
      catalogStopped: false,
    });
    expect(summary?.total).toBeUndefined();
    expect(summary?.selected).toBeUndefined();
    expect(summary?.waiting).toBeUndefined();
    expect(
      parseSummary({
        total: null,
        selected: null,
        waiting: null,
        pending: null,
        failed: null,
        streaming: 3,
        limit: 1,
        ceiling: 1,
        revision: 1,
      })?.total,
    ).toBeUndefined();
  });

  it('is nothing for what is no record', () => {
    expect(parseSummary(null)).toBeUndefined();
    expect(parseSummary('4')).toBeUndefined();
    expect(parseSummary(undefined)).toBeUndefined();
  });
});

describe('endOf', () => {
  it.each([
    ['closed', undefined],
    ['completed', undefined],
    ['unknown', undefined],
    ['a cause of a later host', undefined],
    [undefined, undefined],
  ])('is an end, with no cause to show and no words, for %s', (cause, message) => {
    expect(endOf(cause, message)).toEqual({ state: 'ended', cause: undefined, message: undefined });
  });

  it('keeps the words an end carried, whatever its cause, and none for words that are empty or are no text', () => {
    expect(
      endOf('completed', '3 sources were not read: 3 in a row failed with FORBIDDEN.'),
    ).toEqual({
      state: 'ended',
      cause: undefined,
      message: '3 sources were not read: 3 in a row failed with FORBIDDEN.',
    });
    expect(endOf('closed', 'the plugin closed it')).toMatchObject({
      state: 'ended',
      message: 'the plugin closed it',
    });
    expect(endOf('a cause of a later host', 'its words')).toMatchObject({
      state: 'ended',
      message: 'its words',
    });
    expect(endOf('completed', '').message).toBeUndefined();
    expect(endOf('completed', 7).message).toBeUndefined();
    expect(endOf('failed', null).message).toBeUndefined();
  });

  it("is a failure of the session, in the host's words, for the cause the plugin gave", () => {
    expect(endOf('failed', 'the plugin crashed')).toEqual({
      state: 'failed',
      cause: { stage: 'session', message: 'the plugin crashed' },
      message: 'the plugin crashed',
    });
    expect(endOf('failed', '')).toEqual({
      state: 'failed',
      cause: { stage: 'session', message: 'The log session failed.' },
      message: undefined,
    });
  });

  it('is a failure when the plugin stopped or the connection to it was lost, which the plugin could not say itself', () => {
    expect(endOf('plugin-stopped', 'The plugin stopped.')).toEqual({
      state: 'failed',
      cause: { stage: 'session', message: 'The plugin stopped.' },
      message: 'The plugin stopped.',
    });
    expect(endOf('connection-lost', 'The connection to the plugin was lost.')).toEqual({
      state: 'failed',
      cause: { stage: 'session', message: 'The connection to the plugin was lost.' },
      message: 'The connection to the plugin was lost.',
    });
    expect(endOf('plugin-stopped', undefined).cause?.message).toBe('The plugin stopped.');
    expect(endOf('connection-lost', undefined).cause?.message).toBe(
      'The connection to the plugin was lost.',
    );
    expect(endOf('plugin-stopped', undefined).message).toBeUndefined();
  });
});

describe('selectionWire', () => {
  it('writes a selection the way the host reads it: names of keys in snake case, every part present, a source named by its reference', () => {
    expect(
      selectionWire(
        {
          rules: [
            { defaultsOnly: true },
            {
              text: 'api',
              where: [
                { key: 'pod', values: ['a', 'b'], not: true },
                { key: 'node', values: ['n1'] },
              ],
            },
          ],
          include: ['ns/web-0/app'],
          exclude: ['ns/web-1/app'],
        },
        false,
      ),
    ).toEqual({
      rules: [
        { defaults_only: true, text: '', where: [] },
        {
          defaults_only: false,
          text: 'api',
          where: [
            { key: 'pod', values: ['a', 'b'], not: true },
            { key: 'node', values: ['n1'], not: false },
          ],
        },
      ],
      include: [{ origin: 0, id: 'ns/web-0/app' }],
      exclude: [{ origin: 0, id: 'ns/web-1/app' }],
    });
  });

  it('writes a selection with nothing in it as one that selects nothing', () => {
    expect(selectionWire({ rules: [], include: [], exclude: [] }, false)).toEqual({
      rules: [],
      include: [],
      exclude: [],
    });
  });

  it('reads the origin of a source of several origins from its name', () => {
    expect(selectionWire({ rules: [], include: ['0/a', '1/a'], exclude: ['1/b/c'] }, true)).toEqual(
      {
        rules: [],
        include: [
          { origin: 0, id: 'a' },
          { origin: 1, id: 'a' },
        ],
        exclude: [{ origin: 1, id: 'b/c' }],
      },
    );
    expect(() => selectionWire({ rules: [], include: ['a'], exclude: [] }, true)).toThrow(
      TypeError,
    );
  });

  it('copies the values of a filter, so that what the caller keeps changing does not change what was sent', () => {
    const values = ['a'];
    const wire = selectionWire(
      { rules: [{ where: [{ key: 'pod', values }] }], include: [], exclude: [] },
      false,
    );
    values.push('b');
    expect(wire.rules[0]?.where[0]?.values).toEqual(['a']);
  });
});
