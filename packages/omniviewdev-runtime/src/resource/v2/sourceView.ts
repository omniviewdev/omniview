import { replaceEqualDeep } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import { parseAppError } from '../../errors/parseAppError';
import { onEventsReconnect } from '../../eventsReconnect';
import { classifyFrontendError, recordFrontendSpan } from '../../telemetry/frontendSpans';
import { CloseSourceView, OpenSourceView, PullSourceViewEvents, RefreshSourceView, SyncSourceView } from './client';
import { CollectionRootSource } from './extensionRoot';
import type { HostRecord, HostRecordRemoval, HostSourceStatus, HostSourceViewBatch, HostSourceViewEvent, HostSourceViewOpened, HostSourceViewRequest } from './host';
import { membershipFailureFromStatus, openSourceDenial, retiredSourceSnapshots, sourceSyncFailure, unknownSourceCount, type SourceMembershipFailure } from './sourceViewFailure';
import { visualStore } from '../../visuals/host';

export interface SourceViewSnapshot {
  viewGeneration?: string;
  /** Generation whose current records were settled at a readable boundary. */
  readonly readableGeneration?: string;
  /**
   * Current records by host key. A map handed out here is never modified afterwards. A record that a
   * later snapshot repeats unchanged is the same object, so a reader can tell which records moved.
   */
  records: ReadonlyMap<string, HostRecord>;
  status?: HostSourceStatus;
  complete: boolean;
  /** Changes relevant to consumers that invalidate derived caches. */
  event?: { kind: 'snapshotEnd' | 'changes' | 'reset'; revision: number };
}

// ReadonlyMap alone does not hide a Map's mutators at run time. Never expose the native
// membership index (including through forEach's third argument) or copy its rows for a reader.
class PublishedRecords implements ReadonlyMap<string, HostRecord> {
  readonly #rows: ReadonlyMap<string, HostRecord>;
  constructor(rows: ReadonlyMap<string, HostRecord>) { this.#rows = rows; }
  get size() { return this.#rows.size; }
  get(key: string) { return this.#rows.get(key); }
  has(key: string) { return this.#rows.has(key); }
  keys() { return this.#rows.keys(); }
  values() { return this.#rows.values(); }
  entries() { return this.#rows.entries(); }
  [Symbol.iterator]() { return this.#rows[Symbol.iterator](); }
  forEach(callback: (value: HostRecord, key: string, map: ReadonlyMap<string, HostRecord>) => void, thisArg?: unknown) {
    this.#rows.forEach((value, key) => callback.call(thisArg, value, key, this));
  }
}

export interface SourceViewClient {
  readonly mode: HostSourceViewOpened['mode'];
  subscribe(listener: () => void): () => void;
  getSnapshot(): SourceViewSnapshot;
  /** How many records the view lists now. Unlike `getSnapshot()` it hands nothing out, so the next change still edits the records in place instead of copying them all. */
  recordCount(): number;
  refresh(): Promise<void>;
  close(): void;
}

type SyncReason = 'initial' | 'sequence_gap' | 'reset_required' | 'binding_changed' | 'reconnect' | 'exhausted' | 'other';

// Private to the host event stream. The provider only controls its status.
type NativeSourceViewEvent = HostSourceViewEvent & { viewSyncFailed?: true };

/**
 * The one topic the window hears its views on. The host tells a native window the events of every view it holds, as a batch and in the order the views made them, at most once in
 * 100 ms, and tells no other window: the views are told apart here, by the id they were opened with, and nothing here waits between one delivery and the next. A page of a browser
 * cannot be told alone, so the host sends it the topic with no events, to say that some are held, and the page reads its own (`pullViews`).
 */
const SOURCE_VIEWS_TOPIC = 'resource/source-views';

/** The views of this window that listen, by id. */
const viewListeners = new Map<string, (event: NativeSourceViewEvent) => void>();
let stopListening: (() => void) | undefined;
let pulling = false;
let pullAgain = false;

/** Tells each view its own events of a batch. A view that fails to take an event of its own does not keep the others of its batch from theirs. */
function tellViews(events: readonly HostSourceViewEvent[]) {
  for (const event of events) {
    try {
      viewListeners.get(event.viewId)?.(event as NativeSourceViewEvent);
    } catch (error) {
      queueMicrotask(() => { throw error; });
    }
  }
}

/**
 * Asks the host for the events it holds for this page, until it holds none. One pull runs at a time: a notice that comes while it runs makes it ask once more when it is done, so that
 * the events that came after the last answer are not left.
 */
async function pullViews() {
  if (pulling) {
    pullAgain = true;
    return;
  }
  pulling = true;
  try {
    do {
      pullAgain = false;
      for (let batch = await PullSourceViewEvents(); batch.events?.length; batch = await PullSourceViewEvents()) tellViews(batch.events);
    } while (pullAgain);
  } catch (error) {
    queueMicrotask(() => { throw error; });
  } finally {
    pulling = false;
  }
}

/** Makes the view hear its own events. The window listens for the topic once: from the first view that listens until the last that stops. */
function listenToView(viewId: string, listener: (event: NativeSourceViewEvent) => void): () => void {
  viewListeners.set(viewId, listener);
  stopListening ??= Events.On(SOURCE_VIEWS_TOPIC, ({ data }) => {
    const events = (data as HostSourceViewBatch | null)?.events;
    if (events) tellViews(events);
    else void pullViews();
  });
  return () => {
    if (viewListeners.get(viewId) === listener) viewListeners.delete(viewId);
    if (viewListeners.size === 0) {
      stopListening?.();
      stopListening = undefined;
    }
  };
}

const emptyMembers: ReadonlyMap<string, HostRecord> = new Map();
// A replacement can wait for the old socket's realm slot to retire.
const reopenDelays = [100, 200, 400, 800, 1600];
const openViews = new Set<SourceViewClient>();
if (typeof window !== 'undefined') {
  window.addEventListener('beforeunload', () => {
    for (const view of openViews) view.close();
  });
}

export async function openSourceView(pluginID: string, request: HostSourceViewRequest): Promise<SourceViewClient> {
  const resourceType = request.target.type;
  const { targetId, target: { provider, authority } } = request;
  const connection = request.target.route?.connection;
  const openStart = Date.now();
  let opened: HostSourceViewOpened;
  try {
    opened = await OpenSourceView(pluginID, request);
  } catch (error) {
    recordSync('snapshot', 'initial', openStart, error);
    throw openSourceDenial(error) ?? error;
  }
  let roots: CollectionRootSource | undefined;
  let witnessedGeneration: string | undefined;
  /** The synchronization in flight: a snapshot, resync or reset ends at the next snapshotEnd. */
  let pending: { mode: 'snapshot' | 'resync' | 'reset'; reason: SyncReason; start: number; attempt?: number } | undefined =
    { mode: 'snapshot', reason: 'initial', start: openStart };
  function recordSync(mode: 'snapshot' | 'resync' | 'reset', reason: SyncReason, start: number, error?: unknown, extra: { records?: number; attempt?: number } = {}) {
    const failedWith = error === undefined ? undefined : classifyFrontendError(error);
    const outcome = failedWith === undefined ? 'success' : failedWith === 'canceled' ? 'canceled' : 'failure';
    recordFrontendSpan('frontend.source_view.sync', {
      mode, reason, plugin_id: pluginID, resource_type: resourceType, outcome,
      ...(failedWith === undefined ? {} : { error_class: failedWith }),
      ...(extra.records === undefined ? {} : { records: extra.records }),
      ...(extra.attempt === undefined ? {} : { attempt: extra.attempt }),
    }, start, Date.now(), outcome === 'failure');
  }
  function beginSync(mode: 'resync' | 'reset', reason: SyncReason, attempt?: number) {
    pending = { mode, reason, start: Date.now(), attempt };
  }
  function endSync(error?: unknown, records?: number) {
    if (!pending) return;
    const { mode, reason, start, attempt } = pending;
    pending = undefined;
    recordSync(mode, reason, start, error, { records, attempt });
  }
  let snapshot: SourceViewSnapshot = { records: new Map(), complete: false };
  let published: SourceViewSnapshot | undefined;
  let publishedRecords: PublishedRecords | undefined;
  /** The current records while no reader has received them yet: the only map a patch may edit in place. */
  let writable: Map<string, HostRecord> | undefined;
  let staging: Map<string, HostRecord> | undefined;
  let generation: string | undefined;
  let rejectedGeneration: string | undefined;
  let sequence = BigInt(0);
  let awaitingGeneration = true;
  let closed = false;
  let failed = false;
  let revision = 0;
  let frame: number | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let attempts: number[] = [];
  const listeners = new Set<() => void>();
  let membershipFailure: SourceMembershipFailure | undefined;
  let unsubscribe: (() => void) | undefined;
  let reconnectVersion = 0;
  let recovery: Promise<void> | undefined;
  let wakeRetry: (() => void) | undefined;

  function notify(immediate: boolean) {
    // A view nobody listens to (a released one that lingers keeps following its source) has nothing to deliver and schedules nothing: whoever subscribes next reads the snapshot it finds, and every reader does so when it subscribes.
    if (closed || listeners.size === 0 || (!immediate && (frame !== undefined || timer !== undefined))) return;
    const deliver = () => {
      frame = undefined;
      timer = undefined;
      if (closed) return;
      for (const listener of listeners) listener();
    };
    if (immediate) {
      if (frame !== undefined && typeof cancelAnimationFrame === 'function') cancelAnimationFrame(frame);
      clearTimeout(timer);
      deliver();
      return;
    }
    if (typeof requestAnimationFrame === 'function') frame = requestAnimationFrame(deliver);
    else timer = setTimeout(deliver, 0);
  }

  function update(patch: Partial<SourceViewSnapshot>, kind?: 'snapshotEnd' | 'changes' | 'reset', viewSyncFailed = false) {
    const priorFailure = membershipFailure;
    const failure = membershipFailureFromStatus(patch.status, viewSyncFailed);
    if (failure && (failure.kind === 'access' || !priorFailure)) membershipFailure = failure;
    const status = patch.status;
    const following = status?.mode === 'snapshotAndUpdates' && status.state === 'following' && !status.error;
    const finished = status?.mode === 'snapshot' && status.state === 'finished' && !status.error;
    const healthyBoundary = kind === 'snapshotEnd' && (following || finished);
    if (healthyBoundary) membershipFailure = undefined;
    if (membershipFailure) {
      // Only an accepted healthy boundary can reestablish membership after access or sync loss.
      writable = undefined;
      patch.records = emptyMembers;
      releaseHeld();
      if (status) patch.status = {
        ...status, error: failure?.statusError ?? status.error,
        count: unknownSourceCount, continuity: undefined, coverage: undefined,
      };
    }
    published = undefined;
    if (patch.records && patch.records !== snapshot.records) publishedRecords = undefined;
    if (patch.status) Object.freeze(patch.status);
    // Wire snapshots can replay retained members while the native source is down. Only the
    // status on the accepted boundary can certify its members; a later status alone cannot.
    const receipt = kind === 'snapshotEnd'
      ? { readableGeneration: healthyBoundary ? generation : undefined }
      : kind === 'reset' || membershipFailure || (status && !following && !finished) ? { readableGeneration: undefined } : undefined;
    snapshot = { ...snapshot, ...patch, ...receipt, ...(kind ? { event: { kind, revision: ++revision } } : {}) };
    if (roots) {
      // Extension action provenance also stays retired while an explicit refresh is requested.
      if (kind === 'reset' || membershipFailure || (status && !following)) witnessedGeneration = undefined;
      else if (kind === 'snapshotEnd') witnessedGeneration = generation;
      roots.publish(witnessedGeneration, witnessedGeneration ? snapshot.records : undefined);
    }
    // An immediate recovery must not coalesce away an access withdrawal.
    notify(membershipFailure !== undefined && membershipFailure !== priorFailure);
  }

  function fail(message: string, cause: unknown = new Error('source view sync failed')) {
    if (closed || failed) return;
    failed = true;
    staging = undefined;
    endSync(cause);
    update({ status: {
      ...snapshot.status,
      state: 'failed',
      mode: snapshot.status?.mode ?? opened.mode,
      count: unknownSourceCount,
      error: { code: sourceSyncFailure, title: 'Source view synchronization failed', message },
    } }, undefined, true);
  }

  function resync(reason: SyncReason = 'sequence_gap') {
    if (closed || failed || !unsubscribe) return;
    staging = undefined;
    awaitingGeneration = true;
    witnessedGeneration = undefined;
    if (snapshot.readableGeneration !== undefined) update({ readableGeneration: undefined });
    else roots?.publish();
    const now = Date.now();
    attempts = attempts.filter(time => now - time < 10_000);
    if (attempts.length >= 3) {
      recordFrontendSpan('frontend.source_view.sync', {
        mode: 'resync', reason: 'exhausted', plugin_id: pluginID, resource_type: resourceType,
        outcome: 'failure', error_class: 'other', attempt: attempts.length,
      }, now, now, true);
      fail('Source view could not maintain a contiguous event sequence.');
      return;
    }
    attempts.push(now);
    beginSync('resync', reason, attempts.length);
    const sync = pending;
    void SyncSourceView(pluginID, opened.viewId).catch(error => {
      if (pending !== sync) return;
      if (parseAppError(error).code === 'NOT_FOUND') void reopen().catch(() => {});
      else fail('Could not synchronize this source view.', error);
    });
  }

  function shareRecord(record: HostRecord, held: HostRecord | undefined, revision: string | undefined): HostRecord {
    // Distinct native member receipts retire the old object even when the UID and payload are identical.
    if (held === undefined || (roots && !roots.sameRevision(held, revision))) {
      roots?.remember(record, revision);
      return record;
    }
    const shared = replaceEqualDeep(held, record);
    if (shared !== held) roots?.remember(shared, revision);
    return shared;
  }

  /** The addresses of the records the view lists: it holds their visuals in the window's store until it no longer lists them. */
  const holding = new Set<string>();

  /** A record the view lists: held in the window's store, and its visuals handed to it when they are new or changed. */
  function shareVisuals(shared: HostRecord, held: HostRecord | undefined): void {
    if (!holding.has(shared.addressKey)) {
      holding.add(shared.addressKey);
      visualStore.hold(shared.addressKey);
    }
    if (held === undefined || shared.visuals !== held.visuals) visualStore.admit(shared.addressKey, shared.visuals);
  }

  /** Lets go of each record the view held that `records` no longer lists. */
  function releaseAbsent(records: ReadonlyMap<string, HostRecord>): void {
    const listed = new Set<string>();
    for (const record of records.values()) listed.add(record.addressKey);
    for (const addressKey of holding) {
      if (!listed.has(addressKey)) {
        holding.delete(addressKey);
        visualStore.release(addressKey);
      }
    }
  }

  /** Lets go of every record the view held. */
  function releaseHeld(): void {
    for (const addressKey of holding) visualStore.release(addressKey);
    holding.clear();
  }

  /**
   * Apply one patch by host key. A record the patch repeats unchanged keeps its object, and a patch that
   * changes nothing keeps the map itself. A map a reader has received is never modified: the first change
   * after a read copies it once, and the patches that follow before the next read edit that copy. A record
   * whose visuals changed hands them to the window's store before the view tells its readers.
   */
  function applyChanges(removes: readonly HostRecordRemoval[], upserts: readonly HostRecord[], revisions?: readonly string[]): ReadonlyMap<string, HostRecord> {
    let draft = writable;
    for (const removal of removes) {
      if ((draft ?? snapshot.records).has(removal.key)) (draft ??= new Map(snapshot.records)).delete(removal.key);
      if (holding.delete(removal.addressKey)) visualStore.release(removal.addressKey);
    }
    const receipts = revisions?.length === upserts.length ? revisions : undefined;
    for (let i = 0; i < upserts.length; i++) {
      const record = upserts[i];
      const held = (draft ?? snapshot.records).get(record.key);
      const shared = shareRecord(record, held, receipts?.[i]);
      if (shared !== held) {
        (draft ??= new Map(snapshot.records)).set(record.key, shared);
        shareVisuals(shared, held);
      }
    }
    writable = draft;
    return draft ?? snapshot.records;
  }

  function accept(event: NativeSourceViewEvent) {
    if (closed || failed || !unsubscribe || event.viewId !== opened.viewId) return;
    // Reset is a control event: overflow can discard events preceding it.
    if (event.kind === 'reset') {
      staging = undefined;
      awaitingGeneration = true;
      if (event.reset?.reason !== 'closed' && !pending) {
        beginSync('reset', event.reset?.reason === 'overflow' || event.reset?.reason === 'sourceReset' ? 'reset_required' : 'other');
      }
      update({}, 'reset');
      if (event.reset?.reason === 'closed') {
        roots = undefined;
        update({ status: { ...snapshot.status, state: 'closed', mode: snapshot.status?.mode ?? opened.mode,
          count: snapshot.status?.count ?? { kind: 'exact', value: String(snapshot.records.size) } } });
      }
      return;
    }
    if (awaitingGeneration) {
      if ((event.kind !== 'snapshot' && event.kind !== 'snapshotEnd') || event.sequence !== '1' ||
          !event.viewGeneration || event.viewGeneration === generation || event.viewGeneration === rejectedGeneration) return;
      generation = event.viewGeneration;
      rejectedGeneration = undefined;
      sequence = BigInt(0);
      staging = new Map();
      awaitingGeneration = false;
    }
    if (!/^[1-9][0-9]*$/.test(event.sequence)) { rejectedGeneration = event.viewGeneration; resync(); return; }
    const next = BigInt(event.sequence);
    if (event.viewGeneration !== generation || next !== sequence + BigInt(1)) {
      rejectedGeneration = event.viewGeneration;
      resync(event.viewGeneration !== generation ? 'binding_changed' : 'sequence_gap');
      return;
    }
    sequence = next;
    switch (event.kind) {
      case 'snapshot': {
        if (!staging) { resync(); return; }
        const records = event.records ?? [];
        const receipts = event.memberRevisions?.length === records.length ? event.memberRevisions : undefined;
        for (let i = 0; i < records.length; i++) {
          const record = records[i];
          const held = snapshot.records.get(record.key);
          const shared = shareRecord(record, held, receipts?.[i]);
          staging.set(record.key, shared);
          shareVisuals(shared, held);
        }
        break;
      }
      case 'snapshotEnd': {
        if (!staging || !event.status) { resync(); return; }
        writable = staging;
        releaseAbsent(staging);
        const recordCount = staging.size;
        const records = staging;
        staging = undefined;
        if (event.viewSyncFailed === true) awaitingGeneration = true;
        update({
          records, viewGeneration: generation, status: replaceEqualDeep(snapshot.status, event.status), complete: true,
        }, 'snapshotEnd', event.viewSyncFailed === true);
        endSync(undefined, recordCount);
        break;
      }
      case 'changes':
        if (staging) { resync(); return; }
        update(membershipFailure ? {} : { records: applyChanges(event.removes ?? [], event.upserts ?? [], event.memberRevisions) }, 'changes');
        break;
      case 'status': {
        if (staging || !event.status) { resync(); return; }
        const status = replaceEqualDeep(snapshot.status, event.status);
        if (status !== snapshot.status) update({ status });
        break;
      }
      default:
        resync();
    }
  }

  function listen(view: HostSourceViewOpened) {
    opened = view;
    roots = view.mode === 'snapshotAndUpdates' && connection
      ? new CollectionRootSource(pluginID, connection, view.viewId, targetId, provider, authority, resourceType)
      : undefined;
    unsubscribe = listenToView(view.viewId, accept);
  }

  function closeNative(view: HostSourceViewOpened) {
    void CloseSourceView(pluginID, view.viewId).catch(() => {});
  }

  function stopView() {
    if (!unsubscribe) return;
    unsubscribe();
    unsubscribe = undefined;
    roots?.publish();
    roots = undefined;
    closeNative(opened);
  }

  function resetForReopen() {
    stopView();
    if (staging) releaseAbsent(snapshot.records);
    staging = undefined;
    generation = rejectedGeneration = witnessedGeneration = undefined;
    awaitingGeneration = true;
    failed = false;
    attempts = [];
    beginSync('reset', 'reconnect');
    update({ viewGeneration: undefined, status: { state: 'snapshotting', mode: opened.mode, count: unknownSourceCount } }, 'reset');
  }

  async function recoverLatest() {
    while (!closed) {
      const version = reconnectVersion;
      for (let attempt = 0; !closed && version === reconnectVersion; attempt++) {
        let replacement: HostSourceViewOpened | undefined;
        try {
          // The replacement must admit the original read, not adopt an old handle.
          replacement = await OpenSourceView(pluginID, request);
          if (closed || version !== reconnectVersion) {
            closeNative(replacement);
            break;
          }
          listen(replacement);
          await SyncSourceView(pluginID, replacement.viewId);
          if (version === reconnectVersion) return;
          break;
        } catch (error) {
          if (closed || version !== reconnectVersion) break;
          const code = parseAppError(error).code;
          const delay = reopenDelays[attempt];
          if (delay === undefined || (code !== 'RESOURCE_LIMIT' && code !== 'UNAVAILABLE' && !(replacement && code === 'NOT_FOUND'))) {
            stopView();
            fail('Could not reopen this source view.', error);
            throw error;
          }
          endSync(error);
          if (replacement) resetForReopen();
          else beginSync('reset', 'reconnect');
          // The runtime targets ES2020, which does not have Promise.withResolvers.
          await new Promise<void>((resolve) => {
            const wake = () => {
              clearTimeout(timer);
              wakeRetry = undefined;
              resolve();
            };
            const timer = setTimeout(wake, delay);
            wakeRetry = wake;
          });
        }
      }
    }
  }

  function reopen(supersede = false) {
    if (closed) return Promise.resolve();
    if (recovery && !supersede) return recovery;
    reconnectVersion++;
    resetForReopen();
    wakeRetry?.();
    return recovery ??= recoverLatest().finally(() => { recovery = undefined; });
  }

  listen(opened);
  const stopReconnect = onEventsReconnect(() => { void reopen(true).catch(() => {}); });
  const client: SourceViewClient = {
    get mode() { return opened.mode; },
    subscribe(listener) { listeners.add(listener); return () => { listeners.delete(listener); }; },
    getSnapshot() {
      writable = undefined;
      if (!published) {
        published = Object.freeze({ ...snapshot, records: publishedRecords ??= new PublishedRecords(snapshot.records) });
        if (membershipFailure) retiredSourceSnapshots.set(published, membershipFailure);
      }
      return published;
    },
    recordCount() {
      return snapshot.records.size;
    },
    async refresh() {
      if (recovery || !unsubscribe || snapshot.status?.state === 'closed') return reopen();
      const view = opened;
      const wasFailed = failed;
      witnessedGeneration = undefined;
      roots?.publish();
      failed = false;
      attempts = [];
      try {
        await RefreshSourceView(pluginID, view.viewId);
      } catch (error) {
        if (closed || view !== opened || recovery) return recovery;
        if (parseAppError(error).code === 'NOT_FOUND') return reopen();
        failed = wasFailed;
        throw error;
      }
    },
    close() {
      if (closed) return;
      closed = true;
      stopReconnect();
      wakeRetry?.();
      pending = undefined;
      openViews.delete(client);
      stopView();
      if (frame !== undefined && typeof cancelAnimationFrame === 'function') cancelAnimationFrame(frame);
      clearTimeout(timer);
      listeners.clear();
      releaseHeld();
    },
  };
  openViews.add(client);
  try {
    await SyncSourceView(pluginID, opened.viewId);
  } catch (error) {
    try {
      if (reconnectVersion !== 0) await recovery;
      else if (parseAppError(error).code === 'NOT_FOUND') await reopen();
      else throw error;
    } catch (cause) {
      endSync(cause);
      client.close();
      throw cause;
    }
  }
  return client;
}
