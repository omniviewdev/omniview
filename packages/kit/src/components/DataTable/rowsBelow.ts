// What a heading holds: the rows below it that can be ticked, at every level, whether they are shown or not.
import type { DataTableHeading, DataTableNest } from './types';

/** How the rows below a heading are read. One object for the table while nothing of it changes. */
export type Below<TRow> = {
  readonly getRowKey: (row: TRow) => string;
  readonly children: DataTableNest<TRow>['children'];
  readonly heading: (row: TRow) => DataTableHeading | undefined;
  readonly selectable: ((row: TRow) => boolean) | undefined;
};

/** Tells `visit` each row below `row` that can be ticked, until it answers false. A row that holds itself is not gone into again. */
function walkBelow<TRow>(
  row: TRow,
  key: string,
  below: Below<TRow>,
  visit: (row: TRow, key: string) => boolean,
): void {
  const above = new Set<string>();
  const go = (parent: TRow, id: string): boolean => {
    const rows = below.children(parent);
    if (rows === undefined || rows === 'loading' || above.has(id)) {
      return true;
    }

    above.add(id);
    for (const child of rows) {
      const childKey = below.getRowKey(child);
      if (
        (below.heading(child) === undefined &&
          below.selectable?.(child) !== false &&
          !visit(child, childKey)) ||
        !go(child, childKey)
      ) {
        return false;
      }
    }

    above.delete(id);
    return true;
  };

  go(row, key);
}

/** The rows a heading's box takes, each once however often it stands there. */
export function rowsBelow<TRow>(
  row: TRow,
  key: string,
  below: Below<TRow>,
): ReadonlyMap<string, TRow> {
  const found = new Map<string, TRow>();
  walkBelow(row, key, below, (child, childKey) => {
    found.set(childKey, child);
    return true;
  });
  return found;
}

/** Whether the rows below a heading are ticked; undefined where none can be. It reads no further than the first that differs. */
export function tickedBelow<TRow>(
  row: TRow,
  key: string,
  below: Below<TRow>,
  selected: ReadonlySet<string>,
): boolean | 'mixed' | undefined {
  let state: boolean | 'mixed' | undefined;
  walkBelow(row, key, below, (_, childKey) => {
    const on = selected.has(childKey);
    state = state === undefined || state === on ? on : 'mixed';
    // With nothing selected the first row is the answer for all.
    return state !== 'mixed' && selected.size > 0;
  });
  return state;
}
