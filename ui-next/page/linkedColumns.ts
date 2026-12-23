import type { ColumnChooserColumn, DataTableColumn, DataTableLayout } from '@omniviewdev/kit';

/**
 * The columns of a list that count what each row is linked to (`linked:<type>` in the person's layout). The list draws the ones the layout names and offers the rest in its Columns command; what a cell shows, and what is offered, is the
 * host's to read (`plugins/host/linkedColumns.ts`).
 */
export type LinkedColumns<TRow> = {
  readonly columns: (layout: DataTableLayout | undefined) => ReadonlyArray<DataTableColumn<TRow>>;
  readonly offered: () => readonly ColumnChooserColumn[];
};

export const LINKED_COLUMN = 'linked:';
