import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { resetSweep, sweepSessions } from './ids';
import { openSession, type SessionOptions, type SessionPayload, type SessionState } from './session';

// The host here is the bound calls and the topics, which record what the module does in the order it does it. It answers when the test says.
const host = vi.hoisted(() => {
  interface Call { readonly request: Record<string, unknown>; readonly cancelled: () => boolean; readonly resolve: (key: { key: string }) => void; readonly reject: (error: unknown) => void }
  return {
    log: [] as string[],
    watches: [] as Call[],
    topics: new Map<string, (event: { data: string }) => void>(),
    closed: [] as string[],
    acks: [] as Array<readonly [string, number]>,
    sessions: [] as Array<{ session: string }>,
    call(kind: string, request: string) {
      let cancelled = false;
      let resolve!: (key: { key: string }) => void;
      let reject!: (error: unknown) => void;
      const promise = new Promise<{ key: string }>((yes, no) => {
        resolve = yes;
        reject = no;
      });
      const parsed = JSON.parse(request) as Record<string, unknown>;
      this.watches.push({ request: parsed, cancelled: () => cancelled, resolve, reject });
      this.log.push(kind);
      return Object.assign(promise, { cancel: () => { cancelled = true; } });
    },
  };
});

vi.mock('@wailsio/runtime', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  Events: {
    On: (topic: string, handler: (event: { data: string }) => void) => {
      host.log.push('subscribe');
      host.topics.set(topic, handler);
      return () => {
        host.topics.delete(topic);
      };
    },
  },
}));
vi.mock('../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service', () => ({
  Watch: (request: string) => host.call('watch', request),
  Open: (request: string) => host.call('open', request),
  Ack: async (id: string, seq: number) => {
    host.acks.push([id, seq]);
  },
  Close: async (id: string) => {
    host.log.push('close');
    host.closed.push(id);
    // Nobody holds what a page closes after a call that made no session.
    throw new Error('{"code":"NOT_FOUND","detail":"no such session"}');
  },
  ListSessions: async () => {
    host.log.push('list');
    return host.sessions;
  },
}));

const golden = JSON.parse(readFileSync(new URL('../../../../backend/pkg/signals/desktop/testdata/frames/logs-stream.json', import.meta.url), 'utf8')) as { m: Record<string, unknown> };
const KEY = 'a-key-of-32-bytes';

/** The microtasks that the answers of the host run in. */
const settle = async () => {
  for (let turn = 0; turn < 20; turn += 1) {
    await Promise.resolve();
  }
};

interface Seen {
  readonly payloads: SessionPayload[];
  readonly states: SessionState[];
  readonly session: ReturnType<typeof openSession>;
}

async function opened(over: Partial<SessionOptions> = {}): Promise<Seen> {
  const payloads: SessionPayload[] = [];
  const states: SessionState[] = [];
  const session = openSession({
    kind: 'watch',
    request: { subjects: [] },
    onPayload: (payload) => payloads.push(payload),
    onState: (state) => {
      states.push(state);
      host.log.push(state.status);
    },
    ...over,
  });
  await settle();
  return { payloads, states, session };
}

const latest = () => host.watches.at(-1) as (typeof host.watches)[number];
const idOf = (at = -1) => String(host.watches.at(at)?.request.session);
const emit = async (body: Record<string, unknown>, id = idOf()) => {
  host.topics.get(`signals/${id}`)?.({ data: JSON.stringify(body) });
  await settle();
};
const answer = (seq: number) => ({ seq, type: 'answer', frames: [], noData: [] });
const ended = (seq: number, cause: string) => ({ seq, type: 'event', event: { kind: 'ended', cause } });
const answerCall = async (key = '') => {
  latest().resolve({ key });
  await settle();
};
/** The host's error envelope, as a bound call rejects with it. */
const error = (code: string) => new Error(JSON.stringify({ type: 'omniview:resource/refused', title: 'Refused', status: 400, detail: 'refused', code }));

beforeEach(() => {
  vi.useFakeTimers();
  resetSweep();
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  host.log.length = 0;
  host.watches.length = 0;
  host.closed.length = 0;
  host.acks.length = 0;
  host.sessions.length = 0;
  host.topics.clear();
});

describe('a session of the window', () => {
  it('subscribes to its topic before it calls, under an id of its own', async () => {
    await opened();
    await opened();

    expect(host.log.filter((entry) => entry === 'subscribe' || entry === 'watch')).toEqual(['subscribe', 'watch', 'subscribe', 'watch']);
    expect(idOf(0)).not.toBe(idOf(1));
    expect(latest().request).toMatchObject({ subjects: [], session: idOf() });
  });

  it('applies payloads in the order of their numbers while a fetch is slow', async () => {
    const reply = Promise.withResolvers<Response>();
    const fetched = vi.fn(async () => reply.promise);
    vi.stubGlobal('fetch', fetched);
    const { payloads } = await opened({ transport: 'fetch' });
    await answerCall(KEY);

    await emit({ seq: 1, type: 'fetch', bytes: 9_000 });
    await emit(answer(2));
    expect(payloads).toEqual([]);

    reply.resolve(new Response(JSON.stringify(answer(1))));
    await settle();
    await vi.advanceTimersByTimeAsync(0);
    expect(payloads.map((payload) => payload.seq)).toEqual([1, 2]);
  });

  it('holds a fetch notice that comes before the call has given the key, and puts the key in the header alone', async () => {
    const fetched = vi.fn(async (_url: string, _init: RequestInit) => new Response(JSON.stringify(answer(1))));
    vi.stubGlobal('fetch', fetched);
    const { payloads } = await opened({ transport: 'fetch' });

    await emit({ seq: 1, type: 'fetch', bytes: 9_000 });
    expect(fetched).not.toHaveBeenCalled();

    await answerCall(KEY);
    await vi.advanceTimersByTimeAsync(0);
    expect(fetched).toHaveBeenCalledWith(`/_/signals/${idOf()}/1`, expect.objectContaining({ headers: { 'X-Omniview-Signals-Key': KEY } }));
    expect(payloads.map((payload) => payload.seq)).toEqual([1]);
  });

  it('closes after a call it cancelled has settled, and takes NOT_FOUND to say there was none', async () => {
    const { session, states } = await opened();

    session.close();
    expect(latest().cancelled()).toBe(true);
    expect(host.topics.size).toBe(0);
    expect(host.closed, 'not before the host has let go of the call').toEqual([]);
    latest().reject(error('CANCELLED'));
    await settle();

    expect(host.closed).toEqual([idOf()]);
    expect(states.map((state) => state.status)).toEqual(['opening']);
  });

  it('applies nothing after a call that failed, and closes the id', async () => {
    const { payloads, states } = await opened();
    const id = idOf();
    latest().reject(error('INVALID_REQUEST'));
    await settle();
    await emit(answer(1), id);

    expect(payloads).toEqual([]);
    expect(states.at(-1)).toMatchObject({ status: 'failed', error: { code: 'INVALID_REQUEST' } });
    expect(host.topics.size).toBe(0);
    expect(host.closed).toEqual([id]);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('closes an ended watch before it watches again, waiting 1, 2, 4 and at most 30 seconds, and starts again from 1 after an answer', async () => {
    await opened();
    await answerCall();

    for (const [turn, seconds] of [1, 2, 4, 8, 16, 30, 30].entries()) {
      const before = host.watches.length;
      host.log.length = 0;
      await emit(ended(1, turn % 2 === 0 ? 'restarted' : 'reconfigured'));
      expect(host.log.filter((entry) => entry !== 'ended')).toEqual(['close']);
      await vi.advanceTimersByTimeAsync(seconds * 1000 - 1);
      expect(host.watches.length, `not before ${String(seconds)} s`).toBe(before);
      await vi.advanceTimersByTimeAsync(1);
      expect(host.watches.length).toBe(before + 1);
      await answerCall();
    }

    await emit(answer(1));
    await emit(ended(2, 'restarted'));
    const before = host.watches.length;
    await vi.advanceTimersByTimeAsync(1000);
    expect(host.watches.length).toBe(before + 1);
  });

  it('asks again with the same wait while the host is between two plugins', async () => {
    await opened();
    await answerCall();
    await emit(ended(1, 'restarted'));
    await vi.advanceTimersByTimeAsync(1000);
    latest().reject(error('UNAVAILABLE'));
    await settle();

    await vi.advanceTimersByTimeAsync(2000);
    expect(host.watches).toHaveLength(3);
  });

  it.each(['denied', 'failed'])('does not watch a %s watch again until it is asked to', async (cause) => {
    const { session, states } = await opened();
    await answerCall();
    host.log.length = 0;

    await emit(ended(1, cause));
    expect(host.log, 'what is drawn is dropped before the host is called').toEqual(['ended', 'close']);
    await vi.advanceTimersByTimeAsync(600_000);
    expect(host.watches).toHaveLength(1);
    expect(states.at(-1)).toEqual({ status: 'ended', cause });

    session.refresh();
    await settle();
    expect(host.watches).toHaveLength(2);
    expect(idOf()).not.toBe(idOf(0));
  });

  it('says a refused watch is denied', async () => {
    const { states } = await opened();
    latest().reject(error('FORBIDDEN'));
    await settle();

    expect(states.at(-1)).toMatchObject({ status: 'ended', cause: 'denied' });
  });

  it('leaves no listener, timer or acknowledgement once it is closed', async () => {
    const { session, payloads } = await opened({ kind: 'live' });
    await answerCall();
    const id = idOf();
    await emit({ seq: 1, type: 'rows', frames: [] });
    await emit({ seq: 2, type: 'rows', frames: [] });

    session.close();
    await settle();
    await emit({ seq: 3, type: 'rows', frames: [] }, id);
    await vi.advanceTimersByTimeAsync(60_000);

    expect(host.topics.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
    expect(host.acks).toEqual([[id, 1]]);
    expect(payloads).toHaveLength(2);
    expect(host.closed).toEqual([id]);
  });
});

describe('what a session acknowledges', () => {
  it('each answer of a watch, at once', async () => {
    await opened();
    await answerCall();
    await emit(answer(1));
    await emit(answer(2));

    expect(host.acks.map(([, seq]) => seq)).toEqual([1, 2]);
  });

  it('of a live session the first at once, then the highest at most every 250 ms', async () => {
    await opened({ kind: 'live' });
    await answerCall();
    for (let seq = 1; seq <= 5; seq += 1) {
      await emit({ seq, type: 'rows', frames: [] });
    }

    expect(host.acks.map(([, seq]) => seq)).toEqual([1]);
    await vi.advanceTimersByTimeAsync(250);
    expect(host.acks.map(([, seq]) => seq)).toEqual([1, 5]);
    await vi.advanceTimersByTimeAsync(1000);
    expect(host.acks).toHaveLength(2);
  });
});

describe('a live session', () => {
  it('is never opened again by itself', async () => {
    const { states } = await opened({ kind: 'live' });
    await answerCall();
    await emit(ended(1, 'restarted'));
    await vi.advanceTimersByTimeAsync(600_000);

    expect(host.watches).toHaveLength(1);
    expect(host.log).toContain('open');
    expect(states.at(-1)).toEqual({ status: 'ended', cause: 'restarted' });
  });

  it('keeps the tables of its frames, which say only what is new, and lets go of what is retired', async () => {
    const { payloads } = await opened({ kind: 'live' });
    await answerCall();

    await emit({ seq: 1, type: 'rows', frames: [golden], dropped: { 11: 6 } });
    await emit({ seq: 2, type: 'rows', frames: [] });
    const [first, second] = payloads as [Extract<SessionPayload, { type: 'rows' }>, Extract<SessionPayload, { type: 'rows' }>];
    expect([...second.tables.sources.keys()]).toEqual([11]);
    expect([...second.tables.subjects.keys()]).toEqual([7]);
    expect(first.dropped.get(11)).toBe(6);

    await emit({ seq: 3, type: 'event', event: { kind: 'retired', retired: { subjects: [], sources: [11] } } });
    expect([...second.tables.sources.keys()]).toEqual([]);
    expect([...second.tables.subjects.keys()]).toEqual([7]);
  });
});

describe('a payload that cannot be read', () => {
  it.each([
    ['a frame that is not of its kind', { seq: 1, type: 'rows', frames: [{ k: 'logs', v: [1, 0], r: 1, f: [], m: { status: 'ok' } }] }],
    ['no number', { type: 'rows', frames: [] }],
    ['a kind there is not', { seq: 1, type: 'more' }],
  ])('%s ends the session, which is not opened again by itself', async (_, payload) => {
    const { states, payloads } = await opened();
    await answerCall();

    await emit(payload);
    await vi.advanceTimersByTimeAsync(600_000);

    expect(payloads).toEqual([]);
    expect(states.at(-1)).toEqual({ status: 'ended', cause: 'failed' });
    expect(host.watches).toHaveLength(1);
    expect(host.closed).toEqual([idOf()]);
    expect(host.topics.size).toBe(0);
  });

  it('that a fetch could not give says nothing of the key', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('not found', { status: 404 })));
    const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { states } = await opened({ transport: 'fetch' });
    await answerCall(KEY);

    await emit({ seq: 1, type: 'fetch', bytes: 9_000 });
    await vi.advanceTimersByTimeAsync(0);

    expect(states.at(-1)).toEqual({ status: 'ended', cause: 'failed' });
    expect(JSON.stringify([states, logged.mock.calls])).not.toContain(KEY);
    logged.mockRestore();
  });
});

describe('the sessions that a page before this one left', () => {
  it('are closed once for a document, also by a second copy of the module', async () => {
    await sweepSessions();
    vi.resetModules();
    // A second instance of the module is what is tested, which a static import cannot give.
    const copy = await import('./ids');
    await copy.sweepSessions();

    expect(host.log.filter((entry) => entry === 'list')).toEqual(['list']);
  });
  it('are closed once, before any session of this document is called', async () => {
    host.sessions.push({ session: 'stray-1' }, { session: 'stray-2' });

    const swept = sweepSessions();
    await opened();
    await swept;
    await sweepSessions();
    await settle();

    expect(host.closed).toEqual(['stray-1', 'stray-2']);
    expect(host.log.filter((entry) => entry === 'list' || entry === 'close' || entry === 'watch')).toEqual(['list', 'close', 'close', 'watch']);
  });
});
