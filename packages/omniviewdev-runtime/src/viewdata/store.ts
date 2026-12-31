import { replaceEqualDeep } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import { parseAppError } from '../errors/parseAppError';
import { onEventsReconnect } from '../eventsReconnect';
import type { AccessRoute, Value } from '../resource/v2/domain';
import { CollectionRootSource } from '../resource/v2/extensionRoot';
import type {
  HostRecord,
  HostRecordRemoval,
  HostSourceStatus,
  ViewDataBatch,
  ViewDataEvent,
  ViewDataOpened,
  ViewDataRecord,
} from '../resource/v2/host';
import type { SchemaAnswer } from '../resource/v2/schema';
import type { BindingProjection, CountsAnswer, ProblemsAnswer } from './binding';
import { visualStore } from '../visuals/host';
import * as ViewData from './client';
import { noteAdmittedAuthority } from '../resource/v2/admittedAuthority';
import {
  membershipFailureFromStatus,
  openSourceDenial,
  retiredSourceSnapshots,
  sourceSyncFailure,
  unknownSourceCount,
  type SourceMembershipFailure,
} from './failure';
import { freshAnswers } from './freshness';
import { hiddenPausePassed } from './limits';
import {
  failedState,
  loadingState,
  ownState,
  withdraws,
  refusedState,
  type DataState,
} from './state';
import { standIn } from './listStanding';
import { backoff, lostOpens, mayPass, retryWait } from './retry';
import {
  openingTraces,
  rejection,
  sourceSpan,
  tracedState,
  type SyncMode,
  type SyncReason,
  type SyncSpan,
} from './trace';
import { addListener } from '../listen';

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
  /** The answer of a `schema`, a `counts` or a `problems` binding, as the host last told it, and nothing of a binding of another source. */
  readonly answer?: SchemaAnswer | CountsAnswer | ProblemsAnswer;
  /**
   * How many fresh answers the host has delivered to this view (`freshAnswers`). An answer is fresh when it changes what the view holds, or when it is told after any status-only event since the last fresh answer
   * (loading, replaced, reset, failed, unavailable, denied, not found, a view opened again), even if it equals the data held: it is judged by its own event, and not by the status that came before it (the host tells a
   * recovery's changes before the `ready` that follows them, and a change can carry a `not-found` of its own). An equal answer told while the view is steadily `ready` on that data changes nothing, so it renders nothing.
   * Each answer that is told counts, also when several are told before the readers are. An event that tells only a status, an answer that the host withholds, and rows of a snapshot that is still read are none. It is 0 before the first.
   */
  readonly answers: number;
}

// ReadonlyMap alone does not hide a Map's mutators at run time. Never expose the native
// membership index (including through forEach's third argument) or copy its rows for a reader.
class PublishedRecords implements ReadonlyMap<string, HostRecord> {
  readonly #rows: ReadonlyMap<string, HostRecord>;
  constructor(rows: ReadonlyMap<string, HostRecord>) {
    this.#rows = rows;
  }
  get size() {
    return this.#rows.size;
  }
  get(key: string) {
    return this.#rows.get(key);
  }
  has(key: string) {
    return this.#rows.has(key);
  }
  keys() {
    return this.#rows.keys();
  }
  values() {
    return this.#rows.values();
  }
  entries() {
    return this.#rows.entries();
  }
  [Symbol.iterator]() {
    return this.#rows[Symbol.iterator]();
  }
  forEach(
    callback: (value: HostRecord, key: string, map: ReadonlyMap<string, HostRecord>) => void,
    thisArg?: unknown,
  ) {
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
   * Tells the host whether the panel that reads the view is shown (`ViewDataService.Visible`). After 5 s hidden the host silently closes the view. Showing it again opens a replacement, keeping its rows as stale
   * until the new snapshot arrives. A view that opens again while its panel is hidden is told so once it is open. Never rejects.
   */
  visible(shown: boolean): Promise<void>;
  /**
   * Closes the view. The promise resolves once the host has answered the close of the view the client holds, and it never rejects: the host retires the views of a window with the window, and a close it cannot
   * take leaves nothing for the page to do. A second close answers the first's promise, and a reopen that is in flight is disposed of when it lands.
   */
  close(): Promise<void>;
}

// Private to the host event stream. The provider only controls its status.
type NativeSourceViewEvent = ViewDataEvent & { viewSyncFailed?: true };

/**
 * The one topic the window hears its views on. The host tells a native window the events of every view it holds, as a batch and in the order the views made them, at most once in
 * 100 ms, and tells no other window: the views are told apart here, by the id they were opened with, and nothing here waits between one delivery and the next. A page of a browser
 * cannot be told alone, so the host sends it the topic with no events, to say that some are held, and the page pulls its own (`pullViews`).
 */
const SOURCE_VIEWS_TOPIC = 'viewdata/batch';

/** The most batches one run of the pull reads in a row. A host that never runs dry, or that repeats itself, does not keep the page's thread: the run ends and the next one waits a backoff. */
const PULL_RUN_BATCHES = 32;
/** The host refuses a larger pull (`viewdata.MaxWindowViews`). A page can still hold listeners for views the host has silently closed. */
const MAX_PULL_VIEWS = 256;
/** How many of a view's latest generations remember the last sequence told: a reset belongs to the generation before the one that follows it. */
const TOLD_GENERATIONS = 4;

interface VisibilityChannel {
  readonly viewId: string;
  sending?: Promise<void>;
  wake?: () => void;
  gone?: boolean;
}

/**
 * One writer per host view. A bound call can overtake another, so wait for its reply before sending the latest value. A replacement starts shown and has its own writer: a late reply or retry belongs
 * to the old id alone. Only a transient failure is retried (three times); a change of mind or a close cancels the wait. The panel can change even while no host view is attached.
 */
export function viewVisibility(reopen: () => Promise<void>) {
  let current: VisibilityChannel | undefined;
  let deferred = false;
  let hiddenAt: number | undefined;
  const expired = () => current?.gone === true || hiddenPausePassed(hiddenAt);

  async function send(channel: VisibilityChannel) {
    let retries = 0;
    try {
      while (channel === current) {
        const shown = hiddenAt === undefined;
        try {
          await ViewData.Visible(channel.viewId, shown);
          if (shown === (hiddenAt === undefined)) return;
        } catch (error) {
          if (channel !== current) return;
          const { code, class: kind } = parseAppError(error);
          if (code === 'NOT_FOUND') {
            channel.gone = true;
            if (hiddenAt === undefined) await reopen();
            return;
          }
          if (shown === (hiddenAt === undefined)) {
            // To say it twice does no harm, so a call that timed out is made again too: a panel that the host takes for hidden is told nothing.
            if (retries === 3 || (code !== undefined && kind !== 'busy' && kind !== 'offline'))
              return;
            await new Promise<void>((resolve) => {
              const wake = () => {
                clearTimeout(timer);
                channel.wake = undefined;
                resolve();
              };
              const timer = setTimeout(wake, backoff(retries++));
              channel.wake = wake;
            });
            if (shown === (hiddenAt === undefined)) continue;
          }
        }
        retries = 0;
      }
    } finally {
      channel.sending = undefined;
    }
  }

  return {
    expired,
    // A lost view needs a fresh admission, not another Visible call. Retire
    // its listener immediately, but don't spend a slot or retry while hidden.
    deferWhileHidden(explicit: boolean) {
      // A requested refresh still owes the caller a fresh run, even off screen.
      deferred = !explicit && hiddenAt !== undefined;
      return deferred;
    },
    attach(viewId: string) {
      const channel: VisibilityChannel = { viewId };
      current = channel;
      if (hiddenAt !== undefined) channel.sending = send(channel);
    },
    detach() {
      current?.wake?.();
      current = undefined;
    },
    visible(shown: boolean): Promise<void> {
      if (shown === (hiddenAt === undefined)) return current?.sending ?? Promise.resolve();
      const replace = shown && expired();
      hiddenAt = shown ? undefined : performance.now();
      if (shown && deferred) {
        deferred = false;
        // Let the recovery that deferred this open clear its shared promise first.
        return Promise.resolve().then(reopen);
      }
      if (!current) return Promise.resolve();
      current.wake?.();
      if (replace) {
        current.gone = true;
        return reopen();
      }
      return (current.sending ??= send(current));
    },
  };
}

/**
 * One view's place at the window's listener. The closure that opened the view takes its events, and the page's pull reads them from its cursor on: the cursor is the right to read the view,
 * the open's reply gave it to the opener alone, and it never leaves this module.
 */
interface ViewSeat {
  readonly viewId: string;
  readonly listener: (event: NativeSourceViewEvent) => void;
  /** Tells the view that the host refused the page its events for good. */
  readonly refused: (error: unknown) => void;
  /** The host no longer has the view, even if its client still holds the last snapshot. */
  readonly expired: () => boolean;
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
/** Carry the round across a run's backoff: a busy first chunk must not starve the last. */
let pullRound: { remaining: IterableIterator<ViewSeat>; more: boolean } | undefined;

const pageHidden = () => typeof document !== 'undefined' && document.visibilityState === 'hidden';
function hasPullableView() {
  for (const seat of seats.values()) if (!seat.ended && !seat.expired()) return true;
  return false;
}

/** Tells a view one event. A view that fails to take it keeps neither the other views nor the pull from theirs, and the failure is not hidden. */
function tell(seat: ViewSeat, event: ViewDataEvent) {
  if (event.kind === 'reset' && event.reset?.reason === 'closed') seat.ended = true;
  try {
    seat.listener(event as NativeSourceViewEvent);
  } catch (error) {
    queueMicrotask(() => {
      throw error;
    });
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
  if (
    event.state?.phase === 'denied' &&
    (event.kind === 'schema' || (event.kind === 'status' && event.state.source.owner === 'graph'))
  )
    return false;
  const { viewGeneration, sequence } = event;
  // A sequence that is not a count is the view's to judge.
  if (!/^[1-9][0-9]*$/.test(sequence)) return false;
  const last = seat.told.get(viewGeneration);
  // A count has no leading zero, so the longer of two is the greater, and of equal length the later in order.
  if (
    last !== undefined &&
    (sequence.length < last.length || (sequence.length === last.length && sequence <= last))
  )
    return true;
  seat.told.delete(viewGeneration);
  seat.told.set(viewGeneration, sequence);
  if (seat.told.size > TOLD_GENERATIONS) seat.told.delete(seat.told.keys().next().value!);
  return false;
}

/** Tells each view its own events of a pulled batch, in the order of the batch, and only then takes the cursors that came with it: what is told is what the next pull acknowledges. */
function tellPulled({ events, cursors }: ViewDataBatch, asked: ReadonlyMap<string, ViewSeat>) {
  for (const event of events ?? []) {
    const seat = asked.get(event.viewId);
    if (seat && seats.get(event.viewId) === seat && !seat.ended && !toldBefore(seat, event))
      tell(seat, event);
  }
  for (const [viewId, cursor] of Object.entries(cursors ?? {})) {
    const seat = asked.get(viewId);
    if (seat && seats.get(viewId) === seat && !seat.ended) seat.cursor = cursor;
  }
}

/**
 * A refusal is the host's verdict on the page, as a refusal to read is (not permitted, not found), and asking again does not change it. A host that is busy or cannot be reached
 * (`mayPass`), and a request that never got an answer, are asked again: a network error carries no code of the host.
 */
function pullRefused(error: unknown): boolean {
  return parseAppError(error).code !== undefined && !mayPass(error);
}

/** Ends the pull of the view and tells the view, which shows its error state. */
function refuse(seat: ViewSeat, error: unknown) {
  seat.ended = true;
  try {
    seat.refused(error);
  } catch (thrown) {
    queueMicrotask(() => {
      throw thrown;
    });
  }
}

/**
 * A round asks once for every current seat, in bounded chunks. Only a whole round with no events is dry: the next round acknowledges every batch the page took. A failed request leaves the cursors
 * unchanged and owes another round. A host that does not run dry within a run is read again after a backoff.
 */
async function readHeld(): Promise<'dry' | 'failed' | 'more'> {
  for (let batches = 0; batches < PULL_RUN_BATCHES; batches++) {
    if (pageHidden()) return 'dry';
    const round = (pullRound ??= { remaining: seats.values(), more: false });
    const asked = new Map<string, ViewSeat>();
    const since: Record<string, string> = {};
    while (asked.size < MAX_PULL_VIEWS) {
      const next = round.remaining.next();
      if (next.done) {
        pullRound = undefined;
        break;
      }
      const seat = next.value;
      if (seat.ended || seat.expired()) continue;
      asked.set(seat.viewId, seat);
      since[seat.viewId] = seat.cursor;
    }
    if (asked.size === 0) {
      if (round.more) continue;
      return 'dry';
    }
    let batch: ViewDataBatch;
    try {
      batch = await ViewData.Pull([...asked.keys()], since);
    } catch (error) {
      if (!pullRefused(error)) {
        round.more = true;
        return 'failed';
      }
      for (const [id, seat] of asked) if (seats.get(id) === seat) refuse(seat, error);
      continue;
    }
    if (!batch.events?.length) {
      if (!pullRound && !round.more) return 'dry';
      continue;
    }
    round.more = true;
    tellPulled(batch, asked);
    // The page has its turn (input, frames, the delivery of the views that were just told) before the next batch is read.
    await new Promise<void>((resolve) => {
      setTimeout(resolve, 0);
    });
  }
  return 'more';
}

/** Pulls again after `delay`, while a view is open and the page is visible: a page that is hidden pulls when it is shown. */
function pullLater(delay: number) {
  if (pageHidden() || pullTimer !== undefined || !hasPullableView()) return;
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
      pullLater(backoff(run === 'more' ? 0 : pullFailures++));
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
      pullRound = undefined;
      clearTimeout(pullTimer);
      pullTimer = undefined;
    } else {
      pullFailures = 0;
      wantPull();
    }
  };
  if (typeof document !== 'undefined')
    document.addEventListener('visibilitychange', visibilityChanged);
  return () => {
    stopEvents();
    if (typeof document !== 'undefined')
      document.removeEventListener('visibilitychange', visibilityChanged);
    clearTimeout(pullTimer);
    pullTimer = undefined;
    pullAgain = false;
    pullRound = undefined;
    pullFailures = 0;
  };
}

/** Makes the view hear its own events, from the cursor of its open. The window listens for the topic once: from the first view that listens until the last that stops. */
export function listenToView(
  viewId: string,
  cursor: string,
  listener: (event: NativeSourceViewEvent) => void,
  refused: (error: unknown) => void,
  expired: () => boolean,
): () => void {
  const seat: ViewSeat = {
    viewId,
    listener,
    refused,
    expired,
    cursor,
    ended: false,
    told: new Map(),
  };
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
  return Object.assign(
    new Error(message),
    parseAppError({ code: 'RESET_REQUIRED', title: 'Resource target changed', message }),
  );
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
  /** A read action with no follow needs a gated refresh when it rejoins an existing upstream. */
  readonly readAction?: boolean;
  /** The connection the view reads through: a view that holds a target issues roots for it, once it follows its source. */
  readonly connection?: string;
  /** A view that the host opened already, for a list of several connections, which owns it: it is opened once and not again. `lost` says that it is gone, and `arriving` the rows of a snapshot that have come whose end has not: the reader's own map, which grows, or none where they were let go. */
  readonly given?: {
    readonly opened: ViewDataOpened;
    readonly lost: () => void;
    readonly arriving: (rows: ReadonlyMap<string, HostRecord>) => void;
  };
}

/**
 * Asks the host to open the view, and answers it only if it is a view of the target the reader holds. A reader of a resolved target gives its provider and authority, and the host resolves the target again: it refuses an
 * open for another provider or authority than the reader resolved (`RESET_REQUIRED`), and the reply is checked as well, so that a view of another authority's target, which would give the page that authority's rows under the
 * label of the target it holds, is closed and refused the same way before any row of it is read.
 */
async function openViewOf(
  request: ViewData.OpenRequest,
  span: SyncSpan,
  signal?: AbortSignal,
): Promise<ViewDataOpened> {
  const opened = await span.call('Open', () => ViewData.Open(request, signal));
  const { expectedProvider, expectedAuthority } = request;
  if (
    (expectedProvider !== undefined || expectedAuthority !== undefined) &&
    (opened.target.provider !== expectedProvider || opened.target.authority !== expectedAuthority)
  ) {
    void closeHostView(opened);
    throw targetChanged();
  }
  return opened;
}

/** Opens a view. `signal` ends an open that the host has not answered, the first and any open again after it: a view that has opened is closed with `close`. */
export function openView(spec: ViewOpen, signal?: AbortSignal): Promise<SourceViewClient> {
  const initial = sourceSpan(spec.pluginID, spec.resourceType, 'snapshot', 'initial');
  const opening = startView(spec, initial, signal);
  if (initial.traceId) openingTraces.set(opening, initial.traceId);
  return opening;
}

async function startView(
  { request: asked, pluginID, resourceType, connection, readAction, given }: ViewOpen,
  initial: SyncSpan,
  signal?: AbortSignal,
): Promise<SourceViewClient> {
  // Reconnects preserve a resolved target's pin. Only the host's admitted replacement of this view can renew it.
  let request = asked;
  const fields =
    asked.projection === undefined
      ? undefined
      : (JSON.parse(asked.projection) as BindingProjection).fields;
  let opened: ViewDataOpened;
  try {
    opened = given?.opened ?? (await openViewOf(request, initial, signal));
  } catch (error) {
    initial.end('open', rejection(error));
    throw openSourceDenial(error) ?? error;
  }
  let roots: CollectionRootSource | undefined;
  let witnessedGeneration: string | undefined;
  /**
   * Restore the opened identity before a record is shared or frozen for an extension root. Events never own the published record.
   */
  let common: { readonly route: AccessRoute; readonly targetId: string };
  /** The synchronization in flight: a snapshot, resync or reset ends at the next snapshotEnd. */
  let pending: SyncSpan | undefined = initial;
  let terminal: { traceId?: string } | undefined;
  function beginSync(mode: SyncMode, reason: SyncReason, attempt = 1) {
    // Continue the same trace across recovery attempts. Keep distinct attempt
    // handles so a late rejection cannot fail its replacement.
    pending = pending
      ? { ...pending, mode, reason, attempt, operation: mode }
      : sourceSpan(pluginID, resourceType, mode, reason, attempt);
    return pending;
  }
  let snapshot: SourceViewSnapshot = {
    records: new Map(),
    complete: false,
    state: loadingState,
    answers: 0,
  };
  /** Set while the host says of a readable snapshot that its server does not answer. */
  let silenced = false;
  const fresh = freshAnswers();
  /** A change edited the records in place since the last update: the map is the same object, and what the readers hold is not. */
  let recordsEdited = false;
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
  let leaveStanding: (() => void) | undefined;
  let failed = false;
  let revision = 0;
  let frame: number | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let attempts: number[] = [];
  const listeners = new Set<() => void>();
  /** How often the view was found gone, or may have been (its events connected again): what it was waited to be told before is not coming. */
  let lost = 0;
  /** What waits for the view to be told something, or to close. */
  const waiting = new Set<() => void>();
  const wake = () => {
    for (const resolve of waiting) resolve();
    waiting.clear();
  };
  let membershipFailure: SourceMembershipFailure | undefined;
  /** Why the host ended what this view was lent: it stands over what the failure of the membership alone would say. */
  let revoked: DataState | undefined;
  let unsubscribe: (() => void) | undefined;
  let reconnectVersion = 0;
  let recovery: Promise<void> | undefined;
  let wakeRetry: (() => void) | undefined;
  const visibility = viewVisibility(() => reopen().catch(() => {}));

  let microtaskPending = false;
  function notify(immediate: boolean, firstRecord = false) {
    // A view nobody listens to (a released one that lingers keeps following its source) has nothing to deliver and schedules nothing: whoever subscribes next reads the snapshot it finds, and every reader does so when it subscribes.
    if (
      closed ||
      listeners.size === 0 ||
      (!immediate && (microtaskPending || frame !== undefined || timer !== undefined))
    )
      return;
    const deliver = () => {
      frame = undefined;
      timer = undefined;
      if (closed) return;
      for (const listener of listeners) listener();
    };
    if (immediate) {
      microtaskPending = false;
      if (frame !== undefined && typeof cancelAnimationFrame === 'function')
        cancelAnimationFrame(frame);
      clearTimeout(timer);
      deliver();
      return;
    }
    // A one-record initial snapshot can start rendering as soon as the batch
    // drains. Fold any changes in the same batch into that first publication.
    if (firstRecord) {
      microtaskPending = true;
      queueMicrotask(() => {
        if (!microtaskPending) return;
        microtaskPending = false;
        deliver();
      });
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
    // A failure of the membership let the rows go, so nothing is said of how many there were.
    return (
      revoked ??
      (membershipFailure
        ? failedState(membershipFailure.statusError.code, {
            ...held,
            coverage: 'unknown',
            heldCoverage: 'unknown',
          })
        : status?.state === 'closed'
          ? ownState('idle', held)
          : // What was said to be old stays old until something newer is told: a view that is opened again has said nothing yet.
            awaitingGeneration && !old(held)
            ? ownState('loading', held)
            : held)
    );
  }

  /** Rows of a server that did not answer, as of when they were read. */
  const old = (state: DataState) => state.phase === 'unavailable' && state.asOf !== undefined;

  function update(
    patch: Partial<SourceViewSnapshot>,
    kind?: 'snapshotEnd' | 'changes' | 'reset',
    viewSyncFailed = false,
    answered = false,
  ) {
    const priorFailure = membershipFailure;
    const failure = membershipFailureFromStatus(patch.status, viewSyncFailed);
    if (failure && (failure.kind === 'access' || !priorFailure)) membershipFailure = failure;
    const status = patch.status;
    const following =
      status?.mode === 'snapshotAndUpdates' && status.state === 'following' && !status.error;
    const finished = status?.mode === 'snapshot' && status.state === 'finished' && !status.error;
    const healthyBoundary = kind === 'snapshotEnd' && !viewSyncFailed && (following || finished);
    if (healthyBoundary) membershipFailure = revoked = undefined;
    if (status && hostState?.phase === 'not-found') patch.read = undefined;
    if (membershipFailure) {
      // Only an accepted healthy boundary can reestablish membership after access or sync loss.
      writable = undefined;
      patch.records = emptyMembers;
      patch.read = undefined;
      stagingRead = undefined;
      releaseHeld();
      if (status)
        patch.status = {
          ...status,
          error: failure?.statusError ?? status.error,
          count: unknownSourceCount,
          continuity: undefined,
          coverage: undefined,
        };
    }
    published = undefined;
    if (patch.records && patch.records !== snapshot.records) publishedRecords = undefined;
    if (patch.status) Object.freeze(patch.status);
    // Wire snapshots can replay retained members while the native source is down. Only the
    // status on the accepted boundary can certify its members; a later status alone cannot.
    const receipt =
      kind === 'snapshotEnd'
        ? { readableGeneration: healthyBoundary ? generation : undefined }
        : kind === 'reset' || membershipFailure || (status && !following && !finished)
          ? { readableGeneration: undefined }
          : undefined;
    const next = {
      ...snapshot,
      ...patch,
      ...receipt,
      ...(kind ? { event: { kind, revision: ++revision } } : {}),
    };
    let state = stateNow(next.status);
    if (viewSyncFailed && !state.error)
      state = failedState(next.status?.error?.code ?? sourceSyncFailure, state);
    const broken =
      (!awaitingGeneration && next.status?.state === 'failed') ||
      state.phase === 'failed' ||
      state.phase === 'denied' ||
      state.phase === 'unavailable';
    const initialDelivery = pending?.reason === 'initial';
    if (broken) {
      // A terminal status can arrive after the RPC resolved or after a healthy snapshot.
      // Repeated status updates and retained membership errors are not new failures.
      const failedAttempt = pending && (kind === 'snapshotEnd' || status?.state === 'failed');
      if (failedAttempt || (!terminal && (status || kind === 'changes'))) {
        const span = pending ?? beginSync('snapshot', 'other');
        pending = undefined;
        span.end(undefined, {
          code: state.error?.code ?? next.status?.error?.code,
          terminal: true,
        });
        terminal = { traceId: span.traceId };
      }
      if (!state.error && next.status?.state === 'failed' && !withdraws(state))
        state = failedState(next.status.error?.code, state);
      state = tracedState(state, terminal?.traceId);
    } else if (status || kind === 'changes') {
      terminal = undefined;
      if (
        pending &&
        (following ||
          finished ||
          state.phase === 'ready' ||
          state.phase === 'not-found' ||
          state.phase === 'replaced')
      ) {
        pending.end(undefined, undefined, next.records.size);
        pending = undefined;
      }
    }
    state = Object.freeze(replaceEqualDeep(snapshot.state, state));
    // A snapshot whose server stopped answering, and that the host vouches for again without reading it anew, is told under another name: a list that gave the old name up as stale takes it as current.
    if (next.readableGeneration === undefined || kind === 'snapshotEnd') silenced = false;
    else if (state.phase === 'unavailable') silenced = true;
    else if (silenced && state.phase === 'ready') {
      silenced = false;
      next.readableGeneration = `${next.readableGeneration}+`;
    }
    const edited = recordsEdited;
    recordsEdited = false;
    const answers = fresh.applied({
      accepted: answered && !membershipFailure,
      changed: edited || next.records !== snapshot.records || next.read !== snapshot.read,
      phase: state.phase,
    });
    snapshot = { ...next, answers, state };
    if (roots) {
      // Extension action provenance also stays retired while an explicit refresh is requested.
      if (kind === 'reset' || membershipFailure || (status && !following))
        witnessedGeneration = undefined;
      else if (kind === 'snapshotEnd') witnessedGeneration = generation;
      roots.publish(witnessedGeneration, witnessedGeneration ? snapshot.records : undefined);
    }
    // A withdrawal, a replacement's stale status and the removal of a closed page cannot wait for a later frame.
    const urgent =
      (membershipFailure !== undefined && membershipFailure !== priorFailure) ||
      (kind === 'reset' &&
        (status?.state === 'snapshotting' ||
          (status?.state === 'closed' && patch.records === emptyMembers)));
    notify(urgent, healthyBoundary && initialDelivery && snapshot.records.size === 1);
    wake();
  }

  function fail(message: string, cause?: unknown, code = sourceSyncFailure) {
    if (closed || failed) return;
    failed = true;
    discard();
    const span = pending ?? beginSync('snapshot', 'other');
    pending = undefined;
    span.end(undefined, { ...(cause === undefined ? { code } : rejection(cause)), terminal: true });
    terminal = { traceId: span.traceId };
    update(
      {
        status: {
          ...snapshot.status,
          state: 'failed',
          mode: snapshot.status?.mode ?? opened.mode,
          count: unknownSourceCount,
          error: { code, title: 'Source view synchronization failed', message },
        },
      },
      undefined,
      true,
    );
  }

  /** The rows of a snapshot that did not come to its end are of no use, and may be of what may not be read any more. */
  function discard() {
    staging = undefined;
    given?.arriving(emptyMembers);
  }

  function resync(reason: SyncReason = 'sequence_gap') {
    if (closed || failed || !unsubscribe) return;
    discard();
    awaitingGeneration = true;
    witnessedGeneration = undefined;
    if (snapshot.readableGeneration !== undefined) update({ readableGeneration: undefined });
    else roots?.publish();
    const now = Date.now();
    attempts = attempts.filter((time) => now - time < 10_000);
    if (attempts.length >= 3) {
      beginSync('resync', 'exhausted', attempts.length);
      fail('Source view could not maintain a contiguous event sequence.');
      return;
    }
    attempts.push(now);
    const sync = beginSync('resync', reason, attempts.length);
    void sync
      .call('Sync', () => ViewData.Sync(opened.viewId))
      .catch((error) => {
        if (pending !== sync) return;
        if (parseAppError(error).code === 'NOT_FOUND') void reopen().catch(() => {});
        else fail('Could not synchronize this source view.', error);
      });
  }

  function restoreRecord(wire: ViewDataRecord): HostRecord {
    if (!wire.projectedFrom) return { ...wire, ...common };
    // Action evidence is the resource record, not its host envelope. Keep the acquisition kind with its paths and reason.
    const { record, projectedFrom, ...row } = wire;
    return {
      ...row,
      ...common,
      record: {
        ...record,
        coverage: { ...record.coverage, projectedFrom, ...(fields && { fields }) },
      },
    };
  }

  function shareRecord(
    record: HostRecord,
    held: HostRecord | undefined,
    revision: string | undefined,
  ): HostRecord {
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

  function holdAddress(addressKey: string): void {
    if (holding.has(addressKey)) return;
    holding.add(addressKey);
    visualStore.hold(addressKey);
  }

  /** A record the view lists: held in the window's store, and its visuals handed to it when they are new or changed. */
  function shareVisuals(shared: HostRecord, held: HostRecord | undefined): void {
    holdAddress(shared.addressKey);
    if (held === undefined || shared.visuals !== held.visuals)
      visualStore.admit(shared.addressKey, shared.visuals);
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
  function applyChanges(
    removes: readonly HostRecordRemoval[],
    upserts: readonly ViewDataRecord[],
    revisions?: readonly string[],
  ): ReadonlyMap<string, HostRecord> {
    let draft = writable;
    for (const removal of removes) {
      if ((draft ?? snapshot.records).has(removal.key)) {
        (draft ??= new Map(snapshot.records)).delete(removal.key);
        recordsEdited = true;
      }
      if (holding.delete(removal.addressKey)) visualStore.release(removal.addressKey);
    }
    const receipts = revisions?.length === upserts.length ? revisions : undefined;
    for (let i = 0; i < upserts.length; i++) {
      const record = restoreRecord(upserts[i]);
      const held = (draft ?? snapshot.records).get(record.key);
      const shared = shareRecord(record, held, receipts?.[i]);
      if (shared !== held) {
        (draft ??= new Map(snapshot.records)).set(record.key, shared);
        recordsEdited = true;
        shareVisuals(shared, held);
      }
    }
    writable = draft;
    return draft ?? snapshot.records;
  }

  /** Takes back the rows of a snapshot that was still read, which no snapshot will confirm, with what the host said of them. The rows of a snapshot that ended stay until the next one. */
  function withdrawLoading(): Partial<SourceViewSnapshot> {
    if (snapshot.complete || snapshot.records.size === 0) return {};
    writable = undefined;
    hostState = undefined;
    releaseHeld();
    return { records: emptyMembers };
  }

  function accept(event: NativeSourceViewEvent) {
    if (
      closed ||
      failed ||
      !unsubscribe ||
      event.viewId !== opened.viewId ||
      snapshot.status?.state === 'closed'
    )
      return;
    // A view that only says that it has nothing, and no time of what it had, confirms nothing and takes nothing away: the old rows stand as old. Its refusals, and a view with rows of its own, are told as they are.
    if (
      hostState &&
      old(hostState) &&
      snapshot.records.size > 0 &&
      !staging?.size &&
      (event.kind === 'snapshotEnd' || event.kind === 'status') &&
      (event.state?.phase === 'failed' || event.state?.phase === 'unavailable') &&
      !event.state.asOf
    ) {
      return;
    }
    // Reset is a control event: overflow can discard events preceding it.
    if (event.kind === 'reset') {
      if (event.reset?.reason === 'revoked') {
        // The host closed the view, and nothing it told is kept. A refresh opens the binding again, which asks the host again whether it is lent.
        void stopView();
        revoked = event.state;
        fail(event.reset.message ?? 'Not shared', undefined, 'GRANT_DENIED');
        return;
      }
      if (event.reset?.reason === 'reopen') {
        void reopen().catch(() => {});
        return;
      }
      discard();
      awaitingGeneration = true;
      if (event.reset?.reason === 'closed') {
        // Closing can mean a plugin restart, not a denial. Only a committed snapshot can survive the close.
        update(
          {
            ...withdrawLoading(),
            status: {
              ...snapshot.status,
              state: 'closed',
              mode: snapshot.status?.mode ?? opened.mode,
              count: snapshot.status?.count ?? {
                kind: 'exact',
                value: String(snapshot.records.size),
              },
            },
          },
          'reset',
        );
        roots = undefined;
        return;
      }
      if (!pending) {
        beginSync(
          'reset',
          event.reset?.reason === 'overflow' || event.reset?.reason === 'sourceReset'
            ? 'reset_required'
            : 'other',
        );
      }
      const { provider, authority, mode } = event.reset ?? {};
      if (
        event.route &&
        event.targetId &&
        event.targetId !== common.targetId &&
        provider &&
        authority &&
        mode
      ) {
        // The host has re-admitted this reader and reopened its binding. Nothing of the old authority belongs to the replacement.
        roots?.publish();
        releaseHeld();
        writable = undefined;
        hostState = undefined;
        const target = { ...opened.target, route: event.route, provider, authority };
        if (request.targetId)
          request = {
            ...request,
            targetId: event.targetId,
            expectedProvider: provider,
            expectedAuthority: authority,
          };
        bindTarget({ ...opened, target, targetId: event.targetId, mode });
        update(
          {
            records: emptyMembers,
            complete: false,
            viewGeneration: undefined,
            status: { state: 'snapshotting', mode, count: unknownSourceCount },
          },
          'reset',
        );
      } else {
        update(withdrawLoading(), 'reset');
      }
      return;
    }
    // A read denial retires its view. The host has dropped all queued answers,
    // so even the first snapshot or the previous sequence may never arrive.
    if (
      event.kind === 'status' &&
      event.status &&
      event.state?.source.owner === 'actions' &&
      event.state.phase === 'denied'
    ) {
      discard();
      hostState = event.state;
      update({ status: event.status });
      return;
    }
    if (awaitingGeneration) {
      if (
        (event.kind !== 'snapshot' && event.kind !== 'snapshotEnd') ||
        event.sequence !== '1' ||
        !event.viewGeneration ||
        event.viewGeneration === generation ||
        event.viewGeneration === rejectedGeneration
      )
        return;
      generation = event.viewGeneration;
      rejectedGeneration = undefined;
      sequence = BigInt(0);
      staging = new Map();
      stagingRead = undefined;
      awaitingGeneration = false;
    }
    if (!/^[1-9][0-9]*$/.test(event.sequence)) {
      rejectedGeneration = event.viewGeneration;
      resync();
      return;
    }
    const next = BigInt(event.sequence);
    if (event.viewGeneration !== generation || next !== sequence + BigInt(1)) {
      rejectedGeneration = event.viewGeneration;
      resync(event.viewGeneration !== generation ? 'binding_changed' : 'sequence_gap');
      return;
    }
    sequence = next;
    switch (event.kind) {
      case 'snapshot': {
        if (!staging) {
          resync();
          return;
        }
        if (event.read) stagingRead = event.read.value;
        const records = event.records ?? [];
        const receipts =
          event.memberRevisions?.length === records.length ? event.memberRevisions : undefined;
        for (let i = 0; i < records.length; i++) {
          const record = restoreRecord(records[i]);
          const held = snapshot.records.get(record.key);
          const shared = shareRecord(record, held, receipts?.[i]);
          staging.set(record.key, shared);
          shareVisuals(shared, held);
        }
        given?.arriving(staging);
        // Rows that carry a status are of a source that is still read, and are shown at once. The list is drawn once more when the snapshot ends, not at each chunk.
        // After a failure of the sync only that end shows rows again.
        if (event.status && !snapshot.complete && !membershipFailure) {
          if (event.state) hostState = replaceEqualDeep(hostState, event.state);
          update({
            records: new Map(staging),
            status: replaceEqualDeep(snapshot.status, event.status),
          });
        }
        break;
      }
      case 'snapshotEnd': {
        if (!staging || !event.status) {
          resync();
          return;
        }
        // Wails decodes a fresh AccessRoute instance at each boundary. A conflicting identity invalidates the whole snapshot.
        if (
          (event.route && event.route.connection !== common.route.connection) ||
          (event.targetId !== undefined && event.targetId !== common.targetId)
        ) {
          resync('binding_changed');
          return;
        }
        writable = staging;
        releaseAbsent(staging);
        const records = staging;
        staging = undefined;
        const read =
          stagingRead === undefined ? undefined : replaceEqualDeep(snapshot.read, stagingRead);
        stagingRead = undefined;
        if (event.viewSyncFailed === true) awaitingGeneration = true;
        if (event.state) hostState = replaceEqualDeep(hostState, event.state);
        update(
          {
            records,
            read,
            viewGeneration: generation,
            status: replaceEqualDeep(snapshot.status, event.status),
            complete: true,
          },
          'snapshotEnd',
          event.viewSyncFailed === true,
          !withdraws(event.state),
        );
        break;
      }
      case 'changes':
        if (staging) {
          resync();
          return;
        }
        // A change of an object tells the state it leaves the object in (`not-found`, for one that it removed): the view says so, and the change is no answer.
        if (event.state) hostState = replaceEqualDeep(hostState, event.state);
        update(
          membershipFailure
            ? {}
            : {
                records: applyChanges(
                  event.removes ?? [],
                  event.upserts ?? [],
                  event.memberRevisions,
                ),
                ...(event.read ? { read: replaceEqualDeep(snapshot.read, event.read.value) } : {}),
              },
          'changes',
          false,
          !withdraws(event.state),
        );
        break;
      case 'status': {
        if (staging || !event.status) {
          resync();
          return;
        }
        const status = replaceEqualDeep(snapshot.status, event.status);
        const state = event.state ? replaceEqualDeep(hostState, event.state) : hostState;
        if (
          status !== snapshot.status ||
          state !== hostState ||
          (pending && status.state === 'failed')
        ) {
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
    if (connection)
      noteAdmittedAuthority(
        pluginID,
        connection,
        view.target.provider,
        resourceType,
        view.target.authority,
      );
    common = { route: view.target.route, targetId: view.targetId };
    // A view that follows its source issues roots, the proof that a record is of the target the host opened the view for: the reader's own when it holds one, and the host's for a reader of a binding.
    roots =
      view.mode === 'snapshotAndUpdates' && connection
        ? new CollectionRootSource(
            pluginID,
            connection,
            view.viewId,
            view.targetId,
            view.target.provider,
            view.target.authority,
            resourceType,
          )
        : undefined;
  }

  function listen(view: ViewDataOpened) {
    bindTarget(view);
    unsubscribe = listenToView(
      view.viewId,
      view.pullCursor,
      accept,
      (error) => fail('Could not read the events of this source view.', error),
      visibility.expired,
    );
  }

  /** Stops listening to the view and closes it at the host. Answers when the host has. */
  function stopView(): Promise<void> {
    if (!unsubscribe) return Promise.resolve();
    visibility.detach();
    unsubscribe();
    unsubscribe = undefined;
    roots?.publish();
    roots = undefined;
    return closeHostView(opened);
  }

  function resetForReopen(attempt = 1) {
    lostOpens.delete(client);
    void stopView();
    if (staging) releaseAbsent(snapshot.records);
    staging = undefined;
    generation = rejectedGeneration = witnessedGeneration = undefined;
    awaitingGeneration = true;
    failed = false;
    revoked = undefined;
    attempts = [];
    beginSync('reset', 'reconnect', attempt);
    update(
      {
        ...withdrawLoading(),
        viewGeneration: undefined,
        status: { state: 'snapshotting', mode: opened.mode, count: unknownSourceCount },
      },
      'reset',
    );
  }

  async function recoverLatest(explicitVersion: number | undefined) {
    while (!closed) {
      const version = reconnectVersion;
      for (let attempt = 0; !closed && version === reconnectVersion; attempt++) {
        if (visibility.deferWhileHidden(version === explicitVersion)) return;
        let replacement: ViewDataOpened | undefined;
        try {
          // The replacement must admit the original read, not adopt an old handle.
          const sync = pending ?? beginSync('reset', 'reconnect', attempt + 1);
          const view = await openViewOf(request, sync, signal);
          replacement = view;
          if (closed || version !== reconnectVersion) {
            void closeHostView(replacement);
            break;
          }
          listen(replacement);
          // Sync alone can replay another reader's old answer forever. Only the host knows whether the shared action ran within its five-second refresh gate.
          if (readAction && replacement.mode === 'snapshot') {
            await sync.call('Refresh', () => ViewData.Refresh(view.viewId));
            if (closed || version !== reconnectVersion) break;
          }
          await sync.call('Sync', () => ViewData.Sync(view.viewId));
          if (closed || version !== reconnectVersion) break;
          visibility.attach(replacement.viewId);
          return;
        } catch (error) {
          if (closed || version !== reconnectVersion) break;
          const code = parseAppError(error).code;
          const delay = retryWait(error, attempt, !!replacement && code === 'NOT_FOUND');
          if (delay === undefined) {
            void stopView();
            if (delay === undefined && pending) pending.reason = 'exhausted';
            const denial = openSourceDenial(error);
            if (denial?.notLent) revoked = refusedState(parseAppError(error), denial);
            lostOpens.set(client, error);
            fail('Could not reopen this source view.', error, denial?.cause.code);
            throw error;
          }
          if (replacement) resetForReopen(attempt + 2);
          else beginSync('reset', 'reconnect', attempt + 2);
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

  function reopen(reason: 'missing' | 'reconnect' | 'refresh' = 'missing') {
    if (closed) return Promise.resolve();
    if (given) {
      given.lost();
      return Promise.resolve();
    }
    // Also where no new view is opened for it (a view that stands failed or refused).
    lost++;
    wake();
    if (recovery && reason !== 'reconnect') return recovery;
    if (
      reason !== 'refresh' &&
      (failed ||
        snapshot.status?.state === 'failed' ||
        snapshot.state.phase === 'denied' ||
        snapshot.state.phase === 'failed')
    )
      return Promise.resolve();
    reconnectVersion++;
    resetForReopen();
    wakeRetry?.();
    return (recovery ??= recoverLatest(reason === 'refresh' ? reconnectVersion : undefined).finally(
      () => {
        recovery = undefined;
      },
    ));
  }

  /** Asks the host to read again. Answers the mark that the verdict of that read carries, or none where the view was opened again instead. */
  async function readAgain(): Promise<number | void> {
    if (recovery || !unsubscribe || snapshot.status?.state === 'closed') return reopen('refresh');
    const view = opened;
    const wasFailed = failed;
    witnessedGeneration = undefined;
    roots?.publish();
    failed = false;
    attempts = [];
    const refresh = sourceSpan(pluginID, resourceType, 'snapshot', 'other');
    refresh.operation = 'refresh';
    pending = refresh;
    try {
      const mark = await refresh.call('Refresh', () => ViewData.Refresh(view.viewId));
      // A view whose pull the host refused is read again once the host has accepted its refresh.
      resumePulling(view.viewId);
      return mark;
    } catch (error) {
      if (closed || view !== opened || recovery) return recovery;
      if (parseAppError(error).code === 'NOT_FOUND') return reopen('refresh');
      failed = wasFailed;
      if (pending === refresh) {
        pending = undefined;
        refresh.end('refresh', rejection(error));
        // Keep the last rows and the host's verdict. A retry that was itself
        // refused gives an existing error a new trace, not a new membership.
        if (terminal && snapshot.state.error && terminal.traceId !== refresh.traceId) {
          terminal = { traceId: refresh.traceId };
          update({});
        }
      }
      throw error;
    }
  }

  /**
   * Waits for the verdict of the read that answers a refresh: a status that carries its mark. The host tells the verdict of the read before once more first, and its word that it reads may never arrive, so nothing else is taken for the
   * answer. A view that closes or fails, and one found gone since `before` was read of `lost` (the read that was asked for may have gone with it), is waited for no longer.
   */
  async function answered(mark: number, before: number) {
    while (
      !closed &&
      !failed &&
      lost === before &&
      snapshot.status?.state !== 'closed' &&
      (snapshot.status?.answers ?? 0) < mark
    ) {
      await new Promise<void>((resolve) => {
        waiting.add(resolve);
      });
    }
  }

  listen(opened);
  visibility.attach(opened.viewId);
  const stopReconnect = onEventsReconnect(() => {
    void reopen('reconnect').catch(() => {});
  });
  const client: SourceViewClient = {
    get mode() {
      return opened.mode;
    },
    subscribe(listener) {
      return addListener(listeners, listener);
    },
    getSnapshot() {
      writable = undefined;
      if (!published) {
        published = Object.freeze({
          ...snapshot,
          records: (publishedRecords ??= new PublishedRecords(snapshot.records)),
        });
        if (membershipFailure) retiredSourceSnapshots.set(published, membershipFailure);
      }
      return published;
    },
    recordCount() {
      return snapshot.records.size;
    },
    async refresh() {
      // A view that stands refused or failed shows nothing new while the host reads again, so only the answer says that the read is over.
      const refused = withdraws(snapshot.state);
      // Read before the request: the view can be lost while the host takes it.
      const before = lost;
      const mark = await readAgain();
      if (refused && mark) await answered(mark, before);
    },
    visible: visibility.visible,
    close() {
      if (closing) return closing;
      closed = true;
      wake();
      stopReconnect();
      wakeRetry?.();
      pending = undefined;
      openViews.delete(client);
      leaveStanding?.();
      const stopped = stopView();
      if (frame !== undefined && typeof cancelAnimationFrame === 'function')
        cancelAnimationFrame(frame);
      clearTimeout(timer);
      listeners.clear();
      releaseHeld();
      closing = stopped;
      return stopped;
    },
  };
  openViews.add(client);
  // A page of one object is no list, and says nothing of one.
  if (given || (JSON.parse(asked.binding) as { source?: string }).source !== 'object')
    leaveStanding = standIn(
      pluginID,
      opened.target?.route?.connection ?? '',
      resourceType,
      client,
      opened.target?.scope ?? undefined,
    );
  try {
    await initial.call('Sync', () => ViewData.Sync(opened.viewId));
  } catch (error) {
    try {
      if (reconnectVersion !== 0) await recovery;
      else if (parseAppError(error).code === 'NOT_FOUND') await reopen();
      else throw error;
    } catch (cause) {
      pending?.end('sync', rejection(cause));
      client.close();
      throw cause;
    }
  }
  return client;
}
