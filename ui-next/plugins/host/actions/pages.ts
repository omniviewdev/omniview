import {
  extensionRootProof,
  subscribeExtensionRoot,
} from '@omniviewdev/runtime/internal/extensions-v2';
import {
  extensionRootOf,
  type ExtensionRootV1,
  type HostRecord,
  type ResourceRecord,
  type ResourceReference,
} from '@omniviewdev/runtime/ui/v2';
import {
  useCallback,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import { watchHostActionReadiness } from '../../../../packages/omniviewdev-runtime/src/action/host';
import {
  getConnectionReadinessGeneration,
  isConnectionReadinessCurrent,
} from '../../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';
import type {
  DetailPageViewV1,
  ListPageViewV1,
  ScopeSelectionV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { ownData } from '../detail/detailScope';
import { nativeWitness, type DisplayedDeleteTarget } from '../detail/resourceDelete';
import type { ScopeSelectionStore } from '../scopes';
import { sameReference } from './availability';
import type { ActionPagePlace, PageActionBinding, WindowActionHost } from './host';
import { addressInActionType } from './target';
import type { ActionTargetV1 } from './types';

type PageOptions = Omit<ActionPagePlace, 'connection'> & {
  readonly connection: string | undefined;
  readonly actions: WindowActionHost;
  readonly selection: ScopeSelectionStore | undefined;
  readonly chosen: readonly ScopeSelectionV1[] | undefined;
};

type Instance = ActionTargetV1 & {
  readonly reference: ResourceReference;
  readonly record: ResourceRecord;
};
type Witness = {
  readonly target: Instance;
  readonly version: string;
  readonly hostRecord: HostRecord;
};

type BindList<TRow> = (
  rows: readonly TRow[] | undefined,
  scope: string | undefined,
  verifyFilter: (() => boolean) | undefined,
) => void;

type ListBinding<TRow> = {
  readonly place: ActionPagePlace;
  readonly visit: Record<string, unknown>;
  readonly type: ActionTargetV1 | undefined;
  readonly chosen: PageOptions['chosen'];
  readonly rows: readonly TRow[] | undefined;
  readonly scope: string | undefined;
  readonly recordOf: ListPageViewV1<TRow>['record'];
  readonly getRowKey: (row: TRow) => string;
  readonly readiness: ReadinessPin | undefined;
  readonly current: () => boolean;
  readonly verifyFilter: (() => boolean) | undefined;
};

type Focus<TRow> = { readonly row: TRow; readonly key: string; readonly witness: Witness };

const noop = () => undefined;
const idle = () => noop;
const nonempty = (text: unknown): text is string => typeof text === 'string' && text.length > 0;

function typeTargetAt(
  place: ActionPagePlace | undefined,
  input: unknown,
): ActionTargetV1 | undefined {
  if (place === undefined || input === undefined) {
    return undefined;
  }

  try {
    const typeTarget = input as NonNullable<ActionTargetV1['typeTarget']>;
    const { provider, authority, type, scope } = typeTarget;
    if (
      !nonempty(provider) ||
      !nonempty(authority) ||
      !nonempty(type) ||
      !Array.isArray(scope) ||
      !scope.every(
        (entry) =>
          nonempty(entry.dimension) &&
          (entry.match === 'any' ||
            (entry.match === 'oneOf' &&
              Array.isArray(entry.values) &&
              entry.values.length > 0 &&
              entry.values.every(nonempty))),
      )
    ) {
      return undefined;
    }

    return { pluginID: place.entry.id, route: { connection: place.connection }, typeTarget };
  } catch {
    return undefined;
  }
}

/** Read only the already displayed record supplied by the page. Never resolve a locator or fetch its body. */
function instanceAt(
  place: ActionPagePlace,
  resolve: (() => HostRecord | undefined) | undefined,
  type?: ActionTargetV1['typeTarget'],
  expected?: ResourceReference,
): Witness | undefined {
  if (resolve === undefined) {
    return undefined;
  }

  try {
    const displayed = resolve();
    if (displayed?.route.connection !== place.connection) {
      return undefined;
    }

    const { key, addressKey, targetId, record } = displayed;
    const { reference, sourceRevision, representation, body, coverage } = record;
    const { provider, authority, type: kind, id, scope } = reference.address;
    if (
      !nonempty(key) ||
      !nonempty(addressKey) ||
      !nonempty(targetId) ||
      !nonempty(provider) ||
      !nonempty(authority) ||
      !nonempty(kind) ||
      !nonempty(id) ||
      !Array.isArray(scope) ||
      !scope.every((entry) => nonempty(entry.dimension) && nonempty(entry.value)) ||
      (reference.incarnation !== undefined && !nonempty(reference.incarnation)) ||
      !nonempty(representation.id) ||
      !nonempty(representation.revision) ||
      body === undefined ||
      !Array.isArray(coverage.paths) ||
      (expected !== undefined && !sameReference(expected, reference))
    ) {
      return undefined;
    }

    if (type !== undefined && !addressInActionType(reference.address, type)) {
      return undefined;
    }

    return {
      target: {
        pluginID: place.entry.id,
        route: { connection: place.connection },
        reference,
        record,
        covered: displayed.covered,
      },
      version: JSON.stringify([
        key,
        addressKey,
        targetId,
        sourceRevision,
        representation.id,
        representation.revision,
      ]),
      hostRecord: displayed,
    };
  } catch {
    // A malformed or withdrawn contribution never gives permission to act.
    return undefined;
  }
}

function matchesWitness(
  held: Witness,
  latest: Witness | undefined,
  reference: ResourceReference,
): boolean {
  return (
    held.version === latest?.version &&
    held.target.record === latest.target.record &&
    sameReference(reference, latest.target.reference)
  );
}

function usePageVisit(
  { actions, tabId, location, entry, connection }: PageOptions,
  enabled: boolean,
) {
  const place = useMemo<ActionPagePlace | undefined>(
    () =>
      enabled && connection !== undefined ? { entry, location, tabId, connection } : undefined,
    [enabled, entry, location, tabId, connection],
  );
  const visit = useSyncExternalStore(place === undefined ? idle : actions.subscribe, () =>
    place === undefined ? undefined : actions.visit(place),
  );
  const [slot] = useState<Record<string, unknown>>(() => ({}));
  return { place, visit, slot };
}

function scopeMatches(
  { entry, connection }: ActionPagePlace,
  selection: PageOptions['selection'],
  chosen: PageOptions['chosen'],
): boolean {
  const dimensions = entry.contribution.scopes;
  return (
    selection === undefined ||
    dimensions === undefined ||
    dimensions.length === 0 ||
    selection.get(entry.id, connection, dimensions) === chosen
  );
}

type ReadinessPin = {
  readonly current: () => boolean;
  readonly hold: () => boolean;
  readonly release: () => void;
};

/** Keep an observed generation live without checking or starting the connection on mount. */
function pinReadiness(
  { entry, connection }: ActionPagePlace,
  invalidated: () => void,
): ReadinessPin {
  let pinned: number | undefined;
  let retired = false;
  let stop: (() => void) | undefined;
  // Discovery must not adopt an idle generation that belongs to another action.
  const current = () =>
    !retired &&
    (pinned === undefined || getConnectionReadinessGeneration(entry.id, connection) === pinned);

  return {
    current,
    hold() {
      if (!current()) {
        return false;
      }

      if (stop === undefined) {
        const observed = getConnectionReadinessGeneration(entry.id, connection);
        if (
          observed !== undefined &&
          isConnectionReadinessCurrent(entry.id, connection, observed)
        ) {
          const release = watchHostActionReadiness(entry.id, { connection }, invalidated);
          if (retired) {
            release();
          } else {
            pinned = observed;
            stop = release;
          }
        }
      }

      return !retired;
    },
    release() {
      if (retired) {
        return;
      }

      retired = true;
      stop?.();
    },
  };
}

/** Keep row observation lazy. The table publishes only the row the person focuses or presses. */
export function useListActionPage<TRow>(
  options: PageOptions & {
    readonly view: Pick<ListPageViewV1<TRow>, 'record' | 'typeTarget'>;
    readonly getRowKey: (row: TRow) => string;
  },
): {
  readonly bind?: BindList<TRow> | undefined;
  readonly clear: () => void;
  readonly onRowFocus?: ((row: TRow | undefined, key: string | undefined) => void) | undefined;
  /**
   * What an action from this page would target for a row: its displayed record's reference and the name the record gives it. `undefined` for a row an action could not target (it has no record, or one of another connection or of a type the page does not list).
   * The record is the page's own answer for the row, unless `read` gives the one the caller already holds.
   */
  readonly referenceOf?:
    | ((row: TRow, read?: () => HostRecord | undefined) => RowReference | undefined)
    | undefined;
  readonly header: PageActionBinding | undefined;
} {
  const { actions, view, getRowKey, chosen, selection } = options;
  const candidate = ownData(view, 'record');
  const recordOf =
    typeof candidate === 'function' ? (candidate as ListPageViewV1<TRow>['record']) : undefined;
  const rawType = ownData(view, 'typeTarget');
  const { place, visit, slot } = usePageVisit(options, rawType !== undefined);
  const type = useMemo(() => typeTargetAt(place, rawType), [place, rawType]);
  const header = useSyncExternalStore(type === undefined ? idle : actions.subscribe, () =>
    type === undefined ? undefined : actions.binding(slot, 'type'),
  );
  const latest = useRef<ListBinding<TRow> | undefined>(undefined);
  const focus = useRef<Focus<TRow> | undefined>(undefined);

  const clear = useCallback(() => {
    latest.current?.readiness?.release();
    latest.current = undefined;
    focus.current = undefined;
    actions.clear(slot);
  }, [actions, slot]);

  const publish = useCallback(
    (binding: ListBinding<TRow>) => {
      const focused = focus.current;
      actions.publish(slot, binding.place, {
        type: binding.type,
        instance: focused?.witness.target,
        instanceRevision: focused?.witness.version,
        current: binding.current,
        verify: (reference) => {
          if (binding.verifyFilter?.() === false || binding.readiness?.hold() !== true) {
            return false;
          }

          if (reference === undefined) {
            return true;
          }

          const resolve = binding.recordOf;
          return (
            focused !== undefined &&
            resolve !== undefined &&
            binding.rows?.includes(focused.row) === true &&
            binding.getRowKey(focused.row) === focused.key &&
            matchesWitness(
              focused.witness,
              instanceAt(binding.place, () => resolve(focused.row), binding.type?.typeTarget),
              reference,
            )
          );
        },
      });
    },
    [actions, slot],
  );

  const bind = useCallback<BindList<TRow>>(
    (rows, scope, verifyFilter) => {
      if (
        type === undefined ||
        place === undefined ||
        visit === undefined ||
        actions.visit(place) !== visit
      ) {
        clear();
        return;
      }

      const previous = latest.current;
      const retained =
        previous?.visit === visit && previous.readiness?.current() ? previous.readiness : undefined;
      const readiness =
        rows === undefined
          ? undefined
          : (retained ??
            pinReadiness(place, () => {
              if (latest.current?.readiness === readiness) {
                clear();
              }
            }));
      if (previous?.readiness !== readiness) {
        previous?.readiness?.release();
      }

      const current = () => readiness?.current() === true && scopeMatches(place, selection, chosen);
      const binding = {
        place,
        visit,
        type,
        chosen,
        rows,
        scope,
        recordOf,
        getRowKey,
        readiness,
        current,
        verifyFilter,
      };
      latest.current = binding;
      if (readiness?.hold() === false) {
        clear();
        return;
      }

      const focused = focus.current;
      if (focused !== undefined) {
        // The focus is of the object: a new version of it, or a new row that says it, is followed. Another object under its key is not.
        const stands =
          current() &&
          previous?.visit === visit &&
          previous.current() &&
          previous.chosen === chosen &&
          previous.scope === scope;
        const row = !stands
          ? undefined
          : rows?.includes(focused.row) === true
            ? focused.row
            : rows?.find((one) => getRowKey(one) === focused.key);
        const witness =
          row === undefined || recordOf === undefined
            ? undefined
            : instanceAt(place, () => recordOf(row), type.typeTarget);
        const other =
          witness !== undefined &&
          !sameReference(focused.witness.target.reference, witness.target.reference);
        focus.current =
          row === undefined || witness === undefined || other
            ? undefined
            : {
                row,
                key: focused.key,
                witness: matchesWitness(focused.witness, witness, witness.target.reference)
                  ? focused.witness
                  : witness,
              };
        // A list that no longer holds the row, or holds another object under its key, says so: nothing waits for the one that was there.
        if (stands && rows !== undefined && (row === undefined || other)) {
          actions.markGone(slot, binding.place.tabId, focused.witness.target.reference);
        }
      }

      publish(binding);
    },
    [actions, slot, place, visit, clear, chosen, selection, type, recordOf, getRowKey, publish],
  );

  const onRowFocus = useCallback(
    (row: TRow | undefined, key: string | undefined) => {
      const binding = latest.current;
      if (binding === undefined || actions.visit(binding.place) !== binding.visit) {
        return;
      }

      const resolve = binding.recordOf;
      const before = focus.current;
      let witness: Witness | undefined;
      try {
        if (
          row !== undefined &&
          key !== undefined &&
          resolve !== undefined &&
          binding.current() &&
          binding.verifyFilter?.() !== false &&
          binding.rows?.includes(row) === true &&
          binding.getRowKey(row) === key
        ) {
          witness = instanceAt(binding.place, () => resolve(row), binding.type?.typeTarget);
        }
      } catch {
        // A stale or malformed view cannot supply new focus evidence.
      }

      if (witness !== undefined && row !== undefined && key !== undefined) {
        if (
          before?.row === row &&
          before.key === key &&
          matchesWitness(before.witness, witness, witness.target.reference)
        ) {
          return;
        }

        actions.markGone(slot, binding.place.tabId, undefined);
        focus.current = { row, key, witness };
      } else {
        if (before === undefined) {
          return;
        }

        focus.current = undefined;
      }

      publish(binding);
    },
    [actions, slot, publish],
  );

  const referenceOf = useMemo(
    () =>
      place === undefined || type === undefined || recordOf === undefined
        ? undefined
        : (row: TRow, read?: () => HostRecord | undefined): RowReference | undefined => {
            const witness = instanceAt(place, read ?? (() => recordOf(row)), type.typeTarget);
            if (witness === undefined) {
              return undefined;
            }

            let name: unknown;
            try {
              name = witness.hostRecord.displayName;
            } catch {
              // A name the page cannot give is no name: the row is still named by its reference.
            }

            return {
              route: witness.target.route,
              reference: witness.target.reference,
              name: typeof name === 'string' ? name : undefined,
            };
          },
    [place, type, recordOf],
  );

  useLayoutEffect(
    () => () => {
      actions.markGone(slot, options.tabId, undefined);
    },
    [actions, slot, options.tabId],
  );

  return {
    bind: type === undefined ? undefined : bind,
    clear,
    onRowFocus: recordOf === undefined || type === undefined ? undefined : onRowFocus,
    referenceOf,
    header,
  };
}

/** The reference a list row's displayed record names, with the route it was read through, as an action from the page would target it. */
export type RowReference = {
  readonly route: ActionTargetV1['route'];
  readonly reference: ResourceReference;
  readonly name: string | undefined;
};

/** Bind what the list layout can actually act on, not the complete source or its retained rows. */
export function ListActionPublication<TRow>({
  bind,
  clear,
  rows,
  scope,
  verifyFilter,
}: {
  readonly bind: BindList<TRow>;
  readonly clear: () => void;
  readonly rows: readonly TRow[] | undefined;
  readonly scope: string | undefined;
  readonly verifyFilter: (() => boolean) | undefined;
}): null {
  useLayoutEffect(() => clear, [clear]);
  useLayoutEffect(() => {
    bind(rows, scope, verifyFilter);
  }, [bind, rows, scope, verifyFilter]);
  return null;
}

type DetailActionPage = {
  readonly header: PageActionBinding | undefined;
  readonly readDisplayed: () => DisplayedDeleteTarget | undefined;
};

type Retirement = 'root retired' | 'readiness retired';

type DetailBinding = {
  readonly place: ActionPagePlace;
  readonly visit: Record<string, unknown>;
  readonly chosen: PageOptions['chosen'];
  readonly readiness: ReadinessPin;
  readonly root: ExtensionRootV1 | undefined;
  readonly offRoot: () => void;
  readonly record: Witness | undefined;
  readonly displayed: DisplayedDeleteTarget | undefined;
  readonly deleteGeneration: string | undefined;
  readonly readDisplayed: () => DisplayedDeleteTarget | undefined;
  state: 'current' | 'suspended' | Retirement;
};

type RevokedDetail = Pick<PageOptions, 'location' | 'connection'> & {
  roots?: WeakSet<ExtensionRootV1>;
  snapshots?: Map<string, Set<string | undefined>>;
  needsReady?: true;
};

const snapshotKey = ({ witness, revision }: DisplayedDeleteTarget) =>
  JSON.stringify([witness, revision]);

function detailReady(source: DetailPageViewV1['source']): boolean {
  return source.state.kind === 'ready' && source.view !== undefined && !source.refreshing;
}

/** A delete-only reader does not supply an action record. When both are declared, neither can replace the other. */
function displayedDeleteAt(
  record: Witness | undefined,
  resolve: DetailPageViewV1['deleteTarget'],
  expected: ResourceReference | undefined,
  previous?: DisplayedDeleteTarget,
): DisplayedDeleteTarget | undefined {
  try {
    const target = resolve?.();
    if (resolve !== undefined && target === undefined) {
      return undefined;
    }

    const reference = record?.target.reference ?? target?.reference;
    const revision =
      record === undefined ? target?.expectedRevision : record.target.record.sourceRevision;
    if (
      reference === undefined ||
      !nonempty(revision) ||
      (expected !== undefined && !sameReference(expected, reference))
    ) {
      return undefined;
    }

    const witness = nativeWitness(reference);
    if (
      witness === undefined ||
      (target !== undefined &&
        (target.expectedRevision !== revision ||
          (target.reference !== reference && nativeWitness(target.reference) !== witness)))
    ) {
      return undefined;
    }

    return previous?.revision === revision && previous.witness === witness
      ? previous
      : { reference, revision, witness };
  } catch {
    return undefined;
  }
}

/** Recheck the committed witness, without resolving a locator or accepting retained content as a new observation. */
export function useDetailActionPage(
  options: PageOptions,
  view: DetailPageViewV1,
): DetailActionPage {
  const { actions, chosen, selection, location, connection } = options;
  const candidate = ownData(view, 'record');
  const resolve =
    typeof candidate === 'function'
      ? (candidate as NonNullable<DetailPageViewV1['record']>)
      : undefined;
  const deleteCandidate = ownData(view, 'deleteTarget');
  const resolveDelete =
    typeof deleteCandidate === 'function'
      ? (deleteCandidate as NonNullable<DetailPageViewV1['deleteTarget']>)
      : undefined;
  const { place, visit, slot } = usePageVisit(
    options,
    resolve !== undefined || resolveDelete !== undefined,
  );
  const { source, resourceReference: expected } = view;
  const deleteGeneration =
    resolveDelete !== undefined && nonempty(view.deleteGeneration)
      ? view.deleteGeneration
      : undefined;
  const discover = visit !== undefined && detailReady(source) && resolve !== undefined;
  const header = useSyncExternalStore(discover ? actions.subscribe : idle, () =>
    discover ? actions.binding(slot, 'instance') : undefined,
  );
  const held = useRef<DetailBinding | undefined>(undefined);
  const revoked = useRef<RevokedDetail | undefined>(undefined);
  const reacquire = useRef<(() => void) | undefined>(undefined);
  const clear = useCallback(() => {
    const previous = held.current;
    held.current = undefined;
    reacquire.current = undefined;
    previous?.readiness.release();
    previous?.offRoot();
    actions.clear(slot);
  }, [actions, slot]);
  const suspend = useCallback(() => {
    if (held.current?.state === 'current') {
      held.current.state = 'suspended';
    }

    actions.clear(slot);
  }, [actions, slot]);
  const revoke = useCallback(
    (cause: Retirement) => {
      const previous = held.current;
      if (
        previous === undefined ||
        previous.state === cause ||
        previous.state === 'readiness retired'
      ) {
        return;
      }

      previous.state = cause;
      const { location, connection } = previous.place;
      const fence = (revoked.current ??= { location, connection });
      if (cause === 'readiness retired') {
        previous.readiness.release();
        fence.needsReady = true;
      }

      if (previous.root !== undefined) {
        (fence.roots ??= new WeakSet()).add(previous.root);
      } else if (previous.displayed !== undefined) {
        const snapshots = (fence.snapshots ??= new Map());
        const key = snapshotKey(previous.displayed);
        let generations = snapshots.get(key);
        if (generations === undefined) {
          snapshots.set(key, (generations = new Set()));
        }

        generations.add(previous.deleteGeneration);
      }

      previous.offRoot();
      // A newer version of the object retires the root of the one on screen before the page draws it: the binding store takes it in at once and tells the page on its next frame. Taking the publication away here would drop the catalogs, read them
      // again and draw the page's commands without their object in between, on every version. It stays: each use of it asks `current`, which is false from now on, and the page's next commit publishes the new record or withdraws it.
      if (cause === 'readiness retired') {
        actions.clear(slot);
      }
    },
    [actions, slot],
  );
  // The page of one object says when that object is not there; a page that is only reading it again says nothing of it.
  const absent = source.state.kind === 'not-found';
  useLayoutEffect(() => {
    actions.markGone(slot, options.tabId, absent ? true : undefined);
    return () => {
      actions.markGone(slot, options.tabId, undefined);
    };
  }, [actions, slot, options.tabId, absent]);
  const readDisplayed = useCallback<DetailActionPage['readDisplayed']>(() => {
    if (held.current?.state !== 'current') {
      reacquire.current?.();
    }

    return held.current?.state === 'current' ? held.current.readDisplayed() : undefined;
  }, []);

  useLayoutEffect(() => clear, [clear]);
  useLayoutEffect(() => {
    if (
      revoked.current !== undefined &&
      (revoked.current.location !== location || revoked.current.connection !== connection)
    ) {
      revoked.current = undefined;
    }

    if (
      held.current !== undefined &&
      (held.current.place.location !== location || held.current.place.connection !== connection)
    ) {
      clear();
    }

    reacquire.current = undefined;
    if (place === undefined || visit === undefined || !detailReady(source)) {
      suspend();
      return;
    }

    const inScope = () =>
      actions.visit(place) === visit &&
      scopeMatches(place, selection, chosen) &&
      detailReady(source);
    const publish = (rearming: boolean) => {
      if (!inScope()) {
        suspend();
        return;
      }

      const previous = held.current;
      if (previous !== undefined && !previous.readiness.current()) {
        revoke('readiness retired');
      }

      const anchor = rearming ? previous : undefined;
      if (
        rearming &&
        (anchor?.root === undefined ||
          anchor.visit !== visit ||
          anchor.chosen !== chosen ||
          (anchor.state !== 'root retired' && anchor.state !== 'readiness retired'))
      ) {
        return;
      }

      const fence = revoked.current;
      if (
        fence?.needsReady === true &&
        !isConnectionReadinessCurrent(
          place.entry.id,
          place.connection,
          getConnectionReadinessGeneration(place.entry.id, place.connection),
        )
      ) {
        suspend();
        return;
      }

      const record = instanceAt(place, resolve, undefined, expected);
      const root = record === undefined ? undefined : extensionRootOf(record.hostRecord);
      const proof = root === undefined ? undefined : extensionRootProof(root);
      if (
        root !== undefined &&
        (proof?.owner !== place.entry.id || proof.connection !== place.connection)
      ) {
        suspend();
        return;
      }

      // A commit before the newer version is drawn still holds the retired record. It says nothing new of the page.
      if (
        anchor === undefined &&
        previous?.state === 'root retired' &&
        root === undefined &&
        record !== undefined &&
        previous.record?.target.record === record.target.record
      ) {
        return;
      }

      // Without another commit, a fresh root can renew only the exact record already shown.
      if (
        anchor !== undefined &&
        (root === undefined ||
          root === anchor.root ||
          record === undefined ||
          anchor.record === undefined ||
          !matchesWitness(anchor.record, record, record.target.reference))
      ) {
        return;
      }

      if (
        root === undefined
          ? previous?.root !== undefined || fence?.roots !== undefined
          : fence?.roots?.has(root) === true
      ) {
        suspend();
        return;
      }

      const sameRecord =
        previous?.record === undefined
          ? record === undefined
          : record !== undefined &&
            matchesWitness(previous.record, record, record.target.reference);
      const before =
        previous?.state === 'current' &&
        previous.visit === visit &&
        previous.root === root &&
        previous.chosen === chosen &&
        (root !== undefined || previous.deleteGeneration === deleteGeneration) &&
        sameRecord
          ? previous.displayed
          : undefined;
      const displayed =
        (candidate !== undefined && record === undefined) ||
        (deleteCandidate !== undefined && resolveDelete === undefined)
          ? undefined
          : displayedDeleteAt(record, resolveDelete, expected, before);
      if (
        anchor !== undefined &&
        (displayed === undefined ||
          displayed.witness !== anchor.displayed?.witness ||
          displayed.revision !== anchor.displayed.revision)
      ) {
        return;
      }

      const retired =
        displayed === undefined || root !== undefined
          ? undefined
          : fence?.snapshots?.get(snapshotKey(displayed));
      if (
        (record === undefined && displayed === undefined) ||
        (retired !== undefined && (deleteGeneration === undefined || retired.has(deleteGeneration)))
      ) {
        suspend();
        return;
      }

      const readiness =
        previous?.visit === visit && previous.readiness.current()
          ? previous.readiness
          : pinReadiness(place, () => {
              if (held.current?.readiness === readiness) {
                revoke('readiness retired');
              }
            });
      if (previous?.readiness !== readiness) {
        previous?.readiness.release();
      }

      if (previous?.root !== root) {
        previous?.offRoot();
      }

      const offRoot =
        root === undefined
          ? noop
          : previous?.root === root
            ? previous.offRoot
            : subscribeExtensionRoot(root, () => {
                if (held.current?.root === root) {
                  revoke('root retired');
                }
              });
      const current = () =>
        held.current === binding &&
        binding.state === 'current' &&
        inScope() &&
        readiness.current() &&
        (root === undefined || extensionRootProof(root) === proof);
      const recheckRecord = (reference: ResourceReference) => {
        const latest = instanceAt(place, resolve, undefined, expected);
        return record !== undefined &&
          latest !== undefined &&
          matchesWitness(record, latest, reference) &&
          extensionRootOf(latest.hostRecord) === root
          ? latest
          : undefined;
      };

      const binding: DetailBinding = {
        place,
        visit,
        chosen,
        readiness,
        root,
        offRoot,
        record,
        displayed,
        deleteGeneration,
        state: 'current',
        readDisplayed: () => {
          // Out of sight, nothing is read to start an action with.
          if (document.hidden || displayed === undefined || !current() || !readiness.hold()) {
            return undefined;
          }

          const latest = record === undefined ? undefined : recheckRecord(displayed.reference);
          return (record === undefined || latest !== undefined) &&
            displayedDeleteAt(latest, resolveDelete, expected, displayed) === displayed &&
            current()
            ? displayed
            : undefined;
        },
      };

      held.current = binding;
      if (!readiness.hold()) {
        revoke('readiness retired');
        return;
      }

      if (record === undefined) {
        actions.clear(slot);
      } else {
        actions.publish(slot, place, {
          instance: record.target,
          instanceRevision: record.version,
          current,
          verify: (reference) =>
            reference !== undefined && readiness.hold() && recheckRecord(reference) !== undefined,
        });
      }
    };

    reacquire.current = () => {
      publish(true);
    };

    publish(false);
  }, [
    actions,
    place,
    visit,
    slot,
    source,
    candidate,
    resolve,
    deleteCandidate,
    resolveDelete,
    expected,
    deleteGeneration,
    chosen,
    selection,
    connection,
    location,
    clear,
    suspend,
    revoke,
  ]);
  return { header, readDisplayed };
}
