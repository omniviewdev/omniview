import type { ColumnChooserColumn, DataTableColumn, DataTableLayout } from '@omniviewdev/kit';
import type { ReactNode } from 'react';

/**
 * The columns of a list that count what each row is linked to (`linked:<type>` in the person's layout). The list draws the ones the layout names and offers the rest in its Columns command; what a cell shows, and what is offered, is the
 * host's to read (`plugins/host/detail/linkedColumns.ts`).
 */
export type LinkedColumns<TRow> = {
  readonly columns: (layout: DataTableLayout | undefined) => ReadonlyArray<DataTableColumn<TRow>>;
  readonly offered: () => readonly ColumnChooserColumn[];
  /** Drawn by the list beside its table: what keeps the cells current. It draws nothing. */
  readonly follower: ReactNode;
  /** The list's Refresh, which reads what the cells show again with the rows. */
  readonly refreshing: (rows: () => Promise<void>) => () => Promise<void>;
};

export const LINKED_COLUMN = 'linked:';

/**
 * A column that another plugin adds to the list's type (`offer:<plugin>/<offer>@<source>` in the person's layout): the kind of its source is part of the id, so that a person's tick is of that kind and no other. It is made with the linked columns' shape
 * (`plugins/host/detail/contributedColumns.tsx`).
 */
export const OFFERED_COLUMN = 'offer:';

/**
 * The lane of marks: what the checks found on each row (`plugins/host/detail/rowMarks.tsx`). It is one narrow column that a person ticks, and it stands straight after the name wherever their layout says it does.
 */
export const MARKS_COLUMN = 'mark:problems';
export const MARKS_WIDTH = 28;

/** `layout` with the lane straight after `name`, the list's first column. */
export function laned(
  layout: DataTableLayout | undefined,
  name: string | undefined,
): DataTableLayout | undefined {
  if (layout?.order?.includes(MARKS_COLUMN) !== true) {
    return layout;
  }

  const order = layout.order.filter((id) => id !== MARKS_COLUMN);
  order.splice(name === undefined ? 0 : order.indexOf(name) + 1, 0, MARKS_COLUMN);
  return { ...layout, order };
}

/** `columns` with the lane straight after the first: a column that a saved layout does not know joins after the one declared before it, which is then never the name while the lane is there. */
export function laneFirst<TColumn extends { readonly id: string }>(
  columns: readonly TColumn[],
): readonly TColumn[] {
  const at = columns.findIndex((column) => column.id === MARKS_COLUMN);
  return at > 1
    ? [...columns.slice(0, 1), columns[at], ...columns.slice(1, at), ...columns.slice(at + 1)]
    : columns;
}
