import type { Catalog } from '../../../../packages/omniviewdev-runtime/src/resource/v2/domain';

/** What a catalog says of what its connection serves. One that is not all there is may lack any type: none that it does not list is known to be absent. One function, so that the readers of a catalog share what was selected of it. */
export const servedOf = (catalog: Catalog) => ({
  provider: catalog.provider,
  types: catalog.types.map((type) => type.type),
  unread: catalog.coverage.kind === 'complete' ? (catalog.unread ?? []) : ['*'],
});
