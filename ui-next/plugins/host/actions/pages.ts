import type { HostRecord, ResourceRecord, ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { useCallback, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { watchHostActionReadiness } from '../../../../packages/omniviewdev-runtime/src/action/host';
import { getConnectionReadinessGeneration, isConnectionReadinessCurrent } from '../../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';
import type { DetailPageViewV1, ListPageViewV1, ScopeSelectionV1 } from '../../contract/v1';
import { ownData } from '../detailScope';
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

type Instance = ActionTargetV1 & { readonly reference: ResourceReference; readonly record: ResourceRecord };
type Witness = { readonly target: Instance; readonly version: string };

type BindList<TRow> = (rows: readonly TRow[] | undefined, scope: string | undefined, verifyFilter: (() => boolean) | undefined) => void;

type ListBinding<TRow> = {
  readonly place: ActionPagePlace;
  readonly visit: Record<string, unknown>;
  readonly type: ActionTargetV1 | undefined;
  readonly chosen: PageOptions['chosen'];
  readonly rows: readonly TRow[] | undefined;
  readonly scope: string | undefined;
  readonly recordOf: ListPageViewV1<TRow>['actionRecord'];
  readonly getRowKey: (row: TRow) => string;
  readonly readiness: ReadinessPin | undefined;
  readonly current: () => boolean;
  readonly verifyFilter: (() => boolean) | undefined;
};

type Focus<TRow> = { readonly row: TRow; readonly key: string; readonly witness: Witness };

const noop = () => undefined;
const idle = () => noop;
const nonempty = (text: unknown): text is string => typeof text === 'string' && text.length > 0;

function typeTargetAt(place: ActionPagePlace | undefined, input: unknown): ActionTargetV1 | undefined {
  if (place === undefined || input === undefined) {
    return undefined;
  }

  try {
    const typeTarget = input as NonNullable<ActionTargetV1['typeTarget']>;
    const { provider, authority, type, scope } = typeTarget;
    if (!nonempty(provider) || !nonempty(authority) || !nonempty(type) || !Array.isArray(scope) || !scope.every(entry =>
      nonempty(entry.dimension) && (entry.match === 'any' || (entry.match === 'oneOf' && Array.isArray(entry.values) && entry.values.length > 0 && entry.values.every(nonempty))))) {
      return undefined;
    }

    return { pluginID: place.entry.id, route: { connection: place.connection }, typeTarget };
  } catch {
    return undefined;
  }
}

/** Read only the already displayed record supplied by the page. Never resolve a locator or fetch its body. */
function instanceAt(place: ActionPagePlace, resolve: (() => HostRecord | undefined) | undefined, type?: ActionTargetV1['typeTarget'], expected?: ResourceReference): Witness | undefined {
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
    if (!nonempty(key) || !nonempty(addressKey) || !nonempty(targetId) || !nonempty(provider) || !nonempty(authority) || !nonempty(kind) || !nonempty(id) ||
        !Array.isArray(scope) || !scope.every(entry => nonempty(entry.dimension) && nonempty(entry.value)) ||
        (reference.incarnation !== undefined && !nonempty(reference.incarnation)) ||
        !nonempty(representation.id) || !nonempty(representation.revision) || !nonempty(body.kind) || !Array.isArray(coverage.paths) ||
        (expected !== undefined && !sameReference(expected, reference))) {
      return undefined;
    }

    if (type !== undefined && !addressInActionType(reference.address, type)) {
      return undefined;
    }

    return {
      target: { pluginID: place.entry.id, route: { connection: place.connection }, reference, record },
      version: JSON.stringify([key, addressKey, targetId, sourceRevision, representation.id, representation.revision]),
    };
  } catch {
    // A malformed or withdrawn contribution never gives permission to act.
    return undefined;
  }
}

function matchesWitness(held: Witness, latest: Witness | undefined, reference: ResourceReference): boolean {
  return held.version === latest?.version && held.target.record === latest.target.record && sameReference(reference, latest.target.reference);
}

function usePageVisit({ actions, tabId, location, entry, connection }: PageOptions, enabled: boolean) {
  const place = useMemo<ActionPagePlace | undefined>(() => enabled && connection !== undefined ? { entry, location, tabId, connection } : undefined,
    [enabled, entry, location, tabId, connection]);
  const visit = useSyncExternalStore(place === undefined ? idle : actions.subscribe, () => place === undefined ? undefined : actions.visit(place));
  const [slot] = useState<Record<string, unknown>>(() => ({}));
  return { place, visit, slot };
}

function scopeMatches({ entry, connection }: ActionPagePlace, selection: PageOptions['selection'], chosen: PageOptions['chosen']): boolean {
  const dimensions = entry.contribution.scopes;
  return selection === undefined || dimensions === undefined || dimensions.length === 0 ||
    selection.get(entry.id, connection, dimensions) === chosen;
}

type ReadinessPin = {
  readonly current: () => boolean;
  readonly hold: () => boolean;
  readonly release: () => void;
};

/** Keep an observed generation live without checking or starting the connection on mount. */
function pinReadiness({ entry, connection }: ActionPagePlace, invalidated: () => void): ReadinessPin {
  let pinned: number | undefined;
  let retired = false;
  let stop: (() => void) | undefined;
  // Discovery must not adopt an idle generation that belongs to another action.
  const current = () => !retired && (pinned === undefined || getConnectionReadinessGeneration(entry.id, connection) === pinned);

  return {
    current,
    hold() {
      if (!current()) {
        return false;
      }

      if (stop === undefined) {
        const observed = getConnectionReadinessGeneration(entry.id, connection);
        if (observed !== undefined && isConnectionReadinessCurrent(entry.id, connection, observed)) {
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
export function useListActionPage<TRow>(options: PageOptions & {
  readonly view: Pick<ListPageViewV1<TRow>, 'actionRecord' | 'actionTypeTarget'>;
  readonly getRowKey: (row: TRow) => string;
}): {
  readonly bind?: BindList<TRow> | undefined;
  readonly clear: () => void;
  readonly onRowFocus?: ((row: TRow | undefined, key: string | undefined) => void) | undefined;
  readonly header: PageActionBinding | undefined;
} {
  const { actions, view, getRowKey, chosen, selection } = options;
  const candidate = ownData(view, 'actionRecord');
  const recordOf = typeof candidate === 'function' ? candidate as ListPageViewV1<TRow>['actionRecord'] : undefined;
  const rawType = ownData(view, 'actionTypeTarget');
  const { place, visit, slot } = usePageVisit(options, rawType !== undefined);
  const type = useMemo(() => typeTargetAt(place, rawType), [place, rawType]);
  const header = useSyncExternalStore(type === undefined ? idle : actions.subscribe, () => type === undefined ? undefined : actions.binding(slot, 'type'));
  const latest = useRef<ListBinding<TRow> | undefined>(undefined);
  const focus = useRef<Focus<TRow> | undefined>(undefined);

  const clear = useCallback(() => {
    latest.current?.readiness?.release();
    latest.current = undefined;
    focus.current = undefined;
    actions.clear(slot);
  }, [actions, slot]);

  const publish = useCallback((binding: ListBinding<TRow>) => {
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
        return focused !== undefined && resolve !== undefined && binding.rows?.includes(focused.row) === true &&
          binding.getRowKey(focused.row) === focused.key && matchesWitness(focused.witness,
          instanceAt(binding.place, () => resolve(focused.row), binding.type?.typeTarget), reference);
      },
    });
  }, [actions, slot]);

  const bind = useCallback<BindList<TRow>>((rows, scope, verifyFilter) => {
    if (type === undefined || place === undefined || visit === undefined || actions.visit(place) !== visit) {
      clear();
      return;
    }

    const previous = latest.current;
    const retained = previous?.visit === visit && previous.readiness?.current() ? previous.readiness : undefined;
    const readiness = rows === undefined ? undefined : retained ?? pinReadiness(place, () => {
      if (latest.current?.readiness === readiness) {
        clear();
      }
    });
    if (previous?.readiness !== readiness) {
      previous?.readiness?.release();
    }

    const current = () => readiness?.current() === true && scopeMatches(place, selection, chosen);
    const binding = { place, visit, type, chosen, rows, scope, recordOf, getRowKey, readiness, current, verifyFilter };
    latest.current = binding;
    if (readiness?.hold() === false) {
      clear();
      return;
    }

    const focused = focus.current;
    if (focused !== undefined && (!current() || previous?.visit !== visit || !previous.current() || previous.chosen !== chosen || previous.scope !== scope ||
      rows?.includes(focused.row) !== true || recordOf === undefined ||
      !matchesWitness(focused.witness, instanceAt(place, () => recordOf(focused.row), type.typeTarget), focused.witness.target.reference))) {
      focus.current = undefined;
    }

    publish(binding);
  }, [actions, place, visit, clear, chosen, selection, type, recordOf, getRowKey, publish]);

  const onRowFocus = useCallback((row: TRow | undefined, key: string | undefined) => {
    const binding = latest.current;
    if (binding === undefined || actions.visit(binding.place) !== binding.visit) {
      return;
    }

    const resolve = binding.recordOf;
    const before = focus.current;
    let witness: Witness | undefined;
    try {
      if (row !== undefined && key !== undefined && resolve !== undefined && binding.current() && binding.verifyFilter?.() !== false &&
        binding.rows?.includes(row) === true && binding.getRowKey(row) === key) {
        witness = instanceAt(binding.place, () => resolve(row), binding.type?.typeTarget);
      }
    } catch {
      // A stale or malformed view cannot supply new focus evidence.
    }

    if (witness !== undefined && row !== undefined && key !== undefined) {
      if (before?.row === row && before.key === key && matchesWitness(before.witness, witness, witness.target.reference)) {
        return;
      }

      focus.current = { row, key, witness };
    } else {
      if (before === undefined) {
        return;
      }

      focus.current = undefined;
    }

    publish(binding);
  }, [actions, publish]);

  return { bind: type === undefined ? undefined : bind, clear, onRowFocus: recordOf === undefined || type === undefined ? undefined : onRowFocus, header };
}

/** Bind what the list layout can actually act on, not the complete source or its retained rows. */
export function ListActionPublication<TRow>({ bind, clear, rows, scope, verifyFilter }: {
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

type DisplayedReference = {
  readonly reference: ResourceReference;
  readonly revision: string | undefined;
};

type DetailActionPage = {
  readonly header: PageActionBinding | undefined;
  readonly observesRecord: boolean;
  readonly readDisplayed: () => DisplayedReference | undefined;
};

/** The detail page's single existing reader supplies its live record. Retained content is not evidence. */
export function useDetailActionPage(options: PageOptions, view: DetailPageViewV1): DetailActionPage {
  const { actions, chosen, selection } = options;
  const candidate = ownData(view, 'actionRecord');
  const resolve = typeof candidate === 'function' ? candidate as NonNullable<DetailPageViewV1['actionRecord']> : undefined;
  const { place, visit, slot } = usePageVisit(options, resolve !== undefined);
  const { source, resourceReference: expected } = view;
  const ready = visit !== undefined && source.state.kind === 'ready' && source.view !== undefined && !source.refreshing;
  const header = useSyncExternalStore(ready ? actions.subscribe : idle, () => ready ? actions.binding(slot, 'instance') : undefined);
  const held = useRef<{ readonly visit: Record<string, unknown>; readonly readiness: ReadinessPin } | undefined>(undefined);
  const displayed = useRef<{ readonly at: DisplayedReference; readonly version: string; readonly current: () => boolean } | undefined>(undefined);
  const revoked = useRef<{ readonly visit: Record<string, unknown>; readonly version: string } | undefined>(undefined);
  const clear = useCallback(() => {
    held.current?.readiness.release();
    held.current = undefined;
    displayed.current = undefined;
    actions.clear(slot);
  }, [actions, slot]);
  const readDisplayed = useCallback(() => {
    const live = displayed.current;
    return live?.current() ? live.at : undefined;
  }, []);

  useLayoutEffect(() => clear, [clear]);
  useLayoutEffect(() => {
    if (revoked.current?.visit !== visit) {
      revoked.current = undefined;
    }

    if (place === undefined || visit === undefined || !ready || actions.visit(place) !== visit) {
      clear();
      return;
    }

    const rememberRevoked = () => {
      if (displayed.current !== undefined) {
        revoked.current = { visit, version: displayed.current.version };
      }
    };

    const previous = held.current;
    const retained = previous?.visit === visit && previous.readiness.current() ? previous.readiness : undefined;
    if (retained === undefined && previous?.visit === visit) {
      rememberRevoked();
    }

    const readiness = retained ?? pinReadiness(place, () => {
      if (held.current?.readiness === readiness) {
        rememberRevoked();
        clear();
      }
    });
    if (previous?.readiness !== readiness) {
      previous?.readiness.release();
      held.current = { visit, readiness };
    }

    const current = () => scopeMatches(place, selection, chosen) && readiness.current();
    const witness = current() ? instanceAt(place, resolve, undefined, expected) : undefined;
    // Removing the header can rerender the data hook before it has a fresh observation.
    if (witness === undefined || revoked.current?.version === witness.version || !readiness.hold()) {
      clear();
      return;
    }

    displayed.current = {
      at: { reference: witness.target.reference, revision: witness.target.record.sourceRevision },
      version: witness.version,
      current: () => actions.visit(place) === visit && current(),
    };
    actions.publish(slot, place, {
      instance: witness.target,
      instanceRevision: witness.version,
      current,
      verify: (reference) => reference !== undefined && readiness.hold() &&
        matchesWitness(witness, instanceAt(place, resolve, undefined, expected), reference),
    });
  }, [actions, place, visit, slot, ready, source, resolve, expected, chosen, selection, clear]);
  return { header, observesRecord: resolve !== undefined, readDisplayed };
}
