import type { TabRoute } from '../../../shell/core/tabs';
import type { ConnectionsState } from '../../../shell/connections/types';
import type { PageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { connectionOf, pageOf, readsNoConnection, type PluginChoice } from './contributions';
import { isReading } from '../../../shell/connections/words';
import { isSchemaPage } from '../schemaPages/routes';
import type { PluginEntry } from '../../loader/pluginStore';
import { sidebarScope } from '../pages/sidebarMount';

// The one resolver of the connection a page is read in: the one its route names (`connectionOf`), and no other. A tab whose route names none is given the only connection of its plugin once the window knows it (`connections/naming.ts`), so nothing here chooses one.
// The window resolves the page on screen once, in `PageFacts` (`./context.ts`).

/** The connection facts of one page: what it is read in, what the window's list proves, and whether the list lets a search rank by it. */
export type PageConnection = {
  /** The key the page is read in: the one its route names. */
  readonly readIn: string | undefined;
  /** The key checked against the loaded list (`sidebarScope`): a key that is listed and connected and not busy; `null` for an unscoped workspace; `undefined` when nothing proves one. */
  readonly verified: string | null | undefined;
  /**
   * The ranking's test: the page is read in a connection (it is not a page of no connection) and the list does not say otherwise. A list that is not loaded says nothing, so it passes; a loaded list must hold `readIn` as a connection that is connected.
   * An extension view's test is `verified`.
   */
  readonly connected: boolean;
};

/** What the window knows of a plugin's connections: the keys, and whether the list is read (`ready`), not yet read (`unread`) or failed with nothing to go by (`failed`). `undefined`: the window has no connection data. */
export function choiceOfList(
  known: ConnectionsState | undefined,
  plugin: string,
): Pick<PluginChoice, 'state' | 'keys'> | undefined {
  if (known === undefined) {
    return undefined;
  }

  const { loaded, failed, connections, read } = known;
  const keys = connections.flatMap((row) => (row.plugin === plugin ? [row.key] : []));
  return {
    // Connections of a plugin whose list was not read are those the host happens to know: they say nothing of how many there are.
    // A first read that failed leaves no list: nothing is known. A read that failed after one that worked leaves the earlier list, which is what the window goes by.
    state:
      !loaded || isReading(known, plugin) || (keys.length > 0 && !read.has(plugin))
        ? 'unread'
        : failed && connections.length === 0
          ? 'failed'
          : 'ready',
    keys,
  };
}

/** Which connection a route is read in, as the host's list says. The host draws `gone` and `unchosen` itself, in the place of the page and with no hook of the plugin called. */
export type ResolvedConnection =
  /** The host has not said the plugin's connections: the first read is on its way or failed, or the plugin starts and has not listed them. `key`: the one the route names. */
  | {
      readonly kind: 'reading';
      readonly key: string | undefined;
      /** The host is at the plugin's first list: it is worth the wait, and the host says so in the place of the page. */
      readonly coming?: true | undefined;
    }
  /** The host lists it. A route that names none is given the plugin's only one before it is read (`nameTabs`). */
  | { readonly kind: 'listed'; readonly key: string }
  /** The route names one that the host has read and does not list. `others`: the plugin has some. */
  | { readonly kind: 'gone'; readonly key: string; readonly others: boolean }
  /** The route names none, and the plugin has several: nobody chose. */
  | { readonly kind: 'unchosen'; readonly key?: undefined }
  /** The page is read in none, or the route names none and there is none. */
  | { readonly kind: 'none'; readonly key?: undefined };

/**
 * The one answer to which connection a route is read in: for a page of any kind, a sidebar, a view and a page read ahead. A read that failed says nothing new, so what the last one that worked said stands. A rename keeps the key, and so the answer.
 * `page` is the page that the route opens, as far as it is known.
 */
export function resolveConnection(
  route: TabRoute,
  page: PageV1 | undefined,
  known: ConnectionsState | undefined,
): ResolvedConnection {
  if (readsNoConnection(page)) {
    return { kind: 'none' };
  }

  const named = connectionOf(route);
  if (known?.read.has(route.plugin) !== true) {
    return {
      kind: 'reading',
      key: named,
      ...(known !== undefined && isReading(known, route.plugin) ? { coming: true } : {}),
    };
  }

  const keys = known.connections.flatMap((row) => (row.plugin === route.plugin ? [row.key] : []));
  if (named !== undefined) {
    return keys.includes(named)
      ? { kind: 'listed', key: named }
      : { kind: 'gone', key: named, others: keys.length > 0 };
  }

  // A view is read in the connection it names alone.
  if (keys.length === 0 || route.kind === 'extension-view') {
    return { kind: 'none' };
  }

  return { kind: 'unchosen' };
}

export const sameResolved = (a: ResolvedConnection, b: ResolvedConnection): boolean =>
  a.kind === b.kind &&
  a.key === b.key &&
  (a.kind !== 'gone' || b.kind !== 'gone' || a.others === b.others) &&
  (a.kind !== 'reading' || b.kind !== 'reading' || a.coming === b.coming);

/** The connection facts of the page a route names, for the plugin's `entry` (`undefined` for a page of the host, and for a plugin the window does not hold) and the window's list of connections. */
export function pageConnection(
  entry: PluginEntry | undefined,
  route: TabRoute,
  known: ConnectionsState | undefined,
): PageConnection {
  const readIn = connectionOf(route);
  if (entry?.phase !== 'ready' || entry.id !== route.plugin) {
    return { readIn, verified: undefined, connected: false };
  }

  const verified = sidebarScope(entry, route, known);
  if (route.kind === 'extension-view') {
    return { readIn, verified, connected: typeof verified === 'string' };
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
  return { readIn, verified, connected };
}

export const samePageConnection = (a: PageConnection, b: PageConnection): boolean =>
  a.readIn === b.readIn && a.verified === b.verified && a.connected === b.connected;
