import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { resetSweep, spareSessions } from './ids';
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
    acks: [] as string[],
    shown: [] as string[],
    listed: [] as string[],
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
  OpenLog: (request: string) => {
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
  Ack: async (id: string, seq: number) => {
    host.acks.push(`${id} ${String(seq)}`);
  },
  SetShown: async (id: string, shown: boolean) => {
    host.shown.push(`${id} ${String(shown)}`);
  },
  Close: async (id: string) => {
    host.closed.push(id);
  },
  ListSessions: async () => host.listed.map((session) => ({ session })),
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
  CountLines: (id: string, request: string) => host.call('count', id, request),
  ReadLine: (id: string, number: number) => host.call('read line', id, String(number)),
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

interface Sent {
  n: number;
  text: string;
  at?: number;
  /** The digit of its level. */
  level?: number;
  /** The digit of its flags. */
  flags?: string;
  spans?: string;
}

/** The columns of lines as the host writes them, of which the first has the number. */
function columns(first: number, lines: readonly Sent[]) {
  let before = 0;
  return {
    first,
    levels: lines.map(({ level = 0 }) => String(level)).join(''),
    flags: lines.map(({ flags = 'A' }) => flags).join(''),
    sources: lines.map(({ n }) => n),
    times: lines.map(({ at }) => {
      if (at === undefined) {
        return null;
      }

      const step = at - before;
      before = at;
      return step;
    }),
    texts: lines.map(({ text }) => text),
    spans: lines.map(({ spans = '' }) => spans),
  };
}

/** What the host says and a log sends for a session that is open now, its payloads numbered as the host numbers them. */
function carrier(at = host.opens.length - 1) {
  const opened = host.opens[at]!;
  const id = opened.request.session as string;
  let seq = 0;
  let first = 1;
  const send = async (body: Record<string, unknown>) => {
    seq += 1;
    host.topics.get(`signals/${id}`)?.({ data: JSON.stringify({ seq, type: 'log', ...body }) });
    await settle();
  };
  const state = async (over: Record<string, unknown> = {}) =>
    send({ state: { status: 'streaming', cause: '', opening: null, ...over } });
  const lines = async (sent: readonly Sent[], over: Record<string, unknown> = {}, from = first) => {
    first = from + sent.length;
    await send({ lines: columns(from, sent), ...over });
  };
  const answer = async () => {
    opened.resolve();
    await settle();
  };
  const denied = async () => send({ type: 'event', event: { kind: 'ended', cause: 'denied' } });
  return { opened, id, state, lines, answer, denied };
}

/** A session with its topic. */
async function open(over: Partial<SignalLogRequest> = {}, options = {}) {
  const session = openSignalLogs({ ...request, ...over }, options);
  await settle();
  return { session, ...carrier() };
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
  n: 1,
  replay: 'live',
  retired: false,
  ...over,
});

beforeEach(() => {
  vi.useFakeTimers();
  resetSweep();
  host.opens.length = 0;
  host.asked.length = 0;
  host.closed.length = 0;
  host.acks.length = 0;
  host.shown.length = 0;
  host.listed.length = 0;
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

  it('reads what the host wrote: lines with their places to color, sources, a marker, the counts and the end', async () => {
    const golden = JSON.parse(
      readFileSync(
        resolve(__dirname, '../../../../backend/pkg/signals/desktop/testdata/log_payloads.json'),
        'utf8',
      ),
    ) as Array<Record<string, unknown>>;
    const { session, id, answer } = await open();
    // What is sent before the call answers waits for it.
    for (const payload of golden) {
      host.topics.get(`signals/${id}`)?.({ data: JSON.stringify(payload) });
    }

    expect(session.getSnapshot().state).toBe('starting');
    await answer();

    expect(session.getSnapshot()).toMatchObject({
      state: 'ended',
      opening: undefined,
      sources: [{ id: 'a', state: 'ended', replay: 'live' }],
      summary: { total: 2, streaming: 1, revision: 1 },
    });
    const line = { source: 'a', timestamp: '', level: undefined, origin: 'current' };
    expect(session.read(10)).toEqual({
      dropped: 0,
      held: 0,
      lines: [
        {
          ...line,
          seq: 1,
          atUs: 1_767_225_600_123_456,
          text: '{"level":"warn","msg":"one <line> \\"quoted\\" é"}',
          level: 'warn',
          spans: 'ABHAHBABHAGIABHAFBABHZBH',
        },
        {
          ...line,
          seq: 2,
          atUs: 1_767_225_600_123_461,
          text: 'ok took=12ms',
          level: 'info',
          spans: 'ACUBEBABHAED',
        },
        { ...line, seq: 3, text: 'no time', origin: 'previous' },
        {
          ...line,
          seq: 4,
          atUs: 1_767_225_600_123_465,
          text: 'the container started again',
          origin: 'system',
        },
        {
          ...line,
          seq: 5,
          source: 'b',
          text: 'b joined: its latest 1 line follows',
          origin: 'system',
          marker: true,
        },
        { ...line, seq: 6, source: 'b', atUs: 1_767_225_600_123_455, text: 'held before' },
      ],
    });
  });

  it('ends a batch where lines are missing, and says with the next how many', async () => {
    const { session, lines, answer } = await open();
    await answer();
    await lines([{ n: 1, text: 'a' }], {}, 40);
    await lines([{ n: 1, text: 'b' }], {}, 46);

    expect(session.read(10)).toMatchObject({ lines: [{ text: 'a' }], dropped: 0, held: 1 });
    expect(session.read(10)).toMatchObject({ lines: [{ seq: 46, text: 'b' }], dropped: 5 });
    expect(session.stats()).toMatchObject({ received: 7, dropped: 5 });
  });

  it('takes a retired source from the list and keeps its lines, with their source', async () => {
    const { session, state, lines, answer } = await open();
    await answer();
    await state({ sources: [source('main')] });
    await lines([{ n: 1, text: 'a' }]);
    await state({ sources: [source('main', { retired: true })] });
    await lines([{ n: 1, text: 'b' }]);
    await vi.advanceTimersByTimeAsync(50);

    expect(session.getSnapshot().sources).toEqual([]);
    expect(session.read(10).lines).toMatchObject([{ source: 'main' }, { source: 'main' }]);
  });

  it('lists what the host says of its sources, each the same object until something of it changes', async () => {
    const { session, state, answer } = await open();
    await answer();
    await state({ sources: [source('main'), source('other', { n: 2, replay: 'replaying' })] });
    await vi.advanceTimersByTimeAsync(50);
    const [main] = session.getSnapshot().sources;
    await state({ sources: [source('other', { n: 2, state: 'ended' })] });
    await vi.advanceTimersByTimeAsync(50);

    expect(session.getSnapshot().sources[0]).toBe(main);
    expect(session.getSnapshot().sources).toEqual([
      {
        id: 'main',
        label: 'the main',
        labels: { zone: 'a' },
        state: 'streaming',
        message: undefined,
        code: undefined,
        waitingReason: undefined,
        replay: 'live',
        selected: true,
        pinned: false,
      },
      expect.objectContaining({ id: 'other', state: 'ended', replay: 'live' }),
    ]);
  });

  it('knows what the sources of lines are called before it says that there are lines', async () => {
    const { session, state, lines, answer } = await open();
    await answer();
    await state();
    const heard: string[] = [];
    session.subscribe(() => {
      heard.push(
        session
          .getSnapshot()
          .sources.map(({ label }) => label)
          .join(),
      );
    });
    await lines([{ n: 1, text: 'a' }], {
      state: { status: 'streaming', cause: '', opening: null, sources: [source('main')] },
    });

    expect(heard[0]).toBe('the main');
  });

  it('counts for a rate only the lines that come now, of a source whose replay is over', async () => {
    const { session, state, lines, answer } = await open();
    await answer();
    await state({ sources: [source('main', { replay: 'replaying' })] });
    await lines([{ n: 1, text: 'held', flags: 'I' }]);
    expect(session.stats().live).toBeUndefined();
    await state({ sources: [source('main')] });
    await lines([{ n: 1, text: 'while nobody looked' }], { late: true });
    await lines([
      { n: 1, text: 'held too', flags: 'I' },
      { n: 1, text: 'now' },
    ]);

    expect(session.stats().live).toBe(1);
  });

  it('counts for a rate the lines of a source that was live before the session heard of it', async () => {
    const { session, state, lines, answer } = await open();
    await answer();
    await state({ sources: [source('main')] });
    await lines([{ n: 1, text: 'now' }]);
    expect(session.stats().live).toBe(1);

    await state({ sources: [source('main', { state: 'ended' })] });
    expect(session.stats().live).toBeUndefined();
  });

  it('says how many of the sources that the first lines wait for are ready', async () => {
    const { session, state, answer } = await open();
    await answer();
    await state({ opening: { ready: 12, of: 20 } });
    await vi.advanceTimersByTimeAsync(50);
    expect(session.getSnapshot().opening).toEqual({ ready: 12, of: 20 });
    await state();
    await vi.advanceTimersByTimeAsync(50);
    expect(session.getSnapshot().opening).toBeUndefined();
  });

  it('has the host wait while many lines are unread, and go on once they are read', async () => {
    const { session, id, lines, answer } = await open();
    await answer();
    await lines(Array.from({ length: 10_000 }, () => ({ n: 1, text: 'x' })));
    await vi.advanceTimersByTimeAsync(5000);
    expect(host.acks).toEqual([]);

    session.read(1);
    await settle();
    expect(host.acks).toEqual([`${id} 1`]);
  });

  it('begins anew when the host says that it is another log from here on', async () => {
    const { session, state, lines, answer } = await open();
    await answer();
    await state({ sources: [source('main')], summary: { streaming: 1, revision: 9 } });
    await lines([{ n: 1, text: 'of the log before' }], {}, 50);
    await state({
      fresh: true,
      sources: [source('other')],
      summary: { streaming: 2, revision: 1 },
    });
    await vi.advanceTimersByTimeAsync(50);

    expect(session.read(10)).toEqual({ lines: [], dropped: 0, held: 0, fresh: true });
    expect(session.getSnapshot()).toMatchObject({
      sources: [{ id: 'other' }],
      summary: { streaming: 2, revision: 1 },
    });
    await lines([{ n: 1, text: 'a' }], {}, 3);
    expect(session.read(10)).toEqual({
      lines: [expect.objectContaining({ source: 'other', seq: 3 })],
      dropped: 0,
      held: 0,
    });
  });

  it('tells the host in turn whether a view looks, and again when the session is opened after it', async () => {
    const { session, id, answer } = await open();
    session.show(true);
    session.show(false);
    await answer();
    session.show(true);
    session.show(false);
    session.show(true);
    await settle();

    expect(host.shown.at(-1)).toBe(`${id} true`);
    expect(host.shown).toContain(`${id} false`);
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
    const { session, id, state: say, lines, answer } = await open();
    await answer();
    await lines([{ n: 1, text: 'a' }]);
    await say({ status: 'ended', cause });
    await vi.advanceTimersByTimeAsync(60_000);

    expect(session.getSnapshot()).toMatchObject({ state });
    expect(session.getSnapshot().cause?.message).toBe(message);
    expect(session.read(10).lines).toHaveLength(1);
    expect(host.opens).toHaveLength(1);
    expect(host.closed, 'its lines stay with the host until the session is closed').toEqual([]);
    await session.close();
    expect(host.closed).toEqual([id]);
  });

  it('drops what it holds when the log may no longer be read', async () => {
    const { session, state, lines, denied, answer } = await open();
    await answer();
    await state({ sources: [source('main')] });
    await lines([{ n: 1, text: 'a' }]);
    await denied();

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

  it('reads what a line says, and counts the lines by their time, of the session that is open', async () => {
    const said = {
      format: 'json',
      message: 'took long',
      fields: [{ name: 'http.status', value: '502', color: 3 }],
      cut: false,
    };
    host.answers = { 'read line': said, count: { from: 5, step: 100_000, steps: [[1, 0, 0]] } };
    const { session, id, answer } = await open();
    const line = session.readLine(7);
    const counted = session.countLines(3, ['a']);
    await answer();

    await expect(line).resolves.toEqual(said);
    await expect(counted).resolves.toEqual({ fromUs: 5, stepUs: 100_000, steps: [[1, 0, 0]] });
    expect(host.asked.filter(({ call }) => call !== 'catalog')).toEqual([
      { call: 'read line', id, request: 7 },
      { call: 'count', id, request: { from: 3, exclude: ['a'] } },
    ]);
    host.answers = {};
    await expect(session.readLine(1)).resolves.toBeUndefined();
  });

  it.each(['denied', 'closed'])(
    'says nothing of a source to the caller, and takes no catalog, after it is %s',
    async (how) => {
      host.deferred = true;
      const visual = vi.fn(() => undefined);
      const { session, denied, answer } = await open({ sourceVisual: visual });
      await answer();
      const page = session.sources.list({}, undefined);
      const refused = expect(page).rejects.toThrow('The log session is closed.');
      await settle();
      if (how === 'denied') {
        await denied();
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
    const { session, lines, denied, answer } = await open();
    await answer();
    await lines([{ n: 1, text: 'a' }]);
    expect(session.getSnapshot().revoked).toBeUndefined();
    const listener = vi.fn(() => session.getSnapshot().revoked);
    session.subscribe(listener);
    await denied();

    expect(listener).toHaveReturnedWith(true);
    await session.close();
    expect(session.getSnapshot().revoked).toBe(true);
  });

  it('sends one change of the selection at a time, so that the last one asked for stands, and counts no older summary', async () => {
    host.deferred = true;
    const { session, state, answer } = await open();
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

    await state({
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

  it('holds what it is sent while paused, and gives it when it resumes', async () => {
    const { session, lines, answer } = await open();
    await answer();
    session.pause();
    await lines([{ n: 1, text: 'a' }]);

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
    const { session, id, lines, answer } = await open();
    await answer();
    await lines([{ n: 1, text: 'a' }]);

    await session.close();

    expect(host.closed).toContain(id);
    expect(session.getSnapshot().state).toBe('ended');
    expect(session.stats().held).toBe(0);
    await expect(session.sources.list({}, undefined)).rejects.toThrow('The log session is closed.');
  });

  describe('a log that is read on', () => {
    const left = '00000000-0000-4000-8000-000000000009';

    it('hands over its session and what it was asked for, with the sources that were chosen since, as plain data', async () => {
      host.answers = { select: { revision: 2, limit: 5 } };
      const since = new Date(5000);
      const { session, id, answer } = await open({
        since,
        previous: true,
        sourceVisual: () => undefined,
      });
      await answer();
      const selection = { rules: [], include: ['main'], exclude: [] };
      await session.sources.select(selection, 5);

      const handed = session.handover();
      expect(handed).toEqual({
        session: id,
        request: { ...request, since, selection, limit: 5, follow: true, previous: true },
      });
      expect(JSON.parse(JSON.stringify(handed))).toMatchObject({ session: id });
    });

    it('reads the log of the page before it from its first line that is held, whose session the sweep spares', async () => {
      host.listed.push(left, 'another');
      spareSessions([left]);
      const { session, opened, lines, answer } = await open({}, { resume: left });
      expect(opened.request).toEqual({
        session: opened.request.session,
        resume: { session: left, from: 0 },
      });
      expect(host.closed).toEqual(['another']);
      await answer();
      await lines([{ n: 1, text: 'a' }], {}, 7000);

      expect(session.read(10)).toMatchObject({ lines: [{ seq: 7000 }], dropped: 0 });
    });

    it('lets go of the session before it when the host has it no more or is not asked', async () => {
      const gone = await open({}, { resume: left });
      gone.opened.reject(
        new Error(
          JSON.stringify({
            type: 't',
            title: 'x',
            status: 404,
            detail: 'There is no such session.',
            code: 'NOT_FOUND',
          }),
        ),
      );
      await settle();
      expect(gone.session.getSnapshot()).toMatchObject({
        state: 'failed',
        cause: { failureClass: 'NOT_FOUND' },
      });
      expect(host.closed).toContain(left);

      host.closed.length = 0;
      const never = openSignalLogs(request, { resume: left });
      await never.close();
      expect(host.closed).toEqual([left]);
    });

    it('goes on by itself from the next line, in a session of its own, when a payload was lost', async () => {
      const { session, id, state, lines, answer } = await open();
      await answer();
      await state({ sources: [source('main')] });
      await lines([
        { n: 1, text: 'a' },
        { n: 1, text: 'b' },
      ]);
      session.show(false);
      host.topics.get(`signals/${id}`)?.({ data: JSON.stringify({ seq: 9, type: 'log' }) });
      await vi.advanceTimersByTimeAsync(5000 + 1000);

      const again = carrier();
      expect(again.opened.request.resume).toEqual({ session: id, from: 3 });
      expect(host.closed, 'the host ends the one that is read on').toEqual([]);
      expect(session.getSnapshot().state).toBe('streaming');
      await again.answer();
      await again.state({ sources: [source('main')] });
      await again.lines([{ n: 1, text: 'c' }], {}, 3);
      expect(session.read(10)).toMatchObject({
        lines: [{ text: 'a' }, { text: 'b' }, { text: 'c' }],
        dropped: 0,
      });
      expect(session.id).toBe(again.id);
      expect(session.getSnapshot().id).toBe(again.id);
      expect(host.shown.at(-1)).toBe(`${again.id} false`);
      await session.close();
      expect(host.closed).toEqual([again.id]);
    });

    it('closes the session that is left when it is closed between two attempts', async () => {
      const { session, id, lines, answer } = await open();
      await answer();
      await lines([{ n: 1, text: 'a' }]);
      host.topics.get(`signals/${id}`)?.({ data: JSON.stringify({ seq: 9, type: 'log' }) });
      await vi.advanceTimersByTimeAsync(5000);

      await session.close();

      expect(host.closed).toEqual([id]);
      expect(host.opens).toHaveLength(1);
    });
  });
});
