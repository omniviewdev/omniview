import { parseInstant } from '@omniviewdev/kit';
import type { ResourceAddress } from '@omniviewdev/runtime/models';
import { sortedScope } from '@omniviewdev/runtime/ui/v1';
import type { Json, Params } from '../shell/core/tabs/types';
import { pageTitle } from './words';

// What a Graph tab is opened for, as its route says it: `{ plugin: 'host', contribution: 'graph', params }`. Every parameter is text, so a hash (`#/host/graph?plugin=…&connection=…&resource=…&at=…&depth=…`) can say it as well as the
// app can, and every one is optional: a tab with none opens on the connections that record history and a finder.
//
//   plugin, connection  the connection whose history is read: its plugin's id and its key (what a route carries, and is never drawn)
//   resource            the resource the graph is centred on, as the host's canonical address key (`HostRecord.addressKey`: a JSON tuple, `["omniview.address.v1", provider, authority, type, [[dimension, value]…], id]`)
//   at                  the instant the graph is shown as of: decimal microseconds since the epoch. Absent: now, and following it
//   depth               how many steps around the resource, from 1 to 5. Absent: the person's setting
//   view                which view of the page: absent for Explore (the neighbourhood of a resource at a time), `history` (the versions of the resource) or `query` (statements over what was recorded). A tab or a link made while the view was called `advanced` still opens it
//   compare             the other end of a comparison of the neighbourhood between two times (Explore only): an instant or `live`. `at` is then the earlier end, and it must be given with it
//
// A parameter the page cannot read is ignored, and the page says so (`ignored`): a link that names a time it cannot read must not open on now without a word. The page keeps what it shows in the route (the model writes it back with `replace` and
// `navigate`), so that a restored tab, a duplicated one and Back and Forward show what was shown.

/** The page's id in a route: `{ plugin: 'host', contribution: 'graph' }`. */
export const GRAPH_PAGE = 'graph';

export const MIN_DEPTH = 1;
export const MAX_DEPTH = 5;

/** What the route asks for. */
export type GraphRequest = {
  /** The plugin of the connection; empty when the route names none. */
  readonly plugin: string;
  /** The connection's key; empty when the route names none. */
  readonly connection: string;
  readonly resource: ResourceAddress | undefined;
  /** An instant, or `undefined` for now. */
  readonly at: string | undefined;
  /** Steps around the resource, or `undefined` for the setting's. */
  readonly depth: number | undefined;
  /** The later end of a comparison of the neighbourhood between `at` and it: an instant, or `live`. `undefined`: no comparison. */
  readonly compare: string | undefined;
  /** Which view of the page. */
  readonly view: GraphPageView;
};

/** The views of the page: Explore, the neighbourhood of a resource at a time (the default), History, the versions of one resource, and Query, statements over what was recorded. */
export type GraphPageView = 'explore' | 'history' | 'query';

/** The parameters that were present and could not be read. */
export type IgnoredParam = 'resource' | 'at' | 'depth' | 'view' | 'compare';

export const NO_REQUEST: GraphRequest = Object.freeze({ plugin: '', connection: '', resource: undefined, at: undefined, depth: undefined, compare: undefined, view: 'explore' });

const VERSION = 'omniview.address.v1';
const KEY_LIMIT = 8 * 1024;
const PART_LIMIT = 512;

const isText = (value: unknown, allowEmpty = false): value is string => typeof value === 'string' && (allowEmpty || value !== '') && value.length <= PART_LIMIT;

/** The key of an address, written as the host writes it: the version, the provider, the authority, the type, the scope as pairs in order of dimension, and the id. */
export const addressKeyOf = ({ provider, authority, type, scope, id }: ResourceAddress): string =>
  JSON.stringify([VERSION, provider, authority, type, sortedScope(scope).map(({ dimension, value }) => [dimension, value]), id]);

/** The address a key names, or `undefined` for text that is not one the host writes. */
export function addressOfKey(text: string): ResourceAddress | undefined {
  if (text.length > KEY_LIMIT) {
    return undefined;
  }

  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return undefined;
  }

  if (!Array.isArray(value) || value.length !== 6 || value[0] !== VERSION) {
    return undefined;
  }

  const [, provider, authority, type, pairs, id]: unknown[] = value;
  if (!isText(provider) || !isText(authority, true) || !isText(type) || !isText(id) || !Array.isArray(pairs)) {
    return undefined;
  }

  const scope: Array<{ dimension: string; value: string }> = [];
  for (const pair of pairs) {
    if (!Array.isArray(pair) || pair.length !== 2 || !isText(pair[0]) || !isText(pair[1], true) || scope.some((entry) => entry.dimension === pair[0])) {
      return undefined;
    }

    scope.push({ dimension: pair[0], value: pair[1] });
  }

  return { provider, authority, type, scope: sortedScope(scope).map((entry) => ({ ...entry })), id };
}

/** The depth a parameter names: a whole number from 1 to 5, as text or as a number. */
function depthOf(value: Json | undefined): number | undefined {
  const number = typeof value === 'number' ? value : typeof value === 'string' && /^[0-9]+$/.test(value) ? Number(value) : Number.NaN;
  return Number.isInteger(number) && number >= MIN_DEPTH && number <= MAX_DEPTH ? number : undefined;
}

const textOf = (value: Json | undefined): string => (typeof value === 'string' ? value : '');

/** What a route's parameters ask for, and which of them could not be read. */
export function requestOf(params: Params): { readonly request: GraphRequest; readonly ignored: readonly IgnoredParam[] } {
  const ignored: IgnoredParam[] = [];
  const resourceText = textOf(params.resource);
  const resource = resourceText === '' ? undefined : addressOfKey(resourceText);
  if (resourceText !== '' && resource === undefined) {
    ignored.push('resource');
  }

  const atText = textOf(params.at);
  const at = atText === '' || parseInstant(atText) === undefined ? undefined : atText;
  if (atText !== '' && at === undefined) {
    ignored.push('at');
  }

  const depth = depthOf(params.depth);
  if (params.depth !== undefined && params.depth !== '' && depth === undefined) {
    ignored.push('depth');
  }

  const viewText = textOf(params.view);
  // `advanced` is what the Query view was called: a route written then (a tab that was saved, a link that was copied) is read as the view it names, and the page writes `query` from then on.
  const view = viewText === '' || viewText === 'explore' ? 'explore' : viewText === 'history' || viewText === 'query' ? viewText : viewText === 'advanced' ? 'query' : undefined;
  if (viewText !== '' && view === undefined) {
    ignored.push('view');
  }

  const compareText = textOf(params.compare);
  const compareAt = compareText === 'live' || (compareText !== '' && parseInstant(compareText) !== undefined) ? compareText : undefined;
  if (compareText !== '' && compareAt === undefined) {
    ignored.push('compare');
  }

  // A statement reads as of one time: a link that says Query and a comparison is read without the comparison, and says so.
  if (view === 'query' && compareAt !== undefined) {
    ignored.push('compare');
  }

  // A comparison has two ends, the earlier first: a link that names only the later one says so, and one that names them the wrong way round is read the right way round.
  let from = at;
  let to = view === 'query' ? undefined : compareAt;
  if (to !== undefined && from === undefined) {
    ignored.push('compare');
    to = undefined;
  } else if (from !== undefined && to !== undefined && to !== 'live' && (parseInstant(from) ?? 0n) > (parseInstant(to) ?? 0n)) {
    [from, to] = [to, from];
  }

  return { request: { plugin: textOf(params.plugin), connection: textOf(params.connection), resource, at: from, depth, compare: to, view: view ?? 'explore' }, ignored };
}

/** The parameters that say a request: only what is set, so the same request is one route. Every one is text. */
export function paramsOf(request: GraphRequest): Record<string, string> {
  return {
    ...(request.plugin === '' ? {} : { plugin: request.plugin }),
    ...(request.connection === '' ? {} : { connection: request.connection }),
    ...(request.resource === undefined ? {} : { resource: addressKeyOf(request.resource) }),
    ...(request.at === undefined ? {} : { at: request.at }),
    ...(request.depth === undefined ? {} : { depth: String(request.depth) }),
    ...(request.compare === undefined ? {} : { compare: request.compare }),
    ...(request.view === 'explore' ? {} : { view: request.view }),
  };
}

const sameAddress = (a: ResourceAddress | undefined, b: ResourceAddress | undefined): boolean => (a === undefined || b === undefined ? a === b : addressKeyOf(a) === addressKeyOf(b));

export const sameRequest = (a: GraphRequest, b: GraphRequest): boolean =>
  a.plugin === b.plugin && a.connection === b.connection && sameAddress(a.resource, b.resource) && a.at === b.at && a.depth === b.depth && a.compare === b.compare && a.view === b.view;

/** What the tab says: the page's name, and the resource's when the route names one that the page can read. */
export function titleOf(route: { readonly params: Params }): string {
  return pageTitle(requestOf(route.params).request.resource?.id);
}
