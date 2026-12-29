import { HOST_OWNER } from '@omniviewdev/runtime/internal/extensions-v2';
import {
  Button,
  LoadingRegion,
  Notice,
  TabPanel,
  Tabs,
  ViewFrame,
  focusEntry,
  type MenuItem,
  type PageHeaderProps,
  type TabsItem,
} from '@omniviewdev/kit';
import {
  Fragment,
  lazy,
  Suspense,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactElement,
  type ReactNode,
} from 'react';
import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import type { OwnerDetailStrip } from '../../../page/DetailPage';
import { awayOf } from './serverAway';
import { useMaybeNotices } from '../../../shell/notices/context';
import { useActionHost } from '../actions/context';
import { DetailFocus } from './DetailFocus';
import { reloadable } from '../../../page/reloadable';
import { ExtensionView, Restarting } from '../extensions/ExtensionView';
import { ViewStays } from '../extensions/ViewStays';
import { Still } from '../extensions/Still';
import { Staying } from '../../../page/Staying';
import { pluginOf } from '../extensions/extensionDeclarations';
import { attachDetailTarget, detailMenuTarget, subscribeDetailTarget } from './detailMenuTarget';
import {
  bindingLabel,
  detailTabPoint,
  headerMenuPoint,
  overviewPoints,
  useDetailPoints,
  type DetailPoint,
} from './detailPlacements';
import {
  ownData,
  useOwnerScope,
  useRecordShown,
  type DetailHost,
  type DetailScope,
  type OwnerScope,
} from './detailScope';
import { useShown } from './useShown';
import type { ExtensionAuthority, ExtensionBinding } from '../extensions/extensionAuthority';
import type { LinkedWant } from '../extensions/extensionLinked';
import {
  contributedMenu,
  lentTo,
  menuScreen,
  sidebarActs,
  supersedeOthers,
  type Contributed,
  type LinkedObject,
  type MenuActs,
} from '../extensions/extensionMenu';
import { ExtensionAuthorityContext } from '../extensions/extensionAuthorityContext';
import {
  ExtensionMenuNavigationContext,
  menuDestination,
  tabPlacementOf,
} from '../extensions/extensionMenuNavigation';
import { contributorMark, contributorName, contributorSignature } from '../notices/notices';
import type { PluginEntry } from '../../loader/pluginStore';
import { ANCHOR, type Graphs } from '../relationships/graphHost';
import type { DetailPlacesProps } from './resourcePlaces';
import type { LinkedPage } from '../extensions/LinkedFollower';

const LinkedFollower = lazy(async () => import('../extensions/LinkedFollower'));
const NO_LINKS = Object.freeze({ state: 'unavailable' as const });

/** A page that is shown and has nothing to read links from (it names no resource, or its window reads none): nothing else would answer its contributors, so they are told and do not wait. */
export function UnlinkedPage({
  authority,
  visit,
}: {
  readonly authority: ExtensionAuthority;
  readonly visit: Record<string, unknown>;
}): null {
  const subscribe = useCallback(
    (notify: () => void) => authority.subscribeSlots(notify),
    [authority],
  );
  const wanted = useSyncExternalStore(subscribe, () =>
    JSON.stringify(authority.linkedWants(visit)),
  );
  // Passive, as the follower's effects are: what the follower that goes clears on its way is gone before this is said, and what is said here is withdrawn before the follower that comes reads.
  useEffect(() => {
    for (const { contributor, load } of JSON.parse(wanted) as LinkedWant[]) {
      authority.setLinked(visit, contributor, load, NO_LINKS);
    }
  }, [authority, visit, wanted]);
  useEffect(
    () => () => {
      authority.clearLinked(visit);
    },
    [authority, visit],
  );
  return null;
}

/** [viewReads], the same object for as long as the contributor and the page's resource are: a view follows its graph, and would read again for each new one. */
export function useViewReads(
  graphOf: Graphs['page'],
  contributor: string | undefined,
  subject: string | undefined,
  shown: (() => boolean) | undefined,
) {
  return useMemo(
    () => (contributor === undefined ? undefined : viewReads(graphOf, contributor, subject, shown)),
    [graphOf, contributor, subject, shown],
  );
}

/** What a view of a contributor reads the graph through on the page: rooted at the page's resource where the page has one (`subject`, as text). */
function viewReads(
  graphOf: Graphs['page'],
  contributor: string,
  subject: string | undefined,
  shown: (() => boolean) | undefined,
) {
  if (subject === undefined) {
    return { graph: graphOf(contributor) };
  }

  const { plugin, connection, reference } = JSON.parse(subject) as LinkedPage['subject'];
  // The page of a connection is about no object: its views read the graph as on any page.
  if (reference === undefined) {
    return { graph: graphOf(contributor) };
  }

  return {
    graph: graphOf(contributor, { pluginID: plugin, route: { connection }, reference }, shown),
    anchor: ANCHOR,
  };
}

/**
 * What the host's own points of a page's resource are, once the code that makes them has it (`resourcePlaces.tsx`): their scope, the point of its tabs, the resource its views read through (as text), how the header's menu takes their items in, and whether the host's answer about the
 * resource is still awaited.
 */
export type Hosted = {
  readonly scope: DetailScope | undefined;
  readonly point: DetailPoint | undefined;
  readonly subject: string | undefined;
  readonly pending: boolean;
  /** Which object of the page's record the answer is for (`recordShown`). */
  readonly at?: string | undefined;
  /** What the point was placed at (`ExtensionAuthority.revision`). */
  readonly revision?: number;
  readonly menu:
    | ((owner: PageHeaderProps['extendMenu']) => PageHeaderProps['extendMenu'])
    | undefined;
  /** The host's points that `cards` draws, where they are not those of an object's page. */
  readonly cardPoints?: readonly string[];
  /** The cards of the host's points in the page's Overview, and the panels under them, after everything of the page's own. */
  readonly cards?:
    | ((
        strip: Pick<OwnerDetailStrip, 'id' | 'selected' | 'refreshes'>,
        graphOf: Graphs['page'],
      ) => ReactElement)
    | undefined;
};
/** What a page of an object gives the host's own points: its record of the object, the connection it is read in, and what a view of a contributor reads links through. */
export type PagePlaces = Pick<DetailPlacesProps, 'relationships' | 'names'> & {
  readonly record?: (() => HostRecord | undefined) | undefined;
  /** The page's own content is still on its way: the cards of others wait, so that it pushes none. */
  readonly filling?: boolean;
};

const OwnerCards = reloadable(async () => (await import('./OverviewOutlets')).default, null);

const DetailPlaces = lazy(async () =>
  import('./resourcePlaces').then((module) => ({ default: module.DetailPlaces })),
);
const ConnectionPlaces = lazy(async () =>
  import('./resourcePlaces').then((module) => ({ default: module.ConnectionPlaces })),
);

/** The host's points that a page of an object places. */
export const PAGE_POINTS = [
  'host/resource-tab',
  'host/resource-item',
  'host/resource-section',
  'host/resource-panel',
] as const;

/** Whether anything is offered at a point of the host that is at a resource: a page where nothing is loads no code for it and asks nothing. */
export function useResourceOffers(...points: readonly string[]): boolean {
  const authority = useContext(ExtensionAuthorityContext);
  // The points are the same names at every call of a place.
  /* oxlint-disable react/exhaustive-deps */
  const subscribe = useCallback(
    (notify: () => void) => {
      const stops = points.map((point) => authority?.subscribePoint(point, notify));
      return () => {
        for (const stop of stops) {
          stop?.();
        }
      };
    },
    [authority],
  );
  /* oxlint-enable react/exhaustive-deps */
  return useSyncExternalStore(subscribe, () =>
    points.some((point) => authority !== null && authority.point(point).length > 0),
  );
}

type Face = TabsItem & {
  readonly binding: ExtensionBinding;
  readonly scope: DetailScope;
  readonly point: DetailPoint;
  readonly subject: string | undefined;
};
/** The page (its scope is another for another object, and for the same one opened again), the point and the offer: not the build of the plugin that serves it. */
type Selection = {
  readonly scope: DetailScope;
  readonly point: string;
  readonly offer: string;
  readonly focusPanel: boolean;
};
type Lane = readonly [
  scope: DetailScope | undefined,
  point: DetailPoint | undefined,
  subject: string | undefined,
];
/** A tab of another's as it was drawn: what the strip shows of it, where among them it stood, and whose it is. */
type Stood = {
  readonly tab: TabsItem;
  readonly at: number;
  readonly scope: DetailScope;
  readonly point: string;
  readonly offer: string;
};

/**
 * The tab of another's that a person chose, for the page's own plugin being loaded again: that draws the page anew, and nothing of the page survives it. It is kept by window and tab, with the route it was chosen on and the owner's build that drew it: a page of
 * the same route that a later build draws takes it back.
 */
type Chosen = {
  readonly route: DetailHost['route'];
  readonly generation: string | undefined;
  readonly point: string;
  readonly offer: string;
  readonly tab: TabsItem;
  readonly before: readonly TabsItem[];
};
const chosenTabs = new WeakMap<DetailHost['tabs'], Map<DetailHost['tabId'], Chosen>>();

/** The tabs of others, after the owner's: the owner's point first and then the host's. */
/** What a tab of the strip shows, without what it mounts. */
const heldTab = ({ id, label, note, mark }: Face): TabsItem => ({
  id,
  label,
  ...(note === undefined ? {} : { note }),
  ...(mark === undefined ? {} : { mark }),
});

/** The tabs of others as the strip shows them: those there are, and in their places those that stay while they are on their way. */
function standingTabs(
  faces: readonly Face[],
  stood: readonly Stood[],
  staying: string,
): readonly Stood[] {
  const kept = staying === '' ? [] : staying.split('\n');
  const tabs: Stood[] = faces.map((face, at) => ({
    tab: heldTab(face),
    at,
    scope: face.scope,
    point: face.binding.point,
    offer: face.binding.offer,
  }));
  for (const one of stood) {
    if (kept.includes(one.tab.id) && !tabs.some((tab) => tab.tab.id === one.tab.id)) {
      tabs.splice(one.at, 0, one);
    }
  }

  return tabs.map((one, at) => (one.at === at ? one : { ...one, at }));
}

function tabFaces(
  owner: readonly TabsItem[],
  lanes: readonly Lane[],
  page: string,
  entries: readonly PluginEntry[],
): readonly Face[] {
  const ids = new Set(owner.map((t) => t.id));
  const labels = new Set(owner.map((t) => t.label));
  const all = lanes.flatMap(([, point]) => point?.bindings ?? []);
  return lanes.flatMap(([scope, point, subject]) =>
    !scope || !point
      ? []
      : point.bindings.map((binding) => {
          // The shell reserves no public owner ID. Keep all owner tabs first and unchanged, including future and deliberately similar IDs.
          let id = `~view/${binding.point}/${binding.offer}`;
          while (ids.has(id)) {
            id = `~${id}`;
          }

          const plugin = pluginOf(binding.offer);
          const theirs =
            plugin === page
              ? undefined
              : {
                  note: `From ${contributorSignature(entries, scope.authority, plugin)}`,
                  mark: contributorMark(entries, scope.authority, plugin),
                };
          return {
            binding,
            scope,
            point,
            subject,
            id,
            label: bindingLabel(binding, all, labels),
            ...theirs,
          };
        }),
  );
}

/**
 * The object of a header's menu, the same for as long as it is the same object: a page names it anew with every version, and an open menu is of the object. Its reference is the newest one.
 */
function useSameObject(object: LinkedObject | undefined): LinkedObject | undefined {
  // What is written of the object is what tells it from another: functions are not written.
  const key = object && JSON.stringify([object, object.reference()]);
  const newest = useRef(object);
  useLayoutEffect(() => {
    newest.current = object;
  });
  return useMemo(
    () => object && { ...object, reference: () => newest.current?.reference() },
    // A version of the same object is not another object.
    [key], // oxlint-disable-line react/exhaustive-deps
  );
}

const COMING: MenuItem = {
  id: '~coming',
  kind: 'action',
  label: 'Loading…',
  disabled: true,
  onSelect: () => undefined,
};

/**
 * A page's header menu, extended with what contributors offer for the point the owner placed there (`adapter` is the owner's outlet member: a detail view's, an overview's or a list's `headerMenuOutlet`). The kit's overflow takes `present` while it renders, so that a header with no
 * item of its own still draws its trigger for these alone, and `items` each time the menu opens: one registration for the page and nothing registered for an item. `present` follows the point (a contributor that comes or goes, a fact that changes, a destination that can or
 * cannot be reached) through one placement of the page and is not computed in a render. One opening at a time: a menu opened again ends the one before, unless a command it chose is running, which holds it until it ends; a scope that ends and a page that goes end every one, and the owner's facts, when they change, are placed again in the ones that live.
 * A window with no notices has nowhere to tell information and extends nothing. `about` is the page's own title (a detail or overview page's heading, a list's title): what a command chosen in this menu says it was chosen for.
 */
export function useHeaderMenu(
  scope: DetailScope | undefined,
  adapter: unknown,
  entries: readonly PluginEntry[],
  about: string,
  menuScope?: string,
  object?: LinkedObject,
): PageHeaderProps['extendMenu'] {
  const navigation = useContext(ExtensionMenuNavigationContext);
  const notices = useMaybeNotices();
  const actions = useActionHost();
  const [openings] = useState(
    () => new Set<{ readonly menu: Contributed; readonly point: string }>(),
  );
  const outlet = useMemo(() => scope && headerMenuPoint(scope, adapter), [scope, adapter]);
  const linked = useSameObject(object);
  const unreached = useMemo(
    () => (linked === undefined ? undefined : awayOf(linked.plugin, linked.connection)),
    [linked],
  );
  const acts = useMemo<MenuActs | undefined>(() => {
    if (!scope || !notices) {
      return undefined;
    }

    const { authority } = scope;
    const sidebar = sidebarActs(
      authority,
      scope,
      navigation,
      notices.store,
      (plugin) => contributorName(entries, authority, plugin),
      actions,
    );
    // The tab of the strip on screen that a view names, as the function that selects it.
    const selectTab = (view: ExtensionBinding) =>
      view.placement === 'detail-tab' || view.placement === 'resource-tab'
        ? detailMenuTarget(authority, scope, view.point, view.offer)
        : undefined;

    return {
      ...sidebar,
      linked,
      away: unreached,
      destination: (binding) => {
        const { declaration } = binding;
        const tab =
          declaration.kind === 'menu' && declaration.action.kind === 'openView'
            ? menuDestination(
                binding,
                authority.point(declaration.action.point),
                tabPlacementOf(binding),
              )
            : undefined;
        if (!tab) {
          return sidebar.destination(binding);
        }

        return selectTab(tab) ? tab : undefined;
      },
      openView: (binding, demand, destination) => {
        const select = selectTab(destination);
        if (select) {
          select(() => scope.current() && authority.current(demand));
          authority.endDemand(demand);
        } else {
          sidebar.openView(binding, demand, destination);
        }
      },
    };
  }, [scope, navigation, notices, entries, actions, linked, unreached]);
  // Destinations on the strip and backend catalogs can change independently of this point.
  const requests = useMemo(
    () =>
      scope && outlet && acts
        ? [
            {
              ...outlet,
              accept: menuScreen(
                acts,
                undefined,
                lentTo(scope.resource, scope.owner, scope.connection),
              ),
              watch: (rescan: () => void) => {
                const stopTarget = subscribeDetailTarget(scope.authority, rescan);
                const stopCatalog = acts.action?.subscribe(rescan);
                return () => {
                  stopTarget();
                  stopCatalog?.();
                };
              },
            },
          ]
        : [],
    [scope, outlet, acts],
  );
  const { displayed } = useDetailPoints(scope, requests);
  // The header keeps the button of its menu while a plugin whose items it has is updated or started again: it is not taken away and put back.
  const [givers, setGivers] = useState<readonly string[]>([]);
  const now = [
    ...new Set(
      displayed.flatMap((point) => point.bindings.map((binding) => pluginOf(binding.offer))),
    ),
  ];
  const subscribe = useCallback(
    (notify: () => void) => scope?.authority.subscribeCatalogue(notify) ?? (() => undefined),
    [scope],
  );
  const away = useSyncExternalStore(subscribe, () =>
    givers.some((plugin) => scope?.authority.standing(plugin) === 'starting'),
  );
  if (!away && (now.length !== givers.length || now.some((plugin, at) => plugin !== givers[at]))) {
    setGivers(now);
  }

  const items = useCallback(
    (own: readonly MenuItem[]) => {
      supersedeOthers(openings);

      if (!scope || !outlet || !acts) {
        return [];
      }

      const menu = contributedMenu(
        scope.authority,
        own,
        {
          owner: scope.owner,
          ownerGeneration: scope.generation,
          point: outlet.point,
          context: outlet.context,
          subject: scope.subject,
          connection: scope.connection,
          scopeKey: scope.extensionScopeKey,
          resource: scope.resource,
          visit: scope.visit,
          about,
        },
        acts,
      );
      if (menu) {
        openings.add({ menu, point: outlet.point });
      }

      return menu ?? (away && now.length === 0 ? [COMING] : []);
    },
    [openings, scope, outlet, acts, about, away, now.length],
  );
  useLayoutEffect(
    () => () => {
      for (const open of openings) {
        open.menu.retire();
      }

      openings.clear();
    },
    [openings, scope, menuScope, actions, linked],
  );
  useLayoutEffect(() => {
    for (const open of openings) {
      if (!open.menu.live()) {
        openings.delete(open);
      } else if (outlet?.point === open.point) {
        open.menu.replace(outlet.context);
      } else {
        open.menu.retire();
      }
    }
  }, [openings, outlet]);
  return scope && outlet && acts
    ? { present: displayed.length > 0 || away, items, 'data-extension-slot': outlet.point }
    : undefined;
}

/**
 * What an object's page and the page of a connection give their owner's outlets: the header's menu extension and the strip, from the one scope they share. `about` is the page's heading, which the header's commands say they were chosen for. A page of an object gives `places`, for the
 * host's own points of it: `follower` is what makes them, drawn beside the page.
 */
export function useOwnerOutlets(
  host: DetailHost,
  entries: readonly PluginEntry[],
  about: string,
  graphOf: Graphs['page'],
  linked?: LinkedPage,
  places?: PagePlaces,
) {
  // Said here as well as in the strip: the strip's own word can come a draw before this has its new scope.
  const seen = useShown();
  const owner = useOwnerScope(host);
  const extendMenu = useHeaderMenu(
    owner.scope,
    ownData(host.source.view, 'headerMenuOutlet'),
    entries,
    about,
    undefined,
    linked?.menu,
  );
  const { entry, route, tabs, tabId, source, layout, connections } = host;
  const offered = useResourceOffers(...PAGE_POINTS);
  // A page that had an offer keeps the host's points until it is left: a plugin that is updated or reloaded is away for a moment, and a chosen tab is of the scope those points were made in. So too the heading of a panel of a plugin that is turned off stands where it was.
  const [hadOffers, setHadOffers] = useState<typeof route>();
  if (offered && hadOffers !== route) {
    setHadOffers(route);
  }

  const wanted = (offered || hadOffers === route) && places !== undefined;
  // The page of a connection has the host's point for panels, and keeps it as a page of an object keeps its own.
  const spread = useResourceOffers('host/connection-panel');
  const [hadSpread, setHadSpread] = useState<typeof route>();
  if (spread && hadSpread !== route) {
    setHadSpread(route);
  }

  const panelled =
    places === undefined &&
    (spread || hadSpread === route) &&
    entry.contribution.pages[route.contribution]?.kind === 'overview';
  const [made, publish] = useState<Hosted>();
  const hosted = wanted || panelled ? (made ?? AWAITED) : undefined;
  // The one read of the page's record in this draw: the host's points are made from its answer.
  const record = places?.record;
  const at = useRecordShown(record);
  // Awaited until the published answer is for the record the page shows NOW: a record that comes after the page is one render ahead of it.
  const awaited = hosted !== undefined && (hosted.pending || hosted.at !== at);
  return {
    follower: panelled ? (
      <Suspense fallback={null}>
        <ConnectionPlaces
          host={{ entry, route, tabs, tabId, connections }}
          entries={entries}
          layout={layout}
          publish={publish}
        />
      </Suspense>
    ) : wanted ? (
      <Suspense fallback={null}>
        <DetailPlaces
          at={at}
          recorded={record !== undefined}
          relationships={places.relationships}
          names={places.names}
          answers={source.state.kind !== 'not-found' && source.state.kind !== 'denied'}
          host={{ entry, route, tabs, tabId, connections }}
          entries={entries}
          layout={layout}
          publish={publish}
        />
      </Suspense>
    ) : null,
    extendMenu: hosted?.menu ? hosted.menu(extendMenu) : extendMenu,
    renderStrip:
      entry.generation === undefined
        ? undefined
        : (strip: OwnerDetailStrip) => (
            <DetailOutlets
              strip={strip}
              seen={seen}
              generation={entry.generation}
              entries={entries}
              owner={owner}
              hosted={hosted}
              awaited={awaited}
              filling={places?.filling}
              linked={linked}
              graphOf={graphOf}
              route={route}
              tabs={tabs}
              tabId={tabId}
              source={source}
            />
          ),
  };
}

/** The host's points while the code that makes them is on its way: nothing of them yet, and not settled. */
const AWAITED: Hosted = {
  scope: undefined,
  point: undefined,
  subject: undefined,
  pending: true,
  menu: undefined,
};

/** The block of the host's cards and panels as `Staying` takes it: it is of one object, and says so by its key. */
const partsOf = (block: ReactElement | undefined) =>
  block === undefined ? [] : [{ key: String(block.key), node: block }];

/** The tab's content behind the rule of a view that leaves (`ViewStays`), where the page has an authority. */
const contributing = (
  authority: ExtensionAuthority | undefined,
  binding: ExtensionBinding | undefined,
  content: ReactNode,
): ReactNode =>
  authority === undefined ? (
    content
  ) : (
    <ViewStays authority={authority} binding={binding}>
      {content}
    </ViewStays>
  );

/** Only the strip and its one tabpanel change. No document navigation, peer page hook or persisted peer selection. */
function DetailOutlets({
  strip,
  generation,
  seen,
  entries,
  owner,
  hosted,
  awaited,
  filling,
  linked,
  graphOf,
  ...host
}: Pick<DetailHost, 'route' | 'tabs' | 'tabId' | 'source'> & {
  readonly strip: OwnerDetailStrip;
  readonly generation: string | undefined;
  readonly seen: boolean;
  readonly entries: readonly PluginEntry[];
  readonly owner: OwnerScope;
  readonly hosted: Hosted | undefined;
  readonly awaited: boolean;
  readonly filling: boolean | undefined;
  readonly linked: LinkedPage | undefined;
  readonly graphOf: Graphs['page'];
}) {
  const { scope, pending } = owner;
  const requests = useMemo(
    () => detailTabPoint(scope, host.source.view),
    [scope, host.source.view],
  );
  const overview = useMemo(
    () => (scope && strip.overview ? overviewPoints(scope, strip.overview) : undefined),
    [scope, strip.overview],
  );
  // Whether a view of this page has named outlets for cards: their code is loaded then, and what stands after them stays where it is drawn once it has.
  const [outleted, setOutleted] = useState(false);
  if (!outleted && ownData(strip.overview, 'outlets') !== undefined) {
    setOutleted(true);
  }

  const { displayed, snapshot } = useDetailPoints(scope, requests);
  const navigation = useContext(ExtensionMenuNavigationContext);
  // The window's, and not a scope's, which is away while the next object is looked up: the boundary of a view that leaves must stay.
  const authority = useContext(ExtensionAuthorityContext) ?? undefined;
  const lanes = useMemo<readonly Lane[]>(
    () => [
      [scope, displayed[0], undefined],
      [hosted?.scope, hosted?.point, hosted?.subject],
    ],
    [scope, displayed, hosted?.scope, hosted?.point, hosted?.subject],
  );
  const faces = tabFaces(strip.tabs, lanes, host.route.plugin, entries);
  const [choice, choose] = useState<Selection>();
  // The cards and panels of the last object leave through a boundary of their own (`Staying`).
  const around = (content: ReactNode): ReactNode => contributing(authority, undefined, content);
  // The chosen tab is the offer's at that point, whichever build of its plugin serves it: an update, a restart or a reload keeps it chosen, and the new build is drawn by itself.
  const selected =
    choice &&
    faces.find(
      (face) =>
        face.scope === choice.scope &&
        face.binding.point === choice.point &&
        face.binding.offer === choice.offer,
    );
  const subscribeStanding = useCallback(
    (notify: () => void) => {
      const stops = [authority?.subscribeCatalogue(notify), authority?.subscribeSlots(notify)];
      return () => {
        for (const stop of stops) {
          stop?.();
        }
      };
    },
    [authority],
  );
  // A tab that was drawn stays in its place while its plugin is on its way, and until the page knows what is there now: the host's points are taken a draw after they are placed, so that they may be of before a new build was read, and a plugin
  // that is back after an update asks what nothing asked while it was away.
  const [stood, setStood] = useState<readonly Stood[]>([]);
  // Nothing is judged in a window that is hidden, where the places are not looked at either: what stood when it was hidden stands on until it is seen.
  const staying = useSyncExternalStore(subscribeStanding, () =>
    authority === undefined
      ? ''
      : stood
          .filter(
            (one) =>
              document.hidden ||
              (one.scope.current() &&
                (authority.standing(pluginOf(one.offer)) === 'starting' ||
                  (one.scope === hosted?.scope &&
                    (hosted.revision !== authority.revision() ||
                      authority.awaits(one.point, one.offer, one.scope, hosted.pending))))),
          )
          .map((one) => one.tab.id)
          .join('\n'),
  );
  const tabsOfOthers = standingTabs(faces, stood, staying);
  if (
    tabsOfOthers.length !== stood.length ||
    tabsOfOthers.some(
      (one, at) =>
        one.tab.id !== stood[at].tab.id ||
        one.tab.label !== stood[at].tab.label ||
        one.at !== stood[at].at ||
        one.scope !== stood[at].scope,
    )
  ) {
    setStood(tabsOfOthers);
  }

  // Awaited of a read that failed: nothing is on its way, so the tab says so and does not load.
  const unread = useSyncExternalStore(
    subscribeStanding,
    () =>
      choice !== undefined &&
      choice.scope === hosted?.scope &&
      authority?.awaits(choice.point, choice.offer, choice.scope, hosted.pending) === true &&
      authority.readFailed(choice.scope),
  );
  // Retry is busy while the read it asked for is under way.
  const retrying = useSyncExternalStore(
    subscribeStanding,
    () => choice !== undefined && authority?.readingAgain(choice.scope) === true,
  );
  const coming =
    choice !== undefined && !selected
      ? tabsOfOthers.find(
          (one) =>
            one.scope === choice.scope && one.point === choice.point && one.offer === choice.offer,
        )
      : undefined;
  // A → B → A must not reselect an obsolete choice.
  if (choice && !selected && !coming) {
    choose(undefined);
  }

  // The tab that was chosen before the page's plugin was loaded again: chosen as soon as it is offered, and drawn as on its way until then.
  const [returning, setReturning] = useState(() => {
    const kept = chosenTabs.get(host.tabs)?.get(host.tabId);
    return kept && kept.route === host.route && kept.generation !== generation ? kept : undefined;
  });
  const back =
    returning &&
    faces.find(
      (face) => face.binding.point === returning.point && face.binding.offer === returning.offer,
    );
  // It is given up where the page says why it has nothing to show (failed, denied, gone, with its Retry), which stands where the tab would.
  const { kind } = host.source.state;
  const given = kind === 'failed' || kind === 'denied' || kind === 'not-found';
  if (returning && (back !== undefined || given || choice !== undefined)) {
    setReturning(undefined);
    if (back && !choice) {
      choose({
        scope: back.scope,
        point: returning.point,
        offer: returning.offer,
        focusPanel: false,
      });
    }
  }

  // And once the page has read all it reads, the points are of what is there now and its plugin is not on its way: an offer that is not among them is not coming, whether or not anything else is offered at its point. Judged after the points were looked at
  // (`useDetailPoints`, whose effect comes first), for the draw that brings the page's scope has not looked yet.
  // The strip stops being what a menu or a link opens a tab of while the window is hidden, and is it again when the window is seen.
  const shown = useShown();
  const refreshing = host.source.refreshing;
  // Followed, so that a plugin that was on its way and then fails, or comes back without the tab, is judged when that is.
  const starting = useSyncExternalStore(
    subscribeStanding,
    () => returning !== undefined && authority?.standing(pluginOf(returning.offer)) === 'starting',
  );
  useLayoutEffect(() => {
    // Nothing is judged in a window that is hidden, where the places are not looked at.
    if (
      seen &&
      shown &&
      returning &&
      !back &&
      snapshot() === displayed &&
      !pending &&
      !awaited &&
      kind !== 'loading' &&
      !refreshing &&
      !starting &&
      (hosted?.scope === undefined ||
        (hosted.revision === authority?.revision() &&
          authority?.awaits(returning.point, returning.offer, hosted.scope, hosted.pending) !==
            true))
    ) {
      // oxlint-disable-next-line react/set-state-in-effect -- only here is it known that the points were looked at, and it happens once.
      setReturning(undefined);
    }
  }, [
    seen,
    shown,
    returning,
    back,
    snapshot,
    displayed,
    pending,
    awaited,
    kind,
    refreshing,
    starting,
    authority,
    hosted,
  ]);

  const restarting = useSyncExternalStore(
    subscribeStanding,
    () => choice !== undefined && authority?.restarting(pluginOf(choice.offer)) === true,
  );

  // A view that comes back does not take the focus again.
  if (coming && choice?.focusPanel) {
    choose({ ...choice, focusPanel: false });
  }

  // The view's own code failed here: a build that replaces it does not run by itself.
  const [failed, setFailed] = useState<
    Pick<Selection, 'scope' | 'point' | 'offer'> & { readonly why: string }
  >();

  const resolve = useCallback(
    (qualifiedPoint: string, offer: string) => {
      const [at, point] = lanes.find(([, lane]) => lane?.placement.point === qualifiedPoint) ?? [];
      const row = point?.bindings.find((b) => b.offer === offer);
      if (
        !at ||
        !point ||
        !row ||
        !at.current() ||
        !at.authority.eligible(point.placement).includes(row)
      ) {
        return undefined;
      }

      return (stillAllowed?: () => boolean) => {
        if (
          !at.current() ||
          !at.authority.eligible(point.placement).includes(row) ||
          !at.current() ||
          (stillAllowed !== undefined && !stillAllowed()) ||
          !at.authority.point(qualifiedPoint).includes(row) ||
          !at.current()
        ) {
          return false;
        }

        choose({ scope: at, point: qualifiedPoint, offer, focusPanel: true });

        return true;
      };
    },
    [lanes, choose],
  );
  const { tabs, tabId, route, source } = host;
  const here = scope ?? hosted?.scope;
  const hostedKey = hosted?.scope?.extensionScopeKey;
  useLayoutEffect(() => {
    // A layout reconciliation may just have queued a more current membership. Let that commit own the one-use handoff. A page that is refreshing names no scope key (`useOwnerScope`), so it is not settled either: the handoff waits for the refresh to end, which runs this effect again.
    if (
      snapshot() !== displayed ||
      !shown ||
      source.state.kind === 'loading' ||
      source.refreshing ||
      pending
    ) {
      return;
    }

    const state = tabs.getSnapshot();
    if (state.active !== tabId || state.tabs[tabId]?.location.route !== route) {
      return;
    }

    const detach =
      here && lanes.some(([, point]) => point) && here.current()
        ? attachDetailTarget({ scope: here, hosted: hostedKey, resolve })
        : undefined;
    navigation?.onDetailReady(tabId, here?.current() ? here : undefined, awaited);
    return detach;
  }, [
    here,
    hostedKey,
    pending,
    awaited,
    lanes,
    resolve,
    displayed,
    snapshot,
    navigation,
    tabs,
    tabId,
    route,
    source,
    shown,
  ]);
  const peerId = selected?.id;
  useLayoutEffect(() => {
    if (choice?.focusPanel && peerId && here?.current()) {
      const panel = document.getElementById(`${strip.id}-panel`);
      if (panel && !focusEntry(panel)) {
        panel.focus({ preventScroll: true });
      }
    }
  }, [choice, strip.id, peerId, here]);

  const away = returning && !selected && !coming ? returning : undefined;
  const selectedId = selected?.id ?? coming?.tab.id ?? away?.tab.id ?? strip.selected;
  const others = tabsOfOthers.map((one) => faces.find((face) => face.id === one.tab.id) ?? one.tab);
  // Where it stood, with what stood before it: the tab does not move as the others come in again.
  [...(away?.before ?? []), ...(away ? [away.tab] : [])].forEach((tab, at) => {
    if (!others.some((other) => other.id === tab.id)) {
      others.splice(at, 0, tab);
    }
  });

  const at = faces.findIndex((face) => face === selected);
  useLayoutEffect(() => {
    const byTab = chosenTabs.get(tabs) ?? new Map<DetailHost['tabId'], Chosen>();
    chosenTabs.set(tabs, byTab);
    if (selected) {
      byTab.set(tabId, {
        route,
        generation,
        point: selected.binding.point,
        offer: selected.binding.offer,
        tab: heldTab(selected),
        before: faces.slice(0, at).map(heldTab),
      });
    } else if (!choice && !returning) {
      byTab.delete(tabId);
    }
  }, [tabs, tabId, route, generation, selected, at, faces, choice, returning]);
  const contributor = selected && pluginOf(selected.binding.offer);
  // A string, so that the graph of a view is the same one for as long as its contributor and the page's resource are.
  const subject = selected?.subject ?? (linked && JSON.stringify(linked.subject));
  const reads = useViewReads(graphOf, contributor, subject, selected?.scope.current);
  const slot =
    [requests[0]?.point, hosted?.scope && 'host/resource-tab'].filter(Boolean).join(' ') ||
    undefined;
  const cards = filling ? undefined : hosted?.cards;
  const places =
    [
      ...(overview?.requests.map((request) => request.point) ?? []),
      ...(strip.overview && cards
        ? (hosted?.cardPoints ?? ['host/resource-section', 'host/resource-panel'])
        : []),
    ].join(' ') || undefined;
  return (
    <DetailFocus id={strip.id} selected={selectedId}>
      {scope &&
        (linked ? (
          <Suspense fallback={null}>
            <LinkedFollower authority={scope.authority} visit={scope.visit} page={linked} />
          </Suspense>
        ) : (
          <UnlinkedPage authority={scope.authority} visit={scope.visit} />
        ))}
      <ViewFrame
        label={strip.region}
        header={strip.header}
        fill={!selected && !coming && !away && strip.fill}
        resetKey={selectedId}
        tabs={
          strip.bare ? undefined : (
            <Tabs
              id={strip.id}
              label={strip.label}
              tabs={others.length ? [...strip.tabs, ...others] : strip.tabs}
              selected={selectedId}
              data-extension-slot={slot}
              onSelect={(id) => {
                const peer = faces.find((face) => face.id === id);
                if (peer) {
                  const { scope: at, point, binding } = peer;
                  if (
                    at.current() &&
                    at.authority.eligible(point.placement).includes(binding) &&
                    at.current()
                  ) {
                    choose({
                      scope: at,
                      point: binding.point,
                      offer: binding.offer,
                      focusPanel: false,
                    });
                  }
                } else if (strip.tabs.some((tab) => tab.id === id)) {
                  setReturning(undefined);
                  choose(undefined);
                  strip.onSelect(id);
                }
              }}
            />
          )
        }
      >
        <TabPanel
          id={strip.id}
          selected={selectedId}
          alone={strip.bare}
          data-extension-slot={(selected ?? coming ?? away) ? undefined : places}
        >
          {/* The picture's wrappers stand around a contributed view alone: the frame's rules for a filling body count the owner's elements by their depth. */}
          {contributing(
            authority,
            selected?.binding,
            (selected ?? coming) ? (
              <Still
                authority={authority}
                plugin={pluginOf(choice!.offer)}
                shows={`${choice!.point} ${choice!.offer}`}
              >
                {selected ? (
                  <ExtensionView
                    key={`${selected.point.placement.generation}/${selected.binding.generation}`}
                    placement={selected.point.placement}
                    binding={selected.binding}
                    surface={selected.scope.owner === HOST_OWNER ? 'resource-tab' : undefined}
                    reads={reads}
                    page={subject}
                    // Of a plugin in development a new build is a person's save: it runs.
                    held={
                      failed?.scope === selected.scope &&
                      failed.point === selected.binding.point &&
                      failed.offer === selected.binding.offer &&
                      authority?.sourceInfo(pluginOf(selected.binding.offer))?.dev !== true
                        ? failed.why
                        : undefined
                    }
                    onFailed={(why) => {
                      setFailed({
                        scope: selected.scope,
                        point: selected.binding.point,
                        offer: selected.binding.offer,
                        why,
                      });
                    }}
                    onDrawn={() => {
                      setFailed(undefined);
                    }}
                  />
                ) : restarting ? (
                  <Restarting />
                ) : unread ? (
                  <Notice
                    tone="error"
                    live="status"
                    actions={
                      <Button
                        size="compact"
                        busy={retrying}
                        onClick={() => authority?.retryServed()}
                      >
                        Retry
                      </Button>
                    }
                  >
                    Could not be read
                  </Notice>
                ) : (
                  <LoadingRegion label={coming!.tab.label} />
                )}
              </Still>
            ) : away ? (
              <LoadingRegion label={away.tab.label} />
            ) : (
              strip.panel(
                strip.overview &&
                  (outleted ? (
                    <OwnerCards
                      key={strip.selected}
                      scope={scope}
                      overview={overview}
                      strip={strip}
                    >
                      <Staying around={around} items={partsOf(cards?.(strip, graphOf))} />
                    </OwnerCards>
                  ) : (
                    <Fragment key={strip.selected}>
                      <Staying around={around} items={partsOf(cards?.(strip, graphOf))} />
                    </Fragment>
                  )),
              )
            ),
          )}
        </TabPanel>
      </ViewFrame>
    </DetailFocus>
  );
}
