import { useEffect } from 'react';
import type { ColumnsApi } from './harness';

/** Tell the harness what this column variant offers the runner (`window.__bench.columns`) and turn on the horizontal scroll recording, which no other variant pays for. */
export function useColumnsApi(api: ColumnsApi) {
  useEffect(() => {
    window.__bench.columns = api;
    window.__bench.recordHorizontal = true;
  }, [api]);
}

/** The header cell of a column, for a table whose cells do not say which column they are (the built kit's and the old table's): by position among the cells of the header row. */
export function headerAt(position: number): HTMLElement | null {
  return document.querySelectorAll<HTMLElement>('[data-bench-scroller] thead th')[position] ?? null;
}
