import type {
  ActionDescriptor,
  HostRecord,
  ResourceRecord,
  TypeActionTarget,
} from '@omniviewdev/runtime/ui/v2';
import { useCallback, useLayoutEffect, useMemo, useState, useSyncExternalStore } from 'react';
import type { ListSelectionAction, ListSelectionBatch } from '../../../page/selection';
import { useNotices } from '../../../shell';
import type { ActivityFeed } from '../../../shell/panel/activity';
import type { ScopeSelectionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { PluginSource } from '../../loader/pluginSource';
import { placeNow, type PlaceHost } from '../detail/detailScope';
import { nativeWitness } from '../detail/resourceDelete';
import { actionDisabledReason, DEFERRED_TO_BATCH_CHECK } from './availability';
import { useActionHost } from './context';
import { MAX_BULK_TARGETS, projectBulk } from './project/bulk';
import { pinActionReadiness } from './readiness';
import { addressInActionType } from './target';
import { bulkPendingKey } from './run';
import type { ActionItemV1 } from './types';
import { addListener } from '../../../listen';

const EMPTY: readonly ActionDescriptor[] = Object.freeze([]);
const idle = () => () => undefined;
const noPending = () => undefined;
const UNAVAILABLE = 'Some selected resources are unavailable for this action.';

type BulkOptions<TRow> = {
  readonly host: PlaceHost;
  readonly plugins: PluginSource;
  readonly readIn: string | undefined;
  readonly scope: readonly ScopeSelectionV1[] | undefined;
  readonly typeTarget: TypeActionTarget | undefined;
  readonly recordOf: ((row: TRow) => HostRecord | undefined) | undefined;
  readonly activity: ActivityFeed;
};

type EvidencePin = {
  readonly record: WeakRef<ResourceRecord>;
  readonly key: string;
  readonly targetId: string;
  readonly addressKey: string;
  readonly sourceRevision: string | undefined;
  readonly incarnation: string | undefined;
  readonly witness: string | undefined;
};

/** Undefined is a lookup gap; null is invalid evidence, which no witness can override. */
function recordIn<TRow>(
  row: TRow,
  recordOf: NonNullable<BulkOptions<TRow>['recordOf']>,
  connection: string,
  wanted: TypeActionTarget,
) {
  try {
    const observed = recordOf(row);
    if (observed === undefined) {
      return undefined;
    }

    return observed.route.connection === connection &&
      addressInActionType(observed.record.reference.address, wanted)
      ? observed
      : null;
  } catch {
    return null;
  }
}

/** Observe the admitted parent in the window's existing feed, never by reopening a native subscription. */
export function clearOnSuccess(
  activity: ActivityFeed,
  id: string,
  current: (phase: 'pending' | 'success') => boolean,
  watch: (notify: () => void) => () => void,
  clear: () => void,
): void {
  if (!current('pending')) {
    return;
  }

  let stopped = false;
  let stopSelection: (() => void) | undefined;
  const stop = () => {
    if (stopped) {
      return;
    }

    stopped = true;
    stopActivity();
    stopSelection?.();
  };

  const checkResult = () => {
    if (stopped) {
      return;
    }

    const state = activity.getSnapshot().find((record) => record.id === id)?.task?.state;
    if (state === undefined || state === 'starting' || state === 'running' || state === 'paused') {
      return;
    }

    const accepted = state === 'succeeded' && current('success');
    stop();
    if (accepted) {
      clear();
    }
  };

  const stopActivity = activity.subscribe(checkResult);
  stopSelection = watch(() => {
    if (!current('pending')) {
      stop();
    }
  });
  if (stopped) {
    stopSelection();
  } else {
    checkResult();
  }
}

/** The event handlers read committed page evidence, never a binding from render. */
function createBulkBinding<T>() {
  let committed: T | undefined;
  let watchers: Set<() => void> | undefined;
  return {
    read: () => committed,
    bind(binding: T | undefined) {
      committed = binding;
      return () => {
        committed = undefined;
        const listeners = watchers;
        if (listeners?.size) {
          queueMicrotask(() => {
            for (const notify of listeners) {
              notify();
            }
          });
        }
      };
    },
    watch(notify: () => void) {
      const listeners = (watchers ??= new Set());
      return addListener(listeners, notify);
    },
  };
}

/** One footer projection per list; read only the retained catalog until a person activates a batch. */
export function useBulkActions<TRow>({
  host,
  plugins,
  readIn,
  scope,
  typeTarget,
  recordOf,
  activity,
}: BulkOptions<TRow>) {
  const actions = useActionHost();
  const { store: notices } = useNotices();
  const store = actions?.store;
  const runner = actions?.runner;
  const connectionOf = readIn ?? '';
  const waiting = useSyncExternalStore(runner?.subscribe ?? idle, runner?.getPending ?? noPending);
  const { entry, route, tabs, tabId, connections } = host;
  const target = useMemo(
    () =>
      readIn === undefined || typeTarget === undefined
        ? undefined
        : { pluginID: entry.id, route: { connection: readIn }, typeTarget },
    [entry.id, readIn, typeTarget],
  );
  const binding = useMemo(
    () =>
      target === undefined || recordOf === undefined
        ? undefined
        : {
            target,
            recordOf,
            scope,
            typeKey: JSON.stringify([
              target.typeTarget.provider,
              target.typeTarget.authority,
              target.typeTarget.type,
              target.typeTarget.scope,
            ]),
          },
    [target, recordOf, scope],
  );
  const descriptors = useSyncExternalStore(
    binding === undefined ? idle : (store?.subscribe ?? idle),
    () => (binding === undefined ? EMPTY : (store?.instanceDescriptors(binding.target) ?? EMPTY)),
  );

  const [lifecycle] = useState(() => createBulkBinding<NonNullable<typeof binding>>());
  useLayoutEffect(() => lifecycle.bind(binding), [binding, lifecycle]);

  const select = useCallback(
    (
      descriptor: ActionDescriptor,
      {
        rowKeys,
        current: currentRows,
        watch: watchRows,
        witnessFor,
        clear,
      }: ListSelectionBatch<TRow>,
    ) => {
      const origin = lifecycle.read();
      if (
        origin === undefined ||
        store === undefined ||
        runner === undefined ||
        !store.instanceDescriptors(origin.target).includes(descriptor)
      ) {
        return;
      }

      const place = placeNow({ entry, route, tabs, tabId, connections }, false);
      const {
        scope: chosen,
        typeKey,
        recordOf: readRecord,
        target: { route: access, typeTarget: wanted },
      } = origin;
      const connection = access.connection;
      if (place?.connection !== connection || !plugins.getSnapshot().includes(entry)) {
        return;
      }

      const rows = currentRows();
      if (rows === undefined || rows.length === 0 || rows.length > MAX_BULK_TARGETS) {
        return;
      }

      const readiness = pinActionReadiness(entry.id, access);
      const location = tabs.getSnapshot().tabs[tabId]?.location;
      const unavailable = (detail: string) =>
        notices
          .forSource(entry.id)
          .notify({ title: 'Bulk action unavailable', detail, severity: 'warning' });
      const addresses = new Set<string>();
      const pins: EvidencePin[] = [];
      const items: ActionItemV1[] = [];
      for (const row of rows) {
        const observed = recordIn(row, readRecord, connection, wanted);
        if (!observed) {
          unavailable(UNAVAILABLE);
          return;
        }

        const { record, key, targetId, addressKey } = observed;
        const { reference, sourceRevision } = record;
        if (addresses.has(addressKey)) {
          unavailable('Select each resource only once.');
          return;
        }

        addresses.add(addressKey);
        // An armed command's provider arm is the hub's to check, for the whole batch, before its confirmation: a menu never asked here.
        const item = store
          .items(
            { pluginID: entry.id, route: access, reference, record, covered: observed.covered },
            true,
          )
          .find((candidate) => candidate.descriptor === descriptor);
        if (item === undefined || item.disabledReason !== undefined) {
          unavailable(item?.disabledReason ?? UNAVAILABLE);
          return;
        }

        items.push(item);
        pins.push({
          record: new WeakRef(record),
          key,
          targetId,
          addressKey,
          sourceRevision,
          incarnation: reference.incarnation,
          witness: nativeWitness(reference),
        });
      }

      const sameSelection = (phase: 'admission' | 'pending' | 'success') => {
        const latest = lifecycle.read();
        if (
          latest === undefined ||
          latest.scope !== chosen ||
          latest.typeKey !== typeKey ||
          latest.target.route.connection !== connection ||
          !place.current() ||
          !plugins.getSnapshot().includes(entry) ||
          tabs.getSnapshot().tabs[tabId]?.location !== location
        ) {
          return false;
        }

        const displayed = currentRows();
        if (displayed?.length !== pins.length) {
          return false;
        }

        if (!readiness.current()) {
          return false;
        }

        // The accepted write can retire displayed records before the next source update.
        // In between, rely on the selection's committed intent, membership and witnesses.
        if (phase === 'pending') {
          return true;
        }

        return displayed.every((row, index) => {
          const pin = pins[index];
          const observed = recordIn(row, latest.recordOf, connection, wanted);
          if (observed === undefined) {
            // currentRows already revalidated the committed row witness against this batch.
            return (
              phase === 'success' &&
              pin.witness !== undefined &&
              witnessFor(rowKeys[index]) === pin.witness
            );
          }

          if (observed === null) {
            return false;
          }

          const { record } = observed;
          if (
            observed.key !== pin.key ||
            observed.targetId !== pin.targetId ||
            record.reference.incarnation !== pin.incarnation ||
            observed.addressKey !== pin.addressKey
          ) {
            return false;
          }

          // An admitted write can change versions. Completion still needs the same selected identities.
          return (
            phase === 'success' ||
            (record === pin.record.deref() &&
              record.sourceRevision === pin.sourceRevision &&
              actionDisabledReason(
                descriptor.availability,
                {
                  pluginID: entry.id,
                  route: access,
                  reference: items[index].ref.target.reference,
                  record,
                  covered: observed.covered,
                },
                DEFERRED_TO_BATCH_CHECK,
              ) === undefined)
          );
        });
      };

      const watch = (notify: () => void) => {
        const stopBinding = lifecycle.watch(notify);
        const stopRows = watchRows(notify);
        const stopPlace = place.watch(notify);
        const stopPlugins = plugins.subscribe(notify);
        const stopReadiness = readiness.watch(notify);
        return () => {
          stopBinding();
          stopRows();
          stopPlace();
          stopPlugins();
          stopReadiness();
        };
      };

      void runner.runBulk(items, { current: () => sameSelection('admission'), watch }).then(
        (receipt) => {
          clearOnSuccess(activity, receipt.id, sameSelection, watch, () => {
            clear(new Set(rowKeys), undefined, { sameIntent: true });
          });
        },
        () => {
          /* The runner reports failures; retain selection without acknowledged success. */
        },
      );
    },
    [store, runner, entry, route, tabs, tabId, connections, plugins, notices, activity, lifecycle],
  );

  return useMemo(() => {
    const commands: Array<ListSelectionAction<TRow>> = [];
    for (const descriptor of descriptors) {
      const command = projectBulk(descriptor);
      if (command !== undefined) {
        commands.push({
          ...command,
          busy: waiting?.has(bulkPendingKey(entry.id, connectionOf, descriptor.id)) === true,
          onSelect(batch) {
            select(descriptor, batch);
          },
        });
      }
    }

    return commands.length === 0 ? undefined : commands;
  }, [descriptors, select, waiting, entry.id, connectionOf]);
}
