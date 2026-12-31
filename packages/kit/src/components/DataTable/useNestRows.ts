// The rows of a nested table: each set of siblings in the order of the sort, walked by the tree's own walk into the list the table draws.
import { sortFn_alphanumeric, sortFn_basic } from '@tanstack/react-table';
import { useMemo } from 'react';
import { walk } from '../../tree/tree';
import type { DataTableColumn, DataTableNest, DataTableSort } from './types';

/** One line of a nested table: a row, or the placeholder of a row's children while they load (`original` is then the parent's row). */
export type NestEntry<TRow> = {
  readonly id: string;
  readonly original: TRow;
  readonly level: number;
  readonly parent: string | undefined;
  /** The entry of the parent: where the focus goes when this one goes. */
  readonly up: NestEntry<TRow> | undefined;
  readonly expandable: boolean;
  readonly expanded: boolean;
  readonly setSize: number;
  readonly position: number;
  readonly loading: boolean;
};

/** What was learned of one set of siblings: the array it was read from and the order it was put in. */
type Group<TRow> = {
  readonly rows: readonly TRow[];
  readonly column: DataTableColumn<TRow>;
  readonly descending: boolean;
  readonly ids: readonly string[];
  readonly values: readonly unknown[];
  /** The order the last sort of these rows started from. */
  readonly seed: readonly number[];
  readonly order: readonly number[];
  readonly sorted: readonly TRow[];
};

type Read = { value: unknown; readonly getValue: () => unknown };

function reader(): Read {
  const read: Read = { value: undefined, getValue: () => read.value };
  return read;
}

/**
 * The comparison TanStack's sorted model makes for a flat table (`useRowModel`), over values read once: its own sort functions, a missing
 * value last in either direction, and a tie in the order given.
 */
function comparer(values: readonly unknown[], id: string, numeric: boolean, descending: boolean) {
  const sort = (numeric ? sortFn_basic : sortFn_alphanumeric) as unknown as (
    a: Read,
    b: Read,
    id: string,
  ) => number;
  const left = reader();
  const right = reader();
  return (a: number, b: number): number => {
    left.value = values[a];
    right.value = values[b];
    if (left.value === undefined || right.value === undefined) {
      return left.value === right.value ? a - b : left.value === undefined ? 1 : -1;
    }

    const order = sort(left, right, id);
    return order === 0 ? a - b : descending ? -order : order;
  };
}

/** Where the rows of a changed array start from: the last order, by key, with what is new after it. */
function seedOf(
  ids: readonly string[],
  last: Pick<Group<unknown>, 'ids' | 'order'>,
): readonly number[] {
  const at = new Map(ids.map((id, index) => [id, index]));
  const seed: number[] = [];
  for (const from of last.order) {
    const id = last.ids[from]!;
    const index = at.get(id);
    if (index !== undefined) {
      seed.push(index);
      at.delete(id);
    }
  }

  seed.push(...at.values());
  // Siblings that share a key have one place in the map: start from the order given.
  return seed.length === ids.length ? seed : ids.map((_, index) => index);
}

/**
 * One set of siblings in order. A group whose keys and sort values are what they were keeps its order with no comparison; else the sort
 * starts from the last order, which the native sort finishes in near-linear time when few rows moved. Another sort of the same rows starts
 * where the last one did, as the flat table's does: that is what decides where values no comparison can order (NaN, mixed kinds) end up.
 */
function sortGroup<TRow>(
  rows: readonly TRow[],
  last: Group<TRow> | undefined,
  kept: boolean,
  getRowKey: (row: TRow) => string,
  column: DataTableColumn<TRow>,
  descending: boolean,
): Group<TRow> {
  const ids = rows.map(getRowKey);
  const values = rows.map((row) => column.sortKey?.(row));
  const sameSort = last?.column === column && last.descending === descending;
  const unchanged =
    sameSort &&
    last.ids.length === ids.length &&
    ids.every(
      (id, index) => id === last.ids[index] && Object.is(values[index], last.values[index]),
    );
  const seed =
    last === undefined
      ? ids.map((_, index) => index)
      : unchanged || (kept && last.rows === rows)
        ? last.seed
        : seedOf(ids, last);
  const order = unchanged
    ? last.order
    : [...seed].sort(comparer(values, column.id, column.sortKind === 'number', descending));

  return {
    rows,
    column,
    descending,
    ids,
    values,
    seed,
    order,
    sorted: order.map((index) => rows[index]!),
  };
}

/**
 * A function from the roots to the lines on screen, which remembers the order of the groups it has shown (and of no other). A new sort starts
 * from that order, as the flat table's does: it is what decides where values that no comparison can order (NaN, mixed kinds) end up.
 */
function createNest<TRow>(
  getRowKey: (row: TRow) => string,
  immutable: boolean,
  groupsFirst: boolean,
) {
  let groups = new Map<string | undefined, Group<TRow>>();
  let seen: readonly TRow[] | undefined;
  return (
    roots: readonly TRow[],
    children: DataTableNest<TRow>['children'],
    open: ReadonlySet<string>,
    column: DataTableColumn<TRow> | undefined,
    descending: boolean,
  ): ReadonlyArray<NestEntry<TRow>> => {
    // Rows that may be changed in place say nothing by keeping an array: a new list of roots reads everything again, as the flat table does.
    const kept = immutable || seen === roots;
    seen = roots;
    const next = new Map<string | undefined, Group<TRow>>();
    const out: Array<NestEntry<TRow>> = [];
    // The last entry of each level: the parent of what comes under it.
    const path: Array<NestEntry<TRow>> = [];
    // One set of siblings in the sort's order, sorted once for each pass.
    const ordered = (siblings: readonly TRow[], parent: string | undefined): Group<TRow> => {
      const done = next.get(parent);
      if (done?.rows === siblings) {
        return done;
      }

      const last = groups.get(parent);
      const group =
        kept && last?.rows === siblings && last.column === column && last.descending === descending
          ? last
          : sortGroup(siblings, last, kept, getRowKey, column!, descending);
      next.set(parent, group);
      return group;
    };
    // The roots that head others, by the first row of each in the sort; then the roots that head none.
    const gathered = (list: readonly TRow[]): readonly TRow[] => {
      const heads: TRow[] = [];
      const firsts: unknown[] = [];
      const leaves: TRow[] = [];
      for (const root of list) {
        const under = children(root);
        if (under === undefined || under === 'loading' || under.length === 0) {
          leaves.push(root);
        } else {
          heads.push(root);
          firsts.push(column!.sortKey?.(ordered(under, getRowKey(root)).sorted[0]!));
        }
      }

      const compare = comparer(firsts, column!.id, column!.sortKind === 'number', descending);
      const order = heads.map((_, index) => index).sort(compare);
      return [...order.map((index) => heads[index]!), ...ordered(leaves, undefined).sorted];
    };
    walk<TRow>(roots, open, {
      id: getRowKey,
      children,
      order:
        column === undefined
          ? undefined
          : (siblings, parent) =>
              groupsFirst && parent === undefined
                ? gathered(siblings)
                : ordered(siblings, parent).sorted,
      row: (original, id, level, parent, expandable, expanded, setSize, position) => {
        const entry: NestEntry<TRow> = {
          id,
          original,
          level,
          parent,
          up: path[level - 2],
          expandable,
          expanded,
          setSize,
          position,
          loading: false,
        };
        path[level - 1] = entry;
        out.push(entry);
      },
      loading: (id, level) => {
        const up = path[level - 1]!;
        out.push({
          id: `${id}\u0000loading`,
          original: up.original,
          level: level + 1,
          parent: id,
          up,
          expandable: false,
          expanded: false,
          setSize: 1,
          position: 1,
          loading: true,
        });
      },
    });
    groups = next;
    return out;
  };
}

/** The rows in the order a table with this sort draws them, for what draws the same rows another way (cards). The rows as given where no column of that name sorts. */
export function sortRows<TRow>(
  rows: readonly TRow[],
  columns: ReadonlyArray<DataTableColumn<TRow>>,
  sort: DataTableSort | undefined,
): readonly TRow[] {
  const column = columns.find(
    (candidate) => candidate.id === sort?.column && candidate.sortKey !== undefined,
  );
  if (column === undefined) {
    return rows;
  }

  const values = rows.map((row) => column.sortKey?.(row));
  const compare = comparer(
    values,
    column.id,
    column.sortKind === 'number',
    sort?.direction === 'descending',
  );
  return rows
    .map((_, index) => index)
    .sort(compare)
    .map((index) => rows[index]!);
}

/** The lines of a nested table, or undefined for a flat one. */
export function useNestRows<TRow>({
  rows,
  nest,
  getRowKey,
  columns,
  sort,
  rowsAreImmutable,
}: {
  readonly rows: readonly TRow[];
  readonly nest: DataTableNest<TRow> | undefined;
  readonly getRowKey: (row: TRow) => string;
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  readonly sort: DataTableSort | undefined;
  readonly rowsAreImmutable: boolean;
}): ReadonlyArray<NestEntry<TRow>> | undefined {
  const column =
    sort === undefined
      ? undefined
      : columns.find(
          (candidate) => candidate.id === sort.column && candidate.sortKey !== undefined,
        );
  const descending = sort?.direction === 'descending';
  const children = nest?.children;
  const groupsFirst = nest?.groupsFirst === true;
  // A table that stops nesting forgets the order of its groups, as the flat one does of its rows while it has none.
  const flat = children === undefined;
  const lines = useMemo(
    () => (flat ? undefined : createNest(getRowKey, rowsAreImmutable, groupsFirst)),
    [flat, getRowKey, rowsAreImmutable, groupsFirst],
  );
  const open = nest?.open;
  return useMemo(
    () =>
      lines === undefined || children === undefined || open === undefined
        ? undefined
        : lines(rows, children, open, column, descending),
    [lines, rows, children, open, column, descending],
  );
}
