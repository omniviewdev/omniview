import type { PageLinkTarget } from '@omniviewdev/kit';
import type { PaletteResourceAddressV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { Dimension, ResourceAddress } from '@omniviewdev/runtime/ui/v2';
import { SCHEMA_LIST_PAGE } from '../../../../packages/omniviewdev-runtime/src/ui/contract/sidebarTargets';

// The routes of the host's schema pages. They are in the route space of the plugin whose type they show, so its frame, its sidebar and its connection stay, under two page ids of the host's own (admission refuses a plugin page id that begins "omniview.").
// The list is `{ type }`. The page of one object is `{ type, id }` and one `scope.<dimension>` for each dimension that identifies it; the prefix keeps a dimension apart from `type`, `id` and the connection. The value of a dimension is written after
// a `=`: a route drops a parameter that is empty, and a dimension with an empty value identifies the object as much as any other.

export const SCHEMA_OBJECT_PAGE = 'omniview.schema-object';

/** Whether a route's page id is one of the host's schema pages: no plugin has a page of it. */
export const isSchemaPage = (page: string): boolean =>
  page === SCHEMA_LIST_PAGE || page === SCHEMA_OBJECT_PAGE;

/** Whether the parameters of two routes of a schema page name one thing: the type and, for an object, its id and every dimension of its scope. */
export function sameSchemaSubject(
  a: Readonly<Record<string, unknown>>,
  b: Readonly<Record<string, unknown>>,
): boolean {
  return Object.keys({ ...a, ...b }).every(
    (name) =>
      (name !== 'type' && name !== 'id' && !name.startsWith('scope.')) || a[name] === b[name],
  );
}

/**
 * Whether the query of an address of an object's page, as it came in, names one object: no parameter twice, and each dimension with a name and a value written after its `=`. It is read before the query is made a route, which keeps the first of a
 * name and drops an empty value.
 */
export function namesOneObject(query: URLSearchParams): boolean {
  const seen = new Set<string>();
  for (const [name, value] of query) {
    if (
      seen.has(name) ||
      (name.startsWith('scope.') && (name === 'scope.' || !value.startsWith('=')))
    ) {
      return false;
    }

    seen.add(name);
  }

  return true;
}

/**
 * The object the parameters of a route of an object's page name: its id, and a scope of exactly the dimensions that identify an object of the type, each written after its `=`, with a value unless the dimension may be empty. Nothing for a route that
 * names no such object.
 */
export function schemaObjectOf(
  params: Readonly<Record<string, string>>,
  dimensions: readonly Dimension[],
): Pick<ResourceAddress, 'id' | 'scope'> | undefined {
  const { id } = params;
  if (
    id === undefined ||
    id === '' ||
    Object.keys(params).filter((name) => name.startsWith('scope.')).length !== dimensions.length
  ) {
    return undefined;
  }

  const scope: Array<ResourceAddress['scope'][number]> = [];
  for (const { name, allowEmpty } of dimensions) {
    const written = Object.hasOwn(params, `scope.${name}`) ? params[`scope.${name}`] : undefined;
    if (written?.startsWith('=') !== true || (written === '=' && !allowEmpty)) {
      return undefined;
    }

    scope.push({ dimension: name, value: written.slice(1) });
  }

  return { id, scope };
}

/**
 * The host's page of the object at an address, as a target of the plugin that serves it. Nothing for a scope that does not identify one object: an entry that is not a dimension with a name and a text, or a dimension named twice. An address is
 * plugin data: its type says more than it holds to.
 */
export function schemaObjectTarget({
  type,
  id,
  scope,
}: PaletteResourceAddressV1): PageLinkTarget | undefined {
  const params = new Map([
    ['type', type],
    ['id', id],
  ]);
  for (const entry of scope as readonly unknown[]) {
    const { dimension, value } = (typeof entry === 'object' && entry !== null ? entry : {}) as {
      readonly dimension?: unknown;
      readonly value?: unknown;
    };
    if (
      typeof dimension !== 'string' ||
      dimension === '' ||
      typeof value !== 'string' ||
      params.has(`scope.${dimension}`)
    ) {
      return undefined;
    }

    params.set(`scope.${dimension}`, `=${value}`);
  }

  return { page: SCHEMA_OBJECT_PAGE, params: Object.fromEntries(params) };
}
