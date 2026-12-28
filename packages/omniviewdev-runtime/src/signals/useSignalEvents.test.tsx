// @vitest-environment jsdom
import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { resetSweep } from './ids';
import { maxEventRows, useSignalEvents, type SignalEventsOptions } from './useSignalEvents';

const host = vi.hoisted(() => ({
  opens: [] as Array<Record<string, unknown>>,
  watches: [] as Array<Record<string, unknown>>,
  reads: [] as Array<{
    readonly request: Record<string, unknown>;
    readonly answer: (frames: unknown[]) => void;
    readonly fail: (error: unknown) => void;
  }>,
  topics: new Map<string, (event: { data: string }) => void>(),
  closed: [] as string[],
  streams: true,
  catalogs: 0,
  catalog: undefined as Promise<unknown> | undefined,
  cancelThrows: false,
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
    host.catalogs += 1;
    const answered = (host.catalog ?? Promise.resolve()).then(() => ({
      signals: [{ id: 'alpha.events', stream: host.streams }],
      failures: [],
    }));
    host.catalog = undefined;
    return Object.assign(answered, { cancel: () => undefined });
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
    let fail!: (error: unknown) => void;
    const promise = new Promise<{ frames: unknown[] }>((resolve, reject) => {
      answer = (frames) => {
        resolve({ frames });
      };
      fail = reject;
    });
    host.reads.push({ request: JSON.parse(request) as Record<string, unknown>, answer, fail });
    return Object.assign(promise, {
      cancel: () => {
        if (host.cancelThrows) {
          throw new Error('the call cannot be cancelled');
        }
      },
    });
  },
  Ack: async () => undefined,
  Close: async (id: string) => {
    host.closed.push(id);
  },
  ListSessions: async () => [],
}));

/** The entry of the subject table of `name`: `one`, `two`, or `one-again`, which is `one` made anew. */
const subject = (name: string) => ({
  n: ['one', 'two', 'one-again'].indexOf(name),
  pluginId: 'alpha',
  route: { connection: 'a' },
  reference: {
    address: {
      provider: 'alpha',
      authority: 'x',
      type: 'things',
      scope: [],
      id: name === 'two' ? 'two' : 'one',
    },
    incarnation: name,
  },
});

interface Said {
  readonly id: string;
  readonly at: number;
  readonly message?: string;
  readonly of?: string;
  readonly severity?: number;
  readonly count?: number;
}
const frame = (events: readonly Said[], meta: Record<string, unknown> = {}) => {
  let before = 0;
  return {
    k: 'events',
    v: [1, 0],
    r: events.length,
    f: [
      {
        n: 'time',
        t: 'time',
        d: events.map(({ at }) => {
          const delta = at * 1000 - before;
          before = at * 1000;
          return delta;
        }),
      },
      { n: 'last', t: 'time', d: events.map(() => null) },
      { n: 'severity', t: 'enum', v: events.map(({ severity }) => severity ?? 4) },
      { n: 'reason', t: 'string', v: events.map(() => 'BackOff') },
      { n: 'message', t: 'string', v: events.map(({ message, id }) => message ?? id) },
      { n: 'subject', t: 'subject', v: events.map(({ of }) => subject(of ?? 'one').n) },
      { n: 'count', t: 'int', u: 'count', v: events.map(({ count }) => count ?? null) },
      { n: 'id', t: 'string', v: events.map(({ id }) => id) },
      { n: 'origin', t: 'string', v: events.map(() => 'node') },
    ],
    m: {
      status: 'ok',
      source: { pluginId: 'alpha', connectionId: 'a' },
      subjects: [subject('one'), subject('two'), subject('one-again')],
      seq: 1,
      ...meta,
    },
  };
};
/** A frame of no events, which says why. */
const nothing = (status: string) => ({
  k: 'events',
  v: [1, 0],
  r: 0,
  f: [],
  m: { status, source: { pluginId: 'alpha', connectionId: 'a' } },
});
const refusal = (code: string) =>
  new Error(
    JSON.stringify({
      type: 'omniview:signals/refused',
      title: 'Refused',
      status: 403,
      detail: 'refused',
      code,
    }),
  );
const hide = async (hidden: boolean) => {
  Object.defineProperty(document, 'visibilityState', {
    configurable: true,
    value: hidden ? 'hidden' : 'visible',
  });
  await act(async () => {
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await settle();
};
const answerRead = async (at: number, frames: unknown[]) => {
  await act(async () => {
    host.reads[at]!.answer(frames);
  });
  await pass(50);
};
const failRead = async (at: number, code: string) => {
  await act(async () => {
    host.reads[at]!.fail(refusal(code));
  });
  await pass(50);
};
const ids = (hook: { current: { readonly events: ReadonlyArray<{ readonly id: string }> } }) =>
  hook.current.events.map(({ id }) => id);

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
const rows = async (events: readonly Said[], dropped?: Record<string, number>) =>
  send({ type: 'rows', frames: [frame(events)], ...(dropped === undefined ? {} : { dropped }) });
const event = async (said: Record<string, unknown>) => send({ type: 'event', event: said });
/** A session made after another numbers its payloads from the start. */
const opened = async () => {
  await settle();
  seq = 0;
};

const options: SignalEventsOptions = {
  subject: { pluginId: 'alpha', route: { connection: 'a' } },
  signal: 'alpha.events',
};
const reader = async (asked: SignalEventsOptions = options) => {
  const hook = renderHook(() => useSignalEvents(asked));
  await settle();
  return hook;
};

beforeEach(() => {
  vi.useFakeTimers();
  resetSweep();
  seq = 0;
  host.streams = true;
  host.catalogs = 0;
  host.catalog = undefined;
  host.cancelThrows = false;
});
afterEach(async () => {
  // What a reader lets go of after its test must not throw outside of one.
  host.cancelThrows = false;
  cleanup();
  await settle();
  await hide(false);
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
    expect(host.opens).toMatchObject([
      {
        subject: { pluginId: 'alpha', route: { connection: 'a' } },
        signal: 'alpha.events',
        follow: true,
      },
    ]);
    expect(result.current.phase).toBe('loading');

    await rows([
      { id: 'a', at: 1000, count: 1 },
      { id: 'b', at: 2000, severity: 5 },
    ]);
    await event({ kind: 'ready' });
    await rows([
      { id: 'a', at: 3000, count: 2 },
      { id: 'b', at: 1500, message: 'older' },
    ]);

    expect(result.current.phase).toBe('ready');
    expect(result.current.events).toEqual([
      {
        id: 'a',
        at: 3000,
        severity: 'warning',
        reason: 'BackOff',
        message: 'a',
        count: 2,
        subject: 'one',
      },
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
      host.reads[0]!.answer([
        frame([
          { id: 'lost', at: 500 },
          { id: 'a', at: 900, message: 'older' },
        ]),
      ]);
    });
    await pass(50);

    expect(host.reads).toHaveLength(2);
    expect(result.current.events.map(({ id, message }) => `${id} ${message}`)).toEqual([
      'a a',
      'lost lost',
    ]);
    await act(async () => {
      host.reads[1]!.answer([]);
    });
    await settle();
    expect(host.reads).toHaveLength(2);
  });

  it('drops the rows of a subject that is retired', async () => {
    const { result } = await reader();
    await rows([
      { id: 'a', at: 1000 },
      { id: 'b', at: 2000, of: 'two' },
    ]);
    await event({ kind: 'retired', retired: { subjects: [1], sources: [] } });

    expect(result.current.events.map(({ id }) => id)).toEqual(['a']);
  });

  it.each(['denied', 'failed', 'restarted', 'reconfigured'])(
    'takes its rows with a session that ended %s, says it is over and takes no read of before',
    async (cause) => {
      const { result } = await reader();
      await rows([{ id: 'a', at: 1000 }], { 0: 1 });
      await event({ kind: 'ended', cause });
      await act(async () => {
        host.reads[0]!.answer([frame([{ id: 'late', at: 500 }])]);
      });
      await pass(50);

      expect(result.current.events).toEqual([]);
      expect(result.current.error?.code).toBe(cause === 'denied' ? 'FORBIDDEN' : 'UNAVAILABLE');
      expect(result.current.phase).toBe('error');
    },
  );

  it('takes its rows, and asks no more, when the read for what was dropped is refused for access', async () => {
    const { result } = await reader();
    await rows([{ id: 'private', at: 1000 }], { 0: 1 });
    await event({ kind: 'ready' });
    await rows([], { 0: 1 });
    await failRead(0, 'FORBIDDEN');

    expect(result.current.events).toEqual([]);
    expect([result.current.phase, result.current.error?.code]).toEqual(['error', 'FORBIDDEN']);
    expect(host.reads).toHaveLength(1);
    expect(host.closed).toHaveLength(1);
  });

  it('says a frame of no events that is denied as an error, its rows gone', async () => {
    const { result } = await reader();
    await rows([{ id: 'a', at: 1000 }]);
    await send({ type: 'rows', frames: [nothing('denied')] });

    expect(result.current.events).toEqual([]);
    expect([result.current.phase, result.current.error?.code]).toEqual(['error', 'FORBIDDEN']);
  });

  it('has its rows gone before it lets go of what a denial ends', async () => {
    const { result } = await reader();
    await rows([{ id: 'private', at: 1000 }], { 0: 1 });
    host.cancelThrows = true;
    await event({ kind: 'ended', cause: 'denied' });

    expect(result.current.events).toEqual([]);
    expect(result.current.error?.code).toBe('FORBIDDEN');
  });

  it.each(['failed', 'unsupported'])(
    'goes on following when the read after a drop, or a frame, says %s, and says that events are missing',
    async (status) => {
      const { result } = await reader();
      await rows([{ id: 'a', at: 1000 }], { 0: 1 });
      await event({ kind: 'ready' });
      await answerRead(0, [nothing(status)]);
      expect([result.current.phase, result.current.incomplete, ids(result)]).toEqual([
        'ready',
        true,
        ['a'],
      ]);

      await send({ type: 'rows', frames: [nothing(status)] });
      await rows([{ id: 'b', at: 2000 }]);
      expect([result.current.phase, ids(result), host.closed.length]).toEqual([
        'ready',
        ['b', 'a'],
        0,
      ]);
    },
  );

  it('shows the error of a watch and keeps its rows and its session, until an answer is good again', async () => {
    host.streams = false;
    const { result } = await reader();
    await send({ type: 'answer', frames: [frame([{ id: 'a', at: 1000 }])], noData: [] });
    await send({ type: 'answer', frames: [nothing('failed')], noData: [] });
    expect([
      result.current.phase,
      result.current.error?.code,
      ids(result),
      host.closed.length,
    ]).toEqual(['error', 'UNAVAILABLE', ['a'], 0]);

    await send({ type: 'answer', frames: [frame([{ id: 'b', at: 2000 }])], noData: [] });
    expect([result.current.phase, result.current.error, ids(result)]).toEqual([
      'ready',
      undefined,
      ['b'],
    ]);
  });

  it('does not count the rows of the session before against those of the new one', async () => {
    const { result } = await reader();
    for (let batch = 0; batch < 4; batch += 1) {
      await rows(
        Array.from({ length: 8000 }, (_, at) => ({
          id: `${String(batch)}:${String(at)}`,
          at: 1000 + batch * 8000 + at,
        })),
      );
    }
    await hide(true);
    await hide(false);
    await opened();

    await rows([{ id: 'older', at: 1 }]);
    await event({ kind: 'ready' });

    expect(ids(result)).toEqual(['older']);
  });

  it('does not let a read bring back the rows of a subject retired while it was asked, though the subject is told of again', async () => {
    const { result } = await reader();
    await rows([{ id: 'old', at: 1000 }], { 0: 1 });
    await event({ kind: 'retired', retired: { subjects: [0], sources: [] } });
    await rows([{ id: 'new', at: 2000 }]);
    await answerRead(0, [frame([{ id: 'old', at: 1000 }])]);

    expect(ids(result)).toEqual(['new']);
  });

  it('takes what a read asked after a retirement says', async () => {
    const { result } = await reader();
    await rows([{ id: 'a', at: 1000 }]);
    await event({ kind: 'retired', retired: { subjects: [0], sources: [] } });
    await send({ type: 'rows', frames: [], dropped: { 0: 1 } });
    await answerRead(0, [frame([{ id: 'again', at: 2000 }])]);

    expect(ids(result)).toEqual(['again']);
  });

  it('takes nothing after the source ended, and says that what was dropped was not read', async () => {
    const { result } = await reader();
    await rows([{ id: 'a', at: 1000 }], { 0: 1 });
    await event({ kind: 'ended', cause: 'completed' });
    await answerRead(0, [frame([{ id: 'late', at: 500 }])]);

    expect([result.current.phase, result.current.incomplete, ids(result)]).toEqual([
      'ended',
      true,
      ['a'],
    ]);
  });

  it('says a status of the read after a drop, and of the answer of a watch, as it says one of the session', async () => {
    const live = await reader();
    await rows([{ id: 'a', at: 1000 }], { 0: 1 });
    await answerRead(0, [nothing('denied')]);
    expect([live.result.current.phase, live.result.current.error?.code, ids(live.result)]).toEqual([
      'error',
      'FORBIDDEN',
      [],
    ]);
    live.unmount();
    await settle();

    host.streams = false;
    seq = 0;
    host.opens.length = 0;
    const watched = await reader();
    await send({ type: 'answer', frames: [nothing('denied')], noData: [] });
    expect([watched.result.current.phase, watched.result.current.error?.code]).toEqual([
      'error',
      'FORBIDDEN',
    ]);
  });

  it('keeps out of a read what was retired while it was read, and keeps the resource that was made anew', async () => {
    const { result } = await reader();
    await rows(
      [
        { id: 'old', at: 1000 },
        { id: 'new', at: 2000, of: 'one-again' },
      ],
      { 0: 1 },
    );
    await event({ kind: 'retired', retired: { subjects: [0], sources: [] } });
    await answerRead(0, [
      frame([
        { id: 'old', at: 1000 },
        { id: 'older', at: 500 },
      ]),
    ]);

    expect(ids(result)).toEqual(['new']);
  });

  it('keeps what the session said over what a read says of the same moment', async () => {
    const { result } = await reader();
    await rows([{ id: 'a', at: 1000, count: 2 }], { 0: 1 });
    await rows([{ id: 'a', at: 1000, count: 3 }]);
    await answerRead(0, [frame([{ id: 'a', at: 1000, count: 2 }])]);

    expect(result.current.events[0]?.count).toBe(3);
  });

  it('takes no answer of a session that ended with its window hidden, and keeps what both hold', async () => {
    const { result } = await reader();
    await rows(
      [
        { id: 'kept', at: 1000 },
        { id: 'gone', at: 500 },
      ],
      { 0: 1 },
    );
    await event({ kind: 'ready' });
    const kept = result.current.events[0];

    await hide(true);
    expect(host.closed).toHaveLength(1);
    await hide(false);
    await opened();
    expect(host.opens).toHaveLength(2);
    await answerRead(0, [frame([{ id: 'stale', at: 700 }])]);
    expect(ids(result)).toEqual(['kept', 'gone']);
    expect(result.current.phase).toBe('loading');

    await rows([{ id: 'kept', at: 1000 }]);
    await event({ kind: 'ready' });
    expect(ids(result)).toEqual(['kept']);
    expect(result.current.events[0]).toBe(kept);
  });

  it('opens nothing in a hidden window until it is seen', async () => {
    await hide(true);
    const { result } = await reader();
    expect([host.catalogs, host.opens.length, result.current.phase]).toEqual([0, 0, 'loading']);
    await hide(false);
    expect([host.catalogs, host.opens.length]).toEqual([1, 1]);
  });

  it('asks the catalogue again when it is refreshed after the catalogue failed', async () => {
    host.catalog = Promise.reject(refusal('UNAVAILABLE'));
    host.catalog.catch(() => undefined);
    const { result } = await reader();
    expect([result.current.phase, host.opens.length]).toEqual(['error', 0]);

    act(() => {
      result.current.refresh();
    });
    await settle();

    expect([host.catalogs, host.opens.length, result.current.phase]).toEqual([2, 1, 'loading']);
  });

  it('opens a new session when it is refreshed after one ended, and takes no read of the former', async () => {
    const { result } = await reader();
    await rows([{ id: 'a', at: 1000 }], { 0: 1 });
    await event({ kind: 'ended', cause: 'restarted' });
    act(() => {
      result.current.refresh();
    });
    await opened();
    await answerRead(0, [frame([{ id: 'stale', at: 700 }])]);

    expect([host.opens.length, result.current.phase, ids(result)]).toEqual([2, 'loading', []]);
  });

  it('says that events are missing when the read for them fails, or a window is cut', async () => {
    const live = await reader();
    await rows([{ id: 'a', at: 1000 }], { 0: 1 });
    expect(live.result.current.incomplete).toBe(false);
    await failRead(0, 'UNAVAILABLE');
    expect([live.result.current.incomplete, ids(live.result)]).toEqual([true, ['a']]);
    live.unmount();
    await settle();

    host.streams = false;
    seq = 0;
    host.opens.length = 0;
    const watched = await reader();
    await send({
      type: 'answer',
      frames: [
        frame([{ id: 'a', at: 1000 }], { truncated: { truncated: true, causes: ['rows'] } }),
      ],
      noData: [],
    });
    expect(watched.result.current.incomplete).toBe(true);
  });

  it('says a severity that the source did not give as unknown', async () => {
    const { result } = await reader();
    await rows([{ id: 'a', at: 1000, severity: 0 }]);
    expect(result.current.events[0]?.severity).toBe('unknown');
  });

  it('refuses a subject whose reference is not there yet, and asks nothing', async () => {
    const { result } = await reader({
      ...options,
      subject: { route: { connection: 'a' }, pluginId: 'alpha', reference: undefined },
    });
    expect([result.current.phase, result.current.error?.code, host.catalogs]).toEqual([
      'error',
      'INVALID_REQUEST',
      0,
    ]);
  });

  it('asks nothing while it is not enabled', async () => {
    const { result } = await reader({ ...options, enabled: false });
    expect([result.current.phase, host.catalogs]).toEqual(['idle', 0]);
  });

  it('opens no session for a reader that left before the catalogue answered', async () => {
    let answer!: () => void;
    host.catalog = new Promise<void>((resolve) => {
      answer = resolve;
    });
    const hook = await reader();
    hook.unmount();
    await settle();
    answer();
    await settle();

    expect(host.opens).toHaveLength(0);
  });

  it('watches a window of rows where the signal does not stream, and takes each answer as the whole of it', async () => {
    host.streams = false;
    const { result } = await reader();
    expect(host.opens).toHaveLength(0);
    expect(host.watches).toMatchObject([
      { signals: ['alpha.events'], window: { rows: { order: 'newestFirst' } } },
    ]);
    await send({ type: 'answer', frames: [frame([{ id: 'a', at: 1000 }])], noData: [] });
    await send({ type: 'answer', frames: [frame([{ id: 'b', at: 2000 }])], noData: [] });

    expect(result.current.events.map(({ id }) => id)).toEqual(['b']);
    expect(result.current.phase).toBe('ready');
  });

  it('holds 30,000 rows at most, the oldest gone', async () => {
    const { result } = await reader();
    for (let batch = 0; batch < 4; batch += 1) {
      await rows(
        Array.from({ length: 8000 }, (_, at) => ({
          id: `${String(batch)}:${String(at)}`,
          at: batch * 8000 + at + 1,
        })),
      );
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
