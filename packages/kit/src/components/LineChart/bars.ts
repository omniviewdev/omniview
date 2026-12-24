import { timeWords } from './timeWords';
import type { LineChartSeries } from './LineChart';

const DAY = 86_400_000;
/** The room between two bars, as a share of a bucket, while there are few enough for it to be seen. */
const GUTTER = 0.15;
const MAX_SPACED = 120;
/** The least height of a bar above zero, in the drawing's units: a count of one is seen beside thousands. */
const LEAST = 10;

type Readings = { readonly all: readonly number[]; readonly values: ReadonlyArray<ReadonlyMap<number, number | null>> };
type Geometry = { readonly start: number; readonly end: number; readonly xOf: (time: number) => number; readonly yOf: (value: number) => number };

const amount = (value: number | null | undefined) => (value !== null && value !== undefined && Number.isFinite(value) ? value : undefined);
const round = (value: number) => Math.round(value * 10) / 10;

/** The starts of the buckets, with those of different series that differ by less than half a bucket as one: two queries of the same hour seldom start at the same millisecond. Moves the readings in `values` to the start they share. */
export function alignBuckets(starts: readonly number[], values: ReadonlyArray<Map<number, number | null>>, bucketMs: number): number[] {
  const shared: number[] = [];
  for (const time of starts) {
    const first = shared.at(-1);
    if (first === undefined || time - first >= bucketMs / 2 || values.some((readings) => readings.has(time) && readings.has(first))) {
      shared.push(time);
      continue;
    }

    for (const readings of values) {
      const value = readings.get(time);
      if (value !== undefined) {
        readings.set(first, value);
        readings.delete(time);
      }
    }
  }

  return shared;
}

/** The tallest stack, and whether every amount is a whole number. */
export function stacksOf({ all, values }: Readings): { readonly tallest: number; readonly whole: boolean } {
  let tallest = 0;
  let whole = true;
  for (const time of all) {
    let total = 0;
    for (const known of values) {
      const value = amount(known.get(time)) ?? 0;
      total += Math.max(0, value);
      whole &&= Number.isInteger(value);
    }

    tallest = Math.max(tallest, total);
  }

  return { tallest, whole };
}

/** One path for each series, so that any number of buckets is a handful of elements, and the marks of the buckets of zero and of those with a reported gap. */
export function barsOf(series: readonly LineChartSeries[], { all, values }: Readings, bucketMs: number, { start, end, xOf, yOf }: Geometry) {
  const paths = series.map(() => '');
  const base = round(yOf(0));
  const inset = all.length > MAX_SPACED ? 0 : GUTTER / 2;
  let zero = '';
  let gap = '';
  for (const [index, time] of all.entries()) {
    // A day of 23 hours ends where the next one starts.
    const from = Math.max(start, time);
    const to = Math.min(end, time + bucketMs, all[index + 1] ?? Infinity);
    if (!(to > from)) {
      continue;
    }

    const room = (to - from) * inset;
    const left = round(xOf(from + room));
    const right = round(xOf(to - room));
    let foot = base;
    let missing = false;
    let known = false;
    for (const [which, readings] of values.entries()) {
      const value = amount(readings.get(time));
      missing ||= value === undefined && readings.has(time);
      known ||= value !== undefined;
      if (value !== undefined && value > 0) {
        const top = round(foot - Math.max(LEAST, base - yOf(value)));
        paths[which] += `M${String(left)} ${String(foot)}H${String(right)}V${String(top)}H${String(left)}Z`;
        foot = top;
      }
    }

    if (missing) {
      gap += `M${String(round(xOf(from)))} 1000H${String(round(xOf(to)))}V0H${String(round(xOf(from)))}Z`;
    }

    if (known && foot === base) {
      zero += `M${String(left)} ${String(base)}H${String(right)}`;
    }
  }

  return { paths, zero, gap };
}

/** The words of a bucket: its first and its last moment, the day once when both are in it, and dates alone for buckets of whole days. */
export function bucketWords(starts: readonly number[], bucketMs: number, timeZone: string): ReturnType<typeof timeWords> {
  const days = timeWords(starts, timeZone);
  if (days.daily && bucketMs >= DAY) {
    // The middle of the last day, which a clock change does not move to another date.
    return bucketMs < 2 * DAY ? days : { daily: true, text: (timeMs) => `${days.text(timeMs)}–${days.text(timeMs + bucketMs - DAY / 2)}` };
  }

  const { text } = timeWords(starts.flatMap((time) => [time, time + bucketMs]), timeZone);
  return {
    daily: false,
    text: (timeMs) => {
      const from = text(timeMs);
      const to = text(timeMs + bucketMs);
      const day = from.lastIndexOf(', ') + 2;
      return `${from}–${to.startsWith(from.slice(0, day)) ? to.slice(day) : to}`;
    },
  };
}
