// @vitest-environment jsdom
import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { resetSweep } from './ids';
import { maxEventRows, useSignalEvents, type SignalEventsOptions } from './useSignalEvents';

const host = vi.hoisted(() => ({
  opens: [] as Array<Record<string, unknown>>,
  watches: [] as Array<Record<string, unknown>>,
  reads: [] as Array<{ readonly request: Record<string, unknown>; readonly answer: (frames: unknown[]) => void }>,
  topics: new Map<string, (event: { data: string }) => void>(),
  closed: [] as string[],
  streams: true,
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
  Catalog: (request: string) => {
    void request;
    return Object.assign(Promise.resolve({ signals: [{ id: 'alpha.events', stream: host.streams }], failures: [] }), { cancel: () => undefined });
  },
  Open: async (request: string) => {
    host.opens.push(JSON.parse(request) as Record<string, unknown>);
    return { key: '' };
  },
  Watch: async (request: string) => {
    host.watches.push(JSON.parse(request) as Record<string, unknown>);
    return { key: '' };
  },
  Read: (request: string) => {
    let answer!: (frames: unknown[]) => void;
    const promise = new Promise<{ frames: unknown[] }>((resolve) => {
      answer = (frames) => {
        resolve({ frames });
      };
    });
    host.reads.push({ request: JSON.parse(request) as Record<string, unknown>, answer });
    return Object.assign(promise, { cancel: () => undefined });
  },
  Ack: async () => undefined,
  Close: async (id: string) => {
    host.closed.push(id);
  },
  ListSessions: async () => [],
}));

const subject = (id: string) => ({ n: id === 'one' ? 0 : 1, pluginId: 'alpha', route: { connection: 'a' }, reference: { address: { provider: 'alpha', authority: 'x', type: 'things', scope: [], id } } });

interface Said { readonly id: string; readonly at: number; readonly message?: string; readonly of?: string; readonly severity?: number; readonly count?: number }
const frame = (events: readonly Said[]) => {
  let before = 0;
  return {
    k: 'events', v: [1, 0], r: events.length,
    f: [
      { n: 'time', t: 'time', d: events.map(({ at }) => {
        const delta = at * 1000 - before;
        before = at * 1000;
        return delta;
      }) },
      { n: 'last', t: 'time', d: events.map(() => null) },
      { n: 'severity', t: 'enum', v: events.map(({ severity }) => severity ?? 4) },
      { n: 'reason', t: 'string', v: events.map(() => 'BackOff') },
      { n: 'message', t: 'string', v: events.map(({ message, id }) => message ?? id) },
      { n: 'subject', t: 'subject', v: events.map(({ of }) => subject(of ?? 'one').n) },
      { n: 'count', t: 'int', u: 'count', v: events.map(({ count }) => count ?? null) },
      { n: 'id', t: 'string', v: events.map(({ id }) => id) },
      { n: 'origin', t: 'string', v: events.map(() => 'node') },
    ],
    m: { status: 'ok', source: { pluginId: 'alpha', connectionId: 'a' }, subjects: [subject('one'), subject('two')], seq: 1 },
  };
};

const settle = async () => {
  await act(async () => {
    for (let turn = 0; turn < 30; turn += 1) {
      await Promise.resolve();
    }
  });
};
const pass = async (ms: number) => {
  await act(async () => vi.advanceTimersByTimeAsync(ms));
  await settle();
};
let seq = 0;
const send = async (body: Record<string, unknown>) => {
  seq += 1;
  const session = String((host.opens.at(-1) ?? host.watches.at(-1))?.session);
  host.topics.get(`signals/${session}`)?.({ data: JSON.stringify({ seq, ...body }) });
  await settle();
  await pass(50);
};
const rows = async (events: readonly Said[], dropped?: Record<string, number>) => send({ type: 'rows', frames: [frame(events)], ...(dropped === undefined ? {} : { dropped }) });
const event = async (said: Record<string, unknown>) => send({ type: 'event', event: said });

const options: SignalEventsOptions = { subject: { pluginId: 'alpha', route: { connection: 'a' } }, signal: 'alpha.events' };
const reader = async () => {
  const hook = renderHook(() => useSignalEvents(options));
  await settle();
  return hook;
};

beforeEach(() => {
  vi.useFakeTimers();
  resetSweep();
  seq = 0;
  host.streams = true;
});
afterEach(async () => {
  cleanup();
  await settle();
  vi.useRealTimers();
  host.opens.length = 0;
  host.watches.length = 0;
  host.reads.length = 0;
  host.topics.clear();
  host.closed.length = 0;
});

describe('useSignalEvents', () => {
  it('follows the events of a connection alone and keeps them by their ids, newest first, the newest version winning', async () => {
    const { result } = await reader();
    expect(host.opens).toMatchObject([{ subject: { pluginId: 'alpha', route: { connection: 'a' } }, signal: 'alpha.events', follow: true }]);
    expect(result.current.phase).toBe('loading');

    await rows([{ id: 'a', at: 1000, count: 1 }, { id: 'b', at: 2000, severity: 5 }]);
    await event({ kind: 'ready' });
    await rows([{ id: 'a', at: 3000, count: 2 }, { id: 'b', at: 1500, message: 'older' }]);

    expect(result.current.phase).toBe('ready');
    expect(result.current.events).toEqual([
      { id: 'a', at: 3000, severity: 'warning', reason: 'BackOff', message: 'a', count: 2, subject: 'one' },
      { id: 'b', at: 2000, severity: 'error', reason: 'BackOff', message: 'b', subject: 'one' },
    ]);
  });

  it('reads once for what was dropped, and once more for drops that came while it read', async () => {
    const { result } = await reader();
    await rows([{ id: 'a', at: 1000 }], { 0: 3 });
    expect(host.reads).toHaveLength(1);
    await rows([], { 0: 1 });
    await rows([], { 0: 1 });
    expect(host.reads).toHaveLength(1);

    await act(async () => {
      host.reads[0]!.answer([frame([{ id: 'lost', at: 500 }, { id: 'a', at: 900, message: 'older' }])]);
    });
    await pass(50);

    expect(host.reads).toHaveLength(2);
    expect(result.current.events.map(({ id, message }) => `${id} ${message}`)).toEqual(['a a', 'lost lost']);
    await act(async () => {
      host.reads[1]!.answer([]);
    });
    await settle();
    expect(host.reads).toHaveLength(2);
  });

  it('drops the rows of a subject that is retired', async () => {
    const { result } = await reader();
    await rows([{ id: 'a', at: 1000 }, { id: 'b', at: 2000, of: 'two' }]);
    await event({ kind: 'retired', retired: { subjects: [1], sources: [] } });

    expect(result.current.events.map(({ id }) => id)).toEqual(['a']);
  });

  it.each(['denied', 'failed', 'restarted'])('takes its rows with a session that ended %s, and takes no read of before', async (cause) => {
    const { result } = await reader();
    await rows([{ id: 'a', at: 1000 }], { 0: 1 });
    await event({ kind: 'ended', cause });
    await act(async () => {
      host.reads[0]!.answer([frame([{ id: 'late', at: 500 }])]);
    });
    await pass(50);

    expect(result.current.events).toEqual([]);
    expect(result.current.error?.code).toBe(cause === 'denied' ? 'FORBIDDEN' : 'UNAVAILABLE');
    expect(result.current.phase).toBe(cause === 'restarted' ? 'loading' : 'error');
  });

  it('watches a window of rows where the signal does not stream, and takes each answer as the whole of it', async () => {
    host.streams = false;
    const { result } = await reader();
    expect(host.opens).toHaveLength(0);
    expect(host.watches).toMatchObject([{ signals: ['alpha.events'], window: { rows: { order: 'newestFirst' } } }]);
    await send({ type: 'answer', frames: [frame([{ id: 'a', at: 1000 }])], noData: [] });
    await send({ type: 'answer', frames: [frame([{ id: 'b', at: 2000 }])], noData: [] });

    expect(result.current.events.map(({ id }) => id)).toEqual(['b']);
    expect(result.current.phase).toBe('ready');
  });

  it('holds 30,000 rows at most, the oldest gone', async () => {
    const { result } = await reader();
    for (let batch = 0; batch < 4; batch += 1) {
      await rows(Array.from({ length: 8000 }, (_, at) => ({ id: `${String(batch)}:${String(at)}`, at: batch * 8000 + at + 1 })));
    }

    expect(result.current.events).toHaveLength(maxEventRows);
    expect(result.current.events.at(-1)?.at).toBe(2001);
  });

  it('closes its session when the last reader leaves', async () => {
    const first = await reader();
    const second = await reader();
    expect(host.opens).toHaveLength(1);
    first.unmount();
    await settle();
    expect(host.closed).toHaveLength(0);
    second.unmount();
    await settle();
    expect(host.closed).toHaveLength(1);
  });
});
