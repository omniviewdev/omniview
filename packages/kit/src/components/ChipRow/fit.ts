// The arithmetic of a row of chips of one line: how many of them show whole before a `+N` chip says the rest. The row measures its items once (their natural widths) and reads the width of its box; these decide.

/** The room between two items, in px (`--ov-spacing-4`). */
export const GAP = 4;
/** The most room the `+N` chip takes, in px: a 16 px chip with up to two digits. */
export const MORE = 36;
/** The room it takes with one digit, which is all it needs in a row of fewer than ten. */
export const MORE_FEW = 30;
/** The least the last item that shows is cut to, in px: about eight characters of a chip with a glyph. It gives way down to this and no further, or the next item goes into the `+N` chip. */
export const LEAST = 80;

/** The least an only item is cut to, in px: its glyph and three letters. */
export const SLIVER = 48;

/**
 * How many of the items show, from the first: all of them when they fit, all of them with the last cut when the rest fit with `LEAST` for the last, else the most that fit whole beside the `+N` chip. Where not one does, the
 * first shows cut if it keeps `LEAST` (`SLIVER`, when it is the only one: a few letters of it say more than `+1`), and else every item is in the `+N` chip: a sliver of a chip says nothing. A box that has no width has not been measured: everything shows.
 */
export function shownOf(widths: readonly number[], room: number): number {
  const count = widths.length;
  if (room <= 0 || count === 0) {
    return count;
  }

  const whole = widths.reduce((sum, width) => sum + width, 0) + GAP * (count - 1);
  if (whole <= room) {
    return count;
  }

  const before = widths.slice(0, -1).reduce((sum, width) => sum + width + GAP, 0);
  if (before + LEAST <= room) {
    return count;
  }

  let used = 0;
  let shown = 0;
  for (const width of widths) {
    const next = used + (shown === 0 ? 0 : GAP) + width;
    if (next + GAP + (count < 10 ? MORE_FEW : MORE) > room) {
      break;
    }

    used = next;
    shown += 1;
  }

  return shown === 0 && room >= (count === 1 ? SLIVER : LEAST + GAP + MORE) ? 1 : shown;
}
