import {
  ChooserPanel,
  ColumnChooser,
  type ColumnChooserColumn,
  type DataTableColumn,
  type DataTableLayout,
} from '@omniviewdev/kit';
import { createContext, useContext, useMemo } from 'react';
import type { ListFilterCatalog, ListFilterField } from '@omniviewdev/runtime/ui/pages/v1';
import { OFFERED_COLUMN } from './linkedColumns';
import styles from './ListPage.module.css';
import { ROW_BUTTON_LIMIT } from './pageButtons';
import type { OfferedRowButton } from './rowButtons';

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
  /** What columns of other owners were last called, by id: one that is no longer declared is still said by its name. */
  readonly names?: Readonly<Record<string, string>> | undefined;
  /** Columns of the page that this list cannot have, under a heading that says so, and why. */
  readonly without?:
    | {
        readonly heading: string;
        readonly reason: string;
        readonly columns: readonly ColumnChooserColumn[];
      }
    | undefined;
  /** Why a choice cannot be kept now; `undefined` when it can. */
  readonly reason: string | undefined;
};

/** The buttons a person can add to the rows of the list the seat stands in: the list provides them where it knows them, under the plugin's additions. */
export const OfferedButtonsContext = createContext<readonly OfferedRowButton[]>([]);

/** What the list that draws the seat tells it. Absent: the list keeps no choices of columns, and the seat is empty. */
export const ColumnsSeatContext = createContext<ColumnsSeatState | undefined>(undefined);

const NOTHING = (): void => undefined;

/** A column of another plugin that is gone and whose name was not kept (`offer:<plugin>/<offer>@<source>`): its own word and its plugin's id, never the whole id. */
function goneColumn(id: string): string | undefined {
  if (!id.startsWith(OFFERED_COLUMN)) {
    return undefined;
  }

  const [plugin, offer = ''] = id.slice(OFFERED_COLUMN.length).split('@')[0].split('/');
  return `${offer}, from ${plugin}`;
}

/** The row buttons, under the columns: the added ones in their order, then the ones that can be added. */
function RowButtons({
  seat,
  offered,
}: {
  readonly seat: ColumnsSeatState;
  readonly offered: readonly OfferedRowButton[];
}) {
  const layout = seat.layout;
  const added = layout?.rowButtons;
  const columns = useMemo(
    () =>
      offered
        .filter(({ id, listed }) => listed?.() !== false || added?.includes(id) === true)
        .map(({ id, label, icon, group }) => ({
          id,
          header: label,
          icon,
          group,
          defaultHidden: true as const,
        })),
    [offered, added],
  );
  return (
    <ChooserPanel
      label="Row buttons"
      noun="actions"
      columns={columns}
      layout={{ order: layout?.rowButtons }}
      disabledReason={seat.reason}
      chosen={{
        heading: 'Row buttons',
        limit: ROW_BUTTON_LIMIT,
        full: `${String(ROW_BUTTON_LIMIT)} at most`,
        missing: () => 'Not available',
      }}
      onLayoutChange={(next) => {
        seat.onLayoutChange?.({
          ...layout,
          rowButtons: next.order?.filter((id) => next.hidden?.includes(id) !== true) ?? [],
        });
      }}
    />
  );
}

export function ColumnsSeat() {
  const seat = useContext(ColumnsSeatContext);
  const offered = useContext(OfferedButtonsContext);
  return (
    <span data-ov-part="columns-slot" className={styles.seat}>
      {seat === undefined ? null : (
        <ColumnChooser
          label="Columns"
          columns={seat.columns}
          layout={seat.layout}
          onLayoutChange={seat.onLayoutChange ?? NOTHING}
          available={seat.available}
          missing={(id) =>
            seat.names && Object.hasOwn(seat.names, id) ? seat.names[id] : goneColumn(id)
          }
          disabledReason={seat.reason}
          below={
            seat.without !== undefined && seat.without.columns.length > 0 ? (
              <ChooserPanel
                label={seat.without.heading}
                noun="columns"
                columns={seat.without.columns.map((column) => ({
                  ...column,
                  group: seat.without?.heading,
                }))}
                disabledReason={seat.without.reason}
                onLayoutChange={NOTHING}
              />
            ) : offered.length === 0 && (seat.layout?.rowButtons?.length ?? 0) === 0 ? undefined : (
              <RowButtons seat={seat} offered={offered} />
            )
          }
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
  const fields = (
    catalog?.fields.filter((field): field is KeyedField<TRow> => field.kind === 'keyed') ?? []
  ).sort((a, b) => b.id.length - a.id.length);
  if (fields.length === 0 || declared.length === own.length) {
    return declared;
  }

  const ownIds = new Set(own.map((column) => column.id));
  return declared.map((column) => {
    const field = ownIds.has(column.id)
      ? undefined
      : fields.find((one) => column.id.startsWith(`${one.id}:`));
    return field === undefined ? column : { ...column, group: field.label };
  });
}
