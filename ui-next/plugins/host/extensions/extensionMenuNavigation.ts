import type { LinkedResource } from '@omniviewdev/kit';
import { placementTakes, type PlacementOf } from '@omniviewdev/runtime/internal/extensions-v2';
import { createContext, useLayoutEffect, useMemo, useState } from 'react';
import { nameOf } from '../../../page';
import type { ModifierEvent, NoticesStore, Route, TabId, TabsStore } from '../../../shell';
import {
  navigationOrigin,
  sameRoute,
  staleOrigin,
  type ExtensionViewRoute,
  type NavigationOrigin,
} from '../../../shell/core/tabs';
import { detailMenuTarget } from '../detail/detailMenuTarget';
import { detailIdentityOf, detailResourceParams, type DetailOrigin } from '../detail/detailScope';
import type { ExtensionAuthority, ExtensionBinding } from './extensionAuthority';
import { openViewActionOf } from './extensionDeclarations';
import type { ShellOrigin } from '../panel/resourceShells';
import type { OpenView } from '../window/useViewNavigation';

/**
 * What a surface says of the object whose detail page an item opens: the plugin and the connection it is read in, the key the object is known by (`extensionScopeKey`), the route of its page, and whether the surface still stands (`current`, and `onRetire` to hear that it may not). `current` must hold across the
 * navigation the item makes: it is asked once more when the page is ready. A terminal session's origin is one (`ShellOrigin`), and so is a list's row.
 */
export type DetailLaunch = Pick<
  ShellOrigin,
  'entry' | 'connection' | 'extensionScopeKey' | 'route' | 'current' | 'onRetire'
>;

/** Host-only. A menu names a sibling offer; it cannot supply a route, parameters or navigation callbacks. */
export type ExtensionMenuNavigation = {
  readonly canOpenSidebar: (menu: ExtensionBinding, connection: string | undefined) => boolean;
  readonly openSidebar: (
    menu: ExtensionBinding,
    connection: string | undefined,
    current: () => boolean,
  ) => boolean;
  /** A view that a panel's heading opens: the offer's own, at the sidebar the window has mounted, in the connection of the page. */
  readonly canOpenOwnView: (offer: string, connection: string | undefined) => boolean;
  readonly openOwnView: (
    offer: string,
    connection: string | undefined,
    current: () => boolean,
  ) => boolean;
  /**
   * A contributed view opens one of its OWN plugin's views of the sidebar, with parameters (`useOpenPage`, a `Link`): `target` is `{ page, params? }` as the plugin wrote it, `page` the id of its offer alone, so that no other plugin's view can
   * be named. It takes a person's press, one for each opening. `views` finds it in the sidebar of the calling view's own place; one that is not there now is said to the person. `current` must hold until the move is made.
   */
  readonly openOwnPage: (
    contributor: string,
    views: OwnViews | undefined,
    target: unknown,
    how: OwnPageHow,
    current: () => boolean,
  ) => void;
  /**
   * The views of the sidebar of `owner` in `connection`, for a view that stands on one of that plugin's pages and has no lease of its own there (a tab, a panel): as the sidebar lists them where the rail shows it. Where the rail shows another
   * plugin's, any that the owner's point declares: its conditions are not judged, and the view that opens says it if it cannot show.
   */
  readonly viewsAt: (owner: string, connection: string | undefined) => OwnViews;
  readonly canOpenDetail: (menu: ExtensionBinding, origin: DetailLaunch) => boolean;
  readonly openDetail: (
    menu: ExtensionBinding,
    origin: DetailLaunch,
    current: () => boolean,
  ) => boolean;
  readonly onDetailReady: (
    tabId: TabId,
    origin: DetailOrigin | undefined,
    awaited?: boolean,
  ) => void;
  /** A command asks to open a page of its OWN plugin in a new tab that does not take the focus (never the owner's, never a route it supplies), read in `connection` when it names one. False when the plugin has no such page. */
  readonly openPage: (
    contributor: string,
    page: string,
    params: Readonly<Record<string, string>>,
    connection: string | undefined,
  ) => boolean;
  /** `CommandHost.tells`. */
  readonly tells?: ((contributor: string, since: number) => Promise<boolean>) | undefined;
  /** Whether the window has a page that shows a resource. */
  readonly opensResource?: ((resource: LinkedResource) => boolean) | undefined;
};

export const ExtensionMenuNavigationContext = createContext<ExtensionMenuNavigation | null>(null);

/** Finds a view of one sidebar by its offer, as it is offered now: where the move to it goes, and whether it is still offered when the move is made. */
export type OwnViews = (
  offer: string,
) => { readonly route: ExtensionViewRoute; readonly stands: () => boolean } | undefined;

/** How the person asked for a view: the press of a link, or a call that wants a new tab. */
export type OwnPageHow = {
  readonly event?: ModifierEvent | undefined;
  readonly newTab?: boolean | undefined;
};

/**
 * Resolve the exact admitted destination of a menu item or of an item of a bar. Never use the first matching label or expose a contributor page. A menu's destination is a view of its own owner, of the load of it that the menu was issued from. An item of a bar, and an item of the host's menu of a resource that names a
 * sidebar, is the host's, which owns no view: it names a view of the plugin whose sidebar the window has mounted, `owner`, and `candidates` are the bindings that sidebar admits as they stand, so there is no load of the owner to hold it to.
 */
export function menuDestination(
  menu: ExtensionBinding,
  candidates: readonly ExtensionBinding[],
  placement: PlacementOf<'view'>,
  owner?: string,
): ExtensionBinding | undefined {
  const action = openViewActionOf(menu.declaration);
  if (action === undefined || !placementTakes(menu.placement, 'openView')) {
    return undefined;
  }

  const { point, offer } = action;
  const own = owner === undefined;
  const contributor = menu.offer.slice(0, menu.offer.indexOf('/') + 1);
  if (!point.startsWith(own ? menu.point.slice(0, menu.point.indexOf('/') + 1) : `${owner}/`)) {
    return undefined;
  }

  return candidates.find(
    (candidate) =>
      candidate.point === point &&
      candidate.offer === `${contributor}${offer}` &&
      candidate.placement === placement &&
      (!own || candidate.ownerGeneration === menu.ownerGeneration) &&
      candidate.contributorGeneration === menu.contributorGeneration,
  );
}

/** Where a menu's item opens a tab: the host's own tab for a menu of the host, else a tab of the owner's page. */
export const tabPlacementOf = (menu: ExtensionBinding): 'resource-tab' | 'detail-tab' =>
  menu.placement === 'resource-item' ? 'resource-tab' : 'detail-tab';

type Locator = {
  readonly route: Route;
  readonly detail: DetailOrigin;
  /** What the person calls the object, for what is said to them of it. */
  readonly object: string;
  /** Whether the page, which may state the tab points it places, can be the place of a tab of this point. */
  readonly places: (point: string) => boolean;
};

/** Only declared resource identity enters ordinary tab history. Terminal/container attributes stay with the terminal owner. */
function detailLocator(origin: DetailLaunch): Locator | undefined {
  const { entry, connection, extensionScopeKey } = origin;
  const { page, params } = origin.route;
  const identity = params && detailIdentityOf(entry.contribution.pages, page, params);
  const keys = identity && detailResourceParams(identity, params);
  if (!identity || !keys || !origin.current()) {
    return undefined;
  }

  // None for the host's own page of an object, which no plugin declares and which places the host's points alone.
  const declared = Object.hasOwn(entry.contribution.pages, page)
    ? entry.contribution.pages[page]
    : undefined;
  const definition = declared?.kind === 'detail' ? declared.definition : undefined;

  return {
    detail: { owner: entry.id, connection, extensionScopeKey, route: { page, params: keys } },
    route: { plugin: entry.id, contribution: page, params: { ...keys, connection } },
    object: definition ? nameOf(definition, keys) : keys[identity.name],
    places: (point) =>
      point.startsWith('host/') ||
      (definition !== undefined &&
        (definition.tabPoints?.some((local) => `${entry.id}/${local}` === point) ?? true)),
  };
}

type Intent = {
  /** What the person calls the object the page is of. */
  readonly object: string;
  /** Where the push put the tab. The intent is for this very showing of the page: Back and then Forward return to an equal route at another location, and the tab model calls that origin stale. */
  readonly arrival: NavigationOrigin;
  readonly detail: DetailOrigin;
  readonly binding: ExtensionBinding;
  readonly menu: ExtensionBinding;
  readonly current: () => boolean;
  readonly onRetire: DetailLaunch['onRetire'];
  readonly consume: () => boolean;
};

/** One window-local intent. It follows a successful guarded push, never a tab's saved data or Back/Forward history. */
export function useDetailMenuNavigation(
  tabs: TabsStore,
  authority: ExtensionAuthority | null,
  open: OpenView,
  notices: NoticesStore,
) {
  const [intent, setIntent] = useState<Intent>();
  // The pages of the owner whose key a surface named wrongly, which the console has been told of: once for each page, whoever opened it and for whatever object.
  const [told] = useState(() => new Set<string>());
  useLayoutEffect(() => {
    if (!intent || !authority) {
      return;
    }

    const retire = () => {
      const state = tabs.getSnapshot();
      if (staleOrigin(state, intent.arrival) || !intent.current()) {
        intent.consume();
        setIntent((previous) => (previous === intent ? undefined : previous));
      }
    };

    const stops = [
      tabs.subscribe(retire),
      authority.subscribePoint(intent.menu.point, retire),
      authority.subscribePoint(intent.binding.point, retire),
      intent.onRetire(retire),
    ];
    retire();
    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  }, [authority, tabs, intent]);

  return useMemo<
    Pick<ExtensionMenuNavigation, 'canOpenDetail' | 'openDetail' | 'onDetailReady'>
  >(() => {
    function resolve(menu: ExtensionBinding, origin: DetailLaunch) {
      const declaration = menu.declaration;
      if (
        !authority ||
        declaration.kind !== 'menu' ||
        declaration.action.kind !== 'openView' ||
        !(menu.placement === 'resource-item' || menu.point.startsWith(`${origin.entry.id}/`)) ||
        !authority.point(menu.point).includes(menu)
      ) {
        return undefined;
      }

      const binding = menuDestination(
        menu,
        authority.point(declaration.action.point),
        tabPlacementOf(menu),
      );
      const locator = binding && detailLocator(origin);
      const from = navigationOrigin(tabs.getSnapshot());
      if (!binding || !locator || !from.id || !from.location || !locator.places(binding.point)) {
        return undefined;
      }

      const select = detailMenuTarget(authority, locator.detail, binding.point, binding.offer);
      if (select) {
        return { binding, locator, from, select };
      }

      const here = from.location.route;
      if (
        here.kind === undefined &&
        here.plugin === locator.route.plugin &&
        here.contribution === locator.route.contribution &&
        (here.params.connection === undefined || here.params.connection === origin.connection) &&
        Object.entries(locator.detail.route.params).every(
          ([key, value]) => here.params[key] === value,
        )
      ) {
        // Same locator does not prove same incarnation. Do not push the page again to force eligibility.
        return undefined;
      }

      return { binding, locator, from, select: undefined };
    }

    return {
      canOpenDetail: (menu, origin) => resolve(menu, origin) !== undefined,
      openDetail(menu, origin, current) {
        const found = current() ? resolve(menu, origin) : undefined;
        if (!authority || !found) {
          return false;
        }

        if (found.select) {
          return found.select(current);
        }

        const { binding, locator, from } = found;
        const valid = () =>
          current() &&
          origin.current() &&
          authority.point(menu.point).includes(menu) &&
          authority.point(binding.point).includes(binding);
        open(locator.route, 'here', 'menu', valid, from, () => {
          const arrived = navigationOrigin(tabs.getSnapshot());
          if (
            arrived.id &&
            arrived.id === from.id &&
            arrived.location &&
            sameRoute(arrived.location.route, locator.route) &&
            valid()
          ) {
            let consumed = false;
            setIntent({
              arrival: arrived,
              object: locator.object,
              detail: locator.detail,
              menu,
              binding,
              current: valid,
              onRetire: origin.onRetire,
              consume: () => {
                if (consumed) {
                  return false;
                }

                consumed = true;
                return true;
              },
            });
          }
        });
        return true;
      },
      onDetailReady(tabId, detail, awaited) {
        // A tab of the host's points is not refused while the host has yet to answer of the record the page shows.
        if (
          intent?.arrival.id !== tabId ||
          (awaited === true && intent.binding.placement === 'resource-tab') ||
          !intent.consume()
        ) {
          return;
        }

        setIntent((previous) => (previous === intent ? undefined : previous));
        const { binding, menu, object, current } = intent;
        // A choice that no longer stands, which the person has left or the window has withdrawn, is nothing to tell them.
        if (!authority || staleOrigin(tabs.getSnapshot(), intent.arrival) || !current()) {
          return;
        }

        // The page that reported itself ready is the one whose strip answers (`detailMenuTarget` holds the object to the same key and the same incarnation as the surface that opened it).
        const wanted = intent.detail.extensionScopeKey;
        if (
          detail !== undefined &&
          detailMenuTarget(authority, intent.detail, binding.point, binding.offer)?.(current) ===
            true
        ) {
          return;
        }

        // The page is ready and settled and does not show the view that was chosen: the page names another object than the surface did (the developer's mistake, said once for the page), or does not place that tab for this object.
        const page = `${intent.detail.owner}/${intent.detail.route.page}`;
        if (
          detail !== undefined &&
          binding.placement === 'detail-tab' &&
          detail.extensionScopeKey !== wanted &&
          !told.has(page)
        ) {
          told.add(page);
          console.warn(
            `[plugins] ${page}: a view was chosen for the object "${wanted}", which is not the key this page gives its object ("${detail.extensionScopeKey}"), so no tab was selected. A list states the page's key in rowDetail's key.`,
          );
        }

        notices
          .forSource(binding.offer.slice(0, binding.offer.indexOf('/')))
          .notify({
            title: menu.declaration.label,
            detail: `That view is not available for ${object}.`,
            severity: 'info',
            initiator: 'user',
          });
      },
    };
  }, [authority, intent, open, tabs, notices, told]);
}
