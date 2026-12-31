import { createContext } from 'react';

// The drawn width of a column that draws its own header (`DataTableColumn.head`), for what stands in its cells: one source for the header
// and the cells. It changes when the plan does; a drag of the column's edge is not a render, and what fills the cell stretches with it.

/** The widths the table draws, by column id. */
export const ColumnWidths = createContext<ReadonlyMap<string, number> | undefined>(undefined);

/** The column a cell is of and the key of its row; given only to the cells of a column with a `head`. */
export const CellColumn = createContext<readonly [column: string, row: string] | undefined>(
  undefined,
);

/** Whether a cell stands in a table, whose columns have the width they were given. */
export const InTable = createContext(false);
