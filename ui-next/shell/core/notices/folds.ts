/** How many unread messages of one kind have a line each. */
const APART = 3;

/** `pile`: what it may share a line with, as whoever told it, by which way, and how bad. Absent: nothing. */
type Told = { readonly id: string; readonly pile?: string | undefined; readonly unread: boolean };

/** The rows that share a pile, in their order. */
export function pilesOf<T>(
  rows: readonly T[],
  pileOf: (row: T) => string | undefined,
): ReadonlyMap<string, readonly T[]> {
  const piles = new Map<string, T[]>();
  for (const row of rows) {
    const pile = pileOf(row);
    if (pile !== undefined) {
      const held = piles.get(pile);
      if (held === undefined) {
        piles.set(pile, [row]);
      } else {
        held.push(row);
      }
    }
  }

  return piles;
}

/** Of each row that a list has had: the line that it shares, if it does. `kind` is set for one that came while the list was open. */
export type Folds = ReadonlyMap<
  string,
  { readonly line: string | undefined; readonly kind?: string }
>;

/**
 * Which rows take one line together. A list asks when it opens: what is unread of one kind takes one, where that is more than a few. It asks again with what it had, `before`, for the rows that came since: the first few of a
 * kind stand by themselves and the rest gather in one new line. So nothing that stands in an open list is folded away, and a flood pushes nothing down. `rows` has the newest first.
 */
export function foldsOf(rows: readonly Told[], before?: Folds): Folds {
  if (before === undefined) {
    const lines = new Map(
      [...pilesOf(rows, ({ pile, unread }) => (unread ? pile : undefined))]
        .filter(([, held]) => held.length > APART)
        .flatMap(([pile, held]) => held.map(({ id }) => [id, pile] as const)),
    );
    return new Map(rows.map(({ id }) => [id, { line: lines.get(id) }]));
  }

  const added = rows.filter(({ id }) => !before.has(id)).reverse();
  if (added.length === 0) {
    return before;
  }

  const next = new Map(before);
  const apart = new Map<string, number>();
  for (const { kind, line } of before.values()) {
    if (kind !== undefined && line === undefined) {
      apart.set(kind, (apart.get(kind) ?? 0) + 1);
    }
  }

  for (const { id, pile } of added) {
    const alone = pile === undefined ? 0 : (apart.get(pile) ?? 0);
    if (pile === undefined || alone < APART) {
      next.set(id, pile === undefined ? { line: undefined } : { line: undefined, kind: pile });
      if (pile !== undefined) {
        apart.set(pile, alone + 1);
      }
    } else {
      next.set(id, { line: `new|${pile}`, kind: pile });
    }
  }

  return next;
}
