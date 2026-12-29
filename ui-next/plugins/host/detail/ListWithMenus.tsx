import type { TypeActionTarget } from '@omniviewdev/runtime/ui/v2';
import {
  lazy,
  Suspense,
  useCallback,
  useContext,
  useLayoutEffect,
  useMemo,
  useState,
  useSyncExternalStore,
  type ReactElement,
} from 'react';
import { preloadDialogPart } from '../actions/dialogPart';
import type { ListPageProps } from '../../../page';
import type {
  ContextV1,
  ListPageDefinition,
  ListPageViewV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { copyToClipboard, useMaybeNotices } from '../../../shell';
import { useActionHost } from '../actions/context';
import { ACCESS_CHECKING, sameObject } from '../actions/availability';
import { actionButtons, joinRowMenu, projectRowMenu } from '../actions/project/rowMenu';
import { pinActionReadiness } from '../actions/readiness';
import { places, sameAction } from '../actions/places';
import { triggerAction, type Followed, type Typed } from '../actions/run';
import { addressInActionType } from '../actions/target';
import type { PluginSource } from '../../loader/pluginSource';
import { placeNow, unverified, type PlaceHost } from './detailScope';
import type { ExtensionBinding } from '../extensions/extensionAuthority';
import { ExtensionAuthorityContext } from '../extensions/extensionAuthorityContext';
import { offerButtons, READING_ID } from './offerButtons';
import { rowOutletOf, useRowOffers } from './rowOffers';
import { contributorName } from '../notices/notices';
import { pageButtons } from '../../../page/pageButtons';
import { useResourceOffers } from './DetailOutlets';
import { useGuardedHeader } from './pageFailures';
import { useListHeaderMenu, useMenuNotice, useRowMenu } from './pageMenus';
import type { PluginEntry } from '../../loader/pluginStore';
import type { DrawnRows } from '../../../page/drawnRows';
import type { RowExtension, RowPlacesProps } from './resourcePlaces';
import { addListener } from '../../../listen';

// Typed once for every row type: what the lazy module takes is generic in it.
const RowPlaces = lazy(async () =>
  import('./resourcePlaces').then((module) => ({ default: module.RowPlaces })),
) as <TRow>(props: RowPlacesProps<TRow>) => ReactElement | null;

type Props<TRow> = {
  readonly definition: ListPageDefinition<TRow>;
  readonly rows: readonly TRow[] | undefined;
  /** The rows on screen that may be out of date, while `rows` is absent. */
  readonly held?: readonly TRow[] | undefined;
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
  /** Which rows are on screen. */
  readonly drawn: DrawnRows<TRow>;
  readonly children: (
    menus: Pick<
      ListPageProps<TRow>,
      | 'extendMenu'
      | 'extendRowMenu'
      | 'offeredRowButtons'
      | 'onCopyValue'
      | 'opensRowsIn'
      | 'onRowMenuNotice'
      | 'rowIncarnation'
      | 'rowMenusWait'
      | 'tableData'
    > & { readonly commands: ListPageDefinition<TRow>['commands'] },
  ) => ReactElement;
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

    return type !== undefined && addressInActionType(evidence.record.reference.address, type)
      ? evidence
      : undefined;
  } catch {
    // A faulty page adapter supplies no action evidence. Its local menu still works.
    return undefined;
  }
}

/** Which object a row's record says it is of, where it says. Outside the component: the compiler leaves a component with such a `try` in it as it is. */
function incarnationOf<TRow>(
  resolve: ListPageViewV1<TRow>['record'],
  row: TRow,
): string | undefined {
  try {
    const incarnation = resolve?.(row)?.record.reference.incarnation;
    return incarnation === '' ? undefined : incarnation;
  } catch {
    // A faulty page adapter says nothing of its rows' objects.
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
      listeners?.forEach((notify) => {
        notify();
      });
    },
    subscribe(notify: () => void) {
      const changes = (listeners ??= new Set());
      return addListener(changes, notify);
    },
  };
}

const NOTHING_TO_HEAR = () => () => undefined;

/**
 * Keep the list frame mounted while authorization changes. Menu hooks read window navigation here,
 * below the plugin's data hook. Outlets see no rows or header view while blocked.
 */
export function ListWithMenus<TRow>({
  definition,
  rows: current,
  held,
  visibleRows: shownRows,
  readIn,
  menuScope,
  host,
  plugins,
  context,
  verifyFilter,
  entries,
  view,
  drawn,
  children,
}: Props<TRow>) {
  // What a row's menu is made of: the rows that may be acted on, else the rows kept that may be out of date, whose menus keep their items and where nothing is done. The header's commands are of the former alone.
  const rows = current ?? held;
  const visibleRows = shownRows ?? held;
  const { entry, route, tabs, tabId, connections } = host;
  // The list can be current again before the window has its word of the connection: the menus stay as they were until then, for until then they could not be made whole.
  const listOutOfDate = current === undefined && held !== undefined;
  const waits = useSyncExternalStore(
    connections?.subscribe ?? NOTHING_TO_HEAR,
    () => readIn !== undefined && unverified({ entry, route, connections }),
  );
  const [lapsed, setLapsed] = useState(false);
  const outOfDate = listOutOfDate || (lapsed && waits);
  if (outOfDate !== lapsed) {
    setLapsed(outOfDate);
  }

  const keptConnection = outOfDate ? readIn : undefined;
  const actions = useActionHost();
  const { record: recordOf, typeTarget: named, source } = view;
  // A list whose rows may be out of date names no type to act on. Its menus are of the type it last named, whose actions are held on to for them.
  const namedKey = named === undefined ? undefined : JSON.stringify(named);
  const [kept, keep] = useState<{
    readonly key: string;
    readonly target: NonNullable<typeof named>;
  }>();
  if (named !== undefined && namedKey !== kept?.key) {
    keep({ key: namedKey!, target: named });
  }

  const typeTarget = named ?? (outOfDate ? kept?.target : undefined);
  useLayoutEffect(
    () =>
      !actions || readIn === undefined || kept === undefined
        ? undefined
        : actions.store.retain({
            pluginID: entry.id,
            route: { connection: readIn },
            typeTarget: kept.target,
          }),
    [actions, readIn, kept, entry.id],
  );
  const complete = source.state.kind === 'ready' && source.complete && !source.refreshing;
  const readable = rows !== undefined;
  const actionReady =
    visibleRows !== undefined && recordOf !== undefined && typeTarget !== undefined;
  const scope = useMemo(
    () => (readable ? { menuScope, entry, route, context } : undefined),
    [readable, menuScope, entry, route, context],
  );
  const actionScope = useMemo(
    () =>
      actionReady && scope && actions && readIn !== undefined
        ? { scope, actions, connection: readIn }
        : undefined,
    [actionReady, scope, actions, readIn],
  );
  type Binding = {
    readonly scope: NonNullable<typeof scope>;
    readonly verifyFilter: Props<TRow>['verifyFilter'];
    readonly actionScope: typeof actionScope;
    readonly recordOf: typeof recordOf;
    readonly typeTarget: typeof typeTarget;
    readonly visibleRows: typeof visibleRows;
    readonly rows: typeof rows;
    /** Whether `rows` is all there is to list. */
    readonly complete: boolean;
    /** `rows` may be out of date: the menus are drawn of them, and nothing is done. */
    readonly outOfDate: boolean;
  };
  const [committed] = useState(createMenuBinding<Binding>);
  useLayoutEffect(() => {
    committed.publish(
      scope === undefined
        ? undefined
        : {
            scope,
            verifyFilter,
            actionScope,
            recordOf,
            typeTarget,
            visibleRows,
            rows,
            complete,
            outOfDate,
          },
    );
  }, [
    committed,
    scope,
    verifyFilter,
    actionScope,
    recordOf,
    typeTarget,
    visibleRows,
    rows,
    complete,
    outOfDate,
  ]);
  useLayoutEffect(
    () => () => {
      committed.publish(undefined);
    },
    [committed],
  );

  // A toast can outlive its visit. Its Retry must stay bound to the scope that admitted it.
  const capture = useCallback(() => {
    if (scope === undefined || committed.read()?.scope !== scope) {
      return undefined;
    }

    const place = placeNow({ entry, route, tabs, tabId, connections }, true);
    return place === undefined
      ? undefined
      : () => {
          const latest = committed.read();
          return (
            latest?.scope === scope &&
            place.current() &&
            tabs.getSnapshot().tabs[tabId]?.location === place.visit.location &&
            plugins.getSnapshot().includes(entry) &&
            latest.verifyFilter?.() !== false
          );
        };
  }, [committed, scope, entry, route, tabs, tabId, connections, plugins]);
  const commands = useGuardedHeader(
    current === undefined ? undefined : definition.commands,
    entry.id,
    capture,
  );
  const notices = useMaybeNotices();
  const announcer = notices?.announcer.polite;
  // A copy that worked is only said. One that did not, and a menu that closed under the person, are notices: they see why nothing happened.
  const rowIncarnation = useCallback((row: TRow) => incarnationOf(recordOf, row), [recordOf]);
  const copyValue = useCallback(
    (text: string) => {
      void copyToClipboard(text).then((copied) => {
        if (copied) {
          announcer?.announce('Copied to the clipboard.');
        } else {
          notices?.store.notify({
            severity: 'warning',
            title: 'Couldn\u2019t copy. The clipboard isn\u2019t available here.',
            initiator: 'user',
          });
        }
      });
    },
    [announcer, notices],
  );
  const rowMenuNotice = useMenuNotice();
  const owned = useRowMenu(host, entries, definition, rows, menuScope, recordOf, keptConnection);
  // The host's own points of a row's resource, where something is offered at them and the list vouches for its rows with a record.
  const wanted =
    useResourceOffers('host/resource-item') && recordOf !== undefined && readIn !== undefined;
  const [placed, setPlaced] = useState<RowExtension<TRow>>();
  const hosted = wanted ? placed : undefined;
  /** `pick` is handed how an action of the row is chosen, where its menu would offer any. */
  type Choose = (id: string, preview: boolean, typed?: Typed) => void;
  type RowItems = NonNullable<ListPageProps<TRow>['extendRowMenu']>;
  const appendActions = useCallback<
    (
      row: TRow,
      own: Parameters<RowItems>[1],
      pick?: (choose: Choose) => void,
    ) => ReturnType<RowItems>
  >(
    (row, own, pick) => {
      const menu = owned?.(row, own) ?? own;
      const displayed = committed.read();
      if (
        actionScope === undefined ||
        displayed?.actionScope !== actionScope ||
        !displayed.visibleRows?.includes(row) ||
        displayed.verifyFilter?.() === false ||
        !plugins.getSnapshot().includes(entry) ||
        entry.generation === undefined
      ) {
        return menu;
      }

      const {
        actions: { store, runner },
        connection,
      } = actionScope;
      const place = placeNow({ entry, route, tabs, tabId, connections }, false, keptConnection);
      if (place?.connection !== connection) {
        return menu;
      }

      const evidence = rowEvidence(displayed.recordOf, displayed.typeTarget, row, connection);
      if (evidence === undefined) {
        return menu;
      }

      const { key, addressKey, targetId } = evidence;
      const openedAt = committed.revision();
      const incarnation = evidence.record.reference.incarnation;
      const readiness = pinActionReadiness(entry.id, evidence.route);
      const samePlace = () =>
        place.current() &&
        tabs.getSnapshot().tabs[tabId]?.location === place.visit.location &&
        plugins.getSnapshot().includes(entry) &&
        readiness.current();

      const rowKey = definition.getRowKey(row);
      /** The row's object as the list has it now, whatever its version; nothing when it is gone or replaced, or when nothing may be done here. */
      const follow = () => {
        const latest = committed.read();
        if (
          latest?.actionScope !== actionScope ||
          latest.outOfDate ||
          latest.verifyFilter?.() === false ||
          !samePlace()
        ) {
          return undefined;
        }

        const now = latest.visibleRows?.includes(row)
          ? row
          : latest.visibleRows?.find((candidate) => definition.getRowKey(candidate) === rowKey);
        const found =
          now === undefined
            ? undefined
            : rowEvidence(latest.recordOf, latest.typeTarget, now, connection);
        return found?.key === key &&
          found.addressKey === addressKey &&
          found.targetId === targetId &&
          found.record.reference.incarnation === incarnation
          ? { row: now!, ...found }
          : undefined;
      };

      const actionTarget = (of: typeof evidence) => ({
        pluginID: entry.id,
        route: of.route,
        reference: of.record.reference,
        record: of.record,
        covered: of.covered,
      });
      let version = { record: evidence.record, sourceRevision: evidence.record.sourceRevision };
      let target = actionTarget(evidence);
      let items = store.items(target);
      if (items.length === 0) {
        return menu;
      }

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

      // A chosen action is of the object: its form and its call hold to the place, and follow the object through its versions and rows.
      const here = () => {
        const latest = committed.read();
        return (
          latest !== undefined &&
          latest.scope === scope &&
          !latest.outOfDate &&
          latest.verifyFilter?.() !== false &&
          samePlace()
        );
      };

      /** The action on the newest version the list's source has of the row's object, filtered out of sight or not. */
      const newestOf = (chosen: TRow, id: string) => (): Followed | undefined => {
        const latest = committed.read();
        if (
          latest === undefined ||
          latest.scope !== scope ||
          latest.outOfDate ||
          latest.rows === undefined ||
          latest.recordOf === undefined
        ) {
          return undefined;
        }

        const now = latest.rows.includes(chosen)
          ? chosen
          : latest.rows.find((candidate) => definition.getRowKey(candidate) === rowKey);
        if (now === undefined) {
          // An object made again under the same name may have a row key of its own.
          return latest.rows.some(
            (candidate) =>
              rowEvidence(latest.recordOf, latest.typeTarget, candidate, connection)?.addressKey ===
              addressKey,
          )
            ? 'replaced'
            : 'gone';
        }

        const found = rowEvidence(latest.recordOf, latest.typeTarget, now, connection);
        if (found === undefined) {
          return undefined;
        }

        if (found.addressKey !== addressKey || found.record.reference.incarnation !== incarnation) {
          return 'replaced';
        }

        const offered = store.items(actionTarget(found));
        const one = offered.find((item) => item.ref.action === id);
        // A newer version the provider has not answered of yet says nothing against the run: the host asks again as it runs.
        return one?.disabledReason === ACCESS_CHECKING
          ? undefined
          : (one ?? (offered.length === 0 ? undefined : 'withdrawn'));
      };

      // The provider's answer is asked for by the menu and kept by the run: let go with the menu, it would be asked again, the item off meanwhile, and the run would refuse it.
      const watchRun = (notify: () => void) => {
        let asked = follow() ?? evidence;
        let release = store.requestAccess(actionTarget(asked));
        const changed = () => {
          const now = follow();
          if (now !== undefined && now.record.sourceRevision !== asked.record.sourceRevision) {
            asked = now;
            const next = store.requestAccess(actionTarget(now));
            release();
            release = next;
          }

          notify();
        };

        const stopRow = watch(changed);
        const stopStore = store.subscribe(notify);
        return () => {
          stopRow();
          stopStore();
          release();
        };
      };

      const choose = (id: string, preview: boolean, typed?: Typed) => {
        const chosen = follow();
        const item =
          chosen &&
          store.items(actionTarget(chosen)).find(({ descriptor }) => descriptor.id === id);
        if (item !== undefined) {
          const stays = () =>
            tabs.getSnapshot().active === tabId &&
            tabs.getSnapshot().tabs[tabId]?.location === place.visit.location;
          triggerAction(runner, item, {
            current: here,
            follow: newestOf(chosen!.row, id),
            watch: watchRun,
            draft: typed,
            stays,
            ...(preview ? { preview } : {}),
          });
        }
      };

      pick?.(choose);

      const project = (list: typeof items) =>
        projectRowMenu(
          list,
          (item) => {
            choose(item.descriptor.id, false);
          },
          (item) => {
            choose(item.descriptor.id, true);
          },
        );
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
          let stopAccess = store.requestAccess(target);
          preloadDialogPart();
          const redraw = (hold = false) => {
            // An answer from the provider, or a newer version of the object, changes why an item is disabled and nothing else about the menu.
            const next = store.items(target);
            // What is shown of a newer version of the object stays (`hold`) while the provider is asked about it.
            const asking = (index: number) =>
              hold &&
              next[index]?.disabledReason === ACCESS_CHECKING &&
              shown[index] !== undefined &&
              shown[index].disabledReason !== ACCESS_CHECKING;
            if (
              next.length !== shown.length ||
              next.some(
                (item, index) =>
                  item.disabledReason !== shown[index]?.disabledReason && !asking(index),
              )
            ) {
              const waited = shown.some(({ disabledReason }) => disabledReason === ACCESS_CHECKING);
              shown = next;
              sections = project(next) ?? sections;
              update(joinRowMenu(existing, sections));

              if (
                waited &&
                !next.some(({ disabledReason }) => disabledReason === ACCESS_CHECKING)
              ) {
                announcer?.announce('Access checked.');
              }
            }
          };

          // The items now wait for the answer, and the open menu says so.
          if (armed) {
            redraw();
          }

          // The menu stays while the row is the same object. A newer version of it is what its items are now about.
          const check = () => {
            const now = follow();
            if (now === undefined) {
              update(null);
            } else if (
              now.record !== version.record ||
              now.record.sourceRevision !== version.sourceRevision
            ) {
              version = { record: now.record, sourceRevision: now.record.sourceRevision };
              target = actionTarget(now);
              items = store.items(target);
              const release = stopAccess;
              stopAccess = store.requestAccess(target);
              release();
              redraw(true);
            }
          };

          // Watch only this opening. Selecting it stops the popup watch before the runner takes over.
          const stopRow = watch(check);
          const stopCatalog = store.subscribe(() => {
            if (!store.current(items[0])) {
              update(null);
              return;
            }

            if (armed) {
              redraw(true);
            }
          });
          const stopExtension = extension?.subscribe((next) => {
            if (next !== null) {
              existing = next;
            }

            update(next === null ? null : joinRowMenu(next, sections));
          });
          if (!store.current(items[0])) {
            update(null);
          } else if (committed.revision() !== openedAt) {
            check();
          }

          return (selected) => {
            stopRow();
            stopCatalog();
            // What was chosen is read after this: its run takes its own hold on the answer first.
            if (selected) {
              queueMicrotask(stopAccess);
            } else {
              stopAccess();
            }

            stopExtension?.(selected);
          };
        },
      };
    },
    [
      committed,
      scope,
      actionScope,
      owned,
      definition,
      entry,
      route,
      tabs,
      tabId,
      connections,
      plugins,
      announcer,
      keptConnection,
    ],
  );
  // A form that lapsed is opened anew on the row of its object, by whichever list of it is on screen then: the list says so at each of its commits.
  useLayoutEffect(() =>
    places.stand((item) => {
      const latest = committed.read();
      const { reference } = item.ref.target;
      if (
        reference === undefined ||
        latest?.actionScope === undefined ||
        latest.outOfDate ||
        tabs.getSnapshot().active !== tabId
      ) {
        return undefined;
      }

      const {
        actions: { store },
        connection,
      } = latest.actionScope;
      if (
        item.ref.target.pluginID !== entry.id ||
        item.ref.target.route.connection !== connection
      ) {
        return undefined;
      }

      const of = (candidate: TRow) => {
        const found = rowEvidence(latest.recordOf, latest.typeTarget, candidate, connection);
        return found !== undefined && sameObject(found.record.reference, reference)
          ? found
          : undefined;
      };

      const row = latest.visibleRows?.find((candidate) => {
        const found = of(candidate);
        return (
          found !== undefined &&
          store
            .items({
              pluginID: entry.id,
              route: found.route,
              reference: found.record.reference,
              record: found.record,
              covered: found.covered,
            })
            .some((one) => sameAction(one, item))
        );
      });
      if (row === undefined) {
        // Only a list that holds all there is can say that an object is not there, and only of one that it would know again.
        return latest.complete &&
          reference.incarnation !== undefined &&
          latest.rows?.some((candidate) => of(candidate) !== undefined) === false
          ? 'gone'
          : undefined;
      }

      // The row's menu is built anew, as when it is opened, and the action is chosen in it.
      return () => {
        let choose: Choose | undefined;
        appendActions(row, [], (picked) => {
          choose = picked;
        });
        return (
          choose &&
          ((typed, preview) => {
            choose!(item.ref.action, preview, typed);
          })
        );
      };
    }),
  );
  // The items of the owner's point stand with the owner's own, then the actions, then the host's points', as in the page's menu.
  const listed = actionScope === undefined ? owned : appendActions;
  const extendRowMenu = useMemo<ListPageProps<TRow>['extendRowMenu']>(
    () =>
      hosted === undefined ? listed : (row, own) => hosted.extend(row, listed?.(row, own) ?? own),
    [hosted, listed],
  );
  const extendMenu = useListHeaderMenu(
    host,
    entries,
    current === undefined ? undefined : view,
    definition.title,
    menuScope,
  );
  // The backend actions a person can add as row buttons: those the page's catalogue of the type declares, once it has answered.
  const type = actionScope === undefined ? undefined : typeTarget?.type;
  const declared = useSyncExternalStore(actions?.store.subscribe ?? NOTHING_TO_HEAR, () =>
    type === undefined ? undefined : actions?.store.typeCatalog(entry.id, readIn!, type).declared,
  );
  // And the items other plugins offer to these rows. Which of the owner's points its rows have, only a row says: it is asked of the first one when the list of what can be added opens, which reads nothing (`listedAt`).
  const offers = useRowOffers(entry, wanted);
  const authority = useContext(ExtensionAuthorityContext);
  // The offers whose backend action destroys, as far as the catalogues have been read: a string, so that the list renders again only when that changes.
  const destroying = useSyncExternalStore(actions?.store.subscribe ?? NOTHING_TO_HEAR, () =>
    [...offers.own, ...offers.host]
      .filter((binding) => {
        const action = authority?.backendActionOf(binding);
        return (
          action !== undefined &&
          actions !== undefined &&
          [{ connection: '' }, { connection: readIn ?? '' }].some((route) =>
            actions.store
              .items({
                pluginID: action.pluginID,
                route,
                ...(route.connection ? { owner: entry.id } : {}),
              })
              .some(
                ({ descriptor }) =>
                  descriptor.id === action.id && descriptor.effect === 'destructive',
              ),
          )
        );
      })
      .map(({ offer }) => offer)
      .join(),
  );
  const offeredRowButtons = useMemo(() => {
    const listedAt = () => rowOutletOf(entry.id, definition, committed.read()?.rows?.[0])?.point;
    const own = [
      ...pageButtons(definition.rowActions),
      ...(declared ? actionButtons(declared) : []),
    ];
    const naming = {
      reserved: new Set(own.map(({ label }) => label)),
      pluginName: (plugin: string) => contributorName(plugins.getSnapshot(), authority, plugin),
      destroys: ({ offer }: ExtensionBinding) => destroying.split(',').includes(offer),
    };
    const all = [
      ...(declared ? actionButtons(declared) : []),
      ...offerButtons(offers.own, { ...naming, listedAt }),
      ...offerButtons(offers.host, { ...naming, waits: READING_ID }),
    ];
    return all.length === 0 ? undefined : all;
  }, [declared, offers, destroying, authority, plugins, entry.id, definition, committed]);
  // A row's extension point is resolved at opening. Only extension-enabled tables carry the owner marker.
  const tableData =
    owned === undefined && hosted === undefined
      ? undefined
      : {
          'data-extension-slot': [owned && entry.id, hosted && 'host/resource-item']
            .filter(Boolean)
            .join(' '),
        };
  return (
    <>
      {children({
        commands,
        extendRowMenu,
        offeredRowButtons,
        extendMenu,
        tableData,
        onCopyValue: copyValue,
        opensRowsIn: host.tabs.windows === undefined ? 'tab' : 'window',
        onRowMenuNotice: rowMenuNotice,
        rowIncarnation,
        rowMenusWait: outOfDate,
      })}
      {wanted ? (
        <Suspense fallback={null}>
          <RowPlaces
            host={host}
            entries={entries}
            definition={definition}
            rows={current}
            keptConnection={keptConnection}
            recordOf={recordOf}
            menuScope={menuScope}
            publish={setPlaced}
            drawn={drawn}
          />
        </Suspense>
      ) : null}
    </>
  );
}
