// @vitest-environment jsdom
import { Activity, StrictMode, type ReactNode } from 'react';
import { act, cleanup, render, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ResourceReference } from '../resource/v2/reference';
import type { HostRecord } from '../resource/v2/host';
import { resetSweep } from './ids';
import { LiveSignalsScope, type LiveCadence } from './live';
import { useSignalQuery } from './useSignalQuery';
import {
  useTableSignalDemand,
  type TableSignalDemand,
  type UseTableSignalDemandOptions,
} from './useTableSignalDemand';

interface Asked {
  readonly session: string;
  readonly subjects: ReadonlyArray<{
    readonly route: { readonly connection: string };
    readonly reference: { readonly address: { readonly id: string }; readonly incarnation: string };
  }>;
  readonly signals: readonly string[];
  readonly window: Record<string, unknown>;
  readonly intervalMs: number;
}

const host = vi.hoisted(() => ({
  log: [] as string[],
  watches: [] as unknown[],
  topics: new Map<string, (event: { data: string }) => void>(),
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
    host.log.push('watch');
    host.watches.push(JSON.parse(request));
    return { key: '' };
  },
  Ack: async () => undefined,
  // One read answers every asked subject with the same value.
  Query: (request: string) => {
    host.log.push('read');
    const { subjects, signals } = JSON.parse(request) as Asked;
    const answer = Promise.resolve({
      noData: [],
      frames: signals.map((signal) => ({
        k: 'numeric',
        v: [1, 0],
        r: subjects.length,
        f: [
          { n: 'subject', t: 'subject', v: subjects.map((_, n) => n) },
          { n: signal, t: 'number', u: 'ratio', v: subjects.map(() => 0.7) },
          { n: 'status', t: 'enum', v: subjects.map(() => 1) },
          { n: 'observedAt', t: 'time', d: subjects.map(() => 0) },
        ],
        m: {
          status: 'ok',
          source: { pluginId: 'inventory' },
          subjects: subjects.map((subject, n) => ({
            n,
            pluginId: 'inventory',
            route: subject.route,
            reference: subject.reference,
          })),
        },
      })),
    });
    return Object.assign(answer, { cancel: async () => undefined });
  },
  Close: async () => {
    host.log.push('close');
  },
  ListSessions: async () => [],
}));

const watches = () => host.watches as Asked[];
const asked = (at = -1) => watches().at(at)!;
const ids = (at = -1) => asked(at).subjects.map((subject) => subject.reference.address.id);

function member(key: string, incarnation = 'incarnation-1', connection = 'tenant'): HostRecord {
  return {
    key,
    targetId: 'host-target',
    addressKey: key,
    route: { connection },
    record: {
      reference: {
        incarnation,
        address: {
          provider: 'inventory',
          authority: 'authority',
          type: 'machines',
          id: key,
          scope: [],
        },
      },
      body: { kind: 'map', value: {} },
      coverage: { kind: 'complete', paths: [] },
      representation: { id: 'json', revision: '1' },
    },
  };
}
const first = { name: 'a' };
const second = { name: 'b' };
const members = (...pairs: Array<[object, HostRecord]>) => new WeakMap<object, HostRecord>(pairs);
const base: UseTableSignalDemandOptions = {
  ownerPluginID: 'inventory',
  ownerConnectionID: 'tenant',
  resourceKey: 'machines',
  signalIDs: ['cpu'],
  recordsByBody: members([first, member('one')], [second, member('two')]),
};

const settle = async () => {
  await act(async () => {
    for (let turn = 0; turn < 30; turn += 1) {
      await Promise.resolve();
    }
  });
};
/** Time goes by, and what it set off settles. */
const pass = async (ms: number) => {
  await act(async () => vi.advanceTimersByTimeAsync(ms));
  await settle();
};

let seq = new Map<string, number>();
const emit = async (session: string, body: Record<string, unknown>) => {
  const next = (seq.get(session) ?? 0) + 1;
  seq.set(session, next);
  host.topics.get(`signals/${session}`)?.({ data: JSON.stringify({ seq: next, ...body }) });
  await settle();
};
/** A current value of each asked signal for each asked subject, but those named in `without`. */
const answer = async (value: number, without: readonly string[] = [], at = -1) => {
  const { session, subjects, signals } = asked(at);
  const rows = subjects
    .map((subject, n) => ({ subject, n }))
    .filter(({ subject }) => !without.includes(subject.reference.address.id));
  const frames = signals.map((signal) => ({
    k: 'numeric',
    v: [1, 0],
    r: rows.length,
    f: [
      { n: 'subject', t: 'subject', v: rows.map(({ n }) => n) },
      { n: signal, t: 'number', u: 'ratio', v: rows.map(() => value) },
      { n: 'status', t: 'enum', v: rows.map(() => 1) },
      { n: 'observedAt', t: 'time', d: rows.map(() => 0) },
    ],
    m: {
      status: 'ok',
      source: { pluginId: 'inventory' },
      subjects: rows.map(({ subject, n }) => ({
        n,
        pluginId: 'inventory',
        route: subject.route,
        reference: subject.reference,
      })),
    },
  }));
  await emit(session, { type: 'answer', frames, noData: [] });
};

const table = (options: UseTableSignalDemandOptions = base) =>
  renderHook((given: UseTableSignalDemandOptions) => useTableSignalDemand(given), {
    initialProps: options,
  });
const mount = async (demand: { current: TableSignalDemand }, ...bodies: object[]) => {
  let releases!: Array<() => void>;
  act(() => {
    releases = bodies.map((body) => demand.current.register(body));
  });
  await pass(120);
  return () => {
    act(() => {
      releases.forEach((release) => {
        release();
      });
    });
  };
};
const cell = (
  demand: TableSignalDemand,
  body: object,
  signal = 'cpu',
): number | 'loading' | 'none' => {
  const token = demand.tokenFor(body);
  const value =
    token === undefined ? undefined : demand.metrics.get(token)?.get(signal)?.series[0]?.values[0];
  if (value !== undefined && value !== null) {
    return value;
  }
  return demand.isLoadingFor(body, signal) ? 'loading' : 'none';
};
const hide = async (hidden: boolean) => {
  Object.defineProperty(document, 'visibilityState', {
    configurable: true,
    value: hidden ? 'hidden' : 'visible',
  });
  await act(async () => document.dispatchEvent(new Event('visibilitychange')));
  await settle();
};

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date', 'performance'] });
  resetSweep();
  seq = new Map();
});
afterEach(async () => {
  cleanup();
  await settle();
  // What the window last read is one test's: its connection goes.
  host.topics.get('connection/status')?.({
    data: { pluginID: 'inventory', connectionID: 'tenant', status: 'DISCONNECTED' } as never,
  });
  await hide(false);
  vi.useRealTimers();
  host.log.length = 0;
  host.watches.length = 0;
  // A plugin's list of connections is heard for as long as the window lives, once: that one stays.
  for (const topic of [...host.topics.keys()].filter(
    (name) => !name.endsWith('/connection/sync'),
  )) {
    host.topics.delete(topic);
  }
});

describe('useTableSignalDemand', () => {
  it('watches each admitted row in view once, every 30 seconds, until its last cell is gone', async () => {
    const { result } = table();
    let other!: () => void;
    act(() => {
      other = result.current.register(first);
    });
    const release = await mount(result, first, { name: 'not admitted' });

    expect(watches()).toHaveLength(1);
    expect(ids()).toEqual(['one']);
    expect(asked()).toMatchObject({
      signals: ['cpu'],
      intervalMs: 30_000,
      window: { current: { at: 0, maxSampleAge: 0 } },
    });

    act(() => {
      release();
      release();
    });
    await pass(250);
    expect(watches()).toHaveLength(1);
    expect(host.log).not.toContain('close');
    act(() => {
      other();
    });
    await pass(250);
    expect(host.log).toContain('close');
  });

  it('shows each cell as loading from its first render until the watch answers, and settles one answered without a value', async () => {
    const { result } = table();
    expect(cell(result.current, first)).toBe('loading');
    await mount(result, first, second);
    expect(cell(result.current, first)).toBe('loading');
    await answer(0.5, ['two']);

    expect(cell(result.current, first)).toBe(0.5);
    expect(cell(result.current, second)).toBe('none');
    expect(result.current.isLoading).toBe(false);
  });

  it('replaces the watch for a new demand, closing the old, and keeps the values of rows that stay while the new one has no answer', async () => {
    const { result } = table();
    await mount(result, first);
    await answer(0.5);
    await mount(result, second);

    expect(ids()).toEqual(['one', 'two']);
    expect(host.log).toEqual(['watch', 'close', 'watch']);
    expect(cell(result.current, first)).toBe(0.5);
    expect(cell(result.current, second)).toBe('loading');

    await answer(0.75);
    expect(cell(result.current, first)).toBe(0.75);
    expect(cell(result.current, second)).toBe(0.75);
  });

  /** `first` and `second` in view and answered, then `first` scrolled away and the watch of what is left answered. */
  const leftBehind = async (options?: UseTableSignalDemandOptions) => {
    const { result, rerender } = table(options);
    const release = await mount(result, first);
    await answer(0.5);
    await mount(result, second);
    await answer(0.5);
    release();
    await pass(250);
    await answer(0.75);
    return { result, rerender };
  };

  it('shows a row that comes back its last value at once, before the demand holds it again and while the watch has no answer', async () => {
    const { result } = await leftBehind();

    expect(cell(result.current, first)).toBe(0.5);
    await mount(result, first);
    expect(cell(result.current, first)).toBe(0.5);
    await answer(0.9);
    expect(cell(result.current, first)).toBe(0.9);
  });

  it('loads a row again whose last answer is older than two intervals', async () => {
    const { result } = await leftBehind();
    await pass(60_001);

    expect(cell(result.current, first)).toBe('loading');
    await mount(result, first);
    expect(cell(result.current, first)).toBe('loading');
  });

  it('never shows the value of a row that left to the resource made again in its place', async () => {
    const { result, rerender } = await leftBehind();
    const again = { name: 'a again' };
    rerender({
      ...base,
      recordsByBody: members([second, member('two')], [again, member('one', 'incarnation-2')]),
    });

    expect(cell(result.current, again)).toBe('loading');
    await mount(result, again);
    expect(cell(result.current, again)).toBe('loading');
  });

  it.each(['denied', 'reconfigured'])(
    'drops the values of rows that left when the watch of the others ends %s',
    async (cause) => {
      const { result } = await leftBehind();
      await emit(asked().session, { type: 'event', event: { kind: 'ended', cause } });

      expect(result.current.metrics.size).toBe(0);
    },
  );

  it('keeps a row through a moment without any cell, and not past two intervals', async () => {
    const { result } = table();
    const release = await mount(result, first);
    await answer(0.5);
    release();
    await pass(250);
    expect(cell(result.current, first)).toBe(0.5);
    await pass(60_000);

    expect(cell(result.current, first)).toBe('loading');
  });

  it('never shows a value older than two intervals however often its row leaves and returns without an answer', async () => {
    const { result } = table();
    let release = await mount(result, first);
    await answer(0.5);
    let other = await mount(result, second);
    await answer(0.5);
    // A source that no longer answers: minutes of scrolling away and back.
    for (let turn = 0; turn < 18; turn += 1) {
      release();
      await pass(250);
      other();
      await pass(10_000);
      release = await mount(result, first);
      other = await mount(result, second);
      expect(cell(result.current, first), `turn ${String(turn)}`).toBe(turn < 5 ? 0.5 : 'loading');
    }
  });

  it('forgets what it kept of the rows that are away when an answer refuses the signal', async () => {
    const { result } = await leftBehind();
    const { session, subjects, signals } = asked();
    await emit(session, {
      type: 'answer',
      frames: [
        {
          k: 'numeric',
          v: [1, 0],
          r: 0,
          f: [],
          m: { status: 'denied', source: { pluginId: 'inventory' }, subjects: [] },
        },
      ],
      noData: subjects.flatMap((_, subject) =>
        signals.map((_signal, signal) => ({ frame: 0, subject, signal })),
      ),
    });

    expect(cell(result.current, first)).toBe('loading');
  });

  it('keeps the values of the 512 rows that left last', async () => {
    const bodies = Array.from({ length: 600 }, (_, at) => ({ at }));
    const { result } = table({
      ...base,
      recordsByBody: members(
        ...bodies.map((body, at): [object, HostRecord] => [body, member(`m${String(at)}`)]),
      ),
    });
    for (let at = 0; at < 600; at += 200) {
      const release = await mount(result, ...bodies.slice(at, at + 200));
      await answer(0.5);
      release();
    }
    await mount(result, bodies[0]!);

    expect(result.current.metrics.size).toBeLessThanOrEqual(512);
    expect(cell(result.current, bodies[599]!)).toBe(0.5);
    expect(cell(result.current, bodies[1]!)).toBe('loading');
  });

  it('does not replace a watch before its first answer, and then asks for what is in view', async () => {
    const { result } = table();
    await mount(result, first);
    await mount(result, second);

    expect(host.log).toEqual(['watch']);
    expect(cell(result.current, second)).toBe('loading');
    await answer(0.5);
    expect(host.log).toEqual(['watch', 'close', 'watch']);
    expect(ids()).toEqual(['one', 'two']);
    expect(cell(result.current, first)).toBe(0.5);
  });

  it('replaces an unanswered watch at once where it asks for a resource that was made again', async () => {
    const { result, rerender } = table();
    await mount(result, first);
    const again = { name: 'a again' };
    rerender({ ...base, recordsByBody: members([again, member('one', 'incarnation-2')]) });
    await mount(result, again);

    expect(watches()).toHaveLength(2);
    expect(asked().subjects[0]?.reference.incarnation).toBe('incarnation-2');
  });

  it('reads a source that takes very long every two minutes at the most', async () => {
    const { result } = table();
    await mount(result, first);
    await pass(100_000);
    await answer(0.5);
    await mount(result, second);

    expect(asked().intervalMs).toBe(120_000);
  });

  it('renders its cells anew when the last answer grows too old and no other comes', async () => {
    const { result } = table();
    await mount(result, first);
    await answer(0.5);
    const before = result.current;
    await pass(60_001);

    expect(result.current).not.toBe(before);
    expect(cell(result.current, first)).toBe('loading');
  });

  it('reads a slow source less often, and as often as before once it answers quickly again', async () => {
    const { result, rerender } = table();
    await mount(result, first);
    await pass(10_000);
    await answer(0.5);
    await mount(result, second);

    expect(asked().intervalMs).toBe(50_000);
    await answer(0.5);
    const third = { name: 'c' };
    rerender({
      ...base,
      recordsByBody: members(
        [first, member('one')],
        [second, member('two')],
        [third, member('three')],
      ),
    });
    await mount(result, third);
    expect(asked().intervalMs).toBe(30_000);
  });

  it('loads a newly shown signal while the others stay, and opens nothing for no column', async () => {
    const { result, rerender } = table();
    await mount(result, first);
    await answer(0.5);

    rerender({ ...base, signalIDs: ['cpu', 'memory', 'cpu'] });
    await settle();
    expect(asked().signals).toEqual(['cpu', 'memory']);
    expect(cell(result.current, first)).toBe(0.5);
    expect(cell(result.current, first, 'memory')).toBe('loading');

    rerender({ ...base, signalIDs: [] });
    await settle();
    expect(watches()).toHaveLength(2);
    expect(cell(result.current, first)).toBe('none');
  });

  it('keeps the demand and its values while a replaced map waits to be published, and opens no watch for an equal map', async () => {
    const { result, rerender } = table();
    await mount(result, first);
    await answer(0.5);

    rerender({ ...base, recordsByBody: members([first, member('one')], [second, member('two')]) });
    await pass(250);
    expect(watches()).toHaveLength(1);
    rerender({ ...base, recordsByBody: members([second, member('two')]) });
    expect(watches()).toHaveLength(1);
    expect(result.current.metrics.get('one')?.get('cpu')?.series[0]?.values).toEqual([0.5]);
  });

  it('never shows a recreated resource the value of the one before', async () => {
    const { result, rerender } = table();
    await mount(result, first);
    await answer(0.5);

    const again = { name: 'a again' };
    rerender({ ...base, recordsByBody: members([again, member('one', 'incarnation-2')]) });
    const token = result.current.tokenFor(again);
    expect(
      token === undefined ? undefined : result.current.metrics.get(token)?.get('cpu'),
    ).toBeUndefined();
    await mount(result, again);
    expect(cell(result.current, again)).not.toBe(0.5);
  });

  it('asks nothing under another connection of what was in view under one', async () => {
    const { result, rerender } = table();
    await mount(result, first);
    await answer(0.5);

    rerender({ ...base, ownerConnectionID: 'other', recordsByBody: members() });
    await pass(250);

    expect(watches()).toHaveLength(1);
    expect(result.current.metrics.size).toBe(0);
  });

  it('neither asks nor shows a row of another connection than the one the table is now of', async () => {
    const { result, rerender } = table();
    await mount(result, first);
    await answer(0.5);

    // Only the owner changes: the map still holds the records of the connection before.
    rerender({ ...base, ownerConnectionID: 'other' });
    await settle();
    await pass(250);

    expect(watches()).toHaveLength(1);
    expect(cell(result.current, first)).toBe('none');
    expect(result.current.metrics.size).toBe(0);
    expect(result.current.isLoading).toBe(false);
  });

  it('loads a cell again in a scope it comes back to, though it was answered there before', async () => {
    const { result, rerender } = table();
    await mount(result, first);
    await answer(0.5);
    const ranged = { ...base, window: { range: { durationMs: 60_000, stepMs: 10_000 } } };

    rerender(ranged);
    await settle();
    rerender(base);
    await settle();

    expect(cell(result.current, first)).toBe('loading');
  });

  it('opens no watch while the document is hidden, and keeps values through a hidden spell', async () => {
    await hide(true);
    const { result } = table();
    await mount(result, first);
    expect(watches()).toHaveLength(0);
    await hide(false);
    await answer(0.5);
    await hide(true);

    expect(cell(result.current, first)).toBe(0.5);
  });

  it.each(['denied', 'failed', 'restarted', 'reconfigured'])(
    'drops the values of a watch that ended %s, and a later demand does not bring them back',
    async (cause) => {
      const { result } = table();
      await mount(result, first);
      await answer(0.5);
      await emit(asked().session, { type: 'event', event: { kind: 'ended', cause } });

      expect(result.current.metrics.size).toBe(0);
      await mount(result, second);
      expect(result.current.metrics.size).toBe(0);
    },
  );

  it('asks nothing when disabled, and lets a failure upstream block the read without loading for ever', async () => {
    const { result, rerender } = table({ ...base, enabled: false });
    await mount(result, first);
    expect(watches()).toHaveLength(0);
    expect(cell(result.current, first)).toBe('none');

    const failure = new Error('no catalog');
    rerender({ ...base, error: failure });
    await settle();
    expect(watches()).toHaveLength(0);
    expect(result.current.error).toBe(failure);
    expect(cell(result.current, first)).toBe('none');

    rerender({ ...base, loading: true, signalIDs: [] });
    expect(result.current.isLoading).toBe(true);
  });

  it('asks for the series of a range where it is given one, and loads a settled cell again for another', async () => {
    const hour = { ...base, window: { range: { durationMs: 3_600_000, stepMs: 60_000 } } };
    const { result, rerender } = table(hour);
    await mount(result, first);
    expect(asked().window).toHaveProperty('range.step', 60_000_000);
    await answer(0.5, ['one']);
    expect(cell(result.current, first)).toBe('none');

    rerender({ ...base, window: { range: { durationMs: 10_800_000, stepMs: 300_000 } } });
    await settle();
    expect(cell(result.current, first)).toBe('loading');
  });

  it('asks for 256 rows at most, and says of a row past them that it is not read', async () => {
    const bodies = Array.from({ length: 300 }, (_, at) => ({ at }));
    const { result } = table({
      ...base,
      recordsByBody: members(
        ...bodies.map((body, at): [object, HostRecord] => [body, member(`m${String(at)}`)]),
      ),
    });
    await mount(result, ...bodies);
    await answer(0.5);

    expect(asked().subjects).toHaveLength(256);
    expect(cell(result.current, bodies[255]!)).toBe(0.5);
    const past = result.current.metrics.get('m256')?.get('cpu');
    expect(past).toMatchObject({
      truncated: true,
      message: 'A table reads at most 256 rows at once.',
    });
    expect(cell(result.current, bodies[256]!)).toBe('none');
  });

  it('drops the values of a watch that access ended for, though a new column comes in the same update, also through a retry', async () => {
    const { result, rerender } = table();
    await mount(result, first);
    await answer(0.5);
    await act(async () => {
      const { session } = asked();
      host.topics.get(`signals/${session}`)?.({
        data: JSON.stringify({ seq: 2, type: 'event', event: { kind: 'ended', cause: 'denied' } }),
      });
      rerender({ ...base, signalIDs: ['cpu', 'memory'] });
    });
    await settle();

    expect(cell(result.current, first)).not.toBe(0.5);
    await act(async () => {
      await result.current.refresh();
    });
    await settle();
    expect(cell(result.current, first)).not.toBe(0.5);
  });

  it('keeps a value through demands that all hold it, answered or not', async () => {
    const { result, rerender } = table();
    await mount(result, first);
    await answer(0.5);
    rerender({ ...base, signalIDs: ['cpu', 'memory'] });
    await settle();
    rerender(base);
    await settle();

    expect(cell(result.current, first)).toBe(0.5);
  });

  it('never brings back the value of a hidden column or of another connection', async () => {
    const { result, rerender } = table({ ...base, signalIDs: ['cpu', 'memory'] });
    await mount(result, first);
    await answer(0.5);

    rerender({ ...base, signalIDs: ['memory'] });
    await settle();
    rerender({ ...base, signalIDs: ['cpu', 'memory'] });
    await settle();
    expect(cell(result.current, first, 'cpu')).toBe('loading');
    expect(cell(result.current, first, 'memory')).toBe(0.5);

    await answer(0.5);
    rerender({ ...base, ownerConnectionID: 'other' });
    await settle();
    rerender(base);
    await settle();
    expect(cell(result.current, first)).not.toBe(0.5);
  });

  it('reads nothing again when its parent renders and nothing changed', async () => {
    const bodies = Array.from({ length: 200 }, (_, at) => ({ at }));
    const options = {
      ...base,
      signalIDs: ['cpu', 'memory'],
      recordsByBody: members(
        ...bodies.map((body, at): [object, HostRecord] => [body, member(`m${String(at)}`)]),
      ),
    };
    const { result, rerender } = table(options);
    await mount(result, ...bodies);
    await answer(0.5);
    const { metrics } = result.current;
    const reads = vi.spyOn(Map.prototype, 'get');
    rerender({ ...options });
    const count = reads.mock.calls.length;
    reads.mockRestore();

    expect(result.current.metrics).toBe(metrics);
    expect(count).toBeLessThan(100);
  });

  it('holds one timer at most through eight seconds of scrolling, and none after it leaves, also in StrictMode', async () => {
    const bodies = Array.from({ length: 200 }, (_, at) => ({ at }));
    const records = members(
      ...bodies.map((body, at): [object, HostRecord] => [body, member(`m${String(at)}`)]),
    );
    let register!: TableSignalDemand['register'];
    function Probe() {
      register = useTableSignalDemand({ ...base, recordsByBody: records }).register;
      return null;
    }
    const view = render(
      <StrictMode>
        <Probe />
      </StrictMode>,
    );
    const releases: Array<() => void> = [];
    let most = 0;
    let answered = 0;
    for (let tick = 0; tick < 160; tick += 1) {
      act(() => {
        releases.push(register(bodies[tick]!));
        releases[tick - 20]?.();
      });
      most = Math.max(most, vi.getTimerCount());
      await act(async () => vi.advanceTimersByTimeAsync(50));
      if (watches().length > answered) {
        answered = watches().length;
        await answer(0.5);
      }
    }

    // The demand's, and the one that ages the last answer.
    expect(most).toBe(2);
    // Published within 250 ms of each first change, never only at the end of the scroll.
    expect(watches().length).toBeGreaterThan(20);
    view.unmount();
    await settle();
    expect(vi.getTimerCount()).toBe(0);
  });

  describe('what this window last read', () => {
    const last = (demand: TableSignalDemand, body: object) => {
      const found = demand.lastOf(body, 'cpu');
      return found === undefined ? undefined : [found.result.series[0]?.values[0], found.old];
    };
    /** `first` read by one table, which has since gone. */
    const readOnce = async () => {
      const { result, unmount } = table();
      await mount(result, first);
      await answer(0.5);
      unmount();
      await settle();
    };
    const say = async (topic: string, data: Record<string, unknown>) => {
      await act(async () => {
        host.topics.get(topic)?.({ data: data as never });
      });
    };

    it('is there for another table at once, and as old after two intervals, for ten minutes', async () => {
      await readOnce();
      const { result } = table();

      expect(last(result.current, first)).toEqual([0.5, false]);
      await pass(60_001);
      expect(last(result.current, first)).toEqual([0.5, true]);
      await pass(540_000);
      expect(last(result.current, first)).toBeUndefined();
    });

    it('is never of the resource that was there before under the same name', async () => {
      await readOnce();
      const again = { name: 'a again' };
      const { result } = table({
        ...base,
        recordsByBody: members([again, member('one', 'incarnation-2')]),
      });

      expect(last(result.current, again)).toBeUndefined();
    });

    it.each([
      [
        'its connection is no longer connected',
        'connection/status',
        { pluginID: 'inventory', connectionID: 'tenant', status: 'DISCONNECTED' },
      ],
      ['its plugin stops', 'plugin/state_change', { pluginID: 'inventory', to: 'Stopped' }],
    ])('is dropped when %s, though no watch is open', async (_name, topic, data) => {
      await readOnce();
      await say(topic, data);
      const { result } = table();

      expect(last(result.current, first)).toBeUndefined();
    });

    it('is kept when the server of its connection only stops answering, and dropped when the person is no longer let in', async () => {
      const failed = (code: string, status: number) => ({
        pluginID: 'inventory',
        connectionID: 'tenant',
        status: 'FAILED',
        since: '2026-12-25T00:00:00Z',
        error: {
          type: 'omniview:resource/failed',
          title: 'Failed',
          detail: 'Failed.',
          status,
          code,
        },
      });
      await readOnce();
      await say('connection/status', failed('UNAVAILABLE', 503) as never);
      const { result, unmount } = table();
      expect(last(result.current, first)).toEqual([0.5, false]);
      unmount();

      await say('connection/status', failed('UNAUTHORIZED', 401) as never);
      expect(last(table().result.current, first)).toBeUndefined();
    });

    it('is dropped when a watch of the connection loses access', async () => {
      const { result } = table();
      await mount(result, first);
      await answer(0.5);
      await emit(asked().session, { type: 'event', event: { kind: 'ended', cause: 'denied' } });

      expect(last(result.current, first)).toBeUndefined();
    });

    const connection = (user: string, over: Record<string, unknown> = {}) => ({
      id: 'tenant',
      name: 'Tenant',
      last_refresh: '2026-12-25T00:00:00Z',
      data: { user },
      ...over,
    });
    const listed = async (connections: readonly unknown[]) =>
      say('inventory/connection/sync', connections as never);

    it('is dropped when its connection is removed, though no watch is open', async () => {
      await readOnce();
      await listed([{ id: 'other' }]);
      const { result } = table();

      expect(last(result.current, first)).toBeUndefined();
    });

    it('is dropped when its connection signs in as another, and kept while only its name or refresh time change', async () => {
      await readOnce();
      // The first list the window hears says how the connection is: what was read before it cannot be vouched for.
      await listed([connection('ada')]);
      await readOnce();
      await listed([connection('ada', { name: 'Renamed', last_refresh: '2026-12-25T01:00:00Z' })]);
      const { result } = table();
      expect(last(result.current, first)).toEqual([0.5, false]);

      await listed([connection('bob')]);
      expect(last(result.current, first)).toBeUndefined();
    });

    it('forgets a value that the source no longer has', async () => {
      const { result } = table();
      await mount(result, first);
      await answer(0.5);
      const { session, subjects, signals } = asked();
      await emit(session, {
        type: 'answer',
        frames: [
          {
            k: 'numeric',
            v: [1, 0],
            r: 0,
            f: [],
            m: { status: 'missing', source: { pluginId: 'inventory' }, subjects: [] },
          },
        ],
        noData: subjects.flatMap((_, subject) =>
          signals.map((_signal, signal) => ({ frame: 0, subject, signal })),
        ),
      });

      expect(last(result.current, first)).toBeUndefined();
    });
  });

  describe("under the window's choice of live metrics", () => {
    /** A table of a page whose scope holds `choice`, and how many readers of live signals the page has. `asked` is how often a person asked for the values. */
    const scoped = (choice: { current: LiveCadence }, asked = { current: 0 }) => {
      const reading = { count: 0 };
      const onReading = () => {
        reading.count += 1;
        return () => {
          reading.count -= 1;
        };
      };
      const view = renderHook((given: UseTableSignalDemandOptions) => useTableSignalDemand(given), {
        initialProps: base,
        wrapper: ({ children }: { children?: ReactNode }) => (
          <LiveSignalsScope cadence={choice.current} asked={asked.current} onReading={onReading}>
            {children}
          </LiveSignalsScope>
        ),
      });
      return { ...view, reading };
    };

    it('tells the page that it reads live values only once it has a row to read: a table that could not be loaded offers no choice', () => {
      const { reading } = scoped({ current: 'normal' });

      expect(reading.count).toBe(0);
    });

    it('tells the page that it reads live values, whatever the choice', async () => {
      for (const current of ['normal', 'off'] as const) {
        const { result, reading, unmount } = scoped({ current });
        await mount(result, first);
        expect(reading.count, current).toBeGreaterThan(0);
        unmount();
        expect(reading.count, current).toBe(0);
      }
    });

    it('reads every minute at the most often when slower', async () => {
      const { result } = scoped({ current: 'slower' });
      await mount(result, first);

      expect(asked().intervalMs).toBe(60_000);
    });

    it('watches nothing when off, shows what was last read as old, and watches again when it is on', async () => {
      const choice: { current: LiveCadence } = { current: 'normal' };
      const { result, rerender } = scoped(choice);
      await mount(result, first);
      await answer(0.5);

      choice.current = 'off';
      rerender(base);
      await settle();

      expect(host.log).toEqual(['watch', 'close']);
      expect(cell(result.current, first)).toBe('none');
      expect(result.current.lastOf(first, 'cpu')).toMatchObject({ old: true });

      choice.current = 'normal';
      rerender(base);
      await settle();
      expect(host.log).toEqual(['watch', 'close', 'watch']);
      expect(result.current.off).toBe(false);
    });

    it('says that it is off, and reads once, of the rows it has then, when a person asks for the values', async () => {
      const asked = { current: 0 };
      const { result, rerender } = scoped({ current: 'off' }, asked);
      await mount(result, first);
      expect(result.current.off).toBe(true);
      expect(result.current.isLoadingFor(first, 'cpu')).toBe(false);
      expect(host.log).toEqual([]);

      const before = result.current.lastOf;
      asked.current = 1;
      rerender(base);
      await settle();

      expect(host.log).toEqual(['read']);
      expect(cell(result.current, first)).toBe('none');
      // A cell hears of it: what it asks for the last value is another function.
      expect(result.current.lastOf).not.toBe(before);
      expect(result.current.lastOf(first, 'cpu')).toMatchObject({
        old: false,
        result: { series: [{ values: [0.7] }] },
      });

      // Rows that come into view afterwards were not asked for, and nothing is read again when they are gone.
      const leave = await mount(result, second);
      leave();
      await pass(200);
      expect(host.log).toEqual(['read']);

      asked.current = 2;
      rerender(base);
      await settle();
      expect(host.log).toEqual(['read', 'read']);
    });

    it('shows a value a person asked for as current for two intervals, then as old, and tells its cells', async () => {
      const asked = { current: 0 };
      const { result, rerender } = scoped({ current: 'off' }, asked);
      await mount(result, first);
      asked.current = 1;
      rerender(base);
      await settle();
      const current = result.current.lastOf;
      expect(current(first, 'cpu')).toMatchObject({ old: false });

      await pass(60_001);

      expect(result.current.lastOf).not.toBe(current);
      expect(result.current.lastOf(first, 'cpu')).toMatchObject({ old: true });
      expect(host.log).toEqual(['read']);
    });

    it('stays idle while off, also once it has read, and reads no range', async () => {
      const asked = { current: 0 };
      const subject = {
        pluginId: 'inventory',
        route: { connection: 'tenant' },
        reference: member('one').record.reference as ResourceReference,
      };
      const view = renderHook(
        () => ({
          now: useSignalQuery({ subjects: [subject], signals: ['cpu'], intervalMs: 30_000 }),
          past: useSignalQuery({
            subjects: [subject],
            signals: ['cpu'],
            intervalMs: 60_000,
            window: { range: { durationMs: 3_600_000, stepMs: 60_000 } },
          }),
        }),
        {
          wrapper: ({ children }: { children?: ReactNode }) => (
            <LiveSignalsScope cadence="off" asked={asked.current}>
              {children}
            </LiveSignalsScope>
          ),
        },
      );
      await settle();
      asked.current = 1;
      view.rerender();
      await settle();
      act(() => {
        view.result.current.past.refresh();
      });
      await settle();

      expect(host.log).toEqual(['read']);
      expect(view.result.current.now).toMatchObject({ phase: 'idle', off: true, error: undefined });
      expect(view.result.current.now.lastOf(subject, 'cpu')).toMatchObject({
        result: { series: [{ values: [0.7] }] },
      });
    });

    it('does not read a second time when the table is hidden and shown again', async () => {
      const shown = { current: 'visible' as 'visible' | 'hidden' };
      const asked = { current: 0 };
      const view = renderHook((given: UseTableSignalDemandOptions) => useTableSignalDemand(given), {
        initialProps: base,
        wrapper: ({ children }: { children?: ReactNode }) => (
          <LiveSignalsScope cadence="off" asked={asked.current}>
            <Activity mode={shown.current}>{children}</Activity>
          </LiveSignalsScope>
        ),
      });
      await mount(view.result, first);
      asked.current = 1;
      view.rerender(base);
      await settle();
      expect(host.log).toEqual(['read']);

      for (const mode of ['hidden', 'visible'] as const) {
        shown.current = mode;
        view.rerender(base);
        await pass(200);
      }

      expect(host.log).toEqual(['read']);
      expect(view.result.current.lastOf(first, 'cpu')).toMatchObject({
        result: { series: [{ values: [0.7] }] },
      });
    });

    it("reads once at the reader's own refresh, and nothing for a reader that comes after the person asked", async () => {
      const { result } = scoped({ current: 'off' }, { current: 3 });
      await mount(result, first);
      expect(host.log).toEqual([]);

      await act(async () => {
        await result.current.refresh();
      });
      await settle();
      expect(host.log).toEqual(['read']);
    });
  });
});
