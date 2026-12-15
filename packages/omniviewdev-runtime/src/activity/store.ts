import type {
  ActivityChange,
  ActivityFilter,
  ActivityRecord,
  ActivitySnapshot,
  DiagnosticAction,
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
const hostFields = [
  'actor', 'retryRootId', 'attempt', 'retrySuperseded', 'typeTarget',
  'batchSize', 'batchChild', 'batchSkipped',
] as const;

function fillHostFields(record: ActivityRecord, view: ActivityRecord): ActivityRecord {
  let next = record;
  for (const field of hostFields) {
    const value = view[field];
    if (record[field] !== undefined || value === undefined) continue;
    if (next === record) next = { ...record };
    Object.assign(next, { [field]: value });
  }
  return next;
}

// The host tells a window of its own the label of an agent session in a snapshot and in the reply to the window's own call, and in no change: a change is sent to every window
// and socket, and the label is what links a session to what it did. A label that was seen for a record is true of it for good, as the native fields above are, whichever frame
// carried it and whichever frame came last.
function keepSessionLabel(record: ActivityRecord, ...seen: (ActivityRecord | undefined)[]): ActivityRecord {
  if (record.actor?.kind !== 'agent' || record.actor.sessionLabel !== undefined) return record;
  for (const view of seen) {
    if (view?.actor?.kind === 'agent' && view.actor.sessionLabel !== undefined) {
      return { ...record, actor: { ...record.actor, sessionLabel: view.actor.sessionLabel } };
    }
  }
  return record;
}

function mergeSameRevisionView(current: ActivityRecord, view: ActivityRecord): ActivityRecord {
  let next = fillHostFields(current, view);
  if (current.retryEligible === undefined && view.retryEligible !== undefined) {
    next = { ...next, retryEligible: view.retryEligible };
  }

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

type RecordFrame = 'receipt' | 'change' | 'snapshot' | 'stale-snapshot';
type CancellationProjection = { revision: number; deniedThroughRequest: number };
type ReconnectRead = { suppressedGrantRevision: number; followUp: () => void };

// Internal to ActivityProvider; reconnect is not an activity consumer operation.
export const captureReconnectSnapshot = Symbol('captureReconnectSnapshot');

/** One read model; presentation surfaces never own a second history. */
export class ActivityStore {
  private records = new Map<string, ActivityRecord>();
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
  private emit() {
    this.view = {
      ...this.view,
      records: [...this.records.values()].sort(
        (a, b) => b.createdAt.localeCompare(a.createdAt) || a.id.localeCompare(b.id),
      ),
    };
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
  applyChange = ({ revision, records, removedIds }: ActivityChange) => {
    let changed = false;
    if (removedIds && revision > this.snapshotRevision) {
      for (const id of removedIds) {
        if (revision <= (this.tombstones.get(id) ?? -1)) continue;
        if ((this.records.get(id)?.revision ?? -1) > revision) continue;
        this.tombstones.set(id, revision);
        this.records.delete(id);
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
  private put(record: ActivityRecord, frame: RecordFrame, hydrate = true, changeRevision = -1) {
    if (record.revision <= (this.tombstones.get(record.id) ?? -1)) return false;
    const current = this.records.get(record.id);
    if (!hydrate && !current) return false;

    let next = current ?? record;
    if (hydrate) {
      if (current && record.revision <= current.revision) {
        if (frame !== 'receipt' && record.revision === current.revision) {
          next = mergeSameRevisionView(current, record);
        } else if (current.actor === undefined && record.actor !== undefined) {
          next = { ...current, actor: record.actor };
        }
      } else {
        next = frame === 'receipt' && current ? fillHostFields(record, current) : record;
        if (next.actor === undefined && current?.actor !== undefined) next = { ...next, actor: current.actor };
      }
      next = keepSessionLabel(next, current, record);
    }

    if (next.action?.streaming === true || next.batchSize !== undefined) {
      next = this.projectCancellation(next, record, current, frame, changeRevision);
    }
    if (next === current) return false;
    this.records.set(record.id, next);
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
      this.records.set(id, cleared);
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
          this.records.delete(id);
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
  client: Pick<ActivityClient, 'subscribe' | 'listen' | 'attach' | 'unsubscribe'>,
  signal: AbortSignal,
) {
  const applySubscription = store.captureSnapshot();
  const subscription = await client.subscribe();
  let stop: (() => void) | undefined;
  const dispose = () => {
    stop?.();
    stop = undefined;
    void client.unsubscribe(subscription.id).catch(() => undefined);
  };
  if (signal.aborted) {
    dispose();
    return;
  }
  signal.addEventListener('abort', dispose, { once: true });
  try {
    applySubscription(subscription.snapshot);
    stop = client.listen(subscription.id, store.applyChange);
    const applyAttachment = store.captureSnapshot();
    const snapshot = await client.attach(subscription.id);
    if (!signal.aborted) applyAttachment(snapshot);
  } catch (error) {
    signal.removeEventListener('abort', dispose);
    dispose();
    if (!signal.aborted) throw error;
  }
}
