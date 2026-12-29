import { isIconName, isStatusRefinement } from '@omniviewdev/kit';
import type {
  ContributionV1,
  SidebarNodeV1,
  SidebarPaneV1,
  SidebarPaneActionV1,
  SidebarPaneHeaderV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { isExtensionIdSegment } from '../extensions/wire.js';
import { isListFilterCatalog } from './listFilterCatalog.js';
import { PALETTE_LIMITS } from './paletteLimits.js';
import {
  dressed,
  dressProblems,
  readTarget,
  SCHEMA_LIST_PAGE,
  validStatus,
  validTone,
  type Params,
} from './sidebarTargets.js';
import { isVisualKey } from './visualRef.js';
import { isRecord } from '../../values';

// Admission: what a bundle's exports must be before the host builds anything from them. A bundle is plugin code, and what it hands over is
// `unknown` until this says otherwise; the checks are the shape the host reads, not a style. Pure: no React, no registry, no I/O.
//
// What it cannot check, and who does: that an `icon` is a glyph the kit has (the kit exports no list of names, so a name from a newer kit renders
// nothing useful and its component throws: the sidebar's boundary contains it); that a hook behaves (the boundary around the page); that the types the
// plugin was compiled against are the types it runs with (the API report, strategy R11).
//
// What routes are made from (`pages`, `home`, `landing`) is read ONCE, as data, into the host's own copy: no getter runs and no member is inherited. The copy inherits nothing from the bundle's objects, and holds every member routes are made from as its own,
// an absent one as `undefined`, so nothing the bundle defines later is read in its place. The checks read the copy, and so does everything after admission.

/** The export of contract v1 in a bundle. */
export const CONTRIBUTION_EXPORT_V1 = 'contributionV1';

/** The glyph colours the shell accepts (`ShellAccent`). */
const ACCENTS: Readonly<Record<string, true>> = {
  orange: true,
  green: true,
  blue: true,
  purple: true,
  pink: true,
  red: true,
  teal: true,
};

/** Enough problems to fix a bundle, few enough to read in a log line. */
const MAX_PROBLEMS = 8;

/** The longest key of a type a detail page names (the bound `resourceType` has in the contract; the key is ASCII, so characters are bytes). */
const TYPE_KEY_LIMIT = 1024;

/** A type's key: a provider, then a type of one or more parts joined by slashes, in the ASCII that native type names are written in. No space, control or format character, and no empty part, so no URL. */
const TYPE_KEY = /^type:[\w.-]+(?:\/[\w.:-]+)+$/;

/** A part of a type's key that is dots only: a step in a path. */
const DOT_PART = /(?:^type:|\/)\.+(?:\/|$)/;

/** A plugin's page id: ASCII letters and digits, in parts joined by one separator. */
const PAGE_ID = /^[A-Za-z0-9]+(?:[._/-][A-Za-z0-9]+)*$/;
const PAGE_ID_LIMIT = 128;

/** The prefix of the page ids that are the host's, in any case. */
const HOST_PAGE_PREFIX = 'omniview.';

/** The members that routes are made from, of the contribution and of what it holds: the host's copy has each as its own. */
const ROUTED = ['pages', 'home', 'landing'] as const;
const ROUTED_OF_PAGE = [
  'kind',
  'scope',
  'subject',
  'pageParams',
  'resourceType',
  'definition',
] as const;
const ROUTED_OF_DEFINITION = ['identity', 'list'] as const;
const ROUTED_OF_HELD = { identity: ['name', 'facets'], list: ['page', 'label'] } as const;

/** A page id that a message can say as it is. */
const PLAIN_ID = /^[\w.$:/-]{1,64}$/;

/** How much of a text of the plugin's a message says. */
const SAID_LIMIT = 64;

/** Control, format, unassigned and separator characters: what would break or reorder a line of a log. */
const UNPRINTABLE = /[\p{C}\p{Zl}\p{Zp}]/gu;

/** A text of the plugin's as a message says it: cut, quoted and escaped. A value that is no text is said by its type when saying it would run the plugin's code. */
function quoted(value: unknown): string {
  const text =
    typeof value === 'function' || (typeof value === 'object' && value !== null)
      ? typeof value
      : String(value);
  return JSON.stringify(text.length > SAID_LIMIT ? `${text.slice(0, SAID_LIMIT)}…` : text).replace(
    UNPRINTABLE,
    (found) => `\\u{${(found.codePointAt(0) ?? 0).toString(16)}}`,
  );
}

/** An id that is part of a member's path in a message: a plain one as it is, any other quoted. */
const shownId = (id: string): string => (PLAIN_ID.test(id) ? id : quoted(id));

const isText = (value: unknown): value is string =>
  typeof value === 'string' && value.trim() !== '';
const isFunction = (value: unknown): boolean => typeof value === 'function';

type Problems = string[];

type Members = Record<string, unknown>;

/**
 * The host's copy of a plain object whose members are all data, each read once through its descriptor, one that is not enumerable as every other. A member of `routed` that the object does not have is the copy's own `undefined`. `undefined` for an object that
 * has an accessor, or that has more above it than the root of its realm, from which it would inherit.
 */
function copyOf(value: object, routed: readonly string[]): Members | undefined {
  const above: object | null = Object.getPrototypeOf(value) as object | null;
  if (above !== null && Object.getPrototypeOf(above) !== null) {
    return undefined;
  }

  const copy: Members = {};
  for (const key of Reflect.ownKeys(value)) {
    const member = Object.getOwnPropertyDescriptor(value, key);
    if (member === undefined || !('value' in member)) {
      return undefined;
    }

    Object.defineProperty(copy, key, {
      value: member.value as unknown,
      enumerable: true,
      writable: true,
      configurable: true,
    });
  }

  for (const name of routed) {
    if (!Object.hasOwn(copy, name)) {
      copy[name] = undefined;
    }
  }

  return copy;
}

/** The items of a list as data: it ends at the first that is a hole or an accessor, which is left `undefined` for the list's own check to refuse. */
function itemsOf(list: readonly unknown[]): readonly unknown[] {
  const items: unknown[] = [];
  for (let index = 0; index < list.length; index += 1) {
    const item = Object.getOwnPropertyDescriptor(list, index);
    if (item === undefined || !('value' in item)) {
      items.push(undefined);
      break;
    }

    items.push(item.value);
  }

  return Object.freeze(items);
}

/** The host's copy of a page, of its definition, and of the definition's identity and list, which routes are made from. `undefined` when one of them is not plain data. */
function pageCopy(page: object): Members | undefined {
  const copy = copyOf(page, ROUTED_OF_PAGE);
  if (copy !== undefined && Array.isArray(copy.pageParams)) {
    copy.pageParams = itemsOf(copy.pageParams);
  }

  if (copy === undefined || !isRecord(copy.definition)) {
    return copy && Object.freeze(copy);
  }

  const definition = copyOf(copy.definition, ROUTED_OF_DEFINITION);
  if (definition === undefined) {
    return undefined;
  }

  for (const name of ROUTED_OF_DEFINITION) {
    const held = definition[name];
    if (!isRecord(held)) {
      continue;
    }

    const own = copyOf(held, ROUTED_OF_HELD[name]);
    if (own === undefined) {
      return undefined;
    }

    if (name === 'identity' && Array.isArray(own.facets)) {
      own.facets = itemsOf(own.facets);
    }

    definition[name] = Object.freeze(own);
  }

  copy.definition = Object.freeze(definition);
  return Object.freeze(copy);
}

/** The host's copy of `pages`: every page that is a member of `pages` itself, enumerable or not. A page that cannot be copied is a problem and is not in the copy. */
function pagesCopy(pages: Readonly<Members>, problems: Problems): Readonly<Members> {
  const copy = Object.create(null) as Members;
  for (const id of Object.getOwnPropertyNames(pages)) {
    const member = Object.getOwnPropertyDescriptor(pages, id);
    const page: unknown = member !== undefined && 'value' in member ? member.value : undefined;
    const own = isRecord(page) ? pageCopy(page) : page;
    if (member === undefined || !('value' in member) || (isRecord(page) && own === undefined)) {
      problems.push(
        `pages.${shownId(id)} is not plain data: it and its definition are plain objects, with no accessor and no inherited member`,
      );
    } else {
      copy[id] = own;
    }
  }

  for (const id in pages) {
    if (!Object.hasOwn(pages, id)) {
      problems.push(`pages.${shownId(id)} is inherited: a page is a member of pages itself`);
    }
  }

  return Object.freeze(copy);
}

/** The contribution the host reads: an object with no prototype that holds the bundle's own members, the ones routes are made from as the host's copy of them. */
function routedCopy(value: Readonly<Members>, problems: Problems): Readonly<Members> {
  const members: PropertyDescriptorMap = Object.getOwnPropertyDescriptors(value);
  for (const name of ROUTED) {
    const member = members[name];
    if (member === undefined ? name in value : !('value' in member)) {
      problems.push(`${name} is not a plain data member`);
    }

    members[name] = {
      value: member !== undefined && 'value' in member ? (member.value as unknown) : undefined,
      enumerable: true,
    };
  }

  for (const name in value) {
    if (!Object.hasOwn(members, name)) {
      problems.push(`${shownId(name)} is inherited: a member of the contribution is its own`);
    }
  }

  const pages: unknown = members.pages?.value;
  if (isRecord(pages)) {
    members.pages = { value: pagesCopy(pages, problems), enumerable: true };
  }

  return Object.create(null, members) as Members;
}

/**
 * What an entry's count may be: absent, a number (as it always was), `null` (the entry has a count slot and no number yet) or an approximate count. Whether a number is a count (a whole number of at least zero) is not
 * checked: it never was, and the shell draws a number that is not one as an empty slot. A bundle written before the last two shapes is admitted; one that writes them is refused by a host that predates them, by this check's older words.
 */
function isCount(count: unknown): boolean {
  return (
    count === undefined ||
    count === null ||
    typeof count === 'number' ||
    (isRecord(count) && count.approximate === true && typeof count.value === 'number')
  );
}

/** A leaf of the skeleton and the page it opens: the leaf's `id` unless it names another with `page`. A leaf that opens a connection opens no page, and is not here. */
type Leaf = {
  readonly id: string;
  readonly page: string;
  readonly params: Params;
  readonly connection?: string;
};

function checkNodes(
  nodes: unknown,
  where: string,
  problems: Problems,
  seen: Set<string>,
  leaves: Leaf[],
): void {
  // No more is said than this, and a tree that holds itself has the same ids again without end.
  if (problems.length >= MAX_PROBLEMS) {
    return;
  }

  if (!Array.isArray(nodes)) {
    problems.push(`${where} is not a list`);
    return;
  }

  nodes.forEach((node: unknown, index) => {
    const at = `${where}[${String(index)}]`;
    if (!isRecord(node)) {
      problems.push(`${at} is not an object`);
      return;
    }

    const id = node.id;
    if (!isText(id)) {
      problems.push(`${at}.id is not a non-empty string`);
    } else if (seen.has(id)) {
      problems.push(`${at}.id ${quoted(id)} is used twice`);
    } else {
      seen.add(id);
    }

    if (!isText(node.label)) {
      problems.push(`${at}.label is not a non-empty string`);
    }

    if (!isText(node.icon)) {
      problems.push(`${at}.icon is not a glyph name`);
    }

    // The key the window's visual store draws the entry as (a type's, a connection's, a folder's): the icon stands in for it.
    if (node.visual !== undefined && !isVisualKey(node.visual)) {
      problems.push(`${at}.visual is not a visual key`);
    }

    if (!isCount(node.count)) {
      problems.push(`${at}.count is not a number, null, or { value, approximate: true }`);
    }

    // How a row is dressed (KL5): a badge and a colour the shell can draw. A group is dressed as an entry is.
    for (const problem of dressProblems(node as SidebarNodeV1)) {
      problems.push(`${at}.${problem}`);
    }

    const children = node.children;
    if (children === undefined) {
      // A leaf opens a page (its `id`'s, or the one `page` names, with the parameters it opens with) or a connection (KL5); a group opens nothing, whatever else it names.
      const read = readTarget(node as SidebarNodeV1);
      if ('problem' in read) {
        problems.push(`${at}.${read.problem}`);
      } else if (read.target.kind === 'page' && isText(id)) {
        leaves.push({ ...read.target, id });
      }
    } else {
      checkNodes(children, `${at}.children`, problems, seen, leaves);
    }
  });
}

/** The longest id of a pane: it may be the name of what the pane is of. */
const PANE_ID_LIMIT = 128;

/** What a pane's id cannot hold: a control character, which the window keeps for the keys it makes of an id and of other names, and half of a surrogate pair, which no document can keep. */
const NO_PANE_ID = /[\p{Cc}\p{Cs}]/u;

/** What is wrong with a pane beside its nodes, in sentences that name its member. `taken` has the ids of the panes before it, and takes this one's. */
function checkPane(
  pane: Readonly<Record<string, unknown>>,
  at: string,
  problems: Problems,
  taken: Set<string>,
): void {
  const { id, size } = pane;
  if (!isText(id) || id.length > PANE_ID_LIMIT) {
    problems.push(
      `${at}.id is not a non-empty string of at most ${String(PANE_ID_LIMIT)} characters`,
    );
  } else if (NO_PANE_ID.test(id)) {
    problems.push(`${at}.id ${quoted(id)} has a control character or half a character in it`);
  } else if (id === 'main') {
    problems.push(`${at}.id "main" is the main tree's`);
  } else if (taken.has(id)) {
    problems.push(`${at}.id ${quoted(id)} is used twice`);
  } else {
    taken.add(id);
  }

  if (!isText(pane.title)) {
    problems.push(`${at}.title is not a non-empty string`);
  }

  if (!isText(pane.icon) || !isIconName(pane.icon)) {
    problems.push(`${at}.icon is not a glyph name`);
  }

  if (pane.visual !== undefined && !isVisualKey(pane.visual)) {
    problems.push(`${at}.visual is not a visual key`);
  }

  for (const hook of ['useTree', 'useHeader'] as const) {
    if (pane[hook] !== undefined && !isFunction(pane[hook])) {
      problems.push(`${at}.${hook} is not a function`);
    }
  }

  if (size !== undefined && !(typeof size === 'number' && size >= 25 && size <= 100)) {
    problems.push(`${at}.size is not a number from 25 to 100`);
  }

  if (pane.collapsed !== undefined && pane.collapsed !== true) {
    problems.push(`${at}.collapsed is neither absent nor true`);
  }

  if (pane.nodes === undefined && pane.useTree === undefined) {
    problems.push(`${at} has neither nodes nor useTree`);
  }
}

/** The panes under the sidebar's main tree. The id of a node is one entry of its own tree. */
function checkPanes(panes: unknown, problems: Problems, leaves: Leaf[]): void {
  if (panes === undefined) {
    return;
  }

  if (!Array.isArray(panes)) {
    problems.push('sidebar.panes is not a list');
    return;
  }

  const taken = new Set<string>();
  panes.forEach((pane: unknown, index) => {
    const at = `sidebar.panes[${String(index)}]`;
    if (!isRecord(pane)) {
      problems.push(`${at} is not an object`);
      return;
    }

    checkPane(pane, at, problems, taken);
    if (pane.nodes !== undefined) {
      checkNodes(pane.nodes, `${at}.nodes`, problems, new Set(), leaves);
    }
  });
}

/** A page of one object: a detail page, or a custom page whose definition names one. A route to it needs the object. */
const isObjectPage = (page: unknown): boolean =>
  isRecord(page) &&
  (page.kind === 'detail' || (page.kind === 'custom' && page.definition !== undefined));

/** An object's page in a message. */
const objectPageWord = (page: unknown): string =>
  isRecord(page) && page.kind === 'custom' ? 'a custom page of one object' : 'a detail page';

/** The route parameters that name the object of an object's page: its name and every facet. None when its definition does not say. */
function objectParams(page: unknown): readonly string[] {
  const definition = isRecord(page) ? page.definition : undefined;
  const identity = isRecord(definition) ? definition.identity : undefined;
  return isRecord(identity) && isText(identity.name)
    ? [identity.name, ...(Array.isArray(identity.facets) ? identity.facets.filter(isText) : [])]
    : [];
}

/** Where a leaf stands: in the static skeleton, or in what a hook answered for a page that is read in a connection (`bound`) or in none. */
type Standing = 'static' | 'bound' | 'unbound';

/**
 * What keeps a sidebar leaf from opening the page it names, in the words a plugin's author reads (after "the sidebar entry x"), for the skeleton at admission and for every tree a hook answers alike: the host's list of a type needs the type, and any other page is one of the contribution's.
 * The page of one object needs its object. A leaf that a hook answered names one that is there now, with a parameter for its name and for every facet; the skeleton is written before there is any, so no leaf of it opens such a page. An object is in one connection: the one the leaf names,
 * else the one its tree is read in, so a tree that is read in none has only objects that name theirs.
 */
function leafProblem(
  { id, page, params, connection }: Leaf,
  pages: Readonly<Record<string, unknown>>,
  standing: Standing,
): string | undefined {
  if (connection !== undefined && standing === 'static') {
    return 'names a connection for its page, which only an entry that a hook answers does';
  }

  if (page === SCHEMA_LIST_PAGE) {
    return params.type === undefined ? 'opens the list of no type' : undefined;
  }

  if (!Object.hasOwn(pages, page)) {
    return page === id ? 'opens no page' : `opens no page ${quoted(page)}`;
  }

  const opened = pages[page];
  if (
    connection !== undefined &&
    isRecord(opened) &&
    opened.kind === 'custom' &&
    opened.scope === 'plugin'
  ) {
    return 'names a connection for a page that is read in none';
  }

  if (!isObjectPage(opened)) {
    return undefined;
  }

  const opens = `opens ${objectPageWord(opened)}`;
  const needed = objectParams(opened);
  const missing = needed.filter(
    (name) => !isText(Object.hasOwn(params, name) ? params[name] : undefined),
  );
  if (standing === 'static' || needed.length === 0) {
    return `${opens}, which needs an object`;
  }

  if (missing.length > 0) {
    return `${opens}, which needs an object: its params have no ${missing.map((name) => quoted(name)).join(', ')}`;
  }

  return connection === undefined && standing === 'unbound'
    ? `${opens} and names no connection for it: its tree is read in none`
    : undefined;
}

/** Where a leaf of a hook's answer stands. */
const live = (bound: boolean): Standing => (bound ? 'bound' : 'unbound');

/** What draws a custom page's Body: a function (a component), or the object React makes of one (`memo`, `forwardRef`, `lazy`), which is no function and carries React's own symbol. */
const isComponent = (value: unknown): boolean =>
  isFunction(value) || (isRecord(value) && typeof value.$$typeof === 'symbol');

/** What a page's tile must say: the glyph of its kind, before the heading, and the key of its type's visual when it names one. A detail page and an overview page have the same one. */
function checkTile(
  definition: Readonly<Record<string, unknown>>,
  at: string,
  problems: Problems,
): void {
  const tile = definition.tile;
  if (!isRecord(tile) || !isText(tile.icon)) {
    problems.push(`${at}.tile needs an icon`);
  } else if (
    tile.type !== undefined &&
    !(isVisualKey(tile.type) && tile.type.startsWith('type:'))
  ) {
    problems.push(`${at}.tile.type is not the key of a type (type:<provider>/<type>)`);
  }
}

/** The in-page tabs of a page that has them (a detail page, an overview page): at least one, each with an id and a label, and no id twice. The page draws its strip from them before any data is read. */
function checkTabs(
  definition: Readonly<Record<string, unknown>>,
  at: string,
  problems: Problems,
): void {
  const tabs = definition.tabs;
  if (!Array.isArray(tabs) || tabs.length === 0) {
    problems.push(`${at}.tabs is not a list with a tab in it`);
    return;
  }

  const seen = new Set<string>();
  tabs.forEach((tab: unknown, index) => {
    if (!isRecord(tab) || !isText(tab.id) || !isText(tab.label)) {
      problems.push(`${at}.tabs[${String(index)}] needs an id and a label`);
    } else if (seen.has(tab.id)) {
      problems.push(`${at}.tabs[${String(index)}].id ${quoted(tab.id)} is used twice`);
    } else {
      seen.add(tab.id);
    }
  });
}

/** What names the object of a page: a detail page's definition, and a custom page's that is the page of one object. */
function checkObject(
  definition: Readonly<Record<string, unknown>>,
  at: string,
  problems: Problems,
): void {
  if (!isText(definition.kind)) {
    problems.push(`${at}.kind is not a non-empty string`);
  }

  checkTile(definition, at, problems);

  const identity = definition.identity;
  if (!isRecord(identity) || !isText(identity.name)) {
    problems.push(`${at}.identity needs a name: the route parameter that holds it`);
  } else if (
    identity.facets !== undefined &&
    !(Array.isArray(identity.facets) && identity.facets.every(isText))
  ) {
    problems.push(`${at}.identity.facets is not a list of parameter names`);
  }

  const list = definition.list;
  if (list !== undefined && !(isRecord(list) && isText(list.page) && isText(list.label))) {
    problems.push(`${at}.list needs a page and a label`);
  }
}

/** What a detail page's static definition must say: the words and the identity the host draws its heading, its tab and its strip from, before any data is read. */
function checkDetailDefinition(
  definition: Readonly<Record<string, unknown>>,
  at: string,
  problems: Problems,
): void {
  checkObject(definition, at, problems);

  if (
    definition.tabPoints !== undefined &&
    !(Array.isArray(definition.tabPoints) && definition.tabPoints.every(isExtensionIdSegment))
  ) {
    problems.push(`${at}.tabPoints is not a list of point IDs`);
  }

  checkTabs(definition, at, problems);
}

/** What an overview page's static definition must say: the page's name, its tile and its tabs. It has no identity and no list: it is the page of a scope, and nothing leads back above it. */
function checkOverviewDefinition(
  definition: Readonly<Record<string, unknown>>,
  at: string,
  problems: Problems,
): void {
  if (!isText(definition.title)) {
    problems.push(`${at}.title is not a non-empty string`);
  }

  checkTile(definition, at, problems);
  checkTabs(definition, at, problems);
}

/** What a custom page must say: where it is read, its tab's words and glyph, who scrolls it (optional) and the component that draws it. It has no data hook: the plugin draws the whole page. A `definition` names the one object the page is about. */
function checkCustomPage(
  page: Readonly<Record<string, unknown>>,
  at: string,
  problems: Problems,
): void {
  if (page.scope !== 'plugin' && page.scope !== 'connection') {
    problems.push(
      `${at}.scope is ${quoted(page.scope)}, and a custom page is read in the "plugin" or in a "connection"`,
    );
  }

  if (!isText(page.title)) {
    problems.push(`${at}.title is not a non-empty string`);
  }

  if (!isText(page.icon)) {
    problems.push(`${at}.icon is not a glyph name`);
  }

  if (
    page.layout !== undefined &&
    page.layout !== 'document' &&
    page.layout !== 'pane' &&
    page.layout !== 'frame'
  ) {
    problems.push(`${at}.layout is none of "document", "pane" and "frame"`);
  }

  if (page.subject !== undefined && !isText(page.subject)) {
    problems.push(`${at}.subject is not a non-empty string`);
  }

  const { pageParams } = page;
  if (
    pageParams !== undefined &&
    !(
      Array.isArray(pageParams) &&
      pageParams.length > 0 &&
      pageParams.every((name) => isText(name) && name !== 'connection')
    )
  ) {
    problems.push(`${at}.pageParams is not a list of names of route parameters`);
  }

  if (page.definition !== undefined) {
    if (!isRecord(page.definition)) {
      problems.push(`${at}.definition is not an object`);
    } else {
      checkObject(page.definition, `${at}.definition`, problems);
    }
  }

  if (!isComponent(page.Body)) {
    problems.push(`${at}.Body is not a component`);
  }

  checkPrefetch(page, at, problems);
}

/** The prefetch hook of any kind of page is optional; a member that is there must be a function, or the host would call what is not one. */
function checkPrefetch(
  page: Readonly<Record<string, unknown>>,
  at: string,
  problems: Problems,
): void {
  if (page.usePrefetch !== undefined && !isFunction(page.usePrefetch)) {
    problems.push(`${at}.usePrefetch is not a function`);
  }
}

/** The list of an object's page is a list page of this contribution, or for a custom page a custom page of the same scope too, and nothing else for one that is read in no connection: its crumb and its sidebar entry would lead nowhere otherwise. */
function checkListOf(
  page: unknown,
  pages: Readonly<Record<string, unknown>>,
  at: string,
  problems: Problems,
): void {
  if (
    !isRecord(page) ||
    !(page.kind === 'detail' || page.kind === 'custom') ||
    !isRecord(page.definition) ||
    !isRecord(page.definition.list)
  ) {
    return;
  }

  const target = page.definition.list.page;
  const listed =
    typeof target === 'string' && Object.hasOwn(pages, target) ? pages[target] : undefined;
  const custom =
    page.kind === 'custom' &&
    isRecord(listed) &&
    listed.kind === 'custom' &&
    listed.scope === page.scope &&
    listed.definition === undefined;
  if (
    isText(target) &&
    !custom &&
    !(
      page.scope !== 'plugin' &&
      isRecord(listed) &&
      (listed.kind === 'list' || listed.kind === 'filter-list')
    )
  ) {
    problems.push(
      `${at}.definition.list.page ${quoted(target)} is not a list page of this contribution`,
    );
  }
}

/**
 * The landing is a custom page of scope `plugin`: the page the window opens when the plugin is opened and no connection is named, which is read in none. One sentence says what the key named instead. A page of a kind this version does not know, or of a scope it does not
 * know, has its own problem and is not said again here.
 */
function checkLanding(
  landing: unknown,
  pages: Readonly<Record<string, unknown>>,
  problems: Problems,
): void {
  if (typeof landing !== 'string' || !Object.hasOwn(pages, landing)) {
    problems.push(`landing ${quoted(landing)} is not one of the pages`);
    return;
  }

  const page = pages[landing];
  if (!isRecord(page)) {
    return;
  }

  if (
    page.kind === 'list' ||
    page.kind === 'filter-list' ||
    page.kind === 'detail' ||
    page.kind === 'overview'
  ) {
    problems.push(
      `landing ${quoted(landing)} is ${page.kind === 'overview' ? 'an overview' : `a ${page.kind}`} page: a landing is a custom page of scope "plugin"`,
    );
  } else if (page.kind === 'custom' && page.scope === 'connection') {
    problems.push(
      `landing ${quoted(landing)} is a custom page of scope "connection": a landing is read in no connection, so its scope is "plugin"`,
    );
  }
}

function checkPage(page: unknown, at: string, problems: Problems): void {
  if (!isRecord(page)) {
    problems.push(`${at} is not an object`);
    return;
  }

  if (
    page.kind !== 'list' &&
    page.kind !== 'filter-list' &&
    page.kind !== 'detail' &&
    page.kind !== 'overview' &&
    page.kind !== 'custom'
  ) {
    problems.push(
      `${at}.kind is ${quoted(page.kind)}, and this version draws "list", "filter-list", "detail", "overview" and "custom" pages`,
    );
  }

  if (page.kind === 'custom') {
    checkCustomPage(page, at, problems);
    return;
  }

  if (!isFunction(page.usePage)) {
    problems.push(`${at}.usePage is not a function`);
  }

  checkPrefetch(page, at, problems);

  const definition = page.definition;
  if (!isRecord(definition)) {
    problems.push(`${at}.definition is not an object`);
    return;
  }

  if (page.kind === 'detail') {
    const type = page.resourceType;
    if (!(
      typeof type === 'string' &&
      type.length <= TYPE_KEY_LIMIT &&
      TYPE_KEY.test(type) &&
      !DOT_PART.test(type)
    )) {
      problems.push(
        `${at}.resourceType is not the key of the type the page shows (type:<provider>/<type>, at most ${String(TYPE_KEY_LIMIT)} bytes of UTF-8): a detail page names one`,
      );
    }

    checkDetailDefinition(definition, `${at}.definition`, problems);
    return;
  }

  if (page.kind === 'overview') {
    checkOverviewDefinition(definition, `${at}.definition`, problems);
    return;
  }

  const nouns = definition.nouns;
  if (!isText(definition.title)) {
    problems.push(`${at}.definition.title is not a non-empty string`);
  }

  if (!isRecord(nouns) || !isText(nouns.one) || !isText(nouns.other)) {
    problems.push(`${at}.definition.nouns needs "one" and "other"`);
  }

  if (!Array.isArray(definition.columns) || definition.columns.length === 0) {
    problems.push(`${at}.definition.columns is not a list with a column in it`);
  }

  if (definition.lines !== 1 && definition.lines !== 2) {
    problems.push(`${at}.definition.lines is not 1 or 2`);
  }

  if (!isFunction(definition.getRowKey) || !isFunction(definition.searchText)) {
    problems.push(`${at}.definition needs getRowKey and searchText functions`);
  }

  if (page.kind === 'filter-list' && !isListFilterCatalog(definition.filters)) {
    problems.push(`${at}.definition.filters is not a valid list filter catalog`);
  }

  for (const member of ['rowMenu', 'rowOutlet', 'rowDetail', 'rowLabel'] as const) {
    if (definition[member] !== undefined && !isFunction(definition[member])) {
      problems.push(`${at}.definition.${member} is not a function`);
    }
  }
}

/** A plugin brings at most two tools of its own to the panel (ch16 S114: a plugin-specific tool needs the owner's approval and stays under this limit). */
const MAX_PLUGIN_TOOLS = 2;

/** What a tool of the plugin's own must say: its words, its glyph, its body, and optionally a place, a card and a way to start a session. */
function checkPanelTool(tool: unknown, at: string, problems: Problems): void {
  if (!isRecord(tool)) {
    problems.push(`${at} is not an object`);
    return;
  }

  if (!isText(tool.label)) {
    problems.push(`${at}.label is not a non-empty string`);
  }

  if (!isText(tool.icon)) {
    problems.push(`${at}.icon is not a glyph name`);
  }

  if (
    tool.order !== undefined &&
    !(typeof tool.order === 'number' && Number.isFinite(tool.order))
  ) {
    problems.push(`${at}.order is not a finite number`);
  }

  if (!isFunction(tool.Body)) {
    problems.push(`${at}.Body is not a function`);
  }

  if (tool.card !== undefined && !isFunction(tool.card)) {
    problems.push(`${at}.card is not a function`);
  }

  const fresh = tool.newSession;
  if (fresh !== undefined && !(isRecord(fresh) && isText(fresh.label) && isFunction(fresh.open))) {
    problems.push(`${at}.newSession needs a label and an open function`);
  }
}

/** What a plugin brings to the bottom panel: the shape the host draws it from. Absent is fine: most plugins bring nothing. */
function checkPanel(panel: unknown, problems: Problems): void {
  if (panel === undefined) {
    return;
  }

  if (!isRecord(panel)) {
    problems.push('panel is not an object');
    return;
  }

  const { tools, sessions } = panel;
  if (tools !== undefined) {
    if (!isRecord(tools)) {
      problems.push('panel.tools is not an object');
    } else {
      const ids = Object.keys(tools);
      if (ids.length > MAX_PLUGIN_TOOLS) {
        problems.push(
          `panel.tools has ${String(ids.length)} tools: a plugin brings at most ${String(MAX_PLUGIN_TOOLS)}`,
        );
      }

      for (const id of ids) {
        if (id.trim() === '' || id.includes(':')) {
          // The host makes the id the panel knows a tool by from the plugin's id and this one, joined with a colon.
          problems.push(`panel.tools.${shownId(id)} is not a tool id: no colon, not empty`);
          continue;
        }

        checkPanelTool(tools[id], `panel.tools.${shownId(id)}`, problems);
      }
    }
  }

  if (sessions !== undefined) {
    if (!isRecord(sessions)) {
      problems.push('panel.sessions is not an object');
    } else {
      for (const [id, kind] of Object.entries(sessions)) {
        if (!isRecord(kind)) {
          problems.push(`panel.sessions.${shownId(id)} is not an object`);
        } else {
          if (kind.card !== undefined && !isFunction(kind.card)) {
            problems.push(`panel.sessions.${shownId(id)}.card is not a function`);
          }

          if (
            kind.useMenuOutlet !== undefined &&
            (id !== 'terminal' || !isFunction(kind.useMenuOutlet))
          ) {
            problems.push(
              `panel.sessions.${shownId(id)}.useMenuOutlet must be a terminal session hook`,
            );
          }
        }
      }
    }
  }
}

/** An id the host makes another id from, with the plugin's before it and a colon between (a tool's, a provider's, a command's): not empty, no colon, and bounded. */
const isLocalId = (id: string, size: number): boolean =>
  id.trim() !== '' && !id.includes(':') && id.length <= size;

/** One provider of the palette's: how it answers, the heading of its section, and the optional filter and scope test. What it answers is read by `paletteRows.ts` while the palette runs. */
function checkPaletteProvider(provider: unknown, at: string, problems: Problems): void {
  if (!isRecord(provider)) {
    problems.push(`${at} is not an object`);
    return;
  }

  const { kind, section, filter, supports } = provider;
  if (kind !== 'match' && kind !== 'search') {
    problems.push(
      `${at}.kind is ${quoted(kind)}, and this version draws "match" and "search" providers`,
    );
    return;
  }

  if (
    typeof section !== 'string' ||
    section.trim() === '' ||
    section.length > PALETTE_LIMITS.section
  ) {
    problems.push(
      `${at}.section is not a non-empty string of at most ${String(PALETTE_LIMITS.section)} characters`,
    );
  }

  if (filter !== undefined && filter !== 'goto' && filter !== 'commands') {
    problems.push(`${at}.filter is neither "goto" nor "commands"`);
  }

  if (supports !== undefined && !isFunction(supports)) {
    problems.push(`${at}.supports is not a function`);
  }

  const answers = kind === 'match' ? 'match' : 'search';
  const other = kind === 'match' ? 'search' : 'match';
  if (isFunction(provider[other])) {
    problems.push(`${at} has both match and search: a provider answers one way`);
  }

  if (!isFunction(provider[answers])) {
    problems.push(`${at}.${answers} is not a function`);
  }
}

/** What a plugin brings to the command palette: the shape the host registers its providers and runs its commands from. Absent is fine: most plugins bring nothing. */
function checkPalette(palette: unknown, problems: Problems): void {
  if (palette === undefined) {
    return;
  }

  if (!isRecord(palette)) {
    problems.push('palette is not an object');
    return;
  }

  const { providers, commands, resourceTarget } = palette;
  if (resourceTarget !== undefined && !isFunction(resourceTarget)) {
    problems.push('palette.resourceTarget is not a function');
  }

  if (providers !== undefined) {
    if (!isRecord(providers)) {
      problems.push('palette.providers is not an object');
    } else {
      const ids = Object.keys(providers);
      if (ids.length > PALETTE_LIMITS.providers) {
        problems.push(
          `palette.providers has ${String(ids.length)} providers: a plugin brings at most ${String(PALETTE_LIMITS.providers)}`,
        );
      }

      for (const id of ids) {
        if (!isLocalId(id, PALETTE_LIMITS.providerId)) {
          // The host makes the id the palette knows a provider by from the plugin's id and this one, joined with a colon.
          problems.push(
            `palette.providers.${shownId(id)} is not a provider id: no colon, not empty, at most ${String(PALETTE_LIMITS.providerId)} characters`,
          );
          continue;
        }

        checkPaletteProvider(providers[id], `palette.providers.${shownId(id)}`, problems);
      }
    }
  }

  if (commands !== undefined) {
    if (!isRecord(commands)) {
      problems.push('palette.commands is not an object');
    } else {
      for (const [id, command] of Object.entries(commands)) {
        if (!isLocalId(id, PALETTE_LIMITS.commandId)) {
          problems.push(
            `palette.commands.${shownId(id)} is not a command id: no colon, not empty, at most ${String(PALETTE_LIMITS.commandId)} characters`,
          );
        } else if (!isRecord(command)) {
          problems.push(`palette.commands.${shownId(id)} is not an object`);
        } else if (!isFunction(command.run)) {
          problems.push(`palette.commands.${shownId(id)}.run is not a function`);
        }
      }
    }
  }
}

/** A plugin brings at most two scope dimensions (SC1): each is a face of the scope lane, which has two at most (ch16 S10). */
const MAX_SCOPES = 2;

/**
 * What the texts of a scope dimension may hold, in characters (SC1). The words that the face says are bounded by the face: it holds 24 characters (`ShellScopeFace.text`), the word for every value is the face's text whole, and the word for several follows a
 * count of up to three digits and a space. The name is what the host keeps a choice by and saves it under (at most 512 characters there), and the others are drawn in the control's picker.
 */
export const SCOPE_LIMITS = Object.freeze({
  name: 64,
  label: 40,
  icon: 64,
  all: 24,
  other: 20,
  search: 40,
  empty: 40,
});

/** The dimensions of the contribution's `scopes` that a custom page follows, by name. The lane has room for two faces, and the first is the connection, so a page that needs more is told so rather than drawn without one. */
function checkDimensions(page: unknown, scopes: unknown, at: string, problems: Problems): void {
  if (!isRecord(page) || page.kind !== 'custom' || page.dimensions === undefined) {
    return;
  }

  if (page.scope !== 'connection') {
    problems.push(`${at}.dimensions names the scope of a page of scope "connection"`);
    return;
  }

  if (!Array.isArray(page.dimensions)) {
    problems.push(`${at}.dimensions is not a list`);
    return;
  }

  const names: readonly unknown[] = page.dimensions;
  if (names.length > 1) {
    problems.push(
      `${at}.dimensions has ${String(names.length)} names: the scope lane has room for 1 beside the connection`,
    );
    return;
  }

  const declared: readonly unknown[] = Array.isArray(scopes) ? scopes : [];
  if (
    names.length === 1 &&
    !declared.some((scope) => isRecord(scope) && scope.dimension === names[0])
  ) {
    problems.push(`${at}.dimensions names ${quoted(names[0])}, which is not a dimension of scopes`);
  }
}

/** A text of a dimension: not empty, and at most `size` characters. */
const isBounded = (value: unknown, size: number): value is string =>
  isText(value) && value.length <= size;

/**
 * What a plugin brings as the dimensions a person narrows a connection by (SC1): the shape the host draws the control, writes its text and keeps the choice from. Absent is fine: most plugins narrow by nothing. A dimension's name is its identity (a choice is kept
 * for it by name), so a name that is used twice is refused. Only the first `MAX_SCOPES` entries are read: a list longer than that is refused whatever it holds.
 */
function checkScopes(scopes: unknown, problems: Problems): void {
  if (scopes === undefined) {
    return;
  }

  if (!Array.isArray(scopes)) {
    problems.push('scopes is not a list');
    return;
  }

  if (scopes.length > MAX_SCOPES) {
    problems.push(
      `scopes has ${String(scopes.length)} dimensions: a plugin brings at most ${String(MAX_SCOPES)}`,
    );
  }

  const named = new Set<string>();
  // Read by place: `forEach` skips a hole, so a list with an entry missing would be admitted with that entry unread (a plugin's bundle is data a module wrote: it can have holes). Only the first `MAX_SCOPES` places are looked at, so a list of a billion holes is not walked.
  const list: readonly unknown[] = scopes;
  Array.from({ length: Math.min(list.length, MAX_SCOPES) }, (_, place) => list[place]).forEach(
    (dimension, index) => {
      const at = `scopes[${String(index)}]`;
      if (!isRecord(dimension)) {
        problems.push(`${at} is not an object`);
        return;
      }

      const name = dimension.dimension;
      if (!isBounded(name, SCOPE_LIMITS.name)) {
        problems.push(
          `${at}.dimension is not a non-empty string of at most ${String(SCOPE_LIMITS.name)} characters`,
        );
      } else if (named.has(name)) {
        problems.push(`${at}.dimension ${quoted(name)} is used twice`);
      } else {
        named.add(name);
      }

      if (!isBounded(dimension.label, SCOPE_LIMITS.label)) {
        problems.push(
          `${at}.label is not a non-empty string of at most ${String(SCOPE_LIMITS.label)} characters`,
        );
      }

      if (!isBounded(dimension.icon, SCOPE_LIMITS.icon)) {
        problems.push(
          `${at}.icon is not a glyph name of at most ${String(SCOPE_LIMITS.icon)} characters`,
        );
      } else if (!isIconName(dimension.icon)) {
        // The kit draws its own glyphs and throws for a name it does not have, where nothing catches it between the lane and the window's root.
        problems.push(`${at}.icon ${quoted(dimension.icon)} is not a glyph the kit has`);
      }

      const { words } = dimension;
      if (!isRecord(words)) {
        problems.push(`${at}.words is not an object`);
      } else {
        for (const word of ['all', 'other', 'search', 'empty'] as const) {
          if (!isBounded(words[word], SCOPE_LIMITS[word])) {
            problems.push(
              `${at}.words.${word} is not a non-empty string of at most ${String(SCOPE_LIMITS[word])} characters`,
            );
          }
        }
      }

      if (
        dimension.select !== undefined &&
        dimension.select !== 'one' &&
        dimension.select !== 'many'
      ) {
        problems.push(`${at}.select is neither "one" nor "many"`);
      }
    },
  );
}

const MAX_STATUS_REFINEMENTS = 64;

function checkStatusRefinements(
  value: unknown,
  pluginId: string | undefined,
  problems: Problems,
): void {
  if (value === undefined) {
    return;
  }

  if (!Array.isArray(value) || value.length > MAX_STATUS_REFINEMENTS) {
    problems.push(
      `statusRefinements must be a list of at most ${String(MAX_STATUS_REFINEMENTS)} refinements`,
    );
    return;
  }

  const ids = new Set<string>();
  for (let index = 0; index < value.length && problems.length < MAX_PROBLEMS; index += 1) {
    const at = `statusRefinements[${String(index)}]`;
    const refinement: unknown = value[index];
    if (!isStatusRefinement(refinement)) {
      problems.push(
        `${at} needs lowercase owner and id segments, a built-in status role, and only 6- or 8-digit hex defaults`,
      );
    } else if (pluginId === undefined) {
      problems.push(`${at}.owner cannot be verified without the installed plugin ID`);
    } else if (refinement.owner !== pluginId) {
      problems.push(`${at}.owner must match the installed plugin ID ${quoted(pluginId)}`);
    } else if (ids.has(refinement.id)) {
      problems.push(`${at}.id ${quoted(refinement.id)} is used twice`);
    } else {
      ids.add(refinement.id);
    }
  }
}

function checkContribution(
  value: Readonly<Record<string, unknown>>,
  pluginId: string | undefined,
  problems: Problems,
): void {
  const plugin = value.plugin;
  if (!isRecord(plugin) || !isText(plugin.name)) {
    problems.push('plugin.name is not a non-empty string');
  } else if (
    plugin.accent !== undefined &&
    !(typeof plugin.accent === 'string' && Object.hasOwn(ACCENTS, plugin.accent))
  ) {
    problems.push(
      `plugin.accent ${quoted(typeof plugin.accent === 'string' ? plugin.accent : typeof plugin.accent)} is not one of the shell's colours`,
    );
  }

  const rail = value.rail;
  if (rail !== undefined && rail !== true) {
    if (!isRecord(rail)) {
      problems.push('rail is neither absent, true, nor an entry');
    } else {
      if (!isText(rail.icon)) {
        problems.push('rail.icon is not a glyph name');
      }

      if (rail.label !== undefined && !isText(rail.label)) {
        problems.push('rail.label is not a non-empty string');
      }

      if (
        rail.order !== undefined &&
        !(typeof rail.order === 'number' && Number.isFinite(rail.order))
      ) {
        problems.push('rail.order is not a finite number');
      }
    }
  }

  checkPanel(value.panel, problems);
  checkPalette(value.palette, problems);
  checkScopes(value.scopes, problems);
  checkStatusRefinements(value.statusRefinements, pluginId, problems);

  const leaves: Leaf[] = [];
  const sidebar = value.sidebar;
  if (!isRecord(sidebar)) {
    problems.push('sidebar is not an object');
  } else {
    if (!isText(sidebar.label) || !isText(sidebar.title)) {
      problems.push('sidebar needs a label and a title');
    }

    if (sidebar.useNodes !== undefined && !isFunction(sidebar.useNodes)) {
      problems.push('sidebar.useNodes is not a function');
    }

    if (sidebar.usePanes !== undefined && !isFunction(sidebar.usePanes)) {
      problems.push('sidebar.usePanes is not a function');
    }

    if (sidebar.useOutletContext !== undefined && !isFunction(sidebar.useOutletContext)) {
      problems.push('sidebar.useOutletContext is not a function');
    }

    if (sidebar.outlet !== undefined && !isExtensionIdSegment(sidebar.outlet)) {
      problems.push('sidebar.outlet is not a local extension point ID');
    }

    // What the sidebar is called on a page that is read in no connection (KL7): each member that is given is a name, and one that is left out is the sidebar's own.
    const scoped = sidebar.pluginScope;
    if (scoped !== undefined && !isRecord(scoped)) {
      problems.push('sidebar.pluginScope is not an object');
    } else if (scoped !== undefined) {
      for (const member of ['label', 'title'] as const) {
        if (scoped[member] !== undefined && !isText(scoped[member])) {
          problems.push(`sidebar.pluginScope.${member} is not a non-empty string`);
        }
      }
    }

    checkNodes(sidebar.nodes, 'sidebar.nodes', problems, new Set(), leaves);
    checkPanes(sidebar.panes, problems, leaves);
  }

  const pages = value.pages;
  if (!isRecord(pages) || Object.keys(pages).length === 0) {
    problems.push('pages is not an object with a page in it');
  } else {
    for (const [id, page] of Object.entries(pages)) {
      const at = `pages.${shownId(id)}`;
      checkPage(page, at, problems);
      checkListOf(page, pages, at, problems);
      checkDimensions(page, value.scopes, at, problems);
      if (id === '$home') {
        // The sentinel the host's route completion reads as "the plugin's home page" (`HOME_PAGE`): a page with this id could not be reached.
        problems.push('pages.$home is reserved for the home page of the plugin');
      } else if (!(id.length <= PAGE_ID_LIMIT && PAGE_ID.test(id))) {
        problems.push(
          `${at} is not a page id: ASCII letters and digits, in parts joined by one of ".", "_", "-" or "/", at most ${String(PAGE_ID_LIMIT)} characters`,
        );
      } else if (id.toLowerCase().startsWith(HOST_PAGE_PREFIX)) {
        problems.push(
          `${at} is reserved: page ids that begin "${HOST_PAGE_PREFIX}" are the host's`,
        );
      }
    }

    for (const leaf of leaves) {
      const problem = leafProblem(leaf, pages, 'static');
      if (problem !== undefined) {
        problems.push(`the sidebar entry ${quoted(leaf.id)} ${problem}`);
      }
    }

    if (typeof value.home !== 'string' || !Object.hasOwn(pages, value.home)) {
      problems.push(`home ${quoted(value.home)} is not one of the pages`);
    } else if (isObjectPage(pages[value.home])) {
      problems.push(
        `home ${quoted(value.home)} is ${objectPageWord(pages[value.home])}, which needs an object: the window could not open it`,
      );
    }

    if (value.landing !== undefined) {
      checkLanding(value.landing, pages, problems);
    }
  }
}

export type Admission =
  | { readonly ok: true; readonly contribution: ContributionV1 }
  | { readonly ok: false; readonly problems: readonly string[] };

/** The contribution a bundle's exports hold, if they hold one this version understands. Only bundles with no status refinements can be checked without the installed plugin ID. */
export function admit(exports: unknown, pluginId?: string): Admission {
  if (!isRecord(exports) || !(CONTRIBUTION_EXPORT_V1 in exports)) {
    return { ok: false, problems: [`the bundle exports no ${CONTRIBUTION_EXPORT_V1}`] };
  }

  const raw = exports[CONTRIBUTION_EXPORT_V1];
  if (!isRecord(raw)) {
    return { ok: false, problems: [`${CONTRIBUTION_EXPORT_V1} is not an object`] };
  }

  const problems: Problems = [];
  const value = routedCopy(raw, problems);
  checkContribution(value, pluginId, problems);
  // Every check above is what makes `value` a ContributionV1: the cast is the one place the host takes the bundle's word for a type, after reading it.
  return problems.length === 0
    ? { ok: true, contribution: value as unknown as ContributionV1 }
    : { ok: false, problems: problems.slice(0, MAX_PROBLEMS) };
}

/** The most that is read of what a hook answers, whatever it is: a tree that holds itself, or one part many times, would not end. The window draws less of a pane's (`TreeLimits`). */
const MOST = { nodes: 50_000, levels: 32, panes: 256, actions: 64 } as const;

/** A node as it was read: undefined for one that is left out. `size` is how many nodes are in it and it, `height` how many levels, `pass` the reading it was last looked at in. */
type ReadNode = {
  readonly node: SidebarNodeV1 | undefined;
  readonly size: number;
  readonly height: number;
  readonly problems: readonly string[];
  pass: number;
};

/** The most sentences one tree is said to its author. */
const MAX_SAID = 64;

/**
 * The copy that was made of each object a hook gave. An object that is there again is looked at again, since a plugin may have changed it in place, and is the same copy for as long as it says the same: the shell draws its row no second time. In one reading an object is
 * looked at once, however often it is there.
 */
const nodesRead = new WeakMap<object, ReadNode>();
/** The lists that are copies already. */
const listsRead = new WeakSet<object>();
const NO_PROBLEMS: readonly string[] = Object.freeze([]);
let pass = 0;

type Raw = Readonly<Record<string, unknown>>;

/** Whether two plain objects, or two lists, hold the same values. */
function sameMembers(a: object, b: object): boolean {
  const names = Object.keys(a);
  return (
    names.length === Object.keys(b).length &&
    names.every((name) => Object.hasOwn(b, name) && Object.is((a as Raw)[name], (b as Raw)[name]))
  );
}

/** The member of the copy there was, while the new one says the same. */
function kept<Value>(was: unknown, now: Value): Value {
  return now === was ||
    (typeof now === 'object' &&
      now !== null &&
      typeof was === 'object' &&
      was !== null &&
      sameMembers(now, was))
    ? (was as Value)
    : now;
}

/** The keywords of a node as plain data. The palette judges them word by word, and one that is wrong costs the node itself nothing: what is no word, or no list, is null. */
function wordsOf(given: Raw): ReadonlyArray<string | null> | null | undefined {
  try {
    const { keywords } = given;
    return keywords === undefined
      ? undefined
      : Array.isArray(keywords)
        ? keywords.slice(0, 64).map((word: unknown) => (typeof word === 'string' ? word : null))
        : null;
  } catch {
    return null;
  }
}

/** The count of a node as plain data: null, the slot with no number, for what is none. */
function countOf(count: unknown): unknown {
  return count === undefined || typeof count === 'number'
    ? count
    : isRecord(count) && isCount(count)
      ? { value: count.value, approximate: true }
      : null;
}

/** What stands for the connection a node is, as plain data: its key in the visual store and its name, or neither. */
function identityOf(identity: unknown): Draft | undefined {
  if (!isRecord(identity)) {
    return undefined;
  }

  const { visual, name } = identity;
  return isVisualKey(visual) && typeof name === 'string' ? { visual, name } : undefined;
}

/** The members of a copy that are there, in the contract's own order: `undefined` is no member. */
type Draft = Record<string, unknown>;

/** Whether an entry says what its copy says, member by member: nothing is made to find out, since most entries of most answers are the same. One that is dressed with what cannot be drawn never does, and is copied again. */
function isSame(given: Raw, was: Raw): boolean {
  return (
    given.label === was.label &&
    given.id === was.id &&
    given.count === was.count &&
    given.icon === was.icon &&
    given.page === was.page &&
    given.connection === was.connection &&
    given.visual === was.visual &&
    given.tone === was.tone &&
    given.expanded === was.expanded &&
    given.connected === was.connected &&
    (given.identity === was.identity ||
      (isRecord(given.identity) &&
        isRecord(was.identity) &&
        sameMembers(given.identity, was.identity))) &&
    given.status === undefined &&
    was.status === undefined &&
    given.keywords === undefined &&
    was.keywords === undefined &&
    given.children === undefined &&
    was.children === undefined &&
    (given.params === was.params ||
      (isRecord(given.params) && isRecord(was.params) && sameMembers(given.params, was.params)))
  );
}

/** The copy of one node, of the contract's own members and no other: the one there was while nothing changed. Or what is wrong with one of them. */
function plainNode(given: Raw, was: Raw | undefined): ReadNode {
  const { id, label, icon, page, params, connection, children, status, tone, visual } = given;
  if (
    typeof id !== 'string' ||
    typeof label !== 'string' ||
    (id !== was?.id && !isText(id)) ||
    (label !== was?.label && !isText(label))
  ) {
    return leftOut(
      `the sidebar entry ${quoted(id)}: ${isText(id) ? 'label' : 'id'} is not a non-empty string`,
    );
  }

  if (icon !== undefined && icon !== was?.icon && !isText(icon)) {
    return leftOut(`the sidebar entry ${quoted(id)}: icon is not a glyph name`);
  }

  if (children !== undefined && !Array.isArray(children)) {
    return leftOut(`the sidebar entry ${quoted(id)}: children is not a list`);
  }

  const copy: Draft = { id, label, icon };
  const put = (name: string, value: unknown) => {
    if (value !== undefined) {
      copy[name] = kept(was?.[name], value);
    }
  };

  put('visual', visual === was?.visual || isVisualKey(visual) ? visual : undefined);
  put('identity', identityOf(given.identity));
  put('connected', given.connected === true ? true : undefined);
  put('count', countOf(given.count));
  put('tone', tone === was?.tone || validTone(tone) ? tone : undefined);
  put('status', status !== undefined && validStatus(status) ? { ...status } : undefined);
  put('expanded', given.expanded === true ? true : undefined);
  put('keywords', wordsOf(given));
  let size = 1;
  let height = 1;
  let problems = NO_PROBLEMS;
  if (children === undefined) {
    put('page', page);
    put('params', isRecord(params) ? { ...params } : params);
    put('connection', connection);
    if (
      was === undefined ||
      page !== was.page ||
      copy.params !== was.params ||
      connection !== was.connection
    ) {
      const target = readTarget(copy as unknown as SidebarNodeV1);
      if ('problem' in target) {
        return leftOut(`the sidebar entry ${quoted(id)}: ${target.problem}`);
      }
    }
  } else {
    const inside = readSiblings(children, MOST.nodes - 1);
    if (inside.height >= MOST.levels) {
      return leftOut(
        `the sidebar entry ${quoted(id)} has more than ${String(MOST.levels)} levels in it`,
      );
    }

    put('children', inside.nodes);
    ({ problems } = inside);
    size += inside.size;
    height += inside.height;
  }

  return {
    node: (was !== undefined && sameMembers(copy, was) ? was : copy) as unknown as SidebarNodeV1,
    size,
    height,
    problems,
    pass,
  };
}

function leftOut(problem: string): ReadNode {
  return { node: undefined, size: 1, height: 1, problems: [problem], pass };
}

function readNode(given: unknown): ReadNode {
  if (!isRecord(given)) {
    return leftOut('a sidebar entry is not an object');
  }

  const last = nodesRead.get(given);
  if (last?.pass === pass) {
    return last;
  }

  try {
    if (last?.node !== undefined && isSame(given, last.node)) {
      last.pass = pass;
      return last;
    }
  } catch {
    // It is read below, where it is said.
  }

  // An entry that holds itself is met again while it is read.
  nodesRead.set(given, leftOut('a sidebar entry holds itself'));
  let read: ReadNode;
  try {
    read = plainNode(given, last?.node as Raw | undefined);
  } catch {
    read = leftOut('a sidebar entry could not be read');
  }

  nodesRead.set(given, read);
  return read;
}

/** The nodes of one list, in as many as `most` nodes in all. */
function readSiblings(
  given: readonly unknown[],
  most: number,
): {
  readonly nodes: readonly SidebarNodeV1[];
  readonly size: number;
  readonly height: number;
  readonly problems: readonly string[];
} {
  const nodes: SidebarNodeV1[] = [];
  let problems: Set<string> | undefined;
  let size = 0;
  let height = 0;
  for (const one of given) {
    const read = readNode(one);
    if (size + read.size > most) {
      problems = (problems ?? new Set()).add(
        `the tree has more than ${String(MOST.nodes)} nodes: the rest is left out`,
      );
      if (size >= most) {
        break;
      }

      continue;
    }

    size += read.size;
    height = Math.max(height, read.height);
    if (read.problems.length > 0) {
      problems = new Set([...(problems ?? []), ...read.problems].slice(0, MAX_SAID));
    }

    if (read.node !== undefined) {
      nodes.push(read.node);
    }
  }

  return { nodes, size, height, problems: problems === undefined ? NO_PROBLEMS : [...problems] };
}

/**
 * What a hook answered for a tree, as nodes that are safe to walk, to keep and to draw: every member read here, once, and copied. It is the one gate for the main tree and for a pane's, before anything of the window's own reads a node, since the shell draws
 * them outside every boundary of the plugin. A node that is no node, or that has a member that is not what the contract says, is left out and in `problems`, a sentence for its author; how it is dressed costs it that alone. Never throws, and ends for any answer. `undefined`: no list.
 */
export function readNodes(
  answer: unknown,
): { readonly nodes: readonly SidebarNodeV1[]; readonly problems: readonly string[] } | undefined {
  try {
    if (!Array.isArray(answer)) {
      return undefined;
    }

    if (listsRead.has(answer)) {
      return { nodes: answer as readonly SidebarNodeV1[], problems: NO_PROBLEMS };
    }

    pass += 1;
    const read = readSiblings(answer, MOST.nodes);
    listsRead.add(read.nodes);
    return read;
  } catch {
    return undefined;
  }
}

/**
 * The nodes a hook answered that open something of this contribution, as the shell may draw them: a dynamic entry that opens nothing would be a stub, and the page of an object opens nothing without parameters that name one. A leaf opens a page of the contribution (its `id`'s or
 * the one `page` names, with its `params`) or one of the plugin's connections (KL5); one that is not a valid way of saying so is left out (`sidebarTargets.ts`: a leaf opens one thing), and what a row is dressed with that the shell cannot draw (a `status` or a
 * `tone` that is not valid) is taken off it and costs the row nothing else. A group that is left with nothing to open is left out. `bound` says whether the tree is read in a connection: where it is not, an object is one of the connection its leaf names.
 */
export function openable(
  nodes: readonly SidebarNodeV1[],
  pages: Readonly<Record<string, unknown>>,
  bound = true,
): readonly SidebarNodeV1[] {
  const keep = (node: SidebarNodeV1): SidebarNodeV1 | undefined => {
    if (node.children === undefined) {
      const read = readTarget(node);
      if (!('target' in read)) {
        return undefined;
      }

      const { target } = read;
      if (target.kind === 'page') {
        if (leafProblem({ ...target, id: node.id }, pages, live(bound)) !== undefined) {
          return undefined;
        }

        // Parameters that name nothing (an empty one) are the same place without them: the leaf is kept as the place it opens.
        return dressed(
          node.params !== undefined && node.params !== target.params
            ? { ...node, params: target.params }
            : node,
        );
      }

      return dressed(node);
    }

    const children = node.children
      .map(keep)
      .filter((child): child is SidebarNodeV1 => child !== undefined);
    return children.length === 0 ? undefined : dressed({ ...node, children });
  };

  return (readNodes(nodes)?.nodes ?? [])
    .map(keep)
    .filter((node): node is SidebarNodeV1 => node !== undefined);
}

/** What is wrong with the entries `openable` leaves out of a hook's answer, a sentence for each, for the plugin's author. */
export function liveProblems(
  nodes: readonly SidebarNodeV1[],
  pages: Readonly<Record<string, unknown>>,
  bound = true,
): readonly string[] {
  const given = readNodes(nodes);
  if (given === undefined) {
    return ['the tree is no list of entries'];
  }

  const idle = (node: SidebarNodeV1): readonly string[] => {
    if (node.children !== undefined) {
      return node.children.flatMap(idle);
    }

    const read = readTarget(node);
    const problem =
      'target' in read && read.target.kind === 'page'
        ? leafProblem({ ...read.target, id: node.id }, pages, live(bound))
        : undefined;
    return problem === undefined ? [] : [`the sidebar entry ${quoted(node.id)} ${problem}`];
  };

  return [...given.problems, ...given.nodes.flatMap(idle)];
}

/** The skeleton of a tree on a page that is read in no connection: the entries that need none, for there is none to open the others in. */
export function unconnected(
  nodes: readonly SidebarNodeV1[],
  pages: Readonly<Record<string, unknown>>,
): readonly SidebarNodeV1[] {
  return nodes.flatMap((node) => {
    if (node.children !== undefined) {
      const children = unconnected(node.children, pages);
      return children.length === 0 ? [] : [{ ...node, children }];
    }

    const read = readTarget(node);
    const page =
      'target' in read && read.target.kind === 'page' ? pages[read.target.page] : undefined;
    return ('target' in read && read.target.kind === 'connection') ||
      (isRecord(page) && page.kind === 'custom' && page.scope === 'plugin')
      ? [node]
      : [];
  });
}

/** What a sidebar's `usePanes` answered, as the window may draw it: the panes that are well formed and whose id none of `taken` has, and a sentence for each of the others, for the plugin's author. `undefined`: not known yet. */
export function readPanes(
  answer: unknown,
  taken: readonly string[],
): { readonly panes: readonly SidebarPaneV1[]; readonly problems: readonly string[] } | undefined {
  if (answer === undefined) {
    return undefined;
  }

  if (!Array.isArray(answer)) {
    return { panes: [], problems: ['usePanes answered what is no list'] };
  }

  const ids = new Set(taken);
  const problems: string[] =
    answer.length > MOST.panes
      ? [
          `usePanes answered ${String(answer.length)} panes: the first ${String(MOST.panes)} are read`,
        ]
      : [];
  const panes = answer
    .slice(0, MOST.panes)
    .flatMap((given: unknown, index): readonly SidebarPaneV1[] => {
      const at = `usePanes()[${String(index)}]`;
      if (!isRecord(given)) {
        problems.push(`${at} is not an object`);
        return [];
      }

      // Each pane is read by itself, once, and only for the contract's members: what is wrong with one costs the others nothing.
      try {
        const { id, title, icon, visual, nodes, useTree, useHeader, size, collapsed } = given;
        const read = nodes === undefined ? undefined : readNodes(nodes);
        const pane = Object.fromEntries(
          Object.entries({
            id,
            title,
            icon,
            visual,
            nodes: nodes === undefined ? undefined : (read?.nodes ?? null),
            useTree,
            useHeader,
            size,
            collapsed,
          }).filter(([, value]) => value !== undefined),
        );
        const wrong: Problems = (read?.problems ?? []).map((problem) => `${at}.nodes: ${problem}`);
        const mine = new Set(ids);
        checkPane(pane, at, wrong, mine);
        if (pane.nodes !== undefined) {
          checkNodes(pane.nodes, `${at}.nodes`, wrong, new Set(), []);
        }

        problems.push(...wrong);
        if (wrong.length > 0) {
          return [];
        }

        ids.add(id as string);
        return [pane as unknown as SidebarPaneV1];
      } catch {
        problems.push(`${at} could not be read`);
        return [];
      }
    });
  return { panes, problems };
}

/** How much of one tree the host draws. */
export type TreeLimits = { readonly nodes: number; readonly levels: number };

/** A tree with each id once (a press names an entry by its id, so the first that has one keeps it) and within the limits, from the top. A group that is left with nothing goes. `left` counts the nodes that are past a limit. */
function drawable(
  nodes: readonly SidebarNodeV1[],
  limits: TreeLimits,
): {
  readonly nodes: readonly SidebarNodeV1[];
  readonly left: number;
  readonly repeated: readonly string[];
} {
  const seen = new Set<string>();
  const repeated: string[] = [];
  let left = 0;
  const keep = (siblings: readonly SidebarNodeV1[], level: number): readonly SidebarNodeV1[] =>
    siblings.flatMap((node) => {
      if (seen.has(node.id)) {
        repeated.push(node.id);
        return [];
      }

      if (level > limits.levels || seen.size >= limits.nodes) {
        left += 1;
        node.children?.forEach((child) => keep([child], level + 1));
        return [];
      }

      seen.add(node.id);
      if (node.children === undefined) {
        return [node];
      }

      const children = keep(node.children, level + 1);
      return children.length === 0 ? [] : [{ ...node, children }];
    });
  return { nodes: keep(nodes, 1), left, repeated };
}

/** What a hook answered for its tree, as the window may draw it. */
export type TreeRead = (
  | { readonly state: 'loading' }
  | {
      readonly state: 'ready';
      readonly nodes: readonly SidebarNodeV1[];
      readonly actions: readonly SidebarPaneActionV1[];
      /** The nodes that the limits left out. */ readonly left: number;
    }
  | {
      readonly state: 'unavailable';
      readonly reason: 'no-access' | 'not-lent' | 'not-running' | 'failed';
    }
) & { /** For the plugin's author, a sentence for each. */ readonly problems: readonly string[] };

const REASONS: readonly unknown[] = ['no-access', 'not-lent', 'not-running', 'failed'];

/** Reads the answer of a tree's hook (`TreeV1`): the entries that open something, each id once, within the limits, and the commands that can be drawn. An answer that is none of the contract's is a failed tree, said to the author. It is plugin data, and never throws for a member that is wrong. */
export function readTree(
  answer: unknown,
  pages: Readonly<Record<string, unknown>>,
  bound: boolean,
  limits: TreeLimits,
): TreeRead {
  if (isRecord(answer) && answer.state === 'loading') {
    return { state: 'loading', problems: [] };
  }

  if (isRecord(answer) && answer.state === 'unavailable' && REASONS.includes(answer.reason)) {
    return { state: 'unavailable', reason: answer.reason as 'failed', problems: [] };
  }

  if (!isRecord(answer) || answer.state !== 'ready' || !Array.isArray(answer.nodes)) {
    return {
      state: 'unavailable',
      reason: 'failed',
      problems: [
        'the tree is not { state: "loading" }, { state: "ready", nodes } or { state: "unavailable", reason }',
      ],
    };
  }

  // A list whose own walk throws is none.
  const { nodes, problems: unread } = readNodes(answer.nodes) ?? {
    nodes: [],
    problems: ['the tree could not be read'],
  };
  const { nodes: drawn, left, repeated } = drawable(openable(nodes, pages, bound), limits);
  const { actions, problems } = paneHeader({ actions: answer.actions }, pages, bound);
  return {
    state: 'ready',
    nodes: drawn,
    actions,
    left,
    problems: [
      ...unread,
      ...liveProblems(nodes, pages, bound),
      ...repeated.map(
        (id) => `the id ${quoted(id)} is twice in the tree: the later entry is left out`,
      ),
      ...(left === 0
        ? []
        : [
            `the tree is larger than ${String(limits.nodes)} nodes or ${String(limits.levels)} levels: the rest is left out`,
          ]),
      ...problems,
    ],
  };
}

/** What keeps a command from a pane's header, in the words a plugin's author reads (after "the header action x"). */
function actionProblem(
  action: Readonly<Record<string, unknown>>,
  pages: Readonly<Record<string, unknown>>,
  bound: boolean,
): string | undefined {
  const { id, label, icon, disabledReason, page, params, connection, onSelect } = action;
  if (
    !isText(id) ||
    !isText(label) ||
    !isText(icon) ||
    !isIconName(icon) ||
    (disabledReason !== undefined && typeof disabledReason !== 'string')
  ) {
    return 'needs an id, a label and a glyph of the kit, and a disabledReason that is text';
  }

  if (page === undefined) {
    return isFunction(onSelect) ? undefined : 'opens no page and has no onSelect function';
  }

  if (onSelect !== undefined) {
    return 'has a page and onSelect: a command opens a page or runs a function, not both';
  }

  const read = readTarget({ page, params, connection } as SidebarNodeV1);
  if ('problem' in read) {
    return `: ${read.problem}`;
  }

  return read.target.kind === 'page'
    ? leafProblem({ ...read.target, id }, pages, live(bound))
    : undefined;
}

/**
 * What a pane's header hook answered, as the window may draw it. It is plugin data, asked again on every render: a status or an action that is not valid costs the header that and nothing else, and is in `problems`, for the plugin's author. An action opens a page of the
 * contribution, by the rules of a leaf, or runs a function, and not both. The header is the window's own, outside every boundary of a plugin: what is kept here must be what the kit can draw.
 */
export function paneHeader(
  answer: unknown,
  pages: Readonly<Record<string, unknown>>,
  bound = true,
): SidebarPaneHeaderV1 & {
  readonly actions: readonly SidebarPaneActionV1[];
  readonly problems: readonly string[];
} {
  if (!isRecord(answer)) {
    return { status: undefined, actions: [], problems: [] };
  }

  const problems: string[] = [];
  const status = validStatus(answer.status) ? { ...answer.status } : undefined;
  if (answer.status !== undefined && status === undefined) {
    problems.push(
      "the header status is not { role, label }: a role of the kit's Status and a label",
    );
  }

  const ids = new Set<unknown>();
  const given: readonly unknown[] = Array.isArray(answer.actions) ? answer.actions : [];
  if (given.length > MOST.actions) {
    problems.push(`the header has more than ${String(MOST.actions)} actions: the rest is left out`);
  }

  const actions = given
    .slice(0, MOST.actions)
    .filter((action: unknown): action is SidebarPaneActionV1 => {
      if (!isRecord(action)) {
        problems.push('a header action is not an object');
        return false;
      }

      const problem = ids.has(action.id) ? 'is there twice' : actionProblem(action, pages, bound);
      if (problem !== undefined) {
        problems.push(
          `the header action ${quoted(action.id)}${problem.startsWith(':') ? '' : ' '}${problem}`,
        );
        return false;
      }

      ids.add(action.id);
      return true;
    });
  return { status, actions, problems };
}
