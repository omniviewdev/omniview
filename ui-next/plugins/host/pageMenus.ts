import type { MenuItem, MenuSource, PageHeaderProps } from '@omniviewdev/kit';
import { useCallback, useContext, useLayoutEffect, useMemo, useRef, useState } from 'react';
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
// before it opens (its trigger needs to know whether it has anything to add), so it is a live scope, as a detail page's is, and only while the list says it has a header outlet. A page asks for a menu INSIDE the menu's opening and nowhere else (the contract says so); what the host
// promises when it does not is that nothing breaks: such a call leaves every menu that is open as it is.

type Outlet = { readonly point: string; readonly context: Readonly<Record<string, unknown>> };
/** What the page holds of one menu it asked for: `shown` once the kit has put it on screen. */
type Opening = { readonly menu: Contributed; readonly point: string; readonly key: string; shown: boolean };

/**
 * The openings of a page's menus. A menu is made and shown in one call stack (the kit takes its items and subscribes to it at once), so a call that makes one and is followed by no showing was not a menu's opening: its lease is dropped by the next call or when the page goes, and it
 * ends nothing. ONE menu at a time is on screen: a menu that is shown ends every other, the one that is open and an answer still being read for an item chosen in an earlier one. `open` answers the items to show for an outlet and the key of what the menu is about (a row's, a card's), or `own` as it is
 * when nothing can be added: the window has no authority or notices, the page is not the one on screen, or its connection is not connected. `refresh` is for the surface that learns that the facts of a menu's subject changed: it is asked what the subject's outlet is now, and the facts are placed again or the opening ends.
 */
function usePageMenus(host: PlaceHost, entries: readonly PluginEntry[], bare: boolean) {
  const authority = useContext(ExtensionAuthorityContext);
  const navigation = useContext(ExtensionMenuNavigationContext);
  const notices = useMaybeNotices();
  const [openings] = useState(() => new Set<Opening>());
  // What is read when a menu opens, and not before: the names of the contributors and what the window can open. They change without the page changing, and a menu that is not open has no use for them.
  const latest = useRef({ navigation, entries });
  useLayoutEffect(() => {
    latest.current = { navigation, entries };
  }, [navigation, entries]);
  const { entry, route, tabs, tabId, connections } = host;
  const { id: owner, generation } = entry;

  const open = useCallback((outlet: Outlet, key: string, own: readonly MenuItem[], aboutConnection: boolean): readonly MenuItem[] | MenuSource => {
    // A menu that was made and never shown, and one that has ended, are done. A menu that is on screen, or whose chosen item is being answered, is not touched by a call that may be no menu's.
    for (const old of openings) {
      if (!old.shown || !old.menu.live()) {
        old.menu.retire();
        openings.delete(old);
      }
    }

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
    if (!menu) {
      return own;
    }

    const made: Opening = { menu, point: outlet.point, key, shown: false };
    openings.add(made);
    const { items, subscribe } = withContributions(own, menu);
    return {
      items,
      subscribe: (update) => {
        // The menu is on screen, so it is the one that lives.
        for (const other of openings) {
          if (other !== made) {
            other.menu.retire();
            openings.delete(other);
          }
        }

        made.shown = true;
        return subscribe(update);
      },
    };
  }, [openings, authority, notices, entry, owner, generation, route, tabs, tabId, connections, bare]);

  const refresh = useCallback((now: (key: string) => Outlet | undefined) => {
    for (const live of openings) {
      if (!live.menu.live()) {
        openings.delete(live);
      } else if (live.shown) {
        const outlet = now(live.key);
        if (outlet?.point === live.point) {
          live.menu.replace(outlet.context);
        } else {
          live.menu.retire();
        }
      }
    }
  }, [openings]);

  useLayoutEffect(() => () => {
    for (const live of openings) {
      live.menu.retire();
    }

    openings.clear();
  }, [openings, authority, entry, route, tabs, tabId]);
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
 * What a custom page is given to add other plugins' items to the menus it registers itself (`CustomPageContextV1.extensions`): `menu` is the one entry, called INSIDE a menu's opening (the definition of the page's `useMenu`, or a `PageHeader`'s `extendMenu.items`). It takes the outlet
 * the SDK builds for one of the plugin's own menu points, and answers the page's own items as they were when it is none, is malformed or has nothing eligible. A page read in no connection (`bare`: the landing) needs none to be connected, and has no sidebar to open a view in. The subject
 * of its placements is the connection it is read in, else the owner.
 */
export function useCustomMenus(host: PlaceHost, entries: readonly PluginEntry[], bare: boolean): NonNullable<CustomPageContextV1['extensions']> {
  const { id } = host.entry;
  const { open } = usePageMenus(host, entries, bare);
  return useMemo<NonNullable<CustomPageContextV1['extensions']>>(() => ({
    menu: (outlet, scopeKey, own) => {
      const named = outletOf(id, outlet);
      return named === undefined ? own : open(named, scopeKey, own, true);
    },
  }), [open, id]);
}
