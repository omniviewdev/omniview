/**
 * Time as the kit takes it.
 *
 * An instant is text: a count of decimal microseconds since the Unix epoch (1970-01-01T00:00:00Z), written without a sign, a
 * fraction or a leading zero, as in `"1764931338000000"`. It is text because a 64-bit count must never pass through a JavaScript
 * number, which holds whole numbers exactly only up to 2^53. The parts do their arithmetic in `bigint`; a caller converts at its
 * edge with `instantFromDate` and `dateFromInstant`, or with `BigInt` when it holds the count already.
 */
export type TimeInstant = string;

/** A stretch of time from one instant to a later one. */
export type TimeSpan = { readonly from: TimeInstant; readonly to: TimeInstant };

/** Microseconds in each unit of the clock. */
export const MICROS = {
  millisecond: 1_000n,
  second: 1_000_000n,
  minute: 60_000_000n,
  hour: 3_600_000_000n,
  day: 86_400_000_000n,
} as const;

/** The largest count a 64-bit signed integer holds: the largest instant the parts read. */
const LARGEST = (1n << 63n) - 1n;

/** Whole text of digits with no leading zero (the text "0" is the epoch itself), 19 digits at most. */
const CANONICAL = /^(?:0|[1-9][0-9]{0,18})$/;

/** The count the instant names, or `undefined` when the text is not an instant (empty, signed, fractional, padded, too large). */
export function parseInstant(text: string): bigint | undefined {
  if (typeof text !== 'string' || !CANONICAL.test(text)) {
    return undefined;
  }

  const count = BigInt(text);
  return count > LARGEST ? undefined : count;
}

/** The instant text of a count. A negative count (before the epoch) is not an instant and reads as the epoch. */
export function instantOf(count: bigint): TimeInstant {
  return (count < 0n ? 0n : count).toString();
}

/** The last instant before another: one microsecond earlier. `undefined` for the epoch itself, which nothing precedes, and for text that is not an instant. */
export function justBefore(instant: TimeInstant): TimeInstant | undefined {
  const count = parseInstant(instant);
  return count === undefined || count === 0n ? undefined : instantOf(count - 1n);
}

/**
 * The instant of a `Date`, to the millisecond (a `Date` holds no more). Throws a `RangeError` for an invalid date or one before the epoch:
 * pass `new Date()` as the caller's clock, never a value that was not checked.
 */
export function instantFromDate(date: Date): TimeInstant {
  const millis = date.getTime();
  if (!Number.isFinite(millis) || millis < 0) {
    throw new RangeError('The date is not an instant: it is invalid or before the epoch.');
  }

  return (BigInt(Math.trunc(millis)) * MICROS.millisecond).toString();
}

/**
 * The instant of a clock reading in milliseconds (`Date.now()`), whole milliseconds; a reading before the epoch is the epoch. Throws a `RangeError` for a reading that is not a finite number, as `instantFromDate` does for an invalid date.
 */
export function instantFromMillis(millis: number): TimeInstant {
  if (!Number.isFinite(millis)) {
    throw new RangeError(
      'The reading is not an instant: it is not a finite number of milliseconds.',
    );
  }

  return (BigInt(Math.max(0, Math.trunc(millis))) * MICROS.millisecond).toString();
}

/** The `Date` of an instant, rounded down to the millisecond. An invalid instant gives an invalid `Date`, as `new Date(NaN)` does. */
export function dateFromInstant(instant: TimeInstant): Date {
  const count = parseInstant(instant);
  return new Date(count === undefined ? Number.NaN : Number(count / MICROS.millisecond));
}

export const clamp = (value: bigint, low: bigint, high: bigint): bigint =>
  value < low ? low : value > high ? high : value;

export const min = (a: bigint, b: bigint): bigint => (a < b ? a : b);

export const max = (a: bigint, b: bigint): bigint => (a > b ? a : b);

/** `value` rounded to the nearest multiple of `quantum` (half up), for a non-negative value. */
export function roundTo(value: bigint, quantum: bigint): bigint {
  if (quantum <= 1n) {
    return value;
  }

  return ((value + quantum / 2n) / quantum) * quantum;
}
