// What the resize prototypes agree on, whatever the strategy: the limits of a dragged width and how the overrides are kept.
import type { DataTableFit } from '../../../../packages/kit/src/components/DataTable/types';

/** The widest a dragged column goes, in px. */
export const MAX_WIDTH = 800;

/** The narrowest a dragged column goes: the mock's floors (core.js `columns.floor`): 160 px for the identity column, 72 for the others. */
export function floorOf(fit: DataTableFit): number {
  return fit === 'id' ? 160 : 72;
}

/** The overrides with one width set. A new map every time: a drag that ends where it began is still a change the table must commit. */
export function withWidth(
  overrides: ReadonlyMap<string, number>,
  id: string,
  width: number,
): ReadonlyMap<string, number> {
  const next = new Map(overrides);
  next.set(id, width);
  return next;
}

export const NO_WIDTHS: ReadonlyMap<string, number> = new Map<string, number>();
