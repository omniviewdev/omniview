import { useEffect, useRef } from 'react';
import type { VirtualRow } from '../../table/useVirtualRows';
import type { NestEntry } from './useNestRows';
import type { SortedRow } from './useRowModel';

/** Whether the keys of the rows drawn now are those told last. Nothing is made to find out: the table's commits are compared row by row. */
function told<TRow>(
  last: readonly string[],
  rows: ReadonlyArray<SortedRow<TRow>>,
  items: readonly VirtualRow[] | undefined,
  nest: ReadonlyArray<NestEntry<TRow>> | undefined,
): boolean {
  const count = items?.length ?? rows.length;
  let at = 0;
  for (let position = 0; position < count; position++) {
    const index = items?.[position]?.index ?? position;
    const row = rows[index];
    // A line that stands for children on their way is no row.
    if (row === undefined || nest?.[index]?.loading === true) {
      continue;
    }

    if (last[at++] !== row.id) {
      return false;
    }
  }

  return at === last.length;
}

/** By the one who is told, the table that told it last: a table that goes says nothing after the one that replaced it has spoken. */
const latest = new WeakMap<
  (keys: readonly string[]) => void,
  { readonly current: readonly string[] }
>();

/** Says which rows the table has mounted (`DataTableProps.onDrawnRows`), once for each change of them. A table that nobody asks does nothing. */
export function useDrawnRows<TRow>(
  onDrawnRows: ((keys: readonly string[]) => void) | undefined,
  rows: ReadonlyArray<SortedRow<TRow>>,
  items: readonly VirtualRow[] | undefined,
  nest: ReadonlyArray<NestEntry<TRow>> | undefined,
) {
  const lastRef = useRef<readonly string[]>([]);
  // A table that goes draws no row: who holds something for the rows it drew is told so, once it is known to have gone and not only to have had its effects run again.
  const mountedRef = useRef(false);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      queueMicrotask(() => {
        if (
          !mountedRef.current &&
          lastRef.current.length > 0 &&
          onDrawnRows !== undefined &&
          latest.get(onDrawnRows) === lastRef
        ) {
          lastRef.current = [];
          onDrawnRows([]);
        }
      });
    };
  }, [onDrawnRows]);
  useEffect(() => {
    if (onDrawnRows === undefined || told(lastRef.current, rows, items, nest)) {
      return;
    }

    const keys: string[] = [];
    const count = items?.length ?? rows.length;
    for (let position = 0; position < count; position++) {
      const index = items?.[position]?.index ?? position;
      const row = rows[index];
      if (row !== undefined && nest?.[index]?.loading !== true) {
        keys.push(row.id);
      }
    }

    lastRef.current = keys;
    latest.set(onDrawnRows, lastRef);
    onDrawnRows(keys);
  }, [onDrawnRows, rows, items, nest]);
}
