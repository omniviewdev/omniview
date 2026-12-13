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

  if (view.batchSize !== undefined && view.task?.cancellation === 'unsupported' &&
      current.task !== undefined && current.task.cancellation !== 'unsupported') {
    const task: NonNullable<ActivityRecord['task']> = { ...current.task, cancellation: 'unsupported' };
    delete task.cancelEffect;
    next = { ...next, task };
  }
  return next;
}

/** One read model; presentation surfaces never own a second history. */
export class ActivityStore {
  private records = new Map<string, ActivityRecord>();
  private tombstones = new Map<string, number>();
  private snapshotRevision = -1;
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
            this.put(record, true)) changed = true;
      }
    }
    if (changed) this.emit();
  };
  private put(record: ActivityRecord, fromHost = false) {
    if (record.revision <= (this.tombstones.get(record.id) ?? -1)) return false;
    const current = this.records.get(record.id);
    if (!current) {
      this.records.set(record.id, record);
      return true;
    }
    if (record.revision <= current.revision) {
      const next = fromHost && record.revision === current.revision
        ? mergeSameRevisionView(current, record)
        : current.actor === undefined && record.actor !== undefined
          ? { ...current, actor: record.actor }
          : current;
      if (next === current) return false;
      this.records.set(record.id, next);
      return true;
    }
    const next = fromHost ? record : fillHostFields(record, current);
    this.records.set(record.id, next.actor === undefined && current.actor !== undefined
      ? { ...next, actor: current.actor }
      : next);
    return true;
  }
  applyRecord = (record: ActivityRecord) => {
    if (record.revision > this.snapshotRevision && this.put(record)) this.emit();
  };
  applySnapshot = (snapshot: ActivitySnapshot) => {
    if (snapshot.revision < this.snapshotRevision) return;
    const present = new Set(snapshot.records.map((record) => record.id));
    for (const [id, record] of this.records) {
      if (!present.has(id) && record.revision <= snapshot.revision) {
        this.records.delete(id);
        this.tombstones.set(id, snapshot.revision);
        this.diagnostics.delete(id);
      }
    }
    for (const record of snapshot.records) this.put(record, true);
    this.snapshotRevision = snapshot.revision;
    this.emit();
  };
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
    store.applySnapshot(subscription.snapshot);
    stop = client.listen(subscription.id, store.applyChange);
    const snapshot = await client.attach(subscription.id);
    if (!signal.aborted) store.applySnapshot(snapshot);
  } catch (error) {
    signal.removeEventListener('abort', dispose);
    dispose();
    if (!signal.aborted) throw error;
  }
}
