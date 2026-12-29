import type { PageTab, TabsStore } from '../../../shell';
import { ownDrafts, placeIn, samePlace } from '../../../shell/core/keptDrafts';
import type { Location, TabId, TabRoute } from '../../../shell/core/tabs';
import { normaliseRoute } from '../../../shell/core/tabs/route';
import { restate } from '../../../shell/core/tabs/restate';
import {
  connectionOf,
  inOnlyConnection,
  routeKey,
  type PluginChoice,
} from '../context/contributions';
import { type PluginSource } from '../../loader/pluginSource';

// A tab may be at a page before the window knows the connections of its plugin, and then its route names none. The window writes the only connection into the route as soon as it knows it, once: from then on the tab says where it is, and is `gone` when that connection is, and
// never read in another. The page that was drawn meanwhile is the same page, and what was typed on it is on it still, so what tells pages and drafts apart in that tab goes on without the name.

/** By tab: the connection, with its plugin, that its page was drawn for before the route named it. */
const drawnBefore = new Map<TabId, string>();
const idOf = (plugin: string, key: string): string => JSON.stringify([plugin, key]);

type At = { readonly id: TabId; readonly location: Pick<Location, 'route' | 'key'> };

/** The connection that tells the page of a tab from another: the one its route names, but for the one that was written into it under its page. */
export function drawnConnectionOf(id: TabId, route: TabRoute): string | undefined {
  const key = connectionOf(route);
  return key !== undefined && drawnBefore.get(id) === idOf(route.plugin, key) ? undefined : key;
}

/** What a draft is kept under for the place a tab is at, the same before and after its route was given its connection, and each time the tab is there again. */
export function placeKeyOf({ id, location: { route, key } }: At): string {
  if (route.kind === 'extension-view' || drawnConnectionOf(id, route) !== undefined) {
    return key;
  }

  const { connection: _written, ...params } = route.params;
  return routeKey({ ...route, params });
}

/** Writes the only connection of its plugin into every route of the tabs, open and closed, that names none, and into what was typed there (`pageOfDraft`: the page a text of a tab is kept under), now and whenever the connections or the plugins change. */
export function nameTabs(
  tabs: TabsStore,
  plugins: PluginSource,
  choice: (plugin: string) => PluginChoice | undefined,
  connections: { readonly subscribe: (listener: () => void) => unknown },
  pageOfDraft: (tab: PageTab) => string,
): void {
  const named = (route: TabRoute): TabRoute =>
    route.kind === 'extension-view'
      ? route
      : inOnlyConnection(
          route,
          plugins.getSnapshot().find((entry) => entry.id === route.plugin),
          choice(route.plugin),
        );
  const name = (): void => {
    const open = tabs.getSnapshot().tabs;
    for (const id of drawnBefore.keys()) {
      if (open[id] === undefined) {
        drawnBefore.delete(id);
      }
    }

    for (const { id, location, history } of Object.values(open)) {
      for (const route of [location.route, ...history.entries]) {
        const key = connectionOf(named(route));
        if (key !== undefined && connectionOf(route) === undefined) {
          if (route === location.route) {
            drawnBefore.set(id, idOf(route.plugin, key));
          }

          ownDrafts(id, route.plugin, pageOfDraft({ id, location: { ...location, route } }), key);
        }
      }
    }

    tabs.apply((state, ctx) =>
      restate(state, ctx, (route) => {
        const to = named(route);
        if (to === route || to.kind === 'extension-view') {
          return route;
        }

        const said = normaliseRoute(to) ?? route;
        samePlace(route, placeIn(route, routeKey(route)), said);
        return said;
      }),
    );
  };

  connections.subscribe(name);
  plugins.subscribe(name);
}
