import { useMemo, useState } from 'react';
import { resolveColumns } from './resolveColumns';
import type { DataTableColumn, DataTableLayout } from './types';

/**
 * The columns the table draws: the declared ones as the person's layout chooses them. The list is the one the table drew last for as long as the
 * choice is the same: a row is memoized on its `columns`, so a layout that is a new object (a width changed, a store answered with what it
 * held) must not hand the rows a new list. The list is read in the first render, not after an effect: a column that is hidden never mounts (T-17).
 */
export function useVisibleColumns<TRow>(
  columns: ReadonlyArray<DataTableColumn<TRow>>,
  layout: DataTableLayout | undefined,
): ReadonlyArray<DataTableColumn<TRow>> {
  const [kept, setKept] = useState(() => resolveColumns(columns, layout));
  const visible = useMemo(() => resolveColumns(columns, layout, kept), [columns, layout, kept]);
  // A new choice replaces what is kept, in this render: the table then renders again before anything below it does (React's way to derive state
  // from what the last render had), and the render after it finds the same list again.
  if (visible !== kept) {
    setKept(visible);
  }

  return visible;
}
