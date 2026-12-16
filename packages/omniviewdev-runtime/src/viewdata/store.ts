import { replaceEqualDeep } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import { parseAppError } from '../errors/parseAppError';
import { onEventsReconnect } from '../eventsReconnect';
import type { AccessRoute, Value } from '../resource/v2/domain';
import { CollectionRootSource } from '../resource/v2/extensionRoot';
import type { HostRecord, HostRecordRemoval, HostSourceStatus, ViewDataBatch, ViewDataEvent, ViewDataOpened, ViewDataRecord } from '../resource/v2/host';
import type { SchemaAnswer } from '../resource/v2/schema';
import { classifyFrontendError, recordFrontendSpan } from '../telemetry/frontendSpans';
import { visualStore } from '../visuals/host';
import * as ViewData from './client';
import { membershipFailureFromStatus, openSourceDenial, retiredSourceSnapshots, sourceSyncFailure, unknownSourceCount, type SourceMembershipFailure } from './failure';
import { failedState, loadingState, ownState, type DataState } from './state';

export interface SourceViewSnapshot {
  viewGeneration?: string;
  /** Generation whose current records were settled at a readable boundary. */
  readonly readableGeneration?: string;
  /**
   * Current records by host key. A map handed out here is never modified afterwards. A record that a
   * later snapshot repeats unchanged is the same object, so a reader can tell which records moved.
   */
  records: ReadonlyMap<string, HostRecord>;
  /** The answer of a `read` binding: the output of its action's last run that differed from the one before. Absent for another binding, and while a read has no answer. An equal answer is the same object. */
  read?: Value;
  status?: HostSourceStatus;
  complete: boolean;
  /** Changes relevant to consumers that invalidate derived caches. */
  event?: { kind: 'snapshotEnd' | 'changes' | 'reset'; revision: number };
  /**
   * The one state of the binding the view reads: what the host last said of it, and what only the view knows (a snapshot that is on its way again, events that could not be kept in order, a lapse of access).
   * An equal state is the same object, so a reader that compares by identity re-renders on a change and on nothing else.
   */
  readonly state: DataState;
  /** The answer of a `schema` binding, as the host last told it, and nothing of a binding of another source. */
  readonly schema?: SchemaAnswer;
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
  readonly mode: ViewDataOpened['mode'];
  subscribe(listener: () => void): () => void;
  getSnapshot(): SourceViewSnapshot;
  /** How many records the view lists now. Unlike `getSnapshot()` it hands nothing out, so the next change still edits the records in place instead of copying them all. */
  recordCount(): number;
  refresh(): Promise<void>;
  /**
   * Tells the host whether the panel that reads the view is shown (`ViewDataService.Visible`). The host closes the view of a panel that stays hidden for 5 s, and tells nobody: the view that a reader is shown
   * again for is not found, and the client opens another, which keeps the rows it holds, as stale, until the new snapshot arrives. A view that opens again while its panel is hidden is told so once it is open. Never rejects:
   * a host that cannot answer leaves the view as it is.
   */
  visible(shown: boolean): Promise<void>;
  /**
   * Closes the view. The promise resolves once the host has answered the close of the view the client holds, and it never rejects: the host retires the views of a window with the window, and a close it cannot
   * take leaves nothing for the page to do. A second close answers the first's promise, and a reopen that is in flight is disposed of when it lands.
   */
  close(): Promise<void>;
}

type SyncReason = 'initial' | 'sequence_gap' | 'reset_required' | 'binding_changed' | 'reconnect' | 'exhausted' | 'other';

// Private to the host event stream. The provider only controls its status.
type NativeSourceViewEvent = ViewDataEvent & { viewSyncFailed?: true };

/**
 * The one topic the window hears its views on. The host tells a native window the events of every view it holds, as a batch and in the order the views made them, at most once in
 * 100 ms, and tells no other window: the views are told apart here, by the id they were opened with, and nothing here waits between one delivery and the next. A page of a browser
 * cannot be told alone, so the host sends it the topic with no events, to say that some are held, and the page pulls its own (`pullViews`).
 */
const SOURCE_VIEWS_TOPIC = 'viewdata/batch';

// A replacement can wait for the old socket's realm slot to retire. A pull that the host could not take waits as long.
const reopenDelays = [100, 200, 400, 800, 1600];
/** The most batches one run of the pull reads in a row. A host that never runs dry, or that repeats itself, does not keep the page's thread: the run ends and the next one waits a backoff. */
const PULL_RUN_BATCHES = 32;
/** How many of a view's latest generations remember the last sequence told: a reset belongs to the generation before the one that follows it. */
const TOLD_GENERATIONS = 4;

/**
 * One view's place at the window's listener. The closure that opened the view takes its events, and the page's pull reads them from its cursor on: the cursor is the right to read the view,
 * the open's reply gave it to the opener alone, and it never leaves this module.
 */
interface ViewSeat {
  readonly viewId: string;
  readonly listener: (event: NativeSourceViewEvent) => void;
  /** Tells the view that the host refused the page its events for good. */
  readonly refused: (error: unknown) => void;
  /** What the host acknowledges with the next pull: the open's cursor, then the cursor of each batch whose events the view has been told. */
  cursor: string;
  /** The host refused the pull of this view for good: the page asks for it no more. */
  ended: boolean;
  /** The highest sequence told by a pull, for each of the view's latest generations: what the host repeats is not told twice. */
  told: Map<string, string>;
}

/** The views of this window that listen, by id. */
const seats = new Map<string, ViewSeat>();
let stopListening: (() => void) | undefined;
let pulling = false;
let pullAgain = false;
let pullFailures = 0;
let pullTimer: ReturnType<typeof setTimeout> | undefined;

const pageHidden = () => typeof document !== 'undefined' && document.visibilityState === 'hidden';
const pullable = () => [...seats.values()].filter(seat => !seat.ended);

/** Tells a view one event. A view that fails to take it keeps neither the other views nor the pull from theirs, and the failure is not hidden. */
function tell(seat: ViewSeat, event: ViewDataEvent) {
  try {
    seat.listener(event as NativeSourceViewEvent);
  } catch (error) {
    queueMicrotask(() => { throw error; });
  }
}

/** Tells each view its own events of a batch the host sent the window. The events of a view the window does not hold are let go. */
function tellViews(events: readonly ViewDataEvent[]) {
  for (const event of events) {
    const seat = seats.get(event.viewId);
    if (seat) tell(seat, event);
  }
}

/** Whether a pull has told the view this event already: a batch that the host sends again after a lost reply is not told twice. Sequences count up within a generation. */
function toldBefore(seat: ViewSeat, event: ViewDataEvent): boolean {
  if (event.state?.phase === 'denied' && (event.kind === 'schema' || (event.kind === 'status' && event.state.source.owner === 'graph'))) return false;
  const { viewGeneration, sequence } = event;
  // A sequence that is not a count is the view's to judge.
  if (!/^[1-9][0-9]*$/.test(sequence)) return false;
  const last = seat.told.get(viewGeneration);
  // A count has no leading zero, so the longer of two is the greater, and of equal length the later in order.
  if (last !== undefined && (sequence.length < last.length || (sequence.length === last.length && sequence <= last))) return true;
  seat.told.delete(viewGeneration);
  seat.told.set(viewGeneration, sequence);
  if (seat.told.size > TOLD_GENERATIONS) seat.told.delete(seat.told.keys().next().value!);
  return false;
}

/** Tells each view its own events of a pulled batch, in the order of the batch, and only then takes the cursors that came with it: what is told is what the next pull acknowledges. */
function tellPulled({ events, cursors }: ViewDataBatch) {
  for (const event of events ?? []) {
    const seat = seats.get(event.viewId);
    if (seat && !seat.ended && !toldBefore(seat, event)) tell(seat, event);
  }
  for (const [viewId, cursor] of Object.entries(cursors ?? {})) {
    const seat = seats.get(viewId);
    if (seat && !seat.ended) seat.cursor = cursor;
  }
}

/**
 * A refusal is the host's verdict on the page, as a refusal to read is (not permitted, not found), and asking again does not change it. A host that is busy or cannot be reached
 * (`RESOURCE_LIMIT`, `UNAVAILABLE`), and a request that never got an answer, are asked again: a network error carries no code of the host.
 */
function pullRefused(error: unknown): boolean {
  const code = parseAppError(error).code;
  return code !== undefined && code !== 'RESOURCE_LIMIT' && code !== 'UNAVAILABLE';
}

/** Ends the pull of the view and tells the view, which shows its error state. */
function refuse(seat: ViewSeat, error: unknown) {
  seat.ended = true;
  try {
    seat.refused(error);
  } catch (thrown) {
    queueMicrotask(() => { throw thrown; });
  }
}

/**
 * Pulls until the host answers with no events, which is the pull that acknowledges the last batch: `dry`. `failed` is a host that could not be asked, and the cursors stand, so the next pull
 * repeats the one that failed. `more` is a host that has not run dry within a run.
 */
async function readHeld(): Promise<'dry' | 'failed' | 'more'> {
  for (let batches = 0; batches < PULL_RUN_BATCHES; batches++) {
    if (pageHidden()) return 'dry';
    const asked = pullable();
    if (asked.length === 0) return 'dry';
    const since: Record<string, string> = {};
    for (const seat of asked) since[seat.viewId] = seat.cursor;
    let batch: ViewDataBatch;
    try {
      batch = await ViewData.Pull(asked.map(seat => seat.viewId), since);
    } catch (error) {
      if (!pullRefused(error)) return 'failed';
      for (const seat of asked) refuse(seat, error);
      continue;
    }
    if (!batch.events?.length) return 'dry';
    tellPulled(batch);
    // The page has its turn (input, frames, the delivery of the views that were just told) before the next batch is read.
    await new Promise<void>(resolve => { setTimeout(resolve, 0); });
  }
  return 'more';
}

/** Pulls again after `delay`, while a view is open and the page is visible: a page that is hidden pulls when it is shown. */
function pullLater(delay: number) {
  if (pageHidden() || pullTimer !== undefined || pullable().length === 0) return;
  pullTimer = setTimeout(() => {
    pullTimer = undefined;
    wantPull();
  }, delay);
}

/**
 * Reads the events the host holds for this page, until it holds none. One pull runs at a time, and what asks for one while it runs makes it read once more when it is done, so that the
 * events that came after the last answer are not left. It does not throw: a pull that fails is asked again after the backoff, longer for each that fails in a row, and the cursors stand; a
 * host that does not run dry is read again after the first delay; and what the host refuses for good ends the pull of the views it was asked for (`refuse`).
 */
async function pullViews() {
  pulling = true;
  try {
    while (pullAgain && !pageHidden()) {
      pullAgain = false;
      const run = await readHeld();
      if (run === 'dry') {
        pullFailures = 0;
        continue;
      }
      pullAgain = true;
      pullLater(run === 'more' ? reopenDelays[0] : reopenDelays[Math.min(pullFailures++, reopenDelays.length - 1)]);
      return;
    }
  } finally {
    pulling = false;
  }
}

/** A pull is due: events are held for the page, or a view that was refused may be read again. It starts a run unless one is going or waiting out its backoff, and a hidden page pulls when it is shown. */
function wantPull() {
  pullAgain = true;
  if (!pulling && pullTimer === undefined) void pullViews();
}

/** Lets the page ask for a view that the host refused, once a refresh of it has been accepted. */
function resumePulling(viewId: string) {
  const seat = seats.get(viewId);
  if (!seat?.ended) return;
  seat.ended = false;
  wantPull();
}

/**
 * What a window does while any of its views listens: it hears the topic, and a page that is hidden pulls no more (a pull waiting for its backoff is dropped) and pulls again when it is shown.
 * Answers the function that stops all of it, a backoff that is waiting included: nothing is waited for once no view is open.
 */
function startListening(): () => void {
  const stopEvents = Events.On(SOURCE_VIEWS_TOPIC, ({ data }) => {
    const events = (data as ViewDataBatch | null)?.events;
    if (events) tellViews(events);
    else wantPull();
  });
  const visibilityChanged = () => {
    if (pageHidden()) {
      clearTimeout(pullTimer);
      pullTimer = undefined;
    } else {
      pullFailures = 0;
      wantPull();
    }
  };
  if (typeof document !== 'undefined') document.addEventListener('visibilitychange', visibilityChanged);
  return () => {
    stopEvents();
    if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', visibilityChanged);
    clearTimeout(pullTimer);
    pullTimer = undefined;
    pullAgain = false;
    pullFailures = 0;
  };
}

/** Makes the view hear its own events, from the cursor of its open. The window listens for the topic once: from the first view that listens until the last that stops. */
export function listenToView(
  viewId: string, cursor: string, listener: (event: NativeSourceViewEvent) => void, refused: (error: unknown) => void,
): () => void {
  const seat: ViewSeat = { viewId, listener, refused, cursor, ended: false, told: new Map() };
  seats.set(viewId, seat);
  stopListening ??= startListening();
  return () => {
    if (seats.get(viewId) === seat) seats.delete(viewId);
    if (seats.size === 0) {
      stopListening?.();
      stopListening = undefined;
    }
  };
}

const recordLists = new WeakMap<ReadonlyMap<string, HostRecord>, readonly HostRecord[]>();

/** One records array per published map, shared by every reader built from that snapshot. */
export function recordsOf(records: ReadonlyMap<string, HostRecord>): readonly HostRecord[] {
  let list = recordLists.get(records);
  if (!list) {
    list = [...records.values()];
    recordLists.set(records, list);
  }
  return list;
}

const emptyMembers: ReadonlyMap<string, HostRecord> = new Map();
const openViews = new Set<SourceViewClient>();
if (typeof window !== 'undefined') {
  window.addEventListener('beforeunload', () => {
    for (const view of openViews) void view.close();
  });
}

/** Closes the host's view, and answers when the host has. A close that the host cannot take is no error: it retires the views of a window with the window, and there is nothing for the page to do. */
export function closeHostView({ viewId }: ViewDataOpened): Promise<void> {
  return ViewData.Close(viewId).catch(() => {});
}

/** The refusal of a target that is no longer the route's current, in the host's own words (`RESET_REQUIRED`): the page resolves its target again. */
function targetChanged(): Error {
  const message = 'The target this view was opened for is no longer current for its route.';
  return Object.assign(new Error(message), parseAppError({ code: 'RESET_REQUIRED', title: 'Resource target changed', message }));
}

/**
 * What the store opens a view for: what the host is asked, and what the reader says of the view it asks for. The reader of a resolved target gives the label of its records and the provider and authority it resolved
 * the target for (`request.targetId`, `expectedProvider`, `expectedAuthority`); a reader of a binding holds no target and gives none.
 */
export interface ViewOpen {
  readonly request: ViewData.OpenRequest;
  /** The plugin whose data the view reads: it names the view's spans and, for a reader that holds a target, its roots. */
  readonly pluginID: string;
  readonly resourceType: string;
  /** The connection the view reads through: a view that holds a target issues roots for it, once it follows its source. */
  readonly connection?: string;
}

/**
 * Asks the host to open the view, and answers it only if it is a view of the target the reader holds. A reader of a resolved target gives its provider and authority, and the host resolves the target again: it refuses an
 * open for another provider or authority than the reader resolved (`RESET_REQUIRED`), and the reply is checked as well, so that a view of another authority's target, which would give the page that authority's rows under the
 * label of the target it holds, is closed and refused the same way before any row of it is read.
 */
async function openViewOf(request: ViewData.OpenRequest): Promise<ViewDataOpened> {
  const opened = await ViewData.Open(request);
  const { expectedProvider, expectedAuthority } = request;
  if ((expectedProvider !== undefined || expectedAuthority !== undefined)
    && (opened.target.provider !== expectedProvider || opened.target.authority !== expectedAuthority)) {
    void closeHostView(opened);
    throw targetChanged();
  }
  return opened;
}

export async function openView({ request: asked, pluginID, resourceType, connection }: ViewOpen): Promise<SourceViewClient> {
  const openStart = Date.now();
  // Reconnects preserve a resolved target's pin. Only the host's admitted replacement of this view can renew it.
  let request = asked;
  let opened: ViewDataOpened;
  try {
    opened = await openViewOf(request);
  } catch (error) {
    recordSync('snapshot', 'initial', openStart, error);
    throw openSourceDenial(error) ?? error;
  }
  let roots: CollectionRootSource | undefined;
  let witnessedGeneration: string | undefined;
  /**
   * Restore the opened identity before a record is shared or frozen for an extension root. Events never own the published record.
   */
  let common: { readonly route: AccessRoute; readonly targetId: string };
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
  let snapshot: SourceViewSnapshot = { records: new Map(), complete: false, state: loadingState };
  /** What the host last said of the binding, with an event that carried a status. */
  let hostState: DataState | undefined;
  let published: SourceViewSnapshot | undefined;
  let publishedRecords: PublishedRecords | undefined;
  /** The current records while no reader has received them yet: the only map a patch may edit in place. */
  let writable: Map<string, HostRecord> | undefined;
  let staging: Map<string, HostRecord> | undefined;
  /** The answer that the snapshot in flight holds, for a `read` binding. */
  let stagingRead: Value | undefined;
  let generation: string | undefined;
  let rejectedGeneration: string | undefined;
  let sequence = BigInt(0);
  let awaitingGeneration = true;
  let closed = false;
  let closing: Promise<void> | undefined;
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
  /** Whether the panel that reads the view is shown, as the reader last said: the host opens every view shown, so a view that opens again is told if it is not. */
  let panelShown = true;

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

  /**
   * The state of the binding now. What the host said stands, unless the view knows better: a lapse of access or of the sync fails it the way the host maps the same codes; a view that was closed is idle; and a view
   * that waits for a snapshot (it was opened, reset or resynchronized) is loading, keeping the rows it holds as of the time the host last confirmed them.
   */
  function stateNow(status: HostSourceStatus | undefined): DataState {
    const held = hostState ?? loadingState;
    const state = membershipFailure ? failedState(membershipFailure.statusError.code, held)
      : status?.state === 'closed' ? ownState('idle', held)
        : awaitingGeneration ? ownState('loading', held) : held;
    return Object.freeze(replaceEqualDeep(snapshot.state, state));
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
    if (status && hostState?.phase === 'not-found') patch.read = undefined;
    if (membershipFailure) {
      // Only an accepted healthy boundary can reestablish membership after access or sync loss.
      writable = undefined;
      patch.records = emptyMembers;
      patch.read = undefined;
      stagingRead = undefined;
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
    const next = { ...snapshot, ...patch, ...receipt, ...(kind ? { event: { kind, revision: ++revision } } : {}) };
    snapshot = { ...next, state: stateNow(next.status) };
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
    void ViewData.Sync(opened.viewId).catch(error => {
      if (pending !== sync) return;
      if (parseAppError(error).code === 'NOT_FOUND') void reopen().catch(() => {});
      else fail('Could not synchronize this source view.', error);
    });
  }

  function restoreRecord(wire: ViewDataRecord): HostRecord {
    if (!wire.projectedFrom) return { ...wire, ...common };
    // Action evidence is the resource record, not its host envelope. Keep the acquisition kind with its paths and reason.
    const { record, projectedFrom, ...row } = wire;
    return { ...row, ...common, record: { ...record, coverage: { ...record.coverage, projectedFrom } } };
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
  function applyChanges(removes: readonly HostRecordRemoval[], upserts: readonly ViewDataRecord[], revisions?: readonly string[]): ReadonlyMap<string, HostRecord> {
    let draft = writable;
    for (const removal of removes) {
      if ((draft ?? snapshot.records).has(removal.key)) (draft ??= new Map(snapshot.records)).delete(removal.key);
      if (holding.delete(removal.addressKey)) visualStore.release(removal.addressKey);
    }
    const receipts = revisions?.length === upserts.length ? revisions : undefined;
    for (let i = 0; i < upserts.length; i++) {
      const record = restoreRecord(upserts[i]);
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
      const { provider, authority, mode } = event.reset ?? {};
      if (event.route && event.targetId && event.targetId !== common.targetId && provider && authority && mode) {
        // The host has re-admitted this reader and reopened its binding. Nothing of the old authority belongs to the replacement.
        roots?.publish();
        releaseHeld();
        writable = undefined;
        hostState = undefined;
        const target = { ...opened.target, route: event.route, provider, authority };
        if (request.targetId) request = { ...request, targetId: event.targetId, expectedProvider: provider, expectedAuthority: authority };
        bindTarget({ ...opened, target, targetId: event.targetId, mode });
        update({ records: emptyMembers, complete: false, viewGeneration: undefined, status: { state: 'snapshotting', mode, count: unknownSourceCount } }, 'reset');
      } else {
        update({}, 'reset');
      }
      if (event.reset?.reason === 'closed') {
        roots = undefined;
        update({ status: { ...snapshot.status, state: 'closed', mode: snapshot.status?.mode ?? opened.mode,
          count: snapshot.status?.count ?? { kind: 'exact', value: String(snapshot.records.size) } } });
      }
      return;
    }
    // A read denial retires its view. The host has dropped all queued answers,
    // so even the first snapshot or the previous sequence may never arrive.
    if (event.kind === 'status' && event.status && event.state?.source.owner === 'actions' && event.state.phase === 'denied') {
      staging = undefined;
      hostState = event.state;
      update({ status: event.status });
      endSync(undefined, 0);
      return;
    }
    if (awaitingGeneration) {
      if ((event.kind !== 'snapshot' && event.kind !== 'snapshotEnd') || event.sequence !== '1' ||
          !event.viewGeneration || event.viewGeneration === generation || event.viewGeneration === rejectedGeneration) return;
      generation = event.viewGeneration;
      rejectedGeneration = undefined;
      sequence = BigInt(0);
      staging = new Map();
      stagingRead = undefined;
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
        if (event.read) stagingRead = event.read.value;
        const records = event.records ?? [];
        const receipts = event.memberRevisions?.length === records.length ? event.memberRevisions : undefined;
        for (let i = 0; i < records.length; i++) {
          const record = restoreRecord(records[i]);
          const held = snapshot.records.get(record.key);
          const shared = shareRecord(record, held, receipts?.[i]);
          staging.set(record.key, shared);
          shareVisuals(shared, held);
        }
        break;
      }
      case 'snapshotEnd': {
        if (!staging || !event.status) { resync(); return; }
        // Wails decodes a fresh AccessRoute instance at each boundary. A conflicting identity invalidates the whole snapshot.
        if ((event.route && event.route.connection !== common.route.connection) ||
            (event.targetId !== undefined && event.targetId !== common.targetId)) {
          resync('binding_changed');
          return;
        }
        writable = staging;
        releaseAbsent(staging);
        const recordCount = staging.size;
        const records = staging;
        staging = undefined;
        const read = stagingRead === undefined ? undefined : replaceEqualDeep(snapshot.read, stagingRead);
        stagingRead = undefined;
        if (event.viewSyncFailed === true) awaitingGeneration = true;
        if (event.state) hostState = replaceEqualDeep(hostState, event.state);
        update({
          records, read, viewGeneration: generation, status: replaceEqualDeep(snapshot.status, event.status), complete: true,
        }, 'snapshotEnd', event.viewSyncFailed === true);
        endSync(undefined, recordCount);
        break;
      }
      case 'changes':
        if (staging) { resync(); return; }
        update(membershipFailure ? {} : {
          records: applyChanges(event.removes ?? [], event.upserts ?? [], event.memberRevisions),
          ...(event.read ? { read: replaceEqualDeep(snapshot.read, event.read.value) } : {}),
        }, 'changes');
        break;
      case 'status': {
        if (staging || !event.status) { resync(); return; }
        const status = replaceEqualDeep(snapshot.status, event.status);
        const state = event.state ? replaceEqualDeep(hostState, event.state) : hostState;
        if (status !== snapshot.status || state !== hostState) {
          hostState = state;
          update({ status });
        }
        break;
      }
      default:
        resync();
    }
  }

  function bindTarget(view: ViewDataOpened) {
    opened = view;
    common = { route: view.target.route, targetId: view.targetId };
    // A view that follows its source issues roots, the proof that a record is of the target the host opened the view for: the reader's own when it holds one, and the host's for a reader of a binding.
    roots = view.mode === 'snapshotAndUpdates' && connection
      ? new CollectionRootSource(pluginID, connection, view.viewId, view.targetId, view.target.provider, view.target.authority, resourceType)
      : undefined;
  }

  function listen(view: ViewDataOpened) {
    bindTarget(view);
    unsubscribe = listenToView(view.viewId, view.pullCursor, accept, error => fail('Could not read the events of this source view.', error));
  }

  /** Stops listening to the view and closes it at the host. Answers when the host has. */
  function stopView(): Promise<void> {
    if (!unsubscribe) return Promise.resolve();
    unsubscribe();
    unsubscribe = undefined;
    roots?.publish();
    roots = undefined;
    return closeHostView(opened);
  }

  function resetForReopen() {
    void stopView();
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
        let replacement: ViewDataOpened | undefined;
        try {
          // The replacement must admit the original read, not adopt an old handle.
          replacement = await openViewOf(request);
          if (closed || version !== reconnectVersion) {
            void closeHostView(replacement);
            break;
          }
          listen(replacement);
          await ViewData.Sync(replacement.viewId);
          if (!panelShown) void ViewData.Visible(replacement.viewId, false).catch(() => {});
          if (version === reconnectVersion) return;
          break;
        } catch (error) {
          if (closed || version !== reconnectVersion) break;
          const code = parseAppError(error).code;
          const delay = reopenDelays[attempt];
          if (delay === undefined || (code !== 'RESOURCE_LIMIT' && code !== 'UNAVAILABLE' && !(replacement && code === 'NOT_FOUND'))) {
            void stopView();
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
        await ViewData.Refresh(view.viewId);
        // A view whose pull the host refused is read again once the host has accepted its refresh.
        resumePulling(view.viewId);
      } catch (error) {
        if (closed || view !== opened || recovery) return recovery;
        if (parseAppError(error).code === 'NOT_FOUND') return reopen();
        failed = wasFailed;
        throw error;
      }
    },
    async visible(shown) {
      panelShown = shown;
      // A view that is opening again opens shown, and is told after it opens (`recoverLatest`).
      if (closed || recovery || !unsubscribe) return;
      const view = opened;
      try {
        await ViewData.Visible(view.viewId, shown);
      } catch (error) {
        if (closed || view !== opened || recovery) return;
        // The host closed the view while its panel was hidden: open another. Its rows stay until the new snapshot replaces them.
        if (shown && parseAppError(error).code === 'NOT_FOUND') await reopen().catch(() => {});
      }
    },
    close() {
      if (closing) return closing;
      closed = true;
      stopReconnect();
      wakeRetry?.();
      pending = undefined;
      openViews.delete(client);
      const stopped = stopView();
      if (frame !== undefined && typeof cancelAnimationFrame === 'function') cancelAnimationFrame(frame);
      clearTimeout(timer);
      listeners.clear();
      releaseHeld();
      closing = stopped;
      return stopped;
    },
  };
  openViews.add(client);
  try {
    await ViewData.Sync(opened.viewId);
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
