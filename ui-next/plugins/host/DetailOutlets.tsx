import { HOST_OWNER } from '@omniviewdev/runtime/internal/extensions-v2';
import { LoadingRegion, TabPanel, Tabs, ViewFrame, focusEntry, type MenuItem, type PageHeaderProps, type TabsItem } from '@omniviewdev/kit';
import { Fragment, lazy, Suspense, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactElement, type ReactNode } from 'react';
import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import type { OwnerDetailStrip } from '../../page/DetailPage';
import { awayOf } from './serverAway';
import { useMaybeNotices } from '../../shell/notices/context';
import { useActionHost } from './actions/context';
import { DetailFocus } from './DetailFocus';
import { reloadable } from './reloadable';
import { ExtensionView, Restarting } from './ExtensionView';
import { KeptSections } from '../../page/KeptSections';
import { ViewStays } from './ViewStays';
import { Staying } from '../../page/Staying';
import { pluginOf } from './extensionDeclarations';
import { attachDetailTarget, detailMenuTarget, subscribeDetailTarget } from './detailMenuTarget';
import { bindingLabel, detailTabPoint, headerMenuPoint, overviewPoints, useDetailPoints, type DetailPoint } from './detailPlacements';
import { ownData, useOwnerScope, useRecordShown, type DetailHost, type DetailScope, type OwnerScope } from './detailScope';
import type { ExtensionAuthority, ExtensionBinding } from './extensionAuthority';
import type { LinkedWant } from './extensionLinked';
import { contributedMenu, lentTo, menuScreen, sidebarActs, supersedeOthers, type Contributed, type LinkedObject, type MenuActs } from './extensionMenu';
import { ExtensionAuthorityContext } from './extensionAuthorityContext';
import { ExtensionMenuNavigationContext, menuDestination, tabPlacementOf } from './extensionMenuNavigation';
import { contributorMark, contributorName, contributorSignature } from './notices';
import type { PluginEntry } from './pluginStore';
import { ANCHOR, type Graphs } from './graphHost';
import type { DetailPlacesProps } from './resourcePlaces';
import type { LinkedPage } from './LinkedFollower';

const LinkedFollower = lazy(async () => import('./LinkedFollower'));
const NO_LINKS = Object.freeze({ state: 'unavailable' as const });

/** A page that is shown and has nothing to read links from (it names no resource, or its window reads none): nothing else would answer its contributors, so they are told and do not wait. */
export function UnlinkedPage({ authority, visit }: { readonly authority: ExtensionAuthority; readonly visit: Record<string, unknown> }): null {
  const subscribe = useCallback((notify: () => void) => authority.subscribeSlots(notify), [authority]);
  const wanted = useSyncExternalStore(subscribe, () => JSON.stringify(authority.linkedWants(visit)));
  // Passive, as the follower's effects are: what the follower that goes clears on its way is gone before this is said, and what is said here is withdrawn before the follower that comes reads.
  useEffect(() => {
    for (const { contributor, load } of JSON.parse(wanted) as LinkedWant[]) {
      authority.setLinked(visit, contributor, load, NO_LINKS);
    }
  }, [authority, visit, wanted]);
  useEffect(() => () => {
    authority.clearLinked(visit);
  }, [authority, visit]);
  return null;
}

/** [viewReads], the same object for as long as the contributor and the page's resource are: a view follows its graph, and would read again for each new one. */
export function useViewReads(graphOf: Graphs['page'], contributor: string | undefined, subject: string | undefined, shown: (() => boolean) | undefined) {
  return useMemo(() => (contributor === undefined ? undefined : viewReads(graphOf, contributor, subject, shown)), [graphOf, contributor, subject, shown]);
}

/** What a view of a contributor reads the graph through on the page: rooted at the page's resource where the page has one (`subject`, as text). */
function viewReads(graphOf: Graphs['page'], contributor: string, subject: string | undefined, shown: (() => boolean) | undefined) {
  if (subject === undefined) {
    return { graph: graphOf(contributor) };
  }

  const { plugin, connection, reference } = JSON.parse(subject) as LinkedPage['subject'];
  // The page of a connection is about no object: its views read the graph as on any page.
  if (reference === undefined) {
    return { graph: graphOf(contributor) };
  }

  return { graph: graphOf(contributor, { pluginID: plugin, route: { connection }, reference }, shown), anchor: ANCHOR };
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
  readonly menu: ((owner: PageHeaderProps['extendMenu']) => PageHeaderProps['extendMenu']) | undefined;
  /** The host's points that `cards` draws, where they are not those of an object's page. */
  readonly cardPoints?: readonly string[];
  /** The cards of the host's points in the page's Overview, and the panels under them, after everything of the page's own. */
  readonly cards?: ((strip: Pick<OwnerDetailStrip, 'id' | 'selected' | 'refreshes'>, graphOf: Graphs['page']) => ReactElement) | undefined;
};
/** What a page of an object gives the host's own points: its record of the object, the connection it is read in, and what a view of a contributor reads links through. */
export type PagePlaces = Pick<DetailPlacesProps, 'relationships' | 'names'> & {
  readonly record?: (() => HostRecord | undefined) | undefined;
  /** The page's own content is still on its way: the cards of others wait, so that it pushes none. */
  readonly filling?: boolean;
};

const OwnerCards = reloadable(async () => (await import('./OverviewOutlets')).default, null);

const DetailPlaces = lazy(async () => import('./resourcePlaces').then(module => ({ default: module.DetailPlaces })));
const ConnectionPlaces = lazy(async () => import('./resourcePlaces').then(module => ({ default: module.ConnectionPlaces })));

/** The host's points that a page of an object places. */
export const PAGE_POINTS = ['host/resource-tab', 'host/resource-item', 'host/resource-section', 'host/resource-panel'] as const;

/** Whether anything is offered at a point of the host that is at a resource: a page where nothing is loads no code for it and asks nothing. */
export function useResourceOffers(...points: readonly string[]): boolean {
  const authority = useContext(ExtensionAuthorityContext);
  const subscribe = useCallback((notify: () => void) => {
    const stops = points.map(point => authority?.subscribePoint(point, notify));
    return () => {
      for (const stop of stops) {
        stop?.();
      }
    };
  // The points are the same names at every call of a place.
  }, [authority]); // eslint-disable-line react-hooks/exhaustive-deps
  return useSyncExternalStore(subscribe, () => points.some(point => authority !== null && authority.point(point).length > 0));
}

type Face = TabsItem & { readonly binding: ExtensionBinding; readonly scope: DetailScope; readonly point: DetailPoint; readonly subject: string | undefined };
/** The page (its scope is another for another object, and for the same one opened again), the point and the offer: not the build of the plugin that serves it. */
type Selection = { readonly scope: DetailScope; readonly point: string; readonly offer: string; readonly focusPanel: boolean };
type Lane = readonly [scope: DetailScope | undefined, point: DetailPoint | undefined, subject: string | undefined];

/** The tabs of others, after the owner's: the owner's point first and then the host's. */
/** What a tab of the strip shows, without what it mounts. */
const heldTab = ({ id, label, note, mark }: Face): TabsItem => ({ id, label, ...(note === undefined ? {} : { note }), ...(mark === undefined ? {} : { mark }) });

function tabFaces(owner: readonly TabsItem[], lanes: readonly Lane[], page: string, entries: readonly PluginEntry[]): readonly Face[] {
  const ids = new Set(owner.map(t => t.id));
  const labels = new Set(owner.map(t => t.label));
  const all = lanes.flatMap(([, point]) => point?.bindings ?? []);
  return lanes.flatMap(([scope, point, subject]) => !scope || !point ? [] : point.bindings.map(binding => {
    // The shell reserves no public owner ID. Keep all owner tabs first and unchanged, including future and deliberately similar IDs.
    let id = `~view/${binding.point}/${binding.offer}`;
    while (ids.has(id)) {
      id = `~${id}`;
    }

    const plugin = pluginOf(binding.offer);
    const theirs = plugin === page ? undefined : { note: `From ${contributorSignature(entries, scope.authority, plugin)}`, mark: contributorMark(entries, scope.authority, plugin) };
    return { binding, scope, point, subject, id, label: bindingLabel(binding, all, labels), ...theirs };
  }));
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
    [key], // eslint-disable-line react-hooks/exhaustive-deps
  );
}

/**
 * A page's header menu, extended with what contributors offer for the point the owner placed there (`adapter` is the owner's outlet member: a detail view's, an overview's or a list's `headerMenuOutlet`). The kit's overflow takes `present` while it renders, so that a header with no
 * item of its own still draws its trigger for these alone, and `items` each time the menu opens: one registration for the page and nothing registered for an item. `present` follows the point (a contributor that comes or goes, a fact that changes, a destination that can or
 * cannot be reached) through one placement of the page and is not computed in a render. One opening at a time: a menu opened again ends the one before, unless a command it chose is running, which holds it until it ends; a scope that ends and a page that goes end every one, and the owner's facts, when they change, are placed again in the ones that live.
 * A window with no notices has nowhere to tell information and extends nothing. `about` is the page's own title (a detail or overview page's heading, a list's title): what a command chosen in this menu says it was chosen for.
 */
export function useHeaderMenu(scope: DetailScope | undefined, adapter: unknown, entries: readonly PluginEntry[], about: string, menuScope?: string, object?: LinkedObject): PageHeaderProps['extendMenu'] {
  const navigation = useContext(ExtensionMenuNavigationContext);
  const notices = useMaybeNotices();
  const actions = useActionHost();
  const [openings] = useState(() => new Set<{ readonly menu: Contributed; readonly point: string }>());
  const outlet = useMemo(() => scope && headerMenuPoint(scope, adapter), [scope, adapter]);
  const linked = useSameObject(object);
  const away = useMemo(() => (linked === undefined ? undefined : awayOf(linked.plugin, linked.connection)), [linked]);
  const acts = useMemo<MenuActs | undefined>(() => {
    if (!scope || !notices) {
      return undefined;
    }

    const { authority } = scope;
    const sidebar = sidebarActs(authority, scope, navigation, notices.store, plugin => contributorName(entries, authority, plugin), actions);
    // The tab of the strip on screen that a view names, as the function that selects it.
    const selectTab = (view: ExtensionBinding) => view.placement === 'detail-tab' || view.placement === 'resource-tab' ? detailMenuTarget(authority, scope, view.point, view.offer) : undefined;

    return {
      ...sidebar,
      linked,
      away,
      destination: binding => {
        const { declaration } = binding;
        const tab = declaration.kind === 'menu' && declaration.action.kind === 'openView' ? menuDestination(binding, authority.point(declaration.action.point), tabPlacementOf(binding)) : undefined;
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
  }, [scope, navigation, notices, entries, actions, linked, away]);
  // Destinations on the strip and backend catalogs can change independently of this point.
  const requests = useMemo(() => scope && outlet && acts
    ? [{ ...outlet, accept: menuScreen(acts, undefined, lentTo(scope.resource, scope.owner, scope.connection)), watch: (rescan: () => void) => {
      const stopTarget = subscribeDetailTarget(scope.authority, rescan);
      const stopCatalog = acts.action?.subscribe(rescan);
      return () => {
        stopTarget();
        stopCatalog?.();
      };
    } }] : [], [scope, outlet, acts]);
  const { displayed } = useDetailPoints(scope, requests);
  const items = useCallback((own: readonly MenuItem[]) => {
    supersedeOthers(openings);

    if (!scope || !outlet || !acts) {
      return [];
    }

    const menu = contributedMenu(scope.authority, own, {
      owner: scope.owner, ownerGeneration: scope.generation, point: outlet.point, context: outlet.context, subject: scope.subject,
      connection: scope.connection, scopeKey: scope.extensionScopeKey, resource: scope.resource, visit: scope.visit, about,
    }, acts);
    if (menu) {
      openings.add({ menu, point: outlet.point });
    }

    return menu ?? [];
  }, [openings, scope, outlet, acts, about]);
  useLayoutEffect(() => () => {
    for (const open of openings) {
      open.menu.retire();
    }

    openings.clear();
  }, [openings, scope, menuScope, actions, linked]);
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
  return scope && outlet && acts ? { present: displayed.length > 0, items, 'data-extension-slot': outlet.point } : undefined;
}

/**
 * What an object's page and the page of a connection give their owner's outlets: the header's menu extension and the strip, from the one scope they share. `about` is the page's heading, which the header's commands say they were chosen for. A page of an object gives `places`, for the
 * host's own points of it: `follower` is what makes them, drawn beside the page.
 */
export function useOwnerOutlets(host: DetailHost, entries: readonly PluginEntry[], about: string, graphOf: Graphs['page'], linked?: LinkedPage, places?: PagePlaces) {
  const owner = useOwnerScope(host);
  const extendMenu = useHeaderMenu(owner.scope, ownData(host.source.view, 'headerMenuOutlet'), entries, about, undefined, linked?.menu);
  const { entry, route, tabs, tabId, source, layout, connections } = host;
  const offered = useResourceOffers(...PAGE_POINTS);
  // A page that had a panel keeps the host's points until it is left, so that the heading of a plugin that is turned off stands where it was.
  const paneled = useResourceOffers('host/resource-panel');
  const [hadPanels, setHadPanels] = useState<typeof route>();
  if (paneled && hadPanels !== route) {
    setHadPanels(route);
  }

  const wanted = (offered || hadPanels === route) && places !== undefined;
  // The page of a connection has the host's point for panels, and keeps it as a page of an object keeps its own.
  const spread = useResourceOffers('host/connection-panel');
  const [hadSpread, setHadSpread] = useState<typeof route>();
  if (spread && hadSpread !== route) {
    setHadSpread(route);
  }

  const panelled = places === undefined && (spread || hadSpread === route) && entry.contribution.pages[route.contribution]?.kind === 'overview';
  const [made, publish] = useState<Hosted>();
  const hosted = wanted || panelled ? made ?? AWAITED : undefined;
  // The one read of the page's record in this draw: the host's points are made from its answer.
  const record = places?.record;
  const at = useRecordShown(record);
  // Awaited until the published answer is for the record the page shows NOW: a record that comes after the page is one render ahead of it.
  const awaited = hosted !== undefined && (hosted.pending || hosted.at !== at);
  return {
    follower: panelled ? <Suspense fallback={null}><ConnectionPlaces host={{ entry, route, tabs, tabId, connections }} entries={entries} layout={layout} publish={publish} /></Suspense> : wanted ? <Suspense fallback={null}><DetailPlaces at={at} recorded={record !== undefined} relationships={places.relationships} names={places.names} answers={source.state.kind !== 'not-found' && source.state.kind !== 'denied'} host={{ entry, route, tabs, tabId, connections }} entries={entries} layout={layout} publish={publish} /></Suspense> : null,
    extendMenu: hosted?.menu ? hosted.menu(extendMenu) : extendMenu,
    renderStrip: entry.generation === undefined ? undefined : (strip: OwnerDetailStrip) => <DetailOutlets strip={strip} entries={entries} owner={owner} hosted={hosted} awaited={awaited} filling={places?.filling} linked={linked} graphOf={graphOf} route={route} tabs={tabs} tabId={tabId} source={source} />,
  };
}

/** The host's points while the code that makes them is on its way: nothing of them yet, and not settled. */
const AWAITED: Hosted = { scope: undefined, point: undefined, subject: undefined, pending: true, menu: undefined };

/** The block of the host's cards and panels as `Staying` takes it: it is of one object, and says so by its key. */
const partsOf = (block: ReactElement | undefined) => (block === undefined ? [] : [{ key: String(block.key), node: block }]);

/** The tab's content behind the rule of a view that leaves (`ViewStays`), where the page has an authority. */
const contributing = (authority: ExtensionAuthority | undefined, binding: ExtensionBinding | undefined, content: ReactNode): ReactNode =>
  authority === undefined ? content : <ViewStays authority={authority} binding={binding}>{content}</ViewStays>;

type Failure = Pick<Selection, 'scope' | 'point' | 'offer'> & { readonly why: string };

/** A section that another plugin adds to the strip: its view, with what the view reads through, which is the same whether it is on screen or kept. */
function ContributedSection({ face, linked, graphOf, authority, failed, onFailed }: {
  readonly face: ReturnType<typeof tabFaces>[number]; readonly linked: LinkedPage | undefined; readonly graphOf: Graphs['page']; readonly authority: ExtensionAuthority | undefined;
  readonly failed: Failure | undefined; readonly onFailed: (failure: Failure | undefined) => void;
}) {
  'use no memo'; // The view is drawn again with the page: it asks the authority, which React does not watch, whether it still stands.
  const contributor = pluginOf(face.binding.offer);
  // A string, so that the graph of a view is the same one for as long as its contributor and the page's resource are.
  const subject = face.subject ?? (linked && JSON.stringify(linked.subject));
  const reads = useViewReads(graphOf, contributor, subject, face.scope.current);
  return <ExtensionView placement={face.point.placement} binding={face.binding} surface={face.scope.owner === HOST_OWNER ? 'resource-tab' : undefined} reads={reads} page={subject}
    // Of a plugin in development a new build is a person's save: it runs.
    held={failed?.scope === face.scope && failed.point === face.binding.point && failed.offer === face.binding.offer && authority?.sourceInfo(contributor)?.dev !== true ? failed.why : undefined}
    onFailed={(why) => {
      onFailed({ scope: face.scope, point: face.binding.point, offer: face.binding.offer, why });
    }}
    onDrawn={() => {
      onFailed(undefined);
    }} />;
}

/** A section of the page's own, with the cards of others where it is an overview. */
function OwnSection({ tab, strip, scope, selected, outleted, around, cards, graphOf }: {
  readonly tab: string; readonly strip: OwnerDetailStrip; readonly scope: DetailScope | undefined; readonly selected: ReturnType<typeof overviewPoints> | undefined; readonly outleted: boolean;
  readonly around: (content: ReactNode) => ReactNode; readonly cards: Hosted['cards']; readonly graphOf: Graphs['page'];
}): ReactNode {
  const { overview, panel } = strip.section(tab);
  const kept = tab !== strip.selected && scope && overview ? overviewPoints(scope, overview) : undefined;
  const shown = { ...strip, selected: tab };
  const drawn = <Staying around={around} items={partsOf(cards?.(shown, graphOf))} />;
  return panel(overview && (outleted
    ? <OwnerCards key={tab} scope={scope} overview={tab === strip.selected ? selected : kept} strip={shown}>{drawn}</OwnerCards>
    : <Fragment key={tab}>{drawn}</Fragment>));
}

/** Only the strip and its one tabpanel change. No document navigation, peer page hook or persisted peer selection. */
function DetailOutlets({ strip, entries, owner, hosted, awaited, filling, linked, graphOf, ...host }: Pick<DetailHost, 'route' | 'tabs' | 'tabId' | 'source'> & { readonly strip: OwnerDetailStrip; readonly entries: readonly PluginEntry[]; readonly owner: OwnerScope; readonly hosted: Hosted | undefined; readonly awaited: boolean; readonly filling: boolean | undefined; readonly linked: LinkedPage | undefined; readonly graphOf: Graphs['page'] }) {
  const { scope, pending } = owner;
  const requests = useMemo(() => detailTabPoint(scope, host.source.view), [scope, host.source.view]);
  const overview = useMemo(() => scope && strip.overview ? overviewPoints(scope, strip.overview) : undefined, [scope, strip.overview]);
  // Whether a view of this page has named outlets for cards: their code is loaded then, and what stands after them stays where it is drawn once it has.
  const [outleted, setOutleted] = useState(false);
  if (!outleted && ownData(strip.overview, 'outlets') !== undefined) {
    setOutleted(true);
  }

  const { displayed, snapshot } = useDetailPoints(scope, requests);
  const navigation = useContext(ExtensionMenuNavigationContext);
  // The window's, and not a scope's, which is away while the next object is looked up: the boundary of a view that leaves must stay.
  const authority = useContext(ExtensionAuthorityContext) ?? undefined;
  const lanes = useMemo<readonly Lane[]>(() => [[scope, displayed[0], undefined], [hosted?.scope, hosted?.point, hosted?.subject]], [scope, displayed, hosted?.scope, hosted?.point, hosted?.subject]);
  const faces = tabFaces(strip.tabs, lanes, host.route.plugin, entries);
  const [choice, choose] = useState<Selection>();
  // The cards and panels of the last object leave through a boundary of their own (`Staying`).
  const around = (content: ReactNode): ReactNode => contributing(authority, undefined, content);
  // The chosen tab is the offer's at that point, whichever build of its plugin serves it: an update, a restart or a reload keeps it chosen, and the new build is drawn by itself.
  const selected = choice && faces.find(face => face.scope === choice.scope && face.binding.point === choice.point && face.binding.offer === choice.offer);
  const subscribeStanding = useCallback((notify: () => void) => authority?.subscribeCatalogue(notify) ?? (() => undefined), [authority]);
  const standing = useSyncExternalStore(subscribeStanding, () => choice && authority?.standing(pluginOf(choice.offer)));
  // The chosen tab as it stands in the strip, and where: what holds its place while its plugin is on its way.
  const [kept, keep] = useState<{ readonly tab: TabsItem; readonly at: number }>();
  if (selected && (kept?.tab.id !== selected.id || kept.at !== faces.indexOf(selected))) {
    keep({ tab: heldTab(selected), at: faces.indexOf(selected) });
  }

  const coming = choice !== undefined && kept !== undefined && !selected && standing === 'starting' ? kept : undefined;
  // A → B → A must not reselect an obsolete choice.
  if (choice && !selected && !coming) {
    choose(undefined);
  }

  const restarting = useSyncExternalStore(subscribeStanding, () => choice !== undefined && authority?.restarting(pluginOf(choice.offer)) === true);

  // A view that comes back does not take the focus again.
  if (coming && choice?.focusPanel) {
    choose({ ...choice, focusPanel: false });
  }

  // The view's own code failed here: a build that replaces it does not run by itself.
  const [failed, setFailed] = useState<Failure>();

  const resolve = useCallback((qualifiedPoint: string, offer: string) => {
    const [at, point] = lanes.find(([, lane]) => lane?.placement.point === qualifiedPoint) ?? [];
    const row = point?.bindings.find(b => b.offer === offer);
    if (!at || !point || !row || !at.current() || !at.authority.eligible(point.placement).includes(row)) {
      return undefined;
    }

    return (stillAllowed?: () => boolean) => {
      if (!at.current() || !at.authority.eligible(point.placement).includes(row) || !at.current() ||
          (stillAllowed !== undefined && !stillAllowed()) || !at.authority.point(qualifiedPoint).includes(row) || !at.current()) {
        return false;
      }

      choose({ scope: at, point: qualifiedPoint, offer, focusPanel: true });

      return true;
    };
  }, [lanes, choose]);
  const { tabs, tabId, route, source } = host;
  const here = scope ?? hosted?.scope;
  const hostedKey = hosted?.scope?.extensionScopeKey;
  useLayoutEffect(() => {
    // A layout reconciliation may just have queued a more current membership. Let that commit own the one-use handoff. A page that is refreshing names no scope key (`useOwnerScope`), so it is not settled either: the handoff waits for the refresh to end, which runs this effect again.
    if (snapshot() !== displayed || document.hidden || source.state.kind === 'loading' || source.refreshing || pending) {
      return;
    }

    const state = tabs.getSnapshot();
    if (state.active !== tabId || state.tabs[tabId]?.location.route !== route) {
      return;
    }

    const detach = here && lanes.some(([, point]) => point) && here.current() ? attachDetailTarget({ scope: here, hosted: hostedKey, resolve }) : undefined;
    navigation?.onDetailReady(tabId, here?.current() ? here : undefined, awaited);
    return detach;
  }, [here, hostedKey, pending, awaited, lanes, resolve, displayed, snapshot, navigation, tabs, tabId, route, source]);
  const peerId = selected?.id;
  useLayoutEffect(() => {
    if (choice?.focusPanel && peerId && here?.current()) {
      const panel = document.getElementById(`${strip.id}-panel`);
      if (panel && !focusEntry(panel)) {
        panel.focus({ preventScroll: true });
      }
    }
  }, [choice, strip.id, peerId, here]);

  const selectedId = selected?.id ?? (coming?.tab.id ?? strip.selected);
  // While its plugin is on its way, the chosen tab keeps its place in the strip.
  const listed: readonly TabsItem[] = faces;
  const others = coming ? listed.toSpliced(coming.at, 0, coming.tab) : listed;
  const slot = [requests[0]?.point, hosted?.scope && 'host/resource-tab'].filter(Boolean).join(' ') || undefined;
  const cards = filling ? undefined : hosted?.cards;
  const places = [...overview?.requests.map(request => request.point) ?? [], ...strip.overview && cards ? hosted?.cardPoints ?? ['host/resource-section', 'host/resource-panel'] : []].join(' ') || undefined;
  return <DetailFocus id={strip.id} selected={selectedId}>
    {scope && (linked ? <Suspense fallback={null}><LinkedFollower authority={scope.authority} visit={scope.visit} page={linked} /></Suspense> : <UnlinkedPage authority={scope.authority} visit={scope.visit} />)}
    <ViewFrame label={strip.region} header={strip.header} fill={!selected && !coming && strip.fill} resetKey={selectedId} tabs={strip.bare ? undefined : <Tabs id={strip.id} label={strip.label} tabs={others.length ? [...strip.tabs, ...others] : strip.tabs} selected={selectedId} data-extension-slot={slot} onSelect={id => {
      const peer = faces.find(face => face.id === id);
      if (peer) {
        const { scope: at, point, binding } = peer;
        if (at.current() && at.authority.eligible(point.placement).includes(binding) && at.current()) {
          choose({ scope: at, point: binding.point, offer: binding.offer, focusPanel: false });
        }
      } else if (strip.tabs.some(tab => tab.id === id)) {
        choose(undefined);
        strip.onSelect(id);
      }
    }} />}>
      <TabPanel id={strip.id} selected={selectedId} alone={strip.bare} data-extension-slot={(selected ?? coming) ? undefined : places}>
        {contributing(authority, selected?.binding, <KeptSections current={selectedId} has={id => faces.some(face => face.id === id) || strip.tabs.some(tab => tab.id === id) || coming?.tab.id === id}>{id => {
          const face = faces.find(each => each.id === id);
          if (face) {
            return <ContributedSection key={`${face.point.placement.generation}/${face.binding.generation}`} face={face} linked={linked} graphOf={graphOf} authority={authority}
              failed={failed} onFailed={setFailed} />;
          }

          return coming?.tab.id === id ? (restarting ? <Restarting /> : <LoadingRegion label={coming.tab.label} />)
            : <OwnSection tab={id} strip={strip} scope={scope} selected={overview} outleted={outleted} around={around} cards={cards} graphOf={graphOf} />;
        }}</KeptSections>)}
      </TabPanel>
    </ViewFrame>
  </DetailFocus>;
}
