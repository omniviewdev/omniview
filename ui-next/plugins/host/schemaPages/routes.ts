import type { PageLinkTarget } from '@omniviewdev/kit';
import type { PaletteResourceAddressV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { SCHEMA_LIST_PAGE } from '../../../../packages/omniviewdev-runtime/src/ui/contract/sidebarTargets';

// The routes of the host's schema pages. They are in the route space of the plugin whose type they show, so its frame, its sidebar and its connection stay, under two page ids of the host's own (admission refuses a plugin page id that begins "omniview.").
// The list is `{ type }`. The page of one object is `{ type, id }` and one `scope.<dimension>` for each dimension that identifies it; the prefix keeps a dimension apart from `type`, `id` and the connection.

export const SCHEMA_OBJECT_PAGE = 'omniview.schema-object';

/** Whether a route's page id is one of the host's schema pages: no plugin has a page of it. */
export const isSchemaPage = (page: string): boolean => page === SCHEMA_LIST_PAGE || page === SCHEMA_OBJECT_PAGE;

/** The host's page of the object at an address, as a target of the plugin that serves it. */
export function schemaObjectTarget({ type, id, scope }: PaletteResourceAddressV1): PageLinkTarget {
  return { page: SCHEMA_OBJECT_PAGE, params: Object.fromEntries([['type', type], ['id', id], ...scope.map(({ dimension, value }) => [`scope.${dimension}`, value] as const)]) };
}
