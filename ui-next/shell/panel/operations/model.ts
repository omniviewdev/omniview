import type { RunAnswer } from '../../activity/run/types';
import { unseenOf, type Unseen } from '../../activity/unseen';
import {
  retryableActivity,
  subjectOf,
  type ActivityRecordLike,
  type ActivitySeverity,
  type QuestionShown,
  type SourceResolver,
  type StopAsked,
} from '../activity';
import type { ToolBadge } from '../badge';
import { failureText } from '../../core/failure';
import { cleanText } from '../../core/fields/text';
import { capped } from '../../core/notices';
import { rowOfMessage, sourceNamed } from './message';
import { progressOf } from './progress';
import type {
  BatchParent,
  CancelFailure,
  Operation,
  OperationState,
  Operations,
  OperationsDeps,
  OperationsSnapshot,
  StopOutcome,
} from './types';
import { CONTACT_LOST } from './words';
import { addListener, tellPresent } from '../../../listen';
import { compareText } from '../../core/values';

// The model of the Operations tool (ch16 S122, S74, S81, S84, S114). It reads the feed's task records (`../activity`: the one subscription the window has to the host's activity service, which the Problems tool reads too) and
// turns them into rows that already hold every decision a table needs: the order (S122: running work first, then the newest), the producer's words for progress, what Cancel may say (S84), what is unread (S81) and the dot the tab
// carries (S114). React reads the answers through `useSyncExternalStore`, so every object the model gives keeps its identity while it says the same: a change of one record makes a new row for that record, a new `rows` array,
// a new snapshot and one notification, and the other rows, the unread counts and the badge keep the objects they had. The feed's error (the service could not be observed) rides in the snapshot as `unavailable`, beside the rows
// the model holds. The model has no timer, no DOM and no framework: the window's own clock is the host's.

type Task = NonNullable<ActivityRecordLike['task']>;
type TaskRecord = ActivityRecordLike & { readonly task: Task };

function hasTask(record: ActivityRecordLike): record is TaskRecord {
  return record.kind === 'task' && record.task !== undefined;
}

/** One record as the model last made its row, and what that row was made from: a record that is the same object, asked about the same cancel, is the same row without asking anybody anything. */
type Entry = { readonly record: TaskRecord; readonly pending: Pending; readonly row: Operation };

const NONE: readonly ActivityRecordLike[] = Object.freeze([]);

const NOT_MUTED: ReadonlySet<string> = new Set();

const EMPTY: OperationsSnapshot = Object.freeze({
  rows: Object.freeze([]),
  messages: Object.freeze([]),
  active: 0,
  unread: Object.freeze({ ids: Object.freeze([]), errors: 0, warnings: 0, questions: 0 }),
  muted: NOT_MUTED,
  badge: undefined,
  unavailable: undefined,
});

/** The states that have not finished. A state this table does not know (a newer host) has finished nothing it can claim: it is not active. */
/** The bounds of a producer's text, which is cleaned: no code that colours a terminal, and none that turns the words around. */
const LINE = 300;
/** The most ids that the host takes in one call. */
const MOST_READ = 1000;
const MESSAGE = 2000;
const ACTIVE: Readonly<Record<OperationState, boolean>> = {
  starting: true,
  running: true,
  paused: true,
  succeeded: false,
  failed: false,
  denied: false,
  cancelled: false,
  unknown: false,
};

const ZERO_STATES: BatchParent['states'] = {
  starting: 0,
  running: 0,
  paused: 0,
  succeeded: 0,
  failed: 0,
  denied: 0,
  cancelled: 0,
  unknown: 0,
  skipped: 0,
};

function latestTasks(records: readonly ActivityRecordLike[]): ReadonlyMap<string, TaskRecord> {
  const tasks = new Map<string, TaskRecord>();
  for (const record of records) {
    if (!hasTask(record) || record.retrySuperseded) {
      continue;
    }

    const root = record.retryRootId ?? record.id;
    const previous = tasks.get(root);
    if (previous === undefined || (record.attempt ?? 1) > (previous.attempt ?? 1)) {
      tasks.set(root, record);
    }
  }

  return tasks;
}

function countBatches(
  tasks: ReadonlyMap<string, TaskRecord>,
): ReadonlyMap<string, BatchParent> | undefined {
  let counts:
    | Map<
        string,
        {
          kind: 'parent';
          total: number;
          observed: number;
          stalled?: number;
          unfollowed?: number;
          states: Record<keyof BatchParent['states'], number>;
        }
      >
    | undefined;
  for (const record of tasks.values()) {
    if (record.batchSize !== undefined) {
      (counts ??= new Map()).set(record.id, {
        kind: 'parent',
        total: record.batchSize,
        observed: 0,
        states: { ...ZERO_STATES },
      });
    }
  }

  if (counts === undefined) {
    return undefined;
  }

  for (const record of tasks.values()) {
    if (!record.batchChild || record.parentId === undefined) {
      continue;
    }

    const batch = counts.get(record.parentId);
    if (batch !== undefined) {
      batch.observed += 1;
      batch.states[record.batchSkipped ? 'skipped' : record.task.state] += 1;
      if (ACTIVE[record.task.state] && record.run?.stalled) {
        batch.stalled = (batch.stalled ?? 0) + 1;
      }

      if (record.unfollowed) {
        batch.unfollowed = (batch.unfollowed ?? 0) + 1;
      }
    }
  }

  return counts;
}

/** Whether a member of a batch goes on, or went on, after the batch had ended. */
function hasOutlived(record: TaskRecord, tasks: ReadonlyMap<string, TaskRecord>): boolean {
  const parent =
    record.batchChild === true && record.parentId !== undefined
      ? tasks.get(record.parentId)
      : undefined;
  return (
    parent !== undefined &&
    !ACTIVE[parent.task.state] &&
    (ACTIVE[record.task.state] ||
      Date.parse(record.finishedAt ?? '') > Date.parse(parent.finishedAt ?? ''))
  );
}

/** What a task is about: its object, or for a report with none what it does. An action on no single object has none, because its record does not say on which. */
const keys = new WeakMap<TaskRecord, string>();

function keyOfWork(record: TaskRecord): string | undefined {
  const {
    action,
    source: { pluginID, connectionID, resource },
    presentation,
  } = record;
  if (action !== undefined && resource === undefined) {
    return undefined;
  }

  let key = keys.get(record);
  if (key === undefined) {
    const { provider, authority, type, scope, id } = resource?.reference.address ?? {};
    key = JSON.stringify([
      pluginID,
      connectionID,
      resource === undefined ? presentation.title : undefined,
      provider,
      authority,
      type,
      scope?.map(({ dimension, value }) => [dimension, value]),
      id,
    ]);
    keys.set(record, key);
  }

  return key;
}

/** When the last run that succeeded began, for each object: the failures before it give way to it, a failed update to its rollback too. An action that only reads repairs nothing. */
function repairsOf(tasks: ReadonlyMap<string, TaskRecord>): ReadonlyMap<string, number> {
  const repairs = new Map<string, number>();
  for (const record of tasks.values()) {
    const key =
      record.task.state === 'succeeded' && record.action?.effect !== 'read'
        ? keyOfWork(record)
        : undefined;
    if (key !== undefined) {
      repairs.set(key, Math.max(repairs.get(key) ?? 0, Date.parse(record.createdAt)));
    }
  }

  return repairs;
}

/** A batch that was cleared was cleared with its members, but for one that ended after it: nobody had seen how. The old interface sets `toastDismissed` too, when a person closes the toast of a record. */
function isDealt(
  record: TaskRecord,
  tasks: ReadonlyMap<string, TaskRecord>,
  repairs: ReadonlyMap<string, number>,
): boolean {
  const { state } = record.task;
  if (state !== 'failed' && state !== 'unknown' && state !== 'denied') {
    return false;
  }

  if (
    record.visibility.toastDismissed === true ||
    (record.batchChild === true &&
      record.parentId !== undefined &&
      tasks.get(record.parentId)?.visibility.toastDismissed === true &&
      !hasOutlived(record, tasks))
  ) {
    return true;
  }

  const key = state === 'denied' ? undefined : keyOfWork(record);
  return key !== undefined && (repairs.get(key) ?? 0) > Date.parse(record.createdAt);
}

/** How much a severity asks of a person; success is the least. A record whose severity is not one of the four (a newer host) asks nothing more of a state than the state asks. */
const RANK: Readonly<Record<ActivitySeverity, number>> = {
  success: 0,
  info: 1,
  warning: 2,
  error: 3,
};

/** S74: what a finished task's own state says of it. The record's own severity raises it and never lowers it. */
const OF_STATE: Readonly<Record<OperationState, ActivitySeverity>> = {
  starting: 'info',
  running: 'info',
  paused: 'info',
  succeeded: 'success',
  failed: 'error',
  denied: 'info',
  cancelled: 'info',
  unknown: 'warning',
};

/** S81: a finished task needs a look when it failed, has an unknown outcome, or when its record says so, and nobody has had it. An active task is never unread: it becomes unread when it finishes. */
function unreadOf(
  record: ActivityRecordLike,
  state: OperationState,
  active: boolean,
): Operation['unread'] {
  if (active || record.visibility.read) {
    return undefined;
  }

  const own = OF_STATE[state];
  const severity = RANK[record.severity] > RANK[own] ? record.severity : own;
  return severity === 'error' || severity === 'warning' ? severity : undefined;
}

/** What a stop that this window asked for, and the host has not answered, says in its row. */
type Pending = 'asking' | 'requested' | undefined;

/** S84: Cancel is the producer's word and nothing else. A request that is pending, the host's or this window's, is `requested` for as long as the work is active. */
function cancelOf(task: Task, active: boolean, pending: Pending): Operation['cancel'] {
  if (!active) {
    return 'none';
  }

  switch (task.cancellation) {
    case 'available':
      return pending ?? 'available';
    case 'requested':
    case 'acknowledged':
      return 'requested';
    case 'unsupported':
      return 'none';
  }
}

/** The plugin a record names, or `undefined` for the host's own work: an empty id is no plugin. */
const pluginOf = (record: ActivityRecordLike): string | undefined =>
  record.source.pluginID === '' ? undefined : record.source.pluginID;

/** Where the target of a record is within its connection. A query over several places names none. */
function scopeOf({ source: { resource }, typeTarget }: TaskRecord): string | undefined {
  const values =
    resource?.reference.address.scope?.map(({ value }) => value) ??
    typeTarget?.scope?.flatMap((entry) =>
      entry.match === 'oneOf' && entry.values.length === 1 ? entry.values : [],
    ) ??
    [];
  return values.length === 0 ? undefined : values.join(' / ');
}

/** What the host writes of where a yes came from (`saidYes`). Records that were kept before the cause took its place hold it as the message of a failure. */
const YES_NOTES: ReadonlySet<string | undefined> = new Set([
  'Confirmed in the window',
  'Started from a form',
  "Confirmed on the page's sheet",
  'Started from the page',
]);

/** Why a run that failed did, in the words a list of runs shows for it: its message, else its details, never the note of who said yes. */
export function reasonOf({ presentation: { message, details } }: ActivityRecordLike): string {
  const said = [message, details].find(
    (text) => text !== undefined && text !== '' && !YES_NOTES.has(text),
  );
  return said === undefined
    ? 'The request was not accepted.'
    : failureText(cleanText(said, MESSAGE)).text;
}

/** The connection that a run changes: the one of its source, which the window calls `target`, or the one that its plugin borrowed. */
function reachedBy(
  { source, lender }: ActivityRecordLike,
  target: string | undefined,
  resolve: SourceResolver,
): Operation['on'] {
  const { pluginID: plugin = '', connectionID: key = '' } = lender ?? source;
  const name = lender === undefined ? target : resolve.connection(plugin, key);
  return plugin === '' || key === ''
    ? undefined
    : { plugin, key, name: name ?? 'Connection not known' };
}

function rowOf(
  id: string,
  record: TaskRecord,
  pending: Pending,
  retry: Operation['retry'],
  parent: BatchParent | undefined,
  outlived: boolean,
  dealt: boolean,
  resolve: SourceResolver,
): Operation {
  const { task } = record;
  const batch: Operation['batch'] =
    record.batchChild && record.parentId !== undefined
      ? {
          kind: 'child',
          parentId: record.parentId,
          skipped: record.batchSkipped === true,
          ...(outlived ? { outlived } : {}),
        }
      : parent;
  const address = record.source.resource?.reference.address;
  const plugin = pluginOf(record);
  const connection = record.source.connectionID;
  const target =
    plugin === undefined || connection === undefined
      ? undefined
      : resolve.connection(plugin, connection);
  // Nothing was run, so nothing failed.
  const state = record.unanswered ? 'denied' : task.state;
  const active = ACTIVE[state];
  const { title } = record.presentation;
  const failed = !active && state !== 'succeeded';
  const note = failed
    ? [record.presentation.message, record.presentation.details].find(
        (text) => YES_NOTES.has(text) && text !== undefined,
      )
    : undefined;
  // The host's words for it say no place, and the row knows it.
  const message =
    record.unfollowed && target !== undefined
      ? `Goes on in ${target}`
      : note !== undefined && record.presentation.message === note
        ? undefined
        : record.presentation.message;
  const details =
    note !== undefined && record.presentation.details === note
      ? undefined
      : record.presentation.details;
  const said =
    message ?? (active ? undefined : (details ?? (task.unknownReason ? CONTACT_LOST : undefined)));
  const cause = said === undefined ? undefined : failureText(cleanText(said, MESSAGE));
  // What it said last, where it did not say itself how it ended.
  const raw =
    cause?.raw ??
    ((state === 'unknown' || state === 'cancelled') &&
    message !== undefined &&
    details !== undefined &&
    details !== message
      ? cleanText(details, MESSAGE)
      : undefined);
  const scope = scopeOf(record);
  const { actor } = record;
  const actorLabel =
    actor?.kind === 'agent'
      ? actor.sessionLabel
        ? `Agent · Session ${actor.sessionLabel}`
        : 'Agent'
      : actor?.kind === 'automation'
        ? actor.sessionLabel
          ? `Automation · Grant ${actor.sessionLabel}`
          : 'Automation'
        : actor?.kind === 'you'
          ? 'You'
          : undefined;
  const origin =
    record.origin === undefined || plugin === undefined || connection === undefined
      ? undefined
      : { kind: record.origin.kind, finding: { plugin, connection, id: record.origin.findingID } };
  return {
    id,
    ...(origin === undefined ? {} : { origin }),
    ...(record.attempt === undefined ? {} : { attempt: { id: record.id, number: record.attempt } }),
    ...(batch === undefined ? {} : { batch }),
    ...(address === undefined ? {} : { object: cleanText(address.id, LINE) }),
    ...(scope === undefined ? {} : { scope }),
    ...(record.unanswered ? { unanswered: true } : {}),
    ...(record.declined ? { declined: true } : {}),
    ...(record.action === undefined && record.batchSize === undefined ? {} : { ofAction: true }),
    ...(note === undefined ? {} : { note }),
    ...(record.unfollowed ? { unfollowed: true } : {}),
    ...(active && record.stopPending ? { stopPending: true } : {}),
    ...(active && task.cancelEffect === 'detach' ? { leavesWork: true } : {}),
    ...(active && record.asking ? { asks: true, turn: record.turn ?? 0 } : {}),
    ...(record.run === undefined ? {} : { run: record.run }),
    ...(retry === undefined ? {} : { retry }),
    title: cleanText(title, LINE),
    actorLabel,
    own:
      (plugin !== undefined || record.via !== 'host') &&
      actor === undefined &&
      record.action === undefined,
    ...(record.action?.effect === 'read' &&
    (actor?.kind === 'agent' || actor?.kind === 'automation') &&
    record.answeredAt === undefined &&
    record.severity !== 'warning' &&
    record.severity !== 'error'
      ? { reads: true }
      : {}),
    state,
    active,
    progress: state === 'succeeded' ? undefined : progressOf(record.presentation.progress),
    source: sourceNamed(record, resolve),
    target,
    ...(plugin === undefined || connection === undefined || target === undefined
      ? {}
      : { connection: { kind: 'connection', plugin, connection } }),
    on: reachedBy(record, target, resolve),
    startedAt: Date.parse(record.createdAt),
    ...(record.answeredAt === undefined ? {} : { answeredAt: Date.parse(record.answeredAt) }),
    endedAt: active || record.finishedAt === undefined ? undefined : Date.parse(record.finishedAt),
    dealt,
    cancel: batch?.kind === 'child' && !outlived ? 'none' : cancelOf(task, active, pending),
    unread: dealt ? undefined : unreadOf(record, state, active),
    subject: subjectOf(record.source, resolve, record.presentation.actions),
    message: cause?.text,
    ...(raw === undefined ? {} : { raw }),
  };
}

/** Whether two values say the same: the same value, or objects of the same members that say the same (a row's source, progress and subject are flat). A time that cannot be read is NaN, which is the same as itself here. */
function same(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) {
    return true;
  }

  if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null) {
    return false;
  }

  const left = Object.entries(a);
  return (
    left.length === Object.keys(b).length &&
    left.every(([key, value]) => same(value, (b as Record<string, unknown>)[key]))
  );
}

/** The instant a row sorts by. A record whose time cannot be read sorts as the oldest, so the order stays a total one whatever a producer sent. */
const startOf = (row: Operation): number => (Number.isNaN(row.startedAt) ? 0 : row.startedAt);

/** S122: running work first, each group newest first; a tie of time goes by the id, so the order never depends on how the feed lists the records. */
const byRecency = (a: Operation, b: Operation): number =>
  Number(b.active) - Number(a.active) || startOf(b) - startOf(a) || compareText(a.id, b.id);

const byLastTold = (a: Operation, b: Operation): number =>
  (b.endedAt ?? b.startedAt) - (a.endedAt ?? a.startedAt) || (a.id < b.id ? -1 : 1);

function parentOf(row: Operation, entries: ReadonlyMap<string, Entry>): Operation | undefined {
  const parent = row.batch?.kind === 'child' ? entries.get(row.batch.parentId)?.row : undefined;
  return parent?.batch?.kind === 'parent' ? parent : undefined;
}

function inBatchOrder(a: Operation, b: Operation, entries: ReadonlyMap<string, Entry>): number {
  const aRoot = parentOf(a, entries) ?? a;
  const bRoot = parentOf(b, entries) ?? b;
  if (aRoot !== bRoot) {
    return byRecency(aRoot, bRoot);
  }

  return Number(b === bRoot) - Number(a === aRoot) || byRecency(a, b);
}

/** S114: a dot while a failure is unread, else a dot while a warning is, never a count (running work is counted by the status bar). The words are the tab's accessible name: "Activity, 2 unread failures". */
function badgeOf({ errors, warnings, questions }: Unseen, isTold: boolean): ToolBadge | undefined {
  if (errors > 0) {
    const noun = isTold ? 'error' : 'failure';
    return {
      kind: 'dot',
      tone: 'error',
      label: `${capped(errors)} unread ${noun}${errors === 1 ? '' : 's'}`,
    };
  }

  if (questions > 0) {
    return {
      kind: 'dot',
      tone: 'warning',
      label: `${capped(questions)} ${questions === 1 ? 'needs' : 'need'} an answer`,
    };
  }

  return warnings > 0
    ? {
        kind: 'dot',
        tone: 'warning',
        label: `${capped(warnings)} unread ${warnings === 1 ? 'warning' : 'warnings'}`,
      }
    : undefined;
}

/** What a call of the feed does as a promise, whether it throws before it returns one or rejects after: the call is made at once, and a failure of either kind is a rejection. */
const asked = async <T>(call: () => Promise<T>): Promise<T> => call();

export function createOperations(deps: OperationsDeps): Operations {
  const { feed, resolve, retry: retryAction } = deps;
  const listeners = new Set<() => void>();
  /** The cancels this window asked for and the host has not answered: while one is here the row says `requested`. */
  const inflight = new Map<
    string,
    { readonly done: Promise<StopOutcome>; readonly says: Pending }
  >();
  /** The host's question for the stop of an attempt, from when the window drew it until the yes. */
  const questions = new Map<
    string,
    { readonly answer: Promise<StopAsked | undefined>; apart: boolean; failed: boolean }
  >();
  /** Attempt ID to root ID, from explicit launch through admission until the feed catches up. */
  const openingRetry = new Map<string, string>();
  /** Who is attached to the feed. The feed has one listener of the model's for as long as there is any. */
  const attachments = new Set<Record<string, unknown>>();
  let stop: (() => void) | undefined;
  let stopRetry: (() => void) | undefined;
  let stopMuted: (() => void) | undefined;
  let held: readonly ActivityRecordLike[] = NONE;
  let tasks: ReadonlyMap<string, TaskRecord> = new Map();
  let batches: ReadonlyMap<string, BatchParent> | undefined;
  let repairs: ReadonlyMap<string, number> = new Map();
  let entries = new Map<string, Entry>();
  let messages = new Map<
    string,
    { readonly record: ActivityRecordLike; readonly row: Operation }
  >();
  let snapshot = EMPTY;
  /** What the feed said of whether the service can be observed when the model last read it. */
  let failure: string | undefined;

  function emit(): void {
    tellPresent(listeners);
  }

  /** Makes the snapshot of these rows. What is the same as what the snapshot had keeps its object; the listeners are told once, and only when something changed. */
  function publish(rows: Operation[]): void {
    const previous = snapshot;
    const unchanged =
      previous.rows.length === rows.length &&
      previous.rows.every((row, index) => row === rows[index]);
    let active = 0;
    const ids: string[] = [];
    for (const row of rows) {
      active += Number(
        row.active &&
          ((row.batch?.kind === 'child' && row.batch.outlived === true) ||
            parentOf(row, entries) === undefined),
      );
      if (row.unread !== undefined) {
        ids.push(row.attempt?.id ?? row.id);
      }
    }

    const told = [...messages.values()].map(({ row }) => row).sort(byLastTold);
    ids.push(...told.filter((row) => row.told?.isNew).map(({ id }) => id));
    const muted = deps.muted?.get() ?? NOT_MUTED;
    const unseen = unseenOf([...rows, ...told], muted);

    const shownMessages =
      previous.messages.length === told.length &&
      previous.messages.every((row, index) => row === told[index])
        ? previous.messages
        : told;
    const list = unchanged ? previous.rows : rows;
    const sameIds =
      previous.unread.ids.length === ids.length &&
      previous.unread.ids.every((id, index) => id === ids[index]);
    const unread =
      sameIds &&
      previous.unread.errors === unseen.errors &&
      previous.unread.warnings === unseen.warnings &&
      previous.unread.questions === unseen.questions
        ? previous.unread
        : { ids: sameIds ? previous.unread.ids : ids, ...unseen };
    const wanted = badgeOf(unseen, unseenOf(told, muted).errors > 0);
    const badge = same(previous.badge, wanted) ? previous.badge : wanted;
    if (
      list === previous.rows &&
      shownMessages === previous.messages &&
      unread === previous.unread &&
      badge === previous.badge &&
      muted === previous.muted &&
      failure === previous.unavailable
    ) {
      return;
    }

    snapshot = {
      rows: list,
      messages: shownMessages,
      active,
      unread,
      muted,
      badge,
      unavailable: failure,
    };
    emit();
  }

  function deriveMessages(refreshNames: boolean): void {
    const next: typeof messages = new Map();
    for (const record of held) {
      if (record.kind === 'message') {
        const old = messages.get(record.id);
        const row =
          !refreshNames && old?.record === record ? old.row : rowOfMessage(record, resolve);
        next.set(record.id, {
          record,
          row: old !== undefined && same(old.row, row) ? old.row : row,
        });
      }
    }

    messages = next;
  }

  /** Unchanged attempts keep their row without asking for names or current action evidence again. */
  function derive(refreshNames: boolean, refreshActions = false): void {
    const next = new Map<string, Entry>();
    const rows: Operation[] = [];
    for (const [id, record] of tasks) {
      const old = entries.get(id);
      const pending = inflight.get(record.id)?.says;
      const parent = batches?.get(id);
      const dealt = isDealt(record, tasks, repairs);
      const outlived = hasOutlived(record, tasks);
      const canRetry =
        retryAction !== undefined &&
        failure === undefined &&
        retryableActivity(record) &&
        (!refreshActions && old?.record === record
          ? old.row.retry !== undefined
          : retryAction.available(record));
      const retryState = canRetry
        ? openingRetry.has(record.id)
          ? 'requested'
          : 'available'
        : undefined;
      let entry: Entry;
      if (
        !refreshNames &&
        old?.record === record &&
        old.pending === pending &&
        old.row.retry === retryState &&
        old.row.dealt === dealt &&
        outlived === (old.row.batch?.kind === 'child' && old.row.batch.outlived === true) &&
        (parent === undefined || same(old.row.batch, parent))
      ) {
        entry = old;
      } else {
        const row = rowOf(id, record, pending, retryState, parent, outlived, dealt, resolve);
        entry = { record, pending, row: old !== undefined && same(old.row, row) ? old.row : row };
      }

      next.set(id, entry);
      rows.push(entry.row);
    }

    entries = next;
    deriveMessages(refreshNames);
    publish(rows.sort(batches === undefined ? byRecency : (a, b) => inBatchOrder(a, b, next)));
  }

  function read(refreshActions = false): void {
    const records = feed.getSnapshot();
    const error = feed.getError();
    if (records !== held || error !== failure || refreshActions) {
      if (records !== held) {
        held = records;
        tasks = latestTasks(records);
        batches = countBatches(tasks);
        repairs = repairsOf(tasks);
        for (const [attempt, root] of openingRetry) {
          const latest = tasks.get(root);
          if (latest?.id !== attempt || !retryableActivity(latest)) {
            openingRetry.delete(attempt);
          }
        }
      }

      refreshActions ||= error !== failure;
      failure = error;
      derive(false, refreshActions);
    }
  }

  function currentAttempt(id: string, attemptId: string): Entry | undefined {
    const entry = entries.get(id);
    return entry?.record.id === attemptId ? entry : undefined;
  }

  async function retry(id: string, attemptId: string): Promise<void> {
    read();
    const entry = currentAttempt(id, attemptId);
    if (retryAction === undefined || entry?.row.retry !== 'available') {
      return;
    }

    openingRetry.set(attemptId, id);
    derive(false);
    let admitted = false;
    try {
      admitted = await retryAction.run(
        entry.record,
        () => {
          read();
          const current = currentAttempt(id, attemptId);
          return (
            failure === undefined && current !== undefined && retryableActivity(current.record)
          );
        },
        feed.subscribe,
      );
    } catch {
      // The action flow already reports its own failure; this is not a failed Cancel.
    } finally {
      if (!admitted && openingRetry.delete(attemptId)) {
        derive(false);
      }
    }
  }

  function report(failure: CancelFailure): void {
    try {
      deps.fail?.(failure);
    } catch (error) {
      console.warn(`The handler of a failed cancel of "${failure.title}" threw`, error);
    }
  }

  async function askStop(id: string, attemptId = id): Promise<boolean> {
    // A question that did not come is asked for again with the yes, and its failure is told then.
    const question: { answer: Promise<StopAsked | undefined>; apart: boolean; failed: boolean } = {
      answer: asked(async () => feed.askStop(attemptId)).catch(() => {
        question.failed = true;
        return undefined;
      }),
      apart: false,
      failed: false,
    };
    questions.set(attemptId, question);
    const answer = await question.answer;
    question.apart = answer?.apart === true;
    return question.apart || answer?.none === true;
  }

  async function cancel(id: string, attemptId = id): Promise<StopOutcome> {
    // Who asks is known before the row says that the run stops.
    if (questions.get(attemptId)?.failed === true) {
      await askStop(id, attemptId);
    }

    const question = questions.get(attemptId);
    questions.delete(attemptId);
    const pending = inflight.get(attemptId);
    if (pending !== undefined) {
      return pending.done;
    }

    // A cancel retry can outlive its row. Refresh before asking the producer about this exact attempt.
    read();
    const entry = currentAttempt(id, attemptId);
    if (entry?.row.cancel !== 'available') {
      return entry?.record ?? 'failed';
    }

    const { title } = entry.row;
    const plugin = pluginOf(entry.record);
    // The app's TypeScript library (ES2023) has no `Promise.withResolvers`: the promise is made with the executor.
    let resolveDone: (outcome: StopOutcome) => void = () => undefined;
    const done = new Promise<StopOutcome>((resolve) => {
      resolveDone = resolve;
    });
    inflight.set(attemptId, { done, says: question?.apart === true ? 'asking' : 'requested' });
    derive(false);
    const finish = (outcome: StopOutcome, failed?: { readonly error: unknown }): void => {
      try {
        inflight.delete(attemptId);
        // The row says what it said before the call, and has said it before the host is told: a way to ask again that is used at once finds a row that can be asked for.
        derive(false);
        if (failed !== undefined) {
          report({
            id: attemptId,
            title,
            plugin,
            error: failed.error,
            running: currentAttempt(id, attemptId)?.row.active ?? false,
            retry: () => {
              void askStop(id, attemptId).then(async () => cancel(id, attemptId));
            },
          });
        }
      } finally {
        resolveDone(outcome);
      }
    };

    void asked(async () =>
      feed.cancel(attemptId, question === undefined ? undefined : (await question.answer)?.id),
    ).then(
      (record) => {
        finish(record ?? 'declined');
      },
      (error: unknown) => {
        finish('failed', { error });
      },
    );
    return done;
  }

  async function answer(id: string): Promise<void> {
    const isAsking = () => entries.get(id)?.row.asks === true;
    const entry = entries.get(id);
    if (entry === undefined || !isAsking()) {
      return;
    }

    const told = await asked(async () => feed.showQuestion(entry.record.id)).catch(
      (error: unknown): QuestionShown => {
        console.warn(`The question of "${entry.row.title}" could not be shown`, error);
        return { shown: false, another: false };
      },
    );
    if (told.shown || !isAsking()) {
      return;
    }

    if (!told.another) {
      deps.unanswerable?.(entry.row.title);
      return;
    }

    const other = [...entries.values()].find(({ record }) => record.id === told.other)?.row;
    deps.unanswerable?.(
      entry.row.title,
      other === undefined
        ? {}
        : {
            title: other.title,
            answer: () => {
              void answer(other.id);
            },
          },
    );
  }

  async function markRead(ids: readonly string[]): Promise<void> {
    for (let from = 0; from < ids.length; from += MOST_READ) {
      const part = ids.slice(from, from + MOST_READ);
      await asked(async () => feed.markRead(part)).catch((error: unknown) => {
        console.warn(`Could not mark ${String(part.length)} operations read`, error);
      });
    }
  }

  async function readRun(id: string): Promise<RunAnswer | undefined> {
    try {
      return await feed.readRun?.(id);
    } catch (error) {
      console.warn(`Could not read how the operation ${id} stands`, error);
      return undefined;
    }
  }

  async function refusedOf(
    ids: readonly string[],
    call: (id: string) => Promise<unknown>,
  ): Promise<readonly string[]> {
    const answers = await Promise.allSettled(ids.map(async (id) => asked(async () => call(id))));
    return ids.filter((_, index) => answers[index]?.status === 'rejected');
  }

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => addListener(listeners, listener),
    attach: () => {
      const attachment = {};
      attachments.add(attachment);
      if (attachments.size === 1) {
        stop = feed.subscribe(read);
        stopMuted = deps.muted?.subscribe(() => {
          derive(false);
        });
        stopRetry = retryAction?.subscribe(() => {
          read(true);
        });
      }

      read(attachments.size === 1 && retryAction !== undefined);
      return () => {
        if (attachments.delete(attachment) && attachments.size === 0) {
          stop?.();
          stop = undefined;
          stopRetry?.();
          stopRetry = undefined;
          stopMuted?.();
          stopMuted = undefined;
        }
      };
    },
    refresh: () => {
      derive(true);
    },
    askStop,
    cancel,
    answer,
    retry,
    markRead,
    readRun,
    shows: (plugin, connection, address) =>
      deps.resolve.shows?.(plugin, connection, address) === true,
    clear: async (ids) => refusedOf(ids, feed.clear),
    restore: async (ids) => refusedOf(ids, feed.restore),
  };
}
