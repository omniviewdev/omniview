import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { HostRecord, HostSourceViewBatch, HostSourceViewEvent, HostSourceViewRequest } from './host';

const mocks = vi.hoisted(() => ({
  on: vi.fn(), off: vi.fn(), open: vi.fn(), sync: vi.fn(), pull: vi.fn(), refresh: vi.fn(), close: vi.fn(), admit: vi.fn(), hold: vi.fn(), release: vi.fn(),
  onReconnect: vi.fn(), offReconnect: vi.fn(),
}));
vi.mock('@wailsio/runtime', async importOriginal => ({ ...(await importOriginal<object>()), Events: { On: mocks.on } }));
vi.mock('./client', () => ({
  OpenSourceView: mocks.open, SyncSourceView: mocks.sync, PullSourceViewEvents: mocks.pull,
  RefreshSourceView: mocks.refresh, CloseSourceView: mocks.close,
}));
vi.mock('../../eventsReconnect', () => ({ onEventsReconnect: mocks.onReconnect }));
vi.mock('../../visuals/host', () => ({ visualStore: { admit: mocks.admit, hold: mocks.hold, release: mocks.release } }));
import { openSourceView } from './sourceView';
import { setFrontendSpanRecorder, type FrontendSpanRecorder } from '../../telemetry/frontendSpans';

const request = { targetId: 'target', target: {}, updates: 'ifSupported' } as HostSourceViewRequest;
const status = { state: 'following', mode: 'snapshotAndUpdates', count: { kind: 'exact', value: '1' } } as const;
const record = (key: string) => ({ key }) as HostRecord;
let emit: (event: { data: HostSourceViewBatch }) => void;
let reconnect: () => void;
let frame: FrameRequestCallback | undefined;
/** What the host tells the window: one batch, the events of its views in the order they were made. */
const tell = (events: HostSourceViewEvent[]) => { emit({ data: { events } }); };
const event = (generation: string, sequence: string, kind: HostSourceViewEvent['kind'], extra: Partial<HostSourceViewEvent> = {}) => {
  tell([{ viewId: 'view', viewGeneration: generation, sequence, kind, ...extra }]);
};

beforeEach(() => {
  vi.clearAllMocks();
  frame = undefined;
  mocks.open.mockResolvedValue({ viewId: 'view', mode: 'snapshotAndUpdates' });
  mocks.sync.mockResolvedValue(undefined);
  mocks.refresh.mockResolvedValue(undefined);
  mocks.close.mockResolvedValue(undefined);
  mocks.on.mockImplementation((_topic, callback) => { emit = callback; return mocks.off; });
  mocks.onReconnect.mockImplementation((listener) => { reconnect = listener; return mocks.offReconnect; });
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => { frame = callback; return 1; });
  vi.stubGlobal('cancelAnimationFrame', vi.fn());
});
afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers(); });

// Fake timers would replace the stubbed requestAnimationFrame; keep the stub.
const useTimers = () => vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date', 'performance'] });

describe('source view spans', () => {
  afterEach(() => setFrontendSpanRecorder(null));
  it('records the initial snapshot and a sequence-gap resync with record counts', async () => {
    const records: Parameters<FrontendSpanRecorder>[] = [];
    setFrontendSpanRecorder((...args) => records.push(args));
    const view = await openSourceView('plugin', { ...request, target: { type: 'core::v1::Pod' } } as HostSourceViewRequest);
    event('one', '1', 'snapshot', { records: [record('a')] });
    event('one', '2', 'snapshotEnd', { status });
    expect(records[0][1]).toMatchObject({ mode: 'snapshot', reason: 'initial', records: 1, plugin_id: 'plugin', resource_type: 'core::v1::Pod', outcome: 'success' });
    event('one', '9', 'changes', { upserts: [record('b')] });
    event('two', '1', 'snapshot', { records: [record('a')] });
    event('two', '2', 'snapshotEnd', { status });
    expect(records[1][1]).toMatchObject({ mode: 'resync', reason: 'sequence_gap', attempt: 1, records: 1, outcome: 'success' });
    view.close();
  });

  it('records a failed open without the error text', async () => {
    const records: Parameters<FrontendSpanRecorder>[] = [];
    setFrontendSpanRecorder((...args) => records.push(args));
    mocks.open.mockRejectedValue({ code: 'UNAVAILABLE', title: 't', message: 'token=abc123' });
    await expect(openSourceView('plugin', request)).rejects.toBeDefined();
    expect(records[0][1]).toMatchObject({ mode: 'snapshot', reason: 'initial', outcome: 'failure', error_class: 'UNAVAILABLE' });
    expect(JSON.stringify(records)).not.toContain('abc123');
  });
});

describe('source views', () => {
  it('attaches before sync and atomically swaps staged snapshots', async () => {
    const view = await openSourceView('plugin', request);
    expect(mocks.on.mock.invocationCallOrder[0]).toBeLessThan(mocks.sync.mock.invocationCallOrder[0]);
    const listener = vi.fn();
    view.subscribe(listener);
    event('one', '1', 'snapshot', { records: [record('a')] });
    expect(view.getSnapshot().records.size).toBe(0);
    event('one', '2', 'snapshotEnd', { status });
    expect([...view.getSnapshot().records.keys()]).toEqual(['a']);
    expect(view.getSnapshot().complete).toBe(true);
    event('one', '3', 'changes', { upserts: [record('b')], removes: [{ key: 'a', addressKey: 'a' }] });
    expect([...view.getSnapshot().records.keys()]).toEqual(['b']);
    expect(view.getSnapshot().event?.kind).toBe('changes');
    expect(listener).not.toHaveBeenCalled();
    frame?.(0);
    expect(listener).toHaveBeenCalledTimes(1);
    view.close();
  });

  it('publishes complete selected bodies with format-only metadata and the original optimistic revision', async () => {
    const selected: HostRecord = {
      key: 'host-key', addressKey: 'host-address', targetId: 'host-target', route: { connection: 'route' },
      record: {
        reference: { address: { provider: 'provider', authority: 'authority', type: 'opaque/type', scope: [], id: 'selected' }, incarnation: 'native-instance' },
        representation: { id: 'native', revision: 'format-1' },
        body: { kind: 'map', value: {
          offscreen: { kind: 'string', value: 'full-selected-field' },
          wide: { kind: 'uint64', value: '18446744073709551615' },
          zero: { kind: 'double', value: -0 },
        } },
        coverage: { kind: 'complete', paths: [] },
        sourceRevision: 'native-optimistic-7',
      },
    };
    const view = await openSourceView('plugin', request);
    event('one', '1', 'snapshot', { records: [selected] });
    expect(view.getSnapshot().complete).toBe(false);
    expect(view.getSnapshot().records.size).toBe(0);
    event('one', '2', 'snapshotEnd', { status });
    const published = view.getSnapshot().records.get(selected.key);
    expect(published).toBe(selected);
    expect(published?.record.body).toEqual(selected.record.body);
    expect(published?.record.sourceRevision).toBe('native-optimistic-7');
    expect(Object.keys(published!.record.representation)).toEqual(['id', 'revision']);
    expect(view.getSnapshot().complete).toBe(true);
    view.close();
  });

  it('hands each record\'s visuals to the window\'s store before the view tells its readers, and only when they changed', async () => {
    const visuals = { self: { id: 7, icon: 'layers' } };
    const pod = (key: string, phase: string, withVisuals = true): HostRecord => ({
      key, addressKey: `address-${key}`, targetId: 'target', route: { connection: 'route' },
      record: { reference: { address: { provider: 'p', authority: 'a', type: 't', scope: [], id: key } }, representation: { id: 'native', revision: '1' },
        body: { kind: 'map', value: { phase: { kind: 'string', value: phase } } }, coverage: { kind: 'complete', paths: [] } },
      ...(withVisuals ? { visuals: { self: { ...visuals.self } } } : {}),
    });
    const view = await openSourceView('plugin', request);
    const listener = vi.fn();
    view.subscribe(listener);
    event('one', '1', 'snapshot', { records: [pod('a', 'Running'), pod('b', 'Running', false)] });
    event('one', '2', 'snapshotEnd', { status });
    expect(mocks.admit.mock.calls).toEqual([['address-a', visuals], ['address-b', undefined]]);
    expect(mocks.hold.mock.calls).toEqual([['address-a'], ['address-b']]);
    expect(listener).not.toHaveBeenCalled();

    // A status-only change shares the record's unchanged visuals: nothing reaches the store.
    mocks.admit.mockClear();
    const held = view.getSnapshot().records.get('a');
    event('one', '3', 'changes', { upserts: [pod('a', 'Pending')] });
    expect(view.getSnapshot().records.get('a')).not.toBe(held);
    expect(view.getSnapshot().records.get('a')?.visuals).toBe(held?.visuals);
    expect(mocks.admit).not.toHaveBeenCalled();

    event('one', '4', 'changes', { upserts: [pod('a', 'Pending', false)], removes: [{ key: 'b', addressKey: 'address-b' }] });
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
    const view = await openSourceView('plugin', request);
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
    const view = await openSourceView('plugin', request);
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

    event('partial', '3', 'reset', { reset: { reason: 'sourceReset', message: 'Source refreshed' } });
    event('fresh', '1', 'snapshot', { records: [record('fresh')] });
    event('fresh', '2', 'snapshotEnd', { status });
    expect([...view.getSnapshot().records.keys()]).toEqual(['fresh']);
    expect(view.getSnapshot().readableGeneration).toBe('fresh');
    view.close();
  });

  it('lets go of the visuals of every record, listed or staged, once a failure leaves the view listing none', async () => {
    const listed = (key: string) => ({ key, addressKey: `address-${key}` }) as HostRecord;
    const view = await openSourceView('plugin', request);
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
    const view = await openSourceView('plugin', request);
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
    const view = await openSourceView('plugin', request);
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
    const view = await openSourceView('plugin', request);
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
    const view = await openSourceView('plugin', request);
    event('initial', '1', 'snapshot', { records: [record('retained')] });
    event('initial', '2', 'snapshotEnd', { status });
    expect(view.getSnapshot().readableGeneration).toBe('initial');

    const unavailable = { ...status, state: 'failed' as const, error: { code: 'UNAVAILABLE', title: '', message: 'Source unavailable' } };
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
    const view = await openSourceView('plugin', request);
    const seen: string[][] = [];
    view.subscribe(() => { seen.push([...view.getSnapshot().records.keys()]); });
    event('initial', '1', 'snapshot', { records: [record('protected')] });
    event('initial', '2', 'snapshotEnd', { status });
    frame?.(0);

    event('initial', '3', 'reset', { reset: { reason: 'sourceReset', message: 'Source reset' } });
    event('denied', '1', 'snapshotEnd', { status: {
      ...status, state: 'failed', count: { kind: 'unknown' }, error: { code: 'GRANT_DENIED', title: '', message: 'Source session failed.' },
    } });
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
    mocks.open.mockResolvedValueOnce({ viewId: 'view', mode: 'snapshot' });
    const view = await openSourceView('plugin', request);
    const finished = { state: 'finished', mode: 'snapshot', count: { kind: 'exact', value: '0' } } as const;
    event('finite', '1', 'status', { status: finished });
    expect(view.getSnapshot().readableGeneration).toBeUndefined();
    event('finite', '1', 'snapshotEnd', { status: finished });
    expect(view.getSnapshot().readableGeneration).toBe('finite');
    expect(view.getSnapshot().records.size).toBe(0);
    view.close();
  });

  describe('record identity', () => {
    // The record's content is its target id; `record` above carries a key only.
    const versioned = (key: string, version: number) => ({ key, targetId: `version-${version}` }) as HostRecord;
    const versionOf = (value: HostRecord | undefined) => value?.targetId;

    it('keeps every unchanged record and never modifies a map a reader holds', async () => {
      const view = await openSourceView('plugin', request);
      const [a, b, c] = [versioned('a', 1), versioned('b', 1), versioned('c', 1)];
      event('one', '1', 'snapshot', { records: [a, b, c] });
      event('one', '2', 'snapshotEnd', { status });
      const first = view.getSnapshot();
      // A delete in the middle must not disturb the records that follow it.
      event('one', '3', 'changes', { removes: [{ key: 'b', addressKey: 'b' }] });
      const second = view.getSnapshot();
      expect([...first.records.keys()]).toEqual(['a', 'b', 'c']);
      expect([...second.records.keys()]).toEqual(['a', 'c']);
      expect(second.records.get('a')).toBe(a);
      expect(second.records.get('c')).toBe(c);
      // The same content in a new object, and the removal of nothing, change no record. The event still counts.
      event('one', '4', 'changes', { upserts: [versioned('a', 1)], removes: [{ key: 'missing', addressKey: 'missing' }] });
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
      const view = await openSourceView('plugin', request);
      const listener = vi.fn();
      view.subscribe(listener);
      event('one', '1', 'snapshotEnd', { status });
      const before = view.getSnapshot();
      event('one', '2', 'changes', { upserts: [versioned('a', 1)] });
      event('one', '3', 'changes', { upserts: [versioned('b', 1)], removes: [{ key: 'a', addressKey: 'a' }] });
      event('one', '4', 'changes', { upserts: [versioned('a', 2)] });
      frame?.(0);
      expect(listener).toHaveBeenCalledTimes(1);
      const after = view.getSnapshot();
      expect(before.records.size).toBe(0);
      // A record deleted and recreated within one frame is a new entry at the end, as it is across frames.
      expect([...after.records].map(([key, value]) => [key, versionOf(value)])).toEqual([['b', 'version-1'], ['a', 'version-2']]);
      expect(after.event?.revision).toBe(4);
      const read = after.records;
      event('one', '5', 'changes', { upserts: [versioned('c', 1)] });
      expect(read.size).toBe(2);
      expect(view.getSnapshot().records.size).toBe(3);
      view.close();
    });

    it('keeps the objects of records a new generation repeats unchanged, by key rather than by position', async () => {
      const view = await openSourceView('plugin', request);
      const [a, b, c] = [versioned('a', 1), versioned('b', 1), versioned('c', 1)];
      event('one', '1', 'snapshot', { records: [a, b, c] });
      event('one', '2', 'snapshotEnd', { status });
      event('one', '3', 'reset', { reset: { reason: 'resync', message: 'resync' } });
      event('two', '1', 'snapshot', { records: [versioned('c', 1), versioned('a', 1), versioned('b', 2)] });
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
      const view = await openSourceView('plugin', request);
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
    const view = await openSourceView('plugin', request);
    const listener = vi.fn();
    const unsubscribe = view.subscribe(listener);
    unsubscribe();
    await view.refresh();
    expect(mocks.refresh).toHaveBeenCalledWith('plugin', 'view');
    event('one', '1', 'snapshotEnd', { status });
    view.close();
    view.close();
    frame?.(0);
    expect(listener).not.toHaveBeenCalled();
    expect(mocks.off).toHaveBeenCalledTimes(1);
    expect(mocks.close).toHaveBeenCalledTimes(1);
    expect(mocks.close).toHaveBeenCalledWith('plugin', 'view');
  });

  it('closes an opened view if initial sync fails', async () => {
    mocks.sync.mockRejectedValueOnce(new Error('sync failed'));
    await expect(openSourceView('plugin', request)).rejects.toThrow('sync failed');
    expect(mocks.off).toHaveBeenCalledTimes(1);
    expect(mocks.close).toHaveBeenCalledWith('plugin', 'view');
  });

  it('reopens a mounted view after reconnect and waits out a full realm', async () => {
    useTimers();
    const view = await openSourceView('plugin', request);
    const oldEvent = emit;
    event('old', '1', 'snapshot', { records: [record('old')] });
    event('old', '2', 'snapshotEnd', { status });
    mocks.open
      .mockRejectedValueOnce({ code: 'RESOURCE_LIMIT', title: 'Resource limit', message: 'No free window slot' })
      .mockResolvedValueOnce({ viewId: 'new-view', mode: 'snapshotAndUpdates' });

    reconnect();
    expect(view.getSnapshot().readableGeneration).toBeUndefined();
    oldEvent({ data: { events: [{ viewId: 'view', viewGeneration: 'old', sequence: '3', kind: 'changes', upserts: [record('late')] }] } });
    expect([...view.getSnapshot().records.keys()]).toEqual(['old']);
    await vi.advanceTimersByTimeAsync(100);
    expect(mocks.open.mock.calls).toEqual([['plugin', request], ['plugin', request], ['plugin', request]]);
    expect(mocks.sync.mock.calls).toEqual([['plugin', 'view'], ['plugin', 'new-view']]);
    event('reopened', '1', 'snapshot', { viewId: 'new-view', records: [record('fresh')] });
    event('reopened', '2', 'snapshotEnd', { viewId: 'new-view', status });
    expect([...view.getSnapshot().records.keys()]).toEqual(['fresh']);
    expect(view.getSnapshot().readableGeneration).toBe('reopened');

    await view.refresh();
    expect(mocks.refresh.mock.calls).toEqual([['plugin', 'new-view']]);
    view.close();
    expect(mocks.close.mock.calls).toEqual([['plugin', 'view'], ['plugin', 'new-view']]);
    expect(mocks.offReconnect).toHaveBeenCalledOnce();
  });

  it('reopens a missing view when a manual refresh discovers its retirement', async () => {
    const view = await openSourceView('plugin', request);
    mocks.refresh.mockRejectedValueOnce({ code: 'NOT_FOUND', title: 'Not found', message: 'Source view not found.' });
    mocks.open.mockResolvedValueOnce({ viewId: 'new-view', mode: 'snapshotAndUpdates' });

    await view.refresh();
    event('reopened', '1', 'snapshotEnd', { viewId: 'new-view', status });
    expect(view.getSnapshot().readableGeneration).toBe('reopened');
    view.close();
  });

  it('does not reuse rows or retry when the new socket is denied the source', async () => {
    useTimers();
    const view = await openSourceView('plugin', request);
    event('old', '1', 'snapshot', { records: [record('protected')] });
    event('old', '2', 'snapshotEnd', { status });
    mocks.open.mockRejectedValueOnce({ code: 'FORBIDDEN', title: 'Access denied', message: 'Source denied' });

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
    const view = await openSourceView('plugin', request);
    type Opened = { viewId: string; mode: 'snapshotAndUpdates' };
    const first = Promise.withResolvers<Opened>();
    const latest = Promise.withResolvers<Opened>();
    mocks.open.mockReturnValueOnce(first.promise).mockReturnValueOnce(latest.promise);

    reconnect();
    reconnect();
    first.resolve({ viewId: 'superseded', mode: 'snapshotAndUpdates' });
    await vi.advanceTimersByTimeAsync(0);
    expect(mocks.open).toHaveBeenCalledTimes(3);
    view.close();
    latest.resolve({ viewId: 'disposed', mode: 'snapshotAndUpdates' });
    await vi.advanceTimersByTimeAsync(0);

    expect(mocks.sync.mock.calls).toEqual([['plugin', 'view']]);
    expect(mocks.close.mock.calls).toEqual([['plugin', 'view'], ['plugin', 'superseded'], ['plugin', 'disposed']]);
  });

  describe('delivery coalescing', () => {
    const runFrame = () => {
      const callback = frame;
      frame = undefined;
      callback?.(0);
    };

    it('delivers the first event on the next frame', async () => {
      useTimers();
      const view = await openSourceView('plugin', request);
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
      const view = await openSourceView('plugin', request);
      const seen: string[][] = [];
      view.subscribe(() => { seen.push([...view.getSnapshot().records.keys()]); });
      event('one', '1', 'snapshotEnd', { status });
      runFrame();
      expect(seen).toHaveLength(1);

      for (let i = 0; i < 10; i++) event('one', String(i + 2), 'changes', { upserts: [record(`k${i}`)] });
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
      const view = await openSourceView('plugin', request);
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
      const view = await openSourceView('plugin', request);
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
      const view = await openSourceView('plugin', request);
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
      const view = await openSourceView('plugin', request);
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
      const view = await openSourceView('plugin', request);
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

  describe('the window\'s listener', () => {
    const opened = (viewId: string) => ({ viewId, mode: 'snapshotAndUpdates' as const });
    const open = async (viewId: string) => {
      mocks.open.mockResolvedValueOnce(opened(viewId));
      return openSourceView('plugin', request);
    };

    it('listens once to the window\'s one topic, for every view from the first to open until the last to close', async () => {
      const first = await open('first');
      const second = await open('second');
      expect(mocks.on).toHaveBeenCalledOnce();
      expect(mocks.on).toHaveBeenCalledWith('resource/source-views', expect.any(Function));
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
        { viewId: 'first', viewGeneration: 'a', sequence: '1', kind: 'snapshot', records: [record('f1')] },
        { viewId: 'second', viewGeneration: 'b', sequence: '1', kind: 'snapshot', records: [record('s1')] },
        { viewId: 'gone', viewGeneration: 'c', sequence: '1', kind: 'snapshot', records: [record('lost')] },
        { viewId: 'first', viewGeneration: 'a', sequence: '2', kind: 'snapshotEnd', status },
        { viewId: 'first', viewGeneration: 'a', sequence: '3', kind: 'changes', upserts: [record('f2')] },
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

    it('asks the host for the events held for a page when the topic comes with none, until it holds none, and tells each to its own view', async () => {
      useTimers();
      const first = await open('first');
      const second = await open('second');
      mocks.pull
        .mockResolvedValueOnce({ events: [
          { viewId: 'first', viewGeneration: 'a', sequence: '1', kind: 'snapshot', records: [record('f1')] },
          { viewId: 'second', viewGeneration: 'b', sequence: '1', kind: 'snapshot', records: [record('s1')] },
        ] })
        .mockResolvedValueOnce({ events: [
          { viewId: 'first', viewGeneration: 'a', sequence: '2', kind: 'snapshotEnd', status },
          { viewId: 'second', viewGeneration: 'b', sequence: '2', kind: 'snapshotEnd', status },
        ] })
        .mockResolvedValueOnce({});
      emit({ data: {} });
      await vi.advanceTimersByTimeAsync(0);
      expect(mocks.pull).toHaveBeenCalledTimes(3);
      expect([...first.getSnapshot().records.keys()]).toEqual(['f1']);
      expect([...second.getSnapshot().records.keys()]).toEqual(['s1']);
      first.close();
      second.close();
    });

    it('asks once more when a notice comes while it is asking, so that no event is left, and never asks twice at once', async () => {
      useTimers();
      const view = await open('first');
      const answer = Promise.withResolvers<HostSourceViewBatch>();
      mocks.pull.mockReturnValueOnce(answer.promise).mockResolvedValue({});
      emit({ data: {} });
      emit({ data: {} });
      emit({ data: {} });
      expect(mocks.pull).toHaveBeenCalledTimes(1);
      answer.resolve({});
      await vi.advanceTimersByTimeAsync(0);
      expect(mocks.pull).toHaveBeenCalledTimes(2);
      view.close();
    });

    it('does not hide a failure to ask, and asks again at the next notice', async () => {
      useTimers();
      const view = await open('first');
      const failure = new Error('the host could not be asked');
      const rethrown = vi.fn();
      vi.stubGlobal('queueMicrotask', rethrown);
      mocks.pull.mockRejectedValueOnce(failure).mockResolvedValueOnce({});
      emit({ data: {} });
      await vi.advanceTimersByTimeAsync(0);
      expect(rethrown).toHaveBeenCalledOnce();
      expect(rethrown.mock.calls[0][0]).toThrow(failure);
      emit({ data: {} });
      await vi.advanceTimersByTimeAsync(0);
      expect(mocks.pull).toHaveBeenCalledTimes(2);
      view.close();
    });

    it('does not let a view that fails on an event keep the others of its batch from theirs, and does not hide the failure', async () => {
      const first = await open('first');
      const second = await open('second');
      const failure = new Error('a reader that broke');
      first.subscribe(() => { throw failure; });
      const rethrown = vi.fn();
      vi.stubGlobal('queueMicrotask', rethrown);
      // The loss of access reaches the readers of a view at once, so the reader that throws does so inside the event.
      const denied = { ...status, state: 'failed', count: { kind: 'unknown' }, error: { code: 'GRANT_DENIED', title: '', message: 'Source session failed.' } } as const;
      tell([
        { viewId: 'first', viewGeneration: 'a', sequence: '1', kind: 'snapshotEnd', status: denied },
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

describe('a source view\'s record count', () => {
  it('is how many records the view lists now, read without handing out a snapshot', async () => {
    const view = await openSourceView('plugin', request);
    expect(view.recordCount()).toBe(0);
    event('one', '1', 'snapshot', { records: [record('a'), record('b')] });
    // staged members are not listed yet
    expect(view.recordCount()).toBe(0);
    event('one', '2', 'snapshotEnd', { status });
    expect(view.recordCount()).toBe(2);
    event('one', '3', 'changes', { upserts: [record('c')], removes: [{ key: 'a', addressKey: 'a' }] });
    expect(view.recordCount()).toBe(2);
    event('one', '4', 'changes', { removes: [{ key: 'b', addressKey: 'b' }, { key: 'c', addressKey: 'c' }] });
    expect(view.recordCount()).toBe(0);
    expect(view.recordCount()).toBe(view.getSnapshot().records.size);
    view.close();
  });

  it('is zero once a failure leaves the view listing none', async () => {
    const view = await openSourceView('plugin', request);
    event('one', '1', 'snapshot', { records: [record('protected')] });
    event('one', '2', 'snapshotEnd', { status });
    expect(view.recordCount()).toBe(1);
    event('one', '3', 'status', { status: { ...status, state: 'failed', count: { kind: 'unknown' }, error: { code: 'GRANT_DENIED', title: '', message: 'Source session failed.' } } });
    expect(view.recordCount()).toBe(0);
    expect(view.recordCount()).toBe(view.getSnapshot().records.size);
    view.close();
  });
});
