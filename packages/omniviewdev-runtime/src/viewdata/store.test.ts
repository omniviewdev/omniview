import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { HostRecord, ViewDataBatch, ViewDataEvent, ViewDataRecord } from '../resource/v2/host';

const mocks = vi.hoisted(() => ({
  on: vi.fn(),
  off: vi.fn(),
  open: vi.fn(),
  sync: vi.fn(),
  call: vi.fn(),
  pull: vi.fn(),
  refresh: vi.fn(),
  visible: vi.fn(),
  close: vi.fn(),
  admit: vi.fn(),
  hold: vi.fn(),
  release: vi.fn(),
  onReconnect: vi.fn(),
  offReconnect: vi.fn(),
}));
vi.mock('@wailsio/runtime', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  Events: { On: mocks.on },
  Call: { ByName: mocks.call },
}));
// The pull is the real call, through the mocked `Call.ByName`: only the calls that the host answers are substituted.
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
  visualStore: { admit: mocks.admit, hold: mocks.hold, release: mocks.release },
}));
import { admittedAuthority } from '../resource/v2/admittedAuthority';
import { openTargetView, targetOpenRequest, type TargetViewRequest } from '../../tests/openTarget';
import { openView, type SourceViewClient } from './store';
import type { OpenRequest } from './client';
import { parseAppError } from '../errors/parseAppError';
import { setFrontendSpanRecorder, type FrontendSpanRecorder } from '../telemetry/frontendSpans';

const request = {
  targetId: 'target',
  target: { provider: 'provider', authority: 'authority' },
  updates: 'ifSupported',
} as TargetViewRequest;
/** What the view asks the host to open, for a plugin and a request: the binding that the request says, the label of its records, and the provider and authority it holds. */
const opens = (plugin = 'plugin', asked: TargetViewRequest = request) => [
  targetOpenRequest(plugin, asked),
  undefined,
];
const status = {
  state: 'following',
  mode: 'snapshotAndUpdates',
  count: { kind: 'exact', value: '1' },
} as const;
const record = (key: string) => ({ key }) as HostRecord;
let emit: (event: { data: ViewDataBatch }) => void;
let reconnect: () => void;
let frame: FrameRequestCallback | undefined;
/** What the host tells the window: one batch, the events of its views in the order they were made. */
const tell = (events: ViewDataEvent[]) => {
  emit({ data: { events } });
};
const event = (
  generation: string,
  sequence: string,
  kind: ViewDataEvent['kind'],
  extra: Partial<ViewDataEvent> = {},
) => {
  tell([{ viewId: 'view', viewGeneration: generation, sequence, kind, ...extra }]);
};

beforeEach(() => {
  vi.clearAllMocks();
  frame = undefined;
  mocks.open.mockResolvedValue({
    viewId: 'view',
    mode: 'snapshotAndUpdates',
    pullCursor: 'cursor',
    target: request.target,
    targetId: request.targetId,
  });
  mocks.sync.mockResolvedValue(undefined);
  // What the host answers a pull is `mocks.pull`, which takes the call's arguments: the views asked for and the cursors presented.
  mocks.call.mockImplementation((method: string, ...args: unknown[]) => {
    if (!method.endsWith('viewdata.Service.Pull'))
      throw new Error(`The view made a call it does not make: ${method}`);
    return mocks.pull(...args);
  });
  mocks.pull.mockReset();
  mocks.pull.mockResolvedValue({});
  mocks.refresh.mockResolvedValue(undefined);
  mocks.visible.mockResolvedValue(undefined);
  mocks.close.mockResolvedValue(undefined);
  mocks.on.mockImplementation((_topic, callback) => {
    emit = callback;
    return mocks.off;
  });
  mocks.onReconnect.mockImplementation((listener) => {
    reconnect = listener;
    return mocks.offReconnect;
  });
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    frame = callback;
    return 1;
  });
  vi.stubGlobal('cancelAnimationFrame', vi.fn());
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});
// The host refuses the label of a target that does not say which provider and authority it was resolved for: whatever a view opens, a reopen after a reconnect included, it opens with both.
afterEach(() => {
  for (const [asked] of mocks.open.mock.calls as Array<[OpenRequest]>) {
    if (asked.targetId !== undefined) {
      expect(asked.expectedProvider, "the provider the label's target was resolved for").toEqual(
        expect.any(String),
      );
      expect(asked.expectedAuthority, "the authority the label's target was resolved for").toEqual(
        expect.any(String),
      );
    }
  }
});

// Fake timers would replace the stubbed requestAnimationFrame; keep the stub.
const useTimers = () =>
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date', 'performance'] });

describe('source view spans', () => {
  afterEach(() => setFrontendSpanRecorder(null));
  it('records the initial snapshot and a sequence-gap resync with record counts', async () => {
    const records: Parameters<FrontendSpanRecorder>[] = [];
    setFrontendSpanRecorder((...args) => records.push(args));
    const view = await openTargetView('plugin', {
      ...request,
      target: { ...request.target, type: 'core::v1::Pod' },
    });
    event('one', '1', 'snapshot', { records: [record('a')] });
    event('one', '2', 'snapshotEnd', { status });
    expect(records[0][1]).toMatchObject({
      mode: 'snapshot',
      reason: 'initial',
      records: 1,
      'omniview.resource.kind': 'other',
      'omniview.outcome': 'success',
    });
    expect(records[0][1]).not.toHaveProperty('plugin_id');
    expect(records[0][1]).not.toHaveProperty('resource_type');
    event('one', '9', 'changes', { upserts: [record('b')] });
    event('two', '1', 'snapshot', { records: [record('a')] });
    event('two', '2', 'snapshotEnd', { status });
    expect(records[1][1]).toMatchObject({
      mode: 'resync',
      reason: 'sequence_gap',
      attempt: 1,
      records: 1,
      'omniview.outcome': 'success',
    });
    view.close();
  });

  it('uses the provider alias for an admission failure without forwarding its native key', async () => {
    const records: Parameters<FrontendSpanRecorder>[] = [];
    const recorder: FrontendSpanRecorder = (...args) => records.push(args);
    recorder.beginSourceView = (id, type) => ({
      traceId: 'a'.repeat(32),
      call: (_, invoke) => invoke(),
      finish: recorder,
      resourceKind: id === 'sample' && type === 'private:collection' ? 'widget' : undefined,
    });
    setFrontendSpanRecorder(recorder);
    const error = { code: 'RESOURCE_LIMIT', title: 'Limit', message: 'private source' };
    mocks.open.mockRejectedValueOnce(error);
    await expect(
      openTargetView('sample', {
        ...request,
        target: { ...request.target, type: 'private:collection' },
      }),
    ).rejects.toBe(error);
    expect(records[0][1]).toMatchObject({
      plugin_id: 'sample',
      'omniview.resource.kind': 'widget',
      'omniview.error.code': 'RESOURCE_LIMIT',
      'error.type': 'unavailable',
      'http.response.status_code': 429,
      'omniview.op.name': 'open',
    });
    expect(JSON.stringify(records)).not.toContain('private');
  });

  it('records a failed open without the error text', async () => {
    const records: Parameters<FrontendSpanRecorder>[] = [];
    setFrontendSpanRecorder((...args) => records.push(args));
    mocks.open.mockRejectedValue({ code: 'UNAVAILABLE', title: 't', message: 'token=abc123' });
    await expect(openTargetView('plugin', request)).rejects.toBeDefined();
    expect(records[0][1]).toMatchObject({
      mode: 'snapshot',
      reason: 'initial',
      'omniview.op.name': 'open',
      'omniview.outcome': 'error',
      'error.type': 'unavailable',
    });
    expect(JSON.stringify(records)).not.toContain('abc123');
  });

  it('counts a failed snapshot once even when Sync resolved and later statuses repeat the failure', async () => {
    const records: Parameters<FrontendSpanRecorder>[] = [];
    const traceId = 'a'.repeat(32);
    const recordSpan: FrontendSpanRecorder = (...args) => records.push(args);
    recordSpan.beginSourceView = () => ({
      traceId,
      call: (_, invoke) => invoke(),
      finish: recordSpan,
    });
    setFrontendSpanRecorder(recordSpan);
    const view = await openTargetView('private-plugin', {
      ...request,
      target: { ...request.target, type: 'customer::v1::PrivateKind' },
    });
    const failure = {
      ...status,
      state: 'failed' as const,
      error: { code: 'SECRET', message: 'private-text', title: '' },
    };
    event('one', '1', 'snapshotEnd', { status: failure });
    expect(view.getSnapshot().state.error?.traceId).toBe(traceId);
    event('one', '2', 'status', { status: { ...failure, degraded: true } });
    expect(records).toHaveLength(1);
    expect(records[0][4]).toBe(true);
    expect(records[0][1]).toMatchObject({
      'omniview.outcome': 'error',
      'omniview.error.code': 'UNKNOWN',
      'error.type': 'unknown',
      'omniview.resource.kind': 'other',
    });
    expect(JSON.stringify(records)).not.toMatch(/private|customer|SECRET/i);
    event('one', '3', 'status', { status });
    event('one', '4', 'status', { status: failure });
    expect(records).toHaveLength(2);
    view.close();
  });

  it.each(['CANCELLED', 'CANCELED', 'canceled'])(
    'retains a terminal %s from a live source as a page error',
    async (code) => {
      const records: Parameters<FrontendSpanRecorder>[] = [];
      setFrontendSpanRecorder((...args) => records.push(args));
      const view = await openTargetView('kubernetes', request);
      event('one', '1', 'snapshotEnd', {
        status: { ...status, state: 'failed', error: { code, message: 'private', title: '' } },
      });
      expect(view.getSnapshot().state).toMatchObject({ phase: 'failed', error: { code } });
      expect(records[0][1]).toMatchObject({
        'omniview.outcome': 'error',
        'omniview.error.code': 'CANCELED',
        'error.type': 'canceled',
      });
      expect(records[0][4]).toBe(true);
      view.close();
    },
  );

  it('waits through a loading snapshot and records a repeated verdict once per explicit refresh', async () => {
    const records: Parameters<FrontendSpanRecorder>[] = [];
    setFrontendSpanRecorder((...args) => records.push(args));
    const view = await openTargetView('sample', {
      ...request,
      target: { ...request.target, type: 'private::v1::Widget' },
    });
    event('one', '1', 'snapshotEnd', { status: { ...status, state: 'snapshotting' } });
    expect(records).toEqual([]);
    const failure = {
      ...status,
      state: 'failed' as const,
      error: { code: 'UNAVAILABLE', message: 'private', title: '' },
    };
    event('one', '2', 'status', { status: failure });
    expect(records[0][1]).toMatchObject({
      'omniview.resource.kind': 'other',
      'omniview.error.code': 'UNAVAILABLE',
    });
    expect(records[0][1]).not.toHaveProperty('plugin_id');
    await view.refresh();
    event('one', '3', 'status', { status: failure });
    event('one', '4', 'status', { status: failure });
    expect(records).toHaveLength(2);
    expect(records[1][1]).toMatchObject({
      'omniview.outcome': 'error',
      'omniview.op.name': 'refresh',
    });
    view.close();
  });

  it('retains a canceled resync that fails a live page', async () => {
    const records: Parameters<FrontendSpanRecorder>[] = [];
    setFrontendSpanRecorder((...args) => records.push(args));
    const view = await openTargetView('plugin', request);
    mocks.sync.mockRejectedValueOnce({ code: 'CANCELLED', title: 'Canceled', message: 'private' });
    event('one', '1', 'snapshot', {});
    event('one', '3', 'snapshotEnd', { status });
    await vi.waitFor(() => expect(view.getSnapshot().state.phase).toBe('failed'));
    expect(records).toHaveLength(1);
    expect(records[0][1]).toMatchObject({
      mode: 'resync',
      'omniview.outcome': 'error',
      'omniview.error.code': 'CANCELED',
    });
    expect(records[0][4]).toBe(true);
    view.close();
  });

  it('emits one terminal failure when the third resync also loses continuity', async () => {
    const records: Parameters<FrontendSpanRecorder>[] = [];
    setFrontendSpanRecorder((...args) => records.push(args));
    const view = await openTargetView('plugin', request);
    for (const generation of ['a', 'b', 'c', 'd']) {
      event(generation, '1', 'snapshot', {});
      event(generation, '3', 'snapshotEnd', { status });
    }
    expect(records).toHaveLength(1);
    expect(records[0][1]).toMatchObject({
      attempt: 3,
      reason: 'exhausted',
      'omniview.error.code': 'SOURCE_SYNC_FAILED',
    });
    view.close();
  });
});

describe('the panel that reads a view', () => {
  const notFound = { code: 'NOT_FOUND', title: 'Not found', message: 'Source view not found.' };

  it('tells the host that the panel is hidden or shown, and asks nothing of it for a panel that never says', async () => {
    const view = await openTargetView('plugin', request);
    expect(mocks.visible).not.toHaveBeenCalled();
    await view.visible(false);
    await view.visible(true);
    expect(mocks.visible.mock.calls).toEqual([
      ['view', false],
      ['view', true],
    ]);
    view.close();
  });

  it('waits for a hide to settle before showing the same view, and sends only the last change', async () => {
    const view = await openTargetView('plugin', request);
    const hide = Promise.withResolvers<void>();
    mocks.visible.mockReturnValueOnce(hide.promise);
    const hiding = view.visible(false);
    const showing = view.visible(true);
    expect(mocks.visible.mock.calls).toEqual([['view', false]]);
    hide.resolve();
    await Promise.all([hiding, showing]);
    expect(mocks.visible.mock.calls).toEqual([
      ['view', false],
      ['view', true],
    ]);

    const next = Promise.withResolvers<void>();
    mocks.visible.mockReturnValueOnce(next.promise);
    const changes = [view.visible(false), view.visible(true), view.visible(false)];
    next.resolve();
    await Promise.all(changes);
    expect(mocks.visible.mock.calls.slice(2)).toEqual([['view', false]]);
    await view.close();
  });

  it.each(['TIMEOUT', 'CONNECTION_ERROR'])(
    'says again that a panel is shown when the call failed with %s',
    async (code) => {
      useTimers();
      const view = await openTargetView('plugin', request);
      mocks.visible.mockRejectedValueOnce({ code, title: '', message: '' });
      const hiding = view.visible(false);
      await vi.advanceTimersByTimeAsync(100);
      await hiding;
      expect(mocks.visible.mock.calls).toEqual([
        ['view', false],
        ['view', false],
      ]);
      await view.close();
    },
  );

  it('retries a transient visibility failure at most three times and cancels a pending retry on close', async () => {
    useTimers();
    const view = await openTargetView('plugin', request);
    const busy = { code: 'UNAVAILABLE', title: 'Unavailable', message: 'The host is busy.' };
    mocks.visible.mockRejectedValueOnce(busy);
    const hiding = view.visible(false);
    await vi.advanceTimersByTimeAsync(1_000);
    await hiding;
    expect(mocks.visible.mock.calls).toEqual([
      ['view', false],
      ['view', false],
    ]);

    mocks.visible.mockClear().mockRejectedValue(busy);
    const showing = view.visible(true);
    await vi.advanceTimersByTimeAsync(10_000);
    await showing;
    expect(mocks.visible.mock.calls).toEqual(Array(4).fill(['view', true]));
    mocks.visible.mockClear();
    const last = view.visible(false);
    await vi.advanceTimersByTimeAsync(0);
    await view.close();
    await vi.advanceTimersByTimeAsync(10_000);
    await last;
    expect(mocks.visible).toHaveBeenCalledExactlyOnceWith('view', false);
  });

  it('sends changes during recovery only to the replacement and ignores a late reply from the previous view', async () => {
    useTimers();
    const view = await openTargetView('plugin', request);
    const hide = Promise.withResolvers<void>();
    mocks.visible.mockReturnValueOnce(hide.promise);
    const hiding = view.visible(false);
    const sync = Promise.withResolvers<void>();
    mocks.sync.mockReturnValueOnce(sync.promise);
    mocks.open.mockResolvedValueOnce({
      viewId: 'next',
      mode: 'snapshotAndUpdates',
      pullCursor: 'cursor-2',
      target: request.target,
    });
    reconnect();
    await vi.advanceTimersByTimeAsync(0);
    const showing = view.visible(true);
    sync.resolve();
    hide.reject(notFound);
    await Promise.all([hiding, showing]);
    await vi.advanceTimersByTimeAsync(0);
    expect(mocks.open).toHaveBeenCalledTimes(2);
    expect(mocks.visible.mock.calls).toEqual([['view', false]]);
    await view.close();
  });

  it('opens another view, and keeps the rows it holds as stale until its snapshot arrives, when the host closed the view of a panel that stayed hidden', async () => {
    const view = await openTargetView('plugin', request);
    event('one', '1', 'snapshot', { records: [record('a')] });
    event('one', '2', 'snapshotEnd', { status });
    await view.visible(false);
    mocks.visible.mockRejectedValueOnce(notFound);
    mocks.open.mockResolvedValueOnce({
      viewId: 'new-view',
      mode: 'snapshotAndUpdates',
      pullCursor: 'new-cursor',
      target: request.target,
    });

    await view.visible(true);
    expect(mocks.open).toHaveBeenCalledTimes(2);
    expect(mocks.sync.mock.calls).toEqual([['view'], ['new-view']]);
    expect(
      [...view.getSnapshot().records.keys()],
      'the rows that the panel held are shown at once',
    ).toEqual(['a']);
    expect(view.getSnapshot().state).toMatchObject({ phase: 'loading', freshness: 'stale' });

    event('two', '1', 'snapshot', { viewId: 'new-view', records: [record('b')] });
    event('two', '2', 'snapshotEnd', { viewId: 'new-view', status });
    expect(
      [...view.getSnapshot().records.keys()],
      "and the host's current snapshot replaces them",
    ).toEqual(['b']);
    view.close();
  });

  it('uses the monotonic pause boundary to reopen on show without waiting for a visibility round trip', async () => {
    useTimers();
    const view = await openTargetView('plugin', request);
    await view.visible(false);
    vi.setSystemTime(Date.now() + 60_000);
    await vi.advanceTimersByTimeAsync(4_999);
    await view.visible(true);
    expect(mocks.open).toHaveBeenCalledTimes(1);
    await view.visible(false);
    await vi.advanceTimersByTimeAsync(5_000);
    expect(mocks.open).toHaveBeenCalledTimes(1);
    expect(vi.getTimerCount()).toBe(0);
    await view.visible(true);
    expect(mocks.visible.mock.calls).toEqual([
      ['view', false],
      ['view', true],
      ['view', false],
    ]);
    expect(mocks.open).toHaveBeenCalledTimes(2);
    expect(view.getSnapshot().status?.state).toBe('snapshotting');
    await view.close();
  });

  it.each(['FORBIDDEN', 'INTERNAL'])(
    'does not reopen a failed view (%s) automatically, even after another pause or reconnect',
    async (code) => {
      useTimers();
      const view = await openTargetView('plugin', request);
      event('old', '1', 'snapshot', { records: [record('protected')] });
      event('old', '2', 'snapshotEnd', { status });
      await view.visible(false);
      mocks.visible.mockRejectedValueOnce(notFound);
      mocks.open.mockRejectedValueOnce({ code, title: 'Refused', message: 'Unavailable.' });
      await view.visible(true);
      expect(view.getSnapshot().records.size).toBe(0);
      expect(view.getSnapshot().state.phase).toBe(code === 'FORBIDDEN' ? 'denied' : 'failed');
      reconnect();
      await view.visible(false);
      await vi.advanceTimersByTimeAsync(10_000);
      await view.visible(true);
      await vi.advanceTimersByTimeAsync(10_000);
      expect(mocks.open, 'one initial open and one failed replacement').toHaveBeenCalledTimes(2);
      await view.refresh();
      expect(mocks.open, 'only explicit refresh starts a new attempt').toHaveBeenCalledTimes(3);
      await view.close();
    },
  );

  it('does not automatically reopen a host-reported failure when a hidden panel returns', async () => {
    useTimers();
    const view = await openTargetView('plugin', request);
    event('one', '1', 'snapshotEnd', {
      status: {
        ...status,
        state: 'failed',
        error: { code: 'PROVIDER_ERROR', title: '', message: 'Failed.' },
      },
    });
    await view.visible(false);
    await vi.advanceTimersByTimeAsync(5_000);
    await view.visible(true);
    reconnect();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(mocks.open).toHaveBeenCalledTimes(1);
    expect(view.getSnapshot().status?.state).toBe('failed');
    await view.close();
  });

  it('retires a hidden view on reconnect and waits for a reader before replacing it', async () => {
    useTimers();
    const view = await openTargetView('plugin', request);
    event('old', '1', 'snapshot', { records: [record('old')] });
    event('old', '2', 'snapshotEnd', { status });
    await view.visible(false);
    mocks.open.mockResolvedValueOnce({
      viewId: 'new-view',
      mode: 'snapshotAndUpdates',
      pullCursor: 'new-cursor',
      target: request.target,
    });

    reconnect();
    await vi.advanceTimersByTimeAsync(6_000);
    expect(mocks.close.mock.calls).toEqual([['view']]);
    expect(mocks.open).toHaveBeenCalledTimes(1);
    expect(view.getSnapshot().readableGeneration).toBeUndefined();
    expect([...view.getSnapshot().records.keys()]).toEqual(['old']);
    await view.visible(true);
    expect(mocks.sync.mock.calls).toEqual([['view'], ['new-view']]);
    await view.close();
  });

  it('stops retrying a full host when the last reader leaves during backoff', async () => {
    useTimers();
    const view = await openTargetView('plugin', request);
    mocks.open.mockRejectedValueOnce({
      code: 'RESOURCE_LIMIT',
      class: 'busy',
      title: '',
      message: 'Busy',
    });
    reconnect();
    await vi.advanceTimersByTimeAsync(0);
    await view.visible(false);
    await vi.advanceTimersByTimeAsync(4_000);
    expect(mocks.open).toHaveBeenCalledTimes(2);
    await view.visible(true);
    expect(mocks.open).toHaveBeenCalledTimes(3);
    await view.close();
  });

  it('does not open a replacement while the panel is hidden, even if the host has lost the view', async () => {
    const view = await openTargetView('plugin', request);
    mocks.visible.mockRejectedValueOnce(notFound);
    await expect(view.visible(false)).resolves.toBeUndefined();
    expect(mocks.open, 'only a panel that is shown asks for another view').toHaveBeenCalledTimes(1);
    view.close();
  });
});

describe('source views', () => {
  it('attaches before sync and atomically swaps staged snapshots', async () => {
    const view = await openTargetView('plugin', request);
    expect(mocks.on.mock.invocationCallOrder[0]).toBeLessThan(
      mocks.sync.mock.invocationCallOrder[0],
    );
    const listener = vi.fn();
    view.subscribe(listener);
    event('one', '1', 'snapshot', { records: [record('a')] });
    expect(view.getSnapshot().records.size).toBe(0);
    event('one', '2', 'snapshotEnd', { status });
    expect([...view.getSnapshot().records.keys()]).toEqual(['a']);
    expect(view.getSnapshot().complete).toBe(true);
    event('one', '3', 'changes', {
      upserts: [record('b')],
      removes: [{ key: 'a', addressKey: 'a' }],
    });
    expect([...view.getSnapshot().records.keys()]).toEqual(['b']);
    expect(view.getSnapshot().event?.kind).toBe('changes');
    expect(listener).not.toHaveBeenCalled();
    await Promise.resolve();
    expect(listener).toHaveBeenCalledTimes(1);
    expect(frame).toBeUndefined();
    event('one', '4', 'changes', { upserts: [record('c')] });
    await Promise.resolve();
    expect(listener).toHaveBeenCalledTimes(1);
    frame?.(0);
    expect(listener).toHaveBeenCalledTimes(2);
    view.close();
  });

  it("carries the host's mark that the window is over its budget on the view's status, and drops it when the host says it is not", async () => {
    const view = await openTargetView('plugin', request);
    event('one', '1', 'snapshot', { records: [record('a')] });
    event('one', '2', 'snapshotEnd', { status });
    expect(view.getSnapshot().status?.degraded).toBeUndefined();
    event('one', '3', 'status', { status: { ...status, degraded: true } });
    expect(view.getSnapshot().status?.degraded).toBe(true);
    expect([...view.getSnapshot().records.keys()]).toEqual(['a']);
    event('one', '4', 'status', { status });
    expect(view.getSnapshot().status?.degraded).toBeUndefined();
    view.close();
  });

  it('publishes complete selected bodies with format-only metadata and the original optimistic revision', async () => {
    const selected: HostRecord = {
      key: 'host-key',
      addressKey: 'host-address',
      targetId: 'host-target',
      route: { connection: 'route' },
      record: {
        reference: {
          address: {
            provider: 'provider',
            authority: 'authority',
            type: 'opaque/type',
            scope: [],
            id: 'selected',
          },
          incarnation: 'native-instance',
        },
        representation: { id: 'native', revision: 'format-1' },
        body: { offscreen: 'full-selected-field', wide: '18446744073709551615', zero: -0 },
        bodyKinds: { wide: 'uint64', zero: 'double' },
        coverage: { kind: 'complete', paths: [] },
        sourceRevision: 'native-optimistic-7',
      },
    };
    const view = await openTargetView('plugin', request);
    event('one', '1', 'snapshot', { records: [selected] });
    expect(view.getSnapshot().complete).toBe(false);
    expect(view.getSnapshot().records.size).toBe(0);
    event('one', '2', 'snapshotEnd', { status });
    const published = view.getSnapshot().records.get(selected.key);
    expect(published?.record).toBe(selected.record);
    expect(published?.record.body).toEqual(selected.record.body);
    expect(published?.record.sourceRevision).toBe('native-optimistic-7');
    expect(Object.keys(published!.record.representation)).toEqual(['id', 'revision']);
    expect(view.getSnapshot().complete).toBe(true);
    view.close();
  });

  describe('what the records of a view share', () => {
    const wire = (key: string, extra: Partial<ViewDataRecord> = {}) =>
      ({
        key,
        addressKey: `address-${key}`,
        record: {
          reference: {
            address: {
              provider: 'provider',
              authority: 'authority',
              type: 't',
              scope: [],
              id: key,
            },
          },
        },
        ...extra,
      }) as ViewDataRecord;
    const openedFor = (connection: string, targetId: string) => ({
      viewId: 'view',
      mode: 'snapshotAndUpdates',
      pullCursor: 'cursor',
      target: { ...request.target, route: { connection } },
      targetId,
    });

    it('notes the authority the host admits a route under, also when it binds the view again under another', async () => {
      mocks.open.mockResolvedValueOnce(openedFor('east', 'label-1'));
      await openTargetView('plugin', {
        ...request,
        target: { ...request.target, type: 'Widget', route: { connection: 'east' } },
      });
      expect(admittedAuthority('plugin', 'east', 'provider', 'Widget')).toBe('authority');
      event('one', '1', 'reset', {
        route: { connection: 'east' },
        targetId: 'label-2',
        reset: {
          reason: 'sourceReset',
          message: 'Source binding changed.',
          provider: 'provider',
          authority: 'another',
          mode: 'snapshotAndUpdates',
        },
      });
      expect(admittedAuthority('plugin', 'east', 'provider', 'Widget')).toBe('another');
    });

    it('gives each record the route and the target label of its view, which the host tells once and no record carries', async () => {
      mocks.open.mockResolvedValueOnce(openedFor('west', 'label-1'));
      const view = await openTargetView('plugin', request);
      event('one', '1', 'snapshot', { records: [wire('a')] });
      event('one', '2', 'snapshotEnd', { status });
      event('one', '3', 'changes', { upserts: [wire('b')] });
      const { records } = view.getSnapshot();
      for (const key of ['a', 'b']) {
        expect(records.get(key)?.targetId).toBe('label-1');
        expect(records.get(key)?.route).toEqual({ connection: 'west' });
      }
      // One object for the whole view: the route is not copied for each record.
      expect(records.get('a')?.route).toBe(records.get('b')?.route);
      view.close();
    });

    it.each([{ route: { connection: 'east' } }, { targetId: 'label-2' }])(
      'resyncs a conflicting snapshot boundary without relabelling held records: %j',
      async (mismatch) => {
        mocks.open.mockResolvedValueOnce(openedFor('west', 'label-1'));
        const view = await openTargetView('plugin', request);
        event('one', '1', 'snapshot', { records: [wire('a')] });
        event('one', '2', 'snapshotEnd', { status });
        const held = view.getSnapshot().records.get('a');
        event('one', '3', 'reset', { reset: { reason: 'resync', message: '' } });
        event('two', '1', 'snapshot', { records: [wire('a'), wire('b')] });
        event('two', '2', 'snapshotEnd', {
          status,
          route: { connection: 'west' },
          targetId: 'label-1',
          ...mismatch,
        });
        expect(mocks.sync.mock.calls).toEqual([['view'], ['view']]);
        expect(held).toMatchObject({ route: { connection: 'west' }, targetId: 'label-1' });
        expect(view.getSnapshot().records.has('b')).toBe(false);
        expect(view.getSnapshot().readableGeneration).toBeUndefined();
        event('three', '1', 'snapshot', { records: [wire('c')] });
        event('three', '2', 'snapshotEnd', {
          status,
          route: { connection: 'west' },
          targetId: 'label-1',
        });
        expect(view.getSnapshot().readableGeneration).toBe('three');
        view.close();
      },
    );

    it('retains acquisition evidence with the resource record a projected action sees', async () => {
      const view = await openTargetView('plugin', request);
      const row = wire('a');
      row.record.coverage = { kind: 'partial', paths: [], reason: 'Source uncertainty.' };
      event('one', '1', 'snapshot', { records: [{ ...row, projectedFrom: 'unknown' }] });
      event('one', '2', 'snapshotEnd', { status });
      expect(view.getSnapshot().records.get('a')?.record.coverage).toEqual({
        kind: 'partial',
        paths: [],
        reason: 'Source uncertainty.',
        projectedFrom: 'unknown',
      });
      event('one', '3', 'changes', {
        upserts: [
          {
            ...row,
            projectedFrom: 'complete',
            record: { ...row.record, coverage: { kind: 'partial', paths: [] } },
          },
        ],
      });
      expect(view.getSnapshot().records.get('a')?.record.coverage).toEqual({
        kind: 'partial',
        paths: [],
        projectedFrom: 'complete',
      });
      view.close();
    });

    it('says in a record that the view cut which fields its reader named, so that a missing one is one the object lacks', async () => {
      const view = await openView({
        request: {
          binding: '{}',
          projection: JSON.stringify({ fields: ['/spec/paused'], displayName: true }),
        },
        pluginID: 'plugin',
        resourceType: 'pods',
      });
      event('one', '1', 'snapshot', {
        records: [{ ...wire('a'), projectedFrom: 'complete' }, wire('b')],
      });
      event('one', '2', 'snapshotEnd', { status });
      expect(view.getSnapshot().records.get('a')?.record.coverage).toMatchObject({
        projectedFrom: 'complete',
        fields: ['/spec/paused'],
      });
      expect(view.getSnapshot().records.get('b')?.record.coverage).toBeUndefined();
      view.close();
    });

    it('hands a page the display name and the facts of a record as the host told them', async () => {
      const view = await openTargetView('plugin', request);
      const facts = { tier: 'gold', tags: ['x', 'y'], ready: true };
      event('one', '1', 'snapshot', { records: [wire('a', { displayName: 'Alpha', facts })] });
      event('one', '2', 'snapshotEnd', { status });
      event('one', '3', 'changes', { upserts: [wire('b')] });
      const { records } = view.getSnapshot();
      expect(records.get('a')?.displayName).toBe('Alpha');
      expect(records.get('a')?.facts).toEqual(facts);
      expect(records.get('b')?.displayName).toBeUndefined();
      expect(records.get('b')?.facts).toBeUndefined();
      view.close();
    });
  });

  it("hands each record's visuals to the window's store before the view tells its readers, and only when they changed", async () => {
    const visuals = { self: { id: 7, icon: 'layers' } };
    const pod = (key: string, phase: string, withVisuals = true): HostRecord => ({
      key,
      addressKey: `address-${key}`,
      targetId: 'target',
      route: { connection: 'route' },
      record: {
        reference: { address: { provider: 'p', authority: 'a', type: 't', scope: [], id: key } },
        representation: { id: 'native', revision: '1' },
        body: { phase: phase },
        coverage: { kind: 'complete', paths: [] },
      },
      ...(withVisuals ? { visuals: { self: { ...visuals.self } } } : {}),
    });
    const view = await openTargetView('plugin', request);
    const listener = vi.fn();
    view.subscribe(listener);
    event('one', '1', 'snapshot', { records: [pod('a', 'Running'), pod('b', 'Running', false)] });
    event('one', '2', 'snapshotEnd', { status });
    expect(mocks.admit.mock.calls).toEqual([
      ['address-a', visuals],
      ['address-b', undefined],
    ]);
    expect(mocks.hold.mock.calls).toEqual([['address-a'], ['address-b']]);
    expect(listener).not.toHaveBeenCalled();

    // A status-only change shares the record's unchanged visuals: nothing reaches the store.
    mocks.admit.mockClear();
    const held = view.getSnapshot().records.get('a');
    event('one', '3', 'changes', { upserts: [pod('a', 'Pending')] });
    expect(view.getSnapshot().records.get('a')).not.toBe(held);
    expect(view.getSnapshot().records.get('a')?.visuals).toBe(held?.visuals);
    expect(mocks.admit).not.toHaveBeenCalled();

    event('one', '4', 'changes', {
      upserts: [pod('a', 'Pending', false)],
      removes: [{ key: 'b', addressKey: 'address-b' }],
    });
    expect(mocks.admit.mock.calls).toEqual([['address-a', undefined]]);
    expect(mocks.release.mock.calls).toEqual([['address-b']]);

    // A refresh hands nothing over; a close lets go of what the view still lists, so the store keeps only what something shows.
    mocks.admit.mockClear();
    mocks.release.mockClear();
    await view.refresh();
    expect(mocks.release).not.toHaveBeenCalled();
    view.close();
    expect(mocks.admit).not.toHaveBeenCalled();
    expect(mocks.release.mock.calls).toEqual([['address-a']]);
  });

  it('issues one resync per gap and caps repeated failed generations', async () => {
    vi.useFakeTimers();
    const view = await openTargetView('plugin', request);
    event('one', '1', 'snapshot', { records: [record('protected')] });
    event('one', '2', 'snapshotEnd', { status });
    event('one', '4', 'changes');
    event('one', '5', 'changes');
    event('other', '2', 'changes');
    event('other', '3', 'status', { status });
    expect(mocks.sync).toHaveBeenCalledTimes(2);
    expect(view.getSnapshot().status?.state).toBe('following');
    expect(view.getSnapshot().readableGeneration).toBeUndefined();
    event('two', '1', 'snapshot', { records: [record('protected')] });
    event('two', '2', 'snapshotEnd', { status });
    event('two', '4', 'changes');
    event('three', '1', 'snapshot', { records: [record('protected')] });
    event('three', '2', 'snapshotEnd', { status });
    event('three', '4', 'changes');
    expect(mocks.sync).toHaveBeenCalledTimes(4);
    event('four', '1', 'snapshot', { records: [record('protected')] });
    event('four', '2', 'snapshotEnd', { status });
    expect([...view.getSnapshot().records.keys()]).toEqual(['protected']);
    event('four', '4', 'changes');
    expect(mocks.sync).toHaveBeenCalledTimes(4);
    expect(view.getSnapshot().status?.state).toBe('failed');
    expect(view.getSnapshot().status?.error?.message).toContain('contiguous');
    expect(view.getSnapshot().status?.count).toEqual({ kind: 'unknown' });
    expect(view.getSnapshot().records.size).toBe(0);
    view.close();
  });

  it('discards a partial replacement when its pending sync rejects', async () => {
    const view = await openTargetView('plugin', request);
    const sync = Promise.withResolvers<void>();
    mocks.sync.mockReturnValueOnce(sync.promise);
    event('old', '1', 'snapshot', { records: [record('old')] });
    event('old', '2', 'snapshotEnd', { status });
    event('old', '4', 'changes');
    event('partial', '1', 'snapshot', { records: [record('abandoned')], memberRevisions: ['2'] });
    sync.reject(new Error('Sync command failed'));
    await Promise.resolve();

    expect(view.getSnapshot().status?.state).toBe('failed');
    expect(view.getSnapshot().records.size).toBe(0);
    expect(view.getSnapshot().readableGeneration).toBeUndefined();

    // Refresh re-enables event delivery before the native reset arrives.
    await view.refresh();
    event('partial', '2', 'snapshotEnd', { status });
    expect(view.getSnapshot().records.size).toBe(0);
    expect(view.getSnapshot().readableGeneration).toBeUndefined();

    event('partial', '3', 'reset', {
      reset: { reason: 'sourceReset', message: 'Source refreshed' },
    });
    event('fresh', '1', 'snapshot', { records: [record('fresh')] });
    event('fresh', '2', 'snapshotEnd', { status });
    expect([...view.getSnapshot().records.keys()]).toEqual(['fresh']);
    expect(view.getSnapshot().readableGeneration).toBe('fresh');
    view.close();
  });

  it('lets go of the visuals of every record, listed or staged, once a failure leaves the view listing none', async () => {
    const listed = (key: string) => ({ key, addressKey: `address-${key}` }) as HostRecord;
    const view = await openTargetView('plugin', request);
    const sync = Promise.withResolvers<void>();
    mocks.sync.mockReturnValueOnce(sync.promise);
    event('old', '1', 'snapshot', { records: [listed('old')] });
    event('old', '2', 'snapshotEnd', { status });
    event('old', '4', 'changes');
    event('partial', '1', 'snapshot', { records: [listed('abandoned')] });
    expect(mocks.hold.mock.calls).toEqual([['address-old'], ['address-abandoned']]);
    sync.reject(new Error('Sync command failed'));
    await Promise.resolve();

    expect(view.getSnapshot().records.size).toBe(0);
    expect(mocks.release.mock.calls).toEqual([['address-old'], ['address-abandoned']]);
    view.close();
    expect(mocks.release).toHaveBeenCalledTimes(2);
  });

  it('ignores a late sync error after the replacement boundary was accepted', async () => {
    const view = await openTargetView('plugin', request);
    const lateSync = Promise.withResolvers<void>();
    mocks.sync.mockReturnValueOnce(lateSync.promise);
    event('old', '1', 'snapshotEnd', { status });
    event('old', '3', 'changes');
    event('new', '1', 'snapshot', { records: [record('new')] });
    event('new', '2', 'snapshotEnd', { status });
    lateSync.reject(new Error('Late sync failure'));
    await Promise.resolve();

    expect([...view.getSnapshot().records.keys()]).toEqual(['new']);
    expect(view.getSnapshot().readableGeneration).toBe('new');
    view.close();
  });

  it('ignores the triggering unknown generation until a fresh generation arrives', async () => {
    const view = await openTargetView('plugin', request);
    event('one', '1', 'snapshotEnd', { status });
    event('stray', '1', 'snapshot', { records: [record('stray')] });
    expect(mocks.sync).toHaveBeenCalledTimes(2);
    event('stray', '1', 'snapshotEnd', { status });
    event('one', '2', 'changes', { upserts: [record('old')] });
    expect(mocks.sync).toHaveBeenCalledTimes(2);
    expect(view.getSnapshot().viewGeneration).toBe('one');
    event('two', '1', 'snapshotEnd', { status });
    expect(view.getSnapshot().viewGeneration).toBe('two');
    view.close();
  });

  it('retains current records through reset until the next generation ends', async () => {
    const view = await openTargetView('plugin', request);
    event('one', '1', 'snapshot', { records: [record('old')] });
    event('one', '2', 'snapshotEnd', { status });
    event('one', '5', 'reset', { reset: { reason: 'overflow', message: 'overflow' } });
    expect(view.getSnapshot().event?.kind).toBe('reset');
    expect(view.getSnapshot().readableGeneration).toBeUndefined();
    event('two', '1', 'snapshot', { records: [record('new')] });
    expect([...view.getSnapshot().records.keys()]).toEqual(['old']);
    event('two', '2', 'snapshotEnd', { status });
    expect([...view.getSnapshot().records.keys()]).toEqual(['new']);
    expect(view.getSnapshot().viewGeneration).toBe('two');
    view.close();
  });

  it('does not authorize a retained replay after an outage until a healthy snapshot ends', async () => {
    const view = await openTargetView('plugin', request);
    event('initial', '1', 'snapshot', { records: [record('retained')] });
    event('initial', '2', 'snapshotEnd', { status });
    expect(view.getSnapshot().readableGeneration).toBe('initial');

    const unavailable = {
      ...status,
      state: 'failed' as const,
      error: { code: 'UNAVAILABLE', title: '', message: 'Source unavailable' },
    };
    event('initial', '3', 'status', { status: unavailable });
    expect(view.getSnapshot().readableGeneration).toBeUndefined();
    event('initial', '4', 'reset', { reset: { reason: 'sourceReset', message: 'Retry' } });
    event('replay', '1', 'snapshot', { records: [record('retained')] });
    expect(view.getSnapshot().viewGeneration).toBe('initial');
    event('replay', '2', 'snapshotEnd', { status: unavailable });
    event('replay', '3', 'status', { status: { ...status, state: 'snapshotting' } });
    event('replay', '4', 'status', { status });
    const replay = view.getSnapshot();
    expect(replay.status?.state).toBe('following');
    expect(replay.viewGeneration).toBe('replay');
    expect([...replay.records.keys()]).toEqual(['retained']);
    expect(replay.readableGeneration).toBeUndefined();
    event('replay', '5', 'changes', { upserts: [record('patch-without-boundary')] });
    expect(view.getSnapshot().readableGeneration).toBeUndefined();

    event('replay', '6', 'reset', { reset: { reason: 'resync', message: 'New snapshot' } });
    event('fresh', '1', 'snapshot', { records: [record('fresh')] });
    expect(view.getSnapshot().readableGeneration).toBeUndefined();
    event('fresh', '2', 'snapshotEnd', { status });
    const fresh = view.getSnapshot();
    expect(fresh.readableGeneration).toBe('fresh');
    expect([...fresh.records.keys()]).toEqual(['fresh']);
    event('fresh', '3', 'changes', { upserts: [record('healthy-delta')] });
    expect(view.getSnapshot().readableGeneration).toBe('fresh');
    expect([...view.getSnapshot().records.keys()]).toEqual(['fresh', 'healthy-delta']);
    view.close();
  });

  it('delivers access retirement before a later recovery can replace the snapshot', async () => {
    useTimers();
    const view = await openTargetView('plugin', request);
    const seen: string[][] = [];
    view.subscribe(() => {
      seen.push([...view.getSnapshot().records.keys()]);
    });
    event('initial', '1', 'snapshot', { records: [record('protected')] });
    event('initial', '2', 'snapshotEnd', { status });
    await Promise.resolve();

    event('initial', '3', 'reset', { reset: { reason: 'sourceReset', message: 'Source reset' } });
    event('denied', '1', 'snapshotEnd', {
      status: {
        ...status,
        state: 'failed',
        count: { kind: 'unknown' },
        error: { code: 'GRANT_DENIED', title: '', message: 'Source session failed.' },
      },
    });
    event('denied', '2', 'status', { status });
    const retired = view.getSnapshot();
    expect(retired.records.size).toBe(0);
    expect(retired.status?.count).toEqual({ kind: 'unknown' });
    expect(retired.readableGeneration).toBeUndefined();

    event('denied', '3', 'reset', { reset: { reason: 'sourceReset', message: 'Source reset' } });
    event('fresh', '1', 'snapshot', { records: [record('fresh')] });
    event('fresh', '2', 'snapshotEnd', { status });
    expect(seen).toEqual([['protected'], []]);
    expect([...view.getSnapshot().records.keys()]).toEqual(['fresh']);
    expect(view.getSnapshot().readableGeneration).toBe('fresh');
    view.close();
  });

  it('certifies a healthy finite empty snapshot, not a status-only empty set', async () => {
    mocks.open.mockResolvedValueOnce({
      viewId: 'view',
      mode: 'snapshot',
      pullCursor: 'cursor',
      target: request.target,
    });
    const view = await openTargetView('plugin', request);
    const finished = {
      state: 'finished',
      mode: 'snapshot',
      count: { kind: 'exact', value: '0' },
    } as const;
    event('finite', '1', 'status', { status: finished });
    expect(view.getSnapshot().readableGeneration).toBeUndefined();
    event('finite', '1', 'snapshotEnd', { status: finished });
    expect(view.getSnapshot().readableGeneration).toBe('finite');
    expect(view.getSnapshot().records.size).toBe(0);
    view.close();
  });

  describe('record identity', () => {
    // The record's content is its address key; `record` above carries a key only. The route and the target label of a record are its view's.
    const versioned = (key: string, version: number) =>
      ({ key, addressKey: `version-${version}` }) as HostRecord;
    const versionOf = (value: HostRecord | undefined) => value?.addressKey;

    it('keeps every unchanged record and never modifies a map a reader holds', async () => {
      const view = await openTargetView('plugin', request);
      event('one', '1', 'snapshot', {
        records: [versioned('a', 1), versioned('b', 1), versioned('c', 1)],
      });
      event('one', '2', 'snapshotEnd', { status });
      const first = view.getSnapshot();
      const a = first.records.get('a'),
        c = first.records.get('c');
      // A delete in the middle must not disturb the records that follow it.
      event('one', '3', 'changes', { removes: [{ key: 'b', addressKey: 'b' }] });
      const second = view.getSnapshot();
      expect([...first.records.keys()]).toEqual(['a', 'b', 'c']);
      expect([...second.records.keys()]).toEqual(['a', 'c']);
      expect(second.records.get('a')).toBe(a);
      expect(second.records.get('c')).toBe(c);
      // The same content in a new object, and the removal of nothing, change no record. The event still counts.
      event('one', '4', 'changes', {
        upserts: [versioned('a', 1)],
        removes: [{ key: 'missing', addressKey: 'missing' }],
      });
      const third = view.getSnapshot();
      expect(third.records).toBe(second.records);
      expect(third.records.get('a')).toBe(a);
      expect(third.event).toEqual({ kind: 'changes', revision: second.event!.revision + 1 });
      // A real change replaces only the record that changed.
      event('one', '5', 'changes', { upserts: [versioned('a', 2)] });
      const fourth = view.getSnapshot();
      expect(fourth.records).not.toBe(third.records);
      expect(versionOf(fourth.records.get('a'))).toBe('version-2');
      expect(fourth.records.get('c')).toBe(c);
      expect(third.records.get('a')).toBe(a);
      view.close();
    });

    it('applies the patches of one frame once and keeps the maps readers already received', async () => {
      const view = await openTargetView('plugin', request);
      const listener = vi.fn();
      view.subscribe(listener);
      event('one', '1', 'snapshotEnd', { status });
      const before = view.getSnapshot();
      event('one', '2', 'changes', { upserts: [versioned('a', 1)] });
      event('one', '3', 'changes', {
        upserts: [versioned('b', 1)],
        removes: [{ key: 'a', addressKey: 'a' }],
      });
      event('one', '4', 'changes', { upserts: [versioned('a', 2)] });
      frame?.(0);
      expect(listener).toHaveBeenCalledTimes(1);
      const after = view.getSnapshot();
      expect(before.records.size).toBe(0);
      // A record deleted and recreated within one frame is a new entry at the end, as it is across frames.
      expect([...after.records].map(([key, value]) => [key, versionOf(value)])).toEqual([
        ['b', 'version-1'],
        ['a', 'version-2'],
      ]);
      expect(after.event?.revision).toBe(4);
      const read = after.records;
      event('one', '5', 'changes', { upserts: [versioned('c', 1)] });
      expect(read.size).toBe(2);
      expect(view.getSnapshot().records.size).toBe(3);
      view.close();
    });

    it('keeps the objects of records a new generation repeats unchanged, by key rather than by position', async () => {
      const view = await openTargetView('plugin', request);
      event('one', '1', 'snapshot', {
        records: [versioned('a', 1), versioned('b', 1), versioned('c', 1)],
      });
      event('one', '2', 'snapshotEnd', { status });
      const [a, b, c] = view.getSnapshot().records.values();
      event('one', '3', 'reset', { reset: { reason: 'resync', message: 'resync' } });
      event('two', '1', 'snapshot', {
        records: [versioned('c', 1), versioned('a', 1), versioned('b', 2)],
      });
      event('two', '2', 'snapshotEnd', { status });
      const { records, viewGeneration } = view.getSnapshot();
      expect(viewGeneration).toBe('two');
      expect([...records.keys()]).toEqual(['c', 'a', 'b']);
      expect(records.get('a')).toBe(a);
      expect(records.get('c')).toBe(c);
      expect(records.get('b')).not.toBe(b);
      expect(versionOf(records.get('b'))).toBe('version-2');
      view.close();
    });

    it('publishes a status event only when it changes the status', async () => {
      useTimers();
      const view = await openTargetView('plugin', request);
      const listener = vi.fn();
      view.subscribe(listener);
      event('one', '1', 'snapshotEnd', { status });
      frame?.(0);
      expect(listener).toHaveBeenCalledTimes(1);
      const held = view.getSnapshot().status;
      frame = undefined;
      event('one', '2', 'status', { status: { ...status, count: { ...status.count } } });
      expect(frame).toBeUndefined();
      expect(view.getSnapshot().status).toBe(held);
      event('one', '3', 'status', { status: { ...status, state: 'finished' } });
      expect(frame).toBeDefined();
      expect(view.getSnapshot().status?.state).toBe('finished');
      view.close();
    });
  });

  it('refreshes and closes once, cancelling delivery and detaching events', async () => {
    const view = await openTargetView('plugin', request);
    const listener = vi.fn();
    const unsubscribe = view.subscribe(listener);
    unsubscribe();
    await view.refresh();
    expect(mocks.refresh).toHaveBeenCalledWith('view');
    event('one', '1', 'snapshotEnd', { status });
    view.close();
    view.close();
    frame?.(0);
    expect(listener).not.toHaveBeenCalled();
    expect(mocks.off).toHaveBeenCalledTimes(1);
    expect(mocks.close).toHaveBeenCalledTimes(1);
    expect(mocks.close).toHaveBeenCalledWith('view');
  });

  describe('a refresh of a view that stands refused', () => {
    const mode = 'snapshotAndUpdates';
    const count = { kind: 'unknown' } as const;
    const refused = {
      state: 'failed',
      mode,
      count,
      error: {
        code: 'FORBIDDEN',
        title: 'Source session failed',
        message: 'Source session failed.',
      },
    } as const;
    const unread = { ...refused, error: { ...refused.error, code: 'PROVIDER_ERROR' } } as const;
    const reset = (generation: string, sequence: string) => {
      event(generation, sequence, 'reset', {
        reset: { reason: 'sourceReset', message: 'Source refreshed.' },
      });
    };
    const told = (generation: string, sequence: string, status: ViewDataEvent['status']) => {
      event(generation, sequence, 'status', { status });
    };
    /** What waits behind the host's reply is done. */
    const settle = () =>
      new Promise<void>((resolve) => {
        setTimeout(resolve, 0);
      });

    /** A view that failed as `standing`, and its refresh: the host takes it with a mark, and first tells the verdict of the read before once more (`source_refresh_mark_test.go`). */
    async function refresh(standing: typeof refused | typeof unread = refused) {
      const view = await openTargetView('plugin', request);
      event('one', '1', 'snapshotEnd', { status: standing });
      mocks.refresh.mockImplementationOnce(async () => {
        reset('one', '2');
        event('two', '1', 'snapshotEnd', { status: standing });
        return 1;
      });
      const asked = { view, over: false };
      void view.refresh().then(() => {
        asked.over = true;
      });
      await settle();
      return asked;
    }

    it('is over at the verdict that carries its mark, not at the one of the read before, when the read fails again', async () => {
      const asked = await refresh(unread);
      expect(asked.over).toBe(false);
      for (const [sequence, state] of [
        ['2', 'opening'],
        ['3', 'snapshotting'],
      ] as const) {
        told('two', sequence, { state, mode, count });
        await settle();
        expect(asked.over).toBe(false);
      }
      told('two', '4', { ...unread, answers: 1 });
      await vi.waitFor(() => {
        expect(asked.over).toBe(true);
      });
      asked.view.close();
    });

    it('waits through a refusal, of which the host never says that it reads', async () => {
      const asked = await refresh();
      expect(asked.over).toBe(false);
      expect(asked.view.getSnapshot().state.phase).toBe('denied');
      reset('two', '2');
      reset('two', '3');
      await settle();
      expect(asked.over).toBe(false);
      event('three', '1', 'snapshotEnd', { status: { ...refused, answers: 1 } });
      await vi.waitFor(() => {
        expect(asked.over).toBe(true);
      });
      asked.view.close();
    });

    it.each([
      [
        'its view closes',
        (view: SourceViewClient) => {
          void view.close();
        },
      ],
      [
        'the host closes its view',
        () => {
          event('two', '2', 'reset', {
            reset: { reason: 'closed', message: 'The connection ended.' },
          });
        },
      ],
      [
        'the window connects its events again, after which the word it waits for may never come',
        () => {
          reconnect();
        },
      ],
    ])('waits for no answer once %s', async (_, end) => {
      const asked = await refresh();
      expect(asked.over).toBe(false);
      end(asked.view);
      await vi.waitFor(() => {
        expect(asked.over).toBe(true);
      });
      asked.view.close();
    });

    it('waits for no answer where the window connects its events again while the host still takes the request', async () => {
      const view = await openTargetView('plugin', request);
      event('one', '1', 'snapshotEnd', { status: refused });
      mocks.refresh.mockImplementationOnce(async () => {
        reconnect();
        return 1;
      });
      await view.refresh();
      view.close();
    });

    it('waits for no answer once its panel is shown again after the host closed its view', async () => {
      useTimers();
      const view = await openTargetView('plugin', request);
      event('one', '1', 'snapshotEnd', { status: refused });
      mocks.refresh.mockResolvedValueOnce(1);
      let over = false;
      void view.refresh().then(() => {
        over = true;
      });
      await view.visible(false);
      await vi.advanceTimersByTimeAsync(10_000);
      expect(over).toBe(false);
      await view.visible(true);
      await vi.advanceTimersByTimeAsync(0);
      expect(over).toBe(true);
      view.close();
    });

    it('waits for nothing where the host marks no answer', async () => {
      const view = await openTargetView('plugin', request);
      event('one', '1', 'snapshotEnd', { status: refused });
      mocks.refresh.mockResolvedValueOnce(0);
      await view.refresh();
      view.close();
    });
  });

  it('closes an opened view if initial sync fails', async () => {
    mocks.sync.mockRejectedValueOnce(new Error('sync failed'));
    await expect(openTargetView('plugin', request)).rejects.toThrow('sync failed');
    expect(mocks.off).toHaveBeenCalledTimes(1);
    expect(mocks.close).toHaveBeenCalledWith('view');
  });

  it('reopens a mounted view after reconnect and waits out a full realm', async () => {
    useTimers();
    const view = await openTargetView('plugin', request);
    const oldEvent = emit;
    event('old', '1', 'snapshot', { records: [record('old')] });
    event('old', '2', 'snapshotEnd', { status });
    mocks.open
      .mockRejectedValueOnce({
        code: 'RESOURCE_LIMIT',
        class: 'busy',
        title: 'Resource limit',
        message: 'No free window slot',
      })
      .mockResolvedValueOnce({
        viewId: 'new-view',
        mode: 'snapshotAndUpdates',
        pullCursor: 'new-cursor',
        target: request.target,
      });

    reconnect();
    expect(view.getSnapshot().readableGeneration).toBeUndefined();
    oldEvent({
      data: {
        events: [
          {
            viewId: 'view',
            viewGeneration: 'old',
            sequence: '3',
            kind: 'changes',
            upserts: [record('late')],
          },
        ],
      },
    });
    expect([...view.getSnapshot().records.keys()]).toEqual(['old']);
    await vi.advanceTimersByTimeAsync(100);
    expect(mocks.open.mock.calls).toEqual([opens(), opens(), opens()]);
    expect(mocks.sync.mock.calls).toEqual([['view'], ['new-view']]);
    event('reopened', '1', 'snapshot', { viewId: 'new-view', records: [record('fresh')] });
    event('reopened', '2', 'snapshotEnd', { viewId: 'new-view', status });
    expect([...view.getSnapshot().records.keys()]).toEqual(['fresh']);
    expect(view.getSnapshot().readableGeneration).toBe('reopened');

    await view.refresh();
    expect(mocks.refresh.mock.calls).toEqual([['new-view']]);
    view.close();
    expect(mocks.close.mock.calls).toEqual([['view'], ['new-view']]);
    expect(mocks.offReconnect).toHaveBeenCalledOnce();
  });

  it('hands the signal of its opener to the first open and to one after a reconnect, so that closing the view ends either', async () => {
    const { signal } = new AbortController();
    const view = await openTargetView('plugin', request, signal);
    mocks.open.mockReturnValueOnce(new Promise(() => {}));
    reconnect();
    await vi.waitFor(() => {
      expect(mocks.open).toHaveBeenCalledTimes(2);
    });
    expect(mocks.open.mock.calls.map(([, given]) => given)).toEqual([signal, signal]);
    view.close();
  });

  it('reopens a missing view when a manual refresh discovers its retirement', async () => {
    const view = await openTargetView('plugin', request);
    mocks.refresh.mockRejectedValueOnce({
      code: 'NOT_FOUND',
      title: 'Not found',
      message: 'Source view not found.',
    });
    mocks.open.mockResolvedValueOnce({
      viewId: 'new-view',
      mode: 'snapshotAndUpdates',
      pullCursor: 'new-cursor',
      target: request.target,
    });

    await view.refresh();
    event('reopened', '1', 'snapshotEnd', { viewId: 'new-view', status });
    expect(view.getSnapshot().readableGeneration).toBe('reopened');
    view.close();
  });

  it('opens its binding again when the host asks for it, keeps the rows until the new view tells its own, and closes the old view', async () => {
    const view = await openTargetView('plugin', request);
    event('old', '1', 'snapshot', { records: [record('kept'), record('gone')] });
    event('old', '2', 'snapshotEnd', { status });
    mocks.open.mockResolvedValueOnce({
      viewId: 'new-view',
      mode: 'snapshotAndUpdates',
      pullCursor: 'new-cursor',
      target: request.target,
    });

    event('old', '3', 'reset', {
      reset: {
        reason: 'reopen',
        message: 'The source of this view reads more than it, and ended.',
      },
    });
    await vi.waitFor(() => {
      expect(mocks.sync).toHaveBeenLastCalledWith('new-view');
    });
    expect(mocks.close).toHaveBeenCalledWith('view');
    expect([...view.getSnapshot().records.keys()]).toEqual(['kept', 'gone']);
    expect(view.getSnapshot().status?.state).toBe('snapshotting');
    event('new', '1', 'snapshot', { viewId: 'new-view', records: [record('kept')] });
    event('new', '2', 'snapshotEnd', { viewId: 'new-view', status });
    expect([...view.getSnapshot().records.keys()]).toEqual(['kept']);
    view.close();
  });

  it('does not reuse rows or retry when the new socket is denied the source', async () => {
    useTimers();
    const view = await openTargetView('plugin', request);
    event('old', '1', 'snapshot', { records: [record('protected')] });
    event('old', '2', 'snapshotEnd', { status });
    mocks.open.mockRejectedValueOnce({
      code: 'FORBIDDEN',
      title: 'Access denied',
      message: 'Source denied',
    });

    reconnect();
    await vi.advanceTimersByTimeAsync(5000);
    expect(view.getSnapshot().records.size).toBe(0);
    expect(view.getSnapshot().status?.state).toBe('failed');
    expect(view.getSnapshot().readableGeneration).toBeUndefined();
    expect(mocks.open).toHaveBeenCalledTimes(2);
    view.close();
  });

  it('disposes replacement opens that finish after another reconnect or after close', async () => {
    useTimers();
    const view = await openTargetView('plugin', request);
    type Opened = {
      viewId: string;
      mode: 'snapshotAndUpdates';
      pullCursor: string;
      target: TargetViewRequest['target'];
    };
    const first = Promise.withResolvers<Opened>();
    const latest = Promise.withResolvers<Opened>();
    mocks.open.mockReturnValueOnce(first.promise).mockReturnValueOnce(latest.promise);

    reconnect();
    reconnect();
    first.resolve({
      viewId: 'superseded',
      mode: 'snapshotAndUpdates',
      pullCursor: 'superseded-cursor',
      target: request.target,
    });
    await vi.advanceTimersByTimeAsync(0);
    expect(mocks.open).toHaveBeenCalledTimes(3);
    view.close();
    latest.resolve({
      viewId: 'disposed',
      mode: 'snapshotAndUpdates',
      pullCursor: 'disposed-cursor',
      target: request.target,
    });
    await vi.advanceTimersByTimeAsync(0);

    expect(mocks.sync.mock.calls).toEqual([['view']]);
    expect(mocks.close.mock.calls).toEqual([['view'], ['superseded'], ['disposed']]);
  });

  describe('the target a view is opened for', () => {
    // The page resolved its target while one authority served the route. The host reads the binding, which names no authority, and resolves it again when it opens the view.
    const held = {
      route: { connection: 'west' },
      provider: 'api',
      authority: 'old-authority',
      type: 'core::v1::Pod',
      scope: [],
      representation: 'native',
    };
    const stale: TargetViewRequest = {
      targetId: 'held-target',
      target: held,
      updates: 'ifSupported',
    };
    const hostView = (viewId: string, authority: string) => ({
      viewId,
      mode: 'snapshotAndUpdates' as const,
      pullCursor: `${viewId}-cursor`,
      target: { ...held, authority },
    });

    it('asks the host to open it for the provider and authority the page resolved, on the first open and on the reopen after a reconnect', async () => {
      useTimers();
      mocks.open
        .mockResolvedValueOnce(hostView('view', 'old-authority'))
        .mockResolvedValueOnce(hostView('reopened', 'old-authority'));
      const view = await openTargetView('plugin', stale);
      reconnect();
      await vi.advanceTimersByTimeAsync(0);
      const asked = {
        binding: JSON.stringify({
          binding: 'omniview.binding/v1',
          source: 'resources',
          plugin: 'plugin',
          connection: 'west',
          type: 'core::v1::Pod',
          scope: [],
          representation: 'native',
          updates: 'ifSupported',
        }),
        targetId: 'held-target',
        expectedProvider: 'api',
        expectedAuthority: 'old-authority',
      };
      expect(mocks.open.mock.calls).toEqual([
        [asked, undefined],
        [asked, undefined],
      ]);
      expect(mocks.sync.mock.calls).toEqual([['view'], ['reopened']]);
      await view.close();
    });

    it('refuses a view that the host opened for another authority, closes it, and reads nothing from it: the page resolves its target again', async () => {
      mocks.open.mockResolvedValueOnce(hostView('replaced-view', 'new-authority'));
      const refusal = await openTargetView('plugin', stale).then(
        () => undefined,
        (error: unknown) => error,
      );
      expect(parseAppError(refusal).code).toBe('RESET_REQUIRED');
      expect(mocks.close.mock.calls).toEqual([['replaced-view']]);
      expect(mocks.sync).not.toHaveBeenCalled();
      expect(mocks.on).not.toHaveBeenCalled();
    });

    it("passes the host's own refusal of a target that is no longer current on as it is, so that the page resolves its target again", async () => {
      const refusal = {
        code: 'RESET_REQUIRED',
        title: 'Resource target changed',
        message: 'The resolved target is no longer current for this route.',
      };
      mocks.open.mockRejectedValueOnce(refusal);
      await expect(openTargetView('plugin', stale)).rejects.toBe(refusal);
      expect(mocks.close).not.toHaveBeenCalled();
    });

    it("lists no row of the authority that replaced the page's when a reopen after a reconnect is answered for it: the view fails and the other authority's view is closed", async () => {
      useTimers();
      mocks.open.mockResolvedValueOnce(hostView('view', 'old-authority'));
      const view = await openTargetView('plugin', stale);
      event('old', '1', 'snapshot', { records: [record('held')] });
      event('old', '2', 'snapshotEnd', { status });
      mocks.open.mockResolvedValueOnce(hostView('stranger', 'new-authority'));

      reconnect();
      await vi.advanceTimersByTimeAsync(5000);
      expect(mocks.open).toHaveBeenCalledTimes(2);
      expect(mocks.close.mock.calls).toEqual([['view'], ['stranger']]);
      expect(mocks.sync.mock.calls).toEqual([['view']]);
      expect(view.getSnapshot().status?.state).toBe('failed');
      expect(view.getSnapshot().records.size).toBe(0);
      await view.close();
    });
  });

  describe('closing a view', () => {
    it('answers once the host has closed it, and a second close answers with the same promise', async () => {
      useTimers();
      const hostClosed = Promise.withResolvers<void>();
      mocks.close.mockReturnValueOnce(hostClosed.promise);
      const view = await openTargetView('plugin', request);
      let answered = false;
      const closing = view.close();
      void closing.then(() => {
        answered = true;
      });
      expect(view.close()).toBe(closing);
      // Let every promise that is ready run: a close that does not wait for the host would have answered by now.
      await vi.advanceTimersByTimeAsync(0);
      expect(answered).toBe(false);
      hostClosed.resolve();
      await closing;
      expect(answered).toBe(true);
      expect(mocks.close.mock.calls).toEqual([['view']]);
    });

    it('answers when the host cannot take the close: it retires the views of a window with the window, and the page has nothing to do about it', async () => {
      mocks.close.mockRejectedValueOnce(new Error('the window is gone'));
      const view = await openTargetView('plugin', request);
      await expect(view.close()).resolves.toBeUndefined();
    });
  });

  describe('delivery coalescing', () => {
    const runFrame = () => {
      const callback = frame;
      frame = undefined;
      callback?.(0);
    };

    it('does not publish a single record after its view closes in the same turn', async () => {
      const view = await openTargetView('plugin', request);
      const listener = vi.fn();
      view.subscribe(listener);
      event('one', '1', 'snapshot', { records: [record('a')] });
      event('one', '2', 'snapshotEnd', { status });
      await view.close();
      expect(listener).not.toHaveBeenCalled();
    });

    it('delivers the first event on the next frame', async () => {
      useTimers();
      const view = await openTargetView('plugin', request);
      const listener = vi.fn();
      view.subscribe(listener);
      event('one', '1', 'snapshotEnd', { status });
      expect(vi.getTimerCount()).toBe(0);
      expect(frame).toBeDefined();
      expect(listener).not.toHaveBeenCalled();
      runFrame();
      expect(listener).toHaveBeenCalledTimes(1);
      view.close();
    });

    it('coalesces the events that arrive before a frame runs into one delivery of the latest snapshot, and waits for no timer', async () => {
      useTimers();
      const view = await openTargetView('plugin', request);
      const seen: string[][] = [];
      view.subscribe(() => {
        seen.push([...view.getSnapshot().records.keys()]);
      });
      event('one', '1', 'snapshotEnd', { status });
      runFrame();
      expect(seen).toHaveLength(1);

      for (let i = 0; i < 10; i++)
        event('one', String(i + 2), 'changes', { upserts: [record(`k${i}`)] });
      // The host keeps the interval between the batches it tells: nothing here waits for another one.
      expect(frame).toBeDefined();
      expect(vi.getTimerCount()).toBe(0);
      expect(seen).toHaveLength(1);
      runFrame();
      expect(seen).toHaveLength(2);
      expect(seen[1]).toEqual(Array.from({ length: 10 }, (_, i) => `k${i}`));
      expect(vi.getTimerCount()).toBe(0);
      view.close();
    });

    it('schedules no delivery for a view nobody listens to, and a listener that comes later reads what it missed', async () => {
      useTimers();
      const view = await openTargetView('plugin', request);
      // A view that lingers released keeps following its source: a frame and a timer for each change would be paid for nobody.
      event('one', '1', 'snapshot', { records: [record('a')] });
      event('one', '2', 'snapshotEnd', { status });
      event('one', '3', 'changes', { upserts: [record('b')] });
      event('one', '4', 'status', { status: { ...status, state: 'snapshotting' } });
      event('one', '5', 'reset', { reset: { reason: 'sourceReset', message: 'Source reset' } });
      expect(frame).toBeUndefined();
      expect(vi.getTimerCount()).toBe(0);

      const listener = vi.fn();
      view.subscribe(listener);
      expect([...view.getSnapshot().records.keys()]).toEqual(['a', 'b']);
      expect(view.getSnapshot().status?.state).toBe('snapshotting');
      event('two', '1', 'snapshot', { records: [record('c')] });
      event('two', '2', 'snapshotEnd', { status });
      expect(frame).toBeDefined();
      runFrame();
      expect(listener).toHaveBeenCalledTimes(1);
      expect([...view.getSnapshot().records.keys()]).toEqual(['c']);
      view.close();
    });

    it('schedules nothing more once its last listener leaves, and delivers to a listener that arrives before a scheduled delivery runs', async () => {
      useTimers();
      const view = await openTargetView('plugin', request);
      const first = vi.fn();
      const stop = view.subscribe(first);
      event('one', '1', 'snapshotEnd', { status });
      runFrame();
      expect(first).toHaveBeenCalledTimes(1);

      stop();
      event('one', '2', 'changes', { upserts: [record('a')] });
      expect(frame).toBeUndefined();
      expect(vi.getTimerCount()).toBe(0);

      const second = vi.fn();
      view.subscribe(second);
      event('one', '3', 'changes', { upserts: [record('b')] });
      runFrame();
      expect(second).toHaveBeenCalledTimes(1);
      expect(first).toHaveBeenCalledTimes(1);
      view.close();
    });

    it('asks for the next frame as soon as the delivery before it has run', async () => {
      useTimers();
      const view = await openTargetView('plugin', request);
      const listener = vi.fn();
      view.subscribe(listener);
      event('one', '1', 'snapshotEnd', { status });
      runFrame();
      event('one', '2', 'changes', { upserts: [record('a')] });
      expect(frame).toBeDefined();
      expect(vi.getTimerCount()).toBe(0);
      runFrame();
      expect(listener).toHaveBeenCalledTimes(2);
      view.close();
    });

    it('keeps a map a reader holds unmodified while a delivery is pending', async () => {
      useTimers();
      const view = await openTargetView('plugin', request);
      view.subscribe(() => {});
      event('one', '1', 'snapshotEnd', { status });
      runFrame();
      const held = view.getSnapshot().records;
      event('one', '2', 'changes', { upserts: [record('a')] });
      event('one', '3', 'changes', { upserts: [record('b')] });
      expect(held.size).toBe(0);
      runFrame();
      expect([...view.getSnapshot().records.keys()]).toEqual(['a', 'b']);
      expect(held.size).toBe(0);
      view.close();
    });

    it('close cancels a pending delivery', async () => {
      useTimers();
      const view = await openTargetView('plugin', request);
      const listener = vi.fn();
      view.subscribe(listener);
      event('one', '1', 'snapshotEnd', { status });
      runFrame();
      event('one', '2', 'changes', { upserts: [record('a')] });
      expect(frame).toBeDefined();
      view.close();
      expect(cancelAnimationFrame).toHaveBeenCalledOnce();
      runFrame();
      expect(listener).toHaveBeenCalledTimes(1);
    });
  });

  describe("the window's listener", () => {
    const opened = (viewId: string) => ({
      viewId,
      mode: 'snapshotAndUpdates' as const,
      pullCursor: `${viewId}-cursor`,
      target: request.target,
    });
    const open = async (viewId: string) => {
      mocks.open.mockResolvedValueOnce(opened(viewId));
      return openTargetView('plugin', request);
    };

    it("listens once to the window's one topic, for every view from the first to open until the last to close", async () => {
      const first = await open('first');
      const second = await open('second');
      expect(mocks.on).toHaveBeenCalledOnce();
      expect(mocks.on).toHaveBeenCalledWith('viewdata/batch', expect.any(Function));
      first.close();
      expect(mocks.off).not.toHaveBeenCalled();
      second.close();
      expect(mocks.off).toHaveBeenCalledOnce();

      const later = await open('later');
      expect(mocks.on).toHaveBeenCalledTimes(2);
      later.close();
      expect(mocks.off).toHaveBeenCalledTimes(2);
    });

    it('tells each view its own events of a batch, in the order the host made them, and ignores the events of a view it does not hold', async () => {
      const first = await open('first');
      const second = await open('second');
      tell([
        {
          viewId: 'first',
          viewGeneration: 'a',
          sequence: '1',
          kind: 'snapshot',
          records: [record('f1')],
        },
        {
          viewId: 'second',
          viewGeneration: 'b',
          sequence: '1',
          kind: 'snapshot',
          records: [record('s1')],
        },
        {
          viewId: 'gone',
          viewGeneration: 'c',
          sequence: '1',
          kind: 'snapshot',
          records: [record('lost')],
        },
        { viewId: 'first', viewGeneration: 'a', sequence: '2', kind: 'snapshotEnd', status },
        {
          viewId: 'first',
          viewGeneration: 'a',
          sequence: '3',
          kind: 'changes',
          upserts: [record('f2')],
        },
        { viewId: 'second', viewGeneration: 'b', sequence: '2', kind: 'snapshotEnd', status },
      ]);
      expect(mocks.pull).not.toHaveBeenCalled();
      expect([...first.getSnapshot().records.keys()]).toEqual(['f1', 'f2']);
      expect([...second.getSnapshot().records.keys()]).toEqual(['s1']);
      expect(first.getSnapshot().event).toEqual({ kind: 'changes', revision: 2 });
      expect(second.getSnapshot().event).toEqual({ kind: 'snapshotEnd', revision: 1 });
      first.close();
      second.close();
    });

    it('does not let a view that fails on an event keep the others of its batch from theirs, and does not hide the failure', async () => {
      const first = await open('first');
      const second = await open('second');
      const failure = new Error('a reader that broke');
      first.subscribe(() => {
        throw failure;
      });
      const rethrown = vi.fn();
      vi.stubGlobal('queueMicrotask', rethrown);
      // The loss of access reaches the readers of a view at once, so the reader that throws does so inside the event.
      const denied = {
        ...status,
        state: 'failed',
        count: { kind: 'unknown' },
        error: { code: 'GRANT_DENIED', title: '', message: 'Source session failed.' },
      } as const;
      tell([
        {
          viewId: 'first',
          viewGeneration: 'a',
          sequence: '1',
          kind: 'snapshotEnd',
          status: denied,
        },
        { viewId: 'second', viewGeneration: 'b', sequence: '1', kind: 'snapshotEnd', status },
      ]);
      expect(second.getSnapshot().readableGeneration).toBe('b');
      expect(rethrown).toHaveBeenCalledOnce();
      expect(rethrown.mock.calls[0][0]).toThrow(failure);
      first.close();
      second.close();
    });
  });
});

describe('a page of a browser, which pulls the events of its own views', () => {
  const pulled = 'github.com/omniviewdev/omniview/backend/pkg/viewdata.Service.Pull';
  const views: SourceViewClient[] = [];

  /** The host's side of the pull for one page, as `backend/pkg/viewdata/delivery.go` keeps it: what a view makes is held until a pull presents the cursor that came with it, and a pull that presents the earlier cursor again is answered with the same events. */
  class Host {
    #issued = 0;
    readonly #views = new Map<
      string,
      { cursor: string; next: string; offered: ViewDataEvent[]; held: ViewDataEvent[] }
    >();
    #issue() {
      return `cursor-${++this.#issued}`;
    }
    open(viewId: string) {
      const cursor = this.#issue();
      this.#views.set(viewId, { cursor, next: '', offered: [], held: [] });
      return cursor;
    }
    make(viewId: string, ...events: ViewDataEvent[]) {
      this.#views.get(viewId)!.held.push(...events);
    }
    pull(viewIDs: string[], since: Record<string, string>): ViewDataBatch {
      const answer: ViewDataBatch = { events: [], cursors: {} };
      for (const id of viewIDs) {
        const view = this.#views.get(id);
        const cursor = since[id];
        if (!view || !cursor) continue;
        if (cursor === view.next) Object.assign(view, { cursor: view.next, next: '', offered: [] });
        if (cursor !== view.cursor) continue;
        if (view.next === '' && view.held.length > 0)
          Object.assign(view, { offered: view.held.splice(0), next: this.#issue() });
        if (view.next === '') continue;
        answer.events!.push(...view.offered);
        answer.cursors![id] = view.next;
      }
      return answer.events!.length > 0 ? answer : {};
    }
  }

  const open = async (viewId: string, pullCursor = `${viewId}-0`) => {
    mocks.open.mockResolvedValueOnce({
      viewId,
      mode: 'snapshotAndUpdates',
      pullCursor,
      target: request.target,
    });
    const view = await openTargetView('plugin', request);
    views.push(view);
    return view;
  };
  const made = (
    viewId: string,
    generation: string,
    sequence: number,
    kind: ViewDataEvent['kind'],
    extra: Partial<ViewDataEvent> = {},
  ): ViewDataEvent => ({
    viewId,
    viewGeneration: generation,
    sequence: String(sequence),
    kind,
    ...extra,
  });
  /** What a view makes first: its snapshot of the rows `keys`, and its end. */
  const snapshotOf = (viewId: string, ...keys: string[]) => [
    made(viewId, `${viewId}-generation`, 1, 'snapshot', { records: keys.map(record) }),
    made(viewId, `${viewId}-generation`, 2, 'snapshotEnd', { status }),
  ];
  const keysOf = (view: SourceViewClient) => [...view.getSnapshot().records.keys()];
  /** The cursors that each pull presented. */
  const presented = () => mocks.pull.mock.calls.map(([, since]) => since);
  const networkError = () => new TypeError('Failed to fetch');
  /** The host tells the page that it holds events for it, and the pull that follows runs to its end: the page has its turn between two batches, a millisecond of the fake clock each, and a backoff is longer. */
  const notice = async () => {
    emit({ data: {} });
    await vi.advanceTimersByTimeAsync(20);
  };
  const show = (state: 'visible' | 'hidden') => {
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(state);
    document.dispatchEvent(new Event('visibilitychange'));
  };

  beforeEach(() => {
    useTimers();
    show('visible');
  });
  afterEach(async () => {
    for (const view of views.splice(0)) view.close();
    // A run that was going when its views closed ends at its next turn: nothing is left to ask.
    await vi.runAllTimersAsync();
    vi.restoreAllMocks();
  });

  it('pulls the views it holds with the cursor each open gave, presents the cursors of the batches it has told, and stops at the answer with no events', async () => {
    const first = await open('first', 'first-0');
    const second = await open('second', 'second-0');
    mocks.pull
      .mockResolvedValueOnce({ events: snapshotOf('first', 'f1'), cursors: { first: 'first-1' } })
      .mockResolvedValueOnce({
        events: snapshotOf('second', 's1'),
        cursors: { second: 'second-1' },
      })
      .mockResolvedValueOnce({});
    await notice();
    expect(mocks.call.mock.calls.map(([method]) => method)).toEqual([pulled, pulled, pulled]);
    expect(mocks.pull.mock.calls).toEqual([
      [['first', 'second'], { first: 'first-0', second: 'second-0' }],
      [['first', 'second'], { first: 'first-1', second: 'second-0' }],
      [['first', 'second'], { first: 'first-1', second: 'second-1' }],
    ]);
    expect(keysOf(first)).toEqual(['f1']);
    expect(keysOf(second)).toEqual(['s1']);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('leaves expired and known-closed views out of pulls without dropping their retained rows', async () => {
    const hidden = await open('hidden');
    const gone = await open('gone');
    await open('live');
    tell(snapshotOf('hidden', 'kept'));
    await hidden.visible(false);
    mocks.visible.mockRejectedValueOnce({
      code: 'NOT_FOUND',
      title: 'Not found',
      message: 'No such view.',
    });
    await gone.visible(false);
    await notice();
    expect(presented()).toEqual([{ hidden: 'hidden-0', live: 'live-0' }]);
    await vi.advanceTimersByTimeAsync(5_000);
    await notice();
    expect(presented()[1]).toEqual({ live: 'live-0' });
    expect(keysOf(hidden)).toEqual(['kept']);
  });

  it.each([false, true])(
    'pulls at most 256 ids and reaches the next chunk even if the first stays busy: %s',
    async (busy) => {
      const host = new Host();
      for (let i = 0; i < 256; i++) {
        const id = `first-${i}`;
        await open(id, host.open(id));
      }
      const last = await open('last', host.open('last'));
      host.make('last', ...snapshotOf('last', 'delivered'));
      let sequence = 0;
      mocks.pull.mockImplementation(async (ids: string[], since: Record<string, string>) => {
        if (ids.length > 256) return {};
        if (busy && ids.includes('first-0'))
          host.make('first-0', made('first-0', 'busy', ++sequence, 'changes'));
        return host.pull(ids, since);
      });
      await notice();
      expect(keysOf(last)).toEqual(['delivered']);
      expect(mocks.pull.mock.calls.every(([ids]) => ids.length <= 256)).toBe(true);
      const lastCursors = presented().flatMap((since) => (since.last ? [since.last] : []));
      expect(new Set(lastCursors).size, 'the last batch is acknowledged').toBe(2);
    },
  );

  it('does not fail a replacement when an earlier pull is refused after the old listener left', async () => {
    const view = await open('old');
    const answer = Promise.withResolvers<ViewDataBatch>();
    mocks.pull.mockReturnValueOnce(answer.promise);
    emit({ data: {} });
    mocks.open.mockResolvedValueOnce({
      viewId: 'next',
      mode: 'snapshotAndUpdates',
      pullCursor: 'next-0',
      target: request.target,
    });
    reconnect();
    await vi.advanceTimersByTimeAsync(0);
    answer.reject({
      code: 'FORBIDDEN',
      title: 'Refused',
      message: 'The earlier request was refused.',
    });
    await vi.advanceTimersByTimeAsync(0);
    tell(snapshotOf('next', 'fresh'));
    expect(view.getSnapshot().status?.state).toBe('following');
    expect(keysOf(view)).toEqual(['fresh']);
  });

  it('presents the earlier cursor again when a reply is lost, is told the same events again, and tells each of them once', async () => {
    const host = new Host();
    const view = await open('first', host.open('first'));
    host.make('first', ...snapshotOf('first', 'a'));
    let lost = true;
    mocks.pull.mockImplementation(async (viewIDs: string[], since: Record<string, string>) => {
      const answer = host.pull(viewIDs, since);
      if (!lost) return answer;
      lost = false;
      // The host answered, and what it made while the page did not hear is held for the next pull: the lost batch is told again as it was.
      host.make(
        'first',
        made('first', 'first-generation', 3, 'changes', { upserts: [record('b')] }),
      );
      throw networkError();
    });
    await notice();
    expect(mocks.pull).toHaveBeenCalledTimes(1);
    expect(view.getSnapshot().complete).toBe(false);
    await vi.advanceTimersByTimeAsync(100);
    expect(presented()).toEqual([
      { first: 'cursor-1' },
      { first: 'cursor-1' },
      { first: 'cursor-2' },
      { first: 'cursor-3' },
    ]);
    expect(keysOf(view)).toEqual(['a', 'b']);
    expect(view.getSnapshot().complete).toBe(true);
    // A sequence told twice is a gap, which a view answers with a synchronization: it asked once, when it opened.
    expect(mocks.sync).toHaveBeenCalledTimes(1);
    expect(view.getSnapshot().event).toEqual({ kind: 'changes', revision: 2 });
  });

  it('tells no event twice when the host repeats a batch that was told, a reset of an earlier generation included', async () => {
    const view = await open('first', 'first-0');
    const batch: ViewDataBatch = {
      events: [
        ...snapshotOf('first', 'a'),
        made('first', 'first-generation', 3, 'changes', { upserts: [record('b')] }),
        made('first', 'first-generation', 4, 'reset', {
          reset: { reason: 'resync', message: 'Source view resynchronized.' },
        }),
        made('first', 'second-generation', 1, 'snapshot', { records: [record('c')] }),
        made('first', 'second-generation', 2, 'snapshotEnd', { status }),
      ],
      cursors: { first: 'first-1' },
    };
    mocks.pull.mockResolvedValueOnce(batch).mockResolvedValueOnce(batch).mockResolvedValueOnce({});
    await notice();
    expect(presented()).toEqual([{ first: 'first-0' }, { first: 'first-1' }, { first: 'first-1' }]);
    expect(keysOf(view)).toEqual(['c']);
    expect(view.getSnapshot().event).toEqual({ kind: 'snapshotEnd', revision: 4 });
    expect(mocks.sync).toHaveBeenCalledTimes(1);
  });

  it('tells every event of a long run once, though its sequences grow a digit, and none twice when the host repeats the run', async () => {
    const view = await open('first', 'first-0');
    const changes = Array.from({ length: 9 }, (_, i) =>
      made('first', 'first-generation', i + 3, 'changes', { upserts: [record(`k${i + 3}`)] }),
    );
    const batch: ViewDataBatch = {
      events: [...snapshotOf('first', 'a'), ...changes],
      cursors: { first: 'first-1' },
    };
    mocks.pull.mockResolvedValueOnce(batch).mockResolvedValueOnce(batch).mockResolvedValueOnce({});
    await notice();
    expect(keysOf(view)).toEqual(['a', ...changes.map((_, i) => `k${i + 3}`)]);
    expect(view.getSnapshot().event).toEqual({ kind: 'changes', revision: 10 });
    expect(mocks.sync).toHaveBeenCalledTimes(1);
  });

  it('tells each of two views its own events in the order that view made them when the batches interleave the views', async () => {
    const first = await open('first', 'first-0');
    const second = await open('second', 'second-0');
    mocks.pull
      .mockResolvedValueOnce({
        events: [
          made('first', 'fg', 1, 'snapshot', { records: [record('f1')] }),
          made('second', 'sg', 1, 'snapshot', { records: [record('s1')] }),
          made('first', 'fg', 2, 'snapshotEnd', { status }),
          made('second', 'sg', 2, 'snapshotEnd', { status }),
          made('first', 'fg', 3, 'changes', { upserts: [record('f2')] }),
        ],
        cursors: { first: 'first-1', second: 'second-1' },
      })
      .mockResolvedValueOnce({
        events: [
          made('second', 'sg', 3, 'changes', {
            removes: [{ key: 's1', addressKey: 's1' }],
            upserts: [record('s2')],
          }),
          made('first', 'fg', 4, 'changes', { removes: [{ key: 'f1', addressKey: 'f1' }] }),
          made('second', 'sg', 4, 'changes', { upserts: [record('s3')] }),
        ],
        cursors: { first: 'first-2', second: 'second-2' },
      })
      .mockResolvedValueOnce({});
    await notice();
    expect(keysOf(first)).toEqual(['f2']);
    expect(keysOf(second)).toEqual(['s2', 's3']);
    // An event told out of its order is a gap, which a view answers with a synchronization: each asked once, when it opened.
    expect(mocks.sync.mock.calls).toEqual([['first'], ['second']]);
    expect(mocks.pull.mock.calls[2]).toEqual([
      ['first', 'second'],
      { first: 'first-2', second: 'second-2' },
    ]);
  });

  it('lets go of the events of a view the page does not hold, and takes no cursor for it', async () => {
    const view = await open('first', 'first-0');
    mocks.pull
      .mockResolvedValueOnce({
        events: [
          made('gone', 'gone-generation', 1, 'snapshot', { records: [record('lost')] }),
          ...snapshotOf('first', 'a'),
        ],
        cursors: { gone: 'gone-1', first: 'first-1' },
      })
      .mockResolvedValueOnce({});
    await notice();
    expect(keysOf(view)).toEqual(['a']);
    expect(mocks.pull.mock.calls[1]).toEqual([['first'], { first: 'first-1' }]);
    expect(mocks.sync).toHaveBeenCalledTimes(1);
  });

  it('lets go of what a pull brings for a view that was closed while it was asked, and asks no more', async () => {
    const view = await open('first', 'first-0');
    const answer = Promise.withResolvers<ViewDataBatch>();
    mocks.pull.mockReturnValueOnce(answer.promise);
    emit({ data: {} });
    view.close();
    expect(mocks.off).toHaveBeenCalledOnce();
    answer.resolve({ events: snapshotOf('first', 'a'), cursors: { first: 'first-1' } });
    await vi.advanceTimersByTimeAsync(10_000);
    expect(mocks.pull).toHaveBeenCalledTimes(1);
    expect(view.getSnapshot().records.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('asks once more when a notice comes while it asks, so that no event is left, and never asks twice at once', async () => {
    await open('first', 'first-0');
    const answer = Promise.withResolvers<ViewDataBatch>();
    mocks.pull.mockReturnValueOnce(answer.promise);
    emit({ data: {} });
    emit({ data: {} });
    emit({ data: {} });
    expect(mocks.pull).toHaveBeenCalledTimes(1);
    answer.resolve({});
    await vi.advanceTimersByTimeAsync(0);
    expect(mocks.pull).toHaveBeenCalledTimes(2);
  });

  it('presents its cursors again, after a backoff, when the host is busy, cannot be reached or does not answer, and the view leaves snapshotting once it is told', async () => {
    const view = await open('first', 'first-0');
    // A failure to pull is not a failure of the page: nothing is thrown out of the pull.
    const rethrown = vi.fn();
    vi.stubGlobal('queueMicrotask', rethrown);
    mocks.pull
      .mockRejectedValueOnce({
        code: 'RESOURCE_LIMIT',
        class: 'busy',
        title: 'Resource limit',
        message: 'The host is busy.',
      })
      .mockRejectedValueOnce({
        code: 'UNAVAILABLE',
        title: 'Unavailable',
        message: 'The plugin is not running.',
      })
      .mockRejectedValueOnce(networkError())
      .mockResolvedValueOnce({ events: snapshotOf('first', 'a'), cursors: { first: 'first-1' } })
      .mockResolvedValueOnce({});
    await notice();
    expect(mocks.pull).toHaveBeenCalledTimes(1);
    expect(view.getSnapshot().complete).toBe(false);
    expect(view.getSnapshot().status).toBeUndefined();
    // The backoff is 100, 200 and 400 ms; once the host answers, the page has its turn before it presents the cursor of what it was told.
    for (const [wait, calls] of [
      [79, 1],
      [1, 2],
      [199, 2],
      [1, 3],
      [399, 3],
      [1, 4],
      [1, 5],
    ] as const) {
      await vi.advanceTimersByTimeAsync(wait);
      expect(mocks.pull).toHaveBeenCalledTimes(calls);
    }
    expect(presented()).toEqual([
      { first: 'first-0' },
      { first: 'first-0' },
      { first: 'first-0' },
      { first: 'first-0' },
      { first: 'first-1' },
    ]);
    expect(view.getSnapshot().complete).toBe(true);
    expect(view.getSnapshot().status?.state).toBe('following');
    expect(vi.getTimerCount()).toBe(0);
    expect(rethrown).not.toHaveBeenCalled();
  });

  it('keeps asking at the last delay of its backoff for as long as a view is open and the page is visible', async () => {
    await open('first', 'first-0');
    const at: number[] = [];
    mocks.pull.mockImplementation(async () => {
      at.push(Date.now());
      throw networkError();
    });
    emit({ data: {} });
    await vi.advanceTimersByTimeAsync(10_000);
    expect(
      at
        .slice(1)
        .map((time, i) => time - at[i])
        .slice(0, 8),
    ).toEqual([100, 200, 400, 800, 1600, 1600, 1600, 1600]);
  });

  it('pulls no more while the page is hidden, however it is told, and pulls again with the same cursors when the page is shown', async () => {
    const view = await open('first', 'first-0');
    mocks.pull
      .mockRejectedValueOnce(networkError())
      .mockResolvedValueOnce({ events: snapshotOf('first', 'a'), cursors: { first: 'first-1' } })
      .mockResolvedValueOnce({});
    await notice();
    expect(vi.getTimerCount()).toBe(1);
    show('hidden');
    expect(vi.getTimerCount()).toBe(0);
    await notice();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(mocks.pull).toHaveBeenCalledTimes(1);
    expect(view.getSnapshot().complete).toBe(false);
    show('visible');
    await vi.advanceTimersByTimeAsync(20);
    expect(presented()).toEqual([{ first: 'first-0' }, { first: 'first-0' }, { first: 'first-1' }]);
    expect(view.getSnapshot().complete).toBe(true);
  });

  it('tells what a pull brings when the page was hidden meanwhile, and acknowledges it when the page is shown', async () => {
    const view = await open('first', 'first-0');
    const answer = Promise.withResolvers<ViewDataBatch>();
    mocks.pull.mockReturnValueOnce(answer.promise);
    emit({ data: {} });
    show('hidden');
    answer.resolve({ events: snapshotOf('first', 'a'), cursors: { first: 'first-1' } });
    await vi.advanceTimersByTimeAsync(10_000);
    expect(mocks.pull).toHaveBeenCalledTimes(1);
    expect(view.getSnapshot().complete).toBe(true);
    show('visible');
    await vi.advanceTimersByTimeAsync(20);
    expect(presented()).toEqual([{ first: 'first-0' }, { first: 'first-1' }]);
  });

  it.each(['FORBIDDEN', 'UNAUTHORIZED', 'NOT_FOUND'])(
    'ends the pull of the views that a refusal (%s) was for, puts each in its error state, and never asks for them again',
    async (code) => {
      const view = await open('first', 'first-0');
      const rethrown = vi.fn();
      vi.stubGlobal('queueMicrotask', rethrown);
      mocks.pull.mockRejectedValueOnce({
        code,
        title: 'Refused',
        message: 'The host refused the pull.',
      });
      await notice();
      expect(view.getSnapshot().status?.state).toBe('failed');
      expect(view.getSnapshot().complete).toBe(false);
      await vi.advanceTimersByTimeAsync(10_000);
      await notice();
      expect(mocks.pull).toHaveBeenCalledTimes(1);
      expect(vi.getTimerCount()).toBe(0);
      expect(rethrown).not.toHaveBeenCalled();

      // A view that opens after the refusal is pulled, and the refused one is not asked for.
      const later = await open('later', 'later-0');
      mocks.pull
        .mockResolvedValueOnce({ events: snapshotOf('later', 'b'), cursors: { later: 'later-1' } })
        .mockResolvedValueOnce({});
      await notice();
      expect(mocks.pull.mock.calls.slice(1)).toEqual([
        [['later'], { later: 'later-0' }],
        [['later'], { later: 'later-1' }],
      ]);
      expect(later.getSnapshot().complete).toBe(true);
    },
  );

  it('reads a view whose pull was refused once the host has accepted its refresh', async () => {
    const view = await open('first', 'first-0');
    mocks.pull.mockRejectedValueOnce({
      code: 'FORBIDDEN',
      title: 'Forbidden',
      message: 'Not permitted.',
    });
    await notice();
    expect(view.getSnapshot().status?.state).toBe('failed');
    mocks.pull
      .mockResolvedValueOnce({ events: snapshotOf('first', 'a'), cursors: { first: 'first-1' } })
      .mockResolvedValueOnce({});
    await view.refresh();
    await vi.advanceTimersByTimeAsync(20);
    expect(presented()).toEqual([{ first: 'first-0' }, { first: 'first-0' }, { first: 'first-1' }]);
    expect(view.getSnapshot().status?.state).toBe('following');
  });

  it('reads a bounded run of batches when the host never runs dry, and waits before it reads the next run', async () => {
    await open('first', 'first-0');
    const at: number[] = [];
    let sequence = 0;
    mocks.pull.mockImplementation(async () => {
      at.push(Date.now());
      return {
        events: [
          made('first', 'generation', ++sequence, 'changes', { upserts: [record(`k${sequence}`)] }),
        ],
        cursors: { first: `first-${sequence}` },
      };
    });
    emit({ data: {} });
    await vi.advanceTimersByTimeAsync(1000);
    const gaps = at.slice(1).map((time, i) => time - at[i]);
    // A run is the batches that follow one another at the page's turns, a millisecond apart, and the page waits at least a backoff between two runs.
    const run = gaps.findIndex((gap) => gap >= 100) + 1;
    expect(run).toBeGreaterThan(1);
    expect(gaps.filter((gap) => gap < 100).every((gap) => gap <= 1)).toBe(true);
    expect(gaps.slice(run).findIndex((gap) => gap >= 100) + 1).toBe(run);
  });

  it('goes on to present the cursor of a batch whose view failed on one of its events, and does not hide the failure', async () => {
    const view = await open('first', 'first-0');
    const failure = new Error('a reader that broke');
    view.subscribe(() => {
      throw failure;
    });
    const rethrown = vi.fn();
    vi.stubGlobal('queueMicrotask', rethrown);
    // The loss of access reaches the readers of a view at once, so the reader that throws does so inside the event.
    const denied = {
      ...status,
      state: 'failed',
      count: { kind: 'unknown' },
      error: { code: 'GRANT_DENIED', title: '', message: 'Source session failed.' },
    } as const;
    mocks.pull
      .mockResolvedValueOnce({
        events: [made('first', 'generation', 1, 'snapshotEnd', { status: denied })],
        cursors: { first: 'first-1' },
      })
      .mockResolvedValueOnce({});
    await notice();
    expect(rethrown).toHaveBeenCalledOnce();
    expect(rethrown.mock.calls[0][0]).toThrow(failure);
    expect(presented()).toEqual([{ first: 'first-0' }, { first: 'first-1' }]);
  });

  it('waits for nothing once its last view is closed', async () => {
    const view = await open('first', 'first-0');
    mocks.pull.mockRejectedValueOnce(networkError());
    await notice();
    expect(vi.getTimerCount()).toBe(1);
    view.close();
    expect(vi.getTimerCount()).toBe(0);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(mocks.pull).toHaveBeenCalledTimes(1);
  });

  it('pulls the view that replaced the one it held when the events connection came back, with its own cursor, and leaves snapshotting though the first pull failed', async () => {
    const view = await open('old', 'old-0');
    mocks.pull
      .mockResolvedValueOnce({ events: snapshotOf('old', 'a'), cursors: { old: 'old-1' } })
      .mockResolvedValueOnce({});
    await notice();
    expect(view.getSnapshot().status?.state).toBe('following');

    mocks.open.mockResolvedValueOnce({
      viewId: 'new',
      mode: 'snapshotAndUpdates',
      pullCursor: 'new-0',
      target: request.target,
    });
    reconnect();
    await vi.advanceTimersByTimeAsync(0);
    expect(view.getSnapshot().status?.state).toBe('snapshotting');
    mocks.pull.mockClear();
    mocks.pull
      .mockRejectedValueOnce(networkError())
      .mockResolvedValueOnce({ events: snapshotOf('new', 'b'), cursors: { new: 'new-1' } })
      .mockResolvedValueOnce({});
    await notice();
    expect(view.getSnapshot().status?.state).toBe('snapshotting');
    await vi.advanceTimersByTimeAsync(100);
    expect(view.getSnapshot().status?.state).toBe('following');
    expect(keysOf(view)).toEqual(['b']);
    expect(mocks.pull.mock.calls).toEqual([
      [['new'], { new: 'new-0' }],
      [['new'], { new: 'new-0' }],
      [['new'], { new: 'new-1' }],
    ]);
  });
});

describe('the state of the binding a source view reads', () => {
  const live = {
    phase: 'ready',
    freshness: 'live',
    coverage: 'complete',
    asOf: '2026-12-16T01:00:00Z',
    source: { owner: 'sessions', key: 'audience:digest' },
  } as const;

  it("is `loading` until the host tells its first, then the host's own words, the same object while they are equal", async () => {
    const view = await openTargetView('plugin', request);
    expect(view.getSnapshot().state).toMatchObject({
      phase: 'loading',
      freshness: 'stale',
      coverage: 'unknown',
    });
    event('one', '1', 'snapshot', { records: [record('a')] });
    expect(view.getSnapshot().state.phase).toBe('loading');
    event('one', '2', 'snapshotEnd', { status, state: live });
    const told = view.getSnapshot().state;
    expect(told).toEqual(live);
    expect(Object.isFrozen(told)).toBe(true);
    // An event that says what it said before changes nothing, and is not told to the readers; one that changes the state changes only the state.
    const listener = vi.fn();
    view.subscribe(listener);
    event('one', '3', 'status', {
      status: { ...status },
      state: { ...live, source: { ...live.source } },
    });
    frame?.(0);
    expect(listener).not.toHaveBeenCalled();
    expect(view.getSnapshot().state).toBe(told);
    event('one', '4', 'status', { status, state: { ...live, freshness: 'stale' } });
    frame?.(0);
    expect(listener).toHaveBeenCalledTimes(1);
    expect(view.getSnapshot().state).toEqual({ ...live, freshness: 'stale' });
    view.close();
  });

  it('is `loading` while a snapshot is awaited again, as of the time the host last confirmed the rows it holds, and says nothing of what the host told before', async () => {
    const view = await openTargetView('plugin', request);
    event('one', '1', 'snapshot', { records: [record('a')] });
    event('one', '2', 'snapshotEnd', { status, state: { ...live, truncated: 'limit' } });
    event('one', '9', 'changes', { upserts: [record('lost')] });
    expect(view.getSnapshot().state).toEqual({
      phase: 'loading',
      freshness: 'stale',
      coverage: 'unknown',
      asOf: live.asOf,
      heldCoverage: 'partial',
      source: live.source,
    });
    event('one', '1', 'reset', {
      reset: { reason: 'resync', message: 'The host asks for a new snapshot.' },
    });
    expect(view.getSnapshot().state.phase).toBe('loading');
    event('two', '1', 'snapshot', { records: [record('b')] });
    event('two', '2', 'snapshotEnd', { status, state: live });
    expect(view.getSnapshot().state).toEqual(live);
    view.close();
  });

  it("is `denied` once access lapsed, whatever the host said before and with the host's sentence, and the rows are gone", async () => {
    const view = await openTargetView('plugin', request);
    event('one', '1', 'snapshot', { records: [record('a')] });
    event('one', '2', 'snapshotEnd', { status, state: live });
    event('one', '3', 'status', {
      status: {
        ...status,
        state: 'failed',
        count: { kind: 'unknown' },
        error: { code: 'GRANT_DENIED', title: '', message: 'private text' },
      },
    });
    expect(view.getSnapshot().state).toEqual({
      phase: 'denied',
      freshness: 'stale',
      coverage: 'unknown',
      source: live.source,
      error: { code: 'FORBIDDEN', class: 'denied', message: 'Access to this data was refused.' },
    });
    expect(view.recordCount()).toBe(0);
    view.close();
  });

  it('says nothing of how much there was once a failed sync let the rows go', async () => {
    const view = await openTargetView('plugin', request);
    event('one', '1', 'snapshot', { records: [record('a')] });
    event('one', '2', 'snapshotEnd', { status, state: live });
    event('one', '1', 'reset', {
      reset: { reason: 'resync', message: 'The host asks for a new snapshot.' },
    });
    event('two', '1', 'snapshotEnd', {
      status: {
        ...status,
        state: 'failed',
        error: { code: 'sourceViewSyncFailed', title: '', message: 'private text' },
      },
      viewSyncFailed: true,
    } as Partial<ViewDataEvent>);
    expect(view.recordCount()).toBe(0);
    expect(view.getSnapshot().state.phase).toBe('failed');
    expect(view.getSnapshot().state.heldCoverage).toBeUndefined();
    view.close();
  });

  it('is `idle` once the host closed the view', async () => {
    const view = await openTargetView('plugin', request);
    event('one', '1', 'snapshot', { records: [record('a')] });
    event('one', '2', 'snapshotEnd', { status, state: live });
    event('one', '1', 'reset', { reset: { reason: 'closed', message: 'closed' } });
    expect(view.getSnapshot().state).toMatchObject({
      phase: 'idle',
      freshness: 'stale',
      coverage: 'unknown',
      asOf: live.asOf,
    });
    view.close();
  });
});

describe('the rows of a source view whose snapshot is still read', () => {
  const live = {
    phase: 'ready',
    freshness: 'live',
    coverage: 'complete',
    asOf: '2026-12-20T09:00:05Z',
    source: { owner: 'sessions', key: 'audience:digest' },
  } as const;
  const some = {
    phase: 'loading',
    freshness: 'stale',
    coverage: 'partial',
    source: live.source,
  } as const;
  const reading = {
    state: 'snapshotting',
    mode: 'snapshotAndUpdates',
    count: { kind: 'unknown' },
  } as const;
  const first = (rows: string[], generation = 'one') =>
    event(generation, '1', 'snapshot', { records: rows.map(record), status: reading, state: some });
  const keys = (view: Awaited<ReturnType<typeof openTargetView>>) => [
    ...view.getSnapshot().records.keys(),
  ];

  it('are shown from the first chunk, as some of the rows, and the whole list is shown once, when the snapshot ends', async () => {
    const view = await openTargetView('plugin', request);
    first(['a', 'b']);
    expect(keys(view)).toEqual(['a', 'b']);
    expect(view.getSnapshot()).toMatchObject({ complete: false, state: some });
    expect(view.getSnapshot().readableGeneration).toBeUndefined();
    const shown = view.getSnapshot();

    event('one', '2', 'snapshot', { records: [record('c')] });
    event('one', '3', 'snapshot', { records: [record('d')] });
    expect(view.getSnapshot()).toBe(shown);
    event('one', '4', 'snapshotEnd', { status, state: live });
    expect(keys(view)).toEqual(['a', 'b', 'c', 'd']);
    expect(view.getSnapshot().records.get('a')).toBe(shown.records.get('a'));
    expect(view.getSnapshot()).toMatchObject({ complete: true, state: live });
    view.close();
  });

  it('are staged and not shown over the rows of a snapshot that ended', async () => {
    const view = await openTargetView('plugin', request);
    event('one', '1', 'snapshot', { records: [record('a')] });
    event('one', '2', 'snapshotEnd', { status, state: live });
    event('one', '3', 'reset', { reset: { reason: 'sourceReset', message: 'Source refreshed.' } });
    first(['b'], 'two');
    expect(keys(view)).toEqual(['a']);
    event('two', '2', 'snapshotEnd', { status, state: live });
    expect(keys(view)).toEqual(['b']);
    view.close();
  });

  it('are taken back by a reset, and told again', async () => {
    const view = await openTargetView('plugin', request);
    event('one', '1', 'snapshot', {
      records: [{ ...record('a'), addressKey: 'address' }],
      status: reading,
      state: some,
    });
    event('one', '2', 'snapshot', { records: [{ ...record('b'), addressKey: 'staged' }] });
    event('one', '3', 'reset', {
      reset: { reason: 'sourceReset', message: 'Source continuity lost.' },
    });
    expect(view.recordCount()).toBe(0);
    expect(view.getSnapshot().state).toMatchObject({ phase: 'loading', coverage: 'unknown' });
    expect(mocks.release.mock.calls).toEqual([['address'], ['staged']]);
    first(['c'], 'two');
    expect(keys(view)).toEqual(['c']);
    view.close();
  });

  it('keep their visuals when they are read again after a sync that failed', async () => {
    const listed = (key: string) => ({ ...record(key), addressKey: `address-${key}` });
    const view = await openTargetView('plugin', request);
    const sync = Promise.withResolvers<void>();
    mocks.sync.mockReturnValueOnce(sync.promise);
    event('one', '1', 'snapshot', { records: [listed('a')], status: reading, state: some });
    event('one', '3', 'snapshot', { records: [listed('c')] });
    sync.reject(new Error('Sync command failed'));
    await Promise.resolve();
    expect(view.getSnapshot().status?.state).toBe('failed');

    await view.refresh();
    event('one', '4', 'reset', { reset: { reason: 'sourceReset', message: 'Source refreshed.' } });
    mocks.release.mockClear();
    event('two', '1', 'snapshot', { records: [listed('b')], status: reading, state: some });
    event('two', '2', 'snapshotEnd', { status, state: live });
    expect(keys(view)).toEqual(['b']);
    expect(mocks.release).not.toHaveBeenCalled();
    view.close();
    expect(mocks.release.mock.calls).toEqual([['address-b']]);
  });

  it("go with the access of their reader: a denial is terminal, and the state is the host's words for it", async () => {
    const view = await openTargetView('plugin', request);
    first(['a', 'b']);
    event('one', '2', 'reset', {
      reset: { reason: 'sourceReset', message: 'Source access was lost.' },
    });
    event('two', '1', 'snapshotEnd', {
      status: {
        ...status,
        state: 'failed',
        count: { kind: 'unknown' },
        error: { code: 'FORBIDDEN', title: '', message: 'private text' },
      },
      state: {
        phase: 'denied',
        freshness: 'stale',
        coverage: 'unknown',
        source: live.source,
        error: { code: 'FORBIDDEN', class: 'denied', message: 'Access to this data was refused.' },
      },
    });
    expect(view.recordCount()).toBe(0);
    expect(view.getSnapshot().state).toMatchObject({
      phase: 'denied',
      error: { code: 'FORBIDDEN' },
    });
    reconnect();
    expect(mocks.open).toHaveBeenCalledOnce();
    view.close();
  });

  it('go when the host closes the view, without a denial, and the view opens again', async () => {
    useTimers();
    const view = await openTargetView('plugin', request);
    try {
      event('one', '1', 'snapshot', {
        records: [{ ...record('a'), addressKey: 'address' }],
        status: reading,
        state: some,
      });
      const listener = vi.fn();
      view.subscribe(listener);
      event('one', '2', 'reset', { reset: { reason: 'closed', message: 'Source view closed.' } });
      expect(listener).toHaveBeenCalledOnce();
      expect(view.getSnapshot().state).toMatchObject({ phase: 'idle', coverage: 'unknown' });
      expect(view.getSnapshot().status).toMatchObject({
        state: 'closed',
        count: { kind: 'unknown' },
      });
      expect(view.recordCount()).toBe(0);
      expect(mocks.release.mock.calls).toEqual([['address']]);

      mocks.open.mockResolvedValueOnce({
        viewId: 'new-view',
        mode: reading.mode,
        pullCursor: 'new-cursor',
        target: request.target,
      });
      reconnect();
      await vi.advanceTimersByTimeAsync(0);
      expect(mocks.sync.mock.calls).toEqual([['view'], ['new-view']]);
      event('fresh', '1', 'snapshot', { viewId: 'new-view', records: [record('fresh')] });
      event('fresh', '2', 'snapshotEnd', { viewId: 'new-view', status, state: live });
      expect(view.getSnapshot().state).toEqual(live);
      expect(keys(view)).toEqual(['fresh']);
    } finally {
      await view.close();
    }
  });

  it('go when the window connects again, and the view that replaces theirs starts from none', async () => {
    useTimers();
    const view = await openTargetView('plugin', request);
    try {
      first(['a']);
      mocks.open.mockResolvedValueOnce({
        viewId: 'new-view',
        mode: reading.mode,
        pullCursor: 'new-cursor',
        target: request.target,
      });
      reconnect();
      expect(view.recordCount()).toBe(0);
      expect(view.getSnapshot().state.phase).toBe('loading');
      await vi.advanceTimersByTimeAsync(0);
      event('fresh', '1', 'snapshot', {
        viewId: 'new-view',
        records: [record('b')],
        status: reading,
        state: some,
      });
      expect(keys(view)).toEqual(['b']);
    } finally {
      await view.close();
    }
  });
});

describe("a source view's record count", () => {
  it('is how many records the view lists now, read without handing out a snapshot', async () => {
    const view = await openTargetView('plugin', request);
    expect(view.recordCount()).toBe(0);
    event('one', '1', 'snapshot', { records: [record('a'), record('b')] });
    // staged members are not listed yet
    expect(view.recordCount()).toBe(0);
    event('one', '2', 'snapshotEnd', { status });
    expect(view.recordCount()).toBe(2);
    event('one', '3', 'changes', {
      upserts: [record('c')],
      removes: [{ key: 'a', addressKey: 'a' }],
    });
    expect(view.recordCount()).toBe(2);
    event('one', '4', 'changes', {
      removes: [
        { key: 'b', addressKey: 'b' },
        { key: 'c', addressKey: 'c' },
      ],
    });
    expect(view.recordCount()).toBe(0);
    expect(view.recordCount()).toBe(view.getSnapshot().records.size);
    view.close();
  });

  it('is zero once a failure leaves the view listing none', async () => {
    const view = await openTargetView('plugin', request);
    event('one', '1', 'snapshot', { records: [record('protected')] });
    event('one', '2', 'snapshotEnd', { status });
    expect(view.recordCount()).toBe(1);
    event('one', '3', 'status', {
      status: {
        ...status,
        state: 'failed',
        count: { kind: 'unknown' },
        error: { code: 'GRANT_DENIED', title: '', message: 'Source session failed.' },
      },
    });
    expect(view.recordCount()).toBe(0);
    expect(view.recordCount()).toBe(view.getSnapshot().records.size);
    view.close();
  });
});
