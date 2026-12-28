// @vitest-environment jsdom
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { boundTo, endingWith } from '../hooks/boundPlugin';
import { resetSweep } from './ids';
import type { AdmittedSubject, SignalSubjectRequest } from './request';
import { useSignalCatalog } from './useSignalCatalog';
import { useSignalQuery, watchSignals } from './useSignalQuery';

const host = vi.hoisted(() => ({
  log: [] as string[],
  watches: [] as Array<Record<string, unknown>>,
  queries: [] as Array<Record<string, unknown>>,
  catalogs: [] as Array<Record<string, unknown>>,
  topics: new Map<string, (event: { data: string }) => void>(),
  queryAnswer: { frames: [] as unknown[], noData: [] as unknown[] },
  catalogAnswer: { signals: [] as unknown[], failures: [] as unknown[] },
  /** What the next calls of `Query`, `Catalog` and `Watch` do instead of answering as above. */
  queryCalls: [] as Array<Promise<unknown>>,
  catalogError: undefined as Error | undefined,
  watchError: undefined as Error | undefined,
  closeWait: undefined as Promise<void> | undefined,
}));

vi.mock('../eventsReconnect', () => ({ onEventsReconnect: () => () => undefined }));
vi.mock('@wailsio/runtime', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  Events: {
    On: (topic: string, handler: (event: { data: string }) => void) => {
      host.topics.set(topic, handler);
      return () => {
        host.topics.delete(topic);
      };
    },
  },
}));
vi.mock('../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service', () => ({
  Watch: async (request: string) => {
    host.watches.push(JSON.parse(request) as Record<string, unknown>);
    if (host.watchError) {
      throw host.watchError;
    }

    return { key: '' };
  },
  Query: (request: string) => {
    host.queries.push(JSON.parse(request) as Record<string, unknown>);
    return Object.assign(host.queryCalls.shift() ?? Promise.resolve(host.queryAnswer), {
      cancel: () => undefined,
    });
  },
  Catalog: (request: string) => {
    host.catalogs.push(JSON.parse(request) as Record<string, unknown>);
    return Object.assign(
      host.catalogError ? Promise.reject(host.catalogError) : Promise.resolve(host.catalogAnswer),
      { cancel: () => undefined },
    );
  },
  Open: async () => ({ key: '' }),
  Ack: async () => undefined,
  Close: async () => {
    host.log.push('close');
    await host.closeWait;
  },
  ListSessions: async () => [],
}));

const golden = (name: string) =>
  JSON.parse(
    readFileSync(
      join(
        import.meta.dirname,
        '../../../../backend/pkg/signals/desktop/testdata/frames',
        `${name}.json`,
      ),
      'utf8',
    ),
  ) as { f: Array<{ n: string; v?: unknown[] }>; m: Record<string, unknown> };
const thing = (id: string, uid: string): SignalSubjectRequest => ({
  pluginId: 'alpha',
  route: { connection: 'a' },
  reference: {
    address: {
      provider: 'alpha',
      authority: 'authority-of-a',
      type: 'things',
      scope: [{ dimension: 'area', value: 'one' }],
      id,
    },
    incarnation: uid,
  },
});
const one = thing('one', 'uid-one');
const two = thing('two', 'uid-two');

const settle = async () => {
  await act(async () => {
    for (let turn = 0; turn < 30; turn += 1) {
      await Promise.resolve();
    }
  });
};

const watchId = (at = -1) => String(host.watches.at(at)?.session);
let seq = 0;
const emit = async (body: Record<string, unknown>) => {
  host.topics.get(`signals/${watchId()}`)?.({ data: JSON.stringify({ seq: ++seq, ...body }) });
  await settle();
};
const answer = async (frames: unknown[], noData: unknown[] = []) =>
  emit({ type: 'answer', frames, noData });
const ended = async (cause: string) => emit({ type: 'event', event: { kind: 'ended', cause } });

const watched = (subjects: readonly SignalSubjectRequest[] = [one], signals = ['cpu_usage']) =>
  renderHook(() => useSignalQuery({ subjects, signals, intervalMs: 30_000 }));
const visibility = async (hidden: boolean) => {
  Object.defineProperty(document, 'visibilityState', {
    configurable: true,
    value: hidden ? 'hidden' : 'visible',
  });
  await act(async () => document.dispatchEvent(new Event('visibilitychange')));
  await settle();
};

beforeEach(() => {
  vi.useFakeTimers();
  resetSweep();
  seq = 0;
});

afterEach(async () => {
  cleanup();
  await visibility(false);
  vi.useRealTimers();
  host.log.length = 0;
  host.watches.length = 0;
  host.queries.length = 0;
  host.catalogs.length = 0;
  host.topics.clear();
  host.queryAnswer = { frames: [], noData: [] };
  host.queryCalls.length = 0;
  host.catalogError = undefined;
  host.watchError = undefined;
  host.closeWait = undefined;
});

/** The host's error envelope, as a bound call rejects with it. */
const failure = (code: string) =>
  new Error(
    JSON.stringify({
      type: 'omniview:resource/refused',
      title: 'Refused',
      status: 400,
      detail: 'refused',
      code,
    }),
  );
/** A frame of two series of one subject, the second of them cut. */
const twoSeries = (labels: readonly string[], cut: string) =>
  labels.map((label) => {
    const frame = golden('series-grid') as {
      f: Array<{ n: string; l?: string[][] }>;
      m: Record<string, unknown>;
    };
    frame.f[1]!.l = [['zone', label]];
    frame.m.truncated = label === cut ? { truncated: true, causes: ['rows'] } : undefined;
    return frame;
  });

/** What the window's store of last values listens to while it holds any. */
const STORE_TOPICS = [
  'connection/status',
  'plugin/state_change',
  'plugin/crash',
  'alpha/connection/sync',
];
/** Every subscription but the store's. */
const openTopics = () => [...host.topics.keys()].filter((topic) => !STORE_TOPICS.includes(topic));

describe('what a result keeps and says', () => {
  it('is cut when any of its series is', async () => {
    const view = watched();
    await settle();
    await answer(twoSeries(['a', 'b'], 'b'));

    expect(view.result.current.resultOf(one, 'cpu_usage')).toMatchObject({ truncated: true });
  });

  it('keeps a series by its labels, wherever it stands', async () => {
    const view = watched();
    await settle();
    await answer(twoSeries(['a', 'b'], ''));
    const before = view.result.current.resultOf(one, 'cpu_usage')?.series ?? [];

    await answer(twoSeries(['b', 'a'], ''));

    const after = view.result.current.resultOf(one, 'cpu_usage')?.series ?? [];
    expect(after[0]).toBe(before[1]);
    expect(after[1]).toBe(before[0]);
  });

  it('tells two scopes apart whatever their texts hold, and takes a scope in one order', async () => {
    const scoped = (scope: Array<[string, string]>): SignalSubjectRequest => ({
      pluginId: 'alpha',
      route: { connection: 'a' },
      reference: {
        address: {
          provider: 'alpha',
          authority: 'b',
          type: 't',
          scope: scope.map(([dimension, value]) => ({ dimension, value })),
          id: 'i',
        },
      },
    });
    watched([
      scoped([
        ['a', 'b,c'],
        ['a,b', 'c'],
      ]),
    ]);
    watched([
      scoped([
        ['a,b', 'c'],
        ['a', 'b,c'],
      ]),
    ]);
    await settle();

    expect(host.watches).toHaveLength(1);
  });

  it('takes the incarnation for part of what was asked', async () => {
    watched([one]);
    watched([thing('one', 'uid-later')]);
    await settle();

    expect(host.watches).toHaveLength(2);
  });

  it.each([
    [
      'a text past its bound',
      { pluginId: 'alpha', route: { connection: 'c'.repeat(16 * 1024 + 1) } },
    ],
    [
      '17 entries of scope',
      {
        pluginId: 'alpha',
        route: { connection: 'a' },
        reference: {
          address: {
            provider: 'a',
            authority: 'b',
            type: 't',
            scope: Array.from({ length: 17 }, (_, at) => ({
              dimension: `d${String(at)}`,
              value: 'v',
            })),
            id: 'i',
          },
        },
      },
    ],
  ])('refuses a subject with %s', async (_, subject) => {
    const view = watched([subject]);
    await settle();

    expect(view.result.current.phase).toBe('error');
    expect(host.watches).toHaveLength(0);
  });

  it('says one error for one refused request, and nothing for a request that is not enabled', async () => {
    const subjects = Array.from({ length: 257 }, () => one);
    const view = renderHook(
      ({ enabled }) => useSignalQuery({ subjects, signals: ['load'], enabled }),
      { initialProps: { enabled: true } },
    );
    const first = view.result.current.error;
    view.rerender({ enabled: true });
    expect(view.result.current.error).toBe(first);

    view.rerender({ enabled: false });
    expect(view.result.current).toMatchObject({ phase: 'idle', error: undefined });

    const catalog = renderHook(() => useSignalCatalog({ route: { connection: 'a' } }));
    const refused = catalog.result.current.error;
    catalog.rerender();
    expect(catalog.result.current.error).toBe(refused);
  });
});

describe('a watch and a window that is hidden', () => {
  it.each(['denied', 'failed'])('is not opened again for a watch that ended %s', async (cause) => {
    const view = watched();
    await settle();
    await answer([golden('numeric')]);
    await ended(cause);

    await visibility(true);
    await visibility(false);

    expect(host.watches).toHaveLength(1);
    expect(view.result.current.phase).toBe('error');
  });

  it('is not opened again for a watch that was refused', async () => {
    host.watchError = failure('RESOURCE_LIMIT');
    watched();
    await settle();

    await visibility(true);
    await visibility(false);

    expect(host.watches).toHaveLength(1);
  });

  it('is opened again only when the host has let go of the last one, and says its values are old until an answer', async () => {
    const view = watched();
    await settle();
    await answer([golden('numeric')]);
    const release = Promise.withResolvers<void>();
    host.closeWait = release.promise;

    await visibility(true);
    expect(view.result.current).toMatchObject({ phase: 'ready', stale: true });
    await visibility(false);
    expect(host.watches).toHaveLength(1);
    release.resolve();
    await settle();

    expect(host.watches).toHaveLength(2);
    expect(view.result.current.stale).toBe(true);
    seq = 0;
    await answer([golden('numeric')]);
    expect(view.result.current.stale).toBe(false);
  });
});

describe('a window that comes back', () => {
  it('holds a watch that starts while it is hidden', async () => {
    await visibility(true);
    watched();
    await settle();
    expect(host.watches).toHaveLength(0);

    await visibility(false);

    expect(host.watches).toHaveLength(1);
  });

  it('keeps watching where the plugin is down as it comes back, having had an answer', async () => {
    const view = watched();
    await settle();
    await answer([golden('numeric')]);
    await visibility(true);
    host.watchError = failure('PROVIDER_ERROR');
    await visibility(false);

    expect(view.result.current).toMatchObject({
      phase: 'loading',
      error: { code: 'PROVIDER_ERROR' },
    });
    expect(view.result.current.resultOf(one, 'cpu_usage')).toBeUndefined();
    host.watchError = undefined;
    await act(async () => vi.advanceTimersByTimeAsync(1000));
    await settle();
    expect(host.watches).toHaveLength(3);
  });

  it('empties the values of a watch that is refused as it comes back', async () => {
    const view = watched();
    await settle();
    await answer([golden('numeric')]);
    await visibility(true);
    host.watchError = failure('UNSUPPORTED');
    await visibility(false);

    expect(view.result.current.phase).toBe('error');
    expect(view.result.current.resultOf(one, 'cpu_usage')).toBeUndefined();
  });
});

describe('what a failure leaves', () => {
  it('shows that a refresh of a failed watch works', async () => {
    host.watchError = failure('RESOURCE_LIMIT');
    const view = watched();
    await settle();
    host.watchError = undefined;

    await act(async () => view.result.current.refresh());
    await settle();

    expect(view.result.current).toMatchObject({ phase: 'loading', error: undefined });
    expect(host.watches).toHaveLength(2);
  });

  it('empties the values of a read that failed, and takes no late answer of an older one', async () => {
    const older = Promise.withResolvers<unknown>();
    const newer = Promise.withResolvers<unknown>();
    const failing = Promise.withResolvers<unknown>();
    host.queryCalls.push(older.promise, newer.promise, failing.promise);
    const view = renderHook(() => useSignalQuery({ subjects: [one], signals: ['cpu_usage'] }));
    await settle();
    await act(async () => view.result.current.refresh());
    newer.resolve({ frames: [golden('numeric')], noData: [] });
    await settle();
    older.resolve({ frames: [], noData: [] });
    await settle();
    expect(view.result.current.resultOf(one, 'cpu_usage')).toBeDefined();

    await act(async () => view.result.current.refresh());
    failing.reject(failure('UNAVAILABLE'));
    await settle();

    expect(view.result.current).toMatchObject({ phase: 'error', error: { code: 'UNAVAILABLE' } });
    expect(view.result.current.resultOf(one, 'cpu_usage')).toBeUndefined();
  });

  it('empties the values of a watch that could not be made again', async () => {
    const view = watched();
    await settle();
    await answer([golden('numeric')]);
    host.watchError = failure('UNSUPPORTED');
    await ended('restarted');
    await act(async () => vi.advanceTimersByTimeAsync(1000));
    await settle();

    expect(view.result.current.phase).toBe('error');
    expect(view.result.current.resultOf(one, 'cpu_usage')).toBeUndefined();
  });

  it('says that a catalog could not be read', async () => {
    host.catalogError = failure('UNAVAILABLE');
    const view = renderHook(() => useSignalCatalog(one));
    await settle();

    expect(view.result.current).toMatchObject({
      phase: 'error',
      error: { code: 'UNAVAILABLE' },
      signals: [],
    });
  });
});

describe('a load that has ended', () => {
  it('leaves nothing for the next load that asks the same', async () => {
    const load = new AbortController();
    const view = renderHook(() =>
      endingWith(load.signal, () =>
        useSignalQuery({ subjects: [one], signals: ['cpu_usage'], intervalMs: 30_000 }),
      ),
    );
    await settle();
    await answer([golden('numeric')]);

    // The abort and the next load's subscription come in one turn.
    let next!: ReturnType<typeof watched>;
    act(() => {
      load.abort();
      next = watched();
    });
    await settle();

    expect(next.result.current.resultOf(one, 'cpu_usage')).toBeUndefined();
    expect(host.watches).toHaveLength(2);
    view.unmount();
  });
});

describe('a load that ends as its view goes', () => {
  it('leaves nothing for the next load, without waiting a turn', async () => {
    const load = new AbortController();
    const view = renderHook(() =>
      endingWith(load.signal, () =>
        useSignalQuery({ subjects: [one], signals: ['cpu_usage'], intervalMs: 30_000 }),
      ),
    );
    await settle();
    await answer([golden('numeric')]);

    let next!: ReturnType<typeof watched>;
    act(() => {
      view.unmount();
      load.abort();
      next = watched();
    });
    await settle();

    expect(next.result.current.resultOf(one, 'cpu_usage')).toBeUndefined();
    expect(host.watches).toHaveLength(2);
  });
});

describe('the plugin a catalog and a result are of', () => {
  it('is the bound one, whatever the subject says', async () => {
    const catalog = boundTo('paged', useSignalCatalog);
    renderHook(() => catalog(one));
    const bound = boundTo('paged', useSignalQuery);
    const view = renderHook(() =>
      bound({ subjects: [one], signals: ['cpu_usage'], intervalMs: 30_000 }),
    );
    await settle();
    const frame = golden('numeric') as unknown as { m: { subjects: Array<{ pluginId: string }> } };
    frame.m.subjects.forEach((subject) => {
      subject.pluginId = 'paged';
    });
    await answer([frame]);

    expect(host.catalogs).toEqual([{ subject: { ...one, pluginId: 'paged' } }]);
    expect(view.result.current.resultOf(one, 'cpu_usage')).toBeDefined();
  });
});

describe('a claim of a catalog', () => {
  it('holds the declared members alone', async () => {
    const source = {
      pluginId: 'alpha',
      connectionId: 'a',
      providerId: 'p',
      native: false,
      datasourceUid: 'ds-1',
      datasourceKind: 'prometheus',
    };
    const claim = {
      kind: 'series',
      unit: 'cores',
      display: 'CPU',
      stream: false,
      minIntervalMs: 0,
      source,
      provider: { pluginId: 'alpha', connectionId: 'a' },
      status: 'ok',
      message: '',
      inputs: ['x'],
      dimensions: [],
      options: [],
    };
    host.catalogAnswer = {
      signals: [{ ...claim, id: 'cpu', alternatives: [claim], alternativesCut: false }],
      failures: [],
    };
    const view = renderHook(() => useSignalCatalog(one));
    await settle();

    const [signal] = view.result.current.signals;
    expect(signal).toMatchObject({ id: 'cpu', source: { providerId: 'p' } });
    expect(JSON.stringify(signal)).not.toMatch(/datasource|inputs/);
    expect(signal).not.toHaveProperty('by');
  });

  it('says whose definition it is where that is a plugin lent the type', async () => {
    const source = { pluginId: 'gamma', providerId: 'p', native: false };
    const claim = {
      kind: 'series',
      unit: 'cores',
      display: 'CPU',
      stream: false,
      minIntervalMs: 0,
      source,
      provider: { pluginId: 'alpha', connectionId: 'a' },
      status: 'ok',
      message: '',
      by: 'gamma',
      inputs: [],
      dimensions: [],
      options: [],
    };
    host.catalogAnswer = {
      signals: [{ ...claim, id: 'gamma.cpu', alternatives: [claim], alternativesCut: false }],
      failures: [],
    };
    const view = renderHook(() => useSignalCatalog(one));
    await settle();

    const [signal] = view.result.current.signals;
    expect(signal).toMatchObject({ by: 'gamma', alternatives: [{ by: 'gamma' }] });
  });
});

describe('what a query of signals reads', () => {
  it('reads a numeric answer by subject and signal, a null as a gap and the status of its row', async () => {
    const view = watched([one, two]);
    await settle();
    await answer([golden('numeric')]);

    expect(view.result.current.phase).toBe('ready');
    expect(view.result.current.resultOf(one, 'cpu_usage')).toMatchObject({
      status: 'ok',
      series: [{ unit: 'cores', values: [0], times: [1_795_000_000_000_000] }],
    });
    expect(view.result.current.resultOf(two, 'cpu_usage')).toMatchObject({
      status: 'missing',
      series: [{ values: [null] }],
    });
  });

  it('reads a series on a grid, with its labels as text', async () => {
    const view = watched();
    await settle();
    await answer([golden('series-grid')]);

    const series = view.result.current.resultOf(one, 'cpu_usage')?.series[0];
    expect(series?.values).toEqual([null, 0.125, 0.25, null, 0.5, 0.625]);
    expect(series?.times.slice(0, 2)).toEqual([1_795_000_000_000_000, 1_795_000_015_000_000]);
    expect(series?.labels).toEqual([
      ['toString', '__proto__'],
      ['zone', '<b>a</b>'],
    ]);
  });

  it('gives the reason of a pair that has no data', async () => {
    const view = watched([one], ['cpu_usage', 'load']);
    await settle();
    await answer(
      [
        {
          k: 'numeric',
          v: [1, 0],
          r: 0,
          f: [],
          m: { status: 'unsupported', message: 'the requested signal is not supported' },
        },
      ],
      [{ frame: 0, subject: 0, signal: 1 }],
    );

    expect(view.result.current.resultOf(one, 'load')).toEqual({
      status: 'unsupported',
      message: 'the requested signal is not supported',
      series: [],
      truncated: false,
    });
  });

  it('keeps the object of a series that did not change', async () => {
    const view = watched([one, two]);
    await settle();
    await answer([golden('numeric')]);
    const first = view.result.current.resultOf(one, 'cpu_usage');
    const second = view.result.current.resultOf(two, 'cpu_usage');
    const changed = golden('numeric');
    changed.f[1]!.v = [0, 7, null];

    await answer([changed]);

    expect(view.result.current.resultOf(one, 'cpu_usage')).toBe(first);
    expect(view.result.current.resultOf(two, 'cpu_usage')).not.toBe(second);
  });
});

describe('what a query of signals asks', () => {
  it('shares one watch between equal requests, and closes it with its last reader, leaving no timer', async () => {
    const first = watched();
    const second = watched();
    await settle();
    expect(host.watches).toHaveLength(1);
    expect(host.watches[0]).toMatchObject({
      subjects: [one],
      signals: ['cpu_usage'],
      window: { current: { at: 0, maxSampleAge: 0 } },
      intervalMs: 30_000,
    });

    first.unmount();
    await settle();
    expect(openTopics()).toHaveLength(1);
    second.unmount();
    await settle();

    expect(openTopics()).toEqual([]);
    expect(host.log).toEqual(['close']);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('asks once without an interval, for a range that ends at a whole step', async () => {
    vi.setSystemTime(1_795_000_012_345);
    host.queryAnswer = { frames: [golden('series-grid')], noData: [] };
    const view = renderHook(() =>
      useSignalQuery({
        subjects: [one],
        signals: ['cpu_usage'],
        window: { range: { durationMs: 60_000, stepMs: 15_000 } },
      }),
    );
    await settle();

    expect(host.queries).toEqual([
      {
        subjects: [one],
        signals: ['cpu_usage'],
        window: {
          range: { from: 1_794_999_945_000_000, to: 1_795_000_005_000_000, step: 15_000_000 },
        },
      },
    ]);
    expect(host.watches).toHaveLength(0);
    expect(view.result.current.resultOf(one, 'cpu_usage')?.series).toHaveLength(1);
  });

  it.each([
    [
      'more than 256 subjects',
      { subjects: Array.from({ length: 257 }, () => one), signals: ['load'] },
    ],
    [
      'more than 32 signals',
      { subjects: [one], signals: Array.from({ length: 33 }, (_, at) => `s${String(at)}`) },
    ],
  ])('refuses %s before any call', async (_, asked) => {
    const view = renderHook(() => useSignalQuery({ ...asked, intervalMs: 30_000 }));
    await settle();

    expect(view.result.current).toMatchObject({
      phase: 'error',
      error: { code: 'INVALID_REQUEST' },
    });
    expect(host.watches).toHaveLength(0);
    expect(host.queries).toHaveLength(0);
  });

  it('asks as the bound plugin for a subject that names another', async () => {
    const bound = boundTo('paged', useSignalQuery);
    renderHook(() => bound({ subjects: [one], signals: ['load'], intervalMs: 30_000 }));
    await settle();

    expect(host.watches[0]).toMatchObject({ subjects: [{ pluginId: 'paged' }] });
  });

  it('runs no getter of a subject', async () => {
    const read = vi.fn(() => 'a');
    const route = Object.defineProperty({}, 'connection', { get: read, enumerable: true }) as {
      connection: string;
    };
    const view = renderHook(() =>
      useSignalQuery({
        subjects: [{ pluginId: 'alpha', route }],
        signals: ['load'],
        intervalMs: 30_000,
      }),
    );
    await settle();

    expect(read).not.toHaveBeenCalled();
    expect(view.result.current.phase).toBe('error');
  });
});

describe('when a watch of signals ends', () => {
  it('empties the store before any call when access is denied', async () => {
    const stop = watchSignals(
      {
        subjects: [one as AdmittedSubject],
        signals: ['cpu_usage'],
        window: undefined,
        intervalMs: 30_000,
      },
      (snapshot) => host.log.push(snapshot.data === undefined ? 'empty' : 'values'),
    );
    await settle();
    await answer([golden('numeric')]);
    host.log.length = 0;

    await ended('denied');

    expect(host.log).toEqual(['empty', 'close']);
    stop.stop();
  });

  it.each(['denied', 'failed'])(
    'drops the values and says an error when it ended %s',
    async (cause) => {
      const view = watched();
      await settle();
      await answer([golden('numeric')]);

      await ended(cause);

      expect(view.result.current.phase).toBe('error');
      expect(view.result.current.resultOf(one, 'cpu_usage')).toBeUndefined();
    },
  );

  it('empties and watches again when the plugin restarted', async () => {
    const view = watched();
    await settle();
    await answer([golden('numeric')]);

    await ended('restarted');
    expect(view.result.current.phase).toBe('loading');
    expect(view.result.current.resultOf(one, 'cpu_usage')).toBeUndefined();
    await act(async () => vi.advanceTimersByTimeAsync(1000));
    await settle();

    expect(host.watches).toHaveLength(2);
  });

  it('closes while the document is hidden and keeps the values, and watches again when it is seen', async () => {
    const view = watched();
    await settle();
    await answer([golden('numeric')]);

    await visibility(true);
    expect(openTopics()).toEqual([]);
    expect(view.result.current.resultOf(one, 'cpu_usage')).toBeDefined();
    await visibility(false);

    expect(host.watches).toHaveLength(2);
    expect(view.result.current.resultOf(one, 'cpu_usage')).toBeDefined();
  });

  it('closes the session of a reader whose load has ended', async () => {
    const load = new AbortController();
    renderHook(() =>
      endingWith(load.signal, () =>
        useSignalQuery({ subjects: [one], signals: ['load'], intervalMs: 30_000 }),
      ),
    );
    await settle();

    await act(async () => load.abort());
    await settle();

    expect(openTopics()).toEqual([]);
    expect(host.log).toEqual(['close']);
  });
});

describe('the catalog of a subject', () => {
  it('is asked once for equal readers and gives its claims and failures', async () => {
    const provider = { pluginId: 'alpha', connectionId: 'a' };
    host.catalogAnswer = {
      signals: [
        { id: 'load', source: {}, provider, dimensions: [], options: [], alternatives: [] },
      ],
      failures: [{ provider, class: 'failed', message: '' }],
    };
    const first = renderHook(() => useSignalCatalog(one));
    renderHook(() => useSignalCatalog(one));
    await settle();

    expect(host.catalogs).toEqual([{ subject: one }]);
    expect(first.result.current).toMatchObject({
      phase: 'ready',
      signals: [{ id: 'load' }],
      failures: [{ class: 'failed' }],
    });
  });
});

describe('what was last read, when a single read is refused', () => {
  const refusal = {
    frames: [
      {
        k: 'numeric',
        v: [1, 0],
        r: 0,
        f: [],
        m: { status: 'denied', source: { pluginId: 'alpha' }, subjects: [] },
      },
    ],
    noData: [{ frame: 0, subject: 0, signal: 0 }],
  };

  it.each([
    ['answers that the signal is refused', () => Promise.resolve(refusal)],
    ['fails', () => Promise.reject(new Error('refused'))],
  ])('is forgotten when the read %s, though no list is open', async (_name, call) => {
    const view = watched();
    await settle();
    await answer([golden('numeric')]);
    expect(view.result.current.lastOf(one, 'cpu_usage')).toBeDefined();
    view.unmount();
    await settle();

    host.queryCalls.push(call());
    const single = renderHook(() => useSignalQuery({ subjects: [one], signals: ['cpu_usage'] }));
    await settle();

    expect(single.result.current.lastOf(one, 'cpu_usage')).toBeUndefined();
  });
});
