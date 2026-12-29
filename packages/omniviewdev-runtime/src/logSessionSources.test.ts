// The catalog calls of a v2 session (`session.sources`): a page of its sources, the values of one dimension, and a new selection. Over the same transport as `logSession.test.ts`: the service's calls are replaced and the test settles them by hand.
import type * as WailsRuntime from '@wailsio/runtime';
import { CancellablePromise } from '@wailsio/runtime/cancellable';
import { afterEach, describe, expect, it, vi, type MockInstance } from 'vitest';
import { openLogSession } from './logSession';
import type { LogSession, LogSessionOpenRequest } from './logSessionTypes';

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
}));
vi.mock(
  './bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/logsv2/servicewrapper',
  () => ({
    CreateSession: transport.create,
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
  vi.restoreAllMocks();
});

const settle = async (): Promise<void> => {
  for (let turn = 0; turn < 8; turn++) {
    await Promise.resolve();
  }
};

type Reply = Record<string, unknown>;
const info = (id: string, state: string, over: Reply = {}): Reply => ({
  origin: 0,
  id,
  kind: 'container',
  label: `label of ${id}`,
  labels: { pod: id },
  default: true,
  state,
  selected: true,
  pinned: false,
  ...over,
});
const reply = (id: string, over: Reply = {}): Reply => ({
  id,
  plugin_id: 'p',
  connection_id: 'conn-1',
  origins: [],
  status: 'active',
  summary: { streaming: 0, limit: 20, ceiling: 100, revision: 1 },
  sources: [],
  replay_markers: true,
  ...over,
});

/** Opens a session against a create call the test settles by hand, and settles it. */
async function opened(over: Partial<LogSessionOpenRequest> = {}) {
  const creation = CancellablePromise.withResolvers<Reply | null>();
  transport.create.mockReturnValue(creation.promise);
  const session = openLogSession({
    plugin: 'sources-plugin',
    connection: 'conn-1',
    origins: [{ resourceKey: 'k8s:/pods', resourceId: 'web-0' }],
    ...over,
  });
  creation.resolve(reply(session.id));
  await settle();
  return session;
}

/** What each of the service's calls answers: a promise the caller can cancel, as the bindings' are. */
const answered = <T>(value: T): CancellablePromise<T> => CancellablePromise.resolve(value);
const sentOf = (mock: typeof transport.listSources, call = 0): Record<string, unknown> =>
  JSON.parse(mock.mock.calls[call]![3]) as Record<string, unknown>;

describe('sources.list', () => {
  it('asks the host for a page of the catalog with the query, the cursor and a page size, and reads the answer as sources', async () => {
    const session = await opened();
    transport.listSources.mockReturnValue(
      answered({
        sources: [
          info('a', 'streaming', { pinned: true }),
          info('b', 'failed', { failure_code: 'FORBIDDEN', failure_message: 'no', default: false }),
          info('c', 'waiting', { waiting_reason: 'limit', selected: false }),
        ],
        next: 'cursor-2',
        revision: 7,
        total: 340,
        matching: 12,
        facets: [{ key: 'pod', values: [{ value: 'a', count: 7 }, { value: 'b' }], more: true }],
      }),
    );
    const page = await session.sources.list(
      {
        text: 'api',
        where: [{ key: 'pod', values: ['a', 'b'], not: true }],
        states: ['streaming', 'waiting'],
      },
      'cursor-1',
    );
    expect(transport.listSources).toHaveBeenCalledExactlyOnceWith(
      'sources-plugin',
      'conn-1',
      session.id,
      expect.any(String),
    );
    expect(sentOf(transport.listSources)).toEqual({
      text: 'api',
      where: [{ key: 'pod', values: ['a', 'b'], not: true }],
      states: ['streaming', 'waiting'],
      cursor: 'cursor-1',
      limit: 50,
    });
    expect(page).toEqual({
      sources: [
        {
          id: 'a',
          label: 'label of a',
          labels: { pod: 'a' },
          kind: 'container',
          default: true,
          state: 'streaming',
          message: undefined,
          code: undefined,
          waitingReason: undefined,
          selected: true,
          pinned: true,
        },
        {
          id: 'b',
          label: 'label of b',
          labels: { pod: 'b' },
          kind: 'container',
          default: false,
          state: 'failed',
          message: 'no',
          code: 'FORBIDDEN',
          waitingReason: undefined,
          selected: true,
          pinned: false,
        },
        {
          id: 'c',
          label: 'label of c',
          labels: { pod: 'c' },
          kind: 'container',
          default: true,
          state: 'waiting',
          message: undefined,
          code: undefined,
          waitingReason: 'limit',
          selected: false,
          pinned: false,
        },
      ],
      next: 'cursor-2',
      revision: 7,
      total: 340,
      matching: 12,
      facets: [
        {
          key: 'pod',
          values: [
            { value: 'a', count: 7 },
            { value: 'b', count: undefined },
          ],
          more: true,
        },
      ],
    });
    void session.close();
  });

  // A chip and a picker row subscribe by their source's visual keys: a new object for the same keys would draw them again with every page and every change of the session.
  it("gives each source the visual keys the request says, asked once per source and its labels: the same object in the session's list and in every page", async () => {
    const sourceVisual = vi.fn((source: { readonly labels: Readonly<Record<string, string>> }) => ({
      visual: `res:${source.labels.pod ?? ''}`,
    }));
    const creation = CancellablePromise.withResolvers<Reply | null>();
    transport.create.mockReturnValue(creation.promise);
    const session = openLogSession({
      plugin: 'sources-plugin',
      connection: 'conn-1',
      origins: [{ resourceKey: 'k8s:/pods', resourceId: 'web-0' }],
      sourceVisual,
    });
    creation.resolve(reply(session.id, { sources: [info('a', 'streaming')] }));
    await settle();

    const listed = session.getSnapshot().sources[0]?.visual;
    expect(listed).toEqual({ visual: 'res:a' });
    transport.listSources.mockReturnValue(
      answered({ sources: [info('a', 'streaming', { selected: false })], next: '', revision: 2 }),
    );
    const first = await session.sources.list({}, undefined);
    const second = await session.sources.list({}, undefined);
    expect(first.sources[0]?.visual).toBe(listed);
    expect(second.sources[0]?.visual).toBe(listed);
    expect(sourceVisual).toHaveBeenCalledOnce();

    transport.listSources.mockReturnValue(
      answered({
        sources: [info('a', 'streaming', { labels: { pod: 'b' } })],
        next: '',
        revision: 3,
      }),
    );
    expect((await session.sources.list({}, undefined)).sources[0]?.visual).toEqual({
      visual: 'res:b',
    });
    expect(sourceVisual).toHaveBeenCalledTimes(2);
    void session.close();
  });

  it('asks for the first page of everything with an empty query and no cursor, and says no next page for the last', async () => {
    const session = await opened();
    transport.listSources.mockReturnValue(answered({ sources: [], next: '', revision: 1 }));
    const page = await session.sources.list({}, undefined);
    expect(sentOf(transport.listSources)).toEqual({
      text: '',
      where: [],
      states: [],
      cursor: '',
      limit: 50,
    });
    expect(page).toEqual({
      sources: [],
      next: undefined,
      revision: 1,
      total: undefined,
      matching: undefined,
      facets: undefined,
    });
    expect(page.next).toBeUndefined();
    void session.close();
  });

  it('leaves a count the host did not give absent, never zero, and keeps one it gave as zero', async () => {
    const session = await opened();
    transport.listSources.mockReturnValue(
      answered({ sources: [], next: '', revision: 1, total: null, matching: 0 }),
    );
    const page = await session.sources.list({}, undefined);
    expect(page.total).toBeUndefined();
    expect(page.matching).toBe(0);
    void session.close();
  });

  it('asks for the page size it is given, within what the host takes', async () => {
    const session = await opened();
    transport.listSources.mockReturnValue(answered({ sources: [], next: '', revision: 1 }));
    await session.sources.list({ limit: 200 }, undefined);
    expect(sentOf(transport.listSources).limit).toBe(200);
    for (const limit of [0, 201, 1.5, -1]) {
      await expect(session.sources.list({ limit }, undefined), String(limit)).rejects.toThrow(
        RangeError,
      );
    }
    expect(transport.listSources).toHaveBeenCalledTimes(1);
    void session.close();
  });

  it('leaves out a row whose state it does not know, and names the rows of a session of several origins by origin and id', async () => {
    const origin = { resourceKey: 'k8s:/pods', resourceId: 'web-0' };
    const session = await opened({ origins: [origin, { ...origin, resourceId: 'web-1' }] });
    transport.listSources.mockReturnValue(
      answered({
        sources: [
          info('a', 'hibernating'),
          info('a', 'streaming', { origin: 1 }),
          info('b', 'unknown'),
        ],
        next: '',
        revision: 1,
      }),
    );
    const page = await session.sources.list({}, undefined);
    expect(page.sources.map((source) => source.id)).toEqual(['1/a']);
    void session.close();
  });

  it('waits for the create call to answer before it asks the host', async () => {
    const creation = CancellablePromise.withResolvers<Reply | null>();
    transport.create.mockReturnValue(creation.promise);
    const session = openLogSession({
      plugin: 'sources-plugin',
      connection: 'conn-1',
      origins: [{ resourceKey: 'k8s:/pods', resourceId: 'web-0' }],
    });
    transport.listSources.mockReturnValue(answered({ sources: [], next: '', revision: 1 }));
    const asked = session.sources.list({}, undefined);
    await settle();
    expect(transport.listSources).not.toHaveBeenCalled();
    creation.resolve(reply(session.id));
    await asked;
    expect(transport.listSources).toHaveBeenCalledTimes(1);
    void session.close();
  });

  it('fails with the failure of the create call when that failed, and asks the host nothing', async () => {
    const creation = CancellablePromise.withResolvers<Reply | null>();
    transport.create.mockReturnValue(creation.promise);
    const session = openLogSession({
      plugin: 'sources-plugin',
      connection: 'conn-1',
      origins: [{ resourceKey: 'k8s:/pods', resourceId: 'web-0' }],
    });
    const asked = session.sources.list({}, undefined);
    const failure = new Error('refused');
    creation.reject(failure);
    await expect(asked).rejects.toBe(failure);
    await expect(session.sources.facetValues('pod', '', undefined)).rejects.toBe(failure);
    await expect(session.sources.select({ rules: [], include: [], exclude: [] })).rejects.toBe(
      failure,
    );
    expect(transport.listSources).not.toHaveBeenCalled();
    expect(transport.listFacets).not.toHaveBeenCalled();
    expect(transport.update).not.toHaveBeenCalled();
  });

  it('fails for a session that is closed, without asking the host, and for one that is closed while it waits', async () => {
    const session = await opened();
    await session.close();
    await expect(session.sources.list({}, undefined)).rejects.toThrow('The log session is closed.');
    await expect(session.sources.facetValues('pod', '', undefined)).rejects.toThrow(
      'The log session is closed.',
    );
    await expect(session.sources.select({ rules: [], include: [], exclude: [] })).rejects.toThrow(
      'The log session is closed.',
    );

    const creation = CancellablePromise.withResolvers<Reply | null>();
    transport.create.mockReturnValue(creation.promise);
    const waiting = openLogSession({
      plugin: 'sources-plugin',
      connection: 'conn-1',
      origins: [{ resourceKey: 'k8s:/pods', resourceId: 'web-0' }],
    });
    const asked = waiting.sources.list({}, undefined);
    const rejected = expect(asked).rejects.toBeDefined();
    await waiting.close();
    await rejected;
    expect(transport.listSources).not.toHaveBeenCalled();
    expect(transport.listFacets).not.toHaveBeenCalled();
    expect(transport.update).not.toHaveBeenCalled();
  });

  it("fails with the host's answer when the host refuses, as it came", async () => {
    const session = await opened();
    const refusal = new Error(
      JSON.stringify({
        type: 'urn:omniview:session-not-found',
        title: 'Not found',
        status: 404,
        detail: 'log session not found',
      }),
    );
    transport.listSources.mockReturnValue(CancellablePromise.reject(refusal));
    await expect(session.sources.list({}, undefined)).rejects.toBe(refusal);
    void session.close();
  });

  it('fails when the host answers no page', async () => {
    const session = await opened();
    transport.listSources.mockReturnValue(answered(null));
    await expect(session.sources.list({}, undefined)).rejects.toThrow(
      'The log provider returned no page of sources.',
    );
    void session.close();
  });

  describe('with a signal', () => {
    const watched = (): {
      controller: AbortController;
      added: () => unknown;
      removed: MockInstance<AbortSignal['removeEventListener']>;
    } => {
      const controller = new AbortController();
      const add = vi.spyOn(controller.signal, 'addEventListener');
      const removed = vi.spyOn(controller.signal, 'removeEventListener');
      return { controller, added: () => add.mock.calls[0]?.[1], removed };
    };

    it('rejects with the reason at once for a signal that is already aborted, and asks the host nothing', async () => {
      const session = await opened();
      const controller = new AbortController();
      const reason = new Error('no longer wanted');
      controller.abort(reason);
      await expect(session.sources.list({}, undefined, controller.signal)).rejects.toBe(reason);
      await expect(
        session.sources.facetValues('pod', '', undefined, controller.signal),
      ).rejects.toBe(reason);
      expect(transport.listSources).not.toHaveBeenCalled();
      expect(transport.listFacets).not.toHaveBeenCalled();
      void session.close();
    });

    it('cancels the call and rejects with the reason when the signal aborts while the host is asked', async () => {
      const session = await opened();
      const pending = CancellablePromise.withResolvers<unknown>();
      const cancelled = vi.fn();
      pending.oncancelled = cancelled;
      transport.listSources.mockReturnValue(pending.promise);
      const { controller, added, removed } = watched();
      const asked = session.sources.list({}, undefined, controller.signal);
      await settle();
      const reason = new Error('superseded');
      controller.abort(reason);
      await expect(asked).rejects.toBe(reason);
      expect(cancelled).toHaveBeenCalledOnce();
      expect(removed).toHaveBeenCalledWith('abort', added());
      void session.close();
    });

    it('cancels a call for the values of a dimension the same way', async () => {
      const session = await opened();
      const pending = CancellablePromise.withResolvers<unknown>();
      const cancelled = vi.fn();
      pending.oncancelled = cancelled;
      transport.listFacets.mockReturnValue(pending.promise);
      const controller = new AbortController();
      const asked = session.sources.facetValues('pod', 'we', undefined, controller.signal);
      await settle();
      controller.abort();
      await expect(asked).rejects.toMatchObject({ name: 'AbortError' });
      expect(cancelled).toHaveBeenCalledOnce();
      void session.close();
    });

    it('removes its listener when the host answers, and when it refuses', async () => {
      const session = await opened();
      const answer = watched();
      transport.listSources.mockReturnValue(answered({ sources: [], next: '', revision: 1 }));
      await session.sources.list({}, undefined, answer.controller.signal);
      expect(answer.removed).toHaveBeenCalledWith('abort', answer.added());
      const refusal = watched();
      transport.listSources.mockReturnValue(CancellablePromise.reject(new Error('refused')));
      await expect(session.sources.list({}, undefined, refusal.controller.signal)).rejects.toThrow(
        'refused',
      );
      expect(refusal.removed).toHaveBeenCalledWith('abort', refusal.added());
      void session.close();
    });

    it('stops waiting for the create call when the signal aborts, and asks the host nothing', async () => {
      const creation = CancellablePromise.withResolvers<Reply | null>();
      transport.create.mockReturnValue(creation.promise);
      const session = openLogSession({
        plugin: 'sources-plugin',
        connection: 'conn-1',
        origins: [{ resourceKey: 'k8s:/pods', resourceId: 'web-0' }],
      });
      const controller = new AbortController();
      const asked = session.sources.list({}, undefined, controller.signal);
      const rejected = expect(asked).rejects.toMatchObject({ name: 'AbortError' });
      controller.abort();
      await rejected;
      creation.resolve(reply(session.id));
      await settle();
      expect(transport.listSources).not.toHaveBeenCalled();
      void session.close();
    });
  });
});

describe('sources.facetValues', () => {
  it('asks the host for the values of one dimension that hold a text, from a cursor, and reads the answer', async () => {
    const session = await opened();
    transport.listFacets.mockReturnValue(
      answered({ values: [{ value: 'web-0', count: 3 }, { value: 'web-1' }], next: 'more' }),
    );
    const page = await session.sources.facetValues('pod', 'web', 'cursor-1');
    expect(transport.listFacets).toHaveBeenCalledExactlyOnceWith(
      'sources-plugin',
      'conn-1',
      session.id,
      expect.any(String),
    );
    expect(sentOf(transport.listFacets)).toEqual({
      key: 'pod',
      text: 'web',
      cursor: 'cursor-1',
      limit: 50,
    });
    expect(page).toEqual({
      values: [
        { value: 'web-0', count: 3 },
        { value: 'web-1', count: undefined },
      ],
      next: 'more',
    });
    void session.close();
  });

  it('asks for the first page with no cursor, and says no next page for the last', async () => {
    const session = await opened();
    transport.listFacets.mockReturnValue(answered({ values: [], next: '' }));
    const page = await session.sources.facetValues('pod', '', undefined);
    expect(sentOf(transport.listFacets)).toEqual({ key: 'pod', text: '', cursor: '', limit: 50 });
    expect(page).toEqual({ values: [], next: undefined });
    void session.close();
  });

  it('fails when the host answers no page', async () => {
    const session = await opened();
    transport.listFacets.mockReturnValue(answered(null));
    await expect(session.sources.facetValues('pod', '', undefined)).rejects.toThrow(
      'The log provider returned no page of values.',
    );
    void session.close();
  });
});

describe('sources.select', () => {
  it('replaces the selection and the limit, and says the revision the host applied and the limit it kept', async () => {
    const session = await opened();
    transport.update.mockReturnValue(answered({ revision: 9, limit: 30 }));
    const result = await session.sources.select(
      {
        rules: [
          {
            defaultsOnly: true,
            text: 'api',
            where: [{ key: 'container', values: ['app'], not: true }],
          },
        ],
        include: ['ns/web-0/app'],
        exclude: ['ns/web-1/app'],
      },
      30,
    );
    expect(result).toEqual({ revision: 9, limit: 30 });
    expect(transport.update).toHaveBeenCalledExactlyOnceWith(
      'sources-plugin',
      'conn-1',
      session.id,
      expect.any(String),
    );
    expect(sentOf(transport.update)).toEqual({
      selection: {
        rules: [
          {
            defaults_only: true,
            text: 'api',
            where: [{ key: 'container', values: ['app'], not: true }],
          },
        ],
        include: [{ origin: 0, id: 'ns/web-0/app' }],
        exclude: [{ origin: 0, id: 'ns/web-1/app' }],
      },
      limit: 30,
    });
    void session.close();
  });

  it('keeps the limit the session has when it is given none: the host reads a limit of 0 as that', async () => {
    const session = await opened();
    transport.update.mockReturnValue(answered({ revision: 2, limit: 20 }));
    expect(
      await session.sources.select({ rules: [{ defaultsOnly: true }], include: [], exclude: [] }),
    ).toEqual({ revision: 2, limit: 20 });
    expect(sentOf(transport.update).limit).toBe(0);
    void session.close();
  });

  it('says the limit after the host clamped it, and not the one it was asked for', async () => {
    const session = await opened();
    transport.update.mockReturnValue(answered({ revision: 3, limit: 100 }));
    expect((await session.sources.select({ rules: [], include: [], exclude: [] }, 500)).limit).toBe(
      100,
    );
    void session.close();
  });

  it('reads the origin of each source it names from its name when the session has several origins', async () => {
    const origin = { resourceKey: 'k8s:/pods', resourceId: 'web-0' };
    const session = await opened({ origins: [origin, { ...origin, resourceId: 'web-1' }] });
    transport.update.mockReturnValue(answered({ revision: 4, limit: 20 }));
    await session.sources.select({ rules: [], include: ['0/ns/a', '1/ns/a'], exclude: ['1/ns/b'] });
    expect(sentOf(transport.update).selection).toEqual({
      rules: [],
      include: [
        { origin: 0, id: 'ns/a' },
        { origin: 1, id: 'ns/a' },
      ],
      exclude: [{ origin: 1, id: 'ns/b' }],
    });
    await expect(
      session.sources.select({ rules: [], include: ['ns/a'], exclude: [] }),
    ).rejects.toThrow(TypeError);
    expect(transport.update).toHaveBeenCalledTimes(1);
    void session.close();
  });

  it('rejects, and asks the host nothing, for a limit that is not a whole number of at least 0', async () => {
    const session = await opened();
    for (const limit of [-1, 1.5, Number.NaN]) {
      await expect(
        session.sources.select({ rules: [], include: [], exclude: [] }, limit),
        String(limit),
      ).rejects.toThrow(RangeError);
    }
    expect(transport.update).not.toHaveBeenCalled();
    void session.close();
  });

  it("fails with the host's answer when the host refuses, as it came, and when it answers nothing", async () => {
    const session = await opened();
    const refusal = new Error(
      JSON.stringify({
        type: 'urn:omniview:invalid-request',
        title: 'Invalid',
        status: 400,
        detail: 'Include and exclude name too many sources.',
      }),
    );
    transport.update.mockReturnValueOnce(CancellablePromise.reject(refusal));
    await expect(session.sources.select({ rules: [], include: [], exclude: [] })).rejects.toBe(
      refusal,
    );
    transport.update.mockReturnValueOnce(answered(null));
    await expect(session.sources.select({ rules: [], include: [], exclude: [] })).rejects.toThrow(
      'The log provider returned no answer to the selection.',
    );
    void session.close();
  });

  it('hands out the same three calls for the life of the session, which work unbound', async () => {
    const session: LogSession = await opened();
    const { select } = session.sources;
    transport.update.mockReturnValue(answered({ revision: 5, limit: 20 }));
    expect((await select({ rules: [], include: [], exclude: [] })).revision).toBe(5);
    expect(session.sources).toBe(session.sources);
    void session.close();
  });
});
