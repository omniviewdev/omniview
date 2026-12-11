import { TabPanel, Tabs, ViewFrame, type MenuItem, type PageHeaderProps, type TabsItem } from '@omniviewdev/kit';
import type { ExtensionRootV1 } from '@omniviewdev/runtime/ui/v1';
import { useCallback, useContext, useLayoutEffect, useMemo, useState, type ReactNode } from 'react';
import type { OwnerDetailStrip } from '../../page/DetailPage';
import { useMaybeNotices } from '../../shell/notices/context';
import { DetailFocus } from './DetailFocus';
import { OverviewOutlets } from './OverviewOutlets';
import { ExtensionView } from './ExtensionView';
import { attachDetailTarget, detailMenuTarget, subscribeDetailTarget } from './detailMenuTarget';
import { bindingLabel, detailTabPoint, headerMenuPoint, overviewPoints, useDetailPoints, type DetailPoint } from './detailPlacements';
import { ownData, useOwnerScope, type DetailHost, type DetailScope, type OwnerScope } from './detailScope';
import type { ExtensionBinding, ExtensionPlacement } from './extensionAuthority';
import { contributedMenu, menuScreen, sidebarActs, supersedeOthers, type Contributed, type MenuActs } from './extensionMenu';
import { ExtensionMenuNavigationContext, menuDestination } from './extensionMenuNavigation';
import { contributorName } from './notices';
import type { PluginEntry } from './pluginStore';

type Face = TabsItem & { readonly binding: ExtensionBinding };
type Selection = { readonly placement: ExtensionPlacement; readonly offer: string; readonly generation: number; readonly focusPanel: boolean };
type HostTab = { readonly label: string; readonly panel: ReactNode };
const NO_FACES: readonly Face[] = [];

function hostFace(owner: readonly TabsItem[], label: string): TabsItem {
  let id = '~host/detail';
  for (;;) {
    const candidate = id;
    if (!owner.some(tab => tab.id === candidate)) {
      break;
    }

    id = `~${candidate}`;
  }

  let name = label;
  for (;;) {
    const candidate = name;
    if (!owner.some(tab => tab.label === candidate)) {
      break;
    }

    name = `${candidate} (host)`;
  }

  return { id, label: name };
}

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
export function useHeaderMenu(scope: DetailScope | undefined, adapter: unknown, entries: readonly PluginEntry[], about: string, menuScope?: string): PageHeaderProps['extendMenu'] {
  const navigation = useContext(ExtensionMenuNavigationContext);
  const notices = useMaybeNotices();
  const [openings] = useState(() => new Set<{ readonly menu: Contributed; readonly point: string }>());
  const outlet = useMemo(() => scope && headerMenuPoint(scope, adapter), [scope, adapter]);
  const acts = useMemo<MenuActs | undefined>(() => {
    if (!scope || !notices) {
      return undefined;
    }

    const { authority } = scope;
    const sidebar = sidebarActs(authority, scope, navigation, notices.store, plugin => contributorName(entries, authority, plugin));
    // The tab of the strip on screen that a view names, as the function that selects it.
    const selectTab = (view: ExtensionBinding) => view.placement === 'detail-tab' ? detailMenuTarget(authority, scope, view.point, view.offer) : undefined;

    return {
      ...sidebar,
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
  }, [scope, navigation, notices, entries]);
  // What the screen reads of the strip on screen is outside the authority: the request says when it may have changed.
  const requests = useMemo(() => scope && outlet && acts
    ? [{ ...outlet, accept: menuScreen(acts), watch: (rescan: () => void) => subscribeDetailTarget(scope.authority, rescan) }] : [], [scope, outlet, acts]);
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
  }, [openings, scope, menuScope]);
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
export function useOwnerOutlets(host: DetailHost, entries: readonly PluginEntry[], about: string, hostTab?: HostTab) {
  const owner = useOwnerScope(host);
  const extendMenu = useHeaderMenu(owner.scope, ownData(host.source.view, 'headerMenuOutlet'), entries, about);
  const { entry, route, tabs, tabId, source } = host;
  return {
    extendMenu,
    renderStrip: entry.generation === undefined && hostTab === undefined ? undefined : (strip: OwnerDetailStrip) => (
      <DetailOutlets strip={strip} owner={owner} route={route} tabs={tabs} tabId={tabId} source={source} hostTab={hostTab} />
    ),
  };
}

/** Only the strip and its one tabpanel change. No document navigation, peer page hook or persisted peer selection. */
function DetailOutlets({ strip, owner, hostTab, ...host }: Pick<DetailHost, 'route' | 'tabs' | 'tabId' | 'source'> & { readonly strip: OwnerDetailStrip; readonly owner: OwnerScope; readonly hostTab: HostTab | undefined }) {
  const { scope, pending } = owner;
  const requests = useMemo(() => detailTabPoint(scope, host.source.view), [scope, host.source.view]);
  const overview = useMemo(() => scope && strip.overview ? overviewPoints(scope, strip.overview) : undefined, [scope, strip.overview]);
  const { displayed, snapshot } = useDetailPoints(scope, requests);
  const point = displayed[0];
  const navigation = useContext(ExtensionMenuNavigationContext);
  const extra = hostTab && hostFace(strip.tabs, hostTab.label);
  const ownTabs = extra ? [...strip.tabs, extra] : strip.tabs;
  const faces = tabFaces(ownTabs, point);
  const [hostSelected, selectHost] = useState(false);
  if (hostSelected && extra === undefined) {
    selectHost(false);
  }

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

      selectHost(false);
      choose({ placement: point.placement, offer, generation: row.generation, focusPanel: true });
      return true;
    };
  }, [scope, point, selectHost, choose]);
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
      document.getElementById(`${strip.id}-panel`)?.focus({ preventScroll: true });
    }
  }, [choice, strip.id, peerId, scope]);

  const selectedHost = hostSelected ? extra : undefined;
  const selectedId = selectedHost?.id ?? selected?.id ?? strip.selected;
  return <DetailFocus id={strip.id} selected={selectedId}>
    <ViewFrame label={strip.region} header={strip.header} fill={!selected && !selectedHost && strip.fill} resetKey={selectedId} tabs={<Tabs id={strip.id} label={strip.label} tabs={point ? [...ownTabs, ...faces] : ownTabs} selected={selectedId} data-extension-slot={requests[0]?.point} onSelect={id => {
      if (id === extra?.id) {
        choose(undefined);
        selectHost(true);
        return;
      }

      const peer = faces.find(face => face.id === id);
      if (peer && point && scope) {
        if (scope.current() && scope.authority.eligible(point.placement).includes(peer.binding) && scope.current()) {
          selectHost(false);
          choose({ placement: point.placement, offer: peer.binding.offer, generation: peer.binding.generation, focusPanel: false });
        }
      } else if (strip.tabs.some(tab => tab.id === id)) {
        selectHost(false);
        choose(undefined);
        strip.onSelect(id);
      }
    }} />}>
      <TabPanel id={strip.id} selected={selectedId} data-extension-slot={selected !== undefined || selectedHost ? undefined : overview?.requests.map(request => request.point).join(' ')}>
        {selectedHost ? hostTab?.panel : selected && point ? <ExtensionView key={`${point.placement.generation}/${selected.binding.generation}`} placement={point.placement} binding={selected.binding}
          root={selected.binding.read ? ownData(host.source.view, 'extensionRoot') as ExtensionRootV1 | undefined : undefined} />
          : strip.panel(scope && overview && <OverviewOutlets key={strip.selected} scope={scope} overview={overview} strip={strip} />)}
      </TabPanel>
    </ViewFrame>
  </DetailFocus>;
}
