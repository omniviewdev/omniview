/**
 * The words of a time, in the product's voice: `Dec 2, 14:20:07`, `4 d 21 h ago`, `13 h 45 min`. A 24-hour clock and abbreviated
 * month names, in English like the rest of the kit; the zone is always the one the caller picked, and the year appears only when it
 * is not the year of the reference time.
 */
import { MICROS } from './instant';
import { civilOf, zoneAbbreviation, type Civil } from './zone';

export const MONTHS = [
  'Jan',
  'Feb',
  'Mar',
  'Apr',
  'May',
  'Jun',
  'Jul',
  'Aug',
  'Sep',
  'Oct',
  'Nov',
  'Dec',
] as const;
export const WEEKDAYS_SHORT = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'] as const;
const WEEKDAYS_LONG = [
  'Sunday',
  'Monday',
  'Tuesday',
  'Wednesday',
  'Thursday',
  'Friday',
  'Saturday',
] as const;

const two = (value: number): string => (value < 10 ? `0${value}` : String(value));

/** Whole milliseconds of an instant count: all a wall clock reads. */
export const millisOf = (count: bigint): number => Number(count / MICROS.millisecond);

/** The wall clock of an instant count in a zone. */
export const civilAt = (count: bigint, zone: string): Civil => civilOf(millisOf(count), zone);

/** `14:20` or, with `seconds`, `14:20:07`. */
export const clockText = (civil: Civil, seconds: boolean): string =>
  `${two(civil.hour)}:${two(civil.minute)}${seconds ? `:${two(civil.second)}` : ''}`;

/** `Dec 2`, with the year (`Dec 2, 2025`) when it is not the reference year. */
export function dayText(civil: Civil, referenceYear: number | undefined): string {
  const day = `${MONTHS[civil.month - 1] ?? ''} ${civil.day}`;
  return referenceYear !== undefined && civil.year !== referenceYear
    ? `${day}, ${civil.year}`
    : day;
}

/** `Dec 2, 14:20:07`: the day, then the clock, to the second (or the minute with `seconds` false). */
export function momentText(
  count: bigint,
  zone: string,
  referenceYear: number | undefined,
  seconds = true,
): string {
  const civil = civilAt(count, zone);
  return `${dayText(civil, referenceYear)}, ${clockText(civil, seconds)}`;
}

/** `Wednesday`. */
export const weekdayText = (count: bigint, zone: string): string =>
  WEEKDAYS_LONG[civilAt(count, zone).weekday] ?? '';

/** The short name of the zone at an instant: `CST`, `UTC`. */
export const zoneNameAt = (count: bigint, zone: string): string =>
  zoneAbbreviation(millisOf(count), zone);

/**
 * How long a stretch is, in the two largest units that are not zero: `2 d 14 h`, `13 h 45 min`, `27 min`, `42 s`; under a second, in
 * milliseconds (`321 ms`), so that a stretch the seconds cannot count is not called `0 s`. A day is 24 hours of the clock, whatever the
 * calendar did in between.
 */
export function durationText(micros: bigint): string {
  if (micros > -MICROS.second && micros < MICROS.second) {
    return `${(micros < 0n ? -micros : micros) / MICROS.millisecond} ms`;
  }

  const total = (micros < 0n ? -micros : micros) / MICROS.second;
  const days = total / 86_400n;
  const hours = (total % 86_400n) / 3_600n;
  const minutes = (total % 3_600n) / 60n;
  const seconds = total % 60n;
  if (days > 0n) {
    return hours > 0n ? `${days} d ${hours} h` : `${days} d`;
  }

  if (hours > 0n) {
    return minutes > 0n ? `${hours} h ${minutes} min` : `${hours} h`;
  }

  return minutes > 0n ? `${minutes} min` : `${seconds} s`;
}

/** How long before the reference time: `4 d 21 h ago`; `in 3 h` for a time after it; `just now` within the second. */
export function agoText(delta: bigint): string {
  if (delta < 0n) {
    return `in ${durationText(delta)}`;
  }

  return delta < MICROS.second ? 'just now' : `${durationText(delta)} ago`;
}

/** The reference year of a time, for `dayText`. */
export const yearAt = (count: bigint, zone: string): number => civilAt(count, zone).year;
