import type { DetailPageDefinition, DetailSource } from '@omniviewdev/runtime/ui/pages/v1';
import { line } from '../shell/core/notices/text';

// What a detail route says about its object, read from its parameters and the page's definition: the object's name, the tab's title and the qualifiers that tell two tabs of one name
// apart (design 16 TI1, DM1). Pure and synchronous, so the tab model can ask before any data is read and before the page's hook has run; the page draws its heading from the same words.

/** A route's parameters. A parameter that is not a string says nothing here: an identity is text. */
export type RouteParams = Readonly<Record<string, unknown>>;

const textOf = (params: RouteParams, key: string): string => {
  const value = params[key];
  return typeof value === 'string' ? value.trim() : '';
};

/** The object's name: the parameter the definition names, or an empty string when the route lacks it. */
export const nameOf = (
  definition: Pick<DetailPageDefinition, 'identity'>,
  params: RouteParams,
): string => textOf(params, definition.identity.name);

/** The tab's title (design 16 TI1): `{name} · {Kind}`, the kind as the platform spells it, with the name the page gave the object when it did. A route with no name is the kind alone. */
export function titleOf(
  definition: Pick<DetailPageDefinition, 'identity' | 'kind'>,
  params: RouteParams,
  given?: string,
): string {
  const name = given ?? nameOf(definition, params);
  return name === '' ? definition.kind : `${name} · ${definition.kind}`;
}

/** The longest name a page may give its object, in characters: a DNS name has 253. */
const MAX_NAME = 256;

/** The name a page gives the object it read (`DetailView.name`): plugin data, so text on one line of 1 to `MAX_NAME` characters, with nothing in it that a person cannot see. Anything else is none, and the route's name stands. */
export function givenName(value: unknown): string | undefined {
  if (typeof value !== 'string' || value.length > MAX_NAME * 8) {
    return undefined;
  }

  const one = line(value, Number.POSITIVE_INFINITY);
  return one.length > 0 && one.length <= MAX_NAME ? one : undefined;
}

/** The name of the object a page showed last, for its tab. `place` is what it was read in: the route's parameters and the connection. `failed`: a read failed after it was shown, and none has come back. */
export type KeptName = {
  readonly place: string;
  readonly name: string | undefined;
  readonly failed: boolean;
};

type Answer = Pick<DetailSource, 'state' | 'view'>;

/**
 * What the page keeps of the name, state for state as it keeps its object (`useKeptObject`), so that the heading and the tab say one name (`shownName`): the object's own once it is shown, and what was shown last through states that have nothing of the object. `not-found`, `denied` and
 * another place end it. The same value comes back when nothing changed.
 */
export function keptName(
  kept: KeptName | undefined,
  { state, view }: Answer,
  place: string,
): KeptName | undefined {
  const same = kept?.place === place ? kept : undefined;
  const failed = state.kind === 'failed';
  if (view !== undefined && (state.kind === 'ready' || failed)) {
    const name = givenName(view.name);
    return same?.name === name && same?.failed === failed ? same : { place, name, failed };
  }

  if (state.kind === 'denied' || state.kind === 'not-found') {
    return undefined;
  }

  return same !== undefined && failed && !same.failed ? { ...same, failed } : same;
}

/** The name the page is headed by now: none while it draws nothing of the object. */
export const shownName = (kept: KeptName | undefined, { state, view }: Answer) =>
  state.kind === 'failed' ||
  (state.kind === 'ready' && view !== undefined) ||
  (state.kind === 'loading' && view === undefined && kept?.failed === true)
    ? kept?.name
    : undefined;

/** The page's one heading, and the words the host says what its menus are about: the name the page gives the object, else the route's, or the kind when there is none. */
export const headingOf = (
  definition: Pick<DetailPageDefinition, 'identity' | 'kind'>,
  params: RouteParams,
  given?: string,
): string => given ?? (nameOf(definition, params) || definition.kind);

/** The plugin's qualifiers for the tab, most to least preferred: the parameters the definition lists that the route has, each once. */
export function facetsOf(
  definition: Pick<DetailPageDefinition, 'identity'>,
  params: RouteParams,
): readonly string[] {
  const facets = new Set<string>();
  for (const key of definition.identity.facets ?? []) {
    const facet = textOf(params, key);
    if (facet !== '') {
      facets.add(facet);
    }
  }

  return [...facets];
}
