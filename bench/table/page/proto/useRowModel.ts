// FORK of packages/kit/src/components/DataTable/useRowModel.ts at 9b0c1155b, for the resize prototypes of bench/table. What differs:
//   - with `sizing` (strategy P-C, TanStack's own column resizing) the table also registers `columnSizingFeature` and
//     `columnResizingFeature`, has a column definition for EVERY column (a column that cannot be sorted still has a width) and is subscribed
//     to no state at all (`useTable(options, () => null)`, the documented pattern: the component renders when its props change, never
//     for a step of a drag);
//   - the table is returned beside the rows, for the handle.
// Without `sizing` it is the kit's, line for line.
import {
  columnResizingFeature,
  columnSizingFeature,
  rowSortingFeature,
  sortFn_alphanumeric,
  sortFn_basic,
  tableFeatures,
  useTable,
  type ColumnDef,
  type SortingState,
} from '@tanstack/react-table';
import { useMemo } from 'react';
import type {
  DataTableColumn,
  DataTableSort,
} from '../../../../packages/kit/src/components/DataTable/types';
import { createAdaptiveSortedRowModel } from '../../../../packages/kit/src/table/adaptiveSortedRowModel';
import { floorOf, MAX_WIDTH } from './widths';

const sortFeatures = tableFeatures({
  rowSortingFeature,
  sortedRowModel: createAdaptiveSortedRowModel(),
});
const sizedFeatures = tableFeatures({
  rowSortingFeature,
  columnSizingFeature,
  columnResizingFeature,
  sortedRowModel: createAdaptiveSortedRowModel(),
});
type Features = typeof sizedFeatures;

// TanStack wants rows to be objects; the kit takes any row type and holds TanStack to the two members it reads back.
type Data = Record<string, unknown>;

/** A row of the sorted order: the caller's row and its key. */
export type SortedRow<TRow> = { readonly id: string; readonly original: TRow };

function columnDef<TRow>(
  column: DataTableColumn<TRow>,
  sizing: boolean,
): ColumnDef<Features, Data> {
  const sortKey = column.sortKey;
  return {
    id: column.id,
    ...(sortKey === undefined
      ? { enableSorting: false }
      : { accessorFn: (row: Data) => sortKey(row as TRow) }),
    // Text in natural order, so item-2 comes before item-10; numbers as numbers.
    sortFn: column.sortKind === 'number' ? sortFn_basic : sortFn_alphanumeric,
    // A missing value is last in either direction (design 13 D7).
    sortUndefined: 'last',
    ...(sizing ? { minSize: floorOf(column.fit), maxSize: MAX_WIDTH } : {}),
  };
}

const selectNothing = () => null;

export function useRowModel<TRow>({
  rows,
  getRowKey,
  columns,
  sort,
  rowsAreImmutable,
  sizing,
}: {
  readonly rows: readonly TRow[];
  readonly getRowKey: (row: TRow) => string;
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  readonly sort: DataTableSort | undefined;
  readonly rowsAreImmutable: boolean;
  readonly sizing: boolean;
}) {
  const definitions = useMemo(
    () =>
      columns.flatMap((column) =>
        sizing || column.sortKey !== undefined ? [columnDef(column, sizing)] : [],
      ),
    [columns, sizing],
  );
  const column = sort?.column;
  const descending = sort?.direction === 'descending';
  const sorting = useMemo<SortingState>(
    () => (column === undefined ? [] : [{ id: column, desc: descending }]),
    [column, descending],
  );
  const meta = useMemo(() => ({ dataTableImmutableRows: rowsAreImmutable }), [rowsAreImmutable]);
  // The features are chosen once for the life of the table (`useTable` reads them when it makes the instance).
  const table = useTable(
    {
      features: sizing ? sizedFeatures : (sortFeatures as unknown as Features),
      columns: definitions,
      data: rows as unknown as Data[],
      getRowId: (row) => getRowKey(row as TRow),
      state: { sorting },
      meta,
      ...(sizing ? { columnResizeMode: 'onChange' as const } : {}),
    },
    sizing ? selectNothing : undefined,
  );
  return { rows: table.getRowModel().rows as unknown as ReadonlyArray<SortedRow<TRow>>, table };
}
