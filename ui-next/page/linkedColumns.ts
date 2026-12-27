import type { ColumnChooserColumn, DataTableColumn, DataTableLayout } from '@omniviewdev/kit';
import type { ReactNode } from 'react';

/**
 * The columns of a list that count what each row is linked to (`linked:<type>` in the person's layout). The list draws the ones the layout names and offers the rest in its Columns command; what a cell shows, and what is offered, is the
 * host's to read (`plugins/host/linkedColumns.ts`).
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
 * (`plugins/host/contributedColumns.tsx`).
 */
export const OFFERED_COLUMN = 'offer:';
