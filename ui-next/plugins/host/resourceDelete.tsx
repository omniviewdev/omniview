import { ConfirmDialog, KindTile, ListRows, Stack, Status, Text } from '@omniviewdev/kit';
import { parseAppError, type AppError, type ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { useCallback, useEffect, useLayoutEffect, useRef, useSyncExternalStore } from 'react';
import { getConnectionReadinessGeneration } from '../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';
import { executeResourceDelete, MAX_RESOURCE_DELETE_TARGETS, resourceDeleteAddressKey, type ResourceDeleteOutcome } from '../../../packages/omniviewdev-runtime/src/resource/v2/delete';
import type { ListSelectionAction, ListSelectionOptions } from '../../page/selection';
import type { NoticesStore } from '../../shell';
import { line } from '../../shell/core/notices/text';
import type { ResourceDeleteTargetV1 } from '../contract/v1';
import type { PluginSource } from './contributions';
import { placeNow, type PlaceHost } from './detailScope';
import styles from './resourceDelete.module.css';

const MAX_RECENT_REQUESTS = MAX_RESOURCE_DELETE_TARGETS * 10;
const UNAVAILABLE = 'The resources are no longer available for deletion. Refresh and select them again.';
const ALREADY_REQUESTED = 'Deletion has already been requested for a selected resource.';
const RESOURCE_WITNESS = 'resource:';
const OPAQUE_WITNESS = 'opaque:';
const DELETE_ACTION = '@host/delete';

type Owner = PlaceHost['entry'];
type SnapshotTarget = ResourceDeleteTargetV1 & { readonly key: string; readonly addressKey: string };
type DeleteSelection = {
  readonly rowKeys: readonly string[];
  readonly current: () => readonly unknown[] | undefined;
  readonly clear: (acceptedRowKeys: ReadonlySet<string>) => void;
};
type AskPageResourceDelete = (targets: readonly ResourceDeleteTargetV1[] | undefined, selection?: DeleteSelection) => void;
type PageEvidence = {
  readonly ready: boolean;
  readonly scope?: unknown;
  readonly key?: string | undefined;
  readonly verifySelection?: ((targets: readonly SnapshotTarget[], rowKeys: readonly string[] | undefined) => boolean) | undefined;
  readonly refresh: () => Promise<void>;
};

type DeleteOrigin = {
  readonly owner: Owner;
  readonly connection: string;
  readonly name: string;
  readonly current: () => boolean;
  readonly stillReady: (targets: readonly SnapshotTarget[]) => boolean;
  readonly watch: (notify: () => void) => () => void;
  readonly refresh: () => void;
  readonly restoreFocus?: (() => void) | undefined;
  readonly selection?: DeleteSelection | undefined;
};

type OpenDelete = {
  readonly origin: DeleteOrigin;
  readonly targets: readonly SnapshotTarget[];
} & (
  | { readonly phase: 'question' | 'pending' }
  | { readonly phase: 'result'; readonly outcomes: readonly ResourceDeleteOutcome[]; readonly error?: AppError | undefined }
);

export type ResourceDeletes = {
  readonly getSnapshot: () => OpenDelete | null;
  readonly subscribe: (listener: () => void) => () => void;
  readonly subscribeReceipts: (listener: () => void) => () => void;
  readonly wasRequested: (owner: Owner, connection: string, key: string) => boolean;
  readonly ask: (origin: DeleteOrigin, input: readonly ResourceDeleteTargetV1[]) => void;
  readonly unavailable: () => void;
  readonly confirm: () => void;
  readonly close: () => void;
};

export function deleteIdentity({ address, incarnation }: ResourceReference): string {
  return JSON.stringify([resourceDeleteAddressKey(address), incarnation]);
}

const nonempty = (value: unknown): value is string => typeof value === 'string' && value.length > 0;

export function nativeWitness(reference: ResourceReference): string | undefined {
  const { address, incarnation } = reference;
  const { provider, authority, type, id, scope } = address;
  if (!nonempty(incarnation) || !nonempty(provider) || !nonempty(authority) || !nonempty(type) || !nonempty(id) || !Array.isArray(scope)) {
    return undefined;
  }

  for (const { dimension, value } of scope) {
    if (!nonempty(dimension) || typeof value !== 'string') {
      return undefined;
    }
  }

  return RESOURCE_WITNESS + deleteIdentity(reference);
}

/** An unproven plugin witness cannot transfer a selection to a replacement under the same key. */
export function listRowWitness<TRow>(row: TRow, resolve: ((row: TRow) => string | ResourceReference) | undefined): unknown {
  try {
    const value = resolve?.(row);
    if (typeof value === 'string') {
      return OPAQUE_WITNESS + value;
    } else if (value !== undefined) {
      const witness = nativeWitness(value);
      if (witness !== undefined) {
        return witness;
      }
    }
  } catch {
    // A broken resolver supplies no proof, but the displayed row still works.
  }

  return typeof row === 'string' ? `row:${row}` : row;
}

function nativeKey(witness: unknown): string | undefined {
  return typeof witness === 'string' && witness.startsWith(RESOURCE_WITNESS) ? witness.slice(RESOURCE_WITNESS.length) : undefined;
}

function declaredWitness(witness: unknown): witness is string {
  return typeof witness === 'string' && (witness.startsWith(RESOURCE_WITNESS) || witness.startsWith(OPAQUE_WITNESS));
}

/** The targets are stable at approval, but the list observation and its capabilities can change. */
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
      if (current === undefined) {
        if (pinned !== undefined) {
          return false;
        }

        continue;
      }

      if (ids !== undefined && !ids.has(current.reference.address.id)) {
        continue;
      }

      const key = deleteIdentity(current.reference);
      const approved = pinned ?? unverified.get(key);
      if (approved === undefined) {
        continue;
      }

      if (approved.key !== key || approved.expectedRevision !== current.expectedRevision) {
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

/** Copy only the admitted fields. A live row or caller-owned array must not change an open question. */
function snapshotOf(target: ResourceDeleteTargetV1): SnapshotTarget | undefined {
  const { name, kind, scope, expectedRevision, reference } = target;
  const shownName = line(name, 256), shownKind = line(kind, 120);
  if (!shownName || !shownKind || (expectedRevision !== undefined && typeof expectedRevision !== 'string')) {
    return undefined;
  }

  const { address, incarnation } = reference;
  const { provider, authority, type, id, scope: coordinates } = address;
  if (![provider, authority, type, id].every(nonempty) ||
    (incarnation !== undefined && !nonempty(incarnation)) || !Array.isArray(coordinates)) {
    return undefined;
  }

  const copied = coordinates.map(({ dimension, value }) => ({ dimension, value }));
  if (copied.some(({ dimension, value }) => typeof dimension !== 'string' || typeof value !== 'string')) {
    return undefined;
  }

  const exact = { address: { provider, authority, type, id, scope: copied }, ...(incarnation === undefined ? {} : { incarnation }) };
  const addressKey = resourceDeleteAddressKey(exact.address);
  return { reference: exact, addressKey, key: JSON.stringify([addressKey, incarnation]), name: shownName, kind: shownKind, scope: line(scope, 256), expectedRevision };
}

function needsRefresh(outcome: ResourceDeleteOutcome): boolean {
  return outcome.status !== 'failed' || outcome.error.status === 404 || outcome.error.status === 409;
}

/** One review and one submission per window. Native admission owns approval. */
export function createResourceDeletes(notices: NoticesStore, execute = executeResourceDelete): ResourceDeletes {
  const listeners = new Set<() => void>();
  const receiptListeners = new Set<() => void>();
  // Keep recent acknowledgments keyed by plugin load, connection and incarnation, not by a page or a name.
  const requested = new WeakMap<Owner, Set<string>>();
  let open: OpenDelete | null = null;
  let submitting = false;
  let unwatch: (() => void) | undefined;
  const receiptKey = (connection: string, key: string) => JSON.stringify([connection, key]);
  const wasRequested = (owner: Owner, connection: string, key: string) => requested.get(owner)?.has(receiptKey(connection, key)) === true;

  function publish(next: OpenDelete | null) {
    open = next;
    for (const listener of listeners) {
      listener();
    }
  }

  function stopWatching() {
    unwatch?.();
    unwatch = undefined;
  }

  function dismiss() {
    stopWatching();
    publish(null);
  }

  function close() {
    if (open !== null && open.phase !== 'pending') {
      dismiss();
    }
  }

  function refuse(detail: string) {
    notices.notify({ title: 'Couldn’t delete resources', severity: 'error', detail, initiator: 'user' });
  }

  function ask(origin: DeleteOrigin, input: readonly ResourceDeleteTargetV1[]) {
    if (open !== null || submitting || !origin.current() || input.length === 0) {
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
          refuse(UNAVAILABLE);
          return;
        }

        if (addresses.has(target.addressKey)) {
          refuse('Select each resource only once.');
          return;
        }

        addresses.add(target.addressKey);
        if (wasRequested(origin.owner, origin.connection, target.key)) {
          refuse(ALREADY_REQUESTED);
          return;
        }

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

    const question: OpenDelete = { origin, targets, phase: 'question' };
    unwatch = origin.watch(() => {
      if (open?.origin === origin && !origin.current()) {
        dismiss();
      }
    });
    publish(question);
  }

  function finish(origin: DeleteOrigin, result: OpenDelete | null) {
    submitting = false;
    if (open?.origin === origin) {
      if (result === null || !origin.current()) {
        dismiss();
      } else {
        publish(result);
      }
    }
  }

  async function run({ origin, targets }: OpenDelete) {
    let outcomes: readonly ResourceDeleteOutcome[];
    try {
      outcomes = await execute({ pluginID: origin.owner.id, route: { connection: origin.connection }, targets });
    } catch (cause) {
      finish(origin, { origin, targets, phase: 'result', outcomes: [], error: parseAppError(cause) });
      return;
    }

    let accepted = 0;
    let acceptedRows: Set<string> | undefined;
    const selection = origin.selection;
    let receipts: Set<string> | undefined;
    for (const [index, outcome] of outcomes.entries()) {
      if (outcome.status !== 'accepted') {
        continue;
      }

      const target = targets[index];
      accepted++;
      if (selection !== undefined) {
        (acceptedRows ??= new Set()).add(selection.rowKeys[index]);
      }

      receipts ??= requested.get(origin.owner) ?? new Set();
      receipts.add(receiptKey(origin.connection, target.key));
      // An address-only request may return an incarnation. Neither key matches a replacement.
      if (target.reference.incarnation === undefined && outcome.reference.incarnation !== undefined) {
        receipts.add(receiptKey(origin.connection, deleteIdentity(outcome.reference)));
      }
    }

    if (receipts !== undefined) {
      while (receipts.size > MAX_RECENT_REQUESTS) {
        const oldest = receipts.values().next();
        if (!oldest.done) {
          receipts.delete(oldest.value);
        }
      }

      requested.set(origin.owner, receipts);
      if (acceptedRows !== undefined) {
        selection?.clear(acceptedRows);
      }

      for (const listener of receiptListeners) {
        listener();
      }
    }

    if (outcomes.some(needsRefresh)) {
      origin.refresh();
    }

    if (accepted === targets.length) {
      const name = targets.length === 1 && open?.origin === origin && origin.current() ? targets[0].name : undefined;
      finish(origin, null);
      notices.notify({ title: 'Deletion requested', severity: 'info', initiator: 'user',
        detail: name ?? `${targets.length} ${targets.length === 1 ? 'resource' : 'resources'}`, source: origin.owner.id });
    } else {
      finish(origin, { origin, targets, phase: 'result', outcomes });
    }
  }

  return {
    getSnapshot: () => open,
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    subscribeReceipts(listener) {
      receiptListeners.add(listener);
      return () => {
        receiptListeners.delete(listener);
      };
    },
    wasRequested,
    ask,
    unavailable: () => {
      refuse(UNAVAILABLE);
    },
    confirm() {
      const question = open;
      if (question?.phase !== 'question') {
        return;
      }

      if (!question.origin.current()) {
        close();
        return;
      }

      if (!question.origin.stillReady(question.targets)) {
        close();
        refuse(UNAVAILABLE);
        return;
      }

      // Losing the visible dialog does not release the submission slot.
      submitting = true;
      publish({ ...question, phase: 'pending' });
      void run(question);
    },
    close,
  };
}

/** Bind a plugin's request to the tab, visit, load, and connection that offered it. Only committed data can authorize a question. */
export function usePageResourceDelete(deletes: ResourceDeletes, plugins: PluginSource, host: PlaceHost, connection: string | undefined) {
  const { entry, route, tabs, tabId, connections } = host;
  const held = useRef<PageEvidence | null>(null);
  const onEvidence = useRef<(() => void) | undefined>(undefined);
  const bind = useCallback((evidence: PageEvidence | null) => {
    held.current = evidence;
    onEvidence.current?.();
  }, []);
  useLayoutEffect(() => () => {
    bind(null);
  }, [bind]);
  const ask = useCallback<AskPageResourceDelete>((targets, selection) => {
    const evidence = held.current;
    const place = placeNow({ entry, route, tabs, tabId, connections }, false);
    if (connection === undefined || place?.connection !== connection || evidence === null) {
      return;
    }

    if (targets === undefined) {
      deletes.unavailable();
      return;
    }

    const location = tabs.getSnapshot().tabs[tabId]?.location;
    const generation = getConnectionReadinessGeneration(entry.id, connection);

    const listed = () => connections?.getSnapshot().connections.find(row => row.plugin === entry.id && row.key === connection);
    const stillBound = () => {
      const row = listed();
      const latest = held.current;
      return latest !== null && latest.scope === evidence.scope && plugins.getSnapshot().includes(entry) &&
        row?.state === 'connected' && row.busy === undefined && getConnectionReadinessGeneration(entry.id, connection) === generation;
    };

    const current = () => stillBound() && place.current() && tabs.getSnapshot().tabs[tabId]?.location === location;
    const stillReady = (confirmed: readonly SnapshotTarget[]) => {
      const latest = held.current;
      if (latest === null || !latest.ready || latest.scope !== evidence.scope || latest.key !== evidence.key) {
        return false;
      }

      if (selection !== undefined && selection.current() === undefined) {
        return false;
      }

      if (latest.verifySelection !== undefined) {
        return latest.verifySelection(confirmed, selection?.rowKeys);
      }

      return latest.key !== undefined && confirmed.length === 1 && confirmed[0].key === latest.key;
    };

    deletes.ask({
      owner: entry, connection, name: line(listed()?.name, 200) || 'the current connection', current, stillReady, selection,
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
        if (stillBound()) {
          // A failed follow-up read belongs to the source, not to the already-sent mutation.
          const refresh = held.current?.refresh;
          if (refresh) {
            void Promise.resolve().then(refresh).catch(error => {
              console.error('[plugins] Resource refresh after deletion failed', error);
            });
          }
        }
      },
      restoreFocus() {
        // The kit returns focus to the opener. If a live update removed that control, stay in the initiating page.
        const active = document.activeElement;
        if (!current() || (active !== null && active !== document.body && active !== document.documentElement && active.isConnected) ||
          document.querySelector('dialog[open]') !== null) {
          return;
        }

        const page = [...document.querySelectorAll<HTMLElement>('[data-page-slot]')].find(slot => slot.dataset.tabId === tabId);
        (page?.querySelector<HTMLElement>('input[type="search"]') ?? page?.closest<HTMLElement>('[data-shell-focus]'))?.focus({ preventScroll: true });
      },
    }, targets);
  }, [entry, route, tabs, tabId, connections, connection, plugins, deletes]);
  return { bind, ask: connection === undefined || connections === undefined ? undefined : ask };
}

type ListDeleteOptions<TRow> = Pick<ListSelectionOptions<TRow>, 'rowItems' | 'subscribe' | 'capture'> & {
  readonly action: ListSelectionAction<TRow>;
};

/** Host Delete uses the same selected rows as plugin commands. Single-row menus never use the bulk selection. */
export function listDeleteActions<TRow>(
  { deletes, owner, connection, ask, targetOf, ready }: {
    readonly deletes: ResourceDeletes;
    readonly owner: Owner;
    readonly connection: string;
    readonly ask: AskPageResourceDelete;
    readonly targetOf: (row: TRow) => ResourceDeleteTargetV1 | undefined;
    readonly ready: boolean;
  },
): ListDeleteOptions<TRow> {
  const requested = (key: string) => deletes.wasRequested(owner, connection, key);
  function targetFor(row: TRow, pinned: unknown) {
    try {
      const target = targetOf(row);
      const key = nativeKey(pinned);
      return target === undefined || (key !== undefined && key !== deleteIdentity(target.reference)) ? undefined : target;
    } catch {
      return undefined;
    }
  }

  return {
    action: {
      id: DELETE_ACTION, label: 'Delete selected', icon: 'trash', tone: 'danger',
      limit: { max: MAX_RESOURCE_DELETE_TARGETS, reason: `Select at most ${MAX_RESOURCE_DELETE_TARGETS} resources to delete.` },
      blocked: {
        includes: identity => {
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
      action: DELETE_ACTION,
      max: MAX_RESOURCE_DELETE_TARGETS,
      reason: 'Select the rows again to verify their delete targets.',
      required: witness => !declaredWitness(witness),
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
    rowItems(row, { rowKeys, clear, current, witnessFor }) {
      const pinned = witnessFor(rowKeys[0]);
      let target: SnapshotTarget | undefined;
      if (ready) {
        const observed = targetFor(row, pinned);
        try {
          target = observed === undefined ? undefined : snapshotOf(observed);
        } catch {
          // A malformed target cannot authorize a row-menu action.
        }
      }

      const disabled = target === undefined ? 'This resource is unavailable for deletion.'
        : requested(target.key) ? 'Deletion has already been requested.' : undefined;
      const needsCapture = !declaredWitness(pinned);
      const witness = needsCapture && target?.reference.incarnation ? RESOURCE_WITNESS + target.key : undefined;
      return [{
        kind: 'action', id: DELETE_ACTION, label: 'Delete', icon: 'trash', destructive: true, disabled,
        onSelect: () => {
          if (target !== undefined) {
            ask([target], { rowKeys, current, clear: keys => {
              if (!needsCapture || witness !== undefined) {
                clear(keys, witness);
              }
            } });
          }
        },
      }];
    },
  };
}

function OutcomeStatus({ status }: { readonly status: ResourceDeleteOutcome['status'] }) {
  switch (status) {
    case 'accepted':
      return <Status role="progress" queued data-resource-delete-part="outcome">Requested</Status>;
    case 'uncertain':
      return <Status role="attention" data-resource-delete-part="outcome">Unverified</Status>;
    case 'failed':
      return <Status role="error" data-resource-delete-part="outcome">Not sent</Status>;
  }
}

function DeleteProblem({ error }: { readonly error: AppError }) {
  return (
    <Stack gap={4} data-resource-delete-part="problem">
      <Text selectable>{line(error.title, 120) || 'Delete failed'}</Text>
      <Text tone="muted" selectable>{line(error.detail, 512)}</Text>
      {error.requestId ? (
        <Text variant="caption" tone="muted" selectable>Request ID: {line(error.requestId, 120)}</Text>
      ) : null}
    </Stack>
  );
}

/** One scroll stop for the complete selection; each identity and its qualifiers can wrap independently. */
function DeleteTargets({ targets, outcomes }: {
  readonly targets: readonly SnapshotTarget[];
  readonly outcomes?: readonly ResourceDeleteOutcome[] | undefined;
}) {
  const label = outcomes === undefined ? 'Resources to delete' : 'Resource deletion results';
  const rows = targets.map((target, index) => {
    const outcome = outcomes?.[index];
    return {
      id: target.key,
      icon: <KindTile icon="box" />,
      title: <Text as="p" variant="title" selectable data-resource-delete-part="name">{target.name}</Text>,
      detail: (
        <Stack gap={4} data-resource-delete-part="details">
          <div className={styles.qualifiers}>
            <Text variant="caption" tone="muted" selectable data-resource-delete-part="kind">{target.kind}</Text>
            {target.scope ? (
              <Text variant="caption" tone="muted" selectable data-resource-delete-part="scope">{target.scope}</Text>
            ) : null}
          </div>
          {outcome === undefined || outcome.status === 'accepted' ? null : <DeleteProblem error={outcome.error} />}
        </Stack>
      ),
      meta: outcome === undefined ? undefined : <OutcomeStatus status={outcome.status} />,
    };
  });

  return (
    <div className={styles.scroll} role="region" aria-label={`Review ${label.toLowerCase()}`} tabIndex={0} data-resource-delete-part="scroll">
      <ListRows label={label} rows={rows} data-resource-delete-part="targets" />
    </div>
  );
}

export function ResourceDeleteQuestion({ deletes }: { readonly deletes: ResourceDeletes }) {
  const open = useSyncExternalStore(deletes.subscribe, deletes.getSnapshot);
  const restoreFocus = open?.origin.restoreFocus;
  useEffect(() => () => {
    if (restoreFocus) {
      queueMicrotask(restoreFocus);
    }
  }, [restoreFocus]);
  useEffect(() => deletes.close, [deletes]);
  if (open === null) {
    return null;
  }

  const { origin, targets, phase } = open;
  const single = targets.length === 1 ? targets[0] : undefined;
  const result = phase === 'result' ? open : undefined;
  const accepted = result?.outcomes.reduce((count, outcome) => count + Number(outcome.status === 'accepted'), 0) ?? 0;
  const uncertain = result?.outcomes.some(outcome => outcome.status === 'uncertain') ?? false;
  const requestCount = targets.length === 1 ? '1 deletion request' : `${targets.length} deletion requests`;
  const title = result ? 'Delete results' : `Review deletion of ${single?.kind ?? `${targets.length} resources`}`;
  const message = result
    ? result.error
      ? `Couldn’t submit deletion on ${origin.name}.`
      : `${accepted} of ${targets.length} deletion requests accepted on ${origin.name}.${uncertain ? ' Verify unknown outcomes before trying again.' : ''}`
    : phase === 'pending'
      ? `Waiting for ${requestCount} on ${origin.name}…`
      : `Review the selection on ${origin.name}. Deletion requires approval in a separate native window and cannot be undone.`;
  return (
    <ConfirmDialog
      title={title}
      icon="trash"
      tone="danger"
      data-resource-delete-phase={phase}
      message={message}
      confirmLabel="Continue to approval"
      phase={phase === 'question' ? undefined : phase}
      onConfirm={deletes.confirm}
      onCancel={deletes.close}
      details={(
        <Stack gap={8}>
          {result?.error ? (
            <div className={styles.problem} role="alert">
              <DeleteProblem error={result.error} />
            </div>
          ) : null}
          <DeleteTargets key={result === undefined ? 'targets' : 'results'} targets={targets} outcomes={result?.outcomes} />
        </Stack>
      )}
    />
  );
}
