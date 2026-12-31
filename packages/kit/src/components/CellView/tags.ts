import type { CellTag } from './cell';

/** The tags a cell draws. The row measures each of them before it paints, so the cost of a column is bounded here, not by what a plugin sends. */
export const SHOWN_TAGS = 8;

export const tagLabel = (tag: CellTag): string =>
  tag.value === undefined ? tag.text : `${tag.text}: ${tag.value}`;
