import type { MenuItem, MenuSource, PageHeaderProps } from '@omniviewdev/kit';
import { useCallback, useContext, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { ListPageProps } from '../../../page';
import { useMaybeNotices } from '../../../shell/notices/context';
import type { HostRecord, ResourceReference } from '@omniviewdev/runtime/ui/v2';
import type { CustomPageContextV1, ListPageDefinition } from '@omniviewdev/runtime/ui/pages/v1';
import { useActionHost } from '../actions/context';
import { useHeaderMenu } from './DetailOutlets';
import { outletOf } from './detailPlacements';
import {
  detailIdentityOf,
  detailResourceParams,
  heldOf,
  ownData,
  placeNow,
  useListScope,
  type PlaceHost,
} from './detailScope';
import { ExtensionAuthorityContext } from '../extensions/extensionAuthorityContext';
import {
  contributedMenu,
  rowActs,
  sidebarActs,
  supersedeOthers,
  withContributions,
  type Contributed,
} from '../extensions/extensionMenu';
import { ExtensionMenuNavigationContext } from '../extensions/extensionMenuNavigation';
import { contributorName } from '../notices/notices';
import type { PluginEntry } from '../../loader/pluginStore';

// The menus that a page of the owner registers itself and fills when they open: the rows of a list (one menu for the table) and the cards, rows and header of a custom page (one for each of the page's `useMenu`s). The page's own items come first and what contributors offer follows
// after a separator, through the helper every menu shares (`extensionMenu.ts`). Nothing is subscribed, placed or made until a menu opens: the page's scope is read from the stores then, and a menu that is not open costs the page nothing. A list's header is the one menu that is drawn
// before it opens (its trigger needs to know whether it has anything to add), so it is a live scope, as a detail page's is, and only while the list says it has a header outlet. A page asks for a menu INSIDE the menu's opening and nowhere else (the contract says so); what the host
// promises when it does not is that nothing breaks: such a call leaves every menu that is open as it is.

type Outlet = { readonly point: string; readonly context: Readonly<Record<string, unknown>> };
/** What the page holds of one menu it asked for: `shown` once the kit has put it on screen. */
type Opening = {
  readonly menu: Contributed;
  readonly point: string;
  readonly key: string;
  shown: boolean;
};

/**
 * The openings of a page's menus. A menu is made and shown in one call stack (the kit takes its items and subscribes to it at once), so a call that makes one and is followed by no showing was not a menu's opening: its lease is dropped by the next call or when the page goes, and it
 * ends nothing. ONE menu at a time is on screen: a menu that is shown ends every other, the one that is open and an answer still being read for an item chosen in an earlier one, but not a command that has not started (its question is showing, its code is loading), which holds its opening until it starts or its choice ends. `open` answers the items to show for an outlet and the key of what the menu is about (a row's, a card's), the words a person calls it by (`about`: a command chosen in the menu says it was chosen for them, and the key is never put in their place), and for a row the page its
 * object has (`detail`: a tab of that page can then be opened), or `own` as it is when nothing can be added: the window has no authority or notices, the page is not the one on screen, or its connection is not connected. `refresh` is for the surface that learns that the facts of a menu's subject changed: it is
 * asked what the subject's outlet is now, and the facts are placed again or the opening ends.
 */
function usePageMenus(
  host: PlaceHost,
  entries: readonly PluginEntry[],
  bare: boolean,
  menuScope?: string,
  keptConnection?: string,
) {
  const authority = useContext(ExtensionAuthorityContext);
  const navigation = useContext(ExtensionMenuNavigationContext);
  const notices = useMaybeNotices();
  const actions = useActionHost();
  const [openings] = useState(() => new Set<Opening>());
  // What is read when a menu opens, and not before: the names of the contributors and what the window can open. They change without the page changing, and a menu that is not open has no use for them.
  const latest = useRef({ navigation, entries, keptConnection });
  useLayoutEffect(() => {
    latest.current = { navigation, entries, keptConnection };
  }, [navigation, entries, keptConnection]);
  const { entry, route, tabs, tabId, connections } = host;
  const { id: owner, generation } = entry;

  const open = useCallback(
    (
      outlet: Outlet,
      key: string,
      own: readonly MenuItem[],
      aboutConnection: boolean,
      about: string | undefined,
      detail?: RowTarget,
      object?: (connection: string) => ResourceReference | undefined,
    ): readonly MenuItem[] | MenuSource => {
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

      const place = placeNow(
        { entry, route, tabs, tabId, connections },
        bare,
        latest.current.keptConnection,
      );
      if (!place) {
        return own;
      }

      const { navigation: reach, entries: names } = latest.current;
      const sidebar = sidebarActs(
        authority,
        place,
        reach,
        notices.store,
        (plugin) => contributorName(names, authority, plugin),
        actions,
      );
      // A row whose page is known can open a tab of it. That choice moves this very tab, which ends what the page holds to (`place.current`), so the origin holds to the connection alone, and it names the object by the key the page gives it, which is the row's own only where the list says so.
      const { connection } = place;
      const acts =
        detail && connection !== undefined
          ? rowActs(authority, reach, sidebar, {
              entry,
              connection,
              extensionScopeKey: detail.key,
              route: { page: detail.page, params: detail.params },
              ...heldOf({ entry, route, connections }, connection),
            })
          : sidebar;
      // A row that the list may name an object for offers what opens its links.
      const linked =
        object && connection !== undefined
          ? {
              plugin: owner,
              connection,
              reference: () => object(connection),
              tab: () => tabs.getSnapshot().active,
            }
          : undefined;
      const menu = contributedMenu(
        authority,
        own,
        {
          owner,
          ownerGeneration: generation,
          point: outlet.point,
          context: outlet.context,
          subject: aboutConnection ? (place.connection ?? owner) : owner,
          connection: place.connection,
          scopeKey: key,
          visit: place.visit,
          about,
        },
        linked ? { ...acts, linked } : acts,
      );
      if (!menu) {
        return own;
      }

      const made: Opening = { menu, point: outlet.point, key, shown: false };
      openings.add(made);
      const { items, subscribe } = withContributions(own, menu);
      return {
        items,
        subscribe: (update) => {
          // The menu is on screen, so it is the one that lives, and the openings that hold a command that runs.
          supersedeOthers(openings, made);

          made.shown = true;
          return subscribe(update);
        },
      };
    },
    [
      openings,
      authority,
      notices,
      actions,
      entry,
      owner,
      generation,
      route,
      tabs,
      tabId,
      connections,
      bare,
    ],
  );

  const refresh = useCallback(
    (now: (key: string) => Outlet | undefined) => {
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
    },
    [openings],
  );

  useLayoutEffect(
    () => () => {
      for (const live of openings) {
        live.menu.retire();
      }

      openings.clear();
    },
    [openings, authority, actions, entry, route, tabs, tabId, menuScope],
  );
  return { open, refresh };
}

/** What the host holds of the page of a row's object: the detail page of the plugin, the parameters that name the object in it, and the key the page gives its object. */
type RowTarget = {
  readonly page: string;
  readonly params: Readonly<Record<string, string>>;
  readonly key: string;
};

const said = new WeakSet<Record<string, unknown>>();

/**
 * Where the page of a row's object is, as the list says it (`rowDetail`) and the host can open it: a detail page of the plugin, the parameters that name the object in it and nothing that opening it would drop or override, and the key the page gives its object (the row's own when the list states none). The
 * list's code is read as data and contained: it states no page for the row (`undefined`), or it is wrong, which costs that row the items that open a tab and is said once for the list's `rowDetail`, naming what is wrong. It lives outside the hook, which has no `try`.
 */
export function targetOf<TRow>(
  entry: PlaceHost['entry'],
  list: string,
  definition: Pick<ListPageDefinition<TRow>, 'rowDetail'>,
  row: TRow,
  rowKey: string,
): RowTarget | undefined {
  const { rowDetail } = definition;
  if (rowDetail === undefined) {
    return undefined;
  }

  try {
    const given = rowDetail(row);
    if (given === undefined) {
      return undefined;
    }

    const page = ownData(given, 'page');
    const supplied = ownData(given, 'params') ?? {};
    if (typeof supplied !== 'object' || supplied === null || Array.isArray(supplied)) {
      throw new TypeError('its parameters are not an object');
    }

    const identity =
      typeof page === 'string'
        ? detailIdentityOf(entry.contribution.pages, page, supplied as Record<string, unknown>)
        : undefined;
    if (typeof page !== 'string' || identity === undefined) {
      throw new TypeError(
        `it names ${typeof page === 'string' ? `"${page}"` : 'no page'}, which is not a detail page of this plugin`,
      );
    }

    const params = detailResourceParams(identity, supplied as Record<string, unknown>);
    if (!params) {
      throw new TypeError(
        `its parameters do not name the object: the page "${page}" addresses one by its "${identity.name}" parameter, which must be text`,
      );
    }

    for (const name of Object.keys(supplied)) {
      if (name === 'connection') {
        throw new TypeError(
          'it names the parameter "connection": the page opens in the connection the list is read in',
        );
      }

      if (ownData(supplied, name) !== undefined && !Object.hasOwn(params, name)) {
        throw new TypeError(
          `it names the parameter "${name}", which the page "${page}" does not address an object by (${[identity.name, ...(identity.facets ?? [])].join(', ')}), so the page would open without it`,
        );
      }
    }

    const stated = ownData(given, 'key');
    if (
      stated !== undefined &&
      !(typeof stated === 'string' && stated.length > 0 && stated.length <= 256)
    ) {
      throw new TypeError('its key is not text of 1 to 256 characters');
    }

    return { page, params, key: stated ?? rowKey };
  } catch (error) {
    if (!said.has(definition)) {
      said.add(definition);
      console.error(
        `[plugins] ${entry.id} page ${list}: its rowDetail failed, so its rows have no tab items`,
        error,
      );
    }

    return undefined;
  }
}

const unnamed = new WeakSet<Record<string, unknown>>();

/**
 * What the list calls a row (`rowLabel`), as the words the host may say: the list's code is read as data and contained. Nothing to say of a row (`undefined`) is no name and no fault. A throw, an answer that is not text and one longer than a name may be (256 characters) are no name either, and the plugin's
 * error, said once for the list's `rowLabel`. What is said of the words (one line, no escapes, at most 80 characters) is the question's and the notice's. It lives outside the hook, which has no `try`.
 */
function labelOf<TRow>(
  entry: PlaceHost['entry'],
  list: string,
  definition: Pick<ListPageDefinition<TRow>, 'rowLabel'>,
  row: TRow,
): string | undefined {
  const { rowLabel } = definition;
  if (rowLabel === undefined) {
    return undefined;
  }

  try {
    const label: unknown = rowLabel(row);
    if (label !== undefined && (typeof label !== 'string' || label.length > 256)) {
      throw new TypeError('its answer is not text of at most 256 characters');
    }

    return label;
  } catch (error) {
    if (!unnamed.has(definition)) {
      unnamed.add(definition);
      console.error(
        `[plugins] ${entry.id} page ${list}: its rowLabel failed, so a command chosen in a row names no row`,
        error,
      );
    }

    return undefined;
  }
}

/** Says why nothing happened to a person who chose in a menu that had stayed open, or saw one close under them. */
export function useMenuNotice(): (title: string) => void {
  const notices = useMaybeNotices();
  return useCallback(
    (title: string) => {
      notices?.store.notify({ severity: 'info', title, initiator: 'user' });
    },
    [notices],
  );
}

/**
 * The extension of a list's row menu: what to add after the page's own items for a row, from the point the owner's `rowOutlet` gives the row and the facts it publishes for it, which it makes from the row in memory when the menu opens (nothing is read for it). The scope key is the row's
 * key. While a menu is open the owner's facts for its row are asked again when the rows change, so that facts that changed under it are placed again and a row that went ends it. Absent when the definition has no `rowOutlet`. A list that says where each row's own page is (`rowDetail`, asked
 * when the menu opens) is also offered the items that open a tab of that page, and one that says what it calls each row (`rowLabel`, asked then too) has a command chosen in the row say which row it was chosen for.
 */
export function useRowMenu<TRow>(
  host: PlaceHost,
  entries: readonly PluginEntry[],
  definition: Pick<ListPageDefinition<TRow>, 'getRowKey' | 'rowOutlet' | 'rowDetail' | 'rowLabel'>,
  rows: readonly TRow[] | undefined,
  menuScope?: string,
  /** The list's own record of a row, which names its object. */
  recordOf?: (row: TRow) => HostRecord | undefined,
  /** The connection of rows that may be out of date (`placeNow`). */
  keptConnection?: string,
): ListPageProps<TRow>['extendRowMenu'] {
  const { getRowKey } = definition;
  const rowOutlet = rows === undefined ? undefined : definition.rowOutlet;
  const { entry, route } = host;
  const { id } = entry;
  const { open, refresh } = usePageMenus(host, entries, false, menuScope, keptConnection);
  // A row's outlet is the owner's code: a throw costs that row its contributions and nothing else.
  const outletOfRow = useCallback(
    (row: TRow): Outlet | undefined => {
      try {
        return rowOutlet === undefined ? undefined : outletOf(id, rowOutlet(row));
      } catch {
        return undefined;
      }
    },
    [rowOutlet, id],
  );
  // What a row's menu reads when its submenu opens is the object the row is then, which may not be the one it was when the menu opened.
  const latest = useRef(rows);
  useLayoutEffect(() => {
    latest.current = rows;
    refresh((key) => {
      const row = rows?.find((candidate) => getRowKey(candidate) === key);
      return row === undefined ? undefined : outletOfRow(row);
    });
  }, [refresh, rows, recordOf, getRowKey, outletOfRow]);
  const extend = useCallback(
    (row: TRow, own: readonly MenuItem[]) => {
      const outlet = outletOfRow(row);
      if (outlet === undefined) {
        return own;
      }

      const key = getRowKey(row);
      return open(
        outlet,
        key,
        own,
        false,
        labelOf(entry, route.contribution, definition, row),
        targetOf(entry, route.contribution, definition, row, key),
        recordOf &&
          ((connection) => {
            // The list's record of the row names its object only in the connection the menu is in. An adapter of the page's that fails costs the row what opens links: the menu's screen holds that (`accepted`).
            const now = latest.current?.find((candidate) => getRowKey(candidate) === key);
            const evidence = now === undefined ? undefined : recordOf(now);
            return evidence?.route.connection === connection
              ? evidence.record.reference
              : undefined;
          }),
      );
    },
    [open, outletOfRow, getRowKey, entry, route, definition, recordOf],
  );
  return rowOutlet === undefined ? undefined : extend;
}

/** The header menu of a list page, from the outlet its data hook's answer names: a live scope while it names one, and the helper of the detail pages' header. A command chosen in it is chosen for the list: `about` is its title. */
export function useListHeaderMenu(
  host: PlaceHost,
  entries: readonly PluginEntry[],
  view: unknown,
  about: string,
  menuScope?: string,
): PageHeaderProps['extendMenu'] {
  const adapter = ownData(view, 'headerMenuOutlet');
  const { scope } = useListScope(host, adapter !== undefined);
  return useHeaderMenu(scope, adapter, entries, about, menuScope);
}

/** The element the shell keeps for the page of a tab. */
const pageOf = (tabId: string): Element | undefined =>
  [...document.querySelectorAll('[data-page-slot]')].find(
    (page) => page.getAttribute('data-tab-id') === tabId,
  );

/** A custom page places its menus when they open, so the host learns a point of the page then: the page's element says it (`data-extension-slot`), for the overlay of the places plugins extend. */
function markPage(tabId: string, points: ReadonlySet<string>): void {
  if (points.size > 0) {
    pageOf(tabId)?.setAttribute('data-extension-slot', [...points].join(' '));
  }
}

const unlabelled = new WeakMap<PlaceHost['entry'], Set<string>>();

/**
 * What a custom page says a menu is about (`about`, the fourth argument of `menu`): text of at most 256 characters, else the page's own title where it gives none. Anything else is no name and the plugin's error, said once for the page, as a bad `rowLabel` is: the menu is then about the page,
 * and never about the key. It lives outside the hook, which has no `try`.
 */
function aboutOf(entry: PlaceHost['entry'], page: string, about: unknown, title: string): string {
  if (about === undefined) {
    return title;
  }

  if (typeof about === 'string' && about.length <= 256) {
    return about;
  }

  const pages = unlabelled.get(entry) ?? new Set<string>();
  unlabelled.set(entry, pages);
  if (!pages.has(page)) {
    pages.add(page);
    console.error(
      `[plugins] ${entry.id} page ${page}: the about it gives its menu is not text of at most 256 characters, so a command chosen in it names the page`,
    );
  }

  return title;
}

/**
 * What a custom page is given to add other plugins' items to the menus it registers itself (`CustomPageContextV1.extensions`): `menu` is the one entry, called INSIDE a menu's opening (the definition of the page's `useMenu`, or a `PageHeader`'s `extendMenu.items`). It takes the outlet
 * the SDK builds for one of the plugin's own menu points, and answers the page's own items as they were when it is none, is malformed or has nothing eligible. A page read in no connection (`bare`: the landing) needs none to be connected, and has no sidebar to open a view in. The subject
 * of its placements is the connection it is read in, else the owner. A command chosen in a menu says what it was chosen for: the fourth argument of `menu`, text of at most 256 characters that the page gives for a card or a row of its own, else the page's `title`.
 */
export function useCustomMenus(
  host: PlaceHost,
  entries: readonly PluginEntry[],
  bare: boolean,
  title: string,
): NonNullable<CustomPageContextV1['extensions']> {
  const { entry, route, tabId } = host;
  const { id } = entry;
  const { open } = usePageMenus(host, entries, bare);
  // The points the page has placed, for as long as it is mounted: its element says them again when the page is shown again (a hidden page's effects are released).
  const [placed] = useState(() => new Set<string>());
  useLayoutEffect(() => {
    markPage(tabId, placed);
    return () => {
      pageOf(tabId)?.removeAttribute('data-extension-slot');
    };
  }, [tabId, placed]);
  return useMemo<NonNullable<CustomPageContextV1['extensions']>>(
    () => ({
      menu: (outlet, scopeKey, own, about) => {
        const named = outletOf(id, outlet);
        if (named === undefined) {
          return own;
        }

        if (!placed.has(named.point)) {
          placed.add(named.point);
          markPage(tabId, placed);
        }

        return open(named, scopeKey, own, true, aboutOf(entry, route.contribution, about, title));
      },
    }),
    [open, id, tabId, placed, title, entry, route.contribution],
  );
}
