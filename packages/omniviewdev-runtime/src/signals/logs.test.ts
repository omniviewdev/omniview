import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { resetSweep } from './ids';
import { openSignalLogs } from './logs';
import type { SignalLogRequest } from './logTypes';

// The host here is the bound calls and the topics. It answers when the test says, and sends what the test sends.
const host = vi.hoisted(() => {
  interface Opened {
    readonly request: Record<string, unknown>;
    readonly resolve: () => void;
    readonly reject: (error: unknown) => void;
  }
  interface Asked {
    readonly call: string;
    readonly id: string;
    readonly request: Record<string, unknown>;
  }
  return {
    opens: [] as Opened[],
    asked: [] as Asked[],
    topics: new Map<string, (event: { data: string }) => void>(),
    closed: [] as string[],
    catalog: { signals: [] as unknown[], failures: [] as unknown[] },
    answers: {} as Record<string, unknown>,
    /** Set, the calls of the catalog, `Catalog` among them, answer when the test says. */
    deferred: false,
    waiting: [] as Array<{ readonly call: string; readonly answer: (value: unknown) => void }>,
    cancelled: [] as string[],
    later(call: string, value: unknown) {
      const promise = this.deferred
        ? new Promise<unknown>((answer) => {
            this.waiting.push({ call, answer });
          })
        : Promise.resolve(value);
      return Object.assign(promise, {
        cancel: () => {
          this.cancelled.push(call);
        },
      });
    },
    call(call: string, id: string, request: string) {
      this.asked.push({ call, id, request: JSON.parse(request) as Record<string, unknown> });
      return this.later(call, this.answers[call] ?? null);
    },
  };
});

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
  Open: (request: string) => {
    let resolve!: () => void;
    let reject!: (error: unknown) => void;
    const promise = new Promise<{ key: string }>((yes, no) => {
      resolve = () => {
        yes({ key: '' });
      };
      reject = no;
    });
    host.opens.push({ request: JSON.parse(request) as Record<string, unknown>, resolve, reject });
    return Object.assign(promise, { cancel: () => undefined });
  },
  Watch: () => Promise.reject(new Error('a log is never watched')),
  Ack: async () => undefined,
  Close: async (id: string) => {
    host.closed.push(id);
  },
  ListSessions: async () => [],
  Catalog: (request: string) => {
    host.asked.push({
      call: 'catalog',
      id: '',
      request: JSON.parse(request) as Record<string, unknown>,
    });
    return host.later('catalog', host.catalog);
  },
  UpdateSelection: (id: string, request: string) => host.call('select', id, request),
  ListSources: (id: string, request: string) => host.call('list', id, request),
  ListFacetValues: (id: string, request: string) => host.call('facets', id, request),
}));

const settle = async () => {
  for (let turn = 0; turn < 20; turn += 1) {
    await Promise.resolve();
  }
};

const request: SignalLogRequest = {
  plugin: 'alpha',
  connection: 'a',
  signal: 'alpha.logs',
  subject: {
    reference: {
      address: { provider: 'alpha', authority: 'x', type: 'things', scope: [], id: 'one' },
    },
  },
};

/** A frame of lines, each of a source number, as the host writes one, with the entries of the sources new to the session. */
function frame(
  lines: ReadonlyArray<{
    n: number;
    text: string;
    at?: number;
    severity?: number;
    replay?: boolean;
  }>,
  entries: ReadonlyArray<{
    n: number;
    id: string;
    labels?: ReadonlyArray<readonly [string, string]>;
  }> = [],
) {
  let before = 0;
  return {
    k: 'logs',
    v: [1, 0],
    r: lines.length,
    f: [
      {
        n: 'time',
        t: 'time',
        d: lines.map(({ at }) => {
          if (at === undefined) {
            return null;
          }

          const delta = at - before;
          before = at;
          return delta;
        }),
      },
      { n: 'body', t: 'string', v: lines.map(({ text }) => text) },
      { n: 'severity', t: 'enum', v: lines.map(({ severity }) => severity ?? null) },
      { n: 'source', t: 'source', v: lines.map(({ n }) => n) },
      { n: 'origin', t: 'enum', v: lines.map(() => 1) },
      { n: 'replay', t: 'bool', v: lines.map(({ replay }) => replay ?? false) },
    ],
    m: {
      status: 'ok',
      source: { pluginId: 'alpha', connectionId: 'a' },
      sources: entries.map((entry) => ({ ...entry, subject: 0 })),
      seq: 1,
    },
  };
}

/** A session with its topic, which sends payloads numbered as the host numbers them. */
async function open(over: Partial<SignalLogRequest> = {}, options = {}) {
  const session = openSignalLogs({ ...request, ...over }, options);
  await settle();
  const opened = host.opens[host.opens.length - 1]!;
  const id = opened.request.session as string;
  let seq = 0;
  const send = async (body: Record<string, unknown>) => {
    seq += 1;
    host.topics.get(`signals/${id}`)?.({ data: JSON.stringify({ seq, ...body }) });
    await settle();
  };
  const rows = async (frames: unknown[], dropped?: Record<string, number>) =>
    send({ type: 'rows', frames, ...(dropped === undefined ? {} : { dropped }) });
  const event = async (said: Record<string, unknown>) => send({ type: 'event', event: said });
  const answer = async () => {
    opened.resolve();
    await settle();
  };

  return { session, opened, id, send, rows, event, answer };
}

const source = (id: string, over: Record<string, unknown> = {}) => ({
  id,
  kind: 'lines',
  label: `the ${id}`,
  labels: [['zone', 'a']],
  default: true,
  state: 'streaming',
  waitingReason: '',
  failureCode: '',
  failureMessage: '',
  endedMessage: '',
  selected: true,
  pinned: false,
  ...over,
});

beforeEach(() => {
  vi.useFakeTimers();
  resetSweep();
  host.opens.length = 0;
  host.asked.length = 0;
  host.closed.length = 0;
  host.topics.clear();
  host.answers = {};
  host.deferred = false;
  host.waiting.length = 0;
  host.cancelled.length = 0;
  host.catalog = { signals: [], failures: [] };
});
afterEach(() => {
  vi.useRealTimers();
});

describe('openSignalLogs', () => {
  it('asks for the log of one subject: the default sources, the last 1,000 lines, followed', async () => {
    const { opened } = await open();

    expect(opened.request).toEqual({
      session: opened.request.session,
      subject: {
        pluginId: 'alpha',
        route: { connection: 'a' },
        reference: request.subject!.reference,
      },
      signal: 'alpha.logs',
      since: 0,
      tail: 1000,
      follow: true,
      previous: false,
    });
  });

  it('asks for no tail with a time to start from, and for the selection and limit it is given', async () => {
    const { opened } = await open({
      since: new Date(5000),
      selection: { rules: [{ text: 'web' }], include: ['one'], exclude: [] },
      limit: 3,
      follow: false,
    });

    expect(opened.request).toMatchObject({
      since: 5_000_000,
      tail: 0,
      follow: false,
      selection: {
        rules: [{ defaultsOnly: false, text: 'web', where: [] }],
        include: ['one'],
        exclude: [],
        limit: 3,
      },
    });
  });

  it('gives each line its number, source, time, level and words, as they were sent, also those sent before the call answered', async () => {
    const { session, rows, answer } = await open();
    await rows([
      frame(
        [
          { n: 1, text: 'first', at: 1_000_000, severity: 4 },
          { n: 1, text: 'second' },
        ],
        [{ n: 1, id: 'main' }],
      ),
    ]);
    expect(session.getSnapshot().state).toBe('starting');
    await answer();

    expect(session.getSnapshot().state).toBe('streaming');
    expect(session.read(10).lines).toEqual([
      {
        seq: 1,
        source: 'main',
        timestamp: '',
        atUs: 1_000_000,
        text: 'first',
        level: 'warn',
        origin: 'current',
        replay: false,
      },
      {
        seq: 2,
        source: 'main',
        timestamp: '',
        text: 'second',
        level: undefined,
        origin: 'current',
        replay: false,
      },
    ]);
    expect(session.getSnapshot().sources.map(({ id }) => id)).toEqual(['main']);
  });

  it('counts what the host dropped for its source, and ends a batch where it was lost', async () => {
    const { session, rows, answer } = await open();
    await answer();
    await rows([frame([{ n: 1, text: 'a' }], [{ n: 1, id: 'main' }])]);
    await rows([frame([{ n: 1, text: 'b' }])], { 1: 5 });

    expect(session.read(10)).toMatchObject({ lines: [{ text: 'a' }], dropped: 0, held: 1 });
    expect(session.read(10)).toMatchObject({
      lines: [{ seq: 7, text: 'b' }],
      dropped: 5,
      droppedBySource: { main: 5 },
    });
    expect(session.stats()).toMatchObject({ received: 7, dropped: 5 });
  });

  it('keeps no more characters than it may, and counts the oldest as dropped', async () => {
    const { session, rows, answer } = await open({}, { maxBufferedChars: 6 });
    await answer();
    await rows([
      frame(
        [
          { n: 1, text: 'aaaa' },
          { n: 1, text: 'bbbb' },
        ],
        [{ n: 1, id: 'main' }],
      ),
    ]);

    expect(session.read(10)).toMatchObject({
      lines: [{ text: 'bbbb' }],
      dropped: 1,
      droppedBySource: { main: 1 },
    });
  });

  it('lists a source that only its lines and the table of the session name with the labels of the table', async () => {
    const { session, rows, answer } = await open();
    await answer();
    await rows([frame([{ n: 1, text: 'a' }], [{ n: 1, id: 'main', labels: [['zone', 'a']] }])]);
    await vi.advanceTimersByTimeAsync(50);

    expect(session.getSnapshot().sources).toMatchObject([{ id: 'main', labels: { zone: 'a' } }]);
  });

  it('takes a retired source from the list and keeps its lines, with their source', async () => {
    const { session, rows, event, answer } = await open();
    await answer();
    await rows([frame([{ n: 1, text: 'a' }], [{ n: 1, id: 'main' }])]);
    await event({ kind: 'source', source: source('main') });
    await event({ kind: 'retired', retired: { subjects: [], sources: [1] } });
    await vi.advanceTimersByTimeAsync(50);

    expect(session.getSnapshot().sources).toEqual([]);
    expect(session.read(10).lines).toMatchObject([{ source: 'main', text: 'a' }]);
  });

  it('lists what the source says of its sources, a line of one that is no longer selected still its own', async () => {
    const { session, rows, event, answer } = await open();
    await answer();
    await rows([frame([{ n: 1, text: 'a' }], [{ n: 1, id: 'main' }])]);
    await event({
      kind: 'source',
      source: source('main', { state: 'available', selected: false }),
    });
    await rows([frame([{ n: 1, text: 'late' }])]);
    await vi.advanceTimersByTimeAsync(50);

    expect(session.getSnapshot().sources).toEqual([
      {
        id: 'main',
        label: 'the main',
        labels: { zone: 'a' },
        state: 'available',
        message: undefined,
        code: undefined,
        waitingReason: undefined,
        replay: 'unknown',
        selected: false,
        pinned: false,
      },
    ]);
    expect(session.read(10).lines.map(({ source: from }) => from)).toEqual(['main', 'main']);
  });

  it('counts for a rate only the lines of a source whose replay is over', async () => {
    const { session, rows, event, answer } = await open();
    await answer();
    await rows([frame([{ n: 1, text: 'old', replay: true }], [{ n: 1, id: 'main' }])]);
    expect(session.stats().live).toBeUndefined();
    await event({ kind: 'caughtUp', sourceId: 'main' });
    await rows([frame([{ n: 1, text: 'new' }])]);

    expect(session.stats().live).toBe(1);
  });

  it('keeps the counts of the highest revision, with the sources the catalog leaves out only where the source says them', async () => {
    const { session, event, answer } = await open();
    await answer();
    const summary = {
      streaming: 1,
      failureClass: '',
      limit: 20,
      ceiling: 100,
      revision: 7,
      catalogStopped: false,
    };
    await event({ kind: 'summary', summary: { ...summary, total: 3, dropped: 2 } });
    await event({ kind: 'summary', summary: { ...summary, total: 9, revision: 6 } });
    await vi.advanceTimersByTimeAsync(50);
    expect(session.getSnapshot().summary).toMatchObject({ total: 3, unlisted: 2, revision: 7 });

    await event({ kind: 'summary', summary: { ...summary, revision: 8 } });
    await vi.advanceTimersByTimeAsync(50);
    expect(session.getSnapshot().summary).toMatchObject({
      total: undefined,
      unlisted: undefined,
      revision: 8,
    });
  });

  it.each([
    ['completed', 'ended', undefined],
    ['closed', 'ended', undefined],
    ['failed', 'failed', 'The log session failed.'],
    [
      'restarted',
      'failed',
      'The log session ended because its plugin started again or a connection changed.',
    ],
    ['reconfigured', 'failed', 'The log session ended because a connection changed.'],
  ])('says of an end %s that the session %s, and opens no other', async (cause, state, message) => {
    const { session, rows, event, answer } = await open();
    await answer();
    await rows([frame([{ n: 1, text: 'a' }], [{ n: 1, id: 'main' }])]);
    await event({ kind: 'ended', cause });
    await vi.advanceTimersByTimeAsync(60_000);

    expect(session.getSnapshot()).toMatchObject({ state });
    expect(session.getSnapshot().cause?.message).toBe(message);
    expect(session.read(10).lines).toHaveLength(1);
    expect(host.opens).toHaveLength(1);
  });

  it('drops what it holds when the log may no longer be read', async () => {
    const { session, rows, event, answer } = await open();
    await answer();
    await rows([frame([{ n: 1, text: 'a' }], [{ n: 1, id: 'main' }])]);
    await event({ kind: 'ended', cause: 'denied' });

    expect(session.getSnapshot()).toMatchObject({
      state: 'failed',
      sources: [],
      cause: { failureClass: 'FORBIDDEN' },
    });
    expect(session.read(10).lines).toEqual([]);
  });

  it('says why a session was not opened', async () => {
    const { session, opened } = await open();
    opened.reject(
      Object.assign(new Error('no'), {
        cause: {
          type: 't',
          title: 'Signals not read',
          status: 501,
          detail: 'The source cannot do that.',
          code: 'UNSUPPORTED',
        },
      }),
    );
    await settle();

    expect(session.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: {
        stage: 'create',
        message: 'The source cannot do that.',
        failureClass: 'UNSUPPORTED',
      },
    });
  });

  it('declares the dimensions and options the catalog of the subject gives the signal', async () => {
    host.catalog = {
      failures: [],
      signals: [
        {
          id: 'alpha.logs',
          dimensions: [{ key: 'zone', label: 'Zone' }],
          options: [
            { kind: 'tail', label: 'Tail' },
            { kind: 'other', label: 'x' },
          ],
        },
      ],
    };
    const { session } = await open();
    await vi.advanceTimersByTimeAsync(50);

    expect(session.getSnapshot()).toMatchObject({
      dimensions: [{ key: 'zone', label: 'Zone' }],
      options: { tail: { label: 'Tail' } },
    });
    expect(Object.keys(session.getSnapshot().options)).toEqual(['tail']);
  });

  it('pages the sources and changes the selection once the session is open, by the session id', async () => {
    host.answers = {
      list: {
        sources: [source('main'), source('odd', { state: 'exploding' })],
        next: '',
        revision: 3,
        matching: 2,
        facets: [{ key: 'zone', values: [{ value: 'a', count: 2 }], more: false }],
      },
      select: { revision: 4, limit: 20 },
    };
    const { session, id, answer } = await open();
    const page = session.sources.list({ text: 'ma' }, undefined);
    const selected = session.sources.select({ rules: [], include: ['main'], exclude: [] });
    await settle();
    expect(host.asked.filter(({ call }) => call !== 'catalog')).toEqual([]);
    await answer();

    await expect(page).resolves.toMatchObject({
      sources: [{ id: 'main' }],
      next: undefined,
      revision: 3,
      total: undefined,
      matching: 2,
      facets: [{ key: 'zone' }],
    });
    await expect(selected).resolves.toEqual({ revision: 4, limit: 20 });
    expect(host.asked.filter(({ call }) => call !== 'catalog')).toEqual([
      { call: 'list', id, request: { text: 'ma', where: [], states: [], cursor: '', limit: 50 } },
      {
        call: 'select',
        id,
        request: { selection: { rules: [], include: ['main'], exclude: [], limit: 0 } },
      },
    ]);
  });

  it.each(['denied', 'closed'])(
    'says nothing of a source to the caller, and takes no catalog, after it is %s',
    async (how) => {
      host.deferred = true;
      const visual = vi.fn(() => undefined);
      const { session, event, answer } = await open({ sourceVisual: visual });
      await answer();
      const page = session.sources.list({}, undefined);
      const refused = expect(page).rejects.toThrow('The log session is closed.');
      await settle();
      if (how === 'denied') {
        await event({ kind: 'ended', cause: 'denied' });
      } else {
        await session.close();
      }

      expect(host.cancelled.sort()).toEqual(['catalog', 'list']);
      for (const call of host.waiting) {
        call.answer(
          call.call === 'catalog'
            ? {
                signals: [
                  {
                    id: 'alpha.logs',
                    dimensions: [{ key: 'zone', label: 'private' }],
                    options: [],
                  },
                ],
                failures: [],
              }
            : { sources: [source('private')], next: '', revision: 1, facets: [] },
        );
      }
      await vi.advanceTimersByTimeAsync(50);

      await refused;
      expect(visual).not.toHaveBeenCalled();
      expect(session.getSnapshot().dimensions).toBeUndefined();
    },
  );

  it('keeps the newest lines that came before the answer, though one payload holds more than the bound', async () => {
    const { session, rows, answer } = await open();
    await rows([frame([{ n: 1, text: 'old' }], [{ n: 1, id: 'main' }])]);
    // Two frames: a frame holds 10,000 rows at most.
    const half = frame(
      Array.from({ length: 6000 }, (_, at) => ({ n: 1, text: `line ${String(at)}` })),
    );
    await rows([half, half]);
    await answer();

    expect(session.stats().received).toBe(12_001);
    expect(session.stats().held).toBeGreaterThan(0);
    expect(session.read(1).held).toBeGreaterThan(0);
  });

  it("says why the host refused to open it, in the host's words", async () => {
    const { session, opened } = await open();
    opened.reject(
      new Error(
        JSON.stringify({
          type: 'omniview:resource/refused',
          title: 'Refused',
          status: 403,
          detail: 'You may not read the logs of this connection.',
          code: 'FORBIDDEN',
        }),
      ),
    );
    await settle();

    expect(session.getSnapshot().cause).toMatchObject({
      stage: 'create',
      message: 'You may not read the logs of this connection.',
      failureClass: 'FORBIDDEN',
    });
  });

  it('says for good that what it gave may no longer be shown, when access ends', async () => {
    const { session, rows, event, answer } = await open();
    await answer();
    await rows([frame([{ n: 1, text: 'a' }], [{ n: 1, id: 'main' }])]);
    expect(session.getSnapshot().revoked).toBeUndefined();
    const listener = vi.fn(() => session.getSnapshot().revoked);
    session.subscribe(listener);
    await event({ kind: 'ended', cause: 'denied' });

    expect(listener).toHaveReturnedWith(true);
    await session.close();
    expect(session.getSnapshot().revoked).toBe(true);
  });

  it('sends one change of the selection at a time, so that the last one asked for stands, and counts no older summary', async () => {
    host.deferred = true;
    const { session, event, answer } = await open();
    await answer();
    const first = session.sources.select({ rules: [], include: ['a'], exclude: [] });
    const second = session.sources.select({ rules: [], include: ['b'], exclude: [] });
    await settle();
    const selects = () =>
      host.asked
        .filter(({ call }) => call === 'select')
        .map(({ request: asked }) => (asked.selection as { include: string[] }).include);
    expect(selects()).toEqual([['a']]);
    host.waiting.find(({ call }) => call === 'select')!.answer({ revision: 8, limit: 20 });
    await settle();
    expect(selects()).toEqual([['a'], ['b']]);
    host.waiting.filter(({ call }) => call === 'select')[1]!.answer({ revision: 9, limit: 20 });
    await expect(first).resolves.toEqual({ revision: 8, limit: 20 });
    await expect(second).resolves.toEqual({ revision: 9, limit: 20 });

    await event({
      kind: 'summary',
      summary: {
        streaming: 1,
        failureClass: '',
        limit: 20,
        ceiling: 100,
        revision: 8,
        catalogStopped: false,
      },
    });
    await vi.advanceTimersByTimeAsync(50);
    expect(session.getSnapshot().summary).toBeUndefined();
  });

  it('holds at most 10,000 lines of what is sent before the call answers, and counts the rest for their sources', async () => {
    const { session, rows, answer } = await open();
    const lines = (n: number, count: number, from: number) =>
      Array.from({ length: count }, (_, at) => ({ n, text: `${String(n)}:${String(from + at)}` }));
    await rows([frame(lines(1, 5050, 0), [{ n: 1, id: 'one' }])]);
    await rows([frame(lines(2, 5050, 0), [{ n: 2, id: 'two' }])]);
    await answer();

    const batch = session.read(20_000);
    expect(batch.lines).toHaveLength(5050);
    expect(batch.lines[0]).toMatchObject({ source: 'two' });
    expect(batch).toMatchObject({ dropped: 5050, droppedBySource: { one: 5050 } });
  });

  it('forgets that a retired source had caught up, though it was never listed', async () => {
    const { session, rows, event, answer } = await open();
    await answer();
    await rows([frame([], [{ n: 1, id: 'main' }])]);
    await event({ kind: 'caughtUp', sourceId: 'main' });
    await event({ kind: 'retired', retired: { subjects: [], sources: [1] } });
    await event({ kind: 'source', source: source('main') });
    await vi.advanceTimersByTimeAsync(50);

    expect(session.getSnapshot().sources).toMatchObject([{ id: 'main', replay: 'replaying' }]);
  });

  it('lists an opening source as replaying until it says it has caught up, and as unknown when its first line is no replay', async () => {
    const { session, rows, event, answer } = await open();
    await answer();
    await event({ kind: 'source', source: source('late', { state: 'connecting' }) });
    await event({ kind: 'source', source: source('plain') });
    await event({ kind: 'source', source: source('asleep', { state: 'waiting' }) });
    await vi.advanceTimersByTimeAsync(50);
    const replays = () => session.getSnapshot().sources.map(({ id, replay }) => `${id} ${replay}`);
    expect(replays()).toEqual(['late replaying', 'plain replaying', 'asleep unknown']);

    await rows([frame([{ n: 1, text: 'new' }], [{ n: 1, id: 'plain' }])]);
    await event({ kind: 'source', source: source('asleep', { state: 'connecting' }) });
    await event({ kind: 'caughtUp', sourceId: 'late' });
    await vi.advanceTimersByTimeAsync(50);
    expect(replays()).toEqual(['late live', 'plain unknown', 'asleep replaying']);
  });

  it('holds what it is sent while paused, and gives it when it resumes', async () => {
    const { session, rows, answer } = await open();
    await answer();
    session.pause();
    await rows([frame([{ n: 1, text: 'a' }], [{ n: 1, id: 'main' }])]);

    expect(session.read(10)).toMatchObject({ lines: [], held: 1 });
    expect(session.getSnapshot()).toMatchObject({ state: 'paused' });
    session.resume();
    expect(session.read(10).lines).toMatchObject([{ text: 'a' }]);
  });

  it('refuses a subject that names nothing, a selection with no list of rules, and lists and texts past their bounds', () => {
    expect(() => openSignalLogs({ ...request, subject: {} })).toThrow(
      'a subject needs a reference or a part',
    );
    expect(() =>
      openSignalLogs({ ...request, selection: { include: [], exclude: [] } as never }),
    ).toThrow('a selection needs its list of rules');
    expect(() =>
      openSignalLogs({
        ...request,
        selection: { rules: Array.from({ length: 17 }, () => ({})), include: [], exclude: [] },
      }),
    ).toThrow('that many rules');
    expect(() =>
      openSignalLogs({
        ...request,
        selection: { rules: [{ text: 'a'.repeat(1025) }], include: [], exclude: [] },
      }),
    ).toThrow(TypeError);
    expect(() =>
      openSignalLogs({
        ...request,
        selection: { rules: [], include: Array.from({ length: 5001 }, () => 'a'), exclude: [] },
      }),
    ).toThrow('that many sources');
    expect(host.opens).toHaveLength(0);
  });

  it('closes its session in the host, releases what it holds and refuses later calls', async () => {
    const { session, id, rows, answer } = await open();
    await answer();
    await rows([frame([{ n: 1, text: 'a' }], [{ n: 1, id: 'main' }])]);

    await session.close();

    expect(host.closed).toContain(id);
    expect(session.getSnapshot().state).toBe('ended');
    expect(session.stats().held).toBe(0);
    await expect(session.sources.list({}, undefined)).rejects.toThrow('The log session is closed.');
  });

  it('lists at most 1,000 sources that were removed, but never lets go of one that is pinned, has a line that is held, or came back', async () => {
    const { session, rows, event, answer } = await open();
    await answer();
    const removed = async (id: string, over = {}) =>
      event({ kind: 'source', source: source(id, { state: 'removed', selected: false, ...over }) });
    const ids = async () => {
      await vi.advanceTimersByTimeAsync(50);
      return session.getSnapshot().sources.map(({ id }) => id);
    };
    await rows([frame([{ n: 1, text: 'its last words' }], [{ n: 1, id: 'read' }])]);
    await removed('read');
    await removed('pinned', { pinned: true });
    await removed('back');
    await event({ kind: 'source', source: source('back') });
    for (let index = 0; index < 1000; index += 1) {
      await removed(`pod-${String(index)}`);
    }

    expect((await ids()).slice(0, 4)).toEqual(['read', 'pinned', 'back', 'pod-2']);
    expect(session.read(10).lines).toMatchObject([{ text: 'its last words' }]);
    await removed('pod-1000');
    expect((await ids()).slice(0, 3)).toEqual(['pinned', 'back', 'pod-2']);
  });

  describe('how it is read on in another session', () => {
    const now = 1_764_000_000_000;
    beforeEach(() => {
      vi.setSystemTime(now);
      host.catalog = {
        failures: [],
        signals: [
          { id: 'alpha.logs', dimensions: [], options: [{ kind: 'since', label: 'Since' }] },
        ],
      };
    });
    const at = (n: number, seconds: number) => ({
      n,
      text: 'x',
      at: (now - seconds * 1000) * 1000,
    });

    it('reads from a minute before its latest line, as plain data without a function or what it opened with', async () => {
      const { session, rows, answer } = await open({
        limit: 5,
        tail: 10,
        previous: true,
        sourceVisual: () => undefined,
        opening: 'Followed again',
      });
      await answer();
      const kept = { ...request, limit: 5, previous: true };
      expect(session.read(10).lines).toMatchObject([
        { text: 'Followed again', source: '', timestamp: '', origin: 'system' },
      ]);
      expect(session.continuation()).toEqual({ request: { ...kept, tail: 10 }, missing: false });
      await rows([
        frame([at(1, 1), at(1, 900), { n: 1, text: 'no time' }], [{ n: 1, id: 'main' }]),
      ]);
      expect(session.continuation()).toEqual({
        request: { ...kept, since: new Date(now - 61_000) },
        missing: false,
      });
      expect(JSON.parse(JSON.stringify(session.continuation().request))).toEqual({
        ...kept,
        since: new Date(now - 61_000).toISOString(),
      });
    });

    it('begins where it began when nothing was written since, and reads its own tail where the signal knows no Since', async () => {
      const since = new Date(now - 3_600_000);
      const quiet = await open({ since });
      await quiet.answer();
      expect(quiet.session.continuation().request.since).toBe(since);

      host.catalog = { failures: [], signals: [] };
      const other = await open();
      await other.answer();
      await other.rows([frame([at(1, 1)], [{ n: 1, id: 'main' }])]);
      expect(other.session.continuation().request).not.toHaveProperty('since');
    });

    it('reads from the source that is behind the others, and says when that is further back than it reads', async () => {
      const { session, rows, event, answer } = await open();
      await answer();
      for (const id of ['a', 'b', 'quiet']) {
        await event({ kind: 'source', source: source(id) });
        await event({ kind: 'caughtUp', sourceId: id });
      }
      const from = () => (now - (session.continuation().request.since?.getTime() ?? 0)) / 1000;
      await rows([
        frame(
          [at(3, 3000), at(1, 0)],
          [
            { n: 1, id: 'a' },
            { n: 2, id: 'b' },
            { n: 3, id: 'quiet' },
          ],
        ),
      ]);
      expect(from(), 'a source that has written nothing for long is not behind').toBe(60);
      await rows([frame([at(2, 300)])]);
      expect(from(), 'its lines come live with the time of a clock that is behind').toBe(360);
      expect(session.continuation().missing).toBe(false);
      await rows([frame([at(2, 10)])]);
      expect(from()).toBe(60);
      await event({ kind: 'source', source: source('b', { state: 'reconnecting' }) });
      vi.setSystemTime(now + 900_000);
      await rows([frame([at(1, -900)])]);
      expect(from(), 'its stream broke 900 s before the latest line, which is too far').toBe(
        60 + 600 - 900,
      );
      expect(session.continuation().missing).toBe(true);
      await event({ kind: 'source', source: source('b') });
      expect(from()).toBe(60 - 900);
      expect(session.continuation().missing).toBe(false);
    });

    it('never reads from the future, where a node whose clock is ahead has written', async () => {
      const { session, rows, answer } = await open();
      await answer();
      await rows([
        frame(
          [at(1, -3600), at(2, 1)],
          [
            { n: 1, id: 'ahead' },
            { n: 2, id: 'right' },
          ],
        ),
      ]);
      // The other one's line came live, and yet an hour behind the latest of all.
      expect(session.continuation()).toMatchObject({
        request: { since: new Date(now - 61_000) },
        missing: false,
      });
    });
  });
});
