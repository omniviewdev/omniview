// What stands in the row of places when it has no room for all: first the folders fold, the last of the row first, then whole units leave, those that hold no kept place first. Pure: the row measures, this decides. It is never told
// which place is chosen, so choosing one moves nothing.

export type FitUnit = {
  readonly id: string;
  /** Its width as it is, and folded where it is a folder. */
  readonly open: number;
  readonly shut?: number | undefined;
  /** What the person did with it by hand: folded, unfolded, or nothing. */
  readonly hand?: 'folded' | 'unfolded' | undefined;
  readonly kept: boolean;
  /** It leaves after all others: it is the way back. */
  readonly last?: boolean | undefined;
};

export type FitRoom = {
  /** The width there is for the units, the way to those that left, and the slot of the chosen place. */
  readonly width: number;
  readonly gap: number;
  /** The width of the way to those that left. */
  readonly more: number;
  /** The width of the slot in which a chosen place stands that is not to be seen. */
  readonly slot: number;
};

export type Fit = { readonly folded: ReadonlySet<string>; readonly gone: ReadonlySet<string> };

export function fitUnits(units: readonly FitUnit[], { width, gap, more, slot }: FitRoom): Fit {
  const folded = new Set(
    units.filter((unit) => unit.shut !== undefined && unit.hand === 'folded').map(({ id }) => id),
  );
  const gone = new Set<string>();
  const used = (): number => {
    const drawn = units
      .filter((unit) => !gone.has(unit.id))
      .reduce(
        (sum, unit) => sum + gap + ((folded.has(unit.id) ? unit.shut : undefined) ?? unit.open),
        0,
      );
    // A place that is folded away or left may be the chosen one: its slot is held from then on.
    return (
      drawn + (folded.size + gone.size > 0 ? slot + gap : 0) + (gone.size > 0 ? more + gap : 0)
    );
  };

  const last = [...units].reverse();
  for (const hand of [undefined, 'unfolded']) {
    for (const unit of last) {
      if (used() <= width) {
        return { folded, gone };
      }

      if (unit.hand === hand && unit.shut !== undefined && unit.shut < unit.open) {
        folded.add(unit.id);
      }
    }
  }

  const rankOf = (unit: FitUnit): number => (unit.last === true ? 2 : unit.kept ? 1 : 0);
  for (const rank of [0, 1, 2]) {
    for (const unit of last) {
      if (used() <= width) {
        return { folded, gone };
      }

      if (rankOf(unit) === rank) {
        gone.add(unit.id);
      }
    }
  }

  return { folded, gone };
}
