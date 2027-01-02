import { MONTHS } from '../TimeAxis/format';
import { civilMillis, civilOf } from '../TimeAxis/zone';

const SECOND = 1000;
const MINUTE = 60 * SECOND;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;
/** The steps of the time axis: the first that gives six ticks or fewer over the span is taken. */
const TIME_STEPS = [
  MINUTE,
  2 * MINUTE,
  5 * MINUTE,
  10 * MINUTE,
  15 * MINUTE,
  30 * MINUTE,
  HOUR,
  2 * HOUR,
  3 * HOUR,
  6 * HOUR,
  12 * HOUR,
  DAY,
  2 * DAY,
  7 * DAY,
];
const MAX_TIME_TICKS = 6;
/** The steps of an axis that may be a few seconds long (`timeTicks`, `fine`). */
const FINE_STEPS = [
  SECOND,
  2 * SECOND,
  5 * SECOND,
  10 * SECOND,
  15 * SECOND,
  30 * SECOND,
  ...TIME_STEPS,
];

export type TimeTick = { readonly at: number; readonly text: string };

const two = (value: number) => String(value).padStart(2, '0');

/** The zone's wall clock against UTC at an instant, in milliseconds. */
const offsetAt = (millis: number, timeZone: string) =>
  civilMillis(civilOf(millis, timeZone)) - Math.floor(millis / 1000) * 1000;

/** The time ticks: on round wall-clock instants of the zone, labelled with the time of day, or with the date at a midnight and for steps of a day or more. A `fine` axis has steps of seconds too, and says them. */
export function timeTicks(start: number, end: number, timeZone: string, fine = false): TimeTick[] {
  const span = end - start;
  const step =
    (fine ? FINE_STEPS : TIME_STEPS).find((candidate) => span / candidate <= MAX_TIME_TICKS - 1) ??
    Math.ceil(span / (MAX_TIME_TICKS - 1) / (7 * DAY)) * 7 * DAY;
  const ticks: TimeTick[] = [];
  let offset = offsetAt(start, timeZone);
  for (let wall = Math.ceil((start + offset) / step) * step; ; wall += step) {
    let instant = wall - offset;
    // After a clock change a longer step goes on by the new wall clock. An hour or less stays round as it is, and names a repeated hour twice.
    const now = step > HOUR ? offsetAt(instant, timeZone) : offset;
    if (now !== offset) {
      // A wall time that the change skips keeps the instant of the old clock, which is just after the change.
      instant = offsetAt(wall - now, timeZone) === now ? wall - now : instant;
      offset = now;
    }

    // Also ends on a range that is not a number.
    if (!(instant <= end)) {
      return ticks;
    }

    const civil = civilOf(instant, timeZone);
    const date = step >= DAY || (civil.hour === 0 && civil.minute === 0 && civil.second === 0);
    const time = `${two(civil.hour)}:${two(civil.minute)}`;
    ticks.push({
      at: (instant - start) / span,
      text: date
        ? `${MONTHS[civil.month - 1] ?? ''} ${String(civil.day)}`
        : step < MINUTE
          ? `${time}:${two(civil.second)}`
          : time,
    });
  }
}

/** The dates of bars of a day or more, from the bars themselves: a day under the middle of its bar, a longer bucket where it starts. */
export function dateTicks(
  starts: readonly number[],
  bucketMs: number,
  start: number,
  end: number,
  timeZone: string,
): TimeTick[] {
  const every = Math.ceil(starts.length / MAX_TIME_TICKS);
  return starts
    .filter((_, index) => index % every === 0)
    .map((time) => {
      const from = Math.max(start, time);
      const place = bucketMs < 2 * DAY ? (from + Math.min(end, time + bucketMs)) / 2 : from;
      const { month, day } = civilOf(time, timeZone);
      return {
        at: (place - start) / (end - start),
        text: `${MONTHS[month - 1] ?? ''} ${String(day)}`,
      };
    });
}
