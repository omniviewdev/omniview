/** The multiples of a power of ten that an axis steps by: 1, 2 and 5. */
const STEPS = [1, 2, 5] as const;

/**
 * The ticks of an axis from `from` to `to`: the multiples of the smallest step of 1, 2 or 5 times a power of ten that gives `max` ticks or fewer, so that a tick is always a round number and a short axis is never crowded or bare: every range has three to five ticks.
 * Each value is computed from the whole number of steps and one division, so that 0.3 is 0.3 and never 0.30000000000000004. A range that is not one (equal ends, an end that is not a number) has no tick.
 */
export function niceTicks(from: number, to: number, max = 5): number[] {
  if (!Number.isFinite(from) || !Number.isFinite(to) || !(to > from)) {
    return [];
  }

  const range = to - from;
  for (let exponent = Math.floor(Math.log10(range)) - 2; ; exponent += 1) {
    for (const multiple of STEPS) {
      // A negative exponent divides, so that 5 / 10 is the double nearest 0.5 and not 5 * 0.1.
      const scale = 10 ** Math.abs(exponent);
      const valueOf = (count: number) =>
        exponent < 0 ? (count * multiple) / scale : count * multiple * scale;
      const step = valueOf(1);
      const first = Math.ceil(from / step - 1e-9);
      const last = Math.floor(to / step + 1e-9);
      if (last - first + 1 <= max) {
        return Array.from({ length: Math.max(0, last - first + 1) }, (_, index) =>
          valueOf(first + index),
        );
      }
    }
  }
}

/** The most ticks that a caller's own distance may give. */
const MOST = 7;

/** Ticks at the distance the caller gives, from the start on. Nothing where it gives none, or more than a narrow axis can label. */
export function evenTicks(
  from: number,
  to: number,
  every: number | undefined,
): number[] | undefined {
  const count =
    every !== undefined && every > 0 ? Math.floor((to - from) / every + 1e-9) + 1 : Number.NaN;
  return count >= 1 && count <= MOST
    ? Array.from({ length: count }, (_, index) => from + index * every!)
    : undefined;
}
