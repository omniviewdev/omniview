import type { GraphCoverage } from '@omniviewdev/runtime/models';

/**
 * Whether the links that a read draws are not all the links there are, as the hub says it: its live index of keys does not know every type the caller may read as of now (`indexing`), or the read is of another instant than now and the types that only
 * the live index knows were left out of it (`left`). A link that is missing from such a read may only be unknown, which is not that there is none. Pure.
 */
export const linksIncomplete = ({
  indexing,
  left,
}: Pick<GraphCoverage, 'indexing' | 'left'>): boolean =>
  (indexing?.length ?? 0) > 0 || (left?.length ?? 0) > 0;
