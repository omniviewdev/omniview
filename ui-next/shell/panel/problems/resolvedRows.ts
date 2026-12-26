import type { Condition, ResolvedSnapshot } from './types';
import { RESOLVED_LABEL } from './words';

// What resolved as rows of the table of problems: one row that heads it, closed at first, with the resolved ones and then one row for each connection that was not read under it, and the times of that one under it.

export const RESOLVED_GROUP = 'resolved';

const EMPTY: ResolvedSnapshot = { rows: [], total: 0, gaps: [], since: '', unseen: '', open: false };
/** What a table with no such list reads. */
export const NOTHING_RESOLVED = { subscribe: (): (() => void) => () => undefined, getSnapshot: (): ResolvedSnapshot => EMPTY };

const lineRow = (key: string, label: string, line: string): Condition => ({ key, severity: 'info', label, title: label, source: { id: '', name: '' }, target: undefined, subject: undefined, line });

export type ResolvedTree = { readonly head: Condition; readonly children: (row: Condition) => readonly Condition[] | undefined };

/** Nothing while nothing resolved and everything was read. */
export function resolvedTree({ rows, total, gaps, since }: ResolvedSnapshot): ResolvedTree | undefined {
  if (total === 0 && gaps.length === 0) {
    return undefined;
  }

  const head = lineRow(RESOLVED_GROUP, RESOLVED_LABEL, `${total === 0 ? '' : `${String(total)} \u00b7 `}since ${since}`);
  const under = new Map<string, readonly Condition[]>();
  const lines = gaps.map((gap) => {
    const key = `gap:${gap.key}`;
    // One time is said by its line already.
    if (gap.spans.length > 1) {
      under.set(key, gap.spans.map((span) => lineRow(`${key}:${span}`, span, '')));
    }

    return lineRow(key, gap.connection, gap.summary);
  });
  under.set(RESOLVED_GROUP, [...rows, ...lines]);
  return { head, children: (row) => under.get(row.key) };
}
