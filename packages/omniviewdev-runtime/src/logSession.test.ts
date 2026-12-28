// The log session of contract v2 (`openLogSession`): a store of the lines and the status of one session, over a transport the test drives: the service's calls it settles by hand (the bindings are replaced) and the two topics
// of a session it emits on, with a count of the listeners that are live. The catalog calls are in `logSessionSources.test.ts`; the wire's own functions in `logSessionWire.test.ts`.
import { act, render } from '@testing-library/react';
import type * as WailsRuntime from '@wailsio/runtime';
import { CancellablePromise } from '@wailsio/runtime/cancellable';
import { createElement, Profiler, useSyncExternalStore } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { openLogSession } from './logSession';
import type { LogSession, LogSessionOpenOptions, LogSessionOpenRequest } from './logSessionTypes';

type Listener = (event: { data: unknown }) => void;
const transport = vi.hoisted(() => ({
  listeners: new Map<string, Set<(event: { data: unknown }) => void>>(),
  create: vi.fn<(plugin: string, connection: string, encoded: string) => unknown>(),
  close: vi.fn<(plugin: string, connection: string, session: string) => unknown>(() =>
    Promise.resolve(),
  ),
  supported: vi.fn<(plugin: string) => unknown>(() => Promise.resolve([])),
  listSources:
    vi.fn<(plugin: string, connection: string, session: string, encoded: string) => unknown>(),
  listFacets:
    vi.fn<(plugin: string, connection: string, session: string, encoded: string) => unknown>(),
  update:
    vi.fn<(plugin: string, connection: string, session: string, encoded: string) => unknown>(),
  ack: vi.fn<(plugin: string, connection: string, session: string, seq: number) => unknown>(() =>
    Promise.resolve(),
  ),
}));
vi.mock(
  './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/logsv2/servicewrapper',
  () => ({
    CreateSession: transport.create,
    AckLines: transport.ack,
    CloseSession: transport.close,
    GetSupportedResources: transport.supported,
    ListSources: transport.listSources,
    ListFacetValues: transport.listFacets,
    UpdateSelection: transport.update,
  }),
);
vi.mock('@wailsio/runtime', async (importOriginal) => {
  const actual = await importOriginal<typeof WailsRuntime>();
  return {
    ...actual,
    Events: {
      ...actual.Events,
      On(key: string, listener: Listener) {
        const listeners = transport.listeners.get(key) ?? new Set();
        listeners.add(listener);
        transport.listeners.set(key, listeners);
        return () => {
          listeners.delete(listener);
        };
      },
    },
  };
});

afterEach(() => {
  transport.listeners.clear();
  vi.resetAllMocks();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const UUID = /^[0-9a-f-]{36}$/;
const settle = async (): Promise<void> => {
  for (let turn = 0; turn < 8; turn++) {
    await Promise.resolve();
  }
};
const listenerCount = (): number =>
  [...transport.listeners.values()].reduce((count, listeners) => count + listeners.size, 0);

/** Each session is of a plugin of its own, and a test finds its calls by that plugin. */
let plugins = 0;
const request = (over: Partial<LogSessionOpenRequest> = {}): LogSessionOpenRequest => ({
  plugin: `plugin-${String(++plugins)}`,
  connection: 'conn-1',
  origins: [{ resourceKey: 'k8s:/pods', resourceId: 'web-0' }],
  ...over,
});

type Reply = Record<string, unknown>;
const summary = (over: Reply = {}): Reply => ({
  streaming: 0,
  limit: 20,
  ceiling: 100,
  revision: 1,
  ...over,
});
/** A source as the host writes it. */
const info = (id: string, state: string, over: Reply = {}): Reply => ({
  origin: 0,
  id,
  kind: 'container',
  label: id,
  labels: { pod: id },
  default: true,
  state,
  selected: true,
  pinned: false,
  ...over,
});
/** The answer to the create call. */
const reply = (id: string, over: Reply = {}): Reply => ({
  id,
  plugin_id: 'p',
  connection_id: 'conn-1',
  origins: [],
  options: { follow: true, tail_budget: 1000, previous: false },
  status: 'initializing',
  summary: summary(),
  sources: [],
  replay_markers: true,
  created_at: '2026-12-01T10:00:00Z',
  ...over,
});

/** Opens a session against a create call the test settles by hand. */
function open(over: Partial<LogSessionOpenRequest> = {}, options?: LogSessionOpenOptions) {
  const creation = CancellablePromise.withResolvers<Reply | null>();
  transport.create.mockReturnValue(creation.promise);
  const session = openLogSession(request(over), options);
  return {
    session,
    creation,
    created: async (answer: Reply = {}): Promise<void> => {
      creation.resolve(reply(session.id, answer));
      await settle();
    },
  };
}

function emit(id: string, channel: 'lines' | 'event', data: unknown): void {
  for (const listener of [...(transport.listeners.get(`core/logs2/${channel}/${id}`) ?? [])]) {
    listener({ data });
  }
}
const event = (session: LogSession, payload: unknown): void => {
  emit(session.id, 'event', JSON.stringify(payload));
};
const sourceState = (session: LogSession, source: Reply): void => {
  event(session, { type: 'source_state', source });
};

/** An entry of the table of sources, as the host writes it. */
const entry = (n: number, id: string, over: Reply = {}): Reply => ({
  n,
  origin: 0,
  id,
  label: id,
  labels: { pod: id },
  replay: false,
  ...over,
});
/** A line, as the host writes it: epoch microseconds, a level and an origin by number. */
const line = (n: number, text: string, over: Reply = {}): Reply => ({
  n,
  ts: 1_764_000_000_123_456,
  text,
  level: 0,
  origin: 1,
  ...over,
});
/**
 * One payload of the lines topic, as the host emits it: a string of JSON. `seq` is the number the host gives the payload (from 1), which the window acknowledges; the tests that do not acknowledge leave it out.
 */
const frame = (
  sources: Reply[],
  lines: Reply[],
  dropped?: Record<string, number>,
  seq?: number,
): string =>
  JSON.stringify({
    ...(seq === undefined ? {} : { seq }),
    sources,
    lines,
    ...(dropped === undefined ? {} : { dropped }),
  });
const texts = (session: LogSession, max = 1000): string[] =>
  session.read(max).lines.map((each) => each.text);
const states = (session: LogSession): string[] =>
  session.getSnapshot().sources.map((source) => `${source.id}:${source.state}`);
/** The listing as a reader of the lines sees it: each source with its state and where it stands in its replay. */
const listing = (session: LogSession): string[] =>
  session.getSnapshot().sources.map((source) => `${source.id}:${source.state}:${source.replay}`);
/** The error of a call whose session the host does not know, as the host's AppError arrives: what a creation that was overtaken is answered with. */
const notFound = (id: string): Error =>
  new Error(
    JSON.stringify({
      type: 'omniview:session/not-found',
      title: 'Session not found',
      status: 404,
      detail: `Session '${id}' was not found.`,
    }),
  );
const forbidden = (): Error =>
  new Error(
    JSON.stringify({
      type: 'omniview:resource/forbidden',
      title: 'Forbidden',
      status: 403,
      detail: 'pods/log is forbidden',
      code: 'FORBIDDEN',
    }),
  );

describe('the entry', () => {
  it('hands back the store, the reader, the controls and the catalog calls, and starts as starting', () => {
    const { session } = open();
    expect(Object.keys(session).sort()).toEqual([
      'close',
      'continuation',
      'getSnapshot',
      'id',
      'pause',
      'read',
      'resume',
      'sources',
      'stats',
      'subscribe',
    ]);
    expect(session.id).toMatch(UUID);
    expect(session.getSnapshot()).toEqual({
      id: session.id,
      state: 'starting',
      paused: false,
      cause: undefined,
      endMessage: undefined,
      stalled: undefined,
      sources: [],
      dimensions: undefined,
      summary: undefined,
      options: {},
    });
    expect(session.stats()).toEqual({ received: 0, dropped: 0, held: 0, live: undefined });
    expect(Object.keys(session.sources).sort()).toEqual(['facetValues', 'list', 'select']);
    void session.close();
  });

  it('says how to read on from its latest line, as plain data without the record or a function, and reads its own tail where the resource knows no Since', async () => {
    const reference = {
      address: { provider: 'k8s', authority: 'a', type: 'k8s:/pods', scope: [], id: 'web-0' },
    };
    const route = { connection: 'conn-1' };
    const origins = [
      {
        resourceKey: 'k8s:/pods',
        resourceId: 'web-0',
        resourceData: { kind: 'string', value: 'a password' } as const,
        reference,
        route,
      },
    ];
    const kept = [{ resourceKey: 'k8s:/pods', resourceId: 'web-0', reference, route }];
    transport.supported.mockResolvedValue([
      {
        resource: 'k8s:/pods',
        dimensions: [],
        limit_ceiling: 10,
        options: [{ kind: 'since', label: 'Since' }],
      },
    ]);
    const { session, created } = open({
      origins,
      tailBudget: 1000,
      sinceSeconds: 60,
      limit: 5,
      sourceVisual: () => undefined,
    });
    await created();
    expect(session.continuation?.()).toEqual({
      request: {
        plugin: expect.any(String) as string,
        connection: 'conn-1',
        origins: kept,
        limit: 5,
        tailBudget: 1000,
      },
      missing: false,
    });
    emit(
      session.id,
      'lines',
      frame(
        [entry(1, 'a')],
        [
          line(1, 'x'),
          line(1, 'older', { ts: 1_763_000_000_000_000 }),
          line(1, 'no time', { ts: 0 }),
        ],
      ),
    );
    expect(session.continuation?.()).toEqual({
      request: {
        plugin: expect.any(String) as string,
        connection: 'conn-1',
        origins: kept,
        limit: 5,
        sinceTime: new Date(1_763_999_940_123),
      },
      missing: false,
    });
    // The log engine's own line has the clock of this machine, and a source that is a little behind the others has a minute.
    emit(
      session.id,
      'lines',
      frame([], [line(1, 'removed', { origin: 3, ts: 1_764_000_090_000_000 })]),
    );
    expect(session.continuation?.()?.request.sinceTime).toEqual(new Date(1_763_999_940_123));
    expect(JSON.stringify(session.continuation?.())).not.toContain('a password');

    transport.supported.mockResolvedValue([]);
    const other = open({ origins });
    await other.created();
    emit(other.session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    expect(other.session.continuation?.()?.request).not.toHaveProperty('sinceTime');
    expect(open().session.continuation?.(), 'an origin with no reference').toBeUndefined();
    transport.supported.mockResolvedValue([
      {
        resource: 'k8s:/pods',
        dimensions: [],
        limit_ceiling: 10,
        options: [{ kind: 'since', label: 'Since' }],
      },
    ]);
    const again = open({
      origins,
      sinceTime: new Date(1_763_000_000_000),
      opening: 'Followed again',
    });
    expect(
      again.session.continuation?.(),
      'before the resource has said what it knows',
    ).toMatchObject({ request: { sinceTime: new Date(1_763_000_000_000) } });
    await again.created();
    expect(again.session.read(10).lines).toMatchObject([
      { text: 'Followed again', source: '', timestamp: '', origin: 'system' },
    ]);
    expect(again.session.continuation?.(), 'nothing was written since').toMatchObject({
      request: { sinceTime: new Date(1_763_000_000_000) },
    });
    expect(again.session.continuation?.()?.request).not.toHaveProperty('opening');
  });

  it('reads on from the source that is behind the others, and says when that is further back than it reads', async () => {
    const origins = [
      {
        resourceKey: 'k8s:/pods',
        resourceId: 'web',
        reference: {
          address: { provider: 'k8s', authority: 'a', type: 'k8s:/pods', scope: [], id: 'web' },
        },
        route: { connection: 'conn-1' },
      },
    ];
    transport.supported.mockResolvedValue([
      {
        resource: 'k8s:/pods',
        dimensions: [],
        limit_ceiling: 10,
        options: [{ kind: 'since', label: 'Since' }],
      },
    ]);
    const { session, created } = open({ origins });
    await created({
      sources: [info('a', 'streaming'), info('b', 'streaming'), info('quiet', 'streaming')],
    });
    const now = 1_764_000_000_000;
    const at = (n: number, seconds: number, over: Reply = {}): Reply =>
      line(n, 'x', { ts: (now - seconds * 1000) * 1000, ...over });
    const from = (): number =>
      (now - (session.continuation?.()?.request.sinceTime?.getTime() ?? 0)) / 1000;
    emit(
      session.id,
      'lines',
      frame([entry(1, 'a'), entry(2, 'b'), entry(3, 'quiet')], [at(3, 3000), at(1, 0)]),
    );
    expect(from(), 'a source that has written nothing for long is not behind').toBe(60);
    emit(session.id, 'lines', frame([], [at(2, 300)]));
    expect(from(), 'its lines come live with the time of a clock that is behind').toBe(360);
    expect(session.continuation?.()?.missing).toBe(false);
    emit(session.id, 'lines', frame([], [at(2, 10)]));
    expect(from()).toBe(60);
    sourceState(session, info('b', 'reconnecting'));
    emit(session.id, 'lines', frame([], [at(1, -200)]));
    expect(from(), 'its stream broke when the others were at 0').toBe(60);
    sourceState(session, info('quiet', 'reconnecting'));
    emit(session.id, 'lines', frame([], [at(1, -900)]));
    expect(
      from(),
      'from when the first of them broke, which is 900 s before the latest line, as far as it reads',
    ).toBe(60 + 600 - 900);
    expect(session.continuation?.()?.missing).toBe(true);
    sourceState(session, info('b', 'streaming'));
    sourceState(session, info('quiet', 'streaming'));
    expect(from()).toBe(60 - 900);
    expect(session.continuation?.()?.missing).toBe(false);
  });

  it('never reads on from the future, where a node whose clock is ahead has written', async () => {
    vi.useFakeTimers({ now: 1_764_000_000_000, toFake: ['Date'] });
    const origins = [
      {
        resourceKey: 'k8s:/pods',
        resourceId: 'web',
        reference: {
          address: { provider: 'k8s', authority: 'a', type: 'k8s:/pods', scope: [], id: 'web' },
        },
        route: { connection: 'conn-1' },
      },
    ];
    transport.supported.mockResolvedValue([
      {
        resource: 'k8s:/pods',
        dimensions: [],
        limit_ceiling: 10,
        options: [{ kind: 'since', label: 'Since' }],
      },
    ]);
    const { session, created } = open({ origins });
    await created({ sources: [info('ahead', 'streaming'), info('right', 'streaming')] });
    emit(
      session.id,
      'lines',
      frame(
        [entry(1, 'ahead'), entry(2, 'right')],
        [
          line(1, 'x', { ts: (Date.now() + 3_600_000) * 1000 }),
          line(2, 'x', { ts: (Date.now() - 1000) * 1000 }),
        ],
      ),
    );
    expect(session.continuation?.()).toMatchObject({
      request: { sinceTime: new Date(Date.now() - 61_000) },
      missing: false,
    });
  });

  it('works with every member taken off the object, as useSyncExternalStore takes them', async () => {
    const { session, created } = open();
    await created();
    const { subscribe, getSnapshot, read, stats, pause, resume, close } = session;
    const woken = vi.fn();
    const unsubscribe = subscribe(woken);
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    expect(read(10).lines).toHaveLength(1);
    pause();
    expect(getSnapshot().paused).toBe(true);
    resume();
    expect(getSnapshot().paused).toBe(false);
    expect(stats().received).toBe(1);
    unsubscribe();
    await close();
  });

  it('is a second session, with an id of its own, for a second call', () => {
    const first = open().session;
    const second = open().session;
    expect(first.id).not.toBe(second.id);
    expect(listenerCount()).toBe(4);
    void first.close();
    void second.close();
  });
});

describe('the create call', () => {
  it('asks the host for the session it reserved, with the defaults a viewer must not lose', () => {
    const { session } = open();
    expect(transport.create).toHaveBeenCalledTimes(1);
    const [plugin, connection, encoded] = transport.create.mock.calls[0]!;
    expect(plugin).toMatch(/^plugin-\d+$/);
    expect(connection).toBe('conn-1');
    expect(JSON.parse(encoded)).toEqual({
      session_id: session.id,
      origins: [{ resource_key: 'k8s:/pods', resource_id: 'web-0' }],
      // The default sources: an absent selection would select nothing.
      selection: {
        rules: [{ defaults_only: true, text: '', where: [] }],
        include: [],
        exclude: [],
      },
      limit: 0,
      options: { follow: true, tail_budget: 1000, previous: false },
    });
    void session.close();
  });

  it("passes what the request names: the selection, the limit, follow, the tail budget, previous, and the origin's record, reference and route", () => {
    const reference = {
      address: { provider: 'k8s', authority: 'conn-1', type: 'k8s:/pods', scope: [], id: 'web-0' },
    };
    const { session } = open({
      follow: false,
      tailBudget: 200,
      limit: 30,
      previous: true,
      selection: {
        rules: [
          {
            defaultsOnly: true,
            text: 'app',
            where: [{ key: 'container', values: ['app'], not: true }],
          },
        ],
        include: ['ns/web-0/app'],
        exclude: ['ns/web-1/app'],
      },
      origins: [
        {
          resourceKey: 'k8s:/pods',
          resourceId: 'web-0',
          resourceData: { kind: 'string', value: 'body' },
          reference,
          route: { connection: 'conn-1' },
        },
      ],
    });
    expect(JSON.parse(transport.create.mock.calls[0]![2])).toEqual({
      session_id: session.id,
      origins: [
        {
          resource_key: 'k8s:/pods',
          resource_id: 'web-0',
          resource_data: { kind: 'string', value: 'body' },
          reference,
          route: { connection: 'conn-1' },
        },
      ],
      selection: {
        rules: [
          {
            defaults_only: true,
            text: 'app',
            where: [{ key: 'container', values: ['app'], not: true }],
          },
        ],
        include: [{ origin: 0, id: 'ns/web-0/app' }],
        exclude: [{ origin: 0, id: 'ns/web-1/app' }],
      },
      limit: 30,
      options: { follow: false, tail_budget: 200, previous: true },
    });
    void session.close();
  });

  it('asks for a selection that selects nothing when it is given one that has nothing in it', () => {
    const { session } = open({ selection: { rules: [], include: ['ns/web-0/app'], exclude: [] } });
    expect(JSON.parse(transport.create.mock.calls[0]![2])).toMatchObject({
      selection: { rules: [], include: [{ origin: 0, id: 'ns/web-0/app' }], exclude: [] },
    });
    void session.close();
  });

  it('turns since-seconds into one absolute time before the call, and passes a time as it is', () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-01T10:00:00.000Z'));
    const seconds = open({ sinceSeconds: 90 }).session;
    expect(JSON.parse(transport.create.mock.calls[0]![2]).options.since_time).toBe(
      '2026-12-01T09:58:30.000Z',
    );
    vi.setSystemTime(new Date('2026-12-01T10:05:00.000Z'));
    const time = open({ sinceTime: new Date('2026-11-30T00:00:00.000Z') }).session;
    expect(JSON.parse(transport.create.mock.calls[1]![2]).options.since_time).toBe(
      '2026-11-30T00:00:00.000Z',
    );
    const none = open({ sinceSeconds: 0 }).session;
    expect(JSON.parse(transport.create.mock.calls[2]![2]).options).not.toHaveProperty('since_time');
    void seconds.close();
    void time.close();
    void none.close();
  });

  it("sends no tail budget with a range: a Since reads the whole range, and the view's buffer is the bound; without one the default tail stays, and a budget given is sent as given", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-01T10:00:00.000Z'));
    const sent = (over: Partial<LogSessionOpenRequest>): Record<string, unknown> => {
      const { session } = open(over);
      const options = JSON.parse(transport.create.mock.calls.at(-1)![2]).options as Record<
        string,
        unknown
      >;
      void session.close();
      return options;
    };
    // 0 is no limit to the host and the SDK (logsv2 doc.go, "An absent tail budget is no limit").
    expect(sent({ sinceSeconds: 3600 })).toMatchObject({
      tail_budget: 0,
      since_time: '2026-12-01T09:00:00.000Z',
    });
    expect(sent({ sinceTime: new Date('2026-11-30T00:00:00.000Z') })).toMatchObject({
      tail_budget: 0,
      since_time: '2026-11-30T00:00:00.000Z',
    });
    expect(sent({ sinceSeconds: 3600, tailBudget: 500 })).toMatchObject({ tail_budget: 500 });
    expect(sent({ sinceSeconds: 3600, tailBudget: 0 })).toMatchObject({ tail_budget: 0 });
    expect(sent({})).toMatchObject({ tail_budget: 1000 });
    expect(sent({ sinceSeconds: 0 })).toMatchObject({ tail_budget: 1000 });
    expect(sent({ tailBudget: 200 })).toMatchObject({ tail_budget: 200 });
  });

  it('subscribes to both topics of the session before it makes the call, under the id it sends', () => {
    const seen: string[][] = [];
    transport.create.mockImplementation((_plugin, _connection, encoded) => {
      const { session_id: id } = JSON.parse(encoded) as { session_id: string };
      seen.push(
        [...transport.listeners]
          .filter(([key, listeners]) => key.endsWith(id) && listeners.size > 0)
          .map(([key]) => key)
          .sort(),
      );
      return new CancellablePromise<never>(() => undefined);
    });
    const session = openLogSession(request());
    expect(seen).toEqual([[`core/logs2/event/${session.id}`, `core/logs2/lines/${session.id}`]]);
    void session.close();
  });

  it('throws for a request that is not well formed and opens nothing', () => {
    const bad = (over: Reply, options?: LogSessionOpenOptions) => () =>
      openLogSession(request(over as Partial<LogSessionOpenRequest>), options);
    const origin = { resourceKey: 'k8s:/pods', resourceId: 'web-0' };
    expect(bad({ plugin: '' })).toThrow(TypeError);
    expect(bad({ connection: '' })).toThrow(TypeError);
    expect(bad({ origins: [] })).toThrow(TypeError);
    expect(bad({ origins: [{ ...origin, resourceKey: '' }] })).toThrow(TypeError);
    expect(bad({ origins: [{ ...origin, resourceId: '' }] })).toThrow(TypeError);
    expect(bad({ limit: -1 })).toThrow(RangeError);
    expect(bad({ limit: 1.5 })).toThrow(RangeError);
    expect(bad({ tailBudget: -1 })).toThrow(RangeError);
    expect(bad({ tailBudget: 0.5 })).toThrow(RangeError);
    expect(bad({ sinceSeconds: -1 })).toThrow(RangeError);
    expect(bad({ sinceSeconds: 1.5 })).toThrow(RangeError);
    expect(bad({ sinceTime: new Date(Number.NaN) })).toThrow(RangeError);
    expect(bad({ sinceSeconds: 10, sinceTime: new Date(0) })).toThrow(TypeError);
    expect(
      bad({
        origins: [origin, origin],
        selection: { rules: [], include: ['no origin'], exclude: [] },
      }),
    ).toThrow(TypeError);
    expect(bad({}, { maxBufferedLines: 0 })).toThrow(RangeError);
    expect(bad({}, { maxBufferedChars: -5 })).toThrow(RangeError);
    expect(transport.create).not.toHaveBeenCalled();
    expect(listenerCount()).toBe(0);
  });

  it('gives up on a call that stays out for two minutes: it is cancelled, and the session fails with the sentence that says so', async () => {
    vi.useFakeTimers();
    const { session, creation } = open();
    const cancelled = vi.fn();
    creation.oncancelled = cancelled;
    vi.advanceTimersByTime(119_999);
    expect(session.getSnapshot().state).toBe('starting');
    vi.advanceTimersByTime(1);
    await settle();
    expect(cancelled).toHaveBeenCalledOnce();
    expect(session.getSnapshot()).toMatchObject({ state: 'failed', cause: { stage: 'create' } });
    expect(session.getSnapshot().cause?.message).toContain('timed out after 120 seconds');
    expect(listenerCount()).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
  });
});

describe('output that comes before the answer to the create call', () => {
  it('is read at once: a frame the host sends while the call is out has its source named by the table that came with it, and the session is streaming', async () => {
    const { session, created } = open();
    emit(
      session.id,
      'lines',
      frame([entry(1, 'ns/web-0/app')], [line(1, 'first'), line(1, 'second')]),
    );
    expect(session.getSnapshot().state).toBe('streaming');
    expect(session.getSnapshot().sources.map((source) => source.id)).toEqual(['ns/web-0/app']);
    expect(session.read(10).lines.map((each) => [each.source, each.text])).toEqual([
      ['ns/web-0/app', 'first'],
      ['ns/web-0/app', 'second'],
    ]);
    await created();
    expect(listenerCount()).toBe(2);
    expect(states(session)).toEqual(['ns/web-0/app:streaming']);
    void session.close();
  });

  it('keeps what the host sends while the call itself is being made, and takes it over: the table first, then the lines, then the events', async () => {
    const creation = CancellablePromise.withResolvers<Reply>();
    transport.create.mockImplementation((_plugin, _connection, encoded) => {
      const { session_id: id } = JSON.parse(encoded) as { session_id: string };
      emit(
        id,
        'lines',
        frame([entry(1, 'a'), entry(2, 'b')], [line(1, 'early a'), line(2, 'early b')]),
      );
      emit(
        id,
        'event',
        JSON.stringify({
          type: 'source_state',
          source: info('a', 'failed', { failure_code: 'FORBIDDEN', failure_message: 'no' }),
        }),
      );
      emit(id, 'event', JSON.stringify({ type: 'ready' }));
      return creation.promise;
    });
    const session = openLogSession(request());
    expect(session.read(10).lines.map((each) => [each.source, each.text])).toEqual([
      ['a', 'early a'],
      ['b', 'early b'],
    ]);
    expect(session.getSnapshot().state).toBe('streaming');
    expect(states(session)).toEqual(['a:failed', 'b:streaming']);
    creation.resolve(reply(session.id));
    await settle();
    expect(listenerCount()).toBe(2);
    void session.close();
  });

  it('bounds what it took while the call was being made at 10,000 lines, counts the line it let go of for its source, and still names the lines that follow', async () => {
    const creation = CancellablePromise.withResolvers<Reply>();
    transport.create.mockImplementation((_plugin, _connection, encoded) => {
      const { session_id: id } = JSON.parse(encoded) as { session_id: string };
      emit(
        id,
        'lines',
        frame(
          [entry(1, 'a')],
          Array.from({ length: 10_001 }, (_, index) => line(1, String(index))),
        ),
      );
      return creation.promise;
    });
    const session = openLogSession(request());
    emit(session.id, 'lines', frame([], [line(1, 'after')]));
    const batch = session.read(20_000);
    expect(batch.lines).toHaveLength(10_001);
    expect(batch.lines[0]).toMatchObject({ source: 'a', text: '1', seq: 2 });
    expect(batch.lines.at(-1)).toMatchObject({ source: 'a', text: 'after' });
    expect(batch.dropped).toBe(1);
    expect(batch.droppedBySource).toEqual({ a: 1 });
    void session.close();
  });
});

describe('lines', () => {
  it('names the source of each line through the table: the id the plugin gave, when the session has one origin', async () => {
    const { session, created } = open();
    await created();
    emit(
      session.id,
      'lines',
      frame(
        [entry(1, 'ns/web-0/app'), entry(2, 'ns/web-0/sidecar')],
        [line(1, 'a'), line(2, 'b'), line(1, 'c')],
      ),
    );
    const { lines } = session.read(10);
    expect(lines.map((each) => [each.source, each.text])).toEqual([
      ['ns/web-0/app', 'a'],
      ['ns/web-0/sidecar', 'b'],
      ['ns/web-0/app', 'c'],
    ]);
    expect(lines[2]?.source).toBe(lines[0]?.source);
    void session.close();
  });

  it('names it by origin and id when the session has more than one origin', async () => {
    const origin = { resourceKey: 'k8s:/pods', resourceId: 'web-0' };
    const { session, created } = open({ origins: [origin, { ...origin, resourceId: 'web-1' }] });
    await created();
    emit(
      session.id,
      'lines',
      frame(
        [entry(1, 'ns/app', { origin: 0 }), entry(2, 'ns/app', { origin: 1 })],
        [line(1, 'from the first'), line(2, 'from the second')],
      ),
    );
    expect(session.read(10).lines.map((each) => each.source)).toEqual(['0/ns/app', '1/ns/app']);
    expect(session.getSnapshot().sources.map((source) => source.id)).toEqual([
      '0/ns/app',
      '1/ns/app',
    ]);
    void session.close();
  });

  it('reads the wire as the host writes it: a time is RFC 3339 with its microseconds, none is empty, a level and an origin are names, replay passes through', async () => {
    const { session, created } = open();
    await created();
    const ts = Date.UTC(2026, 10, 19, 10, 0, 0) * 1000 + 123_456;
    emit(
      session.id,
      'lines',
      frame(
        [entry(1, 'a')],
        [
          line(1, 'one', { ts, level: 3, origin: 1 }),
          line(1, 'two', { ts: 0, level: 5, origin: 2, replay: true }),
          line(1, 'three', { ts, level: 6, origin: 3 }),
          line(1, 'four', { ts, level: 99, origin: 9 }),
          line(1, 'five', { ts, level: 1, origin: 0 }),
          line(1, 'six', { ts, level: 0 }),
          line(1, '', { ts, level: 2 }),
        ],
      ),
    );
    const lines = session.read(10).lines;
    expect(lines[0]).toEqual({
      seq: 1,
      source: 'a',
      timestamp: '2026-11-19T10:00:00.123456Z',
      text: 'one',
      level: 'info',
      origin: 'current',
      replay: false,
    });
    expect(lines[1]).toMatchObject({
      timestamp: '',
      level: 'error',
      origin: 'previous',
      replay: true,
    });
    expect(lines[2]).toMatchObject({ level: 'fatal', origin: 'system' });
    expect(lines[3]).toMatchObject({ level: undefined, origin: 'current' });
    expect(lines[4]).toMatchObject({ level: 'trace', origin: 'current' });
    expect(lines[5]).toMatchObject({ level: undefined, origin: 'current' });
    expect(lines[6]).toMatchObject({ level: 'debug', text: '' });
    void session.close();
  });

  it("numbers the lines in the order they arrive, from 1, and the host's own drops make a jump in seq where they happened, which a read does not pass", async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, '1'), line(1, '2')]));
    emit(session.id, 'lines', frame([], [line(1, '3'), line(1, '4')], { 1: 3 }));
    // The lines that were lost stood between the second and the third: a batch ends there, and the one after it says what was lost.
    const before = session.read(10);
    expect(before.lines.map((each) => each.seq)).toEqual([1, 2]);
    expect(before.dropped).toBe(0);
    const after = session.read(10);
    expect(after.lines.map((each) => each.seq)).toEqual([6, 7]);
    expect(after).toMatchObject({ dropped: 3, droppedBySource: { a: 3 } });
    expect(session.stats()).toEqual({ received: 7, dropped: 3, held: 0, live: undefined });
    void session.close();
  });

  it('keeps the table after the lines of a source are evicted: lines that come later still name it, and it stays listed', async () => {
    const { session, created } = open({}, { maxBufferedLines: 2 });
    await created();
    emit(
      session.id,
      'lines',
      frame(
        [entry(1, 'a'), entry(2, 'b')],
        [line(1, '1'), line(1, '2'), line(1, '3'), line(2, 'b1')],
      ),
    );
    expect(session.stats()).toMatchObject({ received: 4, dropped: 2, held: 2 });
    emit(session.id, 'lines', frame([], [line(1, 'later')]));
    expect(session.read(10).lines.map((each) => [each.source, each.text])).toEqual([
      ['b', 'b1'],
      ['a', 'later'],
    ]);
    expect(session.getSnapshot().sources.map((source) => source.id)).toEqual(['a', 'b']);
    void session.close();
  });

  it('gives a line whose n no table named no source, and lists none for it', async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([], [line(9, 'orphan')]));
    expect(session.read(10).lines.map((each) => [each.source, each.text])).toEqual([
      ['', 'orphan'],
    ]);
    expect(session.getSnapshot().sources).toEqual([]);
    void session.close();
  });

  it('is not misled by what is not a line, a table entry or a payload', async () => {
    const errors = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', '{not json');
    emit(session.id, 'lines', '[]');
    emit(session.id, 'lines', 'null');
    emit(session.id, 'lines', JSON.stringify({ sources: 'no', lines: 7, dropped: [1] }));
    emit(
      session.id,
      'lines',
      JSON.stringify({
        sources: [null, 'x', { id: 'no n' }, entry(1, 'a')],
        lines: [null, 'x', { text: 'no n' }, line(1, 'ok'), { n: 1, text: 7 }],
        dropped: { 1: 'many', x: 3, 2: -1 },
      }),
    );
    emit(session.id, 'lines', [frame([], [line(1, 'in an argument array')])]);
    expect(errors).toHaveBeenCalledTimes(1);
    expect(session.read(10).lines.map((each) => each.text)).toEqual([
      'ok',
      '',
      'in an argument array',
    ]);
    expect(session.stats()).toMatchObject({ received: 3, dropped: 0 });
    void session.close();
  });

  it('keeps taking lines after the session ended: a line may be on its way when the end is told', async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'before')]));
    event(session, { type: 'ended', cause: 'completed' });
    expect(session.getSnapshot().state).toBe('ended');
    emit(session.id, 'lines', frame([], [line(1, 'after')]));
    expect(texts(session)).toEqual(['before', 'after']);
    expect(session.getSnapshot().state).toBe('ended');
    void session.close();
  });

  it('does not begin on a payload that carries no line: a table entry alone, or a count of lines the host dropped, is no output', async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], []));
    expect(session.getSnapshot().state).toBe('starting');
    emit(session.id, 'lines', frame([], [], { 1: 4 }));
    expect(session.getSnapshot().state).toBe('starting');
    emit(session.id, 'lines', frame([], [line(1, 'x')]));
    expect(session.getSnapshot().state).toBe('streaming');
    void session.close();
  });

  it('names a line by an entry that came after the line, from the next line on: what was said of a number that no entry named is not kept', async () => {
    const { session, created } = open();
    // The source is listed already, so the entry makes no source of its own: it is the entry alone that tells the session that what it kept of the number is out of date.
    await created({ status: 'active', sources: [info('late', 'streaming')] });
    emit(session.id, 'lines', frame([], [line(9, 'orphan')]));
    emit(session.id, 'lines', frame([entry(9, 'late')], []));
    emit(session.id, 'lines', frame([], [line(9, 'named')]));
    expect(session.read(10).lines.map((each) => [each.source, each.text])).toEqual([
      ['', 'orphan'],
      ['late', 'named'],
    ]);
    void session.close();
  });

  it('lists the labels that an entry gives of a source that was listed with none', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', sources: [info('a', 'streaming', { labels: {} })] });
    expect(session.getSnapshot().sources[0]?.labels).toEqual({});
    emit(
      session.id,
      'lines',
      frame([entry(1, 'a', { labels: { pod: 'web-0', container: 'app' } })], [line(1, 'x')]),
    );
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources[0]?.labels).toEqual({ pod: 'web-0', container: 'app' });
    // What the listing gave is not replaced by an entry that has other labels.
    emit(session.id, 'lines', frame([entry(2, 'a', { labels: { pod: 'other' } })], [line(2, 'y')]));
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources[0]?.labels).toEqual({ pod: 'web-0', container: 'app' });
    void session.close();
  });

  it('lists a source that only a table entry named after the session ended as ended: it has no stream', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active' });
    event(session, { type: 'ended', cause: 'completed' });
    emit(session.id, 'lines', frame([entry(1, 'late')], [line(1, 'x')]));
    vi.advanceTimersByTime(50);
    expect(states(session)).toEqual(['late:ended']);
    void session.close();
  });
});

describe('what the bound drops', () => {
  it('holds a reader that never reads to the bound: the oldest lines are dropped and counted, and the gap shows in seq', async () => {
    const { session, created } = open({}, { maxBufferedLines: 3 });
    await created();
    emit(
      session.id,
      'lines',
      frame(
        [entry(1, 'a')],
        Array.from({ length: 5 }, (_, index) => line(1, String(index + 1))),
      ),
    );
    expect(session.stats()).toEqual({ received: 5, dropped: 2, held: 3, live: undefined });
    const batch = session.read(10);
    expect(batch.lines.map((each) => each.seq)).toEqual([3, 4, 5]);
    expect(batch).toMatchObject({ dropped: 2, droppedBySource: { a: 2 }, held: 0 });
    expect(session.read(10)).toEqual({ lines: [], dropped: 0, held: 0 });
    expect(session.read(10)).not.toHaveProperty('droppedBySource');
    void session.close();
  });

  it('bounds the characters held as well as the lines, and drops a line that alone is over the bound', async () => {
    const { session, created } = open({}, { maxBufferedChars: 30 });
    await created();
    emit(
      session.id,
      'lines',
      frame(
        [entry(1, 'a')],
        Array.from({ length: 5 }, () => line(1, 'x'.repeat(10))),
      ),
    );
    expect(session.stats()).toEqual({ received: 5, dropped: 2, held: 3, live: undefined });
    emit(session.id, 'lines', frame([], [line(1, 'y'.repeat(100))]));
    expect(session.stats()).toEqual({ received: 6, dropped: 6, held: 0, live: undefined });
    expect(session.read(10)).toMatchObject({
      lines: [],
      dropped: 6,
      droppedBySource: { a: 6 },
      held: 0,
    });
    void session.close();
  });

  it('counts characters out as well as in: a reader that keeps up loses no line to the bound', async () => {
    const { session, created } = open({}, { maxBufferedChars: 30 });
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x'.repeat(10))]));
    for (let round = 0; round < 5; round++) {
      emit(session.id, 'lines', frame([], [line(1, 'x'.repeat(10)), line(1, 'x'.repeat(10))]));
      expect(session.read(2).lines).toHaveLength(2);
    }
    expect(session.stats()).toEqual({ received: 11, dropped: 0, held: 1, live: undefined });
  });

  it('adds what the host dropped to what the bound drops, for each source, and reports the sum with the next read', async () => {
    const { session, created } = open({}, { maxBufferedLines: 3 });
    await created();
    emit(
      session.id,
      'lines',
      frame(
        [entry(1, 'a'), entry(2, 'b')],
        [line(1, 'a1'), line(2, 'b1'), line(1, 'a2'), line(2, 'b2')],
        { 1: 3, 2: 2 },
      ),
    );
    expect(session.stats()).toEqual({ received: 9, dropped: 6, held: 3, live: undefined });
    const batch = session.read(10);
    expect(batch.lines.map((each) => [each.seq, each.text])).toEqual([
      [7, 'b1'],
      [8, 'a2'],
      [9, 'b2'],
    ]);
    expect(batch.dropped).toBe(6);
    expect(batch.droppedBySource).toEqual({ a: 4, b: 2 });
    emit(session.id, 'lines', frame([], [line(1, 'a3')], { 2: 1 }));
    expect(session.read(10)).toMatchObject({ dropped: 1, droppedBySource: { b: 1 } });
    void session.close();
  });

  it('counts a drop of a line no table named for no source', async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([], [], { 7: 2 }));
    expect(session.read(10)).toMatchObject({ lines: [], dropped: 2, droppedBySource: { '': 2 } });
    void session.close();
  });

  it('ends a read where the host dropped lines, so that the gap stands where they were lost and not before the lines held before them: the drop is reported with the lines after it', async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'a1'), line(1, 'a2')], undefined, 1));
    emit(session.id, 'lines', frame([], [line(1, 'a6')], { 1: 3 }, 2));
    const first = session.read(10);
    expect(first.lines.map((each) => [each.seq, each.text])).toEqual([
      [1, 'a1'],
      [2, 'a2'],
    ]);
    expect(first).toMatchObject({ dropped: 0, held: 1 });
    expect(first).not.toHaveProperty('droppedBySource');
    const second = session.read(10);
    expect(second.lines.map((each) => [each.seq, each.text])).toEqual([[6, 'a6']]);
    expect(second).toMatchObject({ dropped: 3, droppedBySource: { a: 3 }, held: 0 });
    void session.close();
  });

  it('ends a read at every place the host dropped lines, whatever it is asked for', async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a'), entry(2, 'b')], [line(1, 'a1')]));
    emit(session.id, 'lines', frame([], [line(2, 'b4')], { 1: 2 }));
    emit(session.id, 'lines', frame([], [line(1, 'a6'), line(2, 'b7')], { 2: 1 }));
    const batches = [session.read(100), session.read(100), session.read(100)];
    expect(batches.map((batch) => batch.lines.map((each) => each.text))).toEqual([
      ['a1'],
      ['b4'],
      ['a6', 'b7'],
    ]);
    expect(batches.map((batch) => batch.dropped)).toEqual([0, 2, 1]);
    expect(batches[1]?.droppedBySource).toEqual({ a: 2 });
    expect(batches[2]?.droppedBySource).toEqual({ b: 1 });
    expect(batches.map((batch) => batch.held)).toEqual([3, 2, 0]);
    void session.close();
  });

  it('puts what the bound drops and what the host dropped before the first line it gives, when the lines before the drop of the host were let go of: both were lost before every line that is left', async () => {
    const { session, created } = open({}, { maxBufferedLines: 2 });
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'a1'), line(1, 'a2')]));
    emit(session.id, 'lines', frame([], [line(1, 'a6'), line(1, 'a7')], { 1: 3 }));
    const batch = session.read(10);
    expect(batch.lines.map((each) => each.text)).toEqual(['a6', 'a7']);
    expect(batch).toMatchObject({ dropped: 5, droppedBySource: { a: 5 }, held: 0 });
    void session.close();
  });

  it('tells the reader of a drop that stands after the last line it holds: the reader reads the lines and is told there is more to read, though no line is left', async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'a1'), line(1, 'a2')]));
    const woken = vi.fn();
    session.subscribe(woken);
    emit(session.id, 'lines', frame([], [], { 1: 3 }));
    const first = session.read(10);
    expect(first.lines.map((each) => each.text)).toEqual(['a1', 'a2']);
    expect(first).toMatchObject({ dropped: 0, held: 0 });
    expect(woken).toHaveBeenCalledTimes(1);
    expect(session.read(10)).toMatchObject({
      lines: [],
      dropped: 3,
      droppedBySource: { a: 3 },
      held: 0,
    });
    expect(woken).toHaveBeenCalledTimes(1);
    expect(session.read(10)).toEqual({ lines: [], dropped: 0, held: 0 });
    void session.close();
  });

  it("tells a reader that has read every line of a drop of the host's: a payload that is a drop alone is something to read", async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'a1')]));
    session.read(10);
    const woken = vi.fn();
    session.subscribe(woken);
    emit(session.id, 'lines', frame([], [], { 1: 2 }));
    expect(woken).toHaveBeenCalledTimes(1);
    emit(session.id, 'lines', frame([], [], { 1: 1 }));
    expect(woken).toHaveBeenCalledTimes(1);
    expect(session.read(10)).toMatchObject({ lines: [], dropped: 3, droppedBySource: { a: 3 } });
    void session.close();
  });

  it('takes at most the lines it is asked for, oldest first, and says what is left', async () => {
    const { session, created } = open();
    await created();
    emit(
      session.id,
      'lines',
      frame(
        [entry(1, 'a')],
        Array.from({ length: 10 }, (_, index) => line(1, String(index + 1))),
      ),
    );
    expect(session.read(0)).toEqual({ lines: [], dropped: 0, held: 10 });
    expect(session.read(Number.NaN).lines).toEqual([]);
    const first = session.read(4);
    expect(first.lines.map((each) => each.seq)).toEqual([1, 2, 3, 4]);
    expect(first.held).toBe(6);
    const rest = session.read(Infinity);
    expect(rest.lines.map((each) => each.seq)).toEqual([5, 6, 7, 8, 9, 10]);
    expect(rest.held).toBe(0);
    void session.close();
  });
});

describe('pause', () => {
  it('holds a bounded buffer while paused, and reports what it dropped, by source, when reading resumes', async () => {
    const { session, created } = open({}, { maxBufferedLines: 3 });
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a'), entry(2, 'b')], [line(1, '1'), line(2, '2')]));
    session.pause();
    expect(session.read(10)).toEqual({ lines: [], dropped: 0, held: 2 });
    emit(session.id, 'lines', frame([], [line(2, '3'), line(1, '4'), line(1, '5')], { 2: 1 }));
    expect(session.read(10)).toEqual({ lines: [], dropped: 0, held: 3 });
    session.resume();
    const batch = session.read(10);
    expect(batch.lines.map((each) => each.text)).toEqual(['3', '4', '5']);
    // The host's drop of one line of b, and the bound's drop of the lines '1' (a) and '2' (b) that were held before, and nothing more.
    expect(batch.dropped).toBe(3);
    expect(batch.droppedBySource).toEqual({ a: 1, b: 2 });
    void session.close();
  });

  it('pauses and resumes once: a repeat changes nothing and says nothing', async () => {
    const { session, created } = open();
    await created();
    const woken = vi.fn();
    session.subscribe(woken);
    session.pause();
    session.pause();
    expect(woken).toHaveBeenCalledTimes(1);
    expect(session.getSnapshot()).toMatchObject({ state: 'paused', paused: true });
    session.resume();
    session.resume();
    expect(woken).toHaveBeenCalledTimes(2);
    expect(session.getSnapshot()).toMatchObject({ state: 'starting', paused: false });
    void session.close();
  });

  it('keeps holding a session that ended while paused, until it is resumed', async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    session.pause();
    event(session, { type: 'ended', cause: 'completed' });
    expect(session.getSnapshot()).toMatchObject({ state: 'ended', paused: true });
    expect(session.read(10).lines).toEqual([]);
    session.resume();
    expect(texts(session)).toEqual(['x']);
    void session.close();
  });

  it('wakes the reader when a resume finds lines held, even if it was woken before the pause', async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    const woken = vi.fn();
    session.subscribe(woken);
    session.pause();
    expect(woken).toHaveBeenCalledTimes(1);
    session.resume();
    // The resume is a change of status, which wakes the listener, and it finds a line held, which wakes it again: the lines were told about before the pause, and the pause forgot it.
    expect(woken).toHaveBeenCalledTimes(3);
    expect(texts(session)).toEqual(['x']);
    void session.close();
  });
});

describe('subscribers', () => {
  it('wakes a subscriber once per read, not once per payload', async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, '0')]));
    session.read(10);
    const woken = vi.fn();
    session.subscribe(woken);
    for (let index = 0; index < 5; index++) {
      emit(session.id, 'lines', frame([], [line(1, 'x'), line(1, 'y')]));
    }
    expect(woken).toHaveBeenCalledTimes(1);
    expect(session.read(4).held).toBe(6);
    emit(session.id, 'lines', frame([], [line(1, 'z')]));
    expect(woken).toHaveBeenCalledTimes(2);
    session.read(100);
    emit(session.id, 'lines', frame([], [line(1, 'z')]));
    expect(woken).toHaveBeenCalledTimes(3);
    void session.close();
  });

  it('hands React a new snapshot when the status changes and the same one while lines go by', async () => {
    const { session, created } = open();
    await created();
    const first = session.getSnapshot();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    const streaming = session.getSnapshot();
    expect(streaming).not.toBe(first);
    expect(streaming.state).toBe('streaming');
    for (let index = 0; index < 5; index++) {
      emit(session.id, 'lines', frame([], [line(1, 'x'), line(1, 'y')]));
      session.read(100);
    }
    expect(session.getSnapshot()).toBe(streaming);
    session.pause();
    expect(session.getSnapshot()).not.toBe(streaming);
    void session.close();
  });

  it('costs a React tree no commit for lines, and one for each change of status', async () => {
    const { session, created } = open();
    await created({ status: 'active', replay_markers: false, sources: [info('a', 'streaming')] });
    let commits = 0;
    function Probe() {
      const snapshot = useSyncExternalStore(session.subscribe, session.getSnapshot);
      return createElement('span', { 'data-state': snapshot.state });
    }
    const view = render(
      createElement(
        Profiler,
        {
          id: 'probe',
          onRender: () => {
            commits++;
          },
        },
        createElement(Probe),
      ),
    );
    expect(commits).toBe(1);
    await act(async () => {
      for (let index = 0; index < 20; index++) {
        emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, `line ${String(index)}`)]));
      }
      await settle();
    });
    expect(session.stats().received).toBe(20);
    expect(commits).toBe(1);
    await act(async () => {
      session.pause();
      await settle();
    });
    expect(view.container.querySelector('span')?.getAttribute('data-state')).toBe('paused');
    expect(commits).toBe(2);
    view.unmount();
    void session.close();
  });

  it('survives a subscriber that throws', async () => {
    const errors = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { session, created } = open();
    await created();
    const after = vi.fn();
    session.subscribe(() => {
      throw new Error('bad subscriber');
    });
    session.subscribe(after);
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    expect(errors).toHaveBeenCalled();
    expect(after).toHaveBeenCalled();
    expect(texts(session)).toEqual(['x']);
    void session.close();
  });
});

describe('state', () => {
  it('is starting until the host says every source has opened, or a line arrives, or the answer says it is active', async () => {
    const ready = open();
    await ready.created();
    expect(ready.session.getSnapshot().state).toBe('starting');
    event(ready.session, { type: 'ready' });
    expect(ready.session.getSnapshot().state).toBe('streaming');

    const line1 = open();
    await line1.created();
    emit(line1.session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    expect(line1.session.getSnapshot().state).toBe('streaming');

    const active = open();
    await active.created({ status: 'active' });
    expect(active.session.getSnapshot().state).toBe('streaming');
    for (const { session } of [ready, line1, active]) {
      void session.close();
    }
  });

  it.each([
    ['closed', '', 'ended', undefined],
    ['completed', '', 'ended', undefined],
    ['unknown', '', 'ended', undefined],
    ['a cause of a later host', 'x', 'ended', undefined],
    [
      'failed',
      "the plugin's own words",
      'failed',
      { stage: 'session', message: "the plugin's own words" },
    ],
    ['failed', '', 'failed', { stage: 'session', message: 'The log session failed.' }],
    [
      'plugin-stopped',
      'The plugin stopped.',
      'failed',
      { stage: 'session', message: 'The plugin stopped.' },
    ],
    [
      'connection-lost',
      'The connection to the plugin was lost.',
      'failed',
      { stage: 'session', message: 'The connection to the plugin was lost.' },
    ],
  ])('ends with the cause %s (%j) as %s', async (cause, message, state, expected) => {
    const { session, created } = open();
    await created({ status: 'active', sources: [info('a', 'streaming')] });
    event(session, { type: 'ended', cause, ...(message === '' ? {} : { message }) });
    expect(session.getSnapshot()).toMatchObject({ state, cause: expected });
    expect(session.getSnapshot().state).toBe(state);
    // The source that was streaming has ended with the session, and a late end changes nothing.
    expect(states(session)).toEqual(['a:ended']);
    event(session, { type: 'ended', cause: 'failed', message: 'again' });
    expect(session.getSnapshot().state).toBe(state);
    void session.close();
  });

  it('leaves a source that failed or was removed as it was when the session ends', async () => {
    const { session, created } = open();
    await created({
      status: 'active',
      sources: [
        info('a', 'failed', { failure_code: 'FORBIDDEN' }),
        info('b', 'removed', { selected: false }),
        info('c', 'waiting', { waiting_reason: 'limit' }),
        info('d', 'reconnecting'),
      ],
    });
    event(session, { type: 'ended', cause: 'plugin-stopped', message: 'The plugin stopped.' });
    expect(states(session)).toEqual(['a:failed', 'b:removed', 'c:waiting', 'd:ended']);
    void session.close();
  });

  it("fails with the host's words when the call fails, and stops listening", async () => {
    const { session, creation } = open();
    expect(listenerCount()).toBe(2);
    creation.reject(
      new Error(
        JSON.stringify({
          type: 'urn:omniview:forbidden',
          title: 'Forbidden',
          status: 403,
          detail: 'pods/log is forbidden',
          code: 'FORBIDDEN',
        }),
      ),
    );
    await settle();
    const snapshot = session.getSnapshot();
    expect(snapshot.state).toBe('failed');
    expect(snapshot.cause).toMatchObject({
      stage: 'create',
      message: 'pods/log is forbidden',
      failureClass: 'FORBIDDEN',
    });
    expect(snapshot.cause?.error?.status).toBe(403);
    expect(listenerCount()).toBe(0);
    await session.close();
    expect(transport.close).not.toHaveBeenCalled();
  });

  it('fails the same way when the call throws before it leaves, and when what it sends cannot be encoded', async () => {
    transport.create.mockImplementation(() => {
      throw new Error('Request JSON byte limit');
    });
    const thrown = openLogSession(request());
    expect(thrown.getSnapshot()).toMatchObject({ state: 'failed', cause: { stage: 'create' } });
    expect(listenerCount()).toBe(0);
    await thrown.close();

    transport.create.mockClear();
    const unencodable = openLogSession(
      request({
        origins: [
          {
            resourceKey: 'k8s:/pods',
            resourceId: 'web-0',
            resourceData: { kind: 'string', value: '\ud800' },
          },
        ],
      }),
    );
    expect(unencodable.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { stage: 'create' },
    });
    expect(transport.create).not.toHaveBeenCalled();
    expect(listenerCount()).toBe(0);
    await unencodable.close();
    expect(transport.close).not.toHaveBeenCalled();
  });

  it('fails when the host answers no session, in its own words', async () => {
    const { session, creation } = open();
    creation.resolve(null);
    await settle();
    expect(session.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { stage: 'create', message: 'Log provider returned an invalid session.' },
    });
    expect(listenerCount()).toBe(0);
  });

  it('keeps streaming while one source fails, and names it', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', sources: [info('a', 'streaming'), info('b', 'streaming')] });
    sourceState(
      session,
      info('b', 'failed', { failure_code: 'NOT_FOUND', failure_message: 'container not found' }),
    );
    vi.advanceTimersByTime(50);
    const snapshot = session.getSnapshot();
    expect(snapshot.state).toBe('streaming');
    expect(snapshot.cause).toBeUndefined();
    expect(
      snapshot.sources.map((source) => [source.id, source.state, source.code, source.message]),
    ).toEqual([
      ['a', 'streaming', undefined, undefined],
      ['b', 'failed', 'NOT_FOUND', 'container not found'],
    ]);
    void session.close();
  });

  it('says that nothing streams, and why, when every selected source failed: not as a cause, which is the failure of the session, and it is taken back as soon as a source streams', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({
      status: 'active',
      summary: summary({ selected: 2, failed: 2, streaming: 0, failure_class: 'FORBIDDEN' }),
      sources: [
        info('a', 'failed', {
          failure_code: 'FORBIDDEN',
          failure_message: 'pods/log is forbidden',
        }),
        info('b', 'failed', {
          failure_code: 'FORBIDDEN',
          failure_message: 'pods/log is forbidden',
        }),
        info('c', 'available', { selected: false }),
      ],
    });
    expect(session.getSnapshot()).toMatchObject({
      state: 'streaming',
      cause: undefined,
      stalled: { failureClass: 'FORBIDDEN', failed: 2, message: 'pods/log is forbidden' },
    });
    // A source that streams again takes it back at once, by the listing, before the counts of the plugin have caught up with it.
    sourceState(session, info('b', 'streaming'));
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot()).toMatchObject({
      state: 'streaming',
      cause: undefined,
      stalled: undefined,
    });
    event(session, {
      type: 'summary',
      summary: summary({
        selected: 2,
        failed: 1,
        streaming: 1,
        failure_class: 'FORBIDDEN',
        revision: 2,
      }),
    });
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().stalled).toBeUndefined();
    void session.close();
  });

  it('says why nothing streams yet while every source that holds a slot is opened again after a failure, keeps saying it through a retry, and takes it back when one streams', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({
      status: 'pending',
      sources: [info('a', 'connecting'), info('b', 'connecting')],
    });
    const said = (): unknown => {
      vi.advanceTimersByTime(50);
      return session.getSnapshot().retrying;
    };
    sourceState(session, info('a', 'reconnecting'));
    sourceState(session, info('b', 'reconnecting'));
    event(session, {
      type: 'summary',
      summary: summary({ selected: 2, streaming: 2, failure_class: 'unavailable' }),
    });
    expect(said()).toEqual({
      failureClass: 'unavailable',
      message: 'The source could not be reached',
    });
    const first = session.getSnapshot().retrying;
    // The retry: a source connects again, and the counts name no class while one does.
    sourceState(session, info('a', 'connecting'));
    event(session, {
      type: 'summary',
      summary: summary({ selected: 2, streaming: 2, revision: 2 }),
    });
    expect(said()).toBe(first);
    sourceState(session, info('a', 'streaming'));
    expect(said()).toBeUndefined();
    void session.close();
  });

  it.each([
    [
      'one source failed and the others ended: nothing streams, and one failed',
      [
        info('a', 'failed', { failure_code: 'FORBIDDEN', failure_message: 'forbidden' }),
        info('b', 'ended'),
      ],
      undefined,
      { failureClass: 'FORBIDDEN', failed: 1, message: 'forbidden' },
    ],
    [
      'a source that was removed is none of the sources that failed or that stream',
      [
        info('a', 'failed', { failure_code: 'FORBIDDEN', failure_message: 'forbidden' }),
        info('b', 'removed', { selected: false }),
      ],
      undefined,
      { failureClass: 'FORBIDDEN', failed: 1, message: 'forbidden' },
    ],
    [
      "the words and the class are the first failed source's, in the order the session heard of the sources",
      [
        info('a', 'failed', { failure_code: 'X', failure_message: 'first' }),
        info('b', 'failed', { failure_code: 'Y', failure_message: 'second' }),
      ],
      undefined,
      { failureClass: 'X', failed: 2, message: 'first' },
    ],
    [
      "the class the plugin gives is the one that holds promotions back, and wins over the source's own",
      [info('a', 'failed', { failure_code: 'NOT_FOUND', failure_message: 'gone' })],
      summary({ selected: 1, failed: 1, streaming: 0, failure_class: 'FORBIDDEN' }),
      { failureClass: 'FORBIDDEN', failed: 1, message: 'gone' },
    ],
    [
      "a source with no words of its own says that it failed, in the runtime's",
      [info('a', 'failed', { failure_code: 'NOT_FOUND' })],
      summary({ selected: 1, failed: 1, streaming: 0 }),
      { failureClass: 'NOT_FOUND', failed: 1, message: 'The log source failed.' },
    ],
    [
      'several that say nothing are said as several',
      [info('a', 'failed'), info('b', 'failed')],
      undefined,
      { failureClass: undefined, failed: 2, message: 'The log sources failed.' },
    ],
    [
      'the counts of the plugin speak for a catalog that is larger than what it lists',
      [info('a', 'failed', { failure_code: 'FORBIDDEN', failure_message: 'forbidden' })],
      summary({ selected: 20, failed: 20, streaming: 0, failure_class: 'FORBIDDEN' }),
      { failureClass: 'FORBIDDEN', failed: 20, message: 'forbidden' },
    ],
  ])('says it stalled when %s', async (_why, sources, counts, expected) => {
    const { session, created } = open();
    await created({
      status: 'active',
      sources,
      ...(counts === undefined ? {} : { summary: counts }),
    });
    expect(session.getSnapshot().stalled).toEqual(expected);
    expect(session.getSnapshot().cause).toBeUndefined();
    void session.close();
  });

  it.each([
    [
      'a source waits for a slot',
      [info('a', 'failed'), info('b', 'waiting', { waiting_reason: 'limit' })],
      undefined,
    ],
    ['a source is not openable yet', [info('a', 'failed'), info('b', 'pending')], undefined],
    ['a source is opening', [info('a', 'failed'), info('b', 'connecting')], undefined],
    ['a source streams', [info('a', 'failed'), info('b', 'streaming')], undefined],
    ['a source is reconnecting', [info('a', 'failed'), info('b', 'reconnecting')], undefined],
    [
      'the plugin counts a source that waits, which it does not list',
      [info('a', 'failed')],
      summary({ selected: 21, failed: 1, waiting: 20, streaming: 0 }),
    ],
    [
      'the plugin counts a source that is not openable yet, which it does not list',
      [info('a', 'failed')],
      summary({ selected: 2, failed: 1, pending: 1, streaming: 0 }),
    ],
    [
      'the plugin counts a source that streams, which it does not list',
      [info('a', 'failed')],
      summary({ selected: 21, failed: 1, streaming: 20 }),
    ],
    [
      'no source failed',
      [info('a', 'ended'), info('b', 'available', { selected: false })],
      undefined,
    ],
    ['nothing is selected', [info('a', 'available', { selected: false })], undefined],
    [
      'the source that failed is not selected',
      [info('a', 'failed', { selected: false })],
      undefined,
    ],
  ])('says nothing of a stall when %s', async (_why, sources, counts) => {
    const { session, created } = open();
    await created({
      status: 'active',
      sources,
      ...(counts === undefined ? {} : { summary: counts }),
    });
    expect(session.getSnapshot()).toMatchObject({
      state: 'streaming',
      cause: undefined,
      stalled: undefined,
    });
    void session.close();
  });

  it('keeps the same object for a stall while it is the same, so that what shows it is not told of a change that is none', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({
      status: 'active',
      sources: [info('a', 'failed', { failure_code: 'FORBIDDEN', failure_message: 'forbidden' })],
    });
    const { stalled } = session.getSnapshot();
    expect(stalled).toBeDefined();
    session.pause();
    expect(session.getSnapshot().stalled).toBe(stalled);
    sourceState(session, info('b', 'available', { selected: false }));
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources).toHaveLength(2);
    expect(session.getSnapshot().stalled).toBe(stalled);
    sourceState(
      session,
      info('a', 'failed', { failure_code: 'FORBIDDEN', failure_message: 'forbidden again' }),
    );
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().stalled).toEqual({
      failureClass: 'FORBIDDEN',
      failed: 1,
      message: 'forbidden again',
    });
    void session.close();
  });

  it('keeps the words that the end of a session carried, whatever its cause: a read that completed names the sources it did not read', async () => {
    const message = '3 sources were not read: 3 in a row failed with FORBIDDEN.';
    const completed = open();
    await completed.created({ status: 'active', sources: [info('a', 'streaming')] });
    event(completed.session, { type: 'ended', cause: 'completed', message });
    expect(completed.session.getSnapshot()).toMatchObject({
      state: 'ended',
      cause: undefined,
      endMessage: message,
    });
    event(completed.session, { type: 'ended', cause: 'failed', message: 'later' });
    expect(completed.session.getSnapshot()).toMatchObject({ state: 'ended', endMessage: message });
    const answered = open();
    await answered.created({ status: 'ended', end_cause: 'completed', end_message: message });
    expect(answered.session.getSnapshot()).toMatchObject({
      state: 'ended',
      cause: undefined,
      endMessage: message,
    });
    void completed.session.close();
    void answered.session.close();
  });

  it.each([
    ['closed', 'the plugin closed it', 'ended', undefined],
    ['unknown', 'a cause of a later host', 'ended', undefined],
    [
      'failed',
      "the plugin's own words",
      'failed',
      { stage: 'session', message: "the plugin's own words" },
    ],
    [
      'plugin-stopped',
      'The plugin stopped.',
      'failed',
      { stage: 'session', message: 'The plugin stopped.' },
    ],
  ])(
    'keeps the words of the end %s, which are %j, as the end message, with the state %s',
    async (cause, message, state, expected) => {
      const { session, created } = open();
      await created({ status: 'active' });
      event(session, { type: 'ended', cause, message });
      expect(session.getSnapshot()).toMatchObject({ state, cause: expected, endMessage: message });
      void session.close();
    },
  );

  it('has no end message when the end carried no words, and the failure of the session then says its own', async () => {
    const completed = open();
    await completed.created({ status: 'active' });
    event(completed.session, { type: 'ended', cause: 'completed' });
    expect(completed.session.getSnapshot().endMessage).toBeUndefined();
    const failed = open();
    await failed.created({ status: 'active' });
    event(failed.session, { type: 'ended', cause: 'failed' });
    expect(failed.session.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { message: 'The log session failed.' },
      endMessage: undefined,
    });
    const closed = open();
    await closed.created({ status: 'active' });
    await closed.session.close();
    expect(closed.session.getSnapshot()).toMatchObject({ state: 'ended', endMessage: undefined });
    for (const { session } of [completed, failed]) {
      void session.close();
    }
  });

  it('keeps its own failure over the failure of sources', async () => {
    const { session, created } = open();
    await created({
      status: 'active',
      sources: [info('a', 'failed', { failure_code: 'FORBIDDEN' })],
    });
    event(session, {
      type: 'ended',
      cause: 'connection-lost',
      message: 'The connection to the plugin was lost.',
    });
    expect(session.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { stage: 'session', message: 'The connection to the plugin was lost.' },
    });
    void session.close();
  });
});

describe('events', () => {
  it('follows a source through the states the host gives it, and says a burst of changes as one change on a 50 ms timer', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active' });
    const first = session.getSnapshot();
    const woken = vi.fn();
    session.subscribe(woken);
    sourceState(session, info('a', 'connecting'));
    sourceState(session, info('b', 'connecting'));
    sourceState(session, info('a', 'streaming'));
    expect(session.getSnapshot()).toBe(first);
    expect(woken).not.toHaveBeenCalled();
    vi.advanceTimersByTime(49);
    expect(session.getSnapshot()).toBe(first);
    vi.advanceTimersByTime(1);
    expect(woken).toHaveBeenCalledTimes(1);
    expect(states(session)).toEqual(['a:streaming', 'b:connecting']);
    expect(vi.getTimerCount()).toBe(0);
    void session.close();
  });

  it('gives a source what the host says of it: its label, labels, why it waits, how it failed, and whether it is selected and pinned', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active' });
    sourceState(
      session,
      info('a', 'waiting', {
        label: 'web-0 · app',
        labels: { pod: 'web-0', container: 'app' },
        waiting_reason: 'limit',
        pinned: true,
      }),
    );
    sourceState(session, info('b', 'reconnecting', { failure_message: 'connection reset' }));
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources).toEqual([
      {
        id: 'a',
        label: 'web-0 · app',
        labels: { pod: 'web-0', container: 'app' },
        state: 'waiting',
        message: undefined,
        code: undefined,
        waitingReason: 'limit',
        replay: 'unknown',
        selected: true,
        pinned: true,
      },
      {
        id: 'b',
        label: 'b',
        labels: { pod: 'b' },
        state: 'reconnecting',
        message: 'connection reset',
        code: undefined,
        waitingReason: undefined,
        replay: 'replaying',
        selected: true,
        pinned: false,
      },
    ]);
    sourceState(session, info('a', 'available', { selected: false, pinned: false }));
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources[0]).toMatchObject({
      state: 'available',
      waitingReason: undefined,
      selected: false,
      pinned: false,
    });
    void session.close();
  });

  it.each([
    ['its label', info('a', 'streaming'), { label: 'renamed' }, { label: 'renamed' }],
    [
      'its labels',
      info('a', 'streaming'),
      { labels: { pod: 'a', node: 'n1' } },
      { labels: { pod: 'a', node: 'n1' } },
    ],
    [
      'the words of a source that reconnects',
      info('a', 'reconnecting', { failure_message: 'connection reset' }),
      { failure_message: 'timeout' },
      { message: 'timeout' },
    ],
    [
      'the class of the failure of a source',
      info('a', 'failed', { failure_code: 'NOT_FOUND', failure_message: 'gone' }),
      { failure_code: 'FORBIDDEN' },
      { code: 'FORBIDDEN' },
    ],
    [
      'why a source waits: the breaker changes the reason and not the state',
      info('a', 'waiting', { waiting_reason: 'limit' }),
      { waiting_reason: 'breaker' },
      { waitingReason: 'breaker' },
    ],
    [
      'whether a source is selected',
      info('a', 'waiting', { waiting_reason: 'limit' }),
      { selected: false },
      { selected: false },
    ],
    [
      'whether a source is pinned',
      info('a', 'waiting', { waiting_reason: 'limit' }),
      { pinned: true },
      { pinned: true },
    ],
    ['its state', info('a', 'connecting'), { state: 'streaming' }, { state: 'streaming' }],
  ])(
    'shows a change of only %s, once, whichever of the things that make up a source it is',
    async (_what, before, change, expected) => {
      vi.useFakeTimers();
      const { session, created } = open();
      await created({ status: 'active', sources: [before] });
      vi.advanceTimersByTime(50);
      const first = session.getSnapshot();
      const woken = vi.fn();
      session.subscribe(woken);
      sourceState(session, { ...before, ...change });
      vi.advanceTimersByTime(50);
      expect(woken).toHaveBeenCalledTimes(1);
      expect(session.getSnapshot()).not.toBe(first);
      expect(session.getSnapshot().sources[0]).toMatchObject(expected);
      void session.close();
    },
  );

  it('keeps an object for a source that did not change: a row compares it by identity', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', sources: [info('a', 'streaming'), info('b', 'streaming')] });
    vi.advanceTimersByTime(50);
    const [a, b] = session.getSnapshot().sources;
    sourceState(session, info('b', 'failed'));
    vi.advanceTimersByTime(50);
    const [nextA, nextB] = session.getSnapshot().sources;
    expect(nextA).toBe(a);
    expect(nextB).not.toBe(b);
    void session.close();
  });

  it('says a summary and a source together as one change, and keeps the latest revision: an older summary that comes late changes nothing', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active' });
    const woken = vi.fn();
    session.subscribe(woken);
    event(session, {
      type: 'summary',
      summary: summary({
        total: 340,
        selected: 20,
        streaming: 18,
        waiting: 2,
        pending: 0,
        failed: 0,
        revision: 4,
        catalog_stopped: true,
      }),
    });
    sourceState(session, info('a', 'streaming'));
    event(session, {
      type: 'summary',
      summary: summary({ total: 341, selected: 20, streaming: 19, revision: 5 }),
    });
    expect(woken).not.toHaveBeenCalled();
    vi.advanceTimersByTime(50);
    expect(woken).toHaveBeenCalledTimes(1);
    expect(session.getSnapshot().summary).toEqual({
      total: 341,
      selected: 20,
      streaming: 19,
      failureClass: '',
      limit: 20,
      ceiling: 100,
      revision: 5,
      catalogStopped: false,
    });
    event(session, { type: 'summary', summary: summary({ total: 1, streaming: 0, revision: 4 }) });
    vi.advanceTimersByTime(200);
    expect(woken).toHaveBeenCalledTimes(1);
    expect(session.getSnapshot().summary?.revision).toBe(5);
    // The same revision again is the latest counts: a change of the state of a source is not a change of the revision.
    event(session, {
      type: 'summary',
      summary: summary({ total: 341, selected: 20, streaming: 20, revision: 5 }),
    });
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().summary?.streaming).toBe(20);
    void session.close();
  });

  it('says nothing of an event that changes nothing: the same state of a source, the same summary', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({
      status: 'active',
      summary: summary({ revision: 3 }),
      sources: [info('a', 'streaming')],
    });
    vi.advanceTimersByTime(50);
    const woken = vi.fn();
    session.subscribe(woken);
    const before = session.getSnapshot();
    sourceState(session, info('a', 'streaming'));
    event(session, { type: 'summary', summary: summary({ revision: 3 }) });
    event(session, { type: 'ready' });
    expect(vi.getTimerCount()).toBe(0);
    vi.advanceTimersByTime(200);
    expect(woken).not.toHaveBeenCalled();
    expect(session.getSnapshot()).toBe(before);
    void session.close();
  });

  it('lists a source that only an event named, and keeps the order in which it heard of them', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', sources: [info('b', 'streaming')] });
    sourceState(session, info('a', 'streaming'));
    sourceState(session, info('c', 'connecting'));
    vi.advanceTimersByTime(50);
    expect(states(session)).toEqual(['b:streaming', 'a:streaming', 'c:connecting']);
    void session.close();
  });

  it('publishes a burst of 500 sources as one change', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active' });
    const woken = vi.fn();
    session.subscribe(woken);
    for (let index = 0; index < 500; index++) {
      sourceState(session, info(`pod-${String(index)}/app`, 'connecting'));
    }
    expect(woken).not.toHaveBeenCalled();
    vi.advanceTimersByTime(50);
    expect(woken).toHaveBeenCalledTimes(1);
    expect(session.getSnapshot().sources).toHaveLength(500);
    void session.close();
  });

  it('ignores an event type, a state and a payload it does not know: no change, no notice, no throw', async () => {
    vi.useFakeTimers();
    const errors = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { session, created } = open();
    await created({
      status: 'active',
      summary: summary({ revision: 2 }),
      sources: [info('a', 'streaming')],
    });
    vi.advanceTimersByTime(50);
    const before = session.getSnapshot();
    const woken = vi.fn();
    session.subscribe(woken);
    const unread: unknown[] = [
      { type: 'quantum' },
      { type: 'source_state' },
      { type: 'source_state', source: info('a', 'hibernating') },
      { type: 'source_state', source: info('a', 'unknown') },
      { type: 'source_state', source: info('phantom', 'hibernating') },
      { type: 'source_state', source: 'a' },
      { type: 'caught_up' },
      { type: 'caught_up', ref: { origin: 0, id: 'phantom' } },
      { type: 'summary' },
      { type: 'summary', summary: 'many' },
      { type: 7 },
      { type: '' },
      {},
      null,
      7,
      [],
    ];
    for (const payload of unread) {
      expect(() => {
        event(session, payload);
      }, JSON.stringify(payload)).not.toThrow();
    }
    emit(session.id, 'event', '{not json');
    vi.advanceTimersByTime(500);
    expect(session.getSnapshot()).toBe(before);
    expect(woken).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
    expect(errors).toHaveBeenCalledTimes(1);
    void session.close();
  });

  it('keeps the state of a source it knows when an event for it carries a state it does not know, and applies one that carries a reason it does not know without it', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', sources: [info('a', 'streaming')] });
    sourceState(session, info('a', 'hibernating'));
    sourceState(session, info('b', 'waiting', { waiting_reason: 'quota' }));
    vi.advanceTimersByTime(50);
    expect(
      session
        .getSnapshot()
        .sources.map((source) => [source.id, source.state, source.waitingReason]),
    ).toEqual([
      ['a', 'streaming', undefined],
      ['b', 'waiting', undefined],
    ]);
    void session.close();
  });
});

describe('the answer to the create call', () => {
  it('lists the sources and the summary the host sent, as it said them', async () => {
    const { session, created } = open();
    await created({
      status: 'active',
      summary: summary({ total: 3, selected: 2, streaming: 1, waiting: 1, limit: 1, revision: 2 }),
      sources: [
        info('a', 'streaming', { pinned: true }),
        info('b', 'waiting', { waiting_reason: 'limit' }),
        info('c', 'available', { selected: false }),
      ],
    });
    const snapshot = session.getSnapshot();
    expect(snapshot.state).toBe('streaming');
    expect(snapshot.sources).toEqual([
      {
        id: 'a',
        label: 'a',
        labels: { pod: 'a' },
        state: 'streaming',
        message: undefined,
        code: undefined,
        waitingReason: undefined,
        replay: 'replaying',
        selected: true,
        pinned: true,
      },
      {
        id: 'b',
        label: 'b',
        labels: { pod: 'b' },
        state: 'waiting',
        message: undefined,
        code: undefined,
        waitingReason: 'limit',
        replay: 'unknown',
        selected: true,
        pinned: false,
      },
      {
        id: 'c',
        label: 'c',
        labels: { pod: 'c' },
        state: 'available',
        message: undefined,
        code: undefined,
        waitingReason: undefined,
        replay: 'unknown',
        selected: false,
        pinned: false,
      },
    ]);
    expect(snapshot.summary).toEqual({
      total: 3,
      selected: 2,
      streaming: 1,
      waiting: 1,
      failureClass: '',
      limit: 1,
      ceiling: 100,
      revision: 2,
      catalogStopped: false,
    });
    void session.close();
  });

  it('keeps what an event said before the answer: the answer names only the sources no event named', async () => {
    vi.useFakeTimers();
    const { session, creation } = open();
    sourceState(session, info('a', 'streaming', { pinned: true }));
    event(session, { type: 'summary', summary: summary({ revision: 5, streaming: 1 }) });
    creation.resolve(
      reply(session.id, {
        status: 'active',
        summary: summary({ revision: 5, streaming: 0 }),
        sources: [info('a', 'connecting'), info('b', 'connecting')],
      }),
    );
    await settle();
    vi.advanceTimersByTime(50);
    expect(states(session)).toEqual(['a:streaming', 'b:connecting']);
    expect(session.getSnapshot().sources[0]?.pinned).toBe(true);
    expect(session.getSnapshot().summary?.streaming).toBe(1);
    void session.close();
  });

  it('takes a summary of a later revision than the one an event gave, and not one of an earlier', async () => {
    vi.useFakeTimers();
    const later = open();
    event(later.session, { type: 'summary', summary: summary({ revision: 2 }) });
    await later.created({ summary: summary({ revision: 3, total: 9 }) });
    vi.advanceTimersByTime(50);
    expect(later.session.getSnapshot().summary).toMatchObject({ revision: 3, total: 9 });
    const earlier = open();
    event(earlier.session, { type: 'summary', summary: summary({ revision: 4, total: 4 }) });
    await earlier.created({ summary: summary({ revision: 3, total: 9 }) });
    vi.advanceTimersByTime(50);
    expect(earlier.session.getSnapshot().summary).toMatchObject({ revision: 4, total: 4 });
    void later.session.close();
    void earlier.session.close();
  });

  it('replaces what a table entry made of a source with what the answer says of it', async () => {
    vi.useFakeTimers();
    const { session, creation } = open();
    emit(session.id, 'lines', frame([entry(1, 'a', { label: 'from the entry' })], [line(1, 'x')]));
    expect(session.getSnapshot().sources[0]).toMatchObject({
      label: 'from the entry',
      state: 'streaming',
      pinned: false,
    });
    creation.resolve(
      reply(session.id, {
        status: 'active',
        sources: [info('a', 'connecting', { label: 'from the answer', pinned: true })],
      }),
    );
    await settle();
    // The answer is a snapshot taken when the call was answered, and an entry is no event: the answer holds the fuller word.
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources[0]).toMatchObject({
      label: 'from the answer',
      state: 'connecting',
      pinned: true,
    });
    void session.close();
  });

  it('keeps what an event said of a source that a table entry named first, as the answer is no newer: the latest event wins over the snapshot, whichever came first', async () => {
    vi.useFakeTimers();
    const { session, creation } = open();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    sourceState(
      session,
      info('a', 'failed', { failure_code: 'FORBIDDEN', failure_message: 'pods/log is forbidden' }),
    );
    creation.resolve(reply(session.id, { status: 'active', sources: [info('a', 'streaming')] }));
    await settle();
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources[0]).toMatchObject({
      id: 'a',
      state: 'failed',
      code: 'FORBIDDEN',
      message: 'pods/log is forbidden',
    });
    // An event that comes after the answer is newer than it.
    sourceState(session, info('a', 'streaming'));
    vi.advanceTimersByTime(50);
    expect(states(session)).toEqual(['a:streaming']);
    void session.close();
  });

  it('does not bring the sources of a session back to life when it ended before it was answered: an answer that lists them as opening finds them ended', async () => {
    vi.useFakeTimers();
    const { session, creation } = open();
    sourceState(session, info('a', 'streaming'));
    event(session, { type: 'ended', cause: 'completed' });
    creation.resolve(
      reply(session.id, {
        status: 'active',
        sources: [
          info('a', 'connecting'),
          info('b', 'connecting'),
          info('c', 'waiting', { waiting_reason: 'limit' }),
        ],
      }),
    );
    await settle();
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().state).toBe('ended');
    // The sources that held a slot are over with the session, and the one that waited is as the host said it.
    expect(states(session)).toEqual(['a:ended', 'b:ended', 'c:waiting']);
    void session.close();
  });

  it('ends the session when the answer says it already ended, with the cause the host gives', async () => {
    const completed = open();
    await completed.created({ status: 'ended', end_cause: 'completed' });
    expect(completed.session.getSnapshot()).toMatchObject({ state: 'ended', cause: undefined });
    const failed = open();
    await failed.created({ status: 'ended', end_cause: 'failed', end_message: 'plugin crashed' });
    expect(failed.session.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { stage: 'session', message: 'plugin crashed' },
    });
    void completed.session.close();
    void failed.session.close();
  });

  it('accepts an answer that lists no sources, and one that lists them as null', async () => {
    const { session, created } = open();
    await created({ sources: null, summary: undefined });
    expect(session.getSnapshot()).toMatchObject({
      state: 'starting',
      cause: undefined,
      sources: [],
      summary: undefined,
    });
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    expect(texts(session)).toEqual(['x']);
    void session.close();
  });

  it('is ignored when it comes after the close', async () => {
    const { session, creation } = open();
    const closing = session.close();
    creation.resolve(reply(session.id, { sources: [info('late', 'streaming')] }));
    await closing;
    await settle();
    expect(session.getSnapshot().sources).toEqual([]);
    expect(listenerCount()).toBe(0);
  });
});

describe('a creation that fails or is overtaken', () => {
  it('drops what the host sent for a session that was never made: its lines, and what its events said of its sources and its counts', async () => {
    const { session, creation } = open();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x'), line(1, 'y')]));
    sourceState(session, info('b', 'connecting'));
    event(session, { type: 'summary', summary: summary({ revision: 2, streaming: 1 }) });
    expect(session.stats().held).toBe(2);
    creation.reject(forbidden());
    await settle();
    expect(session.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { stage: 'create', failureClass: 'FORBIDDEN' },
      sources: [],
      summary: undefined,
    });
    expect(session.read(10)).toEqual({ lines: [], dropped: 0, held: 0 });
    expect(session.stats().held).toBe(0);
    expect(listenerCount()).toBe(0);
  });

  it('drops it the same when the host answers no session', async () => {
    const { session, creation } = open();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    creation.resolve(null);
    await settle();
    expect(session.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { stage: 'create', message: 'Log provider returned an invalid session.' },
      sources: [],
    });
    expect(session.read(10)).toEqual({ lines: [], dropped: 0, held: 0 });
  });

  it('keeps what it took of a session that was made: an answer that comes does not drop the lines', async () => {
    const { session, created } = open();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    await created({ status: 'active' });
    expect(texts(session)).toEqual(['x']);
    void session.close();
  });

  it.each([
    [
      'plugin-stopped',
      'The plugin stopped.',
      'failed',
      { stage: 'session', message: 'The plugin stopped.' },
    ],
    [
      'connection-lost',
      'The connection to the plugin was lost.',
      'failed',
      { stage: 'session', message: 'The connection to the plugin was lost.' },
    ],
    [
      'failed',
      "the plugin's own words",
      'failed',
      { stage: 'session', message: "the plugin's own words" },
    ],
    ['completed', '', 'ended', undefined],
  ])(
    'ends with the state that the end of the session (%s) gave, when the host answers the creation that its session does not exist: the creation was overtaken',
    async (cause, message, state, expected) => {
      const { session, creation } = open();
      emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
      event(session, { type: 'ended', cause, ...(message === '' ? {} : { message }) });
      creation.reject(notFound(session.id));
      await settle();
      expect(session.getSnapshot()).toMatchObject({ state, cause: expected });
      expect(session.getSnapshot().state).toBe(state);
      // What it took is dropped all the same, and the host holds nothing: there is nothing to close.
      expect(session.read(10)).toEqual({ lines: [], dropped: 0, held: 0 });
      expect(listenerCount()).toBe(0);
      await session.close();
      expect(transport.close).not.toHaveBeenCalled();
    },
  );

  it('fails with the error of the creation when no end was told: the creation was refused', async () => {
    const { session, creation } = open();
    creation.reject(notFound(session.id));
    await settle();
    expect(session.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { stage: 'create', message: `Session '${session.id}' was not found.` },
    });
    expect(session.getSnapshot().cause?.error?.status).toBe(404);
    expect(listenerCount()).toBe(0);
    await session.close();
    expect(transport.close).not.toHaveBeenCalled();
  });

  it('does not take another error of the creation for an overtaken creation: the end that was told does not hide it', async () => {
    const { session, creation } = open();
    event(session, { type: 'ended', cause: 'completed' });
    expect(session.getSnapshot().state).toBe('ended');
    creation.reject(forbidden());
    await settle();
    expect(session.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { stage: 'create', failureClass: 'FORBIDDEN' },
    });
  });

  it('does not take an error of another kind that is also a 404 (a plugin that is not found) for an overtaken creation', async () => {
    const { session, creation } = open();
    event(session, { type: 'ended', cause: 'completed' });
    creation.reject(
      new Error(
        JSON.stringify({
          type: 'omniview:plugin/not-found',
          title: 'Plugin not found',
          status: 404,
          detail: 'Plugin was not found.',
        }),
      ),
    );
    await settle();
    expect(session.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { stage: 'create', message: 'Plugin was not found.' },
    });
  });
});

describe('replay: what the host says of the replay of a source, and the lines a rate may count', () => {
  it('lists a source that opens as replaying when the host marks replays, and live from its word that the replay is over', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({
      status: 'active',
      replay_markers: true,
      sources: [
        info('a', 'streaming'),
        info('b', 'connecting'),
        info('c', 'waiting', { waiting_reason: 'limit' }),
      ],
    });
    expect(session.getSnapshot().sources.map((source) => source.replay)).toEqual([
      'replaying',
      'replaying',
      'unknown',
    ]);
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources.map((source) => source.replay)).toEqual([
      'live',
      'replaying',
      'unknown',
    ]);
    void session.close();
  });

  it('lists every source as unknown when the host does not mark replays: it never says when one is over', async () => {
    const { session, created } = open();
    await created({
      status: 'active',
      replay_markers: false,
      sources: [info('a', 'streaming'), info('b', 'connecting')],
    });
    expect(session.getSnapshot().sources.map((source) => source.replay)).toEqual([
      'unknown',
      'unknown',
    ]);
    void session.close();
  });

  it('learns that replays are marked from the table, when it comes before the answer: the sources it heard of before wait too', async () => {
    vi.useFakeTimers();
    const { session, creation } = open();
    sourceState(session, info('b', 'connecting'));
    emit(
      session.id,
      'lines',
      frame([entry(1, 'a', { replay: true })], [line(1, 'old', { replay: true })]),
    );
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources.map((source) => `${source.id}:${source.replay}`)).toEqual([
      'b:replaying',
      'a:replaying',
    ]);
    creation.resolve(reply(session.id, { replay_markers: true }));
    await settle();
    void session.close();
  });

  it('takes the word of the table over its own guess: an opening that does not replay is not waited for', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', replay_markers: true, sources: [info('a', 'streaming')] });
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources[0]?.replay).toBe('unknown');
    void session.close();
  });

  it('keeps the word of a table entry that said an opening does not replay when the answer then says that replays are marked', async () => {
    vi.useFakeTimers();
    const { session, creation } = open();
    sourceState(session, info('a', 'connecting'));
    sourceState(session, info('b', 'connecting'));
    // The table speaks for a (it does not replay) and not for b; replays are not known to be marked yet.
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    creation.resolve(reply(session.id, { replay_markers: true }));
    await settle();
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources.map((source) => `${source.id}:${source.replay}`)).toEqual([
      'a:unknown',
      'b:replaying',
    ]);
    void session.close();
  });

  it('waits again when a source opens again with a replay of its own, and keeps what it said when it resumes without one', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({
      status: 'active',
      replay_markers: true,
      sources: [info('a', 'streaming'), info('b', 'streaming')],
    });
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'b' } });
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources.map((source) => source.replay)).toEqual(['live', 'live']);
    // A restart: a new n for a, with a replay. A resume: a new n for b, with none.
    emit(
      session.id,
      'lines',
      frame(
        [entry(2, 'a', { replay: true }), entry(3, 'b')],
        [line(2, 'again', { replay: true }), line(3, 'resumed')],
      ),
    );
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources.map((source) => source.replay)).toEqual([
      'replaying',
      'live',
    ]);
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources[0]?.replay).toBe('live');
    void session.close();
  });

  it('waits when a source that stopped streaming opens again, unless it was live: its next opening resumes', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({
      status: 'active',
      replay_markers: true,
      sources: [info('a', 'waiting', { waiting_reason: 'limit' }), info('b', 'streaming')],
    });
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'b' } });
    sourceState(session, info('a', 'connecting'));
    sourceState(session, info('b', 'available', { selected: false }));
    vi.advanceTimersByTime(50);
    sourceState(session, info('b', 'connecting'));
    vi.advanceTimersByTime(50);
    expect(
      session
        .getSnapshot()
        .sources.map((source) => `${source.id}:${source.state}:${source.replay}`),
    ).toEqual(['a:connecting:replaying', 'b:connecting:live']);
    void session.close();
  });

  it('remembers the word of a source it had not heard of, for when it does', async () => {
    vi.useFakeTimers();
    const { session, creation } = open();
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    creation.resolve(
      reply(session.id, {
        status: 'active',
        replay_markers: true,
        sources: [info('a', 'streaming'), info('b', 'streaming')],
      }),
    );
    await settle();
    expect(session.getSnapshot().sources.map((source) => `${source.id}:${source.replay}`)).toEqual([
      'a:live',
      'b:replaying',
    ]);
    void session.close();
  });

  it('counts the lines a rate may be made of: not flagged replay, from a source the host said is live, when they are accepted', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({
      status: 'active',
      replay_markers: true,
      sources: [info('a', 'streaming'), info('b', 'streaming')],
    });
    expect(session.stats().live).toBeUndefined();
    emit(
      session.id,
      'lines',
      frame(
        [entry(1, 'a', { replay: true }), entry(2, 'b', { replay: true })],
        [line(1, 'old', { replay: true }), line(2, 'old', { replay: true })],
      ),
    );
    expect(session.stats().live).toBeUndefined();
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    // a is live and nothing is counted yet: a count of none, and not the absence of one.
    expect(session.stats().live).toBe(0);
    emit(
      session.id,
      'lines',
      frame(
        [],
        [line(1, 'live 1'), line(1, 'live 2'), line(2, 'b is not live'), line(9, 'no source')],
      ),
    );
    expect(session.stats().live).toBe(2);
    // Counted when accepted: the bound drops lines, and a reader that is away reads none, and neither changes the count.
    session.read(100);
    expect(session.stats().live).toBe(2);
    sourceState(session, info('a', 'ended'));
    expect(session.stats().live).toBeUndefined();
    void session.close();
  });

  it('keeps a source live that was caught up before its first line: its entry says replay, as it always does when replays are marked, and only a flagged line starts a replay', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', replay_markers: true, sources: [info('a', 'streaming')] });
    // The source opened with nothing to replay: the host says it is caught up at once, and the entry comes with the first line, long after.
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    vi.advanceTimersByTime(50);
    expect(listing(session)).toEqual(['a:streaming:live']);
    expect(session.stats().live).toBe(0);
    emit(
      session.id,
      'lines',
      frame([entry(1, 'a', { replay: true })], [line(1, 'first'), line(1, 'second')]),
    );
    expect(session.stats().live).toBe(2);
    vi.advanceTimersByTime(50);
    expect(listing(session)).toEqual(['a:streaming:live']);
    expect(session.stats().live).toBe(2);
    void session.close();
  });

  it('waits again at the first flagged line of a source that was live, not at its entry: a restart replays, and its own caught_up ends the wait', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', replay_markers: true, sources: [info('a', 'streaming')] });
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    emit(session.id, 'lines', frame([entry(2, 'a', { replay: true })], []));
    vi.advanceTimersByTime(50);
    expect(listing(session)).toEqual(['a:streaming:live']);
    emit(session.id, 'lines', frame([], [line(2, 'again', { replay: true })]));
    expect(listing(session)).toEqual(['a:streaming:replaying']);
    expect(session.stats().live).toBeUndefined();
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    vi.advanceTimersByTime(50);
    expect(listing(session)).toEqual(['a:streaming:live']);
    expect(session.stats().live).toBe(0);
    void session.close();
  });

  it('does not wait for a source that opens again after an opening that did not replay: a resume has the same n, so no entry and no caught_up follow', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', replay_markers: true, sources: [info('a', 'streaming')] });
    // The plugin could not count the replay of this opening: the entry says none.
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    sourceState(session, info('a', 'available', { selected: false }));
    vi.advanceTimersByTime(50);
    sourceState(session, info('a', 'connecting'));
    vi.advanceTimersByTime(50);
    expect(listing(session)).toEqual(['a:connecting:unknown']);
    void session.close();
  });

  it('learns that replays are marked from the word that a replay is over, when it comes before the answer: the sources it heard of before wait too', async () => {
    vi.useFakeTimers();
    const { session, creation } = open();
    sourceState(session, info('b', 'connecting'));
    vi.advanceTimersByTime(50);
    expect(listing(session)).toEqual(['b:connecting:unknown']);
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    vi.advanceTimersByTime(50);
    expect(listing(session)).toEqual(['b:connecting:replaying']);
    creation.resolve(reply(session.id, { replay_markers: true }));
    await settle();
    void session.close();
  });

  it('tells a reader of the lines what the lines say of their source: the listing is published before the lines of a source whose state changed are announced', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({
      status: 'active',
      replay_markers: true,
      sources: [info('a', 'streaming'), info('b', 'waiting', { waiting_reason: 'limit' })],
    });
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    vi.advanceTimersByTime(50);
    const told: string[][] = [];
    session.subscribe(() => {
      told.push(listing(session));
    });
    // b is given a slot, and its first lines come 10 ms after it opened, with the table that names it.
    sourceState(session, info('b', 'connecting'));
    vi.advanceTimersByTime(10);
    sourceState(session, info('b', 'streaming'));
    emit(
      session.id,
      'lines',
      frame([entry(2, 'b', { replay: true })], [line(2, 'old', { replay: true })]),
    );
    expect(told.length).toBeGreaterThan(0);
    for (const seen of told) {
      expect(seen).toEqual(['a:streaming:live', 'b:streaming:replaying']);
    }

    void session.close();
  });
});

describe('what the resource declares', () => {
  const POD = {
    resource: 'k8s:/pods',
    dimensions: [
      { key: 'pod', label: 'Pod' },
      { key: 'container', label: 'Container' },
    ],
    limit_ceiling: 100,
    options: [
      { kind: 'since', label: 'Since' },
      { kind: 'previous', label: 'Previous container' },
      { kind: 'tail', label: 'Tail' },
      { kind: 'unknown', label: 'x' },
      { kind: 'warp', label: 'y' },
    ],
  };

  it('takes the dimensions and the options of the resource the session is on, with the labels the plugin gave, and none it does not know', async () => {
    vi.useFakeTimers();
    transport.supported.mockResolvedValue([
      {
        resource: 'k8s:/other',
        dimensions: [{ key: 'zone', label: 'Zone' }],
        limit_ceiling: 10,
        options: [],
      },
      POD,
    ]);
    const { session, created } = open({ plugin: 'declares-1' });
    await created();
    vi.advanceTimersByTime(50);
    expect(transport.supported).toHaveBeenCalledExactlyOnceWith('declares-1');
    expect(session.getSnapshot().dimensions).toEqual([
      { key: 'pod', label: 'Pod' },
      { key: 'container', label: 'Container' },
    ]);
    expect(session.getSnapshot().options).toEqual({
      since: { label: 'Since' },
      previous: { label: 'Previous container' },
      tail: { label: 'Tail' },
    });
    void session.close();
  });

  it('declares nothing for a resource the plugin does not list, and a call that fails costs the session nothing', async () => {
    vi.useFakeTimers();
    transport.supported.mockResolvedValueOnce([
      {
        resource: 'k8s:/other',
        dimensions: [{ key: 'zone', label: 'Zone' }],
        limit_ceiling: 10,
        options: [],
      },
    ]);
    const unlisted = open({ plugin: 'declares-2' });
    await unlisted.created();
    vi.advanceTimersByTime(50);
    expect(unlisted.session.getSnapshot()).toMatchObject({ dimensions: undefined, options: {} });
    transport.supported.mockRejectedValueOnce(new Error('plugin not found'));
    const failed = open({ plugin: 'declares-3' });
    await failed.created({ status: 'active' });
    vi.advanceTimersByTime(50);
    expect(failed.session.getSnapshot()).toMatchObject({
      state: 'streaming',
      dimensions: undefined,
      options: {},
    });
    void unlisted.session.close();
    void failed.session.close();
  });

  it('asks the host once for each session, and not once for each plugin: a plugin that was updated or started again is read again, and each plugin is asked for its own', async () => {
    vi.useFakeTimers();
    // The plugin as it was before it was updated: its resource has one dimension, and says none of the options.
    transport.supported.mockResolvedValueOnce([
      { ...POD, dimensions: [{ key: 'pod', label: 'Pod' }], options: [] },
    ]);
    const before = open({ plugin: 'declares-4' });
    await before.created();
    vi.advanceTimersByTime(50);
    transport.supported.mockResolvedValueOnce([POD]);
    const after = open({ plugin: 'declares-4' });
    transport.supported.mockResolvedValueOnce([POD]);
    const next = open({ plugin: 'declares-5' });
    await after.created();
    await next.created();
    vi.advanceTimersByTime(50);
    expect(transport.supported.mock.calls.map(([plugin]) => plugin)).toEqual([
      'declares-4',
      'declares-4',
      'declares-5',
    ]);
    expect(before.session.getSnapshot()).toMatchObject({
      dimensions: [{ key: 'pod', label: 'Pod' }],
      options: {},
    });
    expect(after.session.getSnapshot().dimensions).toEqual([
      { key: 'pod', label: 'Pod' },
      { key: 'container', label: 'Container' },
    ]);
    expect(after.session.getSnapshot().options).toEqual({
      since: { label: 'Since' },
      previous: { label: 'Previous container' },
      tail: { label: 'Tail' },
    });
    expect(next.session.getSnapshot().dimensions).toHaveLength(2);
    for (const { session } of [before, after, next]) {
      void session.close();
    }
  });

  it('asks for every session, whatever it was answered before: a call that failed, an answer that listed nothing, and an answer that listed the resource', async () => {
    vi.useFakeTimers();
    transport.supported.mockRejectedValueOnce(new Error('plugin not found'));
    const first = open({ plugin: 'declares-6' });
    await first.created();
    transport.supported.mockResolvedValueOnce([]);
    const second = open({ plugin: 'declares-6' });
    await second.created();
    transport.supported.mockResolvedValueOnce([POD]);
    const third = open({ plugin: 'declares-6' });
    await third.created();
    vi.advanceTimersByTime(50);
    expect(transport.supported).toHaveBeenCalledTimes(3);
    expect(third.session.getSnapshot().dimensions).toHaveLength(2);
    transport.supported.mockResolvedValueOnce([POD]);
    const fourth = open({ plugin: 'declares-6' });
    await fourth.created();
    vi.advanceTimersByTime(50);
    expect(transport.supported).toHaveBeenCalledTimes(4);
    expect(fourth.session.getSnapshot().dimensions).toHaveLength(2);
    for (const { session } of [first, second, third, fourth]) {
      void session.close();
    }
  });

  it('hears nothing of a plugin once it is closed', async () => {
    vi.useFakeTimers();
    const answer = Promise.withResolvers<unknown>();
    transport.supported.mockReturnValueOnce(answer.promise);
    const { session, created } = open({ plugin: 'declares-7' });
    await created();
    const closing = session.close();
    answer.resolve([POD]);
    await closing;
    await settle();
    expect(vi.getTimerCount()).toBe(0);
    expect(session.getSnapshot().dimensions).toBeUndefined();
  });
});

describe('close', () => {
  it('releases every listener and timer it took, now, and closes the session once', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active' });
    // Each timer is armed by its own cause: the window of the acknowledgement of lines (250 ms) by a payload, and the publication of a change (50 ms) by an event. The lines of a source whose change is not published yet publish it at once, so the event is of
    // another source than the lines.
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')], undefined, 1));
    sourceState(session, info('b', 'connecting'));
    emit(session.id, 'lines', frame([], [line(1, 'y')], undefined, 2));
    const subscribed = vi.fn();
    const unsubscribe = session.subscribe(subscribed);
    expect(listenerCount()).toBe(2);
    expect(vi.getTimerCount()).toBe(2);
    const closing = session.close();
    expect(listenerCount()).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
    expect(session.close()).toBe(closing);
    await closing;
    expect(transport.close).toHaveBeenCalledTimes(1);
    expect(transport.close).toHaveBeenCalledWith(
      transport.create.mock.calls[0]![0],
      'conn-1',
      session.id,
    );
    // The last status reached the subscriber, and it hears nothing after.
    expect(subscribed).toHaveBeenCalledTimes(1);
    expect(session.getSnapshot().state).toBe('ended');
    expect(states(session)).toEqual(['a:ended', 'b:ended']);
    emit(session.id, 'lines', frame([], [line(1, 'late')], undefined, 3));
    event(session, { type: 'ended', cause: 'failed', message: 'late' });
    sourceState(session, info('c', 'streaming'));
    expect(vi.getTimerCount()).toBe(0);
    expect(subscribed).toHaveBeenCalledTimes(1);
    expect(session.getSnapshot().state).toBe('ended');
    // The second payload waited for the end of the window, and the end of the window never came: nothing is acknowledged after the close, the one the first payload had made apart.
    vi.advanceTimersByTime(1000);
    expect(transport.ack).toHaveBeenCalledExactlyOnceWith(
      transport.create.mock.calls[0]![0],
      'conn-1',
      session.id,
      1,
    );
    unsubscribe();
  });

  it('leaves no timer when the call is still out: the two minutes it waited for are not waited', async () => {
    vi.useFakeTimers();
    const { session } = open();
    expect(vi.getTimerCount()).toBe(1);
    await session.close();
    expect(vi.getTimerCount()).toBe(0);
    expect(listenerCount()).toBe(0);
  });

  it('is deaf, empty and still afterwards', async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    await session.close();
    expect(session.read(10)).toEqual({ lines: [], dropped: 0, held: 0 });
    expect(session.stats().held).toBe(0);
    session.pause();
    session.resume();
    expect(session.getSnapshot().paused).toBe(false);
    const late = vi.fn();
    session.subscribe(late)();
    session.subscribe(late);
    expect(late).not.toHaveBeenCalled();
    expect(listenerCount()).toBe(0);
  });

  it('cancels the call that is still out, waits for it, then closes the session', async () => {
    const { session, creation } = open();
    const order: string[] = [];
    creation.oncancelled = () => {
      order.push('cancelled');
    };
    transport.close.mockImplementation(() => {
      order.push('closed');
      return Promise.resolve();
    });
    const closing = session.close();
    expect(listenerCount()).toBe(0);
    await closing;
    expect(order).toEqual(['cancelled', 'closed']);
    expect(session.getSnapshot().state).toBe('ended');
  });

  it('asks the host for nothing when the session never opened', async () => {
    const { session, creation } = open();
    creation.reject(new Error('refused'));
    await settle();
    await session.close();
    expect(transport.close).not.toHaveBeenCalled();
  });

  it('does not mind a session the host no longer knows, and rejects for any other refusal', async () => {
    const gone = open();
    await gone.created();
    transport.close.mockRejectedValueOnce(
      new Error(
        JSON.stringify({
          type: 'urn:omniview:session-not-found',
          title: 'Not found',
          status: 404,
          detail: 'log session not found',
        }),
      ),
    );
    await expect(gone.session.close()).resolves.toBeUndefined();

    const refused = open();
    await refused.created();
    const failure = new Error(
      JSON.stringify({
        type: 'urn:omniview:internal',
        title: 'Internal',
        status: 500,
        detail: 'boom',
      }),
    );
    transport.close.mockRejectedValueOnce(failure);
    await expect(refused.session.close()).rejects.toBe(failure);
    // Closed all the same.
    expect(refused.session.getSnapshot().state).toBe('ended');
    expect(listenerCount()).toBe(0);
  });

  it('leaves no listener behind when a session is opened and closed again and again', async () => {
    for (let index = 0; index < 5; index++) {
      const { session, created } = open();
      await created();
      emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
      session.subscribe(() => undefined);
      await session.close();
    }
    expect(listenerCount()).toBe(0);
  });

  it('is given the answer already reserved by a subscriber that closes the session when it hears it end: one more notification, and one close of the session', async () => {
    const errors = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { session, created } = open();
    await created();
    let notified = 0;
    const answers: Array<Promise<void>> = [];
    session.subscribe(() => {
      notified++;
      // On every notification, as a careless subscriber would; the bound only keeps a run against code that recurses short.
      if (notified < 50) {
        answers.push(session.close());
      }
    });
    event(session, { type: 'ended', cause: 'completed' });
    await Promise.all(answers);
    expect(notified).toBe(2);
    expect(new Set(answers).size).toBe(1);
    expect(transport.close).toHaveBeenCalledTimes(1);
    expect(errors).not.toHaveBeenCalled();
    expect(listenerCount()).toBe(0);
  });

  it('is given the same answer when it closes the session in reply to the close it hears', async () => {
    const { session, created } = open();
    await created();
    let nested: Promise<void> | undefined;
    session.subscribe(() => {
      nested ??= session.close();
    });
    const outer = session.close();
    expect(nested).toBe(outer);
    await outer;
    expect(transport.close).toHaveBeenCalledTimes(1);
  });
});

describe('acknowledging the lines it has taken in', () => {
  /** The numbers of the payloads that were acknowledged, in the order the host was told. */
  const acknowledged = (): unknown[] => transport.ack.mock.calls.map(([, , , seq]) => seq);

  it('tells the host the highest payload it has taken in, for the session, the plugin and the connection that made it, and the first at once', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')], undefined, 1));
    expect(transport.ack).toHaveBeenCalledExactlyOnceWith(
      transport.create.mock.calls[0]![0],
      'conn-1',
      session.id,
      1,
    );
    void session.close();
  });

  it('makes at most one call in 250 ms, and one more at the end of the window for what came in it: the host hears of the last payload whatever its pace', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')], undefined, 1));
    vi.advanceTimersByTime(100);
    emit(session.id, 'lines', frame([], [line(1, 'y')], undefined, 2));
    vi.advanceTimersByTime(100);
    emit(session.id, 'lines', frame([], [line(1, 'z')], undefined, 3));
    expect(acknowledged()).toEqual([1]);
    vi.advanceTimersByTime(49);
    expect(acknowledged()).toEqual([1]);
    vi.advanceTimersByTime(1);
    expect(acknowledged()).toEqual([1, 3]);
    // The call at the end of the window begins another.
    vi.advanceTimersByTime(100);
    emit(session.id, 'lines', frame([], [line(1, 'w')], undefined, 4));
    vi.advanceTimersByTime(149);
    expect(acknowledged()).toEqual([1, 3]);
    vi.advanceTimersByTime(1);
    expect(acknowledged()).toEqual([1, 3, 4]);
    // A window in which nothing came in leaves nothing behind, and the payload after it goes at once.
    vi.advanceTimersByTime(250);
    expect(vi.getTimerCount()).toBe(0);
    expect(acknowledged()).toEqual([1, 3, 4]);
    emit(session.id, 'lines', frame([], [line(1, 'v')], undefined, 5));
    expect(acknowledged()).toEqual([1, 3, 4, 5]);
    void session.close();
  });

  it('takes in a payload that has no lines, as the host sends one in the place of the lines it dropped, and acknowledges it as the others', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [], { 1: 3 }, 5));
    expect(acknowledged()).toEqual([5]);
    emit(session.id, 'lines', JSON.stringify({ seq: 6 }));
    vi.advanceTimersByTime(250);
    expect(acknowledged()).toEqual([5, 6]);
    void session.close();
  });

  it('acknowledges what it holds while the reader is paused, and what the bound lets go of: it has taken the payload in, which is not what is on the screen', async () => {
    vi.useFakeTimers();
    const { session, created } = open({}, { maxBufferedLines: 1 });
    await created();
    session.pause();
    emit(
      session.id,
      'lines',
      frame([entry(1, 'a')], [line(1, 'x'), line(1, 'y'), line(1, 'z')], undefined, 1),
    );
    expect(session.stats()).toMatchObject({ held: 1, dropped: 2 });
    expect(acknowledged()).toEqual([1]);
    void session.close();
  });

  it('acknowledges nothing for a payload that has no number, or none above what was acknowledged: a host that does not number the payloads is not asked a question it cannot answer', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created();
    for (const seq of [undefined, 0, -1, 1.5, '7', null, true]) {
      emit(
        session.id,
        'lines',
        JSON.stringify({
          ...(seq === undefined ? {} : { seq }),
          sources: [entry(1, 'a')],
          lines: [line(1, 'x')],
        }),
      );
    }

    vi.advanceTimersByTime(1000);
    expect(acknowledged()).toEqual([]);
    emit(session.id, 'lines', frame([], [line(1, 'y')], undefined, 3));
    emit(session.id, 'lines', frame([], [line(1, 'y')], undefined, 2));
    emit(session.id, 'lines', frame([], [line(1, 'y')], undefined, 6));
    emit(session.id, 'lines', frame([], [line(1, 'y')], undefined, 5));
    vi.advanceTimersByTime(1000);
    // The highest it has taken in is told, whatever came after it.
    expect(acknowledged()).toEqual([3, 6]);
    void session.close();
  });

  it('never acknowledges after the close, and drops the window it was waiting for', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')], undefined, 1));
    emit(session.id, 'lines', frame([], [line(1, 'y')], undefined, 2));
    void session.close();
    expect(vi.getTimerCount()).toBe(0);
    emit(session.id, 'lines', frame([], [line(1, 'z')], undefined, 3));
    vi.advanceTimersByTime(1000);
    expect(acknowledged()).toEqual([1]);
  });

  it('does not acknowledge the payload that a listener closed the session for: the lines were taken in, and the session is closed', async () => {
    const { session, created } = open();
    await created();
    session.subscribe(() => {
      void session.close();
    });
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')], undefined, 1));
    expect(session.getSnapshot().state).toBe('ended');
    expect(transport.ack).not.toHaveBeenCalled();
  });

  it('does not acknowledge for a session whose creation failed: the host has none', async () => {
    vi.useFakeTimers();
    const { session, creation } = open();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')], undefined, 1));
    emit(session.id, 'lines', frame([], [line(1, 'y')], undefined, 2));
    creation.reject(forbidden());
    await settle();
    expect(session.getSnapshot().state).toBe('failed');
    expect(vi.getTimerCount()).toBe(0);
    vi.advanceTimersByTime(1000);
    expect(acknowledged()).toEqual([1]);
  });

  it('ignores an acknowledgement that fails, and makes the next: the host may not know the session any more', async () => {
    vi.useFakeTimers();
    const errors = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    // The spy of the test takes a hand in every promise a mock returns, and so no rejection of one is left unhandled: the failure is given as a thenable of the test's own, which says whether anyone but the spy catches it.
    let caught = false;
    const reason = new Error("the window is not the session's");
    const failure = {
      then: (_fulfilled: unknown, rejected?: (error: unknown) => unknown): unknown => {
        queueMicrotask(() => rejected?.(reason));
        return failure;
      },
      catch: (rejected: (error: unknown) => unknown): unknown => {
        caught = true;
        return failure.then(undefined, rejected);
      },
    };
    transport.ack.mockReturnValueOnce(failure);
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')], undefined, 1));
    await settle();
    expect(errors).not.toHaveBeenCalled();
    expect(caught).toBe(true);
    expect(session.getSnapshot().state).toBe('streaming');
    emit(session.id, 'lines', frame([], [line(1, 'y')], undefined, 2));
    vi.advanceTimersByTime(250);
    expect(acknowledged()).toEqual([1, 2]);
    expect(texts(session)).toEqual(['x', 'y']);
    void session.close();
  });

  it('acknowledges the payloads that it took over from what was heard while the call was being made, as one payload: its highest', () => {
    const creation = CancellablePromise.withResolvers<Reply>();
    transport.create.mockImplementation((_plugin, _connection, encoded) => {
      const { session_id: id } = JSON.parse(encoded) as { session_id: string };
      emit(id, 'lines', frame([entry(1, 'a')], [line(1, 'x')], undefined, 1));
      emit(id, 'lines', frame([], [line(1, 'y')], undefined, 2));
      return creation.promise;
    });
    const session = openLogSession(request());
    expect(transport.ack).toHaveBeenCalledExactlyOnceWith(
      expect.any(String),
      'conn-1',
      session.id,
      2,
    );
    void session.close();
  });
});

describe('the sources that were removed', () => {
  const removed = (index: number, over: Reply = {}): Reply =>
    info(`pod-${String(index)}/app`, 'removed', { selected: false, ...over });
  const ids = (session: LogSession): string[] =>
    session.getSnapshot().sources.map((source) => source.id);

  it('lists at most 1,000 of them, the latest to be removed, as the catalog of the plugin keeps them', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', sources: [info('live', 'streaming')] });
    for (let index = 0; index < 1005; index++) {
      sourceState(session, removed(index));
    }

    vi.advanceTimersByTime(50);
    const listed = ids(session);
    expect(listed).toHaveLength(1001);
    expect(listed.slice(0, 3)).toEqual(['live', 'pod-5/app', 'pod-6/app']);
    expect(listed.at(-1)).toBe('pod-1004/app');
    expect(states(session).filter((each) => each.endsWith(':streaming'))).toEqual([
      'live:streaming',
    ]);
    void session.close();
  });

  it('keeps the removed sources that the selection pins, and counts them for none of the 1,000', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active' });
    sourceState(session, removed(0, { pinned: true }));
    for (let index = 1; index <= 1002; index++) {
      sourceState(session, removed(index));
    }

    vi.advanceTimersByTime(50);
    const listed = ids(session);
    expect(listed).toHaveLength(1001);
    expect(listed.slice(0, 2)).toEqual(['pod-0/app', 'pod-3/app']);
    void session.close();
  });

  it('keeps a removed source whose lines are still held, and lets it go once they are read', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active' });
    emit(session.id, 'lines', frame([entry(1, 'pod-0/app')], [line(1, 'its last words')]));
    for (let index = 0; index <= 1000; index++) {
      sourceState(session, removed(index));
    }

    vi.advanceTimersByTime(50);
    // The oldest to be removed has a line that nobody read yet: the next to be removed, which has none, is the one that goes.
    expect(ids(session)).toHaveLength(1000);
    expect(ids(session).slice(0, 2)).toEqual(['pod-0/app', 'pod-2/app']);
    expect(texts(session)).toEqual(['its last words']);
    sourceState(session, removed(1001));
    vi.advanceTimersByTime(50);
    expect(ids(session)).toHaveLength(1000);
    expect(ids(session).slice(0, 2)).toEqual(['pod-2/app', 'pod-3/app']);
    void session.close();
  });

  it('does not forget a source that came back after it was removed: it is no longer one of them', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active' });
    sourceState(session, removed(0));
    sourceState(session, info('pod-0/app', 'available', { selected: false }));
    for (let index = 1; index <= 1001; index++) {
      sourceState(session, removed(index));
    }

    vi.advanceTimersByTime(50);
    expect(ids(session)).toHaveLength(1001);
    expect(ids(session).slice(0, 2)).toEqual(['pod-0/app', 'pod-2/app']);
    expect(session.getSnapshot().sources[0]?.state).toBe('available');
    void session.close();
  });
});
