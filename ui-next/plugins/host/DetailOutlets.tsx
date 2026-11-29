import { TabPanel, Tabs, type MenuItem, type PageHeaderProps, type TabsItem } from '@omniviewdev/kit';
import type { ExtensionRootV1 } from '@omniviewdev/runtime/ui/v1';
import { useCallback, useContext, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { OwnerDetailStrip } from '../../page/DetailPage';
import { useMaybeNotices } from '../../shell/notices/context';
import { DetailFocus } from './DetailFocus';
import { OverviewOutlets } from './OverviewOutlets';
import { ExtensionView } from './ExtensionView';
import { attachDetailTarget, detailMenuTarget, subscribeDetailTarget } from './detailMenuTarget';
import { bindingLabel, detailTabPoint, headerMenuPoint, useDetailPoints, type DetailPoint } from './detailPlacements';
import { ownData, useOwnerScope, type DetailHost, type DetailScope, type OwnerScope } from './detailScope';
import type { ExtensionBinding, ExtensionPlacement } from './extensionAuthority';
import { contributedMenu, infoNotice, menuScreen, type Contributed, type MenuActs } from './extensionMenu';
import { ExtensionMenuNavigationContext, menuDestination } from './extensionMenuNavigation';
import { nameOf } from './notices';
import type { PluginEntry } from './pluginStore';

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
 * The owner's header menu, extended with what contributors offer for the point the owner placed there. The kit's overflow takes `present` while it renders, so that a header with no item of its own still draws its trigger for these alone, and `items` each time the menu
 * opens: one registration for the page and nothing registered for an item. `present` follows the point (a contributor that comes or goes, a fact that changes, a destination that can or cannot be reached) through one placement of the page and is not computed in a render.
 * One opening at a time: a menu opened again, a scope that ends and a page that goes end the one before, and the owner's facts, when they change, are placed again in the one that lives. A window with no notices has nowhere to tell information and extends nothing.
 */
function useHeaderMenu(scope: DetailScope | undefined, view: unknown, entries: readonly PluginEntry[]): PageHeaderProps['extendMenu'] {
  const navigation = useContext(ExtensionMenuNavigationContext);
  const notices = useMaybeNotices();
  const opening = useRef<{ readonly menu: Contributed; readonly point: string } | undefined>(undefined);
  const outlet = useMemo(() => scope && headerMenuPoint(scope, view), [scope, view]);
  const acts = useMemo<MenuActs | undefined>(() => {
    if (!scope || !notices) {
      return undefined;
    }

    const { authority } = scope;
    // The tab of the strip on screen that a view names, as the function that selects it.
    const selectTab = (view: ExtensionBinding) => view.placement === 'detail-tab' ? detailMenuTarget(authority, scope, view.point, view.offer) : undefined;

    return {
      current: () => scope.current(),
      watch: changed => scope.watch(changed),
      destination: binding => {
        const { declaration } = binding;
        if (declaration.kind !== 'menu' || declaration.action.kind !== 'openView') {
          return undefined;
        }

        const { point } = declaration.action;
        const tab = menuDestination(binding, authority.point(point), 'detail-tab');
        if (tab) {
          return selectTab(tab) ? tab : undefined;
        }

        const sidebar = menuDestination(binding, authority.point(point), 'sidebar');
        return sidebar && navigation?.canOpenSidebar(binding, scope.connection) ? sidebar : undefined;
      },
      info: infoNotice(authority, notices.store, () => scope.current()),
      openView: (binding, demand, destination) => {
        const select = selectTab(destination);
        const current = () => scope.current() && authority.current(demand);
        if (select) {
          select(current);
          authority.endDemand(demand);
        } else if (!navigation?.openSidebar(binding, scope.connection, current)) {
          authority.endDemand(demand);
        }
      },
      name: plugin => nameOf(entries, plugin) ?? plugin,
    };
  }, [scope, navigation, notices, entries]);
  // What the screen reads of the strip on screen is outside the authority: the request says when it may have changed.
  const requests = useMemo(() => scope && outlet && acts
    ? [{ ...outlet, accept: menuScreen(acts), watch: (rescan: () => void) => subscribeDetailTarget(scope.authority, rescan) }] : [], [scope, outlet, acts]);
  const { displayed } = useDetailPoints(scope, requests);
  const items = useCallback((own: readonly MenuItem[]) => {
    opening.current?.menu.retire();
    opening.current = undefined;
    if (!scope || !outlet || !acts) {
      return [];
    }

    const menu = contributedMenu(scope.authority, own, {
      owner: scope.owner, ownerGeneration: scope.generation, point: outlet.point, context: outlet.context, subject: scope.subject,
      connection: scope.connection, scopeKey: scope.extensionScopeKey, visit: scope.visit,
    }, acts);
    opening.current = menu && { menu, point: outlet.point };
    return menu ?? [];
  }, [scope, outlet, acts]);
  useLayoutEffect(() => () => {
    opening.current?.menu.retire();
  }, [scope]);
  useLayoutEffect(() => {
    const open = opening.current;
    if (!open) {
      return;
    }

    if (outlet?.point === open.point) {
      open.menu.replace(outlet.context);
    } else {
      open.menu.retire();
    }
  }, [outlet]);
  return scope && outlet && acts ? { present: displayed.length > 0, items } : undefined;
}

/** What an object's page and the page of a connection give their owner's outlets: the header's menu extension and the strip, from the one scope they share. */
export function useOwnerOutlets(host: DetailHost, entries: readonly PluginEntry[]) {
  const owner = useOwnerScope(host);
  const extendMenu = useHeaderMenu(owner.scope, host.source.view, entries);
  const { entry, route, tabs, tabId, source } = host;
  return {
    extendMenu,
    renderStrip: entry.generation === undefined ? undefined : (strip: OwnerDetailStrip) => <DetailOutlets strip={strip} owner={owner} route={route} tabs={tabs} tabId={tabId} source={source} />,
  };
}

/** Only the strip and its one tabpanel change. No document navigation, peer page hook or persisted peer selection. */
function DetailOutlets({ strip, owner, ...host }: Pick<DetailHost, 'route' | 'tabs' | 'tabId' | 'source'> & { readonly strip: OwnerDetailStrip; readonly owner: OwnerScope }) {
  const { scope, pending } = owner;
  const requests = useMemo(() => detailTabPoint(scope, host.source.view), [scope, host.source.view]);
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
    // A layout reconciliation may just have queued a more current membership. Let that commit own the one-use handoff.
    if (snapshot() !== displayed || document.hidden || source.state.kind === 'loading' || pending) {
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

  const selectedId = selected?.id ?? strip.selected;
  return <DetailFocus id={strip.id} selected={selectedId}>
    <Tabs id={strip.id} label={strip.label} tabs={point ? [...strip.tabs, ...faces] : strip.tabs} selected={selectedId} onSelect={id => {
      const peer = faces.find(face => face.id === id);
      if (peer && point && scope) {
        if (scope.current() && scope.authority.eligible(point.placement).includes(peer.binding) && scope.current()) {
          choose({ placement: point.placement, offer: peer.binding.offer, generation: peer.binding.generation, focusPanel: false });
        }
      } else if (strip.tabs.some(tab => tab.id === id)) {
        choose(undefined);
        strip.onSelect(id);
      }
    }} />
    <TabPanel id={strip.id} selected={selectedId}>
      {selected && point ? <ExtensionView key={`${point.placement.generation}/${selected.binding.generation}`} placement={point.placement} binding={selected.binding}
        root={selected.binding.read ? ownData(host.source.view, 'extensionRoot') as ExtensionRootV1 | undefined : undefined} />
        : strip.panel(scope && strip.overview && <OverviewOutlets key={strip.selected} scope={scope} content={strip.overview} strip={strip} />)}
    </TabPanel>
  </DetailFocus>;
}
