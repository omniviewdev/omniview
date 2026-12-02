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
  close: vi.fn<(plugin: string, connection: string, session: string) => unknown>(() => Promise.resolve()),
  supported: vi.fn<(plugin: string) => unknown>(() => Promise.resolve([])),
  listSources: vi.fn<(plugin: string, connection: string, session: string, encoded: string) => unknown>(),
  listFacets: vi.fn<(plugin: string, connection: string, session: string, encoded: string) => unknown>(),
  update: vi.fn<(plugin: string, connection: string, session: string, encoded: string) => unknown>(),
}));
vi.mock('./bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/logsv2/servicewrapper', () => ({
  CreateSession: transport.create,
  CloseSession: transport.close,
  GetSupportedResources: transport.supported,
  ListSources: transport.listSources,
  ListFacetValues: transport.listFacets,
  UpdateSelection: transport.update,
}));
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
const listenerCount = (): number => [...transport.listeners.values()].reduce((count, listeners) => count + listeners.size, 0);

/** Each session is of a plugin of its own: what a plugin declares is kept for the life of the page. */
let plugins = 0;
const request = (over: Partial<LogSessionOpenRequest> = {}): LogSessionOpenRequest => ({
  plugin: `plugin-${String(++plugins)}`,
  connection: 'conn-1',
  origins: [{ resourceKey: 'k8s:/pods', resourceId: 'web-0' }],
  ...over,
});

type Reply = Record<string, unknown>;
const summary = (over: Reply = {}): Reply => ({ streaming: 0, limit: 20, ceiling: 100, revision: 1, ...over });
/** A source as the host writes it. */
const info = (id: string, state: string, over: Reply = {}): Reply => ({
  origin: 0, id, kind: 'container', label: id, labels: { pod: id }, default: true, state, selected: true, pinned: false, ...over,
});
/** The answer to the create call. */
const reply = (id: string, over: Reply = {}): Reply => ({
  id, plugin_id: 'p', connection_id: 'conn-1', origins: [], options: { follow: true, tail_budget: 1000, previous: false },
  status: 'initializing', summary: summary(), sources: [], replay_markers: true, created_at: '2026-12-01T10:00:00Z', ...over,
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
const entry = (n: number, id: string, over: Reply = {}): Reply => ({ n, origin: 0, id, label: id, labels: { pod: id }, replay: false, ...over });
/** A line, as the host writes it: epoch microseconds, a level and an origin by number. */
const line = (n: number, text: string, over: Reply = {}): Reply => ({ n, ts: 1_764_000_000_123_456, text, level: 0, origin: 1, ...over });
/** One payload of the lines topic, as the host emits it: a string of JSON. */
const frame = (sources: Reply[], lines: Reply[], dropped?: Record<string, number>): string =>
  JSON.stringify({ sources, lines, ...(dropped === undefined ? {} : { dropped }) });
const texts = (session: LogSession, max = 1000): string[] => session.read(max).lines.map((each) => each.text);
const states = (session: LogSession): string[] => session.getSnapshot().sources.map((source) => `${source.id}:${source.state}`);

describe('the entry', () => {
  it('hands back the store, the reader, the controls and the catalog calls, and starts as starting', () => {
    const { session } = open();
    expect(Object.keys(session).sort()).toEqual(['close', 'getSnapshot', 'id', 'pause', 'read', 'resume', 'sources', 'stats', 'subscribe']);
    expect(session.id).toMatch(UUID);
    expect(session.getSnapshot()).toEqual({ id: session.id, state: 'starting', paused: false, cause: undefined, sources: [], dimensions: undefined, summary: undefined, options: {} });
    expect(session.stats()).toEqual({ received: 0, dropped: 0, held: 0, live: undefined });
    expect(Object.keys(session.sources).sort()).toEqual(['facetValues', 'list', 'select']);
    void session.close();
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
      selection: { rules: [{ defaults_only: true, text: '', where: [] }], include: [], exclude: [] },
      limit: 0,
      options: { follow: true, tail_budget: 1000, previous: false },
    });
    void session.close();
  });

  it('passes what the request names: the selection, the limit, follow, the tail budget, previous, and the origin\'s record, reference and route', () => {
    const reference = { address: { provider: 'k8s', authority: 'conn-1', type: 'k8s:/pods', scope: [], id: 'web-0' } };
    const { session } = open({
      follow: false,
      tailBudget: 200,
      limit: 30,
      previous: true,
      selection: {
        rules: [{ defaultsOnly: true, text: 'app', where: [{ key: 'container', values: ['app'], not: true }] }],
        include: ['ns/web-0/app'],
        exclude: ['ns/web-1/app'],
      },
      origins: [{ resourceKey: 'k8s:/pods', resourceId: 'web-0', resourceData: { kind: 'string', value: 'body' }, reference, route: { connection: 'conn-1' } }],
    });
    expect(JSON.parse(transport.create.mock.calls[0]![2])).toEqual({
      session_id: session.id,
      origins: [{ resource_key: 'k8s:/pods', resource_id: 'web-0', resource_data: { kind: 'string', value: 'body' }, reference, route: { connection: 'conn-1' } }],
      selection: {
        rules: [{ defaults_only: true, text: 'app', where: [{ key: 'container', values: ['app'], not: true }] }],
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
    expect(JSON.parse(transport.create.mock.calls[0]![2])).toMatchObject({ selection: { rules: [], include: [{ origin: 0, id: 'ns/web-0/app' }], exclude: [] } });
    void session.close();
  });

  it('turns since-seconds into one absolute time before the call, and passes a time as it is', () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-01T10:00:00.000Z'));
    const seconds = open({ sinceSeconds: 90 }).session;
    expect(JSON.parse(transport.create.mock.calls[0]![2]).options.since_time).toBe('2026-12-01T09:58:30.000Z');
    vi.setSystemTime(new Date('2026-12-01T10:05:00.000Z'));
    const time = open({ sinceTime: new Date('2026-11-30T00:00:00.000Z') }).session;
    expect(JSON.parse(transport.create.mock.calls[1]![2]).options.since_time).toBe('2026-11-30T00:00:00.000Z');
    const none = open({ sinceSeconds: 0 }).session;
    expect(JSON.parse(transport.create.mock.calls[2]![2]).options).not.toHaveProperty('since_time');
    void seconds.close();
    void time.close();
    void none.close();
  });

  it('subscribes to both topics of the session before it makes the call, under the id it sends', () => {
    const seen: string[][] = [];
    transport.create.mockImplementation((_plugin, _connection, encoded) => {
      const { session_id: id } = JSON.parse(encoded) as { session_id: string };
      seen.push([...transport.listeners].filter(([key, listeners]) => key.endsWith(id) && listeners.size > 0).map(([key]) => key).sort());
      return new CancellablePromise<never>(() => undefined);
    });
    const session = openLogSession(request());
    expect(seen).toEqual([[`core/logs2/event/${session.id}`, `core/logs2/lines/${session.id}`]]);
    void session.close();
  });

  it('throws for a request that is not well formed and opens nothing', () => {
    const bad = (over: Reply, options?: LogSessionOpenOptions) => () => openLogSession(request(over as Partial<LogSessionOpenRequest>), options);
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
    expect(bad({ origins: [origin, origin], selection: { rules: [], include: ['no origin'], exclude: [] } })).toThrow(TypeError);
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
    emit(session.id, 'lines', frame([entry(1, 'ns/web-0/app')], [line(1, 'first'), line(1, 'second')]));
    expect(session.getSnapshot().state).toBe('streaming');
    expect(session.getSnapshot().sources.map((source) => source.id)).toEqual(['ns/web-0/app']);
    expect(session.read(10).lines.map((each) => [each.source, each.text])).toEqual([['ns/web-0/app', 'first'], ['ns/web-0/app', 'second']]);
    await created();
    expect(listenerCount()).toBe(2);
    expect(states(session)).toEqual(['ns/web-0/app:streaming']);
    void session.close();
  });

  it('keeps what the host sends while the call itself is being made, and takes it over: the table first, then the lines, then the events', async () => {
    const creation = CancellablePromise.withResolvers<Reply>();
    transport.create.mockImplementation((_plugin, _connection, encoded) => {
      const { session_id: id } = JSON.parse(encoded) as { session_id: string };
      emit(id, 'lines', frame([entry(1, 'a'), entry(2, 'b')], [line(1, 'early a'), line(2, 'early b')]));
      emit(id, 'event', JSON.stringify({ type: 'source_state', source: info('a', 'failed', { failure_code: 'FORBIDDEN', failure_message: 'no' }) }));
      emit(id, 'event', JSON.stringify({ type: 'ready' }));
      return creation.promise;
    });
    const session = openLogSession(request());
    expect(session.read(10).lines.map((each) => [each.source, each.text])).toEqual([['a', 'early a'], ['b', 'early b']]);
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
      emit(id, 'lines', frame([entry(1, 'a')], Array.from({ length: 10_001 }, (_, index) => line(1, String(index)))));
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
    emit(session.id, 'lines', frame([entry(1, 'ns/web-0/app'), entry(2, 'ns/web-0/sidecar')], [line(1, 'a'), line(2, 'b'), line(1, 'c')]));
    const { lines } = session.read(10);
    expect(lines.map((each) => [each.source, each.text])).toEqual([['ns/web-0/app', 'a'], ['ns/web-0/sidecar', 'b'], ['ns/web-0/app', 'c']]);
    expect(lines[2]?.source).toBe(lines[0]?.source);
    void session.close();
  });

  it('names it by origin and id when the session has more than one origin', async () => {
    const origin = { resourceKey: 'k8s:/pods', resourceId: 'web-0' };
    const { session, created } = open({ origins: [origin, { ...origin, resourceId: 'web-1' }] });
    await created();
    emit(session.id, 'lines', frame([entry(1, 'ns/app', { origin: 0 }), entry(2, 'ns/app', { origin: 1 })], [line(1, 'from the first'), line(2, 'from the second')]));
    expect(session.read(10).lines.map((each) => each.source)).toEqual(['0/ns/app', '1/ns/app']);
    expect(session.getSnapshot().sources.map((source) => source.id)).toEqual(['0/ns/app', '1/ns/app']);
    void session.close();
  });

  it('reads the wire as the host writes it: a time is RFC 3339 with its microseconds, none is empty, a level and an origin are names, replay passes through', async () => {
    const { session, created } = open();
    await created();
    const ts = Date.UTC(2026, 10, 19, 10, 0, 0) * 1000 + 123_456;
    emit(session.id, 'lines', frame([entry(1, 'a')], [
      line(1, 'one', { ts, level: 3, origin: 1 }),
      line(1, 'two', { ts: 0, level: 5, origin: 2, replay: true }),
      line(1, 'three', { ts, level: 6, origin: 3 }),
      line(1, 'four', { ts, level: 99, origin: 9 }),
      line(1, 'five', { ts, level: 1, origin: 0 }),
      line(1, 'six', { ts, level: 0 }),
      line(1, '', { ts, level: 2 }),
    ]));
    const lines = session.read(10).lines;
    expect(lines[0]).toEqual({ seq: 1, source: 'a', timestamp: '2026-11-19T10:00:00.123456Z', text: 'one', level: 'info', origin: 'current', replay: false });
    expect(lines[1]).toMatchObject({ timestamp: '', level: 'error', origin: 'previous', replay: true });
    expect(lines[2]).toMatchObject({ level: 'fatal', origin: 'system' });
    expect(lines[3]).toMatchObject({ level: undefined, origin: 'current' });
    expect(lines[4]).toMatchObject({ level: 'trace', origin: 'current' });
    expect(lines[5]).toMatchObject({ level: undefined, origin: 'current' });
    expect(lines[6]).toMatchObject({ level: 'debug', text: '' });
    void session.close();
  });

  it('numbers the lines in the order they arrive, from 1, and the host\'s own drops make a jump in seq where they happened', async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, '1'), line(1, '2')]));
    emit(session.id, 'lines', frame([], [line(1, '3'), line(1, '4')], { 1: 3 }));
    const batch = session.read(10);
    expect(batch.lines.map((each) => each.seq)).toEqual([1, 2, 6, 7]);
    expect(session.stats()).toEqual({ received: 7, dropped: 3, held: 0, live: undefined });
    void session.close();
  });

  it('keeps the table after the lines of a source are evicted: lines that come later still name it, and it stays listed', async () => {
    const { session, created } = open({}, { maxBufferedLines: 2 });
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a'), entry(2, 'b')], [line(1, '1'), line(1, '2'), line(1, '3'), line(2, 'b1')]));
    expect(session.stats()).toMatchObject({ received: 4, dropped: 2, held: 2 });
    emit(session.id, 'lines', frame([], [line(1, 'later')]));
    expect(session.read(10).lines.map((each) => [each.source, each.text])).toEqual([['b', 'b1'], ['a', 'later']]);
    expect(session.getSnapshot().sources.map((source) => source.id)).toEqual(['a', 'b']);
    void session.close();
  });

  it('gives a line whose n no table named no source, and lists none for it', async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([], [line(9, 'orphan')]));
    expect(session.read(10).lines.map((each) => [each.source, each.text])).toEqual([['', 'orphan']]);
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
    emit(session.id, 'lines', JSON.stringify({ sources: [null, 'x', { id: 'no n' }, entry(1, 'a')], lines: [null, 'x', { text: 'no n' }, line(1, 'ok'), { n: 1, text: 7 }], dropped: { 1: 'many', x: 3, 2: -1 } }));
    emit(session.id, 'lines', [frame([], [line(1, 'in an argument array')])]);
    expect(errors).toHaveBeenCalledTimes(1);
    expect(session.read(10).lines.map((each) => each.text)).toEqual(['ok', '', 'in an argument array']);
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
});

describe('what the bound drops', () => {
  it('holds a reader that never reads to the bound: the oldest lines are dropped and counted, and the gap shows in seq', async () => {
    const { session, created } = open({}, { maxBufferedLines: 3 });
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], Array.from({ length: 5 }, (_, index) => line(1, String(index + 1)))));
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
    emit(session.id, 'lines', frame([entry(1, 'a')], Array.from({ length: 5 }, () => line(1, 'x'.repeat(10)))));
    expect(session.stats()).toEqual({ received: 5, dropped: 2, held: 3, live: undefined });
    emit(session.id, 'lines', frame([], [line(1, 'y'.repeat(100))]));
    expect(session.stats()).toEqual({ received: 6, dropped: 6, held: 0, live: undefined });
    expect(session.read(10)).toMatchObject({ lines: [], dropped: 6, droppedBySource: { a: 6 }, held: 0 });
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
    emit(session.id, 'lines', frame([entry(1, 'a'), entry(2, 'b')], [line(1, 'a1'), line(2, 'b1'), line(1, 'a2'), line(2, 'b2')], { 1: 3, 2: 2 }));
    expect(session.stats()).toEqual({ received: 9, dropped: 6, held: 3, live: undefined });
    const batch = session.read(10);
    expect(batch.lines.map((each) => [each.seq, each.text])).toEqual([[7, 'b1'], [8, 'a2'], [9, 'b2']]);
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

  it('takes at most the lines it is asked for, oldest first, and says what is left', async () => {
    const { session, created } = open();
    await created();
    emit(session.id, 'lines', frame([entry(1, 'a')], Array.from({ length: 10 }, (_, index) => line(1, String(index + 1)))));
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
    const view = render(createElement(Profiler, { id: 'probe', onRender: () => { commits++; } }, createElement(Probe)));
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
    ['failed', 'the plugin\'s own words', 'failed', { stage: 'session', message: 'the plugin\'s own words' }],
    ['failed', '', 'failed', { stage: 'session', message: 'The log session failed.' }],
    ['plugin-stopped', 'The plugin stopped.', 'failed', { stage: 'session', message: 'The plugin stopped.' }],
    ['connection-lost', 'The connection to the plugin was lost.', 'failed', { stage: 'session', message: 'The connection to the plugin was lost.' }],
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
    await created({ status: 'active', sources: [info('a', 'failed', { failure_code: 'FORBIDDEN' }), info('b', 'removed', { selected: false }), info('c', 'waiting', { waiting_reason: 'limit' }), info('d', 'reconnecting')] });
    event(session, { type: 'ended', cause: 'plugin-stopped', message: 'The plugin stopped.' });
    expect(states(session)).toEqual(['a:failed', 'b:removed', 'c:waiting', 'd:ended']);
    void session.close();
  });

  it('fails with the host\'s words when the call fails, and stops listening', async () => {
    const { session, creation } = open();
    expect(listenerCount()).toBe(2);
    creation.reject(new Error(JSON.stringify({ type: 'urn:omniview:forbidden', title: 'Forbidden', status: 403, detail: 'pods/log is forbidden', code: 'FORBIDDEN' })));
    await settle();
    const snapshot = session.getSnapshot();
    expect(snapshot.state).toBe('failed');
    expect(snapshot.cause).toMatchObject({ stage: 'create', message: 'pods/log is forbidden', failureClass: 'FORBIDDEN' });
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
    const unencodable = openLogSession(request({ origins: [{ resourceKey: 'k8s:/pods', resourceId: 'web-0', resourceData: { kind: 'string', value: '\ud800' } }] }));
    expect(unencodable.getSnapshot()).toMatchObject({ state: 'failed', cause: { stage: 'create' } });
    expect(transport.create).not.toHaveBeenCalled();
    expect(listenerCount()).toBe(0);
    await unencodable.close();
    expect(transport.close).not.toHaveBeenCalled();
  });

  it('fails when the host answers no session, in its own words', async () => {
    const { session, creation } = open();
    creation.resolve(null);
    await settle();
    expect(session.getSnapshot()).toMatchObject({ state: 'failed', cause: { stage: 'create', message: 'Log provider returned an invalid session.' } });
    expect(listenerCount()).toBe(0);
  });

  it('keeps streaming while one source fails, and names it', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', sources: [info('a', 'streaming'), info('b', 'streaming')] });
    sourceState(session, info('b', 'failed', { failure_code: 'NOT_FOUND', failure_message: 'container not found' }));
    vi.advanceTimersByTime(50);
    const snapshot = session.getSnapshot();
    expect(snapshot.state).toBe('streaming');
    expect(snapshot.cause).toBeUndefined();
    expect(snapshot.sources.map((source) => [source.id, source.state, source.code, source.message])).toEqual([
      ['a', 'streaming', undefined, undefined],
      ['b', 'failed', 'NOT_FOUND', 'container not found'],
    ]);
    void session.close();
  });

  it('reports the failure class in its cause when every selected source failed and none streams, while it stays open, and takes it back when a source streams', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({
      status: 'active',
      summary: summary({ selected: 2, failed: 2, streaming: 0, failure_class: 'FORBIDDEN' }),
      sources: [
        info('a', 'failed', { failure_code: 'FORBIDDEN', failure_message: 'pods/log is forbidden' }),
        info('b', 'failed', { failure_code: 'FORBIDDEN', failure_message: 'pods/log is forbidden' }),
        info('c', 'available', { selected: false }),
      ],
    });
    expect(session.getSnapshot()).toMatchObject({
      state: 'streaming',
      cause: { stage: 'source', failureClass: 'FORBIDDEN', message: 'pods/log is forbidden' },
    });
    expect(session.getSnapshot().cause?.source).toBeUndefined();

    sourceState(session, info('b', 'streaming'));
    event(session, { type: 'summary', summary: summary({ selected: 2, failed: 1, streaming: 1, failure_class: 'FORBIDDEN', revision: 2 }) });
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot()).toMatchObject({ state: 'streaming', cause: undefined });
    void session.close();
  });

  it('names the source in the cause when the one source it has failed, and falls back to a class from the source when the summary names none', async () => {
    const { session, created } = open();
    await created({ status: 'active', summary: summary({ selected: 1, failed: 1, streaming: 0 }), sources: [info('a', 'failed', { failure_code: 'NOT_FOUND' })] });
    expect(session.getSnapshot().cause).toEqual({ stage: 'source', source: 'a', message: 'The log source failed.', failureClass: 'NOT_FOUND' });
    void session.close();
  });

  it('says no cause for a session whose sources are not all failed: some are waiting, or nothing is selected', async () => {
    const { session, created } = open();
    await created({ status: 'active', sources: [info('a', 'failed'), info('b', 'waiting', { waiting_reason: 'limit' }), info('c', 'available', { selected: false })] });
    expect(session.getSnapshot().cause).toBeUndefined();
    const none = open();
    await none.created({ status: 'active', sources: [info('a', 'available', { selected: false })] });
    expect(none.session.getSnapshot().cause).toBeUndefined();
    void session.close();
    void none.session.close();
  });

  it('takes its cause back on a summary alone when the catalog is larger than the sources it lists', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({
      status: 'active',
      summary: summary({ selected: 20, failed: 20, streaming: 0, failure_class: 'FORBIDDEN' }),
      sources: [info('a', 'failed', { failure_code: 'FORBIDDEN', failure_message: 'forbidden' })],
    });
    expect(session.getSnapshot().cause).toMatchObject({ stage: 'source', failureClass: 'FORBIDDEN', message: 'forbidden' });
    event(session, { type: 'summary', summary: summary({ selected: 20, failed: 19, streaming: 1, failure_class: 'FORBIDDEN', revision: 2 }) });
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().cause).toBeUndefined();
    void session.close();
  });

  it('keeps its own failure over the failure of sources', async () => {
    const { session, created } = open();
    await created({ status: 'active', sources: [info('a', 'failed', { failure_code: 'FORBIDDEN' })] });
    event(session, { type: 'ended', cause: 'connection-lost', message: 'The connection to the plugin was lost.' });
    expect(session.getSnapshot()).toMatchObject({ state: 'failed', cause: { stage: 'session', message: 'The connection to the plugin was lost.' } });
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
    sourceState(session, info('a', 'waiting', { label: 'web-0 · app', labels: { pod: 'web-0', container: 'app' }, waiting_reason: 'limit', pinned: true }));
    sourceState(session, info('b', 'reconnecting', { failure_message: 'connection reset' }));
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources).toEqual([
      { id: 'a', label: 'web-0 · app', labels: { pod: 'web-0', container: 'app' }, state: 'waiting', message: undefined, code: undefined, waitingReason: 'limit', replay: 'unknown', selected: true, pinned: true },
      { id: 'b', label: 'b', labels: { pod: 'b' }, state: 'reconnecting', message: 'connection reset', code: undefined, waitingReason: undefined, replay: 'replaying', selected: true, pinned: false },
    ]);
    sourceState(session, info('a', 'available', { selected: false, pinned: false }));
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources[0]).toMatchObject({ state: 'available', waitingReason: undefined, selected: false, pinned: false });
    void session.close();
  });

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
    event(session, { type: 'summary', summary: summary({ total: 340, selected: 20, streaming: 18, waiting: 2, pending: 0, failed: 0, revision: 4, catalog_stopped: true }) });
    sourceState(session, info('a', 'streaming'));
    event(session, { type: 'summary', summary: summary({ total: 341, selected: 20, streaming: 19, revision: 5 }) });
    expect(woken).not.toHaveBeenCalled();
    vi.advanceTimersByTime(50);
    expect(woken).toHaveBeenCalledTimes(1);
    expect(session.getSnapshot().summary).toEqual({ total: 341, selected: 20, streaming: 19, failureClass: '', limit: 20, ceiling: 100, revision: 5, catalogStopped: false });
    event(session, { type: 'summary', summary: summary({ total: 1, streaming: 0, revision: 4 }) });
    vi.advanceTimersByTime(200);
    expect(woken).toHaveBeenCalledTimes(1);
    expect(session.getSnapshot().summary?.revision).toBe(5);
    // The same revision again is the latest counts: a change of the state of a source is not a change of the revision.
    event(session, { type: 'summary', summary: summary({ total: 341, selected: 20, streaming: 20, revision: 5 }) });
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().summary?.streaming).toBe(20);
    void session.close();
  });

  it('says nothing of an event that changes nothing: the same state of a source, the same summary', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', summary: summary({ revision: 3 }), sources: [info('a', 'streaming')] });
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
    await created({ status: 'active', summary: summary({ revision: 2 }), sources: [info('a', 'streaming')] });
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
    expect(session.getSnapshot().sources.map((source) => [source.id, source.state, source.waitingReason])).toEqual([['a', 'streaming', undefined], ['b', 'waiting', undefined]]);
    void session.close();
  });
});

describe('the answer to the create call', () => {
  it('lists the sources and the summary the host sent, as it said them', async () => {
    const { session, created } = open();
    await created({
      status: 'active',
      summary: summary({ total: 3, selected: 2, streaming: 1, waiting: 1, limit: 1, revision: 2 }),
      sources: [info('a', 'streaming', { pinned: true }), info('b', 'waiting', { waiting_reason: 'limit' }), info('c', 'available', { selected: false })],
    });
    const snapshot = session.getSnapshot();
    expect(snapshot.state).toBe('streaming');
    expect(snapshot.sources).toEqual([
      { id: 'a', label: 'a', labels: { pod: 'a' }, state: 'streaming', message: undefined, code: undefined, waitingReason: undefined, replay: 'replaying', selected: true, pinned: true },
      { id: 'b', label: 'b', labels: { pod: 'b' }, state: 'waiting', message: undefined, code: undefined, waitingReason: 'limit', replay: 'unknown', selected: true, pinned: false },
      { id: 'c', label: 'c', labels: { pod: 'c' }, state: 'available', message: undefined, code: undefined, waitingReason: undefined, replay: 'unknown', selected: false, pinned: false },
    ]);
    expect(snapshot.summary).toEqual({ total: 3, selected: 2, streaming: 1, waiting: 1, failureClass: '', limit: 1, ceiling: 100, revision: 2, catalogStopped: false });
    void session.close();
  });

  it('keeps what an event said before the answer: the answer names only the sources no event named', async () => {
    vi.useFakeTimers();
    const { session, creation } = open();
    sourceState(session, info('a', 'streaming', { pinned: true }));
    event(session, { type: 'summary', summary: summary({ revision: 5, streaming: 1 }) });
    creation.resolve(reply(session.id, {
      status: 'active',
      summary: summary({ revision: 5, streaming: 0 }),
      sources: [info('a', 'connecting'), info('b', 'connecting')],
    }));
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
    expect(session.getSnapshot().sources[0]).toMatchObject({ label: 'from the entry', state: 'streaming', pinned: false });
    creation.resolve(reply(session.id, { status: 'active', sources: [info('a', 'connecting', { label: 'from the answer', pinned: true })] }));
    await settle();
    // The answer is a snapshot taken when the call was answered, and an entry is no event: the answer holds the fuller word.
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources[0]).toMatchObject({ label: 'from the answer', state: 'connecting', pinned: true });
    void session.close();
  });

  it('ends the session when the answer says it already ended, with the cause the host gives', async () => {
    const completed = open();
    await completed.created({ status: 'ended', end_cause: 'completed' });
    expect(completed.session.getSnapshot()).toMatchObject({ state: 'ended', cause: undefined });
    const failed = open();
    await failed.created({ status: 'ended', end_cause: 'failed', end_message: 'plugin crashed' });
    expect(failed.session.getSnapshot()).toMatchObject({ state: 'failed', cause: { stage: 'session', message: 'plugin crashed' } });
    void completed.session.close();
    void failed.session.close();
  });

  it('accepts an answer that lists no sources, and one that lists them as null', async () => {
    const { session, created } = open();
    await created({ sources: null, summary: undefined });
    expect(session.getSnapshot()).toMatchObject({ state: 'starting', cause: undefined, sources: [], summary: undefined });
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

describe('replay: what the host says of the replay of a source, and the lines a rate may count', () => {
  it('lists a source that opens as replaying when the host marks replays, and live from its word that the replay is over', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', replay_markers: true, sources: [info('a', 'streaming'), info('b', 'connecting'), info('c', 'waiting', { waiting_reason: 'limit' })] });
    expect(session.getSnapshot().sources.map((source) => source.replay)).toEqual(['replaying', 'replaying', 'unknown']);
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources.map((source) => source.replay)).toEqual(['live', 'replaying', 'unknown']);
    void session.close();
  });

  it('lists every source as unknown when the host does not mark replays: it never says when one is over', async () => {
    const { session, created } = open();
    await created({ status: 'active', replay_markers: false, sources: [info('a', 'streaming'), info('b', 'connecting')] });
    expect(session.getSnapshot().sources.map((source) => source.replay)).toEqual(['unknown', 'unknown']);
    void session.close();
  });

  it('learns that replays are marked from the table, when it comes before the answer: the sources it heard of before wait too', async () => {
    vi.useFakeTimers();
    const { session, creation } = open();
    sourceState(session, info('b', 'connecting'));
    emit(session.id, 'lines', frame([entry(1, 'a', { replay: true })], [line(1, 'old', { replay: true })]));
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources.map((source) => `${source.id}:${source.replay}`)).toEqual(['b:replaying', 'a:replaying']);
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
    expect(session.getSnapshot().sources.map((source) => `${source.id}:${source.replay}`)).toEqual(['a:unknown', 'b:replaying']);
    void session.close();
  });

  it('waits again when a source opens again with a replay of its own, and keeps what it said when it resumes without one', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', replay_markers: true, sources: [info('a', 'streaming'), info('b', 'streaming')] });
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'b' } });
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources.map((source) => source.replay)).toEqual(['live', 'live']);
    // A restart: a new n for a, with a replay. A resume: a new n for b, with none.
    emit(session.id, 'lines', frame([entry(2, 'a', { replay: true }), entry(3, 'b')], [line(2, 'again', { replay: true }), line(3, 'resumed')]));
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources.map((source) => source.replay)).toEqual(['replaying', 'live']);
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources[0]?.replay).toBe('live');
    void session.close();
  });

  it('waits when a source that stopped streaming opens again, unless it was live: its next opening resumes', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', replay_markers: true, sources: [info('a', 'waiting', { waiting_reason: 'limit' }), info('b', 'streaming')] });
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'b' } });
    sourceState(session, info('a', 'connecting'));
    sourceState(session, info('b', 'available', { selected: false }));
    vi.advanceTimersByTime(50);
    sourceState(session, info('b', 'connecting'));
    vi.advanceTimersByTime(50);
    expect(session.getSnapshot().sources.map((source) => `${source.id}:${source.state}:${source.replay}`)).toEqual(['a:connecting:replaying', 'b:connecting:live']);
    void session.close();
  });

  it('remembers the word of a source it had not heard of, for when it does', async () => {
    vi.useFakeTimers();
    const { session, creation } = open();
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    creation.resolve(reply(session.id, { status: 'active', replay_markers: true, sources: [info('a', 'streaming'), info('b', 'streaming')] }));
    await settle();
    expect(session.getSnapshot().sources.map((source) => `${source.id}:${source.replay}`)).toEqual(['a:live', 'b:replaying']);
    void session.close();
  });

  it('counts the lines a rate may be made of: not flagged replay, from a source the host said is live, when they are accepted', async () => {
    vi.useFakeTimers();
    const { session, created } = open();
    await created({ status: 'active', replay_markers: true, sources: [info('a', 'streaming'), info('b', 'streaming')] });
    expect(session.stats().live).toBeUndefined();
    emit(session.id, 'lines', frame([entry(1, 'a', { replay: true }), entry(2, 'b', { replay: true })], [line(1, 'old', { replay: true }), line(2, 'old', { replay: true })]));
    expect(session.stats().live).toBeUndefined();
    event(session, { type: 'caught_up', ref: { origin: 0, id: 'a' } });
    // a is live and nothing is counted yet: a count of none, and not the absence of one.
    expect(session.stats().live).toBe(0);
    emit(session.id, 'lines', frame([], [line(1, 'live 1'), line(1, 'live 2'), line(2, 'b is not live'), line(1, 'flagged', { replay: true }), line(9, 'no source')]));
    expect(session.stats().live).toBe(2);
    // Counted when accepted: the bound drops lines, and a reader that is away reads none, and neither changes the count.
    session.read(100);
    expect(session.stats().live).toBe(2);
    sourceState(session, info('a', 'ended'));
    expect(session.stats().live).toBeUndefined();
    void session.close();
  });
});

describe('what the resource declares', () => {
  const POD = {
    resource: 'k8s:/pods',
    dimensions: [{ key: 'pod', label: 'Pod' }, { key: 'container', label: 'Container' }],
    limit_ceiling: 100,
    options: [{ kind: 'since', label: 'Since' }, { kind: 'previous', label: 'Previous container' }, { kind: 'tail', label: 'Tail' }, { kind: 'unknown', label: 'x' }, { kind: 'warp', label: 'y' }],
  };

  it('takes the dimensions and the options of the resource the session is on, with the labels the plugin gave, and none it does not know', async () => {
    vi.useFakeTimers();
    transport.supported.mockResolvedValue([{ resource: 'k8s:/other', dimensions: [{ key: 'zone', label: 'Zone' }], limit_ceiling: 10, options: [] }, POD]);
    const { session, created } = open({ plugin: 'declares-1' });
    await created();
    vi.advanceTimersByTime(50);
    expect(transport.supported).toHaveBeenCalledExactlyOnceWith('declares-1');
    expect(session.getSnapshot().dimensions).toEqual([{ key: 'pod', label: 'Pod' }, { key: 'container', label: 'Container' }]);
    expect(session.getSnapshot().options).toEqual({ since: { label: 'Since' }, previous: { label: 'Previous container' }, tail: { label: 'Tail' } });
    void session.close();
  });

  it('declares nothing for a resource the plugin does not list, and a call that fails costs the session nothing', async () => {
    vi.useFakeTimers();
    transport.supported.mockResolvedValueOnce([{ resource: 'k8s:/other', dimensions: [{ key: 'zone', label: 'Zone' }], limit_ceiling: 10, options: [] }]);
    const unlisted = open({ plugin: 'declares-2' });
    await unlisted.created();
    vi.advanceTimersByTime(50);
    expect(unlisted.session.getSnapshot()).toMatchObject({ dimensions: undefined, options: {} });
    transport.supported.mockRejectedValueOnce(new Error('plugin not found'));
    const failed = open({ plugin: 'declares-3' });
    await failed.created({ status: 'active' });
    vi.advanceTimersByTime(50);
    expect(failed.session.getSnapshot()).toMatchObject({ state: 'streaming', dimensions: undefined, options: {} });
    void unlisted.session.close();
    void failed.session.close();
  });

  it('asks a plugin once, however many sessions it opens, and asks the next plugin for its own', async () => {
    vi.useFakeTimers();
    transport.supported.mockResolvedValue([POD]);
    const sessions = ['declares-4', 'declares-4', 'declares-5'].map((plugin) => open({ plugin }));
    for (const { created } of sessions) {
      await created();
    }
    vi.advanceTimersByTime(50);
    expect(transport.supported.mock.calls.map(([plugin]) => plugin)).toEqual(['declares-4', 'declares-5']);
    expect(sessions.map(({ session }) => session.getSnapshot().dimensions?.length)).toEqual([2, 2, 2]);
    expect(new Set(sessions.map(({ session }) => session.getSnapshot().dimensions?.map(({ key }) => key).join()))).toEqual(new Set(['pod,container']));
    for (const { session } of sessions) {
      void session.close();
    }
  });

  it('asks again after a call that failed and after an answer that listed nothing, as a plugin that was not started yet may be by the next session', async () => {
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
    const fourth = open({ plugin: 'declares-6' });
    await fourth.created();
    expect(transport.supported).toHaveBeenCalledTimes(3);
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
    sourceState(session, info('a', 'connecting'));
    emit(session.id, 'lines', frame([entry(1, 'a')], [line(1, 'x')]));
    const subscribed = vi.fn();
    const unsubscribe = session.subscribe(subscribed);
    expect(listenerCount()).toBe(2);
    expect(vi.getTimerCount()).toBe(1);
    const closing = session.close();
    expect(listenerCount()).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
    expect(session.close()).toBe(closing);
    await closing;
    expect(transport.close).toHaveBeenCalledTimes(1);
    expect(transport.close).toHaveBeenCalledWith(transport.create.mock.calls[0]![0], 'conn-1', session.id);
    // The last status reached the subscriber, and it hears nothing after.
    expect(subscribed).toHaveBeenCalledTimes(1);
    expect(session.getSnapshot().state).toBe('ended');
    expect(states(session)).toEqual(['a:ended']);
    emit(session.id, 'lines', frame([], [line(1, 'late')]));
    event(session, { type: 'ended', cause: 'failed', message: 'late' });
    sourceState(session, info('b', 'streaming'));
    expect(vi.getTimerCount()).toBe(0);
    expect(subscribed).toHaveBeenCalledTimes(1);
    expect(session.getSnapshot().state).toBe('ended');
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
    transport.close.mockRejectedValueOnce(new Error(JSON.stringify({ type: 'urn:omniview:session-not-found', title: 'Not found', status: 404, detail: 'log session not found' })));
    await expect(gone.session.close()).resolves.toBeUndefined();

    const refused = open();
    await refused.created();
    const failure = new Error(JSON.stringify({ type: 'urn:omniview:internal', title: 'Internal', status: 500, detail: 'boom' }));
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
