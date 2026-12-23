import { TabPanel, Tabs, ViewFrame, focusEntry, type MenuItem, type PageHeaderProps, type TabsItem } from '@omniviewdev/kit';
import { lazy, Suspense, useCallback, useContext, useLayoutEffect, useMemo, useState } from 'react';
import type { OwnerDetailStrip } from '../../page/DetailPage';
import { useMaybeNotices } from '../../shell/notices/context';
import { useActionHost } from './actions/context';
import { DetailFocus } from './DetailFocus';
import { OverviewOutlets } from './OverviewOutlets';
import { ExtensionView } from './ExtensionView';
import { pluginOf } from './extensionDeclarations';
import { attachDetailTarget, detailMenuTarget, subscribeDetailTarget } from './detailMenuTarget';
import { bindingLabel, detailTabPoint, headerMenuPoint, overviewPoints, useDetailPoints, type DetailPoint } from './detailPlacements';
import { ownData, useOwnerScope, type DetailHost, type DetailScope, type OwnerScope } from './detailScope';
import type { ExtensionBinding, ExtensionPlacement } from './extensionAuthority';
import { contributedMenu, linkedMenu, menuScreen, sidebarActs, supersedeOthers, type Contributed, type LinkedMenu, type MenuActs } from './extensionMenu';
import { ExtensionMenuNavigationContext, menuDestination } from './extensionMenuNavigation';
import { contributorName } from './notices';
import type { PluginEntry } from './pluginStore';
import { ANCHOR, type Graphs } from './graphHost';
import type { TabId } from '../../shell/core/tabs/types';
import type { LinkedPage } from './LinkedFollower';

const LinkedFollower = lazy(async () => import('./LinkedFollower'));

/** Shows the Relationships section of the page in a tab, which lists every link of its object. */
function revealRelationships(tabId: TabId): void {
  const page = [...document.querySelectorAll('[data-page-slot]')].find(one => one.getAttribute('data-tab-id') === tabId);
  page?.querySelector('[data-detail-section="host/relationships"]')?.scrollIntoView({ block: 'start' });
}

/** The page's object, for the items of its header's menu that open what is linked to it: the same for as long as the object is. */
function useSubjectLinks(subject: LinkedPage['subject'] | undefined, tabId: TabId): LinkedMenu | undefined {
  const { plugin, connection, reference } = subject ?? {};
  return useMemo(() => (plugin === undefined || connection === undefined || reference === undefined ? undefined
    : linkedMenu(() => ({ plugin, connection, reference }), () => {
      revealRelationships(tabId);
    })), [plugin, connection, reference, tabId]);
}

/** [viewReads], the same object for as long as the contributor and the page's resource are: a view follows its graph, and would read again for each new one. */
function useViewReads(graphOf: Graphs['page'], contributor: string | undefined, subject: string | undefined, shown: (() => boolean) | undefined) {
  return useMemo(() => (contributor === undefined ? undefined : viewReads(graphOf, contributor, subject, shown)), [graphOf, contributor, subject, shown]);
}

/** What a view of a contributor reads the graph through on the page: rooted at the page's resource where the page has one (`subject`, as text). */
function viewReads(graphOf: Graphs['page'], contributor: string, subject: string | undefined, shown: (() => boolean) | undefined) {
  if (subject === undefined) {
    return { graph: graphOf(contributor) };
  }

  const { plugin, connection, reference } = JSON.parse(subject) as LinkedPage['subject'];
  return { graph: graphOf(contributor, { pluginID: plugin, route: { connection }, reference }, shown), anchor: ANCHOR };
}

type Face = TabsItem & { readonly binding: ExtensionBinding };
type Selection = { readonly placement: ExtensionPlacement; readonly offer: string; readonly generation: number; readonly focusPanel: boolean };
const NO_FACES: readonly Face[] = [];

function tabFaces(owner: readonly TabsItem[], point: DetailPoint | undefined): readonly Face[] {
  if (!point) {
    return NO_FACES;
  }

  const ids = new Set(owner.map(t => t.id));
  const labels = new Set(owner.map(t => t.label));
  return point.bindings.map(binding => {
    // The shell reserves no public owner ID. Keep all owner tabs first and unchanged, including future and deliberately similar IDs.
    let id = `~view/${binding.point}/${binding.offer}`;
    while (ids.has(id)) {
      id = `~${id}`;
    }

    return { binding, id, label: bindingLabel(binding, point.bindings, labels) };
  });
}

/**
 * A page's header menu, extended with what contributors offer for the point the owner placed there (`adapter` is the owner's outlet member: a detail view's, an overview's or a list's `headerMenuOutlet`). The kit's overflow takes `present` while it renders, so that a header with no
 * item of its own still draws its trigger for these alone, and `items` each time the menu opens: one registration for the page and nothing registered for an item. `present` follows the point (a contributor that comes or goes, a fact that changes, a destination that can or
 * cannot be reached) through one placement of the page and is not computed in a render. One opening at a time: a menu opened again ends the one before, unless a command it chose is running, which holds it until it ends; a scope that ends and a page that goes end every one, and the owner's facts, when they change, are placed again in the ones that live.
 * A window with no notices has nowhere to tell information and extends nothing. `about` is the page's own title (a detail or overview page's heading, a list's title): what a command chosen in this menu says it was chosen for.
 */
export function useHeaderMenu(scope: DetailScope | undefined, adapter: unknown, entries: readonly PluginEntry[], about: string, menuScope?: string, linked?: LinkedMenu): PageHeaderProps['extendMenu'] {
  const navigation = useContext(ExtensionMenuNavigationContext);
  const notices = useMaybeNotices();
  const actions = useActionHost();
  const [openings] = useState(() => new Set<{ readonly menu: Contributed; readonly point: string }>());
  const outlet = useMemo(() => scope && headerMenuPoint(scope, adapter), [scope, adapter]);
  const acts = useMemo<MenuActs | undefined>(() => {
    if (!scope || !notices) {
      return undefined;
    }

    const { authority } = scope;
    const sidebar = sidebarActs(authority, scope, navigation, notices.store, plugin => contributorName(entries, authority, plugin), actions);
    // The tab of the strip on screen that a view names, as the function that selects it.
    const selectTab = (view: ExtensionBinding) => view.placement === 'detail-tab' ? detailMenuTarget(authority, scope, view.point, view.offer) : undefined;

    return {
      ...sidebar,
      linked,
      destination: binding => {
        const { declaration } = binding;
        const tab = declaration.kind === 'menu' && declaration.action.kind === 'openView' ? menuDestination(binding, authority.point(declaration.action.point), 'detail-tab') : undefined;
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
  }, [scope, navigation, notices, entries, actions, linked]);
  // Destinations on the strip and backend catalogs can change independently of this point.
  const requests = useMemo(() => scope && outlet && acts
    ? [{ ...outlet, accept: menuScreen(acts), watch: (rescan: () => void) => {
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
      connection: scope.connection, scopeKey: scope.extensionScopeKey, visit: scope.visit, about,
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
  }, [openings, scope, menuScope, actions]);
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

/** What an object's page and the page of a connection give their owner's outlets: the header's menu extension and the strip, from the one scope they share. `about` is the page's heading, which the header's commands say they were chosen for. */
export function useOwnerOutlets(host: DetailHost, entries: readonly PluginEntry[], about: string, graphOf: Graphs['page'], linked?: LinkedPage) {
  const owner = useOwnerScope(host);
  const extendMenu = useHeaderMenu(owner.scope, ownData(host.source.view, 'headerMenuOutlet'), entries, about, undefined, useSubjectLinks(linked?.subject, host.tabId));
  const { entry, route, tabs, tabId, source } = host;
  return {
    extendMenu,
    renderStrip: entry.generation === undefined ? undefined : (strip: OwnerDetailStrip) => <DetailOutlets strip={strip} owner={owner} linked={linked} graphOf={graphOf} route={route} tabs={tabs} tabId={tabId} source={source} />,
  };
}

/** Only the strip and its one tabpanel change. No document navigation, peer page hook or persisted peer selection. */
function DetailOutlets({ strip, owner, linked, graphOf, ...host }: Pick<DetailHost, 'route' | 'tabs' | 'tabId' | 'source'> & { readonly strip: OwnerDetailStrip; readonly owner: OwnerScope; readonly linked: LinkedPage | undefined; readonly graphOf: Graphs['page'] }) {
  const { scope, pending } = owner;
  const requests = useMemo(() => detailTabPoint(scope, host.source.view), [scope, host.source.view]);
  const overview = useMemo(() => scope && strip.overview ? overviewPoints(scope, strip.overview) : undefined, [scope, strip.overview]);
  const { displayed, snapshot } = useDetailPoints(scope, requests);
  const point = displayed[0];
  const navigation = useContext(ExtensionMenuNavigationContext);
  const faces = tabFaces(strip.tabs, point);
  const [choice, choose] = useState<Selection>();
  const selected = choice?.placement === point?.placement && choice
    ? faces.find(face => face.binding.offer === choice.offer && face.binding.generation === choice.generation) : undefined;
  // Re-admission, replacement and A → B → A must not reselect an obsolete choice.
  if (choice && !selected) {
    choose(undefined);
  }

  const resolve = useCallback((qualifiedPoint: string, offer: string) => {
    if (!scope || point?.placement.point !== qualifiedPoint || !scope.current()) {
      return undefined;
    }

    const row = point.bindings.find(b => b.offer === offer);
    if (!row || !scope.authority.eligible(point.placement).includes(row)) {
      return undefined;
    }

    return (stillAllowed?: () => boolean) => {
      if (!scope.current() || !scope.authority.eligible(point.placement).includes(row) || !scope.current() ||
          (stillAllowed !== undefined && !stillAllowed()) || !scope.authority.point(qualifiedPoint).includes(row) || !scope.current()) {
        return false;
      }

      choose({ placement: point.placement, offer, generation: row.generation, focusPanel: true });
      return true;
    };
  }, [scope, point, choose]);
  const { tabs, tabId, route, source } = host;
  useLayoutEffect(() => {
    // A layout reconciliation may just have queued a more current membership. Let that commit own the one-use handoff. A page that is refreshing names no scope key (`useOwnerScope`), so it is not settled either: the handoff waits for the refresh to end, which runs this effect again.
    if (snapshot() !== displayed || document.hidden || source.state.kind === 'loading' || source.refreshing || pending) {
      return;
    }

    const here = tabs.getSnapshot();
    if (here.active !== tabId || here.tabs[tabId]?.location.route !== route) {
      return;
    }

    const detach = scope && point && scope.current() ? attachDetailTarget({ scope, resolve }) : undefined;
    navigation?.onDetailReady(tabId, scope?.current() ? scope : undefined);
    return detach;
  }, [scope, pending, point, resolve, displayed, snapshot, navigation, tabs, tabId, route, source]);
  const peerId = selected?.id;
  useLayoutEffect(() => {
    if (choice?.focusPanel && peerId && scope?.current()) {
      const panel = document.getElementById(`${strip.id}-panel`);
      if (panel && !focusEntry(panel)) {
        panel.focus({ preventScroll: true });
      }
    }
  }, [choice, strip.id, peerId, scope]);

  const selectedId = selected?.id ?? strip.selected;
  const contributor = selected && pluginOf(selected.binding.offer);
  // A string, so that the graph of a view is the same one for as long as its contributor and the page's resource are.
  const subject = linked && JSON.stringify(linked.subject);
  const reads = useViewReads(graphOf, contributor, subject, scope?.current);
  return <DetailFocus id={strip.id} selected={selectedId}>
    {linked && scope && <Suspense fallback={null}><LinkedFollower authority={scope.authority} visit={scope.visit} page={linked} /></Suspense>}
    <ViewFrame label={strip.region} header={strip.header} fill={!selected && strip.fill} resetKey={selectedId} tabs={<Tabs id={strip.id} label={strip.label} tabs={point ? [...strip.tabs, ...faces] : strip.tabs} selected={selectedId} data-extension-slot={requests[0]?.point} onSelect={id => {
      const peer = faces.find(face => face.id === id);
      if (peer && point && scope) {
        if (scope.current() && scope.authority.eligible(point.placement).includes(peer.binding) && scope.current()) {
          choose({ placement: point.placement, offer: peer.binding.offer, generation: peer.binding.generation, focusPanel: false });
        }
      } else if (strip.tabs.some(tab => tab.id === id)) {
        choose(undefined);
        strip.onSelect(id);
      }
    }} />}>
      <TabPanel id={strip.id} selected={selectedId} data-extension-slot={selected ? undefined : overview?.requests.map(request => request.point).join(' ')}>
        {selected && point ? <ExtensionView key={`${point.placement.generation}/${selected.binding.generation}`} placement={point.placement} binding={selected.binding} reads={reads} />
          : strip.panel(scope && overview && <OverviewOutlets key={strip.selected} scope={scope} overview={overview} strip={strip} />)}
      </TabPanel>
    </ViewFrame>
  </DetailFocus>;
}
