import type { MenuItem, MenuSource, PageHeaderProps } from '@omniviewdev/kit';
import { HOST_GENERATION, HOST_OWNER } from '@omniviewdev/runtime/internal/extensions-v2';
import type { ListPageDefinition } from '@omniviewdev/runtime/ui/pages/v1';
import { typeVisualKey, type HostRecord } from '@omniviewdev/runtime/ui/v2';
import {
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import type { ShownReading } from '../../../../packages/omniviewdev-runtime/src/resource/v2/shown';
import type { DetailLayoutBinding } from '../../../page/columnLayout';
import { ROWS_REST_MS, type DrawnRows } from '../../../page/drawnRows';
import type { OwnerDetailStrip } from '../../../page/DetailPage';
import { useMaybeNotices } from '../../../shell/notices/context';
import { useActionHost } from '../actions/context';
import type { ConnectionNames } from '../connections/connectionName';
import { DetailFocus } from './DetailFocus';
import { awayOf } from './serverAway';
import { UnlinkedPage, useHeaderMenu, useResourceOffers, type Hosted } from './DetailOutlets';
import { cardMark, DetailFact } from './DetailScalar';
import { joinRowMenu } from '../actions/project/rowMenu';
import { READING_ID } from './offerButtons';
import { needOf, resourceFacts } from './resourceFacts';
import { bindingLabel, detailTabPoint, useDetailPoints } from './detailPlacements';
import { useShown } from './useShown';
import {
  detailIdentityOf,
  detailResourceParams,
  heldOf,
  namedBy,
  placeNow,
  useScopeAt,
  type DetailScope,
  type Named,
  type PlaceHost,
} from './detailScope';
import type { ExtensionAuthority } from '../extensions/extensionAuthority';
import { ExtensionAuthorityContext } from '../extensions/extensionAuthorityContext';
import { pluginOf } from '../extensions/extensionDeclarations';
import {
  contributedMenu,
  rowActs,
  sidebarActs,
  supersedeOthers,
  type Contributed,
  type LinkedObject,
} from '../extensions/extensionMenu';
import { ExtensionMenuNavigationContext } from '../extensions/extensionMenuNavigation';
import LinkedFollower from '../extensions/LinkedFollower';
import { besides, contributorName, contributorSignature } from '../notices/notices';
import { targetOf } from './pageMenus';
import type { PluginEntry } from '../../loader/pluginStore';
import type { RelationshipsSource } from '../relationships/port';
import { answered, failuresOf } from '../extensions/servedNeeds';
import type { Graphs } from '../relationships/graphHost';
import { ViewStays } from '../extensions/ViewStays';
import { useDetailLayout } from '../../../page/columnLayout';
import {
  ResourcePanels,
  type PanelsHeld,
  type PanelVisit,
  type ResourcePanelsProps,
} from './ResourcePanels';

// The host's own points of a resource: a tab and menu items that a plugin puts on any resource, on the pages and rows of other plugins. A page states which resource it shows with its record, and nothing else
// is taken from it: what a contributor is told (`resourceFacts`) is the host's own reading of the object at that key, in the page's connection (`askShown`). Loaded only where something is offered at these points.

const readingOf = (authority: ExtensionAuthority, need: string | undefined) =>
  need === undefined ? undefined : authority.asking()[7].get(need);

const SEPARATOR: MenuItem = { id: 'extension:host:separator', kind: 'separator' };
/** The separator before what is still to come when a menu opens (`upwardOf`). */
const BEFORE_LATER: MenuItem = { ...SEPARATOR };
/** How long a row's menu says that it reads. Nothing else ends that read: neither the call to the host nor the host has a limit of its own for it. */
const READING_LIMIT_MS = 1_000;
/** The most rows of one list that are asked about: the host keeps 256 asks of a window, for every list on screen. */
const READ_ROWS = 100;
/** What a row's menu has in place of the host's items while the host has not answered of the row. */
const READING: readonly MenuItem[] = [
  { id: READING_ID, kind: 'action', label: 'Reading…', disabled: true, onSelect: () => undefined },
];
/** What it has where the read failed: not known is not none. */
const UNREAD: readonly MenuItem[] = [
  {
    id: READING_ID,
    kind: 'action',
    label: 'Could not be read',
    disabled: true,
    onSelect: () => undefined,
  },
];
type Menu = readonly MenuItem[] | MenuSource;
const itemsOf = (menu: Menu): readonly MenuItem[] => ('subscribe' in menu ? menu.items : menu);

/** The items as a menu that opened upward has them: what stands after `BEFORE_LATER` goes above what was there, which so does not move. */
function upwardOf(items: readonly MenuItem[]): readonly MenuItem[] {
  const at = items.indexOf(BEFORE_LATER);
  return at < 0 ? items : [...items.slice(at + 1), BEFORE_LATER, ...items.slice(0, at)];
}

const isDestructive = (item: MenuItem): boolean =>
  'destructive' in item && item.destructive === true;
/** The second's items after the first's, `between` them where both have some. */
const appended =
  (between: readonly MenuItem[]) => (a: readonly MenuItem[], b: readonly MenuItem[]) =>
    a.length && b.length ? [...a, ...between, ...b] : a.length ? a : b;

/**
 * While the host is asked (`READING`), what destroys is held back and comes with what the answer adds, which stands before it: so a destructive item is never pressable at a place it then leaves, and it stands where it stood at every other opening.
 */
function whileRead(a: readonly MenuItem[], b: readonly MenuItem[]): readonly MenuItem[] {
  if (!b.includes(READING[0])) {
    return beforeDestructive(a, b);
  }

  const kept = a.filter((item) => !isDestructive(item));
  return appended([BEFORE_LATER])(
    kept.slice(0, kept.findLastIndex((item) => item.kind !== 'separator') + 1),
    b,
  );
}

/** The second's items among the first's, before its destructive group, which stays last. No separator where the first's other items end with a contributor's. */
function beforeDestructive(a: readonly MenuItem[], b: readonly MenuItem[]): readonly MenuItem[] {
  if (b.length === 0) {
    return a;
  }

  const last = a.findLast((item) => item.kind !== 'separator' && !isDestructive(item));
  return joinRowMenu(
    a,
    { regular: b.filter((item) => !isDestructive(item)), destructive: b.filter(isDestructive) },
    last?.id.startsWith('extension:') ? undefined : SEPARATOR,
  );
}

/** Two menus as one, their items put together by `both`. It is dismissed when either is. */
function joined(
  first: Menu,
  second: Menu,
  both: (a: readonly MenuItem[], b: readonly MenuItem[]) => readonly MenuItem[],
): Menu {
  const items = both(itemsOf(first), itemsOf(second));
  if (!('subscribe' in first) && !('subscribe' in second)) {
    return items;
  }

  return {
    items,
    subscribe: (update) => {
      let a: readonly MenuItem[] | null = itemsOf(first);
      let b: readonly MenuItem[] | null = itemsOf(second);
      const tell = () => {
        update(a && b && both(a, b));
      };

      const stops = [
        'subscribe' in first
          ? first.subscribe((next) => {
              a = next;
              tell();
            })
          : undefined,
        'subscribe' in second
          ? second.subscribe((next) => {
              b = next;
              tell();
            })
          : undefined,
      ];
      return (selected) => {
        for (const stop of stops) {
          stop?.(selected);
        }
      };
    },
  };
}

/**
 * What the page's record names (`at`, what it answers as `recordShown` writes it), and what it named last while it has nothing current to say: a record answers nothing while the page takes in a change of its object, and a page leaves it out while it reads again. Neither is a no. `answers` is false where the page says
 * there is nothing of the object to read (refused, gone), and a record that names another connection or no incarnation is an answer too. What the host holds of the object decides everything else.
 */
function useNamed(
  at: string | undefined,
  recorded: boolean,
  route: PlaceHost['route'],
  answers: boolean,
): Named | undefined {
  const given = at === undefined ? undefined : ((JSON.parse(at) as Named | null) ?? undefined);
  const silent = answers && (!recorded || at === undefined);
  const [last, setLast] = useState<{ readonly route: PlaceHost['route']; readonly named: Named }>();
  if (given !== undefined) {
    if (
      last?.route !== route ||
      last.named.key !== given.key ||
      last.named.incarnation !== given.incarnation ||
      last.named.connection !== given.connection
    ) {
      setLast({ route, named: given });
    }
  } else if (last !== undefined && !silent) {
    setLast(undefined);
  }

  return given ?? (silent && last?.route === route ? last.named : undefined);
}

export type DetailPlacesProps = {
  readonly host: PlaceHost;
  readonly entries: readonly PluginEntry[];
  /** What the page's record answers in this draw of the page (`useRecordShown`), and whether the page gives a record at all. */
  readonly at: string | undefined;
  readonly recorded: boolean;
  /** Whether the page's source still shows its object or reads it: it has not said that there is nothing to read. */
  readonly answers: boolean;
  readonly layout: DetailLayoutBinding | undefined;
  readonly relationships?: RelationshipsSource | undefined;
  readonly names?: ConnectionNames | undefined;
  readonly publish: (hosted: Hosted) => void;
};

type CardsProps = {
  readonly scope: DetailScope;
  readonly context: unknown;
  readonly entries: readonly PluginEntry[];
  readonly strip: Pick<OwnerDetailStrip, 'id' | 'selected' | 'refreshes'>;
};

/** The page of a connection names no parameter and has no card of others: its panels alone. */
const CONNECTION_PARAMS: Readonly<Record<string, string>> = Object.freeze({});
const NO_CARDS: readonly never[] = Object.freeze([]);
const CONNECTION_POINTS = ['host/connection-panel'] as const;

/**
 * The cards and panels of other plugins in the Overview of a resource, each with the name of its plugin: the cards in the order the authority gives them (the host's, and one that comes to apply later after those on screen), each plugin's panels
 * in its card. Once a panel was offered its heading's place stays, so that the heading of a plugin that is turned off stands until the page is left.
 */
function ResourceBlocks(props: ResourcePanelsProps & { readonly settled: boolean }) {
  const { scope, context, entries, strip } = props;
  const requests = useMemo(
    () => [{ surface: 'resource-section' as const, point: 'host/resource-section', context }],
    [context],
  );
  const { displayed } = useDetailPoints(scope, requests);
  const point = displayed[0];
  const offered = useResourceOffers('host/resource-panel');
  const [seen, setSeen] = useState(offered);
  if (offered && !seen) {
    setSeen(true);
  }

  const cards =
    point?.bindings.map((row) => {
      const plugin = pluginOf(row.offer);
      const key = `${point.placement.generation}/${row.generation}`;
      const label = bindingLabel(row, point.bindings);
      const by = contributorSignature(entries, scope.authority, plugin);
      return {
        plugin,
        offer: row.offer,
        key: `card:${key}`,
        title: label,
        meta: besides(label, by),
        mark: cardMark(scope, row),
        draw: (within?: 'line' | 'padded') => (
          <DetailFact
            key={key}
            scope={scope}
            placement={point.placement}
            binding={row}
            label={label}
            by={by}
            refreshes={strip.refreshes}
            within={within}
          />
        ),
      };
    }) ?? [];
  return (
    <DetailFocus id={strip.id} selected={strip.selected}>
      <ViewStays authority={scope.authority}>
        <ResourcePanels {...props} offered={seen} cards={cards} />
      </ViewStays>
    </DetailFocus>
  );
}

/** The host's points of an object's page: its tabs, its cards, its panels and the items of the header's menu, published to the page's strip and header. */
export function DetailPlaces({
  host,
  entries,
  at,
  recorded,
  answers,
  layout,
  relationships,
  names,
  publish,
}: DetailPlacesProps) {
  const seen = useShown();
  const authority = useContext(ExtensionAuthorityContext)!;
  const { entry, route, tabId } = host;
  const identity = useMemo(
    () => detailIdentityOf(entry.contribution.pages, route.contribution, route.params),
    [entry.contribution.pages, route],
  );
  const params = useMemo(
    () => (identity ? detailResourceParams(identity, route.params) : undefined),
    [identity, route.params],
  );
  const named = useNamed(at, recorded, route, answers);
  const { scope: placed, pending: looking } = useScopeAt(
    host,
    named && params ? { scopeKey: named.incarnation, params, identity, layout } : undefined,
    true,
  );
  // Asked while the page stands, in a window that is hidden too, and the record is of the connection it is read in.
  const need =
    placed && named?.connection === placed.connection
      ? needOf(entry.id, placed.connection, named.key)
      : undefined;
  useEffect(() => (need === undefined ? undefined : authority.want(need)), [authority, need]);
  const subscribe = useMemo(
    () => (notify: () => void) => authority.subscribeSlots(notify),
    [authority],
  );
  const reading = useSyncExternalStore(subscribe, () => readingOf(authority, need));
  // Published with the point, which the page takes a draw after it is placed.
  const revision = useSyncExternalStore(
    useCallback((notify: () => void) => authority.subscribeCatalogue(notify), [authority]),
    () => authority.revision(),
  );
  // Read as the reading is: what it says changes while what it is asked with stays the same.
  const tested = useSyncExternalStore(
    subscribe,
    () => need !== undefined && answered(authority, need),
  );
  const matches = reading?.reference.incarnation === named?.incarnation;
  // The same object for as long as the host says the same, so that what stands at the page does not end with each answer.
  const answer = reading && matches ? JSON.stringify(reading) : undefined;
  const shown = useMemo(
    () => (answer === undefined ? undefined : (JSON.parse(answer) as ShownReading)),
    [answer],
  );
  // Kept apart from what is read of the object: newer facts are placed in the same scope, and an open menu stays.
  const pointScope = useMemo<DetailScope | undefined>(() => {
    if (need === undefined || !placed) {
      return undefined;
    }

    const [plugin, , key] = JSON.parse(need) as [string, string, string];
    return { ...placed, owner: HOST_OWNER, generation: HOST_GENERATION, resource: { plugin, key } };
  }, [need, placed]);
  const made = useMemo(() => {
    if (need === undefined || !pointScope || !shown) {
      return undefined;
    }

    const [plugin, connection, key] = JSON.parse(need) as [string, string, string];
    const facts = resourceFacts(plugin, connection, key, shown);
    const scope = pointScope;
    const subject = { plugin, connection, reference: shown.reference };
    const object: LinkedObject = {
      plugin,
      connection,
      reference: () => shown.reference,
      tab: tabId,
    };
    return {
      scope,
      facts,
      subject,
      object,
      tab: { tabOutlet: { point: 'resource-tab', context: facts } },
      menu: { point: 'resource-item', context: facts },
      about: facts.name ?? facts.id,
    };
  }, [need, pointScope, shown, tabId]);
  const scope = made?.scope;
  const requests = useMemo(() => detailTabPoint(scope, made?.tab), [scope, made]);
  const { displayed, snapshot } = useDetailPoints(scope, requests);
  const header = useHeaderMenu(
    scope,
    made?.menu,
    entries,
    made?.about ?? '',
    undefined,
    made?.object,
  );
  const subjectText = useMemo(() => made && JSON.stringify(made.subject), [made]);
  const object = made?.scope.extensionScopeKey;
  // Another object, another memory: nothing of the last one is drawn for the next.
  const visit = usePanelVisit(object);
  // Of one object: nothing of the last one is drawn for the next.
  const cards = useMemo(
    () =>
      made && subjectText !== undefined
        ? (strip: CardsProps['strip'], graphOf: Graphs['page']) => (
            <ResourceBlocks
              key={made.scope.extensionScopeKey}
              visit={visit}
              scope={made.scope}
              context={made.facts}
              subject={subjectText}
              layout={layout}
              entries={entries}
              strip={strip}
              graphOf={graphOf}
              settled={tested}
            />
          )
        : undefined,
    [made, subjectText, layout, entries, visit, tested],
  );
  const panels = usePanelsMenu(authority, layout, visit, 'host/resource-panel');
  const latest = useRef(header);
  useLayoutEffect(() => {
    latest.current = header;
  });
  const present = header?.present;
  const menu = useMemo(
    () =>
      present === undefined && !panels
        ? undefined
        : (owner: PageHeaderProps['extendMenu']): PageHeaderProps['extendMenu'] => ({
            present: present === true || panels !== undefined || owner?.present === true,
            'data-extension-slot': [owner?.['data-extension-slot'], 'host/resource-item']
              .filter(Boolean)
              .join(' '),
            items: (own) => {
              const theirs = owner?.items(own) ?? [];
              const contributed = joined(
                theirs,
                latest.current?.items([...own, ...itemsOf(theirs)]) ?? [],
                appended([]),
              );
              return panels ? joined(contributed, panels(), appended([SEPARATOR])) : contributed;
            },
          }),
    [present, panels],
  );
  // Awaited while the page has no record yet or its connection is looked up, and until the host has said what it holds of the record's object and each test asked with it has an answer.
  const pending =
    at === undefined ||
    (need === undefined
      ? named !== undefined && looking
      : reading === undefined || (reading !== null && !matches) || !tested);
  const point = displayed[0];
  useLayoutEffect(() => {
    // A point just placed is shown by the next render: the page is not told it is settled between the two.
    if (snapshot() === displayed) {
      // No scope for a window that is hidden is no answer: the strip waits for the one of the window that is seen.
      publish({
        scope,
        point,
        subject: subjectText,
        pending: pending || (!seen && !scope),
        at,
        revision,
        menu,
        cards,
      });
    }
  }, [
    publish,
    scope,
    point,
    subjectText,
    pending,
    seen,
    at,
    revision,
    menu,
    cards,
    snapshot,
    displayed,
  ]);
  if (!made) {
    return null;
  }

  return relationships && names ? (
    <LinkedFollower
      authority={authority}
      visit={made.scope.visit}
      page={{ subject: made.subject, menu: made.object, relationships, names }}
    />
  ) : (
    <UnlinkedPage authority={authority} visit={made.scope.visit} />
  );
}

/** What the panels of one visit hold, for one object or one connection: another `of`, another memory. */
function usePanelVisit(of: string | undefined): PanelVisit {
  return useMemo((): PanelVisit => {
    let held: PanelsHeld = { kept: [], open: [] };
    let crowded = '';
    const told = new Set<() => void>();
    return {
      held: () => held,
      hold: (next) => {
        held = next;
      },
      crowded: () => crowded,
      crowd: (offers) => {
        if (offers !== crowded) {
          crowded = offers;
          told.forEach((notify) => {
            notify();
          });
        }
      },
      subscribe: (notify) => {
        told.add(notify);
        return () => {
          told.delete(notify);
        };
      },
    };
  }, [of]); // oxlint-disable-line react/exhaustive-deps
}

type ConnectionPlacesProps = {
  readonly host: PlaceHost;
  readonly entries: readonly PluginEntry[];
  readonly layout: DetailLayoutBinding | undefined;
  readonly publish: (hosted: Hosted) => void;
};

/**
 * The host's points of the page of a connection: its panels, and `Panels` in the page's menu. The page names no object, so a panel is told the connection alone, and its lent reads are of types in that connection. Nothing is placed before the
 * connection is verified as connected, and nothing is started for one that is not.
 */
export function ConnectionPlaces({ host, entries, layout, publish }: ConnectionPlacesProps) {
  const authority = useContext(ExtensionAuthorityContext)!;
  const { entry, route } = host;
  // The panels stay while their connection is silent, as those of an object's page do: they go with a connection that the window has no more.
  const { scope: placed, pending } = useScopeAt(
    host,
    { scopeKey: route.contribution, params: CONNECTION_PARAMS, identity: undefined, layout },
    true,
  );
  const made = useMemo(() => {
    if (!placed) {
      return undefined;
    }

    const scope: DetailScope = { ...placed, owner: HOST_OWNER, generation: HOST_GENERATION };
    return {
      scope,
      facts: { plugin: entry.id, connection: scope.connection },
      subject: JSON.stringify({ plugin: entry.id, connection: scope.connection }),
    };
  }, [placed, entry.id]);
  const visit = usePanelVisit(made?.scope.extensionScopeKey);
  const panels = usePanelsMenu(authority, layout, visit, 'host/connection-panel');
  const cards = useMemo(
    () =>
      made &&
      ((strip: CardsProps['strip'], graphOf: Graphs['page']) => (
        <ResourcePanels
          key={made.scope.extensionScopeKey}
          point="host/connection-panel"
          visit={visit}
          scope={made.scope}
          context={made.facts}
          subject={made.subject}
          layout={layout}
          entries={entries}
          strip={strip}
          graphOf={graphOf}
          offered
          cards={NO_CARDS}
          settled
        />
      )),
    [made, layout, entries, visit],
  );
  const menu = useMemo(
    () =>
      panels &&
      ((owner: PageHeaderProps['extendMenu']): PageHeaderProps['extendMenu'] => ({
        present: true,
        'data-extension-slot': owner?.['data-extension-slot'],
        items: (own) => joined(owner?.items(own) ?? [], panels(), appended([SEPARATOR])),
      })),
    [panels],
  );
  useLayoutEffect(() => {
    publish({
      scope: made?.scope,
      point: undefined,
      subject: made?.subject,
      pending,
      menu,
      cards,
      cardPoints: CONNECTION_POINTS,
    });
  }, [publish, made, pending, menu, cards]);
  return null;
}

/**
 * `Panels` in the page's own menu, which is there while a panel is not on the page: one the person hid for this type of resource comes back from it, and one that the limit left out is named with the reason. What it offers is made when the menu is
 * opened, so a plugin that is gone is not named.
 */
/** The menu of the panel that came back, or of its plugin's frame, has the focus: what opened `Panels` can be gone with the last panel that was away. */
function focusRestored(offer: string): void {
  setTimeout(() => {
    const at = (button: string) =>
      document.querySelector<HTMLElement>(`[data-panel-more="${CSS.escape(button)}"]`);
    (at(`panel:${offer}`) ?? at(`plugin:${pluginOf(offer)}`))?.focus();
  }, 0);
}

function usePanelsMenu(
  authority: ExtensionAuthority,
  layout: DetailLayoutBinding | undefined,
  visit: PanelVisit,
  point: 'host/resource-panel' | 'host/connection-panel',
): (() => readonly MenuItem[]) | undefined {
  const { arrangement, onArrangementChange } = useDetailLayout(layout);
  const hidden = arrangement.panels.filter((item) => item.hidden);
  const some = useSyncExternalStore(
    useMemo(
      () => (notify: () => void) => {
        const stops = [authority.subscribePoint(point, notify), visit.subscribe(notify)];
        return () => {
          stops.forEach((stop) => {
            stop();
          });
        };
      },
      [authority, visit, point],
    ),
    () =>
      visit.crowded() !== '' ||
      hidden.some((item) => authority.point(point).some((binding) => binding.offer === item.id)),
  );
  const latest = useRef({ arrangement, onArrangementChange });
  useLayoutEffect(() => {
    latest.current = { arrangement, onArrangementChange };
  });
  return useMemo(
    () =>
      some
        ? (): readonly MenuItem[] => {
            const { arrangement: now, onArrangementChange: write } = latest.current;
            const bindings = authority.point(point);
            const items = now.panels
              .filter((item) => item.hidden)
              .flatMap((item): MenuItem[] => {
                const binding = bindings.find((candidate) => candidate.offer === item.id);
                return binding && write
                  ? [
                      {
                        kind: 'action',
                        id: `extension:host:panel:${item.id}`,
                        label: bindingLabel(binding, bindings),
                        onSelect: () => {
                          write({
                            tabs: now.tabs,
                            sections: now.sections,
                            panels: now.panels.map((other) =>
                              other.id === item.id
                                ? { id: other.id, ...(other.open ? { open: true } : {}) }
                                : other,
                            ),
                          });
                          focusRestored(item.id);
                        },
                      },
                    ]
                  : [];
              });
            const crowded = new Set(visit.crowded().split('\n'));
            for (const binding of bindings.filter((candidate) => crowded.has(candidate.offer))) {
              items.push({
                kind: 'action',
                id: `extension:host:panel:${binding.offer}`,
                label: bindingLabel(binding, bindings),
                disabled: 'No room on this page. Hide a panel to show this one.',
                onSelect: () => undefined,
              });
            }

            return items.length === 0
              ? []
              : [{ kind: 'submenu', id: 'extension:host:panels', label: 'Panels', items }];
          }
        : undefined,
    [authority, some, visit, point],
  );
}

/** What a list's row menu takes in of the host's points: `menu` is the row's menu so far, which their items go after. */
export type RowExtension<TRow> = { readonly extend: (row: TRow, menu: Menu) => Menu };

export type RowPlacesProps<TRow> = {
  readonly host: PlaceHost;
  readonly entries: readonly PluginEntry[];
  readonly definition: Pick<ListPageDefinition<TRow>, 'getRowKey' | 'rowDetail'>;
  readonly rows: readonly TRow[] | undefined;
  /** The connection of rows that may be out of date (else absent): their menus are made with it, and an open one stays until the rows are current again. */
  readonly keptConnection: string | undefined;
  readonly recordOf: (row: TRow) => HostRecord | undefined;
  readonly menuScope: string | undefined;
  readonly publish: (extension: RowExtension<TRow>) => void;
  /** Which rows are on screen. */
  readonly drawn: DrawnRows<TRow>;
};

/**
 * The items of an opening that is made before the host has answered: the one row that says so, and then what `make` answers, in the same menu, once `answered` does. With nothing to add the row goes, and a menu that had nothing else (`alone`) goes with it,
 * unless the read failed (`failed`), which the row says. It goes too when the host has not answered in `READING_LIMIT_MS`: what it says later is not taken into this menu.
 */
function awaited(
  authority: ExtensionAuthority,
  alone: boolean,
  answered: () => boolean,
  make: () => Contributed | undefined,
  failed: () => boolean,
): Contributed {
  let made: Contributed | undefined;
  let ended = false;
  let update: ((items: readonly MenuItem[] | null) => void) | undefined;
  let stop: (() => void) | undefined;
  let limit: ReturnType<typeof setTimeout> | undefined;
  const settle = () => {
    clearTimeout(limit);
    stop?.();
    stop = undefined;
  };

  const end = () => {
    ended = true;
    settle();
  };

  const retire = () => {
    if (made) {
      made.retire();
    } else if (!ended) {
      end();
      update?.(null);
    }
  };

  return {
    items: READING,
    retire,
    supersede: () => {
      if (made) {
        made.supersede();
      } else {
        retire();
      }
    },
    live: () => made?.live() ?? !ended,
    // The facts of these items are the host's, which reads them itself.
    replace: () => undefined,
    subscribe(notify) {
      if (ended) {
        notify(null);
        return () => undefined;
      }

      update = notify;
      let close: ((selected?: string) => void) | undefined;
      const nothing = () => {
        end();
        notify(alone ? null : []);
      };

      const fill = () => {
        if (ended || made !== undefined) {
          return;
        }

        if (!answered()) {
          // The read asked for failed, and what is held of the row does not answer.
          if (failed()) {
            end();
            notify(UNREAD);
          }

          return;
        }

        settle();
        made = make();
        if (!made) {
          if (failed()) {
            end();
            notify(UNREAD);
          } else {
            nothing();
          }

          return;
        }

        notify(made.items);
        close = made.subscribe(notify);
      };

      limit = setTimeout(nothing, READING_LIMIT_MS);
      stop = authority.subscribeSlots(fill);
      fill();
      return (selected) => {
        update = undefined;
        if (close) {
          close(selected);
        } else {
          retire();
        }
      };
    },
  };
}

/** `answered`: the items of the opening are what the host holds of the row, so that they go when it holds that no more. */
type RowOpening = {
  readonly menu: Contributed;
  readonly need: string;
  readonly incarnation: string;
  readonly key: string;
  readonly release: () => void;
  readonly answered: () => boolean;
  shown: boolean;
};

/**
 * The host's points of a list's rows. The host is asked about the rows the table draws, where something offered at a row's menu could hold for their type, so that a press on any of them finds its items. A menu that opens before the answer has one row that says so,
 * and takes the items in when the answer comes. The rows are the ones the table says it draws (`page/drawnRows.ts`).
 */
export function RowPlaces<TRow>({
  host,
  entries,
  definition,
  rows,
  keptConnection,
  recordOf,
  menuScope,
  publish,
  drawn,
}: RowPlacesProps<TRow>) {
  const authority = useContext(ExtensionAuthorityContext)!;
  const navigation = useContext(ExtensionMenuNavigationContext);
  const notices = useMaybeNotices();
  const actions = useActionHost();
  const { entry, route, tabs, tabId, connections } = host;
  const latest = useRef({ rows, recordOf, navigation, entries, keptConnection });
  useLayoutEffect(() => {
    latest.current = { rows, recordOf, navigation, entries, keptConnection };
  });
  const [openings] = useState(() => new Set<RowOpening>());
  const extension = useMemo(() => {
    const { getRowKey } = definition;
    /** What is asked about for a row of this list in the connection it is read in: nothing for a row whose record names no object of it. */
    const rowNeed = (row: TRow) => {
      const place = placeNow(
        { entry, route, tabs, tabId, connections },
        false,
        latest.current.keptConnection,
      );
      let resourceType: string | undefined;
      const named = namedBy(() => {
        const record = latest.current.recordOf(row);
        const address = record?.record.reference.address;
        resourceType = address && typeVisualKey(address.provider, address.type);
        return record;
      });
      return place?.connection !== undefined && named?.connection === place.connection
        ? {
            place,
            connection: place.connection,
            named,
            resourceType,
            need: needOf(entry.id, place.connection, named.key),
          }
        : undefined;
    };

    /** Whether anything offered could hold for a row of this type: where nothing could, its menu is the page's own at once and nothing is asked. */
    const mayOffer = ({
      connection,
      resourceType,
    }: {
      readonly connection: string;
      readonly resourceType: string | undefined;
    }) =>
      authority.mayHold('host/resource-item', {
        owner: HOST_OWNER,
        connection,
        context: { plugin: entry.id, connection, resourceType },
      });

    /** What is asked about for the drawn rows: nothing for a row that nothing offered could hold for. */
    const needsOf = (rows: readonly TRow[]): Set<string> => {
      const needs = new Set<string>();
      const offered = new Map<string | undefined, boolean>();
      for (const row of rows) {
        if (needs.size === READ_ROWS) {
          break;
        }

        const at = rowNeed(row);
        if (!at) {
          continue;
        }

        let may = offered.get(at.resourceType);
        if (may === undefined) {
          may = mayOffer(at);
          offered.set(at.resourceType, may);
        }

        if (may) {
          needs.add(at.need);
        }
      }

      return needs;
    };

    const sweep = (every: boolean) => {
      for (const open of openings) {
        if (every || !open.shown || !open.menu.live()) {
          open.menu.retire();
          open.release();
          openings.delete(open);
        }
      }
    };

    const extend = (row: TRow, menu: Menu): Menu => {
      sweep(false);
      const at = rowNeed(row);
      if (!at || !notices || entry.generation === undefined || !mayOffer(at)) {
        return menu;
      }

      const { place, connection, named, need } = at;
      const key = getRowKey(row);
      // A row whose read failed is read again now that a person looks: what stands until then is not an answer.
      const failed = failuresOf(authority, need);
      const known = () =>
        readingOf(authority, need) !== undefined &&
        answered(authority, need) &&
        (failed === 0 || failuresOf(authority, need) !== failed);
      /** The items of the contributors, from what the host has answered of the row: none where it holds another object at the row's key, or nothing. */
      const contribute = (): Contributed | undefined => {
        const reading = readingOf(authority, need);
        if (!reading || reading.reference.incarnation !== named.incarnation) {
          return undefined;
        }

        const reach = latest.current.navigation;
        const facts = resourceFacts(entry.id, connection, named.key, reading);
        const sidebar = sidebarActs(
          authority,
          place,
          reach,
          notices.store,
          (plugin) => contributorName(latest.current.entries, authority, plugin),
          actions,
        );
        const detail = targetOf(entry, route.contribution, definition, row, key);
        // A choice that opens the row's page holds the page's object to the incarnation, which is what the host's tabs there are keyed by.
        const acts = detail
          ? rowActs(authority, reach, sidebar, {
              entry,
              connection,
              extensionScopeKey: named.incarnation,
              route: { page: detail.page, params: detail.params },
              ...heldOf({ entry, route, connections }, connection),
            })
          : sidebar;
        return contributedMenu(
          authority,
          itemsOf(menu),
          {
            owner: HOST_OWNER,
            ownerGeneration: HOST_GENERATION,
            point: 'host/resource-item',
            context: facts,
            subject: entry.id,
            connection,
            scopeKey: named.incarnation,
            resource: { plugin: entry.id, key: named.key },
            visit: place.visit,
            about: facts.name ?? facts.id,
          },
          {
            ...acts,
            away: awayOf(entry.id, connection),
            linked: {
              plugin: entry.id,
              connection,
              reference: () => reading.reference,
              tab: () => tabs.getSnapshot().active,
            },
          },
        );
      };

      // Asked for here too: a menu may open before the row was read with the list.
      const release = authority.want(need);
      let filled = known();
      const late = !filled;
      if (failed > 0) {
        authority.retryServed();
      }

      const contributed = filled
        ? contribute()
        : awaited(
            authority,
            itemsOf(menu).length === 0,
            known,
            () => {
              filled = true;
              return contribute();
            },
            () => failuresOf(authority, need) > failed,
          );
      if (!contributed) {
        release();
        return menu;
      }

      const made: RowOpening = {
        menu: contributed,
        need,
        incarnation: named.incarnation,
        key,
        release,
        answered: () => filled,
        shown: false,
      };
      openings.add(made);
      // Items of the contributors stand before the destructive group. In a menu that opened upward, those that arrive go above all that is there, so that nothing a person is about to press moves.
      const all = joined(menu, contributed, late ? whileRead : beforeDestructive);
      return !('subscribe' in all)
        ? all
        : {
            items: all.items,
            subscribe: (update, upward) => {
              supersedeOthers(openings, made);
              made.shown = true;
              if (!upward || !late) {
                return all.subscribe(update);
              }

              const above = joined(menu, contributed, appended([BEFORE_LATER]));
              const draw = (items: readonly MenuItem[] | null) => {
                update(items && upwardOf(items));
              };

              draw(itemsOf(above));
              return 'subscribe' in above ? above.subscribe(draw) : () => undefined;
            },
          };
    };

    return { extend, needsOf, sweep, getRowKey };
  }, [authority, notices, actions, definition, entry, route, tabs, tabId, connections, openings]);

  useLayoutEffect(() => {
    publish(extension);
  }, [publish, extension]);

  // What is asked of a drawn row is held while it is drawn, and read when the table draws other rows and has come to rest.
  const later = useRef<() => void>(undefined);
  useLayoutEffect(() => {
    const held = new Map<string, () => void>();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const read = () => {
      clearTimeout(timer);
      timer = undefined;
      // A list whose rows may not be acted on has none to ask about, whatever is still on screen.
      const needs = extension.needsOf(latest.current.rows === undefined ? [] : drawn.rows());
      for (const need of needs) {
        if (!held.has(need)) {
          held.set(need, authority.want(need));
        }
      }

      for (const [need, release] of held) {
        if (!needs.has(need)) {
          held.delete(need);
          release();
        }
      }
    };

    const soon = () => {
      timer ??= setTimeout(read, ROWS_REST_MS);
    };

    const stopDrawn = drawn.subscribe(read);
    const stop = authority.subscribePoint('host/resource-item', soon);
    later.current = soon;
    soon();
    return () => {
      later.current = undefined;
      clearTimeout(timer);
      stopDrawn();
      stop();
      for (const release of held.values()) {
        release();
      }

      extension.sweep(true);
    };
  }, [authority, extension, drawn, menuScope]);

  // A row's record can come, or name another object, with no row drawn anew.
  useEffect(() => later.current?.(), [rows, recordOf]);

  // An open menu goes with what it is of: its row, or what the host holds of the row's object.
  useEffect(() => {
    const check = () => {
      if (keptConnection !== undefined) {
        return;
      }

      for (const open of openings) {
        const reading = readingOf(authority, open.need);
        const replaced =
          open.answered() &&
          reading !== undefined &&
          reading?.reference.incarnation !== open.incarnation;
        if (
          replaced ||
          !latest.current.rows?.some((row) => extension.getRowKey(row) === open.key)
        ) {
          open.menu.retire();
        }
      }
    };

    check();
    return authority.subscribeSlots(check);
  }, [authority, openings, extension, rows, keptConnection]);
  return null;
}
