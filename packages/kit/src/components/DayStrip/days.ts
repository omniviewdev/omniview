import { civilMillis, civilOf, instantOfCivil } from '../TimeAxis/zone';

const DAY = 86_400_000;

export type Days = {
  /** The first instant of each day, oldest first, and of the day after the last. A day of a clock change is 23 or 25 hours long. */
  readonly starts: readonly number[];
  /** Each day as a count of days since 1970 on the wall calendar, for its words. */
  readonly numbers: readonly number[];
};

const kept = new Map<string, Days>();

/** The first instant of a day. Where midnight is skipped or comes twice, `instantOfCivil` may answer the day before or the second midnight. */
function startOf(day: number, timeZone: string): number {
  let at = instantOfCivil(day * DAY, timeZone);
  while (civilMillis(civilOf(at, timeZone)) < day * DAY) {
    at += 900_000;
  }

  // Where midnight comes twice, the day starts at its first.
  while (civilMillis(civilOf(at - 900_000, timeZone)) >= day * DAY) {
    at -= 900_000;
  }

  return at;
}

/** The `days` calendar days of `timeZone` that end with the day of `end`. Every row of a table asks for the same ones, so they are kept. */
export function daysUntil(end: number, days: number, timeZone: string): Days {
  const civil = civilOf(end, timeZone);
  const last = Date.UTC(civil.year, civil.month - 1, civil.day) / DAY;
  const key = `${timeZone} ${String(last)} ${String(days)}`;
  let found = kept.get(key);
  if (found === undefined) {
    const numbers = Array.from({ length: days }, (_, index) => last - days + 1 + index);
    found = { numbers, starts: [...numbers, last + 1].map((day) => startOf(day, timeZone)) };
    if (kept.size >= 16) {
      kept.clear();
    }

    kept.set(key, found);
  }

  return found;
}

/** The place of an instant among the days; -1 when it is in none. */
export function dayOf({ starts }: Days, instant: number): number {
  let low = 0;
  let high = starts.length - 1;
  if (!(instant >= starts[0]! && instant < starts[high]!)) {
    return -1;
  }

  while (high - low > 1) {
    const middle = (low + high) >> 1;
    if (instant < starts[middle]!) {
      high = middle;
    } else {
      low = middle;
    }
  }

  return low;
}
