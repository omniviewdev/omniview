import { facetsOf, nameOf, titleOf } from '../../../page';
import type { IconName } from '@omniviewdev/kit';
import { MAX_PARAM, MAX_PARAMS } from '@omniviewdev/runtime/internal/extensions-v2';
import { readTarget } from '../../../../packages/omniviewdev-runtime/src/ui/contract/sidebarTargets';
import {
  LIMITS,
  type Contributions,
  type Description,
  type Route,
  type RouteInput,
} from '../../../shell';
import {
  connectionArea,
  UNKNOWN_AREA,
  type AreaFace,
  type AreaKey,
  type TabRoute,
} from '../../../shell/core/tabs';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { GRAPH_PAGE } from '../../../graph/route';
import { NEW_TAB_PAGE, newTabPlace } from '../pages/newTabRoute';
import type {
  ContributionV1,
  CustomPageV1,
  DetailPageDefinition,
  FrameV1,
  OverviewPageDefinition,
  PageV1,
  SidebarNodeV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { clipText } from '../../../page/sectionClip';
import { line } from '../../../shell/core/notices/text';
import { CELL_LIMITS } from '../../../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { skeletonOf } from '../../../../packages/omniviewdev-runtime/src/ui/contract/sidebarTargets';
import { failureWords } from '../../loader/failure';
import {
  ConnectionNames,
  laneNameOf,
  pathSaid,
  restoredContext,
  restoredFace,
} from '../../../shell/connections/connectionName';
import { HOME_ROUTE, hostPageOf } from '../../../shell/hostPages';
import type { PluginEntry } from '../../loader/pluginStore';
import type { PluginSource } from '../../loader/pluginSource';
import { HOME_PAGE, HOST_PLUGIN } from '../../../shell/hostPages';
import type { Published } from './published';
import { isSchemaPage, sameSchemaSubject } from '../schemaPages/routes';
import { tabContextOf, type PageAbout } from '../pages/tabContext';
import { entryOf } from '../../loader/pluginSource';
import { NEW_FRAME } from '../../../shell/newFrame';
import { recordsOf, togetherArea, togetherOf, togetherRoute } from '../together/route';

// The tab model's side of the seam (ui-next/shell/core/tabs/README.md, "The seam: Contributions"): what the model asks the plugin host, answered from what the host knows of each
// installed plugin. The model asks five pure, synchronous questions and never a plugin; each answer here is read from the loaded contributions and from the frames the mounted pages
// published, so the host runs no plugin code to answer one. A plugin that has not loaded says nothing yet, and the model keeps the face a tab has until it does.

/** What a route is called in a table of published values: a route is plain data, so its text is its identity. */
export const routeKey = (route: TabRoute): string =>
  route.kind === 'extension-view'
    ? JSON.stringify([route.kind, route.plugin, route.point, route.offer, route.connection])
    : JSON.stringify([route.plugin, route.contribution, route.params]);

/** The route a `routeKey` was made from; `undefined` when the text is not the key of a route. */
function routeOfKey(key: string): Route | undefined {
  let parsed: unknown;
  try {
    parsed = JSON.parse(key);
  } catch {
    return undefined;
  }

  const items: readonly unknown[] = Array.isArray(parsed) ? parsed : [];
  const [plugin, contribution, params] = items;
  if (
    typeof plugin !== 'string' ||
    typeof contribution !== 'string' ||
    typeof params !== 'object' ||
    params === null
  ) {
    return undefined;
  }

  return { plugin, contribution, params: Object.fromEntries(Object.entries(params)) };
}

/** The connection a route names, the scope a plugin's tabs are told apart by. */
export function connectionOf(route: TabRoute): string | undefined {
  if (route.kind === 'extension-view') {
    return route.connection;
  }

  const { connection } = route.params;
  return typeof connection === 'string' ? connection : undefined;
}

/** The page of a contribution a route names, as the host draws it: one of the plugin's, a schema page of the host's in the plugin's route space, else the plugin's own first page. */
export const pageOf = (contribution: ContributionV1, route: Route): string =>
  Object.hasOwn(contribution.pages, route.contribution) || isSchemaPage(route.contribution)
    ? route.contribution
    : contribution.home;

/** The route's parameters a page's hook is told besides the connection (`RouteV1.params`): the ones that are text. For a detail page they are the object's identity. */
export const textParamsOf = (route: Route): Readonly<Record<string, string>> =>
  Object.fromEntries(
    Object.entries(route.params).flatMap(([name, value]) =>
      name !== 'connection' && typeof value === 'string' ? [[name, value] as const] : [],
    ),
  );

/** What a custom page asked for with `context.setParams` (KL7): the route it asks the tab to be at, or what is wrong with the call. */
export type ParamsAsked = { readonly route: Route } | { readonly problem: string };

/**
 * The route a custom page asks for when it sets its own parameters: the route the tab is at, with `next` for its parameters (as the whole set: the ones it does not name are gone) and the connection the page is read in kept, which a call never changes. Plugin data, read as such and never trusted
 * to its type: parameters that are text, with the empty ones left out (an empty parameter names nothing, as the tab model has it). Anything else, and a parameter called `connection`, is a problem that names it, and the call is ignored. Entries, not assignments: a name such as `__proto__` is data here.
 */
export function askedParams(route: Route, next: unknown): ParamsAsked {
  if (typeof next !== 'object' || next === null || Array.isArray(next)) {
    return { problem: 'the parameters are not an object of text values' };
  }

  const kept: Array<readonly [string, string]> = [];
  for (const [name, value] of Object.entries(next)) {
    if (typeof value !== 'string') {
      return { problem: `the parameter "${name}" is not text` };
    }

    if (name === 'connection') {
      return {
        problem:
          'the parameters hold "connection", which is not a parameter: it is the connection the page is read in, and a call never changes it',
      };
    }

    if (value !== '') {
      kept.push([name, value]);
    }
  }

  const connection = connectionOf(route);
  return {
    route: {
      plugin: route.plugin,
      contribution: route.contribution,
      params: Object.fromEntries([
        ...kept,
        ...(connection === undefined ? [] : [['connection', connection] as const]),
      ]),
    },
  };
}

/**
 * The route a custom page asks for with `context.openPage` (LH1): a page of its own plugin, with the parameters it names, in the connection the calling page is read in (none for a page read in none), or what is wrong with the call. The host's schema pages of the plugin's types count as its own, as they do for a link. Plugin data, read as such and never trusted to its type. The plugin is not
 * in the target: `pages` is the calling plugin's own, so no other plugin's page can be named, and a page that is not a key of it is a problem. So are parameters that `askedParams` refuses (not text, or called `connection`) and parameters beyond the bounds a contributed command's `openPage` is held to (`MAX_PARAMS`, `MAX_PARAM`): the call is ignored, and the problem names what was wrong.
 */
export function askedPage(
  pages: Readonly<Record<string, PageV1>>,
  plugin: string,
  connection: string | undefined,
  target: unknown,
): ParamsAsked {
  if (typeof target !== 'object' || target === null) {
    return { problem: 'the target is not an object with a page' };
  }

  const page: unknown = Reflect.get(target, 'page');
  if (typeof page !== 'string') {
    return { problem: 'the target names no page' };
  }

  if (!Object.hasOwn(pages, page) && !isSchemaPage(page)) {
    return { problem: `the plugin has no page "${page}"` };
  }

  const params: unknown = Reflect.get(target, 'params') ?? {};
  const entries =
    typeof params === 'object' && params !== null && !Array.isArray(params)
      ? Object.entries(params)
      : [];
  if (entries.length > MAX_PARAMS) {
    return { problem: `the parameters are more than ${String(MAX_PARAMS)}` };
  }

  const long = entries.find(
    ([name, value]) =>
      name.length > MAX_PARAM || (typeof value === 'string' && value.length > MAX_PARAM),
  );
  if (long !== undefined) {
    return {
      problem: `the parameter "${long[0].slice(0, 64)}" is longer than ${String(MAX_PARAM)} characters`,
    };
  }

  return askedParams(
    { plugin, contribution: page, params: connection === undefined ? {} : { connection } },
    params,
  );
}

/** What the window knows of a plugin's connections (`ContributionsDeps.choice`). */
export type PluginChoice = {
  /**
   * What the window knows of the plugin's connections: `ready` (it read them, and `keys` are all there are, possibly none), `unread` (the first read has not come back) or `failed` (it came back failing and there is no earlier list
   * to go by). Only a `ready` list says that a connection is the only one (`inOnlyConnection`).
   */
  readonly state: 'ready' | 'unread' | 'failed';
  /** The keys of the connections the window has read for the plugin. */
  readonly keys: readonly string[];
  /** The key of the connection of the plugin that was opened last, in any window. */
  readonly last: string | undefined;
};

/** What a mounted page publishes: the frame its hook answered, and what the host read off its view of the resource it is about (`PageAbout`), which the tab's context says (`TabContext.resourceType`, `resourceKey`). */
/** What a page published of itself. `list` is where the part of the path before the page's own name leads. */
export type PageFrame = FrameV1 & {
  readonly about?: PageAbout | undefined;
  readonly list?: Route | undefined;
  /** The visual that the header of the page names (`RouteTile`): the tab of a page that the plugin draws whole has it. */ readonly drawn?:
    | string
    | undefined;
  /** What that header says to tell the page from another (`qualifier`); `''` once it says none any more. */ readonly qualifier?:
    | string
    | undefined;
};

export type ContributionsDeps = {
  readonly plugins: PluginSource;
  /** Host-owned descriptions for tagged sidebar locations, never ordinary page completion. */
  readonly describeView?: Contributions['describeView'];
  /** The frame each mounted page published, by `routeKey`, and what it is about: the lane it published is where the name of its connection is read (`connectionName.ts`). */
  readonly frames: Published<PageFrame>;
  /** The names this window has learned for its connections, by plugin and key. Default: a set of its own. */
  readonly names?: ConnectionNames | undefined;
  /**
   * What the window knows of a plugin's connections (HM1): the keys, and the one the plugin was last used in, in this window. With it a route that names no connection, of a plugin that has two or more, is completed from what the window knows
   * instead of being left for the plugin to answer with its first one, an arbitrary one (`complete`). Absent, or `undefined` for a plugin: the window knows none, and such a route stays as it is.
   */
  readonly choice?: ((plugin: string) => PluginChoice | undefined) | undefined;
  /** The lists over several connections: what each is called, and the page that its last tab leads back to. Absent: the window has none, and a saved tab of one is not brought back. */
  readonly together?:
    | {
        readonly nameOf: (id: string) => string | undefined;
        /** The same with all of its connections named. */
        readonly fullOf: (id: string) => string | undefined;
        readonly backOf: (id: string) => Route | undefined;
        /** What they are called, or which there are, changed. */
        readonly subscribe: (listener: () => void) => () => void;
      }
    | undefined;
};

/** The glyph of the sidebar entry that opens a page, for a page the host draws in the place of the plugin's. */
export const iconOfPage = (contribution: ContributionV1, page: string): IconName =>
  openerOf(skeletonOf(contribution.sidebar), page)?.icon ?? 'box';

/** The sidebar entry that opens a page: its glyph is the page's own before the page's hook has said another, and its visual the page's. */
function openerOf(nodes: readonly SidebarNodeV1[], page: string): SidebarNodeV1 | undefined {
  for (const node of nodes) {
    let found: SidebarNodeV1 | undefined;
    if (node.children === undefined) {
      const opens = readTarget(node);
      found =
        'target' in opens && opens.target.kind === 'page' && opens.target.page === page
          ? node
          : undefined;
    } else {
      found = openerOf(node.children, page);
    }

    if (found !== undefined) {
      return found;
    }
  }

  return undefined;
}

/**
 * The route of a plugin's own first page, for every place that opens a plugin and names no connection (the rail, Home's row, `+`, the palette's row for the plugin): its `landing` when it declares one, else its `home`, when it has loaded; else the stand-in that `complete` resolves.
 * A connection chosen opens the plugin's `home` (`../connections/actions.ts`), never this.
 */
const homeOf = (entry: PluginEntry): RouteInput => ({
  plugin: entry.id,
  contribution:
    entry.phase === 'ready' ? (entry.contribution.landing ?? entry.contribution.home) : HOME_PAGE,
});

/** What names the object of a page of ONE object: a detail page's definition, and a custom page's that has one. Such a page needs its object, so it does not follow the tab to another connection, and its list is the current entry of the sidebar. */
export const objectOf = (
  page: PageV1 | undefined,
): Pick<DetailPageDefinition, 'kind' | 'tile' | 'identity' | 'list'> | undefined =>
  page?.kind === 'detail' || page?.kind === 'custom' ? page.definition : undefined;

/** The parameters of a route that name its object. */
export const identityOf = (
  { identity }: Pick<DetailPageDefinition, 'identity'>,
  params: Readonly<Record<string, string>>,
): Readonly<Record<string, string>> =>
  Object.fromEntries(
    [identity.name, ...(identity.facets ?? [])].flatMap((name) =>
      params[name] === undefined ? [] : [[name, params[name]]],
    ),
  );

/** The place a route is: its object in its connection where its page is of ONE object, whichever part of the page the rest of its parameters name (a tab, a chosen row). `undefined` for every other page: its route is its place. */
export function placeOf(plugins: PluginSource, route: Route): string | undefined {
  const entry = entryOf(plugins, route.plugin);
  const object =
    entry?.phase === 'ready' ? objectOf(entry.contribution.pages[route.contribution]) : undefined;
  if (object === undefined) {
    return undefined;
  }

  const connection = connectionOf(route);
  return routeKey({
    ...route,
    params: {
      ...identityOf(object, textParamsOf(route)),
      ...(connection === undefined ? {} : { connection }),
    },
  });
}

/**
 * Whether two routes are one page of a plugin in one connection, about one thing, so that only its filters or the part of it that is shown differ (`Context.samePage` of the tab model). A page says what it is about with its `definition`, its `subject` or its `pageParams`; the host's schema pages are
 * about the type and the object that their route names. Of a page that says none of them, the parameters are filters where it is a list: a custom page is one where it fills its pane as a data view does (`layout: 'pane'`). Of any other nobody knows what its parameters name, so it is never said to be the same. A page of the host, and one of a plugin that has not loaded, is never said to be the same.
 */
export function samePage(plugins: PluginSource, a: TabRoute, b: TabRoute): boolean {
  if (
    a.kind !== undefined ||
    b.kind !== undefined ||
    a.plugin !== b.plugin ||
    a.contribution !== b.contribution ||
    connectionOf(a) !== connectionOf(b) ||
    togetherOf(a) !== togetherOf(b)
  ) {
    return false;
  }

  const entry = plugins.getSnapshot().find((each) => each.id === a.plugin);
  if (entry?.phase !== 'ready') {
    return false;
  }

  if (isSchemaPage(a.contribution)) {
    return sameSchemaSubject(a.params, b.params);
  }

  const page = entry.contribution.pages[a.contribution];
  if (page === undefined) {
    return false;
  }

  const about = page.kind === 'custom' && page.scope === 'plugin' ? page.subject : undefined;
  if (
    page.kind === 'custom' &&
    page.definition === undefined &&
    about === undefined &&
    page.pageParams === undefined &&
    page.layout !== 'pane'
  ) {
    return false;
  }

  return (
    placeOf(plugins, a) === placeOf(plugins, b) &&
    (about === undefined || a.params[about] === b.params[about]) &&
    (page.kind !== 'custom' ||
      page.pageParams === undefined ||
      page.pageParams.every((name) => a.params[name] === b.params[name]))
  );
}

/** Whether a page is read in no connection (KL2): a custom page of scope `plugin`, such as a plugin's landing. No connection is carried to it, no lane says one for it, and the panel handle it is given has none. */
export const readsNoConnection = (page: PageV1 | undefined): boolean =>
  page?.kind === 'custom' && page.scope === 'plugin';

/** The connection whose objects the page at `route` shows: none for a page that is read in none. The host's Graph page and the page of an empty tab name another plugin's in their parameters. */
export function shownConnectionOf(
  entries: readonly PluginEntry[],
  route: TabRoute,
): { readonly plugin: string; readonly key: string } | undefined {
  if (route.kind !== 'extension-view' && route.plugin === HOST_PLUGIN) {
    const plugin =
      route.contribution === GRAPH_PAGE || route.contribution === NEW_TAB_PAGE
        ? textParamsOf(route).plugin
        : undefined;
    const key = connectionOf(route);
    return plugin === undefined || key === undefined ? undefined : { plugin, key };
  }

  const entry = entries.find((candidate) => candidate.id === route.plugin);
  if (
    route.kind !== 'extension-view' &&
    entry?.phase === 'ready' &&
    readsNoConnection(entry.contribution.pages[pageOf(entry.contribution, route)])
  ) {
    return undefined;
  }

  // A view in a sidebar is read in the connection it names, and in none where it names none.
  const key = connectionOf(route);
  return key === undefined ? undefined : { plugin: route.plugin, key };
}

/** The area of the window's own pages, and that of the pages of an app that are read in none of its connections. */
export const HOME_AREA: AreaKey = 'home';
export const appArea = (plugin: string): AreaKey => JSON.stringify(['app', plugin]);

/** The connection whose area a page is of: the one it shows, or is about (`CustomPageV1.subject`: its settings), whichever plugin draws it. */
export function areaConnectionOf(
  entries: readonly PluginEntry[],
  route: TabRoute,
): { readonly plugin: string; readonly key: string } | undefined {
  const shown = shownConnectionOf(entries, route);
  if (shown !== undefined || route.kind === 'extension-view') {
    return shown;
  }

  const entry = entries.find((candidate) => candidate.id === route.plugin);
  const page =
    entry?.phase === 'ready'
      ? entry.contribution.pages[pageOf(entry.contribution, route)]
      : undefined;
  const about =
    page?.kind === 'custom' && page.scope === 'plugin' && page.subject !== undefined
      ? textParamsOf(route)[page.subject]
      : undefined;
  return about === undefined ? undefined : { plugin: route.plugin, key: about };
}

/**
 * The area of a page, which a tab never leaves (`Contributions.area`): its connection; else the app's, or the window's own. None for a page of a connection, and the graph of one, that names none: it waits for a choice. Not known while its plugin has not loaded.
 */
function areaOf(entries: readonly PluginEntry[], route: TabRoute): AreaKey | undefined {
  const set = togetherOf(route);
  if (set !== undefined) {
    return togetherArea(set);
  }

  const connection = areaConnectionOf(entries, route);
  if (connection !== undefined) {
    return connectionArea(connection.plugin, connection.key);
  }

  if (route.kind === 'extension-view') {
    return appArea(route.plugin);
  }

  const empty = newTabPlace(route)?.plugin;
  if (empty !== undefined) {
    // An app with a landing has pages of its own; in any other, what is opened first says the connection.
    const app = entries.find((candidate) => candidate.id === empty);
    return app?.phase === 'ready' && app.contribution.landing === undefined
      ? undefined
      : appArea(empty);
  }

  if (route.plugin === HOST_PLUGIN) {
    return route.contribution === GRAPH_PAGE ? undefined : HOME_AREA;
  }

  const entry = entries.find((candidate) => candidate.id === route.plugin);
  if (entry?.phase !== 'ready') {
    return UNKNOWN_AREA;
  }

  return readsNoConnection(entry.contribution.pages[pageOf(entry.contribution, route)])
    ? appArea(route.plugin)
    : undefined;
}

/** What a person knows a connection by, where its name is not known: the key is never said. */
const UNNAMED = 'this connection';

/** The words and the picture of an area (`Contributions.describeArea`). */
function areaFaceOf(
  entries: readonly PluginEntry[],
  names: ConnectionNames,
  route: TabRoute,
): AreaFace | undefined {
  const connection = areaConnectionOf(entries, route);
  if (connection !== undefined) {
    const { plugin, key } = connection;
    const name = names.named(plugin, key) ?? names.get(plugin, key) ?? UNNAMED;
    return { name, connection: connectionIdentity({ plugin, key, name }) };
  }

  const owner = newTabPlace(route)?.plugin ?? route.plugin;
  if (owner === HOST_PLUGIN) {
    return { name: 'Home', plugin: { id: HOST_PLUGIN, name: 'Home', icon: { glyph: 'house' } } };
  }

  const entry = entries.find((candidate) => candidate.id === owner);
  const { plugin } = entry === undefined ? {} : tabContextOf({ entry });
  return plugin && { name: plugin.name, plugin };
}

/** The routes that were read while their plugin had several connections: nobody chose, and the last one that is left is no choice of the person's either. */
const toChoose = new WeakSet<Route>();

/**
 * The route with the plugin's only connection written into it, where it names none and the page it names is read in one; else the very same route. Only a list that the window has read says that it is the only one, and a route that was there while there were several waits for a choice. The stand-in of a first page is not a page yet
 * (`complete`).
 */
export function inOnlyConnection(
  route: Route,
  entry: PluginEntry | undefined,
  choice: PluginChoice | undefined,
): Route {
  if (
    connectionOf(route) !== undefined ||
    togetherOf(route) !== undefined ||
    entry?.phase !== 'ready' ||
    choice?.state !== 'ready' ||
    choice.keys.length === 0 ||
    toChoose.has(route)
  ) {
    return route;
  }

  const { pages } = entry.contribution;
  const known =
    isSchemaPage(route.contribution) ||
    (Object.hasOwn(pages, route.contribution) && !readsNoConnection(pages[route.contribution]));
  if (known && choice.keys.length > 1) {
    toChoose.add(route);
    return route;
  }

  return known ? { ...route, params: { ...route.params, connection: choice.keys[0] } } : route;
}

/**
 * What a detail route says about its tab (design 16 TI1, DM1, S61): the title `{name} · {Kind}`, the kind's glyph, the plugin's qualifiers (the parameters the definition lists: a group
 * first) with the connection after them, and the path `Plugin › connection › list › name`, whose list crumb leads back to the list. The connection is said by its NAME (`connectionName.ts`), or not at all when none
 * is known: the key a route carries is the scope's id and the parameter of the list crumb's route, and is drawn nowhere. Its subject is the visual of the object (`visual`, once its page has published it) over its type's
 * and the kind's glyph. It reads the route, the definition, the name and that key, and nothing else.
 */
export function describeDetail(
  pluginName: string,
  route: Route,
  definition: Pick<DetailPageDefinition, 'kind' | 'tile' | 'identity' | 'list'>,
  connectionName?: string,
  visual?: string,
): Description {
  const connection = connectionOf(route);
  const name = nameOf(definition, route.params);
  const { list, tile } = definition;
  return {
    title: titleOf(definition, route.params),
    icon: tile.icon,
    ...(visual === undefined && tile.type === undefined
      ? {}
      : { subject: { visual, type: tile.type, fallback: tile.icon } }),
    pluginName,
    path: [
      pluginName,
      ...(connectionName === undefined ? [] : [connectionName]),
      ...(list === undefined
        ? []
        : [
            {
              label: list.label,
              route: { plugin: route.plugin, contribution: list.page, params: { connection } },
            },
          ]),
      name === '' ? definition.kind : name,
    ],
    scope: connection === undefined ? undefined : { id: connection, label: connectionName ?? '' },
    facets: [
      ...facetsOf(definition, route.params),
      ...(connectionName === undefined ? [] : [connectionName]),
    ],
  };
}

/** The one route parameter the detail page of an overview is drawn with: it holds the connection's NAME, and the synthesized definition (`overviewAsDetail`) names it as the page's subject. Internal to the host: no route carries it. */
export const OVERVIEW_SUBJECT = 'scope';

/**
 * The detail definition an overview page is drawn with (HM3): the overview is the detail page's anatomy for a scope and not for an object, so the page header, the strip and the Overview are the detail page's own, unchanged, given a definition made from the
 * overview's. Its kind is the page's title (the word of the page's states and the heading while nothing names the connection), its tile and tabs are the overview's, and the one parameter that names its subject is `OVERVIEW_SUBJECT`, which the host fills with the connection's name.
 */
export const overviewAsDetail = (definition: OverviewPageDefinition): DetailPageDefinition => ({
  kind: definition.title,
  tile: definition.tile,
  identity: { name: OVERVIEW_SUBJECT },
  tabs: definition.tabs,
});

/**
 * What an overview route says about its tab (HM3): the page's title, the tile's glyph, the path `Plugin › connection` (the plugin alone while no connection is known), the scope, and the connection's name as the qualifier that tells two overviews apart. The page
 * is the page of a scope, so its face is the definition's, the plugin's and the connection's NAME alone, as an object's is (`describeDetail`): the same before the page's hook has run (a tab restored in the background, never drawn) and after it, and the key a route
 * carries is drawn nowhere.
 */
/** The glyph of the tab of an overview: the one of the sidebar entry that opens it, else the page's own. */
export const iconOfOverview = (
  contribution: ContributionV1,
  page: string,
  definition: OverviewPageDefinition,
): IconName => openerOf(skeletonOf(contribution.sidebar), page)?.icon ?? definition.tile.icon;

export function describeOverview(
  pluginName: string,
  route: Route,
  definition: OverviewPageDefinition,
  connectionName?: string,
  icon: IconName = definition.tile.icon,
): Description {
  const connection = connectionOf(route);
  return {
    title: definition.title,
    icon,
    pluginName,
    path: [pluginName, ...(connectionName === undefined ? [] : [connectionName])],
    scope: connection === undefined ? undefined : { id: connection, label: connectionName ?? '' },
    facets: connectionName === undefined ? [] : [connectionName],
  };
}

/**
 * What a custom page's route says about its tab (KL2): the page's title and glyph, the path `Plugin › connection › title` (the plugin and the title alone for a page read in no connection, and the plugin alone when the page is called as the plugin is), the scope for a page of a
 * connection, and the connection's name as the qualifier that tells two of its tabs apart. The Body draws the whole page, so the face is the definition's, the plugin's and the connection's NAME alone, the same before the Body has run (a tab restored in the background) and after it. A page
 * read in no connection has no scope, whatever its route carries: the lane never claims a connection for it. One that declares its `subject` (LH8) is about a connection of its plugin, and `connectionName` is that connection's name: said in the path and the qualifier as a page's own connection is, and in no scope.
 * One that declares the object it is about (`definition`) is described as a detail page is. Its subject is the visual its header names (`visual`, once the Body has drawn it) over the page's glyph.
 */
export function describeCustom(
  pluginName: string,
  route: Route,
  page: CustomPageV1,
  connectionName?: string,
  visual?: string,
): Description {
  if (page.definition !== undefined) {
    const { connection: _unread, ...params } = route.params;
    return describeDetail(
      pluginName,
      page.scope === 'plugin' ? { ...route, params } : route,
      page.definition,
      connectionName,
      visual,
    );
  }

  const connection = page.scope === 'plugin' ? undefined : connectionOf(route);
  const named = connection === undefined && page.scope !== 'plugin' ? undefined : connectionName;
  return {
    title: page.title,
    icon: page.icon,
    ...(visual === undefined ? {} : { subject: { visual, type: undefined, fallback: page.icon } }),
    pluginName,
    path: [
      pluginName,
      ...(named === undefined ? [] : [named]),
      ...(page.title.trim().toLowerCase() === pluginName.trim().toLowerCase() ? [] : [page.title]),
    ],
    scope: connection === undefined ? undefined : { id: connection, label: named ?? '' },
    facets: named === undefined ? [] : [named],
  };
}

/**
 * The model's `Contributions`, over the host's plugins. `describe` gives a tab its title, glyph and path from the page's own contribution (what its hook published, else the page's
 * definition and its sidebar entry), its scope from the connection its route names, and says the plugin's name so a tab that reads like another is told from it. `availability` opens a
 * plugin that is loading or failed to a page that says so (ch16 S65: degraded) and refuses one the host does not have. `complete` fills in the connection of the tab a destination is
 * opened from, and turns a page the plugin does not have into its home. `home` is a plugin's own first page; the window has none of its own.
 */
export function createContributions({
  plugins,
  frames,
  names = new ConnectionNames(),
  choice,
  describeView,
  together,
}: ContributionsDeps): Contributions {
  // What every page published says of its connection is learned when a page publishes, before the tabs are described again: a tab described before the tab whose page names the connection (a background tab earlier in the
  // strip) has the name in the same pass.
  // Only the page that published says a name: the frames that stayed are not asked again when another is published or when frames are dropped (`frameLifetime.ts`), or an older page's lane would put back a name a newer page changed.
  const learnFrames = (published: string): void => {
    const route = routeOfKey(published);
    const connection = route === undefined ? undefined : connectionOf(route);
    const lane = laneNameOf(frames.get(published)?.scope);
    if (route !== undefined && connection !== undefined && typeof lane === 'string') {
      names.learn(route.plugin, connection, lane);
    }
  };

  return {
    describeView,
    area: (route) => areaOf(plugins.getSnapshot(), route),
    afterLast: (route) => {
      const set = togetherOf(route);
      return set !== undefined
        ? (together?.backOf(set) ?? HOME_ROUTE)
        : areaConnectionOf(plugins.getSnapshot(), route) === undefined
          ? HOME_ROUTE
          : undefined;
    },
    describeArea: (route) => {
      const set = togetherOf(route);
      const face = areaFaceOf(plugins.getSnapshot(), names, route);
      return set === undefined
        ? face
        : face && { ...face, name: together?.nameOf(set) ?? face.name };
    },
    describe: (route): Description | undefined => {
      // A page of the host's own (the Plugins page, Home): no scope, no path and no plugin name (ch16 X7). Plugins is a singleton tab of the whole window (ch16 S9); Home is an ordinary tab, and several may exist.
      const hosted = hostPageOf(route);
      if (hosted !== undefined) {
        return {
          title: hosted.titleOf?.(route) ?? hosted.title,
          icon: hosted.icon,
          singleton: hosted.singleton !== false,
          empty: hosted.empty,
          path: [],
        };
      }

      const entry = entryOf(plugins, route.plugin);
      if (entry === undefined) {
        return undefined;
      }

      // The connection a route names is a KEY, and a tab says it by the NAME: this is the one place a face is made from a route, so no surface of the shell can draw the key. Where no name is known the
      // face says no connection: the scope keeps the key as its id (it tells places apart, and is never drawn) with an empty label. A name a page's lane says is learned, so another page of the connection has it.
      const frame = frames.get(routeKey(route));
      const connection = connectionOf(route);
      const lane = laneNameOf(frame?.scope);

      // The host's list says the name of a connection it holds, the one a person gave it when one did (LH3b), and the window keeps it: it stays the name when the list drops the connection, over what a page's lane says.
      const listed = connection === undefined ? undefined : names.listed(route.plugin, connection);
      if (connection !== undefined && listed !== undefined) {
        names.give(route.plugin, connection, listed);
      }

      // `null`: the page's lane says it has no name for the connection (a face marked as it, with no text): a name learned before is not put in its place, and the host's name is not taken back.
      const name =
        connection === undefined
          ? undefined
          : (names.named(route.plugin, connection) ??
            (lane === null ? undefined : names.get(route.plugin, connection, lane)));
      // What a tab is saved with as the name of its connection: the host's own, never what a page said.
      const given = connection === undefined ? undefined : names.named(route.plugin, connection);
      const scope = connection === undefined ? undefined : { id: connection, label: name ?? '' };
      const facets = name === undefined ? [] : [name];
      if (entry.phase !== 'ready') {
        // A plugin that is loading has said nothing yet: the stand-in names a tab opened at it, and is never taken for what the plugin says, so a tab restored from a session keeps the face it was
        // saved with until the plugin registers. A plugin that did not load has said what it is: its tab says so, with the error glyph; one that is starting again after a reload is the mock's
        // starting plugin (ch16 S89, PO1), where nothing failed, and keeps the plugin's own.
        const standIn = entry.phase === 'loading' ? { provisional: true as const } : {};
        const faulted = entry.phase === 'failed' && failureWords(entry.failure).faulted;
        return {
          title: entry.name,
          icon: faulted ? 'status-error' : 'box',
          pluginName: entry.name,
          path: [entry.name],
          scope,
          facets,
          context: tabContextOf({ entry, connection, connectionName: given }),
          ...standIn,
        };
      }

      const { contribution } = entry;
      const page = pageOf(contribution, route);
      const found = contribution.pages[page];
      const set = togetherOf(route);
      if (set !== undefined && found?.kind === 'filter-list') {
        const icon = iconOfPage(contribution, page);
        const called = together?.nameOf(set);
        const words = called === undefined ? [] : [called];
        return {
          title: found.definition.title,
          icon,
          subject: { type: found.definition.tile?.type ?? found.resourceType, fallback: icon },
          pluginName: contribution.plugin.name,
          path: [contribution.plugin.name, ...words, found.definition.title],
          facets: words,
          among: together?.fullOf(set),
          context: tabContextOf({ entry }),
        };
      }

      if (found?.kind === 'detail') {
        // An object's face is the route's, the definition's and the connection's name alone: it is the same before the page's hook has run (the name is the one this window has learned, if any), in every state of the data, and in a tab that was never shown.
        // The one thing the page adds is the key of its object's visual, once it has read the object: the tab keeps it, so a restored tab draws the object as its page does.
        return {
          ...describeDetail(
            contribution.plugin.name,
            route,
            found.definition,
            name,
            frame?.tab.visual,
          ),
          context: tabContextOf({
            entry,
            connection,
            connectionName: given,
            resource: { kind: found.definition.kind, name: nameOf(found.definition, route.params) },
            about: frame?.about,
          }),
        };
      }

      if (found?.kind === 'overview') {
        // A scope's face is the same, from the definition, the plugin and the connection's name alone: what the page publishes says the same words, so a tab that was never shown names its place as the tab on screen does.
        return {
          ...describeOverview(
            contribution.plugin.name,
            route,
            found.definition,
            name,
            iconOfOverview(contribution, pageOf(contribution, route), found.definition),
          ),
          context: tabContextOf({ entry, connection, connectionName: given }),
        };
      }

      if (found?.kind === 'custom') {
        // The plugin draws the whole page, so its face is the definition's, the plugin's and the connection's name alone, as a scope's is. A page about a connection of its plugin (LH8) says the name the host's list gives that connection, and is a stand-in while the host holds none: a tab keeps the face it was saved with, and never says the key.
        const key =
          found.scope === 'plugin' && typeof found.subject === 'string'
            ? route.params[found.subject]
            : undefined;
        const about = typeof key === 'string' ? names.named(route.plugin, key) : undefined;
        const face = {
          ...describeCustom(
            contribution.plugin.name,
            route,
            found,
            found.scope === 'plugin' ? about : name,
            frame?.drawn,
          ),
          // A plugin's words, one clean line: only what tells the tab apart is made of them, never its title.
          ...(frame?.qualifier === undefined
            ? {}
            : { qualifier: line(frame.qualifier, LIMITS.qualifier) }),
          context: tabContextOf({
            entry,
            connection: found.scope === 'plugin' ? undefined : connection,
            connectionName: given,
            ...(found.definition === undefined
              ? {}
              : {
                  resource: {
                    kind: found.definition.kind,
                    name: nameOf(found.definition, route.params),
                  },
                }),
          }),
        };
        return typeof key === 'string' && about === undefined
          ? { ...face, provisional: true }
          : face;
      }

      // A schema page has no definition of the plugin's: until it has published its own words, it is called by what its route names (a type, or an object).
      const named = isSchemaPage(page) ? (route.params.id ?? route.params.type) : undefined;
      const title =
        frame?.tab.title ??
        found?.definition.title ??
        (typeof named === 'string' && named !== ''
          ? clipText(named, CELL_LIMITS.word)
          : entry.name);
      const opener = openerOf(skeletonOf(contribution.sidebar), page);
      const icon = frame?.tab.icon ?? opener?.icon ?? 'box';
      const visual = frame?.tab.visual ?? opener?.visual;
      const type =
        found?.kind === 'list' || found?.kind === 'filter-list'
          ? (found.definition.tile?.type ?? found.resourceType)
          : undefined;
      const said = pathSaid(
        frame?.path ?? [contribution.plugin.name, ...(name === undefined ? [] : [name]), title],
        connection,
        name,
        lane ?? undefined,
      );
      // Only a page of the host's says where a part of its path leads: what a plugin's page publishes is its own.
      const list = isSchemaPage(page) ? frame?.list : undefined;
      return {
        title,
        icon,
        ...(type === undefined && visual === undefined
          ? {}
          : { subject: { visual, type, fallback: icon } }),
        pluginName: contribution.plugin.name,
        path:
          list === undefined
            ? said
            : said.map((label, index) =>
                index === said.length - 2 ? { label, route: list } : label,
              ),
        scope,
        facets,
        context: tabContextOf({ entry, connection, connectionName: given, about: frame?.about }),
      };
    },
    availability: (route) => {
      const hosted = hostPageOf(route);
      if (hosted !== undefined) {
        // A host page the window does not offer says why (`HostPageDefinition.unavailable`).
        const reason = hosted.unavailable?.();
        return reason === undefined ? { state: 'available' } : { state: 'unavailable', reason };
      }

      const entry = entryOf(plugins, route.plugin);
      if (entry === undefined) {
        return { state: 'unavailable', reason: 'This plugin is not installed, or is turned off.' };
      }

      if (entry.phase === 'ready') {
        return { state: 'available' };
      }

      if (entry.phase === 'loading') {
        return { state: 'degraded', reason: 'This plugin is loading.' };
      }

      // A plugin that stopped says why, in the host's words; one whose bundle failed says it did not load.
      return {
        state: 'degraded',
        reason:
          entry.failure.kind === 'unloaded' ? entry.failure.message : 'This plugin did not load.',
      };
    },
    complete: (route, { from, source }) => {
      // A host page is not a plugin's page: its route says what it reads, and the Graph page's `plugin` and `connection` go together. The connection of the tab it is opened from is not its connection, so a route that names none stays as it is.
      if (hostPageOf(route) !== undefined) {
        return route;
      }

      const entry = entryOf(plugins, route.plugin);
      const loaded = entry?.phase === 'ready' ? entry.contribution : undefined;
      // A route that names no page the plugin has is its first page, the plugin's `home`: what a connection opens.
      const asksHome =
        loaded !== undefined &&
        (route.contribution === HOME_PAGE ||
          (!Object.hasOwn(loaded.pages, route.contribution) && !isSchemaPage(route.contribution)));
      const page = asksHome ? loaded.home : route.contribution;
      // A list over several connections opens the lists that can be such a one in the same place. Every other page is read in one connection, which the place does not say.
      if (togetherOf(route) !== undefined) {
        return route;
      }

      const set = NEW_FRAME && route.params.connection === undefined ? togetherOf(from) : undefined;
      if (
        set !== undefined &&
        from?.plugin === route.plugin &&
        recordsOf(route.plugin, loaded?.pages[route.contribution]) !== undefined
      ) {
        return togetherRoute(route.plugin, route.contribution, set);
      }

      // A page that is read in no connection (the landing) keeps none (KL2): the connection of the tab it is opened from is not carried to it, and the one a link or an entry names is dropped, so the page is one place whoever opens it.
      if (
        loaded !== undefined &&
        readsNoConnection(Object.hasOwn(loaded.pages, page) ? loaded.pages[page] : undefined)
      ) {
        return page === route.contribution && route.params.connection === undefined
          ? route
          : {
              plugin: route.plugin,
              contribution: page,
              params: Object.fromEntries(
                Object.entries(route.params).filter(([name]) => name !== 'connection'),
              ),
            };
      }

      // A sidebar entry names a page, not a connection: the page opens in the connection of the tab it is opened from.
      const inherited =
        from !== undefined && (newTabPlace(from)?.plugin ?? from.plugin) === route.plugin
          ? connectionOf(from)
          : undefined;
      let params =
        route.params.connection === undefined && typeof inherited === 'string'
          ? { ...route.params, connection: inherited }
          : route.params;
      // A plugin that declares a landing (KL2) says what a route that names no connection is: the landing, in place of every choice the window would make below (Home, the connection last used, the plugin's first). The landing says nothing of the page
      // the route named, which needs a connection it does not have. A tab that is already open keeps the route it has (`refresh`), but for the stand-in of a first page, which is the landing as it is Home's.
      if (
        loaded?.landing !== undefined &&
        params.connection === undefined &&
        (asksHome || source !== 'refresh')
      ) {
        return { plugin: route.plugin, contribution: loaded.landing, params: {} };
      }

      // A route that still names no connection is read by the plugin in its first one, which with two or more is an arbitrary one: the window chooses instead (HM1). The connection the plugin was last used in; with none used there is nothing
      // to choose from, and the destination is Home, where they are listed. The only connection is written into the route; with none it stays as it is. While the list is not known (HM2: not read yet, or the read failed and
      // there is no earlier list) nothing can be chosen either, and the destination is Home too: the plugin is never opened on a connection that nobody chose. A tab that is already open keeps the route it has (`refresh`): this is for what
      // the person opens.
      if (params.connection === undefined && entry?.phase === 'ready' && source !== 'refresh') {
        const known = choice?.(route.plugin);
        if (known !== undefined && known.state !== 'ready') {
          return HOME_ROUTE;
        }

        if (known !== undefined && known.keys.length > 1) {
          if (known.last === undefined || !known.keys.includes(known.last)) {
            return HOME_ROUTE;
          }

          params = { ...params, connection: known.last };
        }
      }

      const completed =
        page === route.contribution && params === route.params
          ? route
          : { plugin: route.plugin, contribution: page, params };
      // A page that a tab is at already is given its connection by `nameTabs`, which draws nothing again.
      return source === 'refresh' && completed === route
        ? route
        : inOnlyConnection(completed, entry, choice?.(route.plugin));
    },
    // A tab that comes back once the window knows its plugin's only connection names it from the start. A saved tab of a host page the window does not offer (the Graph page, in a build with no graph history) is not brought back, and neither is an entry of a tab's history that names it: a window that has no page does not draw one.
    restore: (route) => {
      const set = togetherOf(route);
      if (set !== undefined) {
        return together?.nameOf(set) === undefined ? false : route;
      }

      const page = hostPageOf(route);
      return page?.unavailable?.() !== undefined
        ? false
        : inOnlyConnection(route, entryOf(plugins, route.plugin), choice?.(route.plugin));
    },
    // A saved tab's face, as the host lets it stand: a build before the names saved the key in it, and a tab drawn while its plugin loads must say none (`restoredFace`).
    restoreFace: (face, route) => restoredContext(restoredFace(face, route, names), route, names),
    // The window opens no page of its own (decision A17: it is empty, and the session brings back what the user had): a home is a plugin's, asked for by its id.
    home: (plugin) => {
      const entry = plugin === undefined ? undefined : entryOf(plugins, plugin);
      return entry === undefined ? undefined : homeOf(entry);
    },
    subscribe: (listener) => {
      const stops = [
        plugins.subscribe(listener),
        frames.onPublish(learnFrames),
        frames.subscribe(listener),
        names.onListed(listener),
        ...(together === undefined ? [] : [together.subscribe(listener)]),
      ];
      return () => {
        for (const stop of stops) {
          stop();
        }
      };
    },
  };
}
