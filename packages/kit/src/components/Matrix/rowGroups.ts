import type { MatrixHeader } from './Matrix';

/** Source and displayed offsets differ only when a group has been folded to one disclosure row. */
type GroupRun = {
  readonly key: string | number;
  readonly source: number;
  readonly start: number;
  readonly end: number;
  readonly closed: boolean;
};
export type RowPlan = {
  readonly runs: readonly GroupRun[];
  readonly count: number;
  readonly grouped: boolean;
  readonly collapsed: ReadonlySet<string> | undefined;
};

export function planRows(
  rows: readonly MatrixHeader[],
  collapsed: ReadonlySet<string> | undefined,
): RowPlan {
  const runs: GroupRun[] = [];
  let count = 0;
  let ordinals: Map<string, number> | undefined;
  let ungrouped = 0;
  for (let i = 0; i < rows.length;) {
    const source = i;
    const id = rows.at(i++)!.group?.id;
    while (i < rows.length && rows[i]?.group?.id === id) {
      i++;
    }

    // A new page can replace the first member while its disclosure has focus. Key by the group, not its representative.
    // A group id may recur in non-adjacent runs; give each occurrence its own key independent of preceding row counts.
    let key: string | number;
    if (id === undefined) {
      key = ungrouped++;
    } else {
      ordinals ??= new Map();
      const occurrence = ordinals.get(id) ?? 0;
      ordinals.set(id, occurrence + 1);
      key = `${String(occurrence)}:${id}`;
    }

    const closed = id !== undefined && collapsed?.has(id) === true;
    const end = count + (closed ? 1 : i - source);
    runs.push({ key, source, start: count, end, closed });
    count = end;
  }

  return { runs, count, grouped: ordinals !== undefined, collapsed };
}

/** Go directly to the group that contains the first mounted index; scrolling must not scan the groups above it. */
export function runAt(runs: readonly GroupRun[], index: number): number {
  let low = 0;
  let high = runs.length;
  while (low < high) {
    const middle = Math.floor((low + high) / 2);
    if (runs.at(middle)!.end <= index) {
      low = middle + 1;
    } else {
      high = middle;
    }
  }

  return low;
}
