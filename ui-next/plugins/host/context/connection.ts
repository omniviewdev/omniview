import type { TabRoute } from '../../../shell/core/tabs';
import type { ConnectionsState } from '../connections/store';
import { isReading } from '../connections/words';
import {
  connectionOf,
  pageOf,
  panelConnectionOf,
  readsNoConnection,
  type PluginChoice,
} from './contributions';
import { isSchemaPage } from '../schemaPages/routes';
import type { PluginEntry } from '../../loader/pluginStore';
import { sidebarScope } from '../pages/sidebarMount';

// The one resolver of the connection a page is read in. Three rules answered it in three places (`connectionOf` for the route's own key, `panelConnectionOf` for the key the panel's handle is bound to, `sidebarScope` for the key checked against the loaded list)
// and the search's ranking added a fourth test (listed and connected). The window resolves the page on screen once, in `PageFacts` (`./context.ts`), and each of the facts here is the answer of the rule it is named for: the helpers stay, since the sidebar, the
// connections and the detail scope read them for routes that are not the page on screen, and this is built from them.

/** The connection facts of one page: what its route names, what it is read in, what the window's list proves, and whether the list lets a search rank by it. */
export type PageConnection = {
  /** The key the route names (`connectionOf`). */
  readonly named: string | undefined;
  /** The key the page is read in (`panelConnectionOf`): the route's, else the only connection of the plugin when the window has read its list. With two, none, or a list that is not read, nothing says which, and the host does not guess. */
  readonly readIn: string | undefined;
  /** The key checked against the loaded list (`sidebarScope`): a key that is listed and connected and not busy; `null` for an unscoped workspace; `undefined` when nothing proves one. */
  readonly verified: string | null | undefined;
  /**
   * The ranking's test: the page is read in a connection (it is not a page of no connection) and the list does not say otherwise. A list that is not loaded says nothing, so it passes; a loaded list must hold `readIn` as a connection that is connected.
   * An extension view's test is `verified`.
   */
  readonly connected: boolean;
};

/** What the window knows of a plugin's connections, as `panelConnectionOf` reads it: the keys, and whether the list is read (`ready`), not yet read (`unread`) or failed with nothing to go by (`failed`). `undefined`: the window has no connection data. */
export function choiceOfList(
  known: ConnectionsState | undefined,
  plugin: string,
): Pick<PluginChoice, 'state' | 'keys'> | undefined {
  if (known === undefined) {
    return undefined;
  }

  const { loaded, failed, connections } = known;
  return {
    // A first read that failed leaves no list: nothing is known. A read that failed after one that worked leaves the earlier list, which is what the window goes by.
    state:
      !loaded || isReading(known, plugin)
        ? 'unread'
        : failed && connections.length === 0
          ? 'failed'
          : 'ready',
    keys: connections.flatMap((row) => (row.plugin === plugin ? [row.key] : [])),
  };
}

/** The connection facts of the page a route names, for the plugin's `entry` (`undefined` for a page of the host, and for a plugin the window does not hold) and the window's list of connections. */
export function pageConnection(
  entry: PluginEntry | undefined,
  route: TabRoute,
  known: ConnectionsState | undefined,
): PageConnection {
  const named = connectionOf(route);
  const readIn = panelConnectionOf(route, choiceOfList(known, route.plugin));
  if (entry?.phase !== 'ready' || entry.id !== route.plugin) {
    return { named, readIn, verified: undefined, connected: false };
  }

  const verified = sidebarScope(entry, route, known);
  if (route.kind === 'extension-view') {
    return { named, readIn, verified, connected: typeof verified === 'string' };
  }

  const page = entry.contribution.pages[pageOf(entry.contribution, route)];
  const connected =
    (page !== undefined || isSchemaPage(route.contribution)) &&
    !readsNoConnection(page) &&
    readIn !== undefined &&
    (known?.loaded !== true ||
      isReading(known, entry.id) ||
      known.connections.some(
        (row) => row.plugin === entry.id && row.key === readIn && row.state === 'connected',
      ));
  return { named, readIn, verified, connected };
}

export const samePageConnection = (a: PageConnection, b: PageConnection): boolean =>
  a.named === b.named &&
  a.readIn === b.readIn &&
  a.verified === b.verified &&
  a.connected === b.connected;
