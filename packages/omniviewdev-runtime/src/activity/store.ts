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

function withBatchCancellation(record: ActivityRecord, observed: ActivityRecord['task']): ActivityRecord {
  if (record.batchSize === undefined || record.task === undefined || !isActiveTask(record)) return record;

  const cancellation = observed?.cancellation ?? 'unsupported';
  const cancelEffect = observed?.cancelEffect;
  if (record.task.cancellation === cancellation && record.task.cancelEffect === cancelEffect) return record;

  const task = { ...record.task, cancellation };
  if (cancelEffect === undefined) delete task.cancelEffect;
  else task.cancelEffect = cancelEffect;
  return { ...record, task };
}

type RecordFrame = 'receipt' | 'change' | 'snapshot';

/** One read model; presentation surfaces never own a second history. */
export class ActivityStore {
  private records = new Map<string, ActivityRecord>();
  private tombstones = new Map<string, number>();
  private snapshotRevision = -1;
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
    if (revision < this.snapshotRevision) return;
    let changed = false;
    if (removedIds && revision > this.snapshotRevision) {
      for (const id of removedIds) {
        if (revision <= (this.tombstones.get(id) ?? -1)) continue;
        if ((this.records.get(id)?.revision ?? -1) > revision) continue;
        this.tombstones.set(id, revision);
        this.records.delete(id);
        this.diagnostics.delete(id);
        changed = true;
      }
    }
    if (records) {
      for (const record of records) {
        // An authoritative snapshot can split the revision range of a batch.
        // An equal-revision frame may still narrow an existing record's
        // projection, but cannot reinsert anything absent from the snapshot.
        if ((record.revision > this.snapshotRevision || this.records.get(record.id)?.revision === record.revision) &&
            this.put(record, 'change')) changed = true;
      }
    }
    if (changed) this.emit();
  };
  private put(record: ActivityRecord, frame: RecordFrame) {
    if (record.revision <= (this.tombstones.get(record.id) ?? -1)) return false;
    const current = this.records.get(record.id);
    if (!current) {
      this.records.set(record.id, record);
      return true;
    }
    if (record.revision <= current.revision) {
      let next = current;
      if (frame !== 'receipt' && record.revision === current.revision) {
        next = mergeSameRevisionView(current, record);
        // A snapshot projects the current caller. Changes covered by that
        // snapshot may still withdraw an alert proposal, but their scoped
        // cancellation was already superseded by the snapshot.
        if (frame === 'snapshot' ||
            (record.revision > this.snapshotRevision && record.task?.cancellation === 'unsupported')) {
          next = withBatchCancellation(next, record.task);
        }
      } else if (current.actor === undefined && record.actor !== undefined) {
        next = { ...current, actor: record.actor };
      }
      if (next === current) return false;
      this.records.set(record.id, next);
      return true;
    }
    const next = frame === 'receipt' ? fillHostFields(record, current) : record;
    this.records.set(record.id, next.actor === undefined && current.actor !== undefined
      ? { ...next, actor: current.actor }
      : next);
    return true;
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
  private reconcileSnapshot(snapshot: ActivitySnapshot, refreshCaller: boolean) {
    if (snapshot.revision < this.snapshotRevision) return;
    const present = new Set(snapshot.records.map((record) => record.id));
    for (const [id, record] of this.records) {
      if (!present.has(id) && record.revision <= snapshot.revision) {
        this.records.delete(id);
        this.tombstones.set(id, snapshot.revision);
        this.diagnostics.delete(id);
      }
    }
    for (const record of snapshot.records) {
      // Even a late response can fill the durable hydration gap before
      // Attach. Only the latest read may replace the caller's availability.
      const projected = refreshCaller ? record : withBatchCancellation(record, this.records.get(record.id)?.task);
      this.put(projected, 'snapshot');
    }
    this.snapshotRevision = snapshot.revision;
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
