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
    return { key: '' };
  },
  Query: (request: string) => {
    host.queries.push(JSON.parse(request) as Record<string, unknown>);
    return Object.assign(Promise.resolve(host.queryAnswer), { cancel: () => undefined });
  },
  Catalog: (request: string) => {
    host.catalogs.push(JSON.parse(request) as Record<string, unknown>);
    return Object.assign(Promise.resolve(host.catalogAnswer), { cancel: () => undefined });
  },
  Open: async () => ({ key: '' }),
  Ack: async () => undefined,
  Close: async () => {
    host.log.push('close');
  },
  ListSessions: async () => [],
}));

const golden = (name: string) => JSON.parse(readFileSync(join(import.meta.dirname, '../../../../backend/pkg/signals/desktop/testdata/frames', `${name}.json`), 'utf8')) as { f: Array<{ n: string; v?: unknown[] }>; m: Record<string, unknown> };
const thing = (id: string, uid: string): SignalSubjectRequest => ({
  pluginId: 'alpha',
  route: { connection: 'a' },
  reference: { address: { provider: 'alpha', authority: 'authority-of-a', type: 'things', scope: [{ dimension: 'area', value: 'one' }], id }, incarnation: uid },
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
const answer = async (frames: unknown[], noData: unknown[] = []) => emit({ type: 'answer', frames, noData });
const ended = async (cause: string) => emit({ type: 'event', event: { kind: 'ended', cause } });

const watched = (subjects: readonly SignalSubjectRequest[] = [one], signals = ['cpu_usage']) => renderHook(() => useSignalQuery({ subjects, signals, intervalMs: 30_000 }));
const visibility = async (hidden: boolean) => {
  Object.defineProperty(document, 'visibilityState', { configurable: true, value: hidden ? 'hidden' : 'visible' });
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
});

describe('what a query of signals reads', () => {
  it('reads a numeric answer by subject and signal, a null as a gap and the status of its row', async () => {
    const view = watched([one, two]);
    await settle();
    await answer([golden('numeric')]);

    expect(view.result.current.phase).toBe('ready');
    expect(view.result.current.resultOf(one, 'cpu_usage')).toMatchObject({ status: 'ok', series: [{ unit: 'cores', values: [0], times: [1_795_000_000_000_000] }] });
    expect(view.result.current.resultOf(two, 'cpu_usage')).toMatchObject({ status: 'missing', series: [{ values: [null] }] });
  });

  it('reads a series on a grid, with its labels as text', async () => {
    const view = watched();
    await settle();
    await answer([golden('series-grid')]);

    const series = view.result.current.resultOf(one, 'cpu_usage')?.series[0];
    expect(series?.values).toEqual([null, 0.125, 0.25, null, 0.5, 0.625]);
    expect(series?.times.slice(0, 2)).toEqual([1_795_000_000_000_000, 1_795_000_015_000_000]);
    expect(series?.labels).toEqual([['toString', '__proto__'], ['zone', '<b>a</b>']]);
  });

  it('gives the reason of a pair that has no data', async () => {
    const view = watched([one], ['cpu_usage', 'load']);
    await settle();
    await answer([{ k: 'numeric', v: [1, 0], r: 0, f: [], m: { status: 'unsupported', message: 'the requested signal is not supported' } }], [{ frame: 0, subject: 0, signal: 1 }]);

    expect(view.result.current.resultOf(one, 'load')).toEqual({ status: 'unsupported', message: 'the requested signal is not supported', series: [], truncated: false });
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
    expect(host.watches[0]).toMatchObject({ subjects: [one], signals: ['cpu_usage'], window: { current: { at: 0, maxSampleAge: 0 } }, intervalMs: 30_000 });

    first.unmount();
    await settle();
    expect(host.topics.size).toBe(1);
    second.unmount();
    await settle();

    expect(host.topics.size).toBe(0);
    expect(host.log).toEqual(['close']);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('asks once without an interval, for a range that ends at a whole step', async () => {
    vi.setSystemTime(1_795_000_012_345);
    host.queryAnswer = { frames: [golden('series-grid')], noData: [] };
    const view = renderHook(() => useSignalQuery({ subjects: [one], signals: ['cpu_usage'], window: { range: { durationMs: 60_000, stepMs: 15_000 } } }));
    await settle();

    expect(host.queries).toEqual([{ subjects: [one], signals: ['cpu_usage'], window: { range: { from: 1_794_999_945_000_000, to: 1_795_000_005_000_000, step: 15_000_000 } } }]);
    expect(host.watches).toHaveLength(0);
    expect(view.result.current.resultOf(one, 'cpu_usage')?.series).toHaveLength(1);
  });

  it.each([
    ['more than 256 subjects', { subjects: Array.from({ length: 257 }, () => one), signals: ['load'] }],
    ['more than 32 signals', { subjects: [one], signals: Array.from({ length: 33 }, (_, at) => `s${String(at)}`) }],
  ])('refuses %s before any call', async (_, asked) => {
    const view = renderHook(() => useSignalQuery({ ...asked, intervalMs: 30_000 }));
    await settle();

    expect(view.result.current).toMatchObject({ phase: 'error', error: { code: 'INVALID_REQUEST' } });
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
    const route = Object.defineProperty({}, 'connection', { get: read, enumerable: true }) as { connection: string };
    const view = renderHook(() => useSignalQuery({ subjects: [{ pluginId: 'alpha', route }], signals: ['load'], intervalMs: 30_000 }));
    await settle();

    expect(read).not.toHaveBeenCalled();
    expect(view.result.current.phase).toBe('error');
  });
});

describe('when a watch of signals ends', () => {
  it('empties the store before any call when access is denied', async () => {
    const stop = watchSignals({ subjects: [one as AdmittedSubject], signals: ['cpu_usage'], window: undefined, intervalMs: 30_000 }, (snapshot) => host.log.push(snapshot.data === undefined ? 'empty' : 'values'));
    await settle();
    await answer([golden('numeric')]);
    host.log.length = 0;

    await ended('denied');

    expect(host.log).toEqual(['empty', 'close']);
    stop.stop();
  });

  it.each(['denied', 'failed'])('drops the values and says an error when it ended %s', async (cause) => {
    const view = watched();
    await settle();
    await answer([golden('numeric')]);

    await ended(cause);

    expect(view.result.current.phase).toBe('error');
    expect(view.result.current.resultOf(one, 'cpu_usage')).toBeUndefined();
  });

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
    expect(host.topics.size).toBe(0);
    expect(view.result.current.resultOf(one, 'cpu_usage')).toBeDefined();
    await visibility(false);

    expect(host.watches).toHaveLength(2);
    expect(view.result.current.resultOf(one, 'cpu_usage')).toBeDefined();
  });

  it('closes the session of a reader whose load has ended', async () => {
    const load = new AbortController();
    renderHook(() => endingWith(load.signal, () => useSignalQuery({ subjects: [one], signals: ['load'], intervalMs: 30_000 })));
    await settle();

    await act(async () => load.abort());
    await settle();

    expect(host.topics.size).toBe(0);
    expect(host.log).toEqual(['close']);
  });
});

describe('the catalog of a subject', () => {
  it('is asked once for equal readers and gives its claims and failures', async () => {
    host.catalogAnswer = { signals: [{ id: 'load' }], failures: [{ class: 'failed' }] };
    const first = renderHook(() => useSignalCatalog(one));
    renderHook(() => useSignalCatalog(one));
    await settle();

    expect(host.catalogs).toEqual([{ subject: one }]);
    expect(first.result.current).toMatchObject({ phase: 'ready', signals: [{ id: 'load' }], failures: [{ class: 'failed' }] });
  });
});
