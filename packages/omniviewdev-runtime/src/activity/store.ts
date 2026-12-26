import type {
  ActivityChange,
  ActivityFilter,
  ActivityRecord,
  ActivitySnapshot,
  DiagnosticAction,
  TaskState,
} from './types';
import type { ActivityClient } from './client';

export const isActiveTask = (record: ActivityRecord) =>
  record.kind === 'task' &&
  !!record.task &&
  ['starting', 'running', 'paused'].includes(record.task.state);
export const needsAttention = (record: ActivityRecord) =>
  record.alert?.state === 'firing' ||
  record.task?.state === 'unknown' ||
  record.task?.state === 'denied' ||
  record.severity === 'error' ||
  record.severity === 'warning';
export type ActivityView = {
  records: ActivityRecord[];
  centerOpen: boolean;
  filter: ActivityFilter;
  pinnedIds: ReadonlySet<string>;
};

// These fields are native view metadata, not part of the SDK record some
// activities return as their immediate receipt. Once observed they remain
// true for this ID (skip and supersession only ever change from absent to set).
const attribution = ['actor', 'origin'] as const;
const hostFields = [
  ...attribution, 'retryRootId', 'attempt', 'retrySuperseded', 'typeTarget',
  'batchSize', 'batchChild', 'batchSkipped', 'unanswered', 'declined', 'unfollowed', 'refused',
] as const;

function fillHostFields(record: ActivityRecord, view: ActivityRecord, fields: readonly (typeof hostFields)[number][] = hostFields): ActivityRecord {
  let next = record;
  for (const field of fields) {
    const value = view[field];
    if (record[field] !== undefined || value === undefined) continue;
    if (next === record) next = { ...record };
    Object.assign(next, { [field]: value });
  }
  return next;
}

// Session and grant labels are immutable for the run. Only a reply to a host window includes
// one; a change is sent to every window and socket and must not erase a label already seen.
function keepSessionLabel(record: ActivityRecord, ...seen: (ActivityRecord | undefined)[]): ActivityRecord {
  if (!record.actor || record.actor.kind === 'you' || record.actor.sessionLabel !== undefined) return record;
  for (const view of seen) {
    if (view?.actor?.kind === record.actor.kind && view.actor.sessionLabel !== undefined) {
      return { ...record, actor: { ...record.actor, sessionLabel: view.actor.sessionLabel } };
    }
  }
  return record;
}

/** A call for texts that is not answered by then has failed. */
const TEXTS_LIMIT_MS = 10_000;

/** The host takes no message without a title: what it wrote was left out, as it is where the call with the texts failed. */
const isBare = ({ kind, presentation }: ActivityRecord) => kind === 'message' && presentation.title === '';

function mergeSameRevisionView(current: ActivityRecord, view: ActivityRecord): ActivityRecord {
  if (isBare(current) && !isBare(view)) return view;

  let next = fillHostFields(current, view);
  if (current.retryEligible === undefined && view.retryEligible !== undefined) {
    next = { ...next, retryEligible: view.retryEligible };
  }

  // The host takes the log out of a run without a durable write: the run has a new revision, and the record has not.
  if (view.run !== undefined && view.run.revision > (current.run?.revision ?? -1)) next = { ...next, run: view.run };

  // Retirement can withdraw a plugin's proposal at the same durable revision.
  // Never accept new proposals from an equal-revision frame: it could be a
  // snapshot or event from immediately before the producer was retired.
  const actions = current.presentation.actions;
  if (current.kind === 'alert' && actions?.some((action) => action.kind === 'resource-action') &&
      !view.presentation.actions?.some((action) => action.kind === 'resource-action')) {
    next = {
      ...next,
      presentation: { ...current.presentation, actions: actions.filter((action) => action.kind !== 'resource-action') },
    };
  }

  return next;
}

function withCancellation(record: ActivityRecord, observed: ActivityRecord['task']): ActivityRecord {
  if (record.task === undefined || !isActiveTask(record)) return record;

  const cancellation = observed?.cancellation ?? 'unsupported';
  const cancelEffect = observed?.cancelEffect;
  if (record.task.cancellation === cancellation && record.task.cancelEffect === cancelEffect) return record;

  const task = { ...record.task, cancellation };
  if (cancelEffect === undefined) delete task.cancelEffect;
  else task.cancelEffect = cancelEffect;
  return { ...record, task };
}

const taskStates: Record<TaskState, true> = {
  starting: true, running: true, paused: true, succeeded: true, failed: true, cancelled: true, denied: true, unknown: true,
};
const alertStates: Record<NonNullable<ActivityRecord['alert']>['state'], true> = { firing: true, resolved: true, unknown: true };

/** A newer host can report a state this window does not know. It says nothing the window can claim, so it is `unknown`. */
function withKnownState(record: ActivityRecord): ActivityRecord {
  const { task, alert } = record;
  if (task && !Object.hasOwn(taskStates, task.state)) return { ...record, task: { ...task, state: 'unknown' } };
  if (alert && !Object.hasOwn(alertStates, alert.state)) return { ...record, alert: { ...alert, state: 'unknown' } };
  return record;
}

/** Where `record` is in a list with the newest first, or where it goes. */
function placeOf(ordered: readonly ActivityRecord[], record: ActivityRecord): number {
  let low = 0;
  let high = ordered.length;
  while (low < high) {
    const middle = (low + high) >>> 1;
    const other = ordered[middle];
    const order = record.createdAt.localeCompare(other.createdAt) || other.id.localeCompare(record.id);
    if (order < 0) low = middle + 1;
    else high = middle;
  }
  return low;
}

type RecordFrame = 'receipt' | 'change' | 'snapshot' | 'stale-snapshot';
type CancellationProjection = { revision: number; deniedThroughRequest: number };
type ReconnectRead = { suppressedGrantRevision: number; followUp: () => void };

// Internal to ActivityProvider; reconnect is not an activity consumer operation.
export const captureReconnectSnapshot = Symbol('captureReconnectSnapshot');

/** One read model; presentation surfaces never own a second history. */
export class ActivityStore {
  private records = new Map<string, ActivityRecord>();
  /** The next view's records, copied from the present ones at the first change since the last emit. */
  private ordered?: ActivityRecord[];
  // Scoped projection can lag the durable revision while SDK receipts update progress.
  private cancellationProjections = new Map<string, CancellationProjection>();
  private tombstones = new Map<string, number>();
  private snapshotRevision = -1;
  // Only current-caller snapshots and socket replacement fence scoped events.
  private callerChangeFloor = -1;
  private reconnectRead?: ReconnectRead;
  private snapshotRequest = 0;
  private listeners = new Set<() => void>();
  private diagnostics = new Map<string, DiagnosticAction[]>();
  /** The messages whose texts are missing, and how they are asked for. */
  private bare = new Set<string>();
  private texts?: { readonly read: () => Promise<void>; asking: boolean; failures: number; pause: number };
  private view: ActivityView = {
    records: [],
    centerOpen: false,
    filter: 'all',
    pinnedIds: new Set(),
  };
  getSnapshot = () => this.view;
  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };
  /** The one place that changes the records: the list changes at the record's place, and is never sorted again. */
  private hold(id: string, next: ActivityRecord | undefined) {
    const ordered = (this.ordered ??= [...this.view.records]);
    const current = this.records.get(id);
    if (next) this.records.set(id, next);
    else this.records.delete(id);
    if (next && isBare(next)) this.bare.add(id);
    else this.bare.delete(id);
    if (current && next && current.createdAt === next.createdAt) {
      ordered[placeOf(ordered, current)] = next;
      return;
    }
    if (current) ordered.splice(placeOf(ordered, current), 1);
    if (next) ordered.splice(placeOf(ordered, next), 0, next);
  }
  private emit() {
    this.view = { ...this.view, records: this.ordered ?? this.view.records };
    this.ordered = undefined;
    if (this.view.centerOpen) {
      const pinnedIds = new Set(this.view.pinnedIds);
      for (const record of this.view.records) {
        if (
          this.view.filter === 'all' ||
          (this.view.filter === 'active' ? isActiveTask(record) : needsAttention(record))
        )
          pinnedIds.add(record.id);
      }
      this.view = { ...this.view, pinnedIds };
    }
    for (const listener of this.listeners) listener();
  }
  /** How missing texts are asked for, for as long as a subscription lives. */
  connectTexts = (read: () => Promise<void>) => {
    const texts = { read, asking: false, failures: 0, pause: 0 };
    this.texts = texts;
    return () => {
      if (this.texts === texts) this.texts = undefined;
    };
  };
  /** Asks for the texts that are missing. */
  readTexts = () => {
    const { texts } = this;
    if (!texts || texts.asking || this.bare.size === 0) return;
    texts.asking = true;
    let limit: ReturnType<typeof setTimeout> | undefined;
    const unanswered = new Promise<never>((_, fail) => {
      limit = setTimeout(() => fail(new Error('No answer')), TEXTS_LIMIT_MS);
    });
    void Promise.race([texts.read(), unanswered]).then(() => {
      texts.failures = 0;
      texts.pause = 0;
    }, () => {
      texts.pause = Math.min(2 ** texts.failures++ - 1, 63);
    }).finally(() => {
      clearTimeout(limit);
      texts.asking = false;
    });
  };
  /** Asks at a change, and more and more seldom while that fails: a gateway refuses the texts for good. */
  readTextsAtChange = () => {
    if (this.texts && this.texts.pause > 0) this.texts.pause--;
    else this.readTexts();
  };
  applyChange = ({ revision, records, removedIds }: ActivityChange) => {
    let changed = false;
    if (removedIds && revision > this.snapshotRevision) {
      for (const id of removedIds) {
        if (revision <= (this.tombstones.get(id) ?? -1)) continue;
        if ((this.records.get(id)?.revision ?? -1) > revision) continue;
        this.tombstones.set(id, revision);
        this.hold(id, undefined);
        this.cancellationProjections.delete(id);
        this.diagnostics.delete(id);
        changed = true;
      }
    }
    if (records) {
      for (const record of records) {
        // An authoritative snapshot can split the revision range of a batch.
        // An equal-revision frame may still narrow an existing record's
        // projection, but cannot reinsert anything absent from the snapshot.
        const hydrate = revision >= this.snapshotRevision &&
          (record.revision > this.snapshotRevision || this.records.get(record.id)?.revision === record.revision);
        if ((hydrate || record.action?.streaming === true || record.batchSize !== undefined) &&
            this.put(record, 'change', hydrate, revision)) changed = true;
      }
    }
    if (changed) this.emit();
  };
  private put(incoming: ActivityRecord, frame: RecordFrame, hydrate = true, changeRevision = -1) {
    const record = withKnownState(incoming);
    if (record.revision <= (this.tombstones.get(record.id) ?? -1)) return false;
    const current = this.records.get(record.id);
    if (!hydrate && !current) return false;

    let next = current ?? record;
    if (hydrate) {
      if (current && record.revision <= current.revision) {
        if (frame !== 'receipt' && record.revision === current.revision) {
          next = mergeSameRevisionView(current, record);
        } else {
          next = fillHostFields(current, record, attribution);
        }
      } else {
        next = current ? fillHostFields(record, current, frame === 'receipt' ? hostFields : attribution) : record;
      }
      next = keepSessionLabel(next, current, record);
    }

    if (next.action?.streaming === true || next.batchSize !== undefined) {
      next = this.projectCancellation(next, record, current, frame, changeRevision);
    }
    if (next === current) return false;
    this.hold(record.id, next);
    return true;
  }
  private projectCancellation(
    record: ActivityRecord,
    incoming: ActivityRecord,
    current: ActivityRecord | undefined,
    frame: RecordFrame,
    changeRevision: number,
  ) {
    const { id } = record;
    if (!isActiveTask(record)) {
      this.cancellationProjections.delete(id);
      return record;
    }
    const revision = incoming.revision;
    const projection = this.cancellationProjections.get(id);
    const observedRevision = projection?.revision ?? -1;
    const task = incoming.task;
    const denied = task?.cancellation === 'unsupported';

    // The host can withdraw Stop without a durable write. A native denial
    // wins at equal revision, including over a snapshot already in flight.
    const withdrawal = frame === 'change' && denied && revision >= observedRevision &&
      (changeRevision > this.callerChangeFloor ||
        (record.action?.streaming === true && changeRevision === this.callerChangeFloor));
    const freshSnapshot = frame === 'snapshot' && revision >= observedRevision &&
      (denied || this.snapshotRequest > (projection?.deniedThroughRequest ?? -1));
    const eligibleChange = frame === 'change' && revision > observedRevision &&
      changeRevision > this.callerChangeFloor;
    // A Stop reply may confirm pending only for an existing grant. Receipts
    // can update the durable row but cannot grant cancellation.
    const pendingReply = frame === 'receipt' && revision > observedRevision &&
      current?.task?.cancellation === 'available' && task?.cancellation === 'requested' &&
      (incoming.retryRootId !== undefined || incoming.batchSize !== undefined);

    const reconnect = this.reconnectRead;
    if (reconnect && eligibleChange && (task?.cancellation === 'available' || task?.cancellation === 'requested')) {
      // Remember only the gap, not the queued event's unverified authority.
      reconnect.suppressedGrantRevision = Math.max(reconnect.suppressedGrantRevision, revision);
    }
    if (withdrawal || (!reconnect && (freshSnapshot || eligibleChange || pendingReply))) {
      const deniedThroughRequest = withdrawal ? this.snapshotRequest : -1;
      if (projection) {
        projection.revision = revision;
        projection.deniedThroughRequest = deniedThroughRequest;
      } else {
        this.cancellationProjections.set(id, { revision, deniedThroughRequest });
      }
      return withCancellation(record, task);
    }
    return withCancellation(record, reconnect ? undefined : current?.task);
  }
  applyRecord = (record: ActivityRecord) => {
    if (record.revision > this.snapshotRevision && this.put(record, 'receipt')) this.emit();
  };
  applySnapshot = (snapshot: ActivitySnapshot) => {
    this.snapshotRequest++;
    this.reconcileSnapshot(snapshot, true);
  };
  /** Track where an asynchronous snapshot was requested, not when its reply arrived. */
  captureSnapshot = () => {
    const request = ++this.snapshotRequest;
    return (snapshot: ActivitySnapshot) => this.reconcileSnapshot(snapshot, request === this.snapshotRequest);
  };
  [captureReconnectSnapshot](followUp: () => void) {
    const apply = this.captureSnapshot();
    this.reconnectRead = { suppressedGrantRevision: -1, followUp };
    let changed = false;
    this.callerChangeFloor = Math.max(this.callerChangeFloor, this.snapshotRevision);
    for (const [id, record] of this.records) {
      this.callerChangeFloor = Math.max(this.callerChangeFloor, record.revision);
      if (record.batchSize === undefined && record.action?.streaming !== true) continue;
      const cleared = withCancellation(record, undefined);
      if (cleared === record) continue;
      this.hold(id, cleared);
      changed = true;
    }
    if (changed) this.emit();
    return apply;
  }
  private reconcileSnapshot(snapshot: ActivitySnapshot, refreshCaller: boolean) {
    const hydrate = snapshot.revision >= this.snapshotRevision;
    if (!hydrate && !refreshCaller) return;
    if (hydrate) {
      const present = new Set(snapshot.records.map((record) => record.id));
      for (const [id, record] of this.records) {
        if (!present.has(id) && record.revision <= snapshot.revision) {
          this.hold(id, undefined);
          this.tombstones.set(id, snapshot.revision);
          this.cancellationProjections.delete(id);
          this.diagnostics.delete(id);
        }
      }
      this.snapshotRevision = snapshot.revision;
    }
    const reconnect = refreshCaller ? this.reconnectRead : undefined;
    if (refreshCaller) {
      this.reconnectRead = undefined;
      this.callerChangeFloor = Math.max(this.callerChangeFloor, snapshot.revision);
    }

    // Even an obsolete caller's reply can hydrate durable records. It never
    // advances the caller fence or overrides a current Stop projection.
    for (const record of snapshot.records) {
      this.put(record, refreshCaller ? 'snapshot' : 'stale-snapshot', hydrate);
    }
    if (reconnect && reconnect.suppressedGrantRevision > snapshot.revision) reconnect.followUp();
    this.emit();
  }
  setDiagnosticActions = (id: string, actions: DiagnosticAction[]) => {
    this.diagnostics.set(id, actions);
    this.emit();
  };
  getDiagnosticActions = (id: string) => this.diagnostics.get(id) ?? [];
  openNotifications = (filter: ActivityFilter = 'all') => {
    const pinnedIds = new Set(
      this.view.records
        .filter(
          (record) =>
            filter === 'all' ||
            (filter === 'active' ? isActiveTask(record) : needsAttention(record)),
        )
        .map((record) => record.id),
    );
    this.view = { ...this.view, centerOpen: true, filter, pinnedIds };
    this.emit();
  };
  closeNotifications = () => {
    this.view = { ...this.view, centerOpen: false, pinnedIds: new Set() };
    this.emit();
  };
}

/** Subscribe, install listener, then arm: no mutation can fall between snapshot and listener. */
export async function connectActivityStore(
  store: ActivityStore,
  client: Pick<ActivityClient, 'subscribe' | 'listen' | 'attach' | 'unsubscribe'> & { attachText?: (id: string) => Promise<ActivitySnapshot> },
  signal: AbortSignal,
) {
  const applySubscription = store.captureSnapshot();
  const subscription = await client.subscribe();
  let stop: (() => void) | undefined;
  let stopTexts: (() => void) | undefined;
  const dispose = () => {
    stop?.();
    stop = undefined;
    stopTexts?.();
    void client.unsubscribe(subscription.id).catch(() => undefined);
  };
  if (signal.aborted) {
    dispose();
    return;
  }
  signal.addEventListener('abort', dispose, { once: true });
  try {
    applySubscription(subscription.snapshot);
    stop = client.listen(subscription.id, (change) => {
      store.applyChange(change);
      store.readTextsAtChange();
    });
    const applyAttachment = store.captureSnapshot();
    const snapshot = await client.attach(subscription.id);
    if (signal.aborted) return;
    applyAttachment(snapshot);
    const { attachText } = client;
    if (attachText) {
      // The host sends the texts from then on too.
      stopTexts = store.connectTexts(async () => {
        const apply = store.captureSnapshot();
        const whole = await attachText(subscription.id);
        if (!signal.aborted) apply(whole);
      });
    }
  } catch (error) {
    signal.removeEventListener('abort', dispose);
    dispose();
    if (!signal.aborted) throw error;
  }
}
