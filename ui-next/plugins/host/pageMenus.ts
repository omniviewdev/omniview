import type { MenuItem, MenuSource, PageHeaderProps } from '@omniviewdev/kit';
import { useCallback, useContext, useLayoutEffect, useMemo, useRef } from 'react';
import type { ListPageDefinition, ListPageProps } from '../../page';
import { useMaybeNotices } from '../../shell/notices/context';
import type { CustomPageContextV1 } from '../contract/v1';
import { useHeaderMenu } from './DetailOutlets';
import { outletOf } from './detailPlacements';
import { ownData, placeNow, useListScope, type PlaceHost } from './detailScope';
import { ExtensionAuthorityContext } from './extensionAuthorityContext';
import { contributedMenu, sidebarActs, withContributions, type Contributed } from './extensionMenu';
import { ExtensionMenuNavigationContext } from './extensionMenuNavigation';
import { nameOf } from './notices';
import type { PluginEntry } from './pluginStore';

// The menus that a page of the owner registers itself and fills when they open: the rows of a list (one menu for the table) and the cards, rows and header of a custom page (one for each of the page's `useMenu`s). The page's own items come first and what contributors offer follows
// after a separator, through the helper every menu shares (`extensionMenu.ts`). Nothing is subscribed, placed or made until a menu opens: the page's scope is read from the stores then, and a menu that is not open costs the page nothing. A list's header is the one menu that is drawn
// before it opens (its trigger needs to know whether it has anything to add), so it is a live scope, as a detail page's is, and only while the list says it has a header outlet.

type Outlet = { readonly point: string; readonly context: Readonly<Record<string, unknown>> };
type Opening = { readonly menu: Contributed; readonly point: string; readonly key: string };

/**
 * The openings of a page's menus. ONE at a time: a menu opened again, the page's place changing (another route, another load of the plugin) and the page going end the one before, as the kit's menu host has one menu open in the document. `open` answers the items to show for an
 * outlet and the key of what the menu is about (a row's, a card's), or `own` as it is when nothing can be added: the window has no authority or notices, the page is not the one on screen, or its connection is not connected. `refresh` is for the surface that learns that the
 * facts of the open menu's subject changed: it is asked what the subject's outlet is now, and the facts are placed again or the opening ends.
 */
function usePageMenus(host: PlaceHost, entries: readonly PluginEntry[], bare: boolean) {
  const authority = useContext(ExtensionAuthorityContext);
  const navigation = useContext(ExtensionMenuNavigationContext);
  const notices = useMaybeNotices();
  const opening = useRef<Opening | undefined>(undefined);
  // What is read when a menu opens, and not before: the names of the contributors and what the window can open. They change without the page changing, and a menu that is not open has no use for them.
  const latest = useRef({ navigation, entries });
  useLayoutEffect(() => {
    latest.current = { navigation, entries };
  }, [navigation, entries]);
  const { entry, route, tabs, tabId, connections } = host;
  const { id: owner, generation } = entry;

  const open = useCallback((outlet: Outlet, key: string, own: readonly MenuItem[], aboutConnection: boolean): readonly MenuItem[] | MenuSource => {
    opening.current?.menu.retire();
    opening.current = undefined;
    if (!authority || !notices || generation === undefined) {
      return own;
    }

    const place = placeNow({ entry, route, tabs, tabId, connections }, bare);
    if (!place) {
      return own;
    }

    const { navigation: reach, entries: names } = latest.current;
    const menu = contributedMenu(authority, own, {
      owner, ownerGeneration: generation, point: outlet.point, context: outlet.context, subject: aboutConnection ? (place.connection ?? owner) : owner,
      connection: place.connection, scopeKey: key, visit: place.visit,
    }, sidebarActs(authority, place, reach, notices.store, plugin => nameOf(names, plugin) ?? plugin));
    opening.current = menu && { menu, point: outlet.point, key };
    return menu ? withContributions(own, menu) : own;
  }, [authority, notices, entry, owner, generation, route, tabs, tabId, connections, bare]);

  const refresh = useCallback((now: (key: string) => Outlet | undefined) => {
    const live = opening.current;
    if (!live) {
      return;
    }

    if (!live.menu.live()) {
      opening.current = undefined;
      return;
    }

    const outlet = now(live.key);
    if (outlet?.point === live.point) {
      live.menu.replace(outlet.context);
    } else {
      live.menu.retire();
    }
  }, []);

  useLayoutEffect(() => () => {
    opening.current?.menu.retire();
  }, [authority, entry, route, tabs, tabId]);
  return { open, refresh };
}

/**
 * The extension of a list's row menu: what to add after the page's own items for a row, from the point the owner's `rowOutlet` gives the row and the facts it publishes for it, which it makes from the row in memory when the menu opens (nothing is read for it). The scope key is the row's
 * key. While a menu is open the owner's facts for its row are asked again when the rows change, so that facts that changed under it are placed again and a row that went ends it. Absent when the definition has no `rowOutlet`.
 */
export function useRowMenu<TRow>(
  host: PlaceHost,
  entries: readonly PluginEntry[],
  definition: Pick<ListPageDefinition<TRow>, 'getRowKey' | 'rowOutlet'>,
  rows: readonly TRow[],
): ListPageProps<TRow>['extendRowMenu'] {
  const { getRowKey, rowOutlet } = definition;
  const { id } = host.entry;
  const { open, refresh } = usePageMenus(host, entries, false);
  // A row's outlet is the owner's code: a throw costs that row its contributions and nothing else.
  const outletOfRow = useCallback((row: TRow): Outlet | undefined => {
    try {
      return rowOutlet === undefined ? undefined : outletOf(id, rowOutlet(row));
    } catch {
      return undefined;
    }
  }, [rowOutlet, id]);
  useLayoutEffect(() => {
    refresh((key) => {
      const row = rows.find((candidate) => getRowKey(candidate) === key);
      return row === undefined ? undefined : outletOfRow(row);
    });
  }, [refresh, rows, getRowKey, outletOfRow]);
  const extend = useCallback((row: TRow, own: readonly MenuItem[]) => {
    const outlet = outletOfRow(row);
    return outlet === undefined ? own : open(outlet, getRowKey(row), own, false);
  }, [open, outletOfRow, getRowKey]);
  return rowOutlet === undefined ? undefined : extend;
}

/** The header menu of a list page, from the outlet its data hook's answer names: a live scope while it names one, and the helper of the detail pages' header. */
export function useListHeaderMenu(host: PlaceHost, entries: readonly PluginEntry[], view: unknown): PageHeaderProps['extendMenu'] {
  const adapter = ownData(view, 'headerMenuOutlet');
  const { scope } = useListScope(host, adapter !== undefined);
  return useHeaderMenu(scope, adapter, entries);
}

/**
 * What a custom page is given to add other plugins' items to the menus it registers itself (`CustomPageContextV1.extensions`): `menu` is the one entry, called from the page's own `useMenu` as a menu opens. A page read in no connection (`bare`: the landing) needs none to be
 * connected. The subject of its placements is the connection it is read in, else the owner.
 */
export function useCustomMenus(host: PlaceHost, entries: readonly PluginEntry[], bare: boolean): NonNullable<CustomPageContextV1['extensions']> {
  const { id } = host.entry;
  const { open } = usePageMenus(host, entries, bare);
  return useMemo<NonNullable<CustomPageContextV1['extensions']>>(() => ({
    menu: (point, context, scopeKey, own) => {
      const outlet = outletOf(id, { point, context });
      return outlet === undefined ? own : open(outlet, scopeKey, own, true);
    },
  }), [open, id]);
}
