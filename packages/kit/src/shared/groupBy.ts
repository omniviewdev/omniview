/**
 * What a group adds up to, when a part may not be known: `value` is what the known parts give (`undefined` when none is known) and
 * `unknown` counts the parts that are not. A value with `unknown` above zero is a partial one and is said as such ("at least 12"),
 * never as the whole.
 */
export type Aggregated<TValue> = { readonly value: TValue | undefined; readonly unknown: number };

/** Reads one figure from the rows of a group. Made by `sum`, `max`, `min`, `count` and `worst`. */
export type Aggregate<TRow, TResult> = (rows: readonly TRow[]) => TResult;

export type Group<TRow, TValues> = {
  readonly key: string;
  /** The rows of the group, in the order they were given. Group them again for the level under this one. */
  readonly rows: readonly TRow[];
  readonly values: TValues;
};

/** A missing figure is unknown, and so is a number that is none: never a zero. */
function reduce<TRow, TValue>(
  read: (row: TRow) => TValue | undefined,
  pick: (held: TValue, next: TValue) => TValue,
): Aggregate<TRow, Aggregated<TValue>> {
  return (rows) => {
    let value: TValue | undefined;
    let unknown = 0;
    for (const row of rows) {
      const next = read(row);
      if (next === undefined || Number.isNaN(next)) {
        unknown += 1;
      } else {
        value = value === undefined ? next : pick(value, next);
      }
    }

    return { value, unknown };
  };
}

export const sum = <TRow>(
  read: (row: TRow) => number | undefined,
): Aggregate<TRow, Aggregated<number>> => reduce(read, (held, next) => held + next);
export const max = <TRow>(
  read: (row: TRow) => number | undefined,
): Aggregate<TRow, Aggregated<number>> => reduce(read, (held, next) => Math.max(held, next));
export const min = <TRow>(
  read: (row: TRow) => number | undefined,
): Aggregate<TRow, Aggregated<number>> => reduce(read, (held, next) => Math.min(held, next));
export const count =
  <TRow>(): Aggregate<TRow, number> =>
  (rows) =>
    rows.length;

/**
 * The worst state of a group. `order` names every state from the worst to the best; a state it does not name is unknown, like a missing
 * one. With `unknown` above zero, a row that is not known may be worse than `value`.
 */
export function worst<TRow, TState extends string>(
  read: (row: TRow) => TState | undefined,
  order: readonly TState[],
): Aggregate<TRow, Aggregated<TState>> {
  const rank = new Map(order.map((state, index) => [state, index]));
  return reduce(
    (row) => {
      const state = read(row);
      return state !== undefined && rank.has(state) ? state : undefined;
    },
    (held, next) => (rank.get(next)! < rank.get(held)! ? next : held),
  );
}

/**
 * The rows in groups, in the order their first row comes, each with its figures.
 *
 * There is no average. The average of the averages of groups is not the average of their rows, and a part that is not known leaves an
 * average with no meaning that can be said beside it. Show two sums (a total and a count) and divide where you show them.
 */
export function groupBy<
  TRow,
  TAggregates extends Readonly<Record<string, Aggregate<TRow, unknown>>>,
>(
  rows: readonly TRow[],
  key: (row: TRow) => string,
  aggregates: TAggregates,
): Array<Group<TRow, { readonly [Name in keyof TAggregates]: ReturnType<TAggregates[Name]> }>> {
  const grouped = new Map<string, TRow[]>();
  for (const row of rows) {
    const name = key(row);
    const held = grouped.get(name);
    if (held === undefined) {
      grouped.set(name, [row]);
    } else {
      held.push(row);
    }
  }

  const figures = Object.entries(aggregates);
  return Array.from(grouped, ([name, held]) => ({
    key: name,
    rows: held,
    values: Object.fromEntries(figures.map(([figure, aggregate]) => [figure, aggregate(held)])) as {
      readonly [Name in keyof TAggregates]: ReturnType<TAggregates[Name]>;
    },
  }));
}
