import { ColumnChooser, type ColumnChooserColumn, type DataTableColumn, type DataTableLayout } from '@omniviewdev/kit';
import { createContext, useContext } from 'react';
import type { ListFilterCatalog, ListFilterField } from '@omniviewdev/runtime/ui/pages/v1';
import styles from './ListPage.module.css';

// The seat of the Columns command, at the end of the toolbar lane (`ListPage.tsx`, `COLUMNS_SLOT`). The lane is drawn by the filter bar, which the page makes before it knows the table's columns, so the seat is one constant element and
// the command it holds reads what it needs from the list that draws it: the table's columns, the person's layout, how to change it and where the rows could offer more.

/** Why the person cannot change the columns now: the store of their choices has not answered yet, or cannot be read. The command stays a Tab stop and opens, and says so. */
const LOADING = 'Column choices are loading';
const UNREADABLE = 'Column choices could not be read';

/** The reason the person cannot change the columns, for a list whose store gives no way to write (`onLayoutChange` is `undefined`): its answer is late, or it cannot be read. */
export function columnsReason(unreadable: boolean): string {
  return unreadable ? UNREADABLE : LOADING;
}

export type ColumnsSeatState = {
  /** The columns the table declares, those the person hid included, with the field columns filed under the label of their field. */
  readonly columns: readonly ColumnChooserColumn[];
  readonly layout: DataTableLayout | undefined;
  /** What the table calls for a change of layout; `undefined` while a choice cannot be kept (then `reason` says why). */
  readonly onLayoutChange: ((next: DataTableLayout) => void) | undefined;
  /** The columns the rows could offer, asked when the chooser opens. */
  readonly available: () => readonly ColumnChooserColumn[];
  /** Why a choice cannot be kept now; `undefined` when it can. */
  readonly reason: string | undefined;
};

/** What the list that draws the seat tells it. Absent: the list keeps no choices of columns, and the seat is empty. */
export const ColumnsSeatContext = createContext<ColumnsSeatState | undefined>(undefined);

const NOTHING = (): void => undefined;

export function ColumnsSeat() {
  const seat = useContext(ColumnsSeatContext);
  return (
    <span data-ov-part="columns-slot" className={styles.seat}>
      {seat === undefined ? null : (
        <ColumnChooser
          label="Columns"
          columns={seat.columns}
          layout={seat.layout}
          onLayoutChange={seat.onLayoutChange ?? NOTHING}
          available={seat.available}
          disabledReason={seat.reason}
        />
      )}
    </span>
  );
}

type KeyedField<TRow> = Extract<ListFilterField<TRow>, { readonly kind: 'keyed' }>;

/**
 * The columns of the table as the chooser lists them: the page's own, as they are, and each field column (one the person chose from a keyed field, named `<field>:<key>`) filed under the label of its field, the same heading the chooser's
 * offered keys are under. The field with the longest id that starts a column's id owns it, as the table's own reading of the id does.
 */
export function chooserColumns<TRow>(
  declared: ReadonlyArray<DataTableColumn<TRow>>,
  own: ReadonlyArray<DataTableColumn<TRow>>,
  catalog: ListFilterCatalog<TRow> | undefined,
): readonly ColumnChooserColumn[] {
  const fields = (catalog?.fields.filter((field): field is KeyedField<TRow> => field.kind === 'keyed') ?? []).sort((a, b) => b.id.length - a.id.length);
  if (fields.length === 0 || declared.length === own.length) {
    return declared;
  }

  const ownIds = new Set(own.map((column) => column.id));
  return declared.map((column) => {
    const field = ownIds.has(column.id) ? undefined : fields.find((one) => column.id.startsWith(`${one.id}:`));
    return field === undefined ? column : { ...column, group: field.label };
  });
}
