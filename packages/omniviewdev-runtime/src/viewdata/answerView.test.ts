import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ViewDataEvent } from '../resource/v2/host';
import type { SchemaAnswer } from '../resource/v2/schema';

const mocks = vi.hoisted(() => ({
  on: vi.fn(),
  off: vi.fn(),
  open: vi.fn(),
  sync: vi.fn(),
  refresh: vi.fn(),
  visible: vi.fn(),
  close: vi.fn(),
  onReconnect: vi.fn(),
  offReconnect: vi.fn(),
}));
vi.mock('@wailsio/runtime', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  Events: { On: mocks.on },
}));
vi.mock('./client', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  Open: mocks.open,
  Sync: mocks.sync,
  Refresh: mocks.refresh,
  Visible: mocks.visible,
  Close: mocks.close,
}));
vi.mock('../eventsReconnect', () => ({ onEventsReconnect: mocks.onReconnect }));
vi.mock('../visuals/host', () => ({
  visualStore: { admit: vi.fn(), hold: vi.fn(), release: vi.fn() },
}));
import { openAnswerView } from './answerView';
import { bindingOpenOf } from './open';
import { SourceReadAdmissionDenied } from './failure';
import type { DataState } from './state';
import type { SourceViewClient } from './store';

// The view of a schema and of counts against the host's transport: what it asks, how it keeps the order of the events of a delivery, and what a reader is told. Only the calls to the host and its one topic are stand-ins.

const open = bindingOpenOf({
  source: 'schema',
  plugin: 'plugin',
  connection: 'c',
  type: 'widgets',
});
const ready: DataState = {
  phase: 'ready',
  freshness: 'live',
  coverage: 'complete',
  asOf: '2026-12-16T01:00:00Z',
  source: { owner: 'catalog', key: 'audience:digest' },
};
const loading: DataState = {
  phase: 'loading',
  freshness: 'stale',
  coverage: 'unknown',
  source: { owner: 'catalog', key: 'audience:digest' },
};
const target = { representation: { id: 'native', revision: '1' } };
const schemaOf = (view: SourceViewClient) => view.getSnapshot().answer as SchemaAnswer | undefined;
const answer = (observation: string, extra: Partial<SchemaAnswer> = {}): SchemaAnswer => ({
  type: 'widgets',
  target,
  observation,
  status: 'available',
  ...extra,
});
const document = (
  root = 'n1',
  definitions: Record<string, unknown> = { n1: { type: 'object' } },
) => ({
  documentId: 'digest',
  schema: { $schema: 'http://json-schema.org/draft-07/schema#', definitions },
  ...{ root: `#/definitions/${root}` },
});

let emit: (event: { data: { events: ViewDataEvent[] } }) => void;
let reconnect: () => void;
const tell = (
  generation: string,
  sequence: string,
  kind: ViewDataEvent['kind'],
  extra: Partial<ViewDataEvent> = {},
) => {
  emit({
    data: { events: [{ viewId: 'view', viewGeneration: generation, sequence, kind, ...extra }] },
  });
};

beforeEach(() => {
  vi.clearAllMocks();
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date', 'performance'] });
  mocks.visible.mockResolvedValue(undefined);
  mocks.open.mockResolvedValue({
    viewId: 'view',
    mode: 'snapshotAndUpdates',
    pullCursor: 'cursor',
    target: {},
  });
  mocks.sync.mockResolvedValue(undefined);
  mocks.refresh.mockResolvedValue(undefined);
  mocks.close.mockResolvedValue(undefined);
  mocks.on.mockImplementation((_topic: string, callback: typeof emit) => {
    emit = callback;
    return mocks.off;
  });
  mocks.onReconnect.mockImplementation((listener: () => void) => {
    reconnect = listener;
    return mocks.offReconnect;
  });
});
afterEach(() => {
  vi.useRealTimers();
});

describe('a schema view', () => {
  it('asks the host for the binding, listens before it syncs, and holds nothing until the host tells it', async () => {
    const view = await openAnswerView(open, 'schema');
    expect(mocks.open).toHaveBeenCalledExactlyOnceWith(open.request, undefined);
    expect(mocks.on.mock.invocationCallOrder[0]).toBeLessThan(
      mocks.sync.mock.invocationCallOrder[0],
    );
    expect(mocks.sync).toHaveBeenCalledExactlyOnceWith('view');
    expect(view.getSnapshot().answer).toBeUndefined();
    expect(view.getSnapshot().complete).toBe(false);
    expect(view.getSnapshot().state.phase).toBe('loading');
    expect(view.recordCount()).toBe(0);
    void view.close();
  });

  it('tells the state first and then the answer, and an event that tells only the state keeps the answer it holds', async () => {
    const view = await openAnswerView(open, 'schema');
    const listener = vi.fn();
    view.subscribe(listener);
    tell('one', '1', 'schema', { state: loading });
    expect(view.getSnapshot()).toMatchObject({
      complete: true,
      answer: undefined,
      state: { phase: 'loading' },
    });
    tell('one', '2', 'schema', { schema: answer('a', { fields: [] }), state: ready });
    const held = view.getSnapshot();
    expect((held.answer as SchemaAnswer | undefined)?.observation).toBe('a');
    expect(held.state.phase).toBe('ready');
    tell('one', '3', 'schema', {
      state: {
        ...ready,
        phase: 'unavailable',
        freshness: 'stale',
        coverage: 'unknown',
        error: {
          code: 'UNAVAILABLE',
          class: 'offline',
          message: 'This data cannot be reached right now.',
        },
      },
    });
    expect(view.getSnapshot().answer).toBe(held.answer);
    expect(view.getSnapshot().state).toMatchObject({ phase: 'unavailable', freshness: 'stale' });
    expect(listener).toHaveBeenCalledTimes(3);
    void view.close();
  });

  it.each([false, true])(
    'accepts a terminal refusal despite missing events, previous answer: %s',
    async (previous) => {
      const view = await openAnswerView(open, 'schema');
      if (previous) tell('one', '1', 'schema', { schema: answer('a'), state: ready });
      const denied: DataState = {
        ...loading,
        phase: 'denied',
        error: { code: 'FORBIDDEN', class: 'denied', message: 'Access to this data was refused.' },
      };
      tell('one', previous ? '0' : '2', 'schema', { state: denied });
      tell('one', previous ? '2' : '1', 'schema', { schema: answer('late'), state: ready });
      expect(view.getSnapshot().state).toEqual(denied);
      expect(view.getSnapshot().answer).toBeUndefined();
      expect(mocks.sync).toHaveBeenCalledTimes(1);
      await view.close();
    },
  );

  it('drops a retired answer or one replaced by a state-only limit', async () => {
    const view = await openAnswerView(open, 'schema');
    tell('one', '1', 'schema', { schema: answer('old'), state: ready });
    tell('one', '0', 'reset', { reset: { reason: 'resync', message: 'resync' } });
    tell('two', '1', 'schema', {
      state: {
        ...loading,
        phase: 'unavailable',
        error: { code: 'UNAVAILABLE', class: 'offline', message: 'Unavailable.' },
      },
    });
    expect(view.getSnapshot().answer).toBeUndefined();
    expect(view.getSnapshot().state.phase).toBe('unavailable');
    tell('two', '2', 'schema', { schema: answer('new'), state: ready });
    tell('two', '3', 'schema', {
      state: {
        ...loading,
        phase: 'failed',
        error: { code: 'RESOURCE_LIMIT', class: 'invalid', message: 'Too large.' },
      },
    });
    expect(view.getSnapshot().answer).toBeUndefined();
    expect(view.getSnapshot().state.phase).toBe('failed');
    await view.close();
  });

  it('changes nothing for an answer and a state that equal the ones it holds, while it is steadily ready, and counts an equal answer after a state that is not ready', async () => {
    const view = await openAnswerView(open, 'schema');
    tell('one', '1', 'schema', { schema: answer('a', { fields: [] }), state: ready });
    const held = view.getSnapshot();
    const listener = vi.fn();
    view.subscribe(listener);
    tell('one', '2', 'schema', { schema: answer('a', { fields: [] }), state: { ...ready } });
    expect(listener).not.toHaveBeenCalled();
    expect(view.getSnapshot()).toBe(held);
    tell('one', '3', 'schema', { state: { ...ready, phase: 'replaced' } });
    tell('one', '4', 'schema', { state: { ...ready } });
    expect(view.getSnapshot().answers).toBe(held.answers);
    tell('one', '5', 'schema', { schema: answer('a', { fields: [] }), state: { ...ready } });
    expect(view.getSnapshot().answers).toBe(held.answers + 1);
    expect(view.getSnapshot().answer).toBe(held.answer);
    void view.close();
  });

  it('roots the document of the whole type at its root definition, and calls a document that does not hold its root invalid', async () => {
    const view = await openAnswerView(open, 'schema');
    const { root, ...rendered } = document();
    tell('one', '1', 'schema', { schema: answer('a', { root, document: rendered }), state: ready });
    expect(schemaOf(view)?.document?.schema).toMatchObject({
      $ref: '#/definitions/n1',
      definitions: { n1: { type: 'object' } },
    });
    // Some transports hand over the document as its JSON text.
    tell('one', '2', 'schema', {
      schema: answer('b', {
        root,
        document: { ...rendered, schema: JSON.stringify(rendered.schema) },
      }),
      state: ready,
    });
    expect(schemaOf(view)?.document?.schema).toMatchObject({ $ref: '#/definitions/n1' });
    tell('one', '3', 'schema', {
      schema: answer('c', { root: '#/definitions/n2', document: rendered }),
      state: ready,
    });
    expect(view.getSnapshot().answer).toMatchObject({
      observation: 'c',
      status: 'invalid',
      code: 'INVALID_REQUEST',
    });
    expect(schemaOf(view)?.document).toBeUndefined();
    void view.close();
  });

  it('tells the answer of a path as it is: it has no document to root', async () => {
    const view = await openAnswerView(open, 'schema');
    const field = answer('a', {
      fields: [],
      field: { Segment: { Kind: 'field', Name: 'spec' } } as never,
    });
    tell('one', '1', 'schema', { schema: field, state: ready });
    expect(view.getSnapshot().answer).toEqual(field);
    void view.close();
  });

  it('asks for a new delivery when an event is out of order, and takes the first event of a new generation', async () => {
    const view = await openAnswerView(open, 'schema');
    tell('one', '1', 'schema', { schema: answer('a'), state: ready });
    expect(mocks.sync).toHaveBeenCalledTimes(1);
    tell('one', '3', 'schema', { schema: answer('lost'), state: ready });
    expect(mocks.sync).toHaveBeenCalledTimes(2);
    expect(schemaOf(view)?.observation, 'what the host told out of order is let go').toBe('a');
    expect(view.getSnapshot().state.phase, 'the answer it holds is on its way again').toBe(
      'loading',
    );
    tell('one', '4', 'schema', { schema: answer('late'), state: ready });
    expect(schemaOf(view)?.observation).toBe('a');
    tell('two', '1', 'schema', { schema: answer('b'), state: ready });
    expect(schemaOf(view)?.observation).toBe('b');
    expect(view.getSnapshot().state.phase).toBe('ready');
    void view.close();
  });

  it('fails when the host breaks the order of its events again and again, so that it never loops', async () => {
    const view = await openAnswerView(open, 'schema');
    for (const generation of ['g0', 'g1', 'g2']) {
      tell(generation, '1', 'schema', { schema: answer('a'), state: ready });
      tell(generation, '3', 'schema', { schema: answer('lost'), state: ready });
    }
    expect(mocks.sync, 'the open, and three asks for a new delivery').toHaveBeenCalledTimes(4);
    tell('g3', '1', 'schema', { schema: answer('a'), state: ready });
    tell('g3', '3', 'schema', { schema: answer('lost'), state: ready });
    expect(mocks.sync, 'at most three in 10 s').toHaveBeenCalledTimes(4);
    expect(view.getSnapshot().state).toMatchObject({
      phase: 'failed',
      error: { code: 'sourceViewSyncFailed' },
    });
    tell('g4', '1', 'schema', { schema: answer('b'), state: ready });
    expect(schemaOf(view)?.observation, 'a view that failed is told nothing more').toBe('a');
    void view.close();
  });

  it('waits for a delivery that is new after a reset, and keeps the answer it holds as stale while it waits', async () => {
    const view = await openAnswerView(open, 'schema');
    tell('one', '1', 'schema', { schema: answer('a'), state: ready });
    tell('one', '2', 'reset', { reset: { reason: 'resync', message: 'resync' } });
    expect(view.getSnapshot()).toMatchObject({
      answer: { observation: 'a' },
      state: { phase: 'loading', freshness: 'stale', coverage: 'unknown', asOf: ready.asOf },
    });
    tell('one', '3', 'schema', { schema: answer('stale'), state: ready });
    expect(schemaOf(view)?.observation, 'an event of the delivery that was reset is let go').toBe(
      'a',
    );
    tell('two', '1', 'schema', { schema: answer('b'), state: ready });
    expect(view.getSnapshot()).toMatchObject({
      answer: { observation: 'b' },
      state: { phase: 'ready' },
    });
    expect(
      mocks.sync,
      'the host builds the view again by itself: the page asks for nothing',
    ).toHaveBeenCalledTimes(1);
    void view.close();
  });

  it('refreshes at the host, and opens another view when the host does not know the one it holds', async () => {
    const view = await openAnswerView(open, 'schema');
    await view.refresh();
    expect(mocks.refresh).toHaveBeenCalledExactlyOnceWith('view');
    mocks.refresh.mockRejectedValueOnce({
      code: 'NOT_FOUND',
      title: '',
      message: 'Source view not found.',
    });
    mocks.open.mockResolvedValueOnce({
      viewId: 'next',
      mode: 'snapshotAndUpdates',
      pullCursor: 'cursor-2',
      target: {},
    });
    await view.refresh();
    expect(mocks.open).toHaveBeenCalledTimes(2);
    expect(mocks.close).toHaveBeenCalledWith('view');
    expect(mocks.sync).toHaveBeenLastCalledWith('next');
    void view.close();
  });

  it('defers a lost schema view until shown, even within the hidden pause', async () => {
    const view = await openAnswerView(open, 'schema');
    await view.visible(false);
    reconnect();
    expect(mocks.open).toHaveBeenCalledTimes(1);
    await view.visible(true);
    expect(mocks.open).toHaveBeenCalledTimes(2);
    await view.close();
  });

  it("opens another view after the window's socket was lost and came back", async () => {
    const view = await openAnswerView(open, 'schema');
    tell('one', '1', 'schema', { schema: answer('a'), state: ready });
    mocks.open.mockResolvedValueOnce({
      viewId: 'next',
      mode: 'snapshotAndUpdates',
      pullCursor: 'cursor-2',
      target: {},
    });
    reconnect();
    await vi.advanceTimersByTimeAsync(0);
    expect(mocks.open).toHaveBeenCalledTimes(2);
    expect(mocks.sync).toHaveBeenLastCalledWith('next');
    expect(
      schemaOf(view)?.observation,
      'what it held stays, as of the time the host confirmed it',
    ).toBe('a');
    expect(view.getSnapshot().state.phase).toBe('loading');
    emit({
      data: {
        events: [
          {
            viewId: 'next',
            viewGeneration: 'two',
            sequence: '1',
            kind: 'schema',
            schema: answer('b'),
            state: ready,
          },
        ],
      },
    });
    expect(schemaOf(view)?.observation).toBe('b');
    void view.close();
  });

  it('says of a denied reopen that it is not shared, where the host says so, and not that the person has no access', async () => {
    const view = await openAnswerView(open, 'schema');
    tell('one', '1', 'schema', { schema: answer('private'), state: ready });
    await view.visible(false);
    mocks.visible.mockRejectedValueOnce({ code: 'NOT_FOUND', title: '', message: 'Gone.' });
    mocks.open.mockRejectedValueOnce({
      type: 'resource',
      title: 'Not shared',
      status: 403,
      detail: 'Not shared.',
      code: 'GRANT_DENIED',
    });
    await view.visible(true);
    expect(view.getSnapshot().state).toMatchObject({
      phase: 'denied',
      error: { code: 'GRANT_DENIED', reason: 'not_lent' },
    });
    await view.close();
  });

  it('withdraws the old schema when the host denies a reopen and never retries that denial automatically', async () => {
    const view = await openAnswerView(open, 'schema');
    tell('one', '1', 'schema', { schema: answer('private'), state: ready });
    const hide = Promise.withResolvers<void>();
    mocks.visible
      .mockReturnValueOnce(hide.promise)
      .mockRejectedValueOnce({ code: 'NOT_FOUND', title: '', message: 'Gone.' });
    mocks.open.mockRejectedValueOnce({ code: 'FORBIDDEN', title: '', message: 'Not permitted.' });
    const hiding = view.visible(false);
    const showing = view.visible(true);
    expect(mocks.visible.mock.calls).toEqual([['view', false]]);
    hide.resolve();
    await Promise.all([hiding, showing]);
    expect(view.getSnapshot().answer).toBeUndefined();
    expect(view.getSnapshot().state).toEqual({
      ...loading,
      phase: 'denied',
      error: { code: 'FORBIDDEN', class: 'denied', message: 'Access to this data was refused.' },
    });
    reconnect();
    await view.visible(false);
    await vi.advanceTimersByTimeAsync(5_000);
    await view.visible(true);
    expect(mocks.open).toHaveBeenCalledTimes(2);
    await view.close();
  });

  it('asks again after a backoff while the host is busy, and fails when it refuses for good', async () => {
    const view = await openAnswerView(open, 'schema');
    mocks.open.mockRejectedValueOnce({
      code: 'RESOURCE_LIMIT',
      class: 'busy',
      title: '',
      message: 'busy',
    });
    mocks.open.mockRejectedValueOnce({ code: 'FORBIDDEN', title: '', message: 'no' });
    reconnect();
    await vi.advanceTimersByTimeAsync(100);
    expect(mocks.open).toHaveBeenCalledTimes(3);
    expect(view.getSnapshot().state.phase).toBe('denied');
    void view.close();
  });

  it("closes the host's view once, and is told nothing after", async () => {
    const view = await openAnswerView(open, 'schema');
    const listener = vi.fn();
    view.subscribe(listener);
    const closing = view.close();
    expect(view.close()).toBe(closing);
    await closing;
    expect(mocks.close).toHaveBeenCalledExactlyOnceWith('view');
    expect(mocks.off).toHaveBeenCalledOnce();
    expect(mocks.offReconnect).toHaveBeenCalledOnce();
    expect(view.getSnapshot().state.phase).toBe('loading');
  });

  it('is refused as every read is refused when the host refuses the open', async () => {
    mocks.open.mockRejectedValueOnce({ code: 'FORBIDDEN', title: 'Access denied', message: 'no' });
    await expect(openAnswerView(open, 'schema')).rejects.toBeInstanceOf(SourceReadAdmissionDenied);
    expect(mocks.sync).not.toHaveBeenCalled();
  });
});

describe('a counts view', () => {
  it('tells the rows whole, as the host wrote them, and keeps them through an event that tells only the state', async () => {
    const counts = bindingOpenOf({
      source: 'counts',
      plugin: 'plugin',
      connection: 'c',
      types: ['pods', 'nodes'],
    });
    const view = await openAnswerView(counts, 'counts');
    expect(JSON.parse(counts.request.binding)).toEqual({
      binding: 'omniview.binding/v1',
      source: 'counts',
      plugin: 'plugin',
      connection: 'c',
      types: ['pods', 'nodes'],
    });
    const rows = [
      { type: 'nodes', count: 0 },
      { type: 'pods', reason: 'loading' as const },
    ];
    tell('one', '1', 'counts', { counts: { rows }, state: { ...ready, coverage: 'partial' } });
    const held = view.getSnapshot();
    expect(held.answer).toEqual({ rows });
    tell('one', '2', 'counts', { state: { ...ready, freshness: 'stale' } });
    expect(view.getSnapshot().answer).toBe(held.answer);
    tell('one', '3', 'counts', {
      counts: {
        rows: [
          { type: 'nodes', count: 0 },
          { type: 'pods', count: 89, approximate: true },
        ],
      },
      state: ready,
    });
    expect(view.getSnapshot().answer).toEqual({
      rows: [
        { type: 'nodes', count: 0 },
        { type: 'pods', count: 89, approximate: true },
      ],
    });
    void view.close();
  });
});
