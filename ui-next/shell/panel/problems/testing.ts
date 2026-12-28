import type { ToolBadge } from '../badge';
import { badgeOf, NOTHING, sameFixes } from './model';
import type { Condition, Problems, ProblemsSnapshot, Severity } from './types';
import { problemCount } from './words';

// A list of problems for the tests and probes of the tool's body, where the host's registry stands: what is said under a name replaces what was said under it, in the order a list of the host has, and a row that says
// what it said is the object it was.

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });
const RANK: Readonly<Record<Severity, number>> = { fatal: 0, error: 1, warning: 2, info: 3 };
const byText = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);

function compare(a: Condition, b: Condition): number {
  return (
    RANK[a.severity] - RANK[b.severity] ||
    collator.compare(a.source.name, b.source.name) ||
    (a.target === undefined || b.target === undefined
      ? Number(a.target === undefined) - Number(b.target === undefined)
      : collator.compare(a.target, b.target)) ||
    byText(a.key, b.key)
  );
}

const same = (a: Condition, b: Condition): boolean =>
  JSON.stringify({ ...a, fixes: undefined }) === JSON.stringify({ ...b, fixes: undefined }) &&
  sameFixes(a.fixes, b.fixes);

export type FakeProblems = Problems & {
  /** Replaces what is listed under `name`. */
  readonly say: (name: string, conditions: readonly Condition[]) => void;
  /** Changes what the list says besides its rows, as an answer of the host would. */
  readonly answer: (patch: Partial<ProblemsSnapshot>) => void;
  /** The searches asked for, the latest last. */
  readonly searched: string[];
  /** The folded rows asked to open or close, the latest last. */
  readonly toggled: string[];
  /** How often it was asked to read again. */
  readonly retried: () => number;
};

export function createProblems(): FakeProblems {
  const listeners = new Set<() => void>();
  const said = new Map<string, readonly Condition[]>();
  const searched: string[] = [];
  const toggled: string[] = [];
  let retries = 0;
  // A list that was read and holds nothing.
  let snapshot: ProblemsSnapshot = { ...NOTHING, loaded: true };

  const publish = (next: ProblemsSnapshot): void => {
    snapshot = next;
    for (const listener of [...listeners]) {
      if (listeners.has(listener)) {
        listener();
      }
    }
  };

  return {
    searched,
    toggled,
    toggle: (group) => {
      toggled.push(group);
    },
    showUnder: (group) => {
      toggled.push(group);
    },
    retried: () => retries,
    retry: () => {
      retries += 1;
    },
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    search: (query) => {
      searched.push(query);
      // The list answers at once.
      publish({ ...snapshot, query, answered: query });
    },
    answer: (patch) => {
      const unsureTotal = patch.unsureTotal ?? patch.unsure?.length ?? snapshot.unsureTotal;
      publish({
        ...snapshot,
        loaded: true,
        open: patch.total === undefined ? snapshot.open : patch.total - unsureTotal,
        ...patch,
        unsureTotal,
      });
    },
    say: (name, conditions) => {
      said.set(name, conditions);
      const held = new Map(snapshot.rows.map((row) => [row.key, row]));
      const rows = [...said.values()]
        .flat()
        .map((row) => {
          const before = held.get(row.key);
          return before !== undefined && same(before, row) ? before : row;
        })
        .sort(compare);
      if (
        snapshot.loaded &&
        rows.length === snapshot.rows.length &&
        rows.every((row, index) => row === snapshot.rows[index])
      ) {
        return;
      }

      const open = problemCount(rows);
      publish({ ...snapshot, loaded: true, rows, total: open, open });
    },
  };
}

/** What the window's own store says of the list for its tab, from the same rows: the worst of them is first. */
export function tabOf(problems: Problems): {
  readonly subscribe: Problems['subscribe'];
  readonly getSnapshot: () => { readonly badge: ToolBadge | undefined };
} {
  let snapshot: { readonly badge: ToolBadge | undefined } = { badge: undefined };
  return {
    subscribe: problems.subscribe,
    getSnapshot: () => {
      const { open, rows } = problems.getSnapshot();
      const badge = badgeOf(open, rows[0]?.severity ?? '');
      if (badge?.label !== snapshot.badge?.label) {
        snapshot = { badge };
      }

      return snapshot;
    },
  };
}
