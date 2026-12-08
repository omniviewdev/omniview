// Time as the host and the kit hold it: an instant is a count of decimal microseconds since the Unix epoch, written as text (`GraphHistoryInstant`, the kit's `TimeInstant`), because a 64-bit count must never pass through a
// JavaScript number. The arithmetic here is in `bigint`; a caller converts at its edge. Pure.

/** Microseconds in each unit of the clock. */
export const MICROS = {
  millisecond: 1_000n,
  second: 1_000_000n,
  minute: 60_000_000n,
  hour: 3_600_000_000n,
  day: 86_400_000_000n,
} as const;

/** The largest count a signed 64-bit integer holds: the largest instant the host and the kit read. */
const LARGEST = (1n << 63n) - 1n;

/** Whole digits with no sign, no fraction and no leading zero ("0" is the epoch itself), at most 19 of them. */
const CANONICAL = /^(?:0|[1-9][0-9]{0,18})$/;

/** The count an instant names, or `undefined` for text that is not one: empty, signed, fractional, padded or too large. */
export function parseInstant(text: string): bigint | undefined {
  if (!CANONICAL.test(text)) {
    return undefined;
  }

  const count = BigInt(text);
  return count > LARGEST ? undefined : count;
}

/** The instant of a count. A count before the epoch is the epoch. */
export const instantOf = (count: bigint): string => (count < 0n ? 0n : count).toString();

/** The instant of a clock reading in milliseconds (`Date.now()`): whole milliseconds. */
export const instantFromMillis = (millis: number): string => instantOf(BigInt(Math.max(0, Math.trunc(millis))) * MICROS.millisecond);

/** The milliseconds of an instant, rounded down: what a `Date` takes. `NaN` for text that is not an instant. */
export function millisOf(instant: string): number {
  const count = parseInstant(instant);
  return count === undefined ? Number.NaN : Number(count / MICROS.millisecond);
}

export const maxInstant = (a: bigint, b: bigint): bigint => (a > b ? a : b);
export const minInstant = (a: bigint, b: bigint): bigint => (a < b ? a : b);
