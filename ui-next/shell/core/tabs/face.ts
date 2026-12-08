import { normaliseContext } from './context';
import { isObject } from './json';
import { normaliseRoute, paramsText } from './route';
import { normaliseSubject } from './subject';
import { LIMITS, type Crumb, type CrumbInput, type Description, type Face, type Route, type Scope, type TabRoute } from './types';

// What a plugin says about a route, made into what a tab keeps: every field present, text trimmed, the scope label short (ch16 S10, S17, DM1).

const text = (value: unknown): string => (typeof value === 'string' ? value.trim() : '');

/** Clips a label to `length` characters the way every label of a face is clipped: the cut ends with an ellipsis. */
export const clip = (value: string, length: number): string => (value.length > length ? `${value.slice(0, length - 1).trimEnd()}…` : value);

/** The title a route gives itself when its plugin says none: the page's id, as a sentence. */
function titleOf(route: TabRoute): string {
  if (route.kind === 'extension-view') {
    return 'View unavailable';
  }

  const leaf = route.contribution.split('/').at(-1) ?? '';
  const words = leaf.replace(/[-_]+/g, ' ').trim();
  return words === '' ? route.plugin : words.charAt(0).toUpperCase() + words.slice(1);
}

function scopeOf(value: unknown): Scope | undefined {
  if (!isObject(value)) {
    return undefined;
  }

  const id = text(value.id) || text(value.label);
  // A label that is there and empty is a scope with no name a person could read: it stays empty. A label that is absent is the id.
  return id === '' ? undefined : Object.freeze({ id, label: clip(typeof value.label === 'string' ? text(value.label) : id, LIMITS.scopeLabel) });
}

function crumbOf(input: unknown): Crumb | undefined {
  const label = text(isObject(input) ? input.label : input);
  if (label === '') {
    return undefined;
  }

  const route = isObject(input) ? normaliseRoute(input.route) : undefined;
  return Object.freeze(route ? { label, route } : { label });
}

/** The face of a route from its plugin's description; `undefined` for the description when the plugin said nothing. */
export function faceOf(route: TabRoute, description: Description | undefined): Face {
  const source: Partial<Record<keyof Description, unknown>> = isObject(description) ? description : {};
  const path = Array.isArray(source.path) ? (source.path as readonly CrumbInput[]).map((crumb) => crumbOf(crumb)).filter((crumb): crumb is Crumb => crumb !== undefined) : [];
  const facets = Array.isArray(source.facets) ? [...new Set((source.facets as readonly unknown[]).map(text).filter((facet) => facet !== ''))].slice(0, LIMITS.facets) : [];
  const scope = scopeOf(source.scope);
  const pluginName = text(source.pluginName);
  const subject = normaliseSubject(source.subject);
  const context = normaliseContext(source.context);
  return Object.freeze({
    title: text(source.title) || titleOf(route),
    icon: text(source.icon),
    ...(scope ? { scope } : {}),
    path: Object.freeze(path),
    facets: Object.freeze(facets),
    pluginName,
    singleton: route.kind === undefined && source.singleton === true,
    identity: route.kind === undefined && source.identity === 'none' ? ('none' as const) : ('key' as const),
    ...(subject === undefined ? {} : { subject }),
    ...(context === undefined ? {} : { context }),
  });
}

/**
 * Which place a tab shows (ch16 S26): `{plugin}:{scope}:{page}`. A singleton page is one place whatever its parameters. For any other page the plugin's own `key` says
 * what is identity (a sub-tab is not), and without one the contribution and its parameters do.
 */
export function keyOf(route: TabRoute, description: Description | undefined, face: Face): string {
  if (route.kind === 'extension-view') {
    return JSON.stringify([route.kind, route.plugin, route.point, route.offer, route.connection ?? null]);
  }

  if (face.singleton) {
    return `${route.plugin}:${route.contribution}`;
  }

  const own = text(isObject(description) ? description.key : undefined);
  const page = own === '' ? `${route.contribution}${paramsText(route.params) === '' ? '' : `?${paramsText(route.params)}`}` : own;
  return face.scope ? `${route.plugin}:${face.scope.id}:${page}` : `${route.plugin}:${page}`;
}

/**
 * A face that was saved, read back: the fields that are valid keep their value and the rest take what the route says. Used for a tab whose plugin says nothing yet
 * (it has not loaded), so the strip draws the tab as the user left it.
 */
export function savedFace(value: unknown, route: Route): Face {
  const source: Record<string, unknown> = isObject(value) ? value : {};
  return faceOf(route, {
    title: text(source.title),
    icon: text(source.icon),
    scope: scopeOf(source.scope),
    path: Array.isArray(source.path) ? (source.path as readonly CrumbInput[]) : [],
    facets: Array.isArray(source.facets) ? (source.facets as readonly string[]) : [],
    pluginName: text(source.pluginName),
    singleton: source.singleton === true,
    identity: source.identity === 'none' ? 'none' : undefined,
    subject: normaliseSubject(source.subject),
    context: normaliseContext(source.context),
  });
}

/**
 * The face a plugin describes for a place a tab already shows, with the key of the resource's own visual that the tab had when the description does not carry one. A page publishes that key with its frame, and a frame lives in memory only:
 * a tab that was restored, reopened or copied is described by the type of its resource until its page is shown again, and would lose the picture a rule or a pack gave the resource. The type and the glyph are the plugin's now; only the key
 * the description lacks is kept, and the caller says the place is the same.
 */
export function keepVisual(described: Face, held: Face): Face {
  const visual = held.subject?.visual;
  if (visual === undefined || described.subject === undefined || described.subject.visual !== undefined) {
    return described;
  }

  const subject = normaliseSubject({ ...described.subject, visual });
  return subject === undefined ? described : Object.freeze({ ...described, subject });
}
