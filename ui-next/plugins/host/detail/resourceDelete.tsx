import { isIconName } from '@omniviewdev/kit';
import {
  addressKey,
  parseAppError,
  type ActionDescriptor,
  type AppError,
  type HostRecord,
  type ResourceReference,
} from '@omniviewdev/runtime/ui/v2';
import { useCallback, useLayoutEffect, useRef } from 'react';
import { getConnectionReadinessGeneration } from '../../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';
import { MAX_RESOURCE_DELETE_TARGETS } from '../../../../packages/omniviewdev-runtime/src/resource/v2/delete';
import type {
  ListSelectionAction,
  ListSelectionBatch,
  ListSelectionOptions,
} from '../../../page/selection';
import type { NoticesStore } from '../../../shell';
import { LIMITS } from '../../../shell/core/notices';
import { line } from '../../../shell/core/notices/text';
import type { ResourceDeleteTargetV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { runBuiltinDelete, type DeleteActionHost } from '../actions/project/delete';
import type { PluginSource } from '../context/contributions';
import { placeNow, type PlaceHost } from './detailScope';

const MAX_RECENT_REQUESTS = MAX_RESOURCE_DELETE_TARGETS * 10;
const UNAVAILABLE =
  'The resources are no longer available for deletion. Refresh and select them again.';
const UNPINNED = 'Refresh the resource to verify its identity and revision before deleting it.';
const ALREADY_REQUESTED = 'Deletion has already been requested for a selected resource.';
// The titles the host gives an object it found gone or replaced (`errDeleteGone`, `errDeleteReplaced`). A notice's line is short, and holds these words beside the objects' names.
const LOST: ReadonlyMap<string, string> = new Map([
  ['Resource gone', 'gone.'],
  ['Resource replaced', 'replaced.'],
]);
const RESOURCE_WITNESS = 'resource:';
const OPAQUE_WITNESS = 'opaque:';

type Owner = PlaceHost['entry'];
type SnapshotTarget = ResourceDeleteTargetV1 & {
  readonly reference: ResourceReference & { readonly incarnation: string };
  readonly expectedRevision: string;
  readonly key: string;
  readonly addressKey: string;
};
type DeleteSelection = Pick<ListSelectionBatch<unknown>, 'rowKeys' | 'current' | 'clear'>;
type AskPageResourceDelete = (
  targets: readonly ResourceDeleteTargetV1[] | undefined,
  selection?: DeleteSelection,
) => void;
export type DisplayedDeleteTarget = {
  readonly reference: ResourceReference;
  readonly revision: string;
  readonly witness: string;
};

type PageEvidence = { readonly scope?: unknown; readonly refresh: () => Promise<void> } & (
  | {
      readonly key: string | undefined;
      readonly readDisplayed: () => DisplayedDeleteTarget | undefined;
    }
  | {
      readonly verifySelection:
        | ((targets: readonly SnapshotTarget[], rowKeys: readonly string[] | undefined) => boolean)
        | undefined;
    }
);

/** How a page says what its Delete would be of, and takes that back (`null`). */
export type BindPageDelete = (evidence: PageEvidence | null) => void;

type DeleteOrigin = {
  readonly owner: Owner;
  readonly connection: string;
  readonly current: () => boolean;
  readonly stillReady: (targets: readonly SnapshotTarget[]) => boolean;
  readonly watch: (notify: () => void) => () => void;
  readonly refresh: () => void;
  /** The plural of the targets' type, as the page names it. */
  readonly many?: string | undefined;
  readonly selection?: DeleteSelection | undefined;
};

export type ResourceDeletes = {
  readonly subscribeReceipts: (listener: () => void) => () => void;
  readonly wasRequested: (owner: Owner, connection: string, key: string) => boolean;
  /** Whether the object is being deleted: the yes to the host's question is given, and the host has not answered. */
  readonly isRunning: (owner: Owner, connection: string, key: string) => boolean;
  /** What of the plugin's is on its way, pressed and not yet answered: another set each time that it changes. */
  readonly running: (owner: Owner) => ReadonlySet<string> | undefined;
  readonly ask: (origin: DeleteOrigin, input: readonly ResourceDeleteTargetV1[]) => void;
  readonly unavailable: (detail?: string) => void;
};

/** What names the object a delete is for: its address key (the same whatever order the scope is in) and its incarnation. None for an address the host refuses, which no delete can be for. */
export function deleteIdentity({ address, incarnation }: ResourceReference): string | undefined {
  const key = addressKey(address);
  return key === undefined ? undefined : JSON.stringify([key, incarnation]);
}

const nonempty = (value: unknown): value is string => typeof value === 'string' && value.length > 0;

export function nativeWitness(reference: ResourceReference): string | undefined {
  const { address, incarnation } = reference;
  const { provider, authority, type, id, scope } = address;
  if (
    !nonempty(incarnation) ||
    !nonempty(provider) ||
    !nonempty(authority) ||
    !nonempty(type) ||
    !nonempty(id) ||
    !Array.isArray(scope)
  ) {
    return undefined;
  }

  for (const { dimension, value } of scope) {
    if (!nonempty(dimension) || typeof value !== 'string') {
      return undefined;
    }
  }

  const identity = deleteIdentity(reference);
  return identity === undefined ? undefined : RESOURCE_WITNESS + identity;
}

/**
 * What a row is, for a selection, as its record says it: the record's reference when it has an incarnation (another object under the same key is another row), else the record's key (the page cannot tell a replacement from the row it replaced).
 * An unproven witness cannot transfer a selection to a replacement under the same key.
 */
export function listRowWitness<TRow>(
  row: TRow,
  recordOf: ((row: TRow) => HostRecord | undefined) | undefined,
): unknown {
  try {
    const host = recordOf?.(row);
    if (host !== undefined) {
      const { reference } = host.record;
      if (reference.incarnation) {
        const witness = nativeWitness(reference);
        if (witness !== undefined) {
          return witness;
        }
      } else if (nonempty(host.key)) {
        return OPAQUE_WITNESS + host.key;
      }
    }
  } catch {
    // A broken record supplies no proof, but the displayed row still works.
  }

  return typeof row === 'string' ? `row:${row}` : row;
}

/**
 * The Delete target of a row, from the record the page vouches for it with, when the page opts in (`ListPageViewV1.delete`): the record's reference and revision, its `address.id` as the name it is told by and the page's singular noun as its kind.
 * Only `true` or a function opts in: the page's value is the plugin's, so any other (`false` among them) offers no Delete. A row the page refuses, one that has no record and one whose record is of another connection are not deletable; the host reads nothing else of the plugin.
 */
export function listDeleteTarget<TRow>(
  recordOf: ((row: TRow) => HostRecord | undefined) | undefined,
  opted: true | ((row: TRow) => boolean) | undefined,
  kind: string,
  connection: string | undefined,
): ((row: TRow) => ResourceDeleteTargetV1 | undefined) | undefined {
  if (
    recordOf === undefined ||
    connection === undefined ||
    (opted !== true && typeof opted !== 'function')
  ) {
    return undefined;
  }

  return (row) => {
    if (typeof opted === 'function' && !opted(row)) {
      return undefined;
    }

    const host = recordOf(row);
    if (host?.route.connection !== connection) {
      return undefined;
    }

    const { reference, sourceRevision } = host.record;
    return { reference, name: reference.address.id, kind, expectedRevision: sourceRevision };
  };
}

function nativeKey(witness: unknown): string | undefined {
  return typeof witness === 'string' && witness.startsWith(RESOURCE_WITNESS)
    ? witness.slice(RESOURCE_WITNESS.length)
    : undefined;
}

function declaredWitness(witness: unknown): witness is string {
  return (
    typeof witness === 'string' &&
    (witness.startsWith(RESOURCE_WITNESS) || witness.startsWith(OPAQUE_WITNESS))
  );
}

/** The request is pinned, but the list observation and its capabilities can change. */
export function matchesDeleteSelection<TRow>(
  rows: readonly TRow[],
  getRowKey: (row: TRow) => string,
  targetOf: ((row: TRow) => ResourceDeleteTargetV1 | undefined) | undefined,
  targets: readonly SnapshotTarget[],
  rowKeys: readonly string[] | undefined,
): boolean {
  if (targetOf === undefined) {
    return false;
  }

  const unverified = new Map<string, SnapshotTarget>();
  const ids = rowKeys === undefined ? new Set<string>() : undefined;
  for (const [index, target] of targets.entries()) {
    unverified.set(rowKeys?.[index] ?? target.key, target);
    ids?.add(target.reference.address.id);
  }

  try {
    for (const row of rows) {
      // The list's own actions carry row keys. Only call the resolver for the chosen rows.
      const rowKey = rowKeys === undefined ? undefined : getRowKey(row);
      const pinned = rowKey === undefined ? undefined : unverified.get(rowKey);
      if (rowKey !== undefined && pinned === undefined) {
        continue;
      }

      const current = targetOf(row);
      const key = current === undefined ? undefined : deleteIdentity(current.reference);
      if (current === undefined || key === undefined) {
        if (pinned !== undefined) {
          return false;
        }

        continue;
      }

      if (ids !== undefined && !ids.has(current.reference.address.id)) {
        continue;
      }

      const approved = pinned ?? unverified.get(key);
      if (approved === undefined) {
        continue;
      }

      if (approved.key !== key) {
        return false;
      }

      unverified.delete(rowKey ?? key);
      if (unverified.size === 0) {
        return true;
      }
    }
  } catch {
    // A resolver that no longer supplies evidence cannot authorize a destructive action.
    return false;
  }

  return false;
}

/** A live row or caller-owned array must not change a pending native request. The request names each object by its incarnation: the host reads which version it is at. */
function snapshotOf(target: ResourceDeleteTargetV1): SnapshotTarget | undefined {
  const { name, kind, expectedRevision, reference } = target;
  const shownName = line(name, 256),
    shownKind = line(kind, 120);
  if (!shownName || !shownKind || !nonempty(expectedRevision)) {
    return undefined;
  }

  const { address, incarnation } = reference;
  const { provider, authority, type, id, scope } = address;
  if (
    !nonempty(incarnation) ||
    ![provider, authority, type, id].every(nonempty) ||
    !Array.isArray(scope)
  ) {
    return undefined;
  }

  const coordinates = [];
  for (const { dimension, value } of scope) {
    if (!nonempty(dimension) || typeof value !== 'string') {
      return undefined;
    }

    coordinates.push({ dimension, value });
  }

  const exact = { address: { provider, authority, type, id, scope: coordinates }, incarnation };
  const exactKey = addressKey(exact.address);
  return exactKey === undefined
    ? undefined
    : {
        reference: exact,
        addressKey: exactKey,
        key: JSON.stringify([exactKey, incarnation]),
        name: shownName,
        kind: shownKind,
        expectedRevision,
      };
}

const receiptKey = (connection: string, key: string) => JSON.stringify([connection, key]);

/** One request in flight per object. The native lane owns approval and records the result. `tellsEnd`: whether the run of this record is told as failed in this window, which then says it alone. */
export function createResourceDeletes(
  notices: NoticesStore,
  actions: DeleteActionHost,
  tellsEnd: (id: string) => Promise<boolean>,
): ResourceDeletes {
  const listeners = new Set<() => void>();
  // An acknowledgement belongs to a plugin load, connection and incarnation, never to a name or displayed row key.
  const requested = new WeakMap<Owner, Set<string>>();
  const sending = new WeakMap<Owner, ReadonlySet<string>>();
  const wasRequested = (owner: Owner, connection: string, key: string) =>
    requested.get(owner)?.has(receiptKey(connection, key)) === true;
  // Of what is sent, what has the person's yes: nothing is deleted while the host's question is open.
  const confirmed = new WeakMap<Owner, Set<string>>();
  const running = (owner: Owner) => sending.get(owner);
  const isSent = (owner: Owner, connection: string, key: string) =>
    running(owner)?.has(receiptKey(connection, key)) === true;
  const isRunning = (owner: Owner, connection: string, key: string) =>
    confirmed.get(owner)?.has(receiptKey(connection, key)) === true;
  const changed = () => {
    for (const listener of listeners) {
      listener();
    }
  };

  function confirm(
    { owner, connection }: DeleteOrigin,
    targets: readonly SnapshotTarget[],
    yes: boolean,
  ) {
    const next = confirmed.get(owner) ?? new Set<string>();
    for (const { key } of targets) {
      if (yes) {
        next.add(receiptKey(connection, key));
      } else {
        next.delete(receiptKey(connection, key));
      }
    }

    confirmed.set(owner, next);
    changed();
  }

  function mark(
    { owner, connection }: DeleteOrigin,
    targets: readonly SnapshotTarget[],
    on: boolean,
  ) {
    const next = new Set(sending.get(owner));
    for (const { key } of targets) {
      if (on) {
        next.add(receiptKey(connection, key));
      } else {
        next.delete(receiptKey(connection, key));
        confirmed.get(owner)?.delete(receiptKey(connection, key));
      }
    }

    sending.set(owner, next);
    changed();
  }

  /** A delete that was not sent and ran out of time was not answered in time, whichever limit it met. */
  const unanswered = ({ notDispatched, code }: AppError) =>
    notDispatched && code === 'TIMEOUT' ? 'No answer. Nothing was sent.' : undefined;

  function refuse(detail: string, requestId?: string) {
    const id = line(requestId, 256);
    const correlation = id === '' ? '' : `Request ID: ${id}`;
    const available = LIMITS.detail - correlation.length - 1;
    notices.notify({
      title: 'Couldn’t delete resources',
      severity: 'error',
      initiator: 'user',
      detail:
        correlation === ''
          ? detail
          : available > 1
            ? `${line(detail, available)} ${correlation}`
            : correlation,
      details:
        correlation !== '' && detail.length > available
          ? `${line(detail, 4096)}\n${correlation}`
          : undefined,
    });
  }

  async function submit(origin: DeleteOrigin, targets: readonly SnapshotTarget[]) {
    // What changes in the object is the host's to judge, after the answer: `origin.current` speaks of the page and the connection alone.
    try {
      const result = await runBuiltinDelete(
        actions,
        origin.owner.id,
        {
          route: { connection: origin.connection },
          targets: targets.map(({ reference }) => ({ reference })),
        },
        origin.current,
        origin.watch,
        (yes) => {
          confirm(origin, targets, yes);
        },
        origin.many,
      ).catch((cause) => {
        const error = parseAppError(cause);
        if (error.notDispatched) {
          if ((error.status === 404 || error.status === 409) && origin.current()) {
            origin.refresh();
          }

          // A decline in the confirmation window is the person's answer, as a cancellation is: nothing to report.
          if (error.code !== 'CANCELLED' && error.code !== 'DECLINED') {
            // That the host found the object gone or replaced is said of the object, by its name, and needs no request to look up.
            if (LOST.has(error.title)) {
              refuse(targets.length === 1 ? `${targets[0].name}: ${error.detail}` : error.detail);
            } else {
              refuse(unanswered(error) ?? error.detail, error.requestId);
            }
          }
        } else {
          // Cancellation can race native dispatch. Do not assume that nothing happened or offer a retry.
          origin.refresh();
          notices.notify({
            title: 'Deletion outcome unverified',
            severity: 'warning',
            initiator: 'user',
            source: origin.owner.id,
            detail: 'Check Activity and refresh the affected resources before trying again.',
          });
        }

        return undefined;
      });

      if (result === undefined) {
        return;
      }

      const selection = origin.selection;
      let accepted = 0;
      let uncertain = 0;
      let refresh = false;
      // Why some were left (gone, replaced, refused): each reason once, with the objects it holds for.
      const left = new Map<string, string[]>();
      let acceptedRows: Set<string> | undefined;
      let receipts: Set<string> | undefined;
      for (const [index, outcome] of result.outcomes.entries()) {
        if (outcome.status !== 'accepted') {
          if (outcome.status === 'uncertain') {
            uncertain++;
          }

          const changed = outcome.error.status === 404 || outcome.error.status === 409;
          if (outcome.status !== 'uncertain') {
            const why =
              unanswered(outcome.error) ?? LOST.get(outcome.error.title) ?? outcome.error.detail;
            left.set(why, [...(left.get(why) ?? []), targets[index].name]);
          }

          refresh ||= outcome.status === 'uncertain' || changed;
          continue;
        }

        accepted++;
        refresh = true;
        if (selection !== undefined) {
          (acceptedRows ??= new Set()).add(selection.rowKeys[index]);
        }

        receipts ??= requested.get(origin.owner) ?? new Set();
        receipts.add(receiptKey(origin.connection, targets[index].key));
      }

      if (receipts !== undefined) {
        for (const key of receipts) {
          if (receipts.size <= MAX_RECENT_REQUESTS) {
            break;
          }

          receipts.delete(key);
        }

        requested.set(origin.owner, receipts);
        if (acceptedRows !== undefined && origin.current()) {
          selection?.clear(acceptedRows);
        }

        changed();
      }

      if (refresh) {
        origin.refresh();
      }

      const total = targets.length;
      if (accepted === total) {
        const name = total === 1 && origin.current() ? targets[0].name : undefined;
        notices.notify({
          title: 'Deletion requested',
          severity: 'info',
          initiator: 'user',
          detail: name ?? `${total} ${total === 1 ? 'resource' : 'resources'}`,
          source: origin.owner.id,
        });
      } else if (
        result.record.task?.state === 'cancelled' &&
        (accepted > 0 ||
          result.outcomes.some(
            (one) => one.status !== 'accepted' && one.error.code === 'CANCELLED',
          ))
      ) {
        // Who stopped it knows. One that ended so by itself found nothing to delete.
      } else if (
        result.outcomes.every(({ status }) => status === 'skipped') ||
        !(await tellsEnd(result.record.id))
      ) {
        const said = Array.from(left, ([why, names]) => `${names.join(', ')}: ${why}`);
        if (uncertain > 0) {
          said.unshift('Verify unconfirmed outcomes before trying again.');
        }

        // Where nothing was deleted the title says so, and the sentence has its room for the reason.
        const nothing = accepted === 0 && uncertain === 0 && said.length > 0;
        const detail = nothing
          ? said.join(' ')
          : `${accepted} of ${total} deletion requests accepted. ${said.join(' ')}`;
        const long = detail.length > LIMITS.detail;
        notices.notify({
          title:
            uncertain > 0
              ? 'Deletion outcome unverified'
              : nothing
                ? 'Couldn’t delete resources'
                : 'Deletion incomplete',
          severity: nothing ? 'error' : 'warning',
          initiator: 'user',
          source: origin.owner.id,
          detail: long
            ? `${detail.slice(0, detail.lastIndexOf(' ', LIMITS.detail - 1))}…`
            : line(detail, LIMITS.detail),
          details: long ? line(detail, 4096) : undefined,
        });
      }
    } finally {
      mark(origin, targets, false);
    }
  }

  function ask(origin: DeleteOrigin, input: readonly ResourceDeleteTargetV1[]) {
    // A press while a question is open is for that question, whatever it was on.
    if (!origin.current() || input.length === 0 || actions.runner.front()) {
      return;
    }

    if (input.length > MAX_RESOURCE_DELETE_TARGETS) {
      refuse(`Select at most ${MAX_RESOURCE_DELETE_TARGETS} resources to delete.`);
      return;
    }

    const targets: SnapshotTarget[] = [];
    const addresses = new Set<string>();
    try {
      for (const item of input) {
        const target = snapshotOf(item);
        if (target === undefined) {
          refuse(
            !nonempty(item.reference.incarnation) || !nonempty(item.expectedRevision)
              ? UNPINNED
              : UNAVAILABLE,
          );
          return;
        }

        if (addresses.has(target.addressKey)) {
          refuse('Select each resource only once.');
          return;
        }

        if (wasRequested(origin.owner, origin.connection, target.key)) {
          refuse(ALREADY_REQUESTED);
          return;
        }

        if (isSent(origin.owner, origin.connection, target.key)) {
          // Before the yes, nothing has failed and nothing is said: the question is on its way, or with the person.
          if (isRunning(origin.owner, origin.connection, target.key)) {
            refuse('A selected resource is still being deleted.');
          } else {
            actions.runner.raise(origin.owner.id);
          }

          return;
        }

        addresses.add(target.addressKey);
        targets.push(target);
      }
    } catch {
      refuse(UNAVAILABLE);
      return;
    }

    if (!origin.stillReady(targets)) {
      refuse(UNAVAILABLE);
      return;
    }

    mark(origin, targets, true);
    void submit(origin, targets);
  }

  return {
    subscribeReceipts(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    wasRequested,
    isRunning,
    running,
    ask,
    unavailable: (detail = UNAVAILABLE) => {
      refuse(detail);
    },
  };
}

/** Bind a native request to the tab, visit, load, and connection that supplied committed delete evidence. */
export function usePageResourceDelete(
  deletes: ResourceDeletes,
  plugins: PluginSource,
  host: PlaceHost,
  connection: string | undefined,
  offered: boolean,
  many?: string,
) {
  const { entry, route, tabs, tabId, connections } = host;
  const held = useRef<PageEvidence | null>(null);
  // Whether the host lists a delete now. A plugin that kept `ask` from when it did is answered, not ignored.
  const offeredNow = useRef(offered);
  useLayoutEffect(() => {
    offeredNow.current = offered;
  }, [offered]);
  const onEvidence = useRef<(() => void) | undefined>(undefined);
  const bind = useCallback<BindPageDelete>((evidence) => {
    held.current = evidence;
    onEvidence.current?.();
  }, []);
  useLayoutEffect(
    () => () => {
      bind(null);
    },
    [bind],
  );
  const ask = useCallback<AskPageResourceDelete>(
    (targets, selection) => {
      if (!offeredNow.current) {
        deletes.unavailable();
        return;
      }

      const evidence = held.current;
      const place = placeNow({ entry, route, tabs, tabId, connections }, false);
      if (connection === undefined || place?.connection !== connection || evidence === null) {
        return;
      }

      if (targets === undefined) {
        deletes.unavailable();
        return;
      }

      const displayed = 'readDisplayed' in evidence ? evidence.readDisplayed() : undefined;
      const key = nativeKey(displayed?.witness);
      if ('readDisplayed' in evidence && (key === undefined || key !== evidence.key)) {
        deletes.unavailable(UNPINNED);
        return;
      }

      const location = tabs.getSnapshot().tabs[tabId]?.location;
      const generation = getConnectionReadinessGeneration(entry.id, connection);

      const listed = () =>
        connections
          ?.getSnapshot()
          .connections.find((row) => row.plugin === entry.id && row.key === connection);
      const stillBound = () => {
        const row = listed();
        const latest = held.current;
        // A page that reads its object again, or says it is gone, has not moved.
        return (
          (latest === null || latest.scope === evidence.scope) &&
          plugins.getSnapshot().includes(entry) &&
          row?.state === 'connected' &&
          row.busy === undefined &&
          (generation === undefined ||
            getConnectionReadinessGeneration(entry.id, connection) === generation)
        );
      };

      // A covered window reads as hidden (macOS), and the native question is what covers it: the page has not moved for that.
      const current = () =>
        stillBound() &&
        (document.hidden || place.current()) &&
        tabs.getSnapshot().tabs[tabId]?.location === location;
      // What is asked for is what the page shows at the press.
      const stillReady = (asked: readonly SnapshotTarget[]) => {
        if (selection !== undefined && selection.current() === undefined) {
          return false;
        }

        return 'readDisplayed' in evidence
          ? asked.length === 1 && asked[0].key === key
          : evidence.verifySelection?.(asked, selection?.rowKeys) === true;
      };

      deletes.ask(
        {
          many,
          owner: entry,
          connection,
          current,
          stillReady,
          selection,
          watch(notify) {
            onEvidence.current = notify;
            const offPlace = place.watch(notify);
            const offPlugins = plugins.subscribe(notify);
            return () => {
              onEvidence.current = undefined;
              offPlace();
              offPlugins();
            };
          },
          refresh() {
            // A failed follow-up read belongs to the source, not to the already-sent mutation.
            void Promise.resolve()
              .then(async () => {
                if (stillBound()) {
                  return held.current?.refresh();
                }
              })
              .catch((error) => {
                console.error('[plugins] Resource refresh after deletion failed', error);
              });
          },
        },
        targets,
      );
    },
    [entry, route, tabs, tabId, connections, connection, plugins, deletes, many],
  );
  return {
    bind,
    ask: connection === undefined || connections === undefined || !offered ? undefined : ask,
  };
}

type ListDeleteOptions<TRow> = Pick<
  ListSelectionOptions<TRow>,
  'rowItems' | 'rowItemsRevision' | 'rowButtons' | 'subscribe' | 'capture'
> & { readonly action: ListSelectionAction<TRow> };

/**
 * Host Delete uses the same selected rows as plugin commands. Single-row menus never use the bulk selection. Its id, label, icon and effect are the host catalog's entry: the page
 * offers no delete until the host has listed one.
 */
export function listDeleteActions<TRow>({
  entry,
  deletes,
  owner,
  connection,
  ask,
  targetOf,
  ready,
  running,
}: {
  readonly entry: ActionDescriptor;
  readonly deletes: ResourceDeletes;
  readonly owner: Owner;
  readonly connection: string;
  readonly ask: AskPageResourceDelete;
  readonly targetOf: (row: TRow) => ResourceDeleteTargetV1 | undefined;
  readonly ready: boolean;
  readonly running: ReadonlySet<string> | undefined;
}): ListDeleteOptions<TRow> {
  const requested = (key: string) =>
    deletes.wasRequested(owner, connection, key) ||
    running?.has(receiptKey(connection, key)) === true;
  function targetFor(row: TRow, pinned: unknown) {
    try {
      const target = targetOf(row);
      const key = nativeKey(pinned);
      return target === undefined || (key !== undefined && key !== deleteIdentity(target.reference))
        ? undefined
        : target;
    } catch {
      return undefined;
    }
  }

  return {
    action: {
      id: entry.id,
      label: `${entry.label} selected`,
      icon: isIconName(entry.icon) ? entry.icon : undefined,
      tone: entry.effect === 'destructive' ? 'danger' : undefined,
      limit: {
        max: MAX_RESOURCE_DELETE_TARGETS,
        reason: `Select at most ${MAX_RESOURCE_DELETE_TARGETS} resources to delete.`,
      },
      blocked: {
        includes: (identity) => {
          const key = nativeKey(identity);
          return key !== undefined && requested(key);
        },
        reason: ALREADY_REQUESTED,
      },
      onSelect({ rows, rowKeys, clear, current, witnessFor, capturedFor }) {
        const targets: ResourceDeleteTargetV1[] = [];
        for (const [index, row] of rows.entries()) {
          const rowKey = rowKeys[index];
          const witness = capturedFor(rowKey) ?? witnessFor(rowKey);
          const target = declaredWitness(witness) ? targetFor(row, witness) : undefined;
          if (target === undefined) {
            ask(undefined);
            return;
          }

          targets.push(target);
        }

        ask(targets, { rowKeys, clear, current });
      },
    },
    capture: {
      action: entry.id,
      max: MAX_RESOURCE_DELETE_TARGETS,
      reason: 'Select the rows again to verify their delete targets.',
      required: (witness) => !declaredWitness(witness),
      witness(row) {
        try {
          const target = targetOf(row);
          return target === undefined ? undefined : nativeWitness(target.reference);
        } catch {
          return undefined;
        }
      },
    },
    subscribe: deletes.subscribeReceipts,
    // What the row item says of Delete is the entry's: an open menu is dismissed when the host declares it differently.
    rowItemsRevision: JSON.stringify([entry.id, entry.label, entry.icon, entry.effect]),
    // A person can add it to the rows as a button: pressed, it is the row's own menu item, with the host's question.
    rowButtons: [
      {
        id: 'host:delete',
        item: entry.id,
        label: entry.label,
        ...(isIconName(entry.icon) ? { icon: entry.icon } : {}),
        ...(entry.effect === 'destructive' ? { destructive: true as const } : {}),
      },
    ],
    rowItems(row, { rowKeys, clear, current, witnessFor }) {
      const pinned = witnessFor(rowKeys[0]);
      let target: SnapshotTarget | undefined;
      let unavailable = UNAVAILABLE;
      if (ready) {
        const observed = targetFor(row, pinned);
        if (observed !== undefined) {
          try {
            target = snapshotOf(observed);
            if (
              target === undefined &&
              (!nonempty(observed.reference.incarnation) || !nonempty(observed.expectedRevision))
            ) {
              unavailable = UNPINNED;
            }
          } catch {
            // A malformed target cannot authorize a row-menu action.
          }
        }
      }

      const disabled =
        target === undefined
          ? unavailable
          : requested(target.key)
            ? 'Deletion has already been requested.'
            : undefined;
      const needsCapture = !declaredWitness(pinned);
      const witness =
        needsCapture && target !== undefined ? RESOURCE_WITNESS + target.key : undefined;
      return [
        {
          kind: 'action',
          id: entry.id,
          label: entry.label,
          icon: isIconName(entry.icon) ? entry.icon : undefined,
          destructive: entry.effect === 'destructive',
          disabled,
          onSelect: () => {
            if (target !== undefined) {
              ask([target], {
                rowKeys,
                current,
                clear: (keys) => {
                  clear(keys, witness);
                },
              });
            }
          },
        },
      ];
    },
  };
}
