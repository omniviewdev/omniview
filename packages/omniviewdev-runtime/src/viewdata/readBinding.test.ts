import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Value } from '../resource/v2/domain';
import type { ViewDataBatch, ViewDataEvent } from '../resource/v2/host';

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
  Call: { ByName: vi.fn() },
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
import { BINDING_VERSION, type ReadBinding } from './binding';
import { bindingOpenOf } from './open';
import { openView } from './store';
import type { DataState } from './state';

const binding: ReadBinding = {
  source: 'read',
  plugin: 'acme',
  action: 'acme.inspect',
  target: {
    route: { connection: 'c1' },
    reference: {
      address: { provider: 'acme', authority: 'authority', type: 'widgets', scope: [], id: 'w1' },
    },
  },
};
const text = (value: string): Value => ({ kind: 'string', string: value }) as unknown as Value;
const finished = { state: 'finished', mode: 'snapshot', count: { kind: 'unknown' } } as const;
const following = {
  state: 'following',
  mode: 'snapshotAndUpdates',
  count: { kind: 'unknown' },
} as const;
const ready = (freshness: DataState['freshness']): DataState => ({
  phase: 'ready',
  freshness,
  coverage: 'complete',
  asOf: '2026-12-16T09:00:00Z',
  source: { owner: 'actions', key: 'person/abc' },
});
const denial = { code: 'FORBIDDEN', title: '', message: 'Access to this data was refused.' };
const denied: DataState = {
  phase: 'denied',
  freshness: 'stale',
  coverage: 'unknown',
  source: { owner: 'actions', key: 'person/abc' },
  error: { code: 'FORBIDDEN', class: 'denied', message: denial.message },
};
let emit: (event: { data: ViewDataBatch }) => void;
const event = (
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
  mocks.open.mockResolvedValue({
    viewId: 'view',
    mode: 'snapshotAndUpdates',
    pullCursor: 'cursor',
    target: {},
  });
  mocks.sync.mockResolvedValue(undefined);
  mocks.refresh.mockResolvedValue(undefined);
  mocks.visible.mockResolvedValue(undefined);
  mocks.close.mockResolvedValue(undefined);
  mocks.on.mockImplementation((_topic, callback) => {
    emit = callback;
    return mocks.off;
  });
  mocks.onReconnect.mockImplementation(() => mocks.offReconnect);
  vi.stubGlobal('requestAnimationFrame', () => 1);
  vi.stubGlobal('cancelAnimationFrame', vi.fn());
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe('the open of a read binding', () => {
  it('writes the binding with the version of the format, names no target the page holds, and takes the plugin and connection it reads from the binding', () => {
    const open = bindingOpenOf(binding);
    expect(JSON.parse(open.request.binding)).toEqual({ ...binding, binding: BINDING_VERSION });
    expect(open.request.targetId).toBeUndefined();
    expect(open.request.expectedProvider).toBeUndefined();
    expect(open).toMatchObject({ pluginID: 'acme', resourceType: 'widgets', connection: 'c1' });
    expect(
      bindingOpenOf({ source: 'read', plugin: 'acme', action: 'acme.status', target: {} }),
    ).toMatchObject({ pluginID: 'acme', resourceType: '', connection: undefined });
  });
});

describe('the answer of a read binding in the store', () => {
  it.each(['show', 'refresh'])(
    'asks for a new run of a shared, non-following action when %s replaces an expired view',
    async (reason) => {
      vi.useFakeTimers({ toFake: ['performance'] });
      const opened = { viewId: 'view', mode: 'snapshot', pullCursor: 'first', target: {} };
      mocks.open
        .mockResolvedValueOnce(opened)
        .mockResolvedValueOnce({ ...opened, viewId: 'next', pullCursor: 'second' });
      const view = await openView(bindingOpenOf(binding));
      event('one', '1', 'snapshot', { read: { value: text('old') } });
      event('one', '2', 'snapshotEnd', { status: finished, state: ready('stale') });
      await view.visible(false);
      await vi.advanceTimersByTimeAsync(5_000);
      if (reason === 'refresh') {
        mocks.refresh.mockRejectedValueOnce({ code: 'NOT_FOUND', title: '', message: 'Gone.' });
        await view.refresh();
      } else {
        await view.visible(true);
      }
      expect(mocks.refresh.mock.calls).toEqual(
        reason === 'refresh' ? [['view'], ['next']] : [['next']],
      );
      expect(mocks.sync.mock.calls).toEqual([['view'], ['next']]);
      event('two', '1', 'snapshot', { viewId: 'next', read: { value: text('new') } });
      expect(view.getSnapshot().read).toEqual(text('old'));
      event('two', '2', 'snapshotEnd', { viewId: 'next', status: finished, state: ready('stale') });
      expect(view.getSnapshot().read).toEqual(text('new'));
      await view.close();
    },
  );

  it('stages the answer of a snapshot and holds it from the snapshot end, with the state the host told', async () => {
    const view = await openView(bindingOpenOf(binding));
    event('one', '1', 'snapshot', { read: { value: text('first') } });
    expect(view.getSnapshot().read, 'nothing is held until the snapshot ends').toBeUndefined();
    event('one', '2', 'snapshotEnd', { status: following, state: ready('live') });
    expect(view.getSnapshot().read).toEqual(text('first'));
    expect(view.getSnapshot().complete).toBe(true);
    expect(view.getSnapshot().state).toMatchObject({
      phase: 'ready',
      freshness: 'live',
      source: { owner: 'actions' },
    });
    expect(view.getSnapshot().records.size).toBe(0);
    void view.close();
  });

  it('replaces the answer with each that differs, keeps the same object for an equal one, and tells a state alone with a status', async () => {
    const view = await openView(bindingOpenOf(binding));
    event('one', '1', 'snapshot', { read: { value: text('first') } });
    event('one', '2', 'snapshotEnd', { status: following, state: ready('live') });
    const held = view.getSnapshot().read;
    event('one', '3', 'changes', { read: { value: text('second') } });
    expect(view.getSnapshot().read).toEqual(text('second'));
    const second = view.getSnapshot().read;
    event('one', '4', 'changes', { read: { value: text('second') } });
    expect(
      view.getSnapshot().read,
      'an answer that is equal is the same object, so that nothing that reads it renders',
    ).toBe(second);
    expect(second).not.toBe(held);
    event('one', '5', 'status', {
      status: {
        ...following,
        state: 'failed',
        error: {
          code: 'UNAVAILABLE',
          title: '',
          message: 'This data cannot be reached right now.',
        },
      },
      state: {
        phase: 'unavailable',
        freshness: 'stale',
        coverage: 'unknown',
        asOf: '2026-12-16T09:00:00Z',
        source: { owner: 'actions', key: 'person/abc' },
        error: {
          code: 'UNAVAILABLE',
          class: 'offline',
          message: 'This data cannot be reached right now.',
        },
      },
    });
    expect(view.getSnapshot().read, 'a failed run keeps the last answer').toBe(second);
    expect(view.getSnapshot().state).toMatchObject({ phase: 'unavailable', freshness: 'stale' });
    void view.close();
  });

  it.each(['3', '5'])(
    'retires a held answer on denial even if queued changes were dropped before sequence %s',
    async (sequence) => {
      const view = await openView(bindingOpenOf(binding));
      event('one', '1', 'snapshot', { read: { value: text('private') } });
      event('one', '2', 'snapshotEnd', { status: following, state: ready('live') });
      event('one', sequence, 'status', {
        status: {
          ...finished,
          state: 'failed',
          error: { code: 'FORBIDDEN', title: '', message: 'Access to this data was refused.' },
        },
        state: {
          phase: 'denied',
          freshness: 'stale',
          coverage: 'unknown',
          source: { owner: 'actions', key: 'person/abc' },
          error: {
            code: 'FORBIDDEN',
            class: 'denied',
            message: 'Access to this data was refused.',
          },
        },
      });
      expect(view.getSnapshot().read).toBeUndefined();
      expect(view.getSnapshot().state.phase).toBe('denied');
      void view.close();
    },
  );

  it('allows a refused run to recover without a new snapshot and clears a vanished answer', async () => {
    const view = await openView(bindingOpenOf(binding));
    event('one', '1', 'snapshot', { read: { value: text('first') } });
    event('one', '2', 'snapshotEnd', { status: following, state: ready('live') });
    const error = { code: 'PROVIDER_ERROR', title: '', message: 'The read action was refused.' };
    event('one', '3', 'status', {
      status: { ...finished, state: 'failed', error },
      state: {
        ...ready('stale'),
        phase: 'failed',
        coverage: 'unknown',
        error: { ...error, class: 'internal' },
      },
    });
    expect(view.getSnapshot().state.phase).toBe('failed');
    expect(view.getSnapshot().read).toEqual(text('first'));
    event('one', '4', 'changes', { read: { value: text('recovered') } });
    event('one', '5', 'status', { status: following, state: ready('live') });
    expect(view.getSnapshot().read).toEqual(text('recovered'));
    expect(view.getSnapshot().state.phase).toBe('ready');
    event('one', '6', 'status', {
      status: { ...finished, state: 'failed', error: { ...error, code: 'NOT_FOUND' } },
      state: { ...ready('stale'), phase: 'not-found', coverage: 'unknown' },
    });
    expect(view.getSnapshot().read).toBeUndefined();
    expect(view.getSnapshot().state.phase).toBe('not-found');
    void view.close();
  });

  it('holds no answer for a snapshot that has none, and the state says why', async () => {
    const view = await openView(bindingOpenOf(binding));
    event('one', '1', 'snapshot');
    event('one', '2', 'snapshotEnd', {
      status: {
        ...finished,
        state: 'failed',
        error: { code: 'FORBIDDEN', title: '', message: 'Access to this data was refused.' },
      },
      state: {
        phase: 'denied',
        freshness: 'stale',
        coverage: 'unknown',
        source: { owner: 'actions', key: 'person/abc' },
        error: { code: 'FORBIDDEN', class: 'denied', message: 'Access to this data was refused.' },
      },
    });
    expect(view.getSnapshot().read).toBeUndefined();
    expect(view.getSnapshot().state.phase).toBe('denied');
    void view.close();
  });

  it('is retired by a denial that is not the next of its sequence: the answer is gone, the state is denied, and no sync is asked for', async () => {
    const view = await openView(bindingOpenOf(binding));
    event('one', '1', 'snapshot', { read: { value: text('first') } });
    event('one', '2', 'snapshotEnd', { status: following, state: ready('live') });
    const asked = mocks.sync.mock.calls.length;
    // The host drops what it had queued for a reader it refuses, so the denial comes after a gap, and nothing follows it.
    event('one', '9', 'status', {
      status: { ...finished, state: 'failed', error: denial },
      state: denied,
    });
    expect(view.getSnapshot().state.phase).toBe('denied');
    expect(view.getSnapshot().read).toBeUndefined();
    expect(mocks.sync).toHaveBeenCalledTimes(asked);
    void view.close();
  });

  it('is retired by a denial that comes while it awaits a new snapshot: the host has dropped the snapshot it owed', async () => {
    const view = await openView(bindingOpenOf(binding));
    event('one', '1', 'snapshot', { read: { value: text('first') } });
    event('one', '2', 'snapshotEnd', { status: following, state: ready('live') });
    event('one', '0', 'reset', { reset: { reason: 'resync', message: 'resync' } });
    expect(view.getSnapshot().state.phase).toBe('loading');
    event('two', '1', 'status', {
      status: { ...finished, state: 'failed', error: denial },
      state: denied,
    });
    expect(view.getSnapshot().state.phase).toBe('denied');
    expect(view.getSnapshot().read).toBeUndefined();
    void view.close();
  });

  it('keeps the answer it holds while a snapshot is awaited again, and replaces it at the end of the next', async () => {
    const view = await openView(bindingOpenOf(binding));
    event('one', '1', 'snapshot', { read: { value: text('first') } });
    event('one', '2', 'snapshotEnd', { status: finished, state: ready('stale') });
    event('one', '0', 'reset', { reset: { reason: 'resync', message: 'resync' } });
    expect(
      view.getSnapshot().read,
      'the answer stays on screen over a snapshot that is on its way',
    ).toEqual(text('first'));
    expect(view.getSnapshot().state.phase).toBe('loading');
    event('two', '1', 'snapshot', { read: { value: text('again') } });
    event('two', '2', 'snapshotEnd', { status: finished, state: ready('stale') });
    expect(view.getSnapshot().read).toEqual(text('again'));
    void view.close();
  });
});
