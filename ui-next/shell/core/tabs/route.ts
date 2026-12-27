import { isExtensionIdSegment, isExtensionOwnerId } from '@omniviewdev/runtime/internal/extensions-v2';
import { equalJson, fitsUtf8, FORBIDDEN, isPlainObject, stableJson, strictJson } from './json';
import type { ExtensionViewRoute, Json, Params, Route, TabRoute } from './types';

// A route is a plugin, one of the pages it offers, and that page's parameters: the plugin-agnostic key of a tab. It is canonical (keys in order, a member
// that says nothing left out), frozen, and equal to another route by what it holds, never by how it was written.

/** A parameter that is absent, null or empty names nothing: `{ item: '' }` and `{}` are one route. */
const says = (value: Json | undefined): value is Json => value !== undefined && value !== null && value !== '';

/** Plugin-facing APIs can supply only ordinary pages, never a tagged host location. */
export function normaliseRoute(input: unknown): Route | undefined {
  return isPlainObject(input) && input.kind === undefined ? pageRoute(input) : undefined;
}

function pageRoute(input: Record<string, unknown>): Route | undefined {
  const { plugin, contribution, params } = input;
  if (typeof plugin !== 'string' || typeof contribution !== 'string' || plugin.trim() === '' || contribution.trim() === '') {
    return undefined;
  }

  const shown: Record<string, unknown> = {};
  if (params !== undefined) {
    if (!isPlainObject(params)) {
      return undefined;
    }

    for (const [key, value] of Object.entries(params)) {
      if (value !== undefined) {
        shown[key] = value;
      }
    }
  }

  const copy = strictJson(shown);
  if (copy === undefined || copy === null || typeof copy !== 'object' || Array.isArray(copy)) {
    return undefined;
  }

  const kept: Record<string, Json> = {};
  for (const [key, value] of Object.entries(copy)) {
    if (says(value)) {
      kept[key] = value;
    }
  }

  return Object.freeze({ plugin: plugin.trim(), contribution: contribution.trim(), params: Object.freeze(kept) });
}

const VIEW_MEMBERS: Record<keyof ExtensionViewRoute, true> = { kind: true, plugin: true, point: true, offer: true, connection: true, params: true };
const CONNECTION_BYTES = 2 * 1024;

/** What a plugin may hand over as the parameters of what it opens: how many, and how long each name and each value is. */
export const MAX_PARAMS = 16;
export const MAX_PARAM = 1024;
/** The most that the address of a view may be, encoded, parameters and all. */
export const VIEW_ADDRESS_BYTES = 8 * 1024;

// Control characters, and a surrogate that stands alone, which no address can carry.
const UNFIT = /[\p{Cc}\p{Cs}]/u;

export type ViewParams = Readonly<Record<string, string>>;

/**
 * The parameters of a view as they are kept (own keys, text, in the order of their names, the empty values left out), or why they are not taken. Plugin data and data from outside the window, read as such: nothing is cut and nothing is mended,
 * since a value cut short can name another object. One entry that does not fit refuses them all.
 */
export function readViewParams(input: unknown): { readonly params: ViewParams } | { readonly problem: string } {
  if (!isPlainObject(input)) {
    return { problem: 'the parameters are not an object of text values' };
  }

  const entries = Object.entries(input);
  if (entries.length > MAX_PARAMS) {
    return { problem: `the parameters are more than ${String(MAX_PARAMS)}` };
  }

  const kept: Array<readonly [string, string]> = [];
  for (const [name, value] of entries.sort(([a], [b]) => (a < b ? -1 : 1))) {
    const named = JSON.stringify(name.slice(0, 64));
    if (name === 'connection') {
      return { problem: 'the parameters hold "connection", which is not a parameter: it is the connection the view is read in, and a call never changes it' };
    }

    if (name === '' || FORBIDDEN.has(name) || UNFIT.test(name)) {
      return { problem: `${named} cannot name a parameter` };
    }

    if (typeof value !== 'string') {
      return { problem: `the parameter ${named} is not text` };
    }

    if (name.length > MAX_PARAM || value.length > MAX_PARAM) {
      return { problem: `the parameter ${named} is longer than ${String(MAX_PARAM)} characters` };
    }

    if (UNFIT.test(value)) {
      return { problem: `the parameter ${named} holds a control character or half of a character` };
    }

    if (value !== '') {
      kept.push([name, value]);
    }
  }

  return { params: Object.freeze(Object.fromEntries(kept)) };
}

/** The address of a view: the hash that opens it, its connection and its parameters in the query. Of a location that `normaliseExtensionView` has taken. */
export function viewAddress(route: ExtensionViewRoute): string {
  const path = [route.plugin, route.point, ...route.offer.split('/')].map(encodeURIComponent).join('/');
  const query = [...(route.connection === undefined ? [] : [['connection', route.connection] as const]), ...Object.entries(route.params ?? {})]
    .map(([name, value]) => `${encodeURIComponent(name)}=${encodeURIComponent(value)}`).join('&');
  return `#~view/1/${path}${query === '' ? '' : `?${query}`}`;
}

/** Whether two locations are one view in one place, whatever parameters it has there. */
export const sameView = (a: ExtensionViewRoute, b: ExtensionViewRoute): boolean =>
  a.plugin === b.plugin && a.point === b.point && a.offer === b.offer && a.connection === b.connection;

/** Whether two routes are of one place: a view whatever its parameters, a page by the whole of its route. What a tab holds of its place (what its view said of itself, what was started from it) stays between two such. */
export const sameMount = (a: TabRoute, b: TabRoute): boolean => (a.kind === 'extension-view' ? b.kind === 'extension-view' && sameView(a, b) : sameRoute(a, b));

/**
 * The closed locator accepted in history, saved tabs, transfers and hashes. Never carry arbitrary props across this boundary. Parameters that are not taken (`readViewParams`, or an address over `VIEW_ADDRESS_BYTES`) are left out and
 * the location stands: a damaged link or a damaged saved tab opens the view at its start.
 */
export function normaliseExtensionView(input: unknown): ExtensionViewRoute | undefined {
  if (!isPlainObject(input) || input.kind !== 'extension-view') {
    return undefined;
  }

  for (const key in input) {
    if (!Object.hasOwn(VIEW_MEMBERS, key)) {
      return undefined;
    }
  }

  const { plugin, point, offer, connection, params } = input;
  if (!isExtensionOwnerId(plugin) || !isExtensionIdSegment(point) || typeof offer !== 'string' || offer.length > 257) {
    return undefined;
  }

  const slash = offer.indexOf('/');
  if (slash < 1 || !isExtensionOwnerId(offer.slice(0, slash)) || !isExtensionIdSegment(offer.slice(slash + 1))) {
    return undefined;
  }

  if (connection !== undefined && (typeof connection !== 'string' || connection === '' || !fitsUtf8(connection, CONNECTION_BYTES))) {
    return undefined;
  }

  const bare: ExtensionViewRoute = { kind: 'extension-view', plugin, point, offer, ...(connection === undefined ? {} : { connection }) };
  const read = params === undefined ? undefined : readViewParams(params);
  if (read !== undefined && 'params' in read && Object.keys(read.params).length > 0) {
    const full: ExtensionViewRoute = { ...bare, params: read.params };
    if (viewAddress(full).length <= VIEW_ADDRESS_BYTES) {
      return Object.freeze(full);
    }
  }

  return Object.freeze(bare);
}

export function normaliseTabRoute(input: unknown): TabRoute | undefined {
  if (!isPlainObject(input)) {
    return undefined;
  }

  return input.kind === undefined ? pageRoute(input) : normaliseExtensionView(input);
}

const NONE: ViewParams = Object.freeze({});

export function sameRoute(a: TabRoute, b: TabRoute): boolean {
  if (a === b) {
    return true;
  }

  if (a.plugin !== b.plugin) {
    return false;
  }

  if (a.kind === 'extension-view') {
    return b.kind === a.kind && sameView(a, b) && equalJson(a.params ?? NONE, b.params ?? NONE);
  }

  return b.kind === undefined && a.contribution === b.contribution && equalJson(a.params, b.params);
}

/** The text of a route's parameters, empty when there are none: a key does not depend on the order they were written in. */
export const paramsText = (params: Params): string => (Object.keys(params).length === 0 ? '' : stableJson(params));

/** True when `want` names a parameter that `shown` does not hold equal: a request that asks for more than the page already shows (ch16 K1). */
export function routeSays(want: Route, shown: Route): boolean {
  return Object.entries(want.params).some(([key, value]) => !equalJson(value, shown.params[key]));
}
