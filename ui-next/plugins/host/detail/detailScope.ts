import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import {
  useCallback,
  useContext,
  useMemo,
  useState,
  useSyncExternalStore,
  useLayoutEffect,
  useRef,
} from 'react';
import type {
  ContributionV1,
  DetailIdentity,
  DetailSource,
} from '@omniviewdev/runtime/ui/pages/v1';
import type { DetailLayoutBinding } from '../../../page/columnLayout';
import type { Route, TabId, TabsStore } from '../../../shell';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import type { ExtensionAuthority } from '../extensions/extensionAuthority';
import { ExtensionAuthorityContext } from '../extensions/extensionAuthorityContext';
import type { PluginEntry } from '../../loader/pluginStore';
import { SCHEMA_OBJECT_PAGE } from '../schemaPages/routes';
import { sidebarScope } from '../pages/sidebarMount';

/** What a scope is made of: the page of a plugin shown in a tab, and what the window knows of its connections. */
export type PlaceHost = {
  readonly entry: Extract<PluginEntry, { phase: 'ready' }>;
  readonly route: Route;
  readonly tabs: TabsStore;
  readonly tabId: TabId;
  readonly connections: ConnectionsStore | undefined;
};
/** `layout` is where the person's arrangement of the page's tabs is kept (`DetailPage`'s binding): the order and hiding of the tabs that other plugins contribute follow it. */
export type DetailHost = PlaceHost & {
  readonly source: DetailSource;
  readonly layout?: DetailLayoutBinding | undefined;
};
export type DetailOrigin = {
  readonly owner: string;
  readonly connection: string;
  readonly extensionScopeKey: string;
  readonly route: { readonly page: string; readonly params: Readonly<Record<string, string>> };
};
export type DetailScope = DetailOrigin & {
  readonly authority: ExtensionAuthority;
  readonly generation: string;
  /** What the placements of this scope are about: the owner for an object's page, the connection for the page of a connection. */
  readonly subject: string;
  /** The object's identity. The page of a connection names no object, so an overview has none. */
  readonly identity: DetailIdentity | undefined;
  /** Where the person's arrangement of this page's tabs is kept, when the window keeps one. */
  readonly layout: DetailLayoutBinding | undefined;
  /** The resource the host's own points are at, as the host names it. */
  readonly resource?: { readonly plugin: string; readonly key: string };
  readonly visit: Record<string, unknown>;
  readonly current: () => boolean;
  readonly watch: (notify: () => void) => () => void;
};

/** What a scope holds to once it is made, whatever page it is for: the visit and the tab's location it was made in and the connection verified for it. */
export type PlaceTerms = Pick<DetailScope, 'visit' | 'current' | 'watch'>;

/** What the window knows of an owner's scope: the scope while it stands, and whether the connection it waits for is still being looked up. */
export type OwnerScope = { readonly scope: DetailScope | undefined; readonly pending: boolean };

/** What a page's record names: the key the host is asked about, the object's incarnation and the connection it was read in. */
export type Named = {
  readonly key: string;
  readonly incarnation: string;
  readonly connection: string;
};

/** The object a page's record names. A record with no incarnation names none, and neither does one that the page's code fails to give. */
export function namedBy(record: (() => HostRecord | undefined) | undefined): Named | undefined {
  try {
    const shown = record?.();
    const key: unknown = shown?.addressKey;
    const incarnation: unknown = shown?.record.reference.incarnation;
    const connection: unknown = shown?.route.connection;
    return typeof key === 'string' &&
      key !== '' &&
      key.length <= 4096 &&
      typeof incarnation === 'string' &&
      incarnation !== '' &&
      incarnation.length <= 256 &&
      typeof connection === 'string'
      ? { key, incarnation, connection }
      : undefined;
  } catch {
    return undefined;
  }
}

/** Which object a page's record shows now, as text: the same for as long as it is the same object. Nothing while the page has a record to give and has not yet given it. */
export function recordShown(
  record: (() => HostRecord | undefined) | undefined,
): string | undefined {
  try {
    const shown = record?.();
    return record && !shown ? undefined : JSON.stringify(namedBy(() => shown) ?? null);
  } catch {
    return 'null';
  }
}

/**
 * What `recordShown` says of the page's record in this draw of the page. The record is a function whose answer changes while it stays the same function, so no draw may hold an answer of it, and the React compiler holds what a call answered for as long as its
 * arguments are the same: it is read as a store is, once in each draw, and a draw of the page is all that tells it may answer otherwise.
 */
export function useRecordShown(
  record: (() => HostRecord | undefined) | undefined,
): string | undefined {
  return useSyncExternalStore(idle, () => recordShown(record));
}

/** Do not invoke owner accessors or inspect a raw throw. An invalid adapter member costs only that placement. */
export function ownData(object: unknown, key: string): unknown {
  try {
    if (typeof object !== 'object' || object === null) {
      return undefined;
    }

    const descriptor = Object.getOwnPropertyDescriptor(object, key);
    return descriptor?.enumerable && Object.hasOwn(descriptor, 'value')
      ? descriptor.value
      : undefined;
  } catch {
    return undefined;
  }
}

/**
 * How the parameters of a route name the object of a page of one object: as the plugin's detail page declares it, or, on the host's own page, as its route does (`../schemaPages/routes.ts`): the id, the type and one parameter for each dimension. Nothing
 * for a page of no object.
 */
export function detailIdentityOf(
  pages: ContributionV1['pages'],
  page: string,
  params: Readonly<Record<string, unknown>>,
): DetailIdentity | undefined {
  if (page === SCHEMA_OBJECT_PAGE) {
    return {
      name: 'id',
      facets: Object.keys(params).filter((key) => key === 'type' || key.startsWith('scope.')),
    };
  }

  const found = Object.hasOwn(pages, page) ? pages[page] : undefined;
  return found?.kind === 'detail' ? found.definition.identity : undefined;
}

/** Only declared identity belongs to a resource locator. Extra launch parameters stay private to that launch. */
export function detailResourceParams(
  identity: DetailIdentity,
  params: Readonly<Record<string, unknown>>,
): Readonly<Record<string, string>> | undefined {
  const name = ownData(params, identity.name);
  if (identity.name === 'connection' || typeof name !== 'string' || !name.trim()) {
    return undefined;
  }

  const keys: Record<string, string> = Object.create(null);
  keys[identity.name] = name;
  for (const key of identity.facets ?? []) {
    if (key === 'connection') {
      continue;
    }

    const value = ownData(params, key);
    if (value === undefined) {
      continue;
    }

    if (typeof value !== 'string') {
      return undefined;
    }

    keys[key] = value;
  }

  return keys;
}

const noop = () => undefined;
/** The subscription of a store nobody watches: one function for every render, so that the hook never subscribes again to nothing. */
const idle = () => noop;
const NO_PARAMS: Readonly<Record<string, string>> = Object.freeze({});
const PENDING_CONNECTION = Symbol('pending owner connection lookup');

/** The visit of the tab while it shows `route` and the window is on screen, else nothing. */
function visitOf(tabs: TabsStore, tabId: TabId, route: Route): number | undefined {
  return document.hidden ? undefined : visitOnTab(tabs, tabId, route);
}

/** The visit of the tab while it shows `route`, whether or not the window is on screen. */
function visitOnTab(tabs: TabsStore, tabId: TabId, route: Route): number | undefined {
  const state = tabs.getSnapshot();
  return state.active === tabId && state.tabs[tabId]?.location.route === route
    ? state.activeVisit
    : undefined;
}

/** The connection the window has verified for the page: its key while it is connected, nothing for one that is not, and a mark while the window is still reading its connections. */
function verifiedOf(
  entry: PlaceHost['entry'],
  route: Route,
  connections: ConnectionsStore | undefined,
): string | null | undefined | typeof PENDING_CONNECTION {
  const known = connections?.getSnapshot();
  if (known && !known.loaded && !known.failed) {
    return PENDING_CONNECTION;
  }

  return sidebarScope(entry, route, known);
}

/** Whether the window still has the connection, connected or not. */
const listed = (
  connections: ConnectionsStore | undefined,
  plugin: string,
  connection: string,
): boolean =>
  connections
    ?.getSnapshot()
    .connections.some((row) => row.plugin === plugin && row.key === connection) === true;

/**
 * What a placement made in the page holds to: the visit it was made in (the tab on screen at this route) and, for a page read in a connection, that connection still the one the window has verified. `visit` carries the location it was made at. `watch` calls `notify` when any of them may have changed and answers the stop.
 * `connected` is that connection; a page read in none has no connection to hold to and none to watch.
 */
export function placeOf(
  { entry, route, tabs, tabId, connections }: PlaceHost,
  visit: number,
  connected: string | undefined,
  stays = false,
): PlaceTerms {
  const location = tabs.getSnapshot().tabs[tabId]?.location;
  return {
    visit: { tabId, location, visit },
    current: () =>
      visitOf(tabs, tabId, route) === visit &&
      (connected === undefined ||
        verifiedOf(entry, route, connections) === connected ||
        (stays && listed(connections, entry.id, connected))),
    watch: (notify) => {
      const stopTab = tabs.subscribe(notify);
      document.addEventListener('visibilitychange', notify);
      const stopScope = connected === undefined ? undefined : connections?.subscribe(notify);
      return () => {
        stopTab();
        document.removeEventListener('visibilitychange', notify);
        stopScope?.();
      };
    },
  };
}

/**
 * The page as it stands now, for a menu that opens in it: the connection it is read in (none for a page read in none) and what its placements hold to. Nothing while the page is not the one on screen, or while the connection it is read in is not connected. It reads the stores
 * once and subscribes to none: a menu that has nothing open costs the page nothing. `kept` is the connection of rows that may be out of date: their menu is made with it, connected or not, to show what they offer (nothing of it is run).
 */
export function placeNow(
  host: PlaceHost,
  bare: boolean,
  kept?: string,
): (PlaceTerms & { readonly connection: string | undefined }) | undefined {
  const { entry, route, tabs, tabId, connections } = host;
  const visit = visitOf(tabs, tabId, route);
  if (visit === undefined) {
    return undefined;
  }

  if (bare) {
    return { ...placeOf(host, visit, undefined), connection: undefined };
  }

  const verified = verifiedOf(entry, route, connections);
  const connected = typeof verified === 'string' ? verified : kept;
  return connected === undefined
    ? undefined
    : { ...placeOf(host, visit, connected, kept !== undefined), connection: connected };
}

/** Whether the window has yet to verify the connection that a page is read in: it is not connected, so far as the window knows. */
export const unverified = ({
  entry,
  route,
  connections,
}: Pick<PlaceHost, 'entry' | 'route' | 'connections'>): boolean =>
  verifiedOf(entry, route, connections) === undefined;

/**
 * What an item that moves the tab its menu was opened in holds to once it has: the connection it was chosen in, still the one the window has verified. The visit is not held, which the move itself ends. `onRetire` calls `notify` when the window's connections change and answers the stop.
 */
export function heldOf(
  { entry, route, connections }: Pick<PlaceHost, 'entry' | 'route' | 'connections'>,
  connected: string,
): { readonly current: () => boolean; readonly onRetire: (notify: () => void) => () => void } {
  return {
    current: () => verifiedOf(entry, route, connections) === connected,
    onRetire: (notify) => connections?.subscribe(notify) ?? noop,
  };
}

/** What a page asks of its scope: the key and the route parameters of what its placements are about, and the identity of the object when it has one. */
type Wanted = {
  readonly scopeKey: string;
  readonly params: Readonly<Record<string, string>>;
  readonly identity: DetailIdentity | undefined;
  readonly layout: DetailLayoutBinding | undefined;
};

/** A route is only a locator. Require the ordinary entry of a generation of the plugin, the current connected scope and the owner's ready incarnation, for a page that wants one. */
export function useScopeAt(
  { entry, route, tabs, tabId, connections }: PlaceHost,
  wanted: Wanted | undefined,
  stays = false,
): OwnerScope {
  const authority = useContext(ExtensionAuthorityContext);
  const { generation } = entry;
  const scopeKey = authority && generation ? wanted?.scopeKey : undefined;
  const params = wanted?.params;
  const identity = wanted?.identity;
  const layout = wanted?.layout;
  const watchTab = useCallback(
    (notify: () => void) => {
      if (scopeKey === undefined) {
        return noop;
      }

      const stop = tabs.subscribe(notify);
      document.addEventListener('visibilitychange', notify);
      return () => {
        stop();
        document.removeEventListener('visibilitychange', notify);
      };
    },
    [scopeKey, tabs],
  );
  // A window that is hidden has left nothing: the page keeps the visit it was last seen in, while its tab is still at it, so that what stands on it stays. Nothing is current meanwhile (`placeOf`), and a page first drawn while hidden has no scope.
  const seen = useRef<number>(undefined);
  const activeVisit = useCallback(() => {
    if (scopeKey === undefined) {
      return undefined;
    }

    if (!document.hidden) {
      return visitOf(tabs, tabId, route);
    }

    return visitOnTab(tabs, tabId, route) === seen.current ? seen.current : undefined;
  }, [scopeKey, tabs, tabId, route]);
  const visit = useSyncExternalStore(watchTab, activeVisit);
  useLayoutEffect(() => {
    seen.current = visit ?? seen.current;
  }, [visit]);
  const readScope = useCallback(
    () => (visit === undefined ? undefined : verifiedOf(entry, route, connections)),
    [visit, entry, route, connections],
  );
  const verified = useSyncExternalStore(
    visit !== undefined && connections ? connections.subscribe : idle,
    readScope,
  );
  // What stands at a page of an object stays while its connection is silent: the page was read in it, and the window still has it.
  const [held, setHeld] = useState<{ readonly route: Route; readonly connection: string }>();
  if (
    stays &&
    typeof verified === 'string' &&
    (held?.route !== route || held.connection !== verified)
  ) {
    setHeld({ route, connection: verified });
  }

  const connected =
    typeof verified !== 'string' &&
    verified !== PENDING_CONNECTION &&
    visit !== undefined &&
    held?.route === route &&
    listed(connections, entry.id, held.connection)
      ? held.connection
      : verified;
  const scope = useMemo<DetailScope | undefined>(() => {
    if (
      !authority ||
      !generation ||
      !scopeKey ||
      !params ||
      visit === undefined ||
      typeof connected !== 'string'
    ) {
      return undefined;
    }

    return {
      authority,
      generation,
      owner: entry.id,
      extensionScopeKey: scopeKey,
      connection: connected,
      subject: identity ? entry.id : connected,
      identity,
      layout,
      route: { page: route.contribution, params },
      ...placeOf({ entry, route, tabs, tabId, connections }, visit, connected, stays),
    };
  }, [
    authority,
    generation,
    scopeKey,
    params,
    identity,
    layout,
    visit,
    connected,
    stays,
    entry,
    route,
    tabs,
    tabId,
    connections,
  ]);
  return { scope, pending: connected === PENDING_CONNECTION };
}

/** An object's page and the page of a connection (an overview) are scopes alike, keyed by what their view says. */
export function useOwnerScope({ source, layout, ...host }: DetailHost): OwnerScope {
  const { entry, route } = host;
  const pages = entry.contribution.pages;
  const page = Object.hasOwn(pages, route.contribution) ? pages[route.contribution] : undefined;
  const identity = page?.kind === 'detail' ? page.definition.identity : undefined;
  const overview = page?.kind === 'overview';
  const params = useMemo(() => {
    if (identity) {
      return detailResourceParams(identity, route.params);
    }

    return overview ? NO_PARAMS : undefined;
  }, [identity, overview, route.params]);
  const key =
    params && source.state.kind === 'ready' && !source.refreshing
      ? ownData(source.view, 'extensionScopeKey')
      : undefined;
  const scopeKey = typeof key === 'string' && key.length > 0 && key.length <= 256 ? key : undefined;
  return useScopeAt(host, params && scopeKey ? { scopeKey, params, identity, layout } : undefined);
}

/** A list page's scope, for the menu of its header: the page on screen in a connected connection, keyed by the page itself. Nothing is watched while `wanted` is false. */
export function useListScope(host: PlaceHost, wanted: boolean): OwnerScope {
  return useScopeAt(
    host,
    wanted
      ? {
          scopeKey: host.route.contribution,
          params: NO_PARAMS,
          identity: undefined,
          layout: undefined,
        }
      : undefined,
  );
}
