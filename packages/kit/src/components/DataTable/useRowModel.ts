import {
  constructRow,
  rowSortingFeature,
  sortFn_alphanumeric,
  sortFn_basic,
  tableFeatures,
  useTable,
  type ColumnDef,
  type RowData,
  type RowModel,
  type SortingState,
  type Table,
  type TableFeatures,
  type TableOptions,
} from '@tanstack/react-table';
import { useCallback, useMemo } from 'react';
import { createAdaptiveSortedRowModel } from '../../table/adaptiveSortedRowModel';
import type { DataTableColumn, DataTableSort } from './types';

// The table registers only what a list uses (register T-16): sorting, with the adaptive sorted model. Selection, column visibility, widths,
// pinning and filtering are not TanStack's here: the caller owns selection and what is shown, the planner owns widths, and a filter is a
// function of the rows before they reach the table. An unused feature is a row model that never runs and a slice of state that is never
// compared.
const features = tableFeatures({
  rowSortingFeature,
  coreRowModel: flatRows,
  sortedRowModel: createAdaptiveSortedRowModel(),
});

// DataTable has no child rows. Keep only the last source order, never a cache indexed by historical IDs.
// TanStack rows own cached accessor values and source indexes: neither can survive a changed definition or a move.
function flatRows<F extends TableFeatures, T extends RowData>(table: Table<F, T>) {
  let model: RowModel<F, T> | undefined;
  let previous: TableOptions<F, T> | undefined;
  return () => {
    const options = table.options;
    const { data, columns, getRowId, meta } = options;
    const sameColumns =
      previous !== undefined &&
      (previous.columns === columns ||
        (previous.columns.length === columns.length &&
          previous.columns.every((column, index) => column === columns[index])));
    const compatible = sameColumns && previous?.getRowId === getRowId && previous?.meta === meta;
    if (model && compatible && previous?.data === data) {
      return model;
    }

    const reuse =
      compatible &&
      meta &&
      'dataTableImmutableRows' in meta &&
      meta.dataTableImmutableRows === true;
    const rows: RowModel<F, T>['rows'] = new Array(data.length);
    for (let index = 0; index < data.length; index++) {
      const original = data[index]!;
      const prior = reuse ? model?.rows[index] : undefined;
      const row =
        prior?.original === original
          ? prior
          : constructRow(table, table.getRowId(original, index), original, index, 0);
      rows[index] = row;
    }

    // Most windows and stable permutations never look up a row by ID. A lookup belongs to this snapshot only.
    let indexById: RowModel<F, T>['rowsById'] | undefined;
    previous = options;
    model = {
      rows,
      flatRows: rows,
      get rowsById() {
        if (indexById === undefined) {
          const index: RowModel<F, T>['rowsById'] = Object.create(null);
          for (const row of rows) {
            index[row.id] = row;
          }

          indexById = index;
        }

        return indexById;
      },
    };
    return model;
  };
}

// TanStack wants rows to be objects; the kit takes any row type and holds TanStack to the two members it reads back.
type Data = Record<string, unknown>;

/** A row of the sorted order: the caller's row and its key. A flat table's row keeps each sort key it has read (`getValue`), a nested one's does not. */
export type SortedRow<TRow> = {
  readonly id: string;
  readonly original: TRow;
  readonly getValue?: (column: string) => unknown;
};

function columnDef<TRow>(
  column: DataTableColumn<TRow>,
  sortKey: NonNullable<DataTableColumn<TRow>['sortKey']>,
): ColumnDef<typeof features, Data> {
  return {
    id: column.id,
    accessorFn: (row) => sortKey(row as TRow),
    // Text in natural order, so item-2 comes before item-10; numbers as numbers.
    sortFn: column.sortKind === 'number' ? sortFn_basic : sortFn_alphanumeric,
    // A missing value is last in either direction (design 13 D7).
    sortUndefined: 'last',
  };
}

// One definition for each column object the caller has given. The adaptive model carries the sorted order from one update to the next only
// while the accessor TanStack reads the sort by is the one the order was made with (`sameSortKey`), and a definition made again has another
// accessor. A list that is built again from the same columns (a column was added to it, or taken out) must therefore hand TanStack the
// definitions it already had. A column is immutable: it never changes under its definition.
const definitions = new WeakMap<WeakKey, ColumnDef<typeof features, Data>>();

function definitionOf<TRow>(
  column: DataTableColumn<TRow>,
  sortKey: NonNullable<DataTableColumn<TRow>['sortKey']>,
): ColumnDef<typeof features, Data> {
  let definition = definitions.get(column);
  if (definition === undefined) {
    definition = columnDef(column, sortKey);
    definitions.set(column, definition);
  }

  return definition;
}

/**
 * The rows in the order of the sort, as TanStack's row model gives them, with the adaptive sorted model underneath: it starts each sort from
 * the previous order, so a sparse update of rows that are replaced rather than changed costs near-linear work (T-15). `columns` are ALL the
 * columns the table declares, those the person hid too: TanStack drops a sort whose column it does not have, and a table sorted by a column that
 * is not shown (the sort stays the caller's) would lose its order at the next update.
 */
export function useRowModel<TRow>({
  rows,
  getRowKey,
  columns,
  sort,
  rowsAreImmutable,
}: {
  readonly rows: readonly TRow[];
  readonly getRowKey: (row: TRow) => string;
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  readonly sort: DataTableSort | undefined;
  readonly rowsAreImmutable: boolean;
}): ReadonlyArray<SortedRow<TRow>> {
  const sortable = useMemo(
    () =>
      columns.flatMap((column) =>
        column.sortKey === undefined ? [] : [definitionOf(column, column.sortKey)],
      ),
    [columns],
  );
  const column = sort?.column;
  const descending = sort?.direction === 'descending';
  const sorting = useMemo<SortingState>(
    () => (column === undefined ? [] : [{ id: column, desc: descending }]),
    [column, descending],
  );
  const meta = useMemo(() => ({ dataTableImmutableRows: rowsAreImmutable }), [rowsAreImmutable]);
  // TanStack types its data as a mutable array of objects and never writes to it.
  const getRowId = useCallback((row: Data) => getRowKey(row as TRow), [getRowKey]);
  const table = useTable({
    features,
    columns: sortable,
    data: rows as unknown as Data[],
    getRowId,
    state: { sorting },
    meta,
  });
  return table.getRowModel().rows as unknown as ReadonlyArray<SortedRow<TRow>>;
}
