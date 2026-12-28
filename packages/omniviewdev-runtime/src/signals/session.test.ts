import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { resetSweep, sweepSessions } from './ids';
import {
  openSession,
  type SessionOptions,
  type SessionPayload,
  type SessionState,
} from './session';

// The host here is the bound calls and the topics, which record what the module does in the order it does it. It answers when the test says.
const host = vi.hoisted(() => {
  interface Call {
    readonly request: Record<string, unknown>;
    readonly cancelled: () => boolean;
    readonly resolve: (key: { key: string }) => void;
    readonly reject: (error: unknown) => void;
  }
  return {
    log: [] as string[],
    watches: [] as Call[],
    topics: new Map<string, (event: { data: string }) => void>(),
    closed: [] as string[],
    acks: [] as Array<readonly [string, number]>,
    ackError: undefined as Error | undefined,
    closeFailures: [] as Error[],
    reconnects: new Set<() => void>(),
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
      // As Wails' `CancellablePromise`: a cancellation rejects at once, whatever the host then does with the call.
      return Object.assign(promise, {
        cancel: () => {
          cancelled = true;
          reject(new Error('CancelError'));
        },
      });
    },
  };
});

vi.mock('../eventsReconnect', () => ({
  onEventsReconnect: (listener: () => void) => {
    host.reconnects.add(listener);
    return () => host.reconnects.delete(listener);
  },
}));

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
    if (host.ackError) {
      throw host.ackError;
    }
  },
  Close: async (id: string) => {
    host.log.push('close');
    host.closed.push(id);
    const failure = host.closeFailures.shift();
    if (failure) {
      throw failure;
    }
    // Nobody holds what a page closes after a call that made no session.
    throw error('NOT_FOUND');
  },
  ListSessions: async () => {
    host.log.push('list');
    return host.sessions;
  },
}));

const golden = JSON.parse(
  readFileSync(
    new URL(
      '../../../../backend/pkg/signals/desktop/testdata/frames/logs-stream.json',
      import.meta.url,
    ),
    'utf8',
  ),
) as { m: Record<string, unknown> };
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
    request: () => ({ subjects: [] }),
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
const ended = (seq: number, cause: string) => ({
  seq,
  type: 'event',
  event: { kind: 'ended', cause },
});
const answerCall = async (key = '') => {
  latest().resolve({ key });
  await settle();
};
/** The host's error envelope, as a bound call rejects with it. */
const error = (code: string) =>
  new Error(
    JSON.stringify({
      type: 'omniview:resource/refused',
      title: 'Refused',
      status: 400,
      detail: 'refused',
      code,
    }),
  );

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
  host.ackError = undefined;
  host.closeFailures.length = 0;
  host.reconnects.clear();
  host.sessions.length = 0;
  host.topics.clear();
});

describe('a session of the window', () => {
  it('subscribes to its topic before it calls, under an id of its own', async () => {
    await opened();
    await opened();

    expect(host.log.filter((entry) => entry === 'subscribe' || entry === 'watch')).toEqual([
      'subscribe',
      'watch',
      'subscribe',
      'watch',
    ]);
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
    const fetched = vi.fn(
      async (_url: string, _init: RequestInit) => new Response(JSON.stringify(answer(1))),
    );
    vi.stubGlobal('fetch', fetched);
    const { payloads } = await opened({ transport: 'fetch' });

    await emit({ seq: 1, type: 'fetch', bytes: 9_000 });
    expect(fetched).not.toHaveBeenCalled();

    await answerCall(KEY);
    await vi.advanceTimersByTimeAsync(0);
    expect(fetched).toHaveBeenCalledWith(
      `/_/signals/${idOf()}/1`,
      expect.objectContaining({ headers: { 'X-Omniview-Signals-Key': KEY } }),
    );
    expect(payloads.map((payload) => payload.seq)).toEqual([1]);
  });

  it('cancels no call: it closes at once, and again when the call has answered', async () => {
    const { session, states } = await opened();

    session.close();
    await settle();
    expect(latest().cancelled()).toBe(false);
    expect(host.topics.size).toBe(0);
    expect(host.closed).toEqual([idOf()]);
    await answerCall();

    expect(host.closed, 'the host made the session after the first close').toEqual([
      idOf(),
      idOf(),
    ]);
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

  it.each(['denied', 'failed'])(
    'does not watch a %s watch again until it is asked to',
    async (cause) => {
      const { session, states } = await opened();
      await answerCall();
      host.log.length = 0;

      await emit(ended(1, cause));
      expect(host.log, 'what is drawn is dropped before the host is called').toEqual([
        'ended',
        'close',
      ]);
      await vi.advanceTimersByTimeAsync(600_000);
      expect(host.watches).toHaveLength(1);
      expect(states.at(-1)).toEqual({ status: 'ended', cause });

      session.refresh();
      await settle();
      expect(host.watches).toHaveLength(2);
      expect(idOf()).not.toBe(idOf(0));
    },
  );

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

describe('the one life of a session', () => {
  it('opens nothing again before the last attempt is released, also when it is asked to', async () => {
    const { session } = await opened();
    await emit(ended(1, 'denied'));

    session.refresh();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(host.watches).toHaveLength(1);

    await answerCall();
    expect(host.watches).toHaveLength(2);
    expect(host.closed).toEqual([idOf(0), idOf(0)]);
  });

  it('keeps retrying when it is refreshed between two attempts', async () => {
    const { session } = await opened();
    await answerCall();
    await emit(ended(1, 'restarted'));
    session.refresh();
    await settle();
    expect(host.watches).toHaveLength(2);
    latest().reject(error('NOT_FOUND'));
    await settle();

    await vi.advanceTimersByTimeAsync(2000);
    expect(host.watches).toHaveLength(3);
  });

  it('holds what comes before the call has answered, and gives the reason of a refusal, also after an end', async () => {
    const { payloads, states } = await opened();
    await emit(answer(1));
    await emit(ended(2, 'closed'));
    expect(payloads).toEqual([]);
    expect(states.map((state) => state.status)).toEqual(['opening']);

    latest().reject(error('RESOURCE_LIMIT'));
    await settle();

    expect(payloads).toEqual([]);
    expect(states.at(-1)).toMatchObject({ status: 'failed', error: { code: 'RESOURCE_LIMIT' } });
  });

  it('applies what it held once the call has answered', async () => {
    const { payloads } = await opened();
    await emit(answer(1));
    await answerCall();

    expect(payloads.map((payload) => payload.seq)).toEqual([1]);
  });

  it('acts on a denial as it arrives, before the call has answered and out of order', async () => {
    const { states } = await opened();
    await emit(ended(9, 'denied'));

    expect(states.at(-1)).toEqual({ status: 'ended', cause: 'denied' });
  });

  it.each(['NOT_FOUND', 'CONNECTION_NOT_STARTED', 'PROVIDER_ERROR', 'UNAVAILABLE'])(
    'keeps watching again after a refusal of %s',
    async (code) => {
      await opened();
      await answerCall();
      await emit(ended(1, 'restarted'));
      await vi.advanceTimersByTimeAsync(1000);
      latest().reject(error(code));
      await settle();

      await vi.advanceTimersByTimeAsync(2000);
      expect(host.watches).toHaveLength(3);
    },
  );

  it.each(['INVALID_REQUEST', 'UNSUPPORTED', 'RESOURCE_LIMIT', 'FORBIDDEN'])(
    'stops watching again after a refusal of %s',
    async (code) => {
      await opened();
      await answerCall();
      await emit(ended(1, 'restarted'));
      await vi.advanceTimersByTimeAsync(1000);
      latest().reject(error(code));
      await settle();

      await vi.advanceTimersByTimeAsync(600_000);
      expect(host.watches).toHaveLength(2);
    },
  );

  it('asks for its request anew at each attempt', async () => {
    let from = 0;
    await opened({ request: () => ({ from: ++from }) });
    await answerCall();
    await emit(ended(1, 'restarted'));
    await vi.advanceTimersByTimeAsync(1000);

    expect(host.watches.map((call) => call.request.from)).toEqual([1, 2]);
  });

  it('watches again when an acknowledgement fails', async () => {
    const { states } = await opened();
    await answerCall();
    host.ackError = error('UNAVAILABLE');
    await emit(answer(1));

    expect(states.at(-1)).toEqual({ status: 'ended', cause: 'restarted' });
    await vi.advanceTimersByTimeAsync(1000);
    expect(host.watches).toHaveLength(2);
  });

  it('says a live session ended when the host no longer holds it, and not for another failure of an acknowledgement', async () => {
    const { states } = await opened({ kind: 'live' });
    await answerCall();
    host.ackError = error('UNAVAILABLE');
    await emit({ seq: 1, type: 'rows', frames: [] });
    expect(states.at(-1)).toEqual({ status: 'open' });

    host.ackError = error('NOT_FOUND');
    await vi.advanceTimersByTimeAsync(1000);
    await emit({ seq: 2, type: 'rows', frames: [] });
    await vi.advanceTimersByTimeAsync(600_000);

    expect(states.at(-1)).toEqual({ status: 'ended', cause: 'failed' });
    expect(host.watches).toHaveLength(1);
  });

  it.each([
    ['watch', 'restarted'],
    ['live', 'failed'],
  ] as const)('ends a %s session when a number stays missing', async (kind, cause) => {
    let lost: (() => void) | undefined;
    const { states, payloads } = await opened({
      kind,
      gapClock: (run) => {
        lost = run;
        return () => {
          lost = undefined;
        };
      },
    });
    await answerCall();
    await emit(kind === 'watch' ? answer(2) : { seq: 2, type: 'rows', frames: [] });
    expect(lost).toBeDefined();
    lost?.();
    await settle();

    expect(payloads).toEqual([]);
    expect(states.at(-1)).toEqual({ status: 'ended', cause });
  });

  it('forgets a gap that is filled, and takes a slow fetch for none', async () => {
    let waiting = 0;
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Promise<Response>(() => undefined)),
    );
    await opened({
      transport: 'fetch',
      gapClock: () => {
        waiting += 1;
        return () => {
          waiting -= 1;
        };
      },
    });
    await answerCall(KEY);
    await emit(answer(2));
    expect(waiting).toBe(1);
    await emit({ seq: 1, type: 'fetch', bytes: 9_000 });

    expect(waiting).toBe(0);
  });

  const reconnect = async () => {
    for (const listener of [...host.reconnects]) {
      listener();
    }

    await settle();
  };

  it.each([
    ['watch', 'restarted'],
    ['live', 'failed'],
  ] as const)('ends a %s session when the events connection comes back', async (kind, cause) => {
    const { states } = await opened({ kind });
    await answerCall();
    await emit(kind === 'watch' ? answer(1) : { seq: 1, type: 'rows', frames: [] });

    await reconnect();
    expect(states.at(-1)).toEqual({ status: 'ended', cause });
    expect(host.reconnects.size).toBe(0);
  });

  it('takes the first events connection for no loss of a live session that has been sent nothing', async () => {
    const { states } = await opened({ kind: 'live' });
    await answerCall();

    await reconnect();

    expect(states.at(-1)).toEqual({ status: 'open' });
  });

  it('closes again, after a wait, until the host has let go, and starts nothing meanwhile', async () => {
    await opened();
    await answerCall();
    host.closeFailures.push(error('UNAVAILABLE'), error('UNAVAILABLE'));
    await emit(ended(1, 'restarted'));
    await vi.advanceTimersByTimeAsync(999);
    expect(host.closed).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(host.closed).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(1999);
    expect(host.watches).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(host.closed).toEqual([idOf(0), idOf(0), idOf(0)]);

    await vi.advanceTimersByTimeAsync(1000);
    expect(host.watches).toHaveLength(2);
  });

  it('sends the last number of a live session again when the host did not take it', async () => {
    const { states } = await opened({ kind: 'live' });
    await answerCall();
    host.ackError = error('UNAVAILABLE');
    await emit({ seq: 1, type: 'rows', frames: [] });
    await vi.advanceTimersByTimeAsync(999);
    expect(host.acks).toHaveLength(1);
    host.ackError = undefined;
    await vi.advanceTimersByTimeAsync(1);

    expect(host.acks.map(([, seq]) => seq)).toEqual([1, 1]);
    await vi.advanceTimersByTimeAsync(600_000);
    expect(host.acks).toHaveLength(2);
    expect(states.at(-1)).toEqual({ status: 'open' });
  });

  it('ends a live session whose acknowledgements keep failing', async () => {
    const { states } = await opened({ kind: 'live' });
    await answerCall();
    host.ackError = error('UNAVAILABLE');
    await emit({ seq: 1, type: 'rows', frames: [] });
    await vi.advanceTimersByTimeAsync(31_000);

    expect(states.at(-1)).toEqual({ status: 'ended', cause: 'failed' });
    expect(host.acks).toHaveLength(6);
  });

  it('calls nothing when asking for the request closes it', async () => {
    let asked = false;
    const session = openSession({
      kind: 'watch',
      request: () => {
        asked = true;
        session.close();
        return {};
      },
      onPayload: () => undefined,
      onState: () => undefined,
    });
    await settle();

    expect(asked).toBe(true);
    expect(host.watches).toHaveLength(0);
  });

  it('keeps no refresh that came while it was open for the next end', async () => {
    const { session } = await opened();
    await answerCall();
    session.refresh();
    await emit(ended(1, 'denied'));
    await vi.advanceTimersByTimeAsync(600_000);

    expect(host.watches).toHaveLength(1);
  });

  it('does not retry a first call by itself, also when the refusal can pass', async () => {
    const { states } = await opened();
    latest().reject(error('UNAVAILABLE'));
    await settle();
    await vi.advanceTimersByTimeAsync(600_000);

    expect(host.watches).toHaveLength(1);
    expect(states.at(-1)).toMatchObject({ status: 'failed' });
  });

  it('waits 5 seconds for a missing number', async () => {
    const { states } = await opened();
    await answerCall();
    await emit(answer(2));
    await vi.advanceTimersByTimeAsync(4999);
    expect(states.at(-1)).toEqual({ status: 'open' });
    await vi.advanceTimersByTimeAsync(1);

    expect(states.at(-1)).toEqual({ status: 'ended', cause: 'restarted' });
  });

  it('lets go of what is retired after its consumer has heard of it', async () => {
    let held: number[] = [];
    await opened({
      kind: 'live',
      onPayload: (payload) => {
        if (payload.type === 'event') {
          held = [...payload.tables.sources.keys()];
        }
      },
    });
    await answerCall();
    await emit({ seq: 1, type: 'rows', frames: [golden] });
    await emit({
      seq: 2,
      type: 'event',
      event: { kind: 'retired', retired: { subjects: [], sources: [11] } },
    });

    expect(held).toEqual([11]);
  });

  it('releases a session whose consumer throws', async () => {
    const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { states } = await opened({
      onPayload: () => {
        throw new Error('consumer');
      },
    });
    await answerCall();
    await emit(answer(1));

    expect(states.at(-1)).toEqual({ status: 'ended', cause: 'failed' });
    expect(host.closed).toEqual([idOf()]);
    logged.mockRestore();
  });

  it('aborts its fetches when it is closed, and starts none after', async () => {
    const fetched = vi.fn(
      async (_url: string, _init: RequestInit) => new Promise<Response>(() => undefined),
    );
    vi.stubGlobal('fetch', fetched);
    const { session } = await opened({ transport: 'fetch' });
    await answerCall(KEY);
    await emit({ seq: 1, type: 'fetch', bytes: 9_000 });
    const [, init] = fetched.mock.calls[0]!;

    session.close();
    await settle();

    expect(init.signal?.aborted).toBe(true);
    expect(fetched).toHaveBeenCalledOnce();
  });

  it('leaves no timer when it is closed between two attempts', async () => {
    const { session } = await opened();
    await answerCall();
    await emit(ended(1, 'restarted'));
    session.close();
    await settle();

    expect(vi.getTimerCount()).toBe(0);
  });

  it('calls nothing when it is closed before the sweep has answered', async () => {
    const session = openSession({
      kind: 'watch',
      request: () => ({}),
      onPayload: () => undefined,
      onState: () => undefined,
    });
    session.close();
    await settle();

    expect(host.watches).toHaveLength(0);
    expect(host.closed).toEqual([]);
  });

  it('watches nothing again when it is closed while the ended attempt is released', async () => {
    const { session } = await opened();
    await emit(ended(1, 'denied'));
    session.close();
    await answerCall();
    await vi.advanceTimersByTimeAsync(600_000);

    expect(host.watches).toHaveLength(1);
  });

  it('is not opened again by a refresh while it is open', async () => {
    const { session } = await opened();
    await answerCall();
    session.refresh();
    await settle();

    expect(host.watches).toHaveLength(1);
  });

  it('ends when a fetched payload has another number than its notice', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response(JSON.stringify(answer(2)))),
    );
    const { states, payloads } = await opened({ transport: 'fetch' });
    await answerCall(KEY);
    await emit({ seq: 1, type: 'fetch', bytes: 9_000 });
    await vi.advanceTimersByTimeAsync(0);

    expect(payloads).toEqual([]);
    expect(states.at(-1)).toEqual({ status: 'ended', cause: 'failed' });
  });

  it('ends when the tables grow past their bound', async () => {
    const { states } = await opened({ kind: 'live' });
    await answerCall();
    for (let seq = 1; seq <= 5; seq += 1) {
      const sources = Array.from({ length: 4096 }, (_, at) => ({ n: (seq - 1) * 4096 + at }));
      await emit({ seq, type: 'rows', frames: [{ ...golden, m: { ...golden.m, sources } }] });
      expect(states.at(-1)?.status).toBe(seq < 5 ? 'open' : 'ended');
    }
  });
});

describe('a session that is held', () => {
  it('opens nothing when it is held as a retry says it is opening', async () => {
    let openings = 0;
    let session: ReturnType<typeof openSession> | undefined;
    session = openSession({
      kind: 'watch',
      request: () => ({}),
      onPayload: () => undefined,
      onState: (state) => {
        if (state.status === 'opening' && ++openings === 2) {
          session?.hold(true);
        }
      },
    });
    await settle();
    await answerCall();
    await emit(ended(1, 'restarted'));
    await vi.advanceTimersByTimeAsync(1000);
    await settle();

    expect(openings).toBe(2);
    expect(host.watches).toHaveLength(1);
    session.close();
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
  const report = (seq: number, event: Record<string, unknown>) => ({ seq, type: 'event', event });

  it('keeps the last report of every source and the last summary of what came before the answer, however many it replaced', async () => {
    const { payloads } = await opened({ kind: 'live' });
    await emit(report(1, { kind: 'summary', summary: { streaming: 5 } }));
    for (const [index, id] of ['a', 'b', 'c', 'd', 'e'].entries()) {
      await emit(report(2 + index, { kind: 'source', source: { id } }));
    }
    for (let seq = 7; seq <= 121; seq += 1) {
      await emit(report(seq, { kind: 'source', source: { id: 'busy', state: String(seq) } }));
    }
    await answerCall();

    const events = payloads.flatMap((payload) => (payload.type === 'event' ? [payload.event] : []));
    const said = events.flatMap((event) =>
      event.kind === 'source' ? [event.source as unknown as { id: string; state?: string }] : [],
    );
    expect(events.filter((event) => event.kind === 'summary')).toHaveLength(1);
    expect([...new Set(said.map((source) => source.id))]).toEqual([
      'a',
      'b',
      'c',
      'd',
      'e',
      'busy',
    ]);
    expect(said.at(-1)?.state).toBe('121');
    // Only what is over the bound is let go of.
    expect(
      events.filter((event) => event.kind === 'source' || event.kind === 'summary'),
    ).toHaveLength(100);
  });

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
    const [first, second] = payloads as [
      Extract<SessionPayload, { type: 'rows' }>,
      Extract<SessionPayload, { type: 'rows' }>,
    ];
    expect([...second.tables.sources.keys()]).toEqual([11]);
    expect([...second.tables.subjects.keys()]).toEqual([7]);
    expect(first.dropped.get(11)).toBe(6);

    await emit({
      seq: 3,
      type: 'event',
      event: { kind: 'retired', retired: { subjects: [], sources: [11] } },
    });
    expect([...second.tables.sources.keys()]).toEqual([]);
    expect([...second.tables.subjects.keys()]).toEqual([7]);
  });
});

describe('a payload that cannot be read', () => {
  it.each([
    [
      'a frame that is not of its kind',
      {
        seq: 1,
        type: 'rows',
        frames: [{ k: 'logs', v: [1, 0], r: 1, f: [], m: { status: 'ok' } }],
      },
    ],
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

  it.each([
    ['watch', 'restarted'],
    ['live', 'failed'],
  ] as const)(
    'that a fetch could not give a %s session says nothing of the key',
    async (kind, cause) => {
      vi.stubGlobal(
        'fetch',
        vi.fn(async () => new Response('not found', { status: 404 })),
      );
      const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
      const { states } = await opened({ kind, transport: 'fetch' });
      await answerCall(KEY);

      await emit({ seq: 1, type: 'fetch', bytes: 9_000 });
      await vi.advanceTimersByTimeAsync(0);

      expect(states.at(-1)).toEqual({ status: 'ended', cause });
      expect(JSON.stringify([states, logged.mock.calls])).not.toContain(KEY);
      logged.mockRestore();
    },
  );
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
    expect(
      host.log.filter((entry) => entry === 'list' || entry === 'close' || entry === 'watch'),
    ).toEqual(['list', 'close', 'close', 'watch']);
  });
});
