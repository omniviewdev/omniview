import type { MenuItem } from '@omniviewdev/kit';
import type { TypeActionTarget } from '@omniviewdev/runtime/ui/v2';
import { useCallback, useLayoutEffect, useMemo, useState, type ReactElement } from 'react';
import type { ListPageProps } from '../../page';
import type { ContextV1, ListPageDefinition, ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { useMaybeNotices } from '../../shell';
import { useActionHost } from './actions/context';
import { ACCESS_CHECKING } from './actions/availability';
import { joinRowMenu, projectRowMenu } from './actions/project/rowMenu';
import { pinActionReadiness } from './actions/readiness';
import { triggerAction } from './actions/run';
import { addressInActionType } from './actions/target';
import type { PluginSource } from './contributions';
import { placeNow, type PlaceHost } from './detailScope';
import { useGuardedHeader } from './pageFailures';
import { useListHeaderMenu, useRowMenu } from './pageMenus';
import type { PluginEntry } from './pluginStore';

type Props<TRow> = {
  readonly definition: ListPageDefinition<TRow>;
  readonly rows: readonly TRow[] | undefined;
  /** The rows the list vouches for after filtering. Absent during refresh or loss of read authority. */
  readonly visibleRows?: readonly TRow[] | undefined;
  readonly readIn?: string | undefined;
  readonly menuScope: string | undefined;
  readonly host: PlaceHost;
  readonly plugins: PluginSource;
  readonly context: ContextV1;
  readonly verifyFilter: (() => boolean) | undefined;
  /** The installed plugins, by which a contributor is named. */
  readonly entries: readonly PluginEntry[];
  readonly view: ListPageViewV1<TRow>;
  readonly children: (menus: Pick<ListPageProps<TRow>, 'extendMenu' | 'extendRowMenu' | 'tableData'> & { readonly commands: ListPageDefinition<TRow>['commands'] }) => ReactElement;
};

function rowEvidence<TRow>(
  resolve: ListPageViewV1<TRow>['record'],
  type: TypeActionTarget | undefined,
  row: TRow,
  connection: string,
) {
  try {
    const evidence = resolve?.(row);
    if (evidence?.route.connection !== connection || !evidence.record.reference.incarnation) {
      return undefined;
    }

    return type !== undefined && addressInActionType(evidence.record.reference.address, type) ? evidence : undefined;
  } catch {
    // A faulty page adapter supplies no action evidence. Its local menu still works.
    return undefined;
  }
}

/** The object a row is, as the list's own record of it says, in the connection the list is read in. */
function rowObject<TRow>(resolve: ListPageViewV1<TRow>['record'], row: TRow, connection: string | undefined) {
  try {
    const evidence = resolve?.(row);
    return evidence !== undefined && evidence.route.connection === connection ? evidence.record.reference : undefined;
  } catch {
    return undefined;
  }
}

/** Publish committed evidence to the open menu or invocation, not to the table. */
function createMenuBinding<T>() {
  let value: T | undefined;
  let revision = 0;
  let listeners: Set<() => void> | undefined;
  return {
    read: () => value,
    revision: () => revision,
    publish(next: T | undefined) {
      value = next;
      revision += 1;
      listeners?.forEach(notify => {
        notify();
      });
    },
    subscribe(notify: () => void) {
      const changes = listeners ??= new Set();
      changes.add(notify);
      return () => {
        changes.delete(notify);
      };
    },
  };
}

/**
 * Keep the list frame mounted while authorization changes. Menu hooks read window navigation here,
 * below the plugin's data hook. Outlets see no rows or header view while blocked.
 */
export function ListWithMenus<TRow>({ definition, rows, visibleRows, readIn, menuScope, host, plugins, context, verifyFilter, entries, view, children }: Props<TRow>) {
  const { entry, route, tabs, tabId, connections } = host;
  const actions = useActionHost();
  const { record: recordOf, typeTarget } = view;
  const readable = rows !== undefined;
  const actionReady = visibleRows !== undefined && recordOf !== undefined && typeTarget !== undefined;
  const scope = useMemo(() => readable ? { menuScope, entry, route, context } : undefined, [readable, menuScope, entry, route, context]);
  const actionScope = useMemo(() => actionReady && scope && actions && readIn !== undefined ? { scope, actions, connection: readIn } : undefined,
    [actionReady, scope, actions, readIn]);
  type Binding = {
    readonly scope: NonNullable<typeof scope>;
    readonly verifyFilter: Props<TRow>['verifyFilter'];
    readonly actionScope: typeof actionScope;
    readonly recordOf: typeof recordOf;
    readonly typeTarget: typeof typeTarget;
    readonly visibleRows: typeof visibleRows;
  };
  const [committed] = useState(createMenuBinding<Binding>);
  useLayoutEffect(() => {
    committed.publish(scope === undefined ? undefined : { scope, verifyFilter, actionScope, recordOf, typeTarget, visibleRows });
  }, [committed, scope, verifyFilter, actionScope, recordOf, typeTarget, visibleRows]);
  useLayoutEffect(() => () => {
    committed.publish(undefined);
  }, [committed]);

  // A toast can outlive its visit. Its Retry must stay bound to the scope that admitted it.
  const capture = useCallback(() => {
    if (scope === undefined || committed.read()?.scope !== scope) {
      return undefined;
    }

    const place = placeNow({ entry, route, tabs, tabId, connections }, true);
    return place === undefined ? undefined : () => {
      const latest = committed.read();
      return latest?.scope === scope && place.current() && tabs.getSnapshot().tabs[tabId]?.location === place.visit.location
        && plugins.getSnapshot().includes(entry) && latest.verifyFilter?.() !== false;
    };
  }, [committed, scope, entry, route, tabs, tabId, connections, plugins]);
  const commands = useGuardedHeader(readable ? definition.commands : undefined, entry.id, capture);
  const announcer = useMaybeNotices()?.announcer.polite;
  const objectOf = useCallback((row: TRow) => rowObject(recordOf, row, readIn), [recordOf, readIn]);
  const extendContributions = useRowMenu(host, entries, definition, rows, menuScope, recordOf && objectOf);
  const appendActions = useCallback<NonNullable<ListPageProps<TRow>['extendRowMenu']>>((row: TRow, own: readonly MenuItem[]) => {
    const menu = extendContributions?.(row, own) ?? own;
    const displayed = committed.read();
    if (actionScope === undefined || displayed?.actionScope !== actionScope || !displayed.visibleRows?.includes(row) ||
        displayed.verifyFilter?.() === false || !plugins.getSnapshot().includes(entry) || entry.generation === undefined) {
      return menu;
    }

    const { actions: { store, runner }, connection } = actionScope;
    const place = placeNow({ entry, route, tabs, tabId, connections }, false);
    if (place?.connection !== connection) {
      return menu;
    }

    const evidence = rowEvidence(displayed.recordOf, displayed.typeTarget, row, connection);
    if (evidence === undefined) {
      return menu;
    }

    const { key, addressKey, targetId, record } = evidence;
    const { reference, sourceRevision } = record;
    const target = { pluginID: entry.id, route: evidence.route, reference, record };
    const items = store.items(target);
    if (items.length === 0) {
      return menu;
    }

    const recordPin = new WeakRef(record);
    const incarnation = reference.incarnation;
    const openedAt = committed.revision();
    const readiness = pinActionReadiness(entry.id, evidence.route);
    const samePlace = () => place.current() && tabs.getSnapshot().tabs[tabId]?.location === place.visit.location &&
      plugins.getSnapshot().includes(entry) && readiness.current();

    const current = () => {
      const latest = committed.read();
      if (latest?.actionScope !== actionScope || !latest.visibleRows?.includes(row) || latest.verifyFilter?.() === false || !samePlace()) {
        return false;
      }

      const updated = rowEvidence(latest.recordOf, latest.typeTarget, row, connection);
      return updated?.key === key && updated.addressKey === addressKey && updated.targetId === targetId &&
        updated.record === recordPin.deref() && updated.record.sourceRevision === sourceRevision &&
        updated.record.reference.incarnation === incarnation;
    };

    const watch = (notify: () => void) => {
      const stopRows = committed.subscribe(notify);
      const stopPlace = place.watch(notify);
      const stopPlugins = plugins.subscribe(notify);
      const stopReadiness = readiness.watch(notify);
      return () => {
        stopRows();
        stopPlace();
        stopPlugins();
        stopReadiness();
      };
    };

    const project = (list: typeof items) => projectRowMenu(list, item => {
      triggerAction(runner, item, { current, watch });
    }, item => {
      triggerAction(runner, item, { current, watch, preview: true });
    });
    const first = project(items);
    if (first === undefined) {
      return menu;
    }

    let sections = first;
    const armed = items.some(({ descriptor }) => descriptor.availability?.provider !== undefined);

    const extension = 'subscribe' in menu ? menu : undefined;
    let existing = 'subscribe' in menu ? menu.items : menu;
    let shown = items;
    return {
      items: joinRowMenu(existing, sections),
      subscribe(update) {
        // Ask the provider once for the items of this opening that declare its access arm, and let the answer go when the menu closes.
        const stopAccess = store.requestAccess(target);
        const redraw = () => {
          // An answer from the provider changes why an item is disabled, and nothing else about the menu.
          const next = armed ? store.items(target) : undefined;
          if (next?.some((item, index) => item.disabledReason !== shown[index]?.disabledReason)) {
            const waited = shown.some(({ disabledReason }) => disabledReason === ACCESS_CHECKING);
            shown = next;
            sections = project(next) ?? sections;
            update(joinRowMenu(existing, sections));

            if (waited && !next.some(({ disabledReason }) => disabledReason === ACCESS_CHECKING)) {
              announcer?.announce('Access checked.');
            }
          }
        };

        // The items now wait for the answer, and the open menu says so.
        redraw();

        // Watch only this opening. Selecting it stops the popup watch before the runner takes over.
        const stopRow = watch(() => {
          if (!current()) {
            update(null);
          }
        });
        const stopCatalog = store.subscribe(() => {
          if (!store.current(items[0])) {
            update(null);
            return;
          }

          redraw();
        });
        const stopExtension = extension?.subscribe(next => {
          if (next !== null) {
            existing = next;
          }

          update(next === null ? null : joinRowMenu(next, sections));
        });
        if (!store.current(items[0]) || !samePlace() || (committed.revision() !== openedAt && !current())) {
          update(null);
        }

        return (selected) => {
          stopRow();
          stopCatalog();
          stopAccess();
          stopExtension?.(selected);
        };
      },
    };
  }, [committed, actionScope, extendContributions, entry, route, tabs, tabId, connections, plugins, announcer]);
  const extendMenu = useListHeaderMenu(host, entries, rows === undefined ? undefined : view, definition.title, menuScope);
  // A row's extension point is resolved at opening. Only extension-enabled tables carry the owner marker.
  const tableData = extendContributions === undefined ? undefined : { 'data-extension-slot': entry.id };
  return children({ commands, extendRowMenu: actionScope === undefined ? extendContributions : appendActions, extendMenu, tableData });
}
