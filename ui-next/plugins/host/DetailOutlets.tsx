import { TabPanel, Tabs, type MenuItem, type TabsItem } from '@omniviewdev/kit';
import type { ExtensionRootV1 } from '@omniviewdev/runtime/ui/v1';
import { useCallback, useContext, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { OwnerDetailStrip } from '../../page/DetailPage';
import { useNotices } from '../../shell';
import { DetailFocus } from './DetailFocus';
import { OverviewOutlets } from './OverviewOutlets';
import { ExtensionView } from './ExtensionView';
import { attachDetailTarget, detailMenuTarget } from './detailMenuTarget';
import { bindingLabel, detailTabPoint, headerMenuPoint, useDetailPoints, type DetailPoint } from './detailPlacements';
import { ownData, useOwnerScope, type DetailHost, type DetailScope, type OwnerScope } from './detailScope';
import type { ExtensionBinding, ExtensionPlacement } from './extensionAuthority';
import { contributedMenu, infoNotice, withContributions, type Contributed, type MenuActs } from './extensionMenu';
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

/** The owner's header menu, extended with the items contributors offer for the point the owner placed there, when it opens. One opening at a time: a menu opened again, a scope that ends and a page that goes end the one before. */
function useHeaderMenu(scope: DetailScope | undefined, view: unknown, entries: readonly PluginEntry[]) {
  const navigation = useContext(ExtensionMenuNavigationContext);
  const { store } = useNotices();
  const opening = useRef<Contributed | undefined>(undefined);
  useLayoutEffect(() => () => {
    opening.current?.retire();
  }, [scope]);
  return useCallback((own: readonly MenuItem[]) => {
    opening.current?.retire();
    opening.current = undefined;
    const outlet = scope && headerMenuPoint(scope, view);
    if (!scope || !outlet) {
      return own;
    }

    const { authority } = scope;
    // The tab of the strip on screen that an item names, as the function that selects it.
    const tab = (binding: ExtensionBinding) => {
      const { declaration } = binding;
      const target = declaration.kind === 'menu' && declaration.action.kind === 'openView' ? menuDestination(binding, authority.point(declaration.action.point), 'detail-tab') : undefined;
      return target && detailMenuTarget(authority, scope, target.point, target.offer);
    };

    const acts: MenuActs = {
      current: scope.current,
      watch: scope.watch,
      reach: binding => tab(binding) !== undefined || navigation?.canOpenSidebar(binding, scope.connection) === true,
      info: infoNotice(authority, store, scope.current),
      openView: (binding, demand) => {
        const select = tab(binding);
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
    opening.current = contributedMenu(authority, own, {
      owner: scope.owner, ownerGeneration: scope.generation, point: outlet.point, context: outlet.context, subject: scope.subject,
      connection: scope.connection, scopeKey: scope.extensionScopeKey, visit: scope.visit,
    }, acts);
    return withContributions(own, opening.current);
  }, [scope, view, navigation, store, entries]);
}

/** What an object's page and the page of a connection give their owner's outlets: the header's menu extension and the strip, from the one scope they share. */
export function useOwnerOutlets(host: DetailHost, entries: readonly PluginEntry[]) {
  const owner = useOwnerScope(host);
  const extendMenu = useHeaderMenu(owner.scope, host.source.view, entries);
  const { entry, route, tabs, tabId, source } = host;
  return {
    extendMenu: owner.scope && extendMenu,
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
