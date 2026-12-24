import { useMemo, useState } from 'react';
import { DataTable, type DataTableColumn, type DataTableSort } from '../DataTable';
import { MissingValue } from '../MissingValue';

/** One instant: for each series its value, `null` for a gap it reports, or `undefined` where it has no sample. */
export type ReadingRow = { readonly timeMs: number; readonly values: ReadonlyArray<number | null | undefined> };

type ReadingsTableProps = {
  readonly label: string;
  readonly rows: readonly ReadingRow[];
  readonly names: ReadonlyArray<{ readonly id: string; readonly label: string }>;
  readonly format: (value: number) => string;
  readonly timeText: (timeMs: number) => string;
  readonly maxHeight: number;
};

// Cells draw figures of one width and the table measures text with proportional ones: a zero is as wide as any, so no figure is cut in a narrow column.
const measured = (text: string) => text.replace(/\d/g, '0');
const keyOf = (row: ReadingRow) => String(row.timeMs);
const numberOf = (value: number | null | undefined) => (value === null || value === undefined || !Number.isFinite(value) ? undefined : value);

export function ReadingsTable({ label, rows, names, format, timeText, maxHeight }: ReadingsTableProps) {
  const [sort, setSort] = useState<DataTableSort>({ column: 'time', direction: 'ascending' });
  const columns = useMemo((): ReadonlyArray<DataTableColumn<ReadingRow>> => [
    { id: 'time', header: 'Time', fit: 'id', cell: (row) => timeText(row.timeMs), text: (row) => measured(timeText(row.timeMs)), sortKey: (row) => row.timeMs, sortKind: 'number' },
    ...names.map((name, index): DataTableColumn<ReadingRow> => {
      const textOf = (row: ReadingRow) => {
        const value = numberOf(row.values[index]);
        return value === undefined ? undefined : format(value);
      };

      return {
        id: `series:${name.id}`,
        header: name.label,
        fit: 'flex',
        align: 'end',
        // The layout's own rounding of the text, which the canvas does not have.
        trail: 2,
        cell: (row) => textOf(row) ?? <MissingValue name={row.values[index] === undefined ? 'No sample at this time' : 'No data'} />,
        text: (row) => measured(textOf(row) ?? '—'),
        sortKey: (row) => numberOf(row.values[index]),
        sortKind: 'number',
      };
    }),
  ], [names, format, timeText]);

  return <DataTable label={label} rows={rows} getRowKey={keyOf} columns={columns} sort={sort} onSortChange={setSort} rowsAreImmutable maxHeight={maxHeight} />;
}
