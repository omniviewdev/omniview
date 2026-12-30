/**
 * The sample data of the examples of the time parts: one made-up fortnight of changes with its gaps, and the instant it is "now". It is
 * development-only (it is not in the tarball, and the root entry does not export it) and it reads no clock, so every example, every test and
 * every screenshot shows the same days. The zone is Chicago in winter, UTC-6, and "now" is Monday December 7 at 11:42:18 there.
 */
import { instantOf } from './instant';
import type { TimeInstant, TimeSpan } from './instant';
import type { TimeBand, TimeBucket } from './types';

const MINUTE = 60_000_000n;
const HOUR = 60n * MINUTE;
const DAY = 24n * HOUR;

/** The zone the examples read local time in. */
export const ZONE = 'America/Chicago';

const utc = (month: number, day: number, hour = 0, minute = 0, second = 0): bigint =>
  BigInt(Date.UTC(2026, month - 1, day, hour, minute, second)) * 1000n;

/** Monday December 7 2026, 11:42:18 in Chicago. */
export const NOW: bigint = utc(12, 7, 17, 42, 18);
export const NOW_INSTANT: TimeInstant = instantOf(NOW);

/** A time as Chicago's wall clock read it in winter: `local(12, 2, 14, 20, 7)` is December 2, 14:20:07. */
export const local = (month: number, day: number, hour = 0, minute = 0, second = 0): TimeInstant =>
  instantOf(utc(month, day, hour + 6, minute, second));

const span = (from: TimeInstant, to: TimeInstant): TimeSpan => ({ from, to });

/** Everything there is: from the evening of Nov 20 to now. History itself starts on Nov 23 at 11:40. */
export const ALL: TimeSpan = span(local(11, 20, 18, 13), NOW_INSTANT);

const CLOSED = 'The application was closed.';

/** What was observed over the fortnight: a record that starts on Nov 23, and six gaps in it. */
export const BANDS: readonly TimeBand[] = [
  { kind: 'before-start', span: span(ALL.from, local(11, 23, 11, 40)) },
  { kind: 'observed', span: span(local(11, 23, 11, 40), local(11, 26, 19, 20)) },
  { kind: 'not-observed', span: span(local(11, 26, 19, 20), local(11, 27, 9, 5)), reason: CLOSED },
  { kind: 'observed', span: span(local(11, 27, 9, 5), local(11, 27, 18, 2)) },
  { kind: 'not-observed', span: span(local(11, 27, 18, 2), local(11, 30, 8, 47)), reason: CLOSED },
  { kind: 'observed', span: span(local(11, 30, 8, 47), local(12, 2, 18, 12)) },
  { kind: 'not-observed', span: span(local(12, 2, 18, 12), local(12, 3, 9, 40)), reason: CLOSED },
  { kind: 'observed', span: span(local(12, 3, 9, 40), local(12, 4, 16, 22)) },
  {
    kind: 'not-observed',
    span: span(local(12, 4, 16, 22), local(12, 4, 16, 49)),
    reason: 'The connection was lost.',
  },
  { kind: 'observed', span: span(local(12, 4, 16, 49), local(12, 5, 19, 30)) },
  { kind: 'not-observed', span: span(local(12, 5, 19, 30), local(12, 6, 8, 55)), reason: CLOSED },
  { kind: 'observed', span: span(local(12, 6, 8, 55), local(12, 6, 22, 40)) },
  { kind: 'not-observed', span: span(local(12, 6, 22, 40), local(12, 7, 8, 50)), reason: CLOSED },
  { kind: 'observed', span: span(local(12, 7, 8, 50), NOW_INSTANT) },
];

/** The same fortnight with one stretch watched only in part: some of what could change was not read for a day. */
export const PARTLY_BANDS: readonly TimeBand[] = BANDS.map((band): TimeBand =>
  band.kind === 'observed' && band.span.from === local(12, 3, 9, 40)
    ? { kind: 'partial', span: band.span, note: 'Some kinds could not be read.' }
    : band,
);

function sequence(seed: number): () => number {
  let state = seed;
  return () => {
    state = (state * 1_664_525 + 1_013_904_223) % 4_294_967_296;
    return state / 4_294_967_296;
  };
}

const parsed = BANDS.map((band) => ({
  kind: band.kind,
  from: BigInt(band.span.from),
  to: BigInt(band.span.to),
}));

/** Every change of the fortnight, in time order: a few an hour while something was watching, and a burst on the afternoon of Dec 4. None fall in a gap. */
export const CHANGES: readonly bigint[] = (() => {
  const random = sequence(7);
  const found: bigint[] = [];
  for (const band of parsed) {
    if (band.kind !== 'observed') {
      continue;
    }

    for (let hour = band.from; hour < band.to; hour += HOUR) {
      const count = random() < 0.4 ? 0 : 1 + Math.floor(random() * 3);
      for (let each = 0; each < count; each += 1) {
        const at = hour + BigInt(Math.floor(random() * 3_600_000)) * 1000n;
        if (at < band.to) {
          found.push(at);
        }
      }
    }
  }

  for (let each = 0; each < 34; each += 1) {
    found.push(BigInt(local(12, 4, 14, 0)) + BigInt(Math.floor(random() * 3_600_000)) * 1000n);
  }

  for (let each = 0; each < 18; each += 1) {
    found.push(BigInt(local(11, 25, 14, 0)) + BigInt(Math.floor(random() * 7_200_000)) * 1000n);
  }

  return found.sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
})();

/** How many changes were found after each gap, with the time they happened at unknown. */
const UNDATED = [3, 1, 5, 2, 4, 2];

/** The change bars for a range, with each bucket `bucketMinutes` long and aligned to it, and the changes found after a gap as undated bars. */
export function densityOf(range: TimeSpan, bucketMinutes: number): readonly TimeBucket[] {
  const width = BigInt(bucketMinutes) * MINUTE;
  const from = BigInt(range.from);
  const to = BigInt(range.to);
  const counts = new Map<bigint, number>();
  for (const at of CHANGES) {
    if (at >= from && at <= to) {
      const start = (at / width) * width;
      counts.set(start, (counts.get(start) ?? 0) + 1);
    }
  }

  const buckets: TimeBucket[] = [...counts]
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
    .map(([start, count]) => ({ from: instantOf(start), count, dated: true }));
  parsed
    .filter((band) => band.kind === 'not-observed')
    .forEach((gap, index) => {
      if (gap.to >= from && gap.to <= to) {
        buckets.push({
          from: instantOf((gap.to / width) * width),
          count: UNDATED[index] ?? 1,
          dated: false,
        });
      }
    });
  return buckets;
}

/** The exact time of the change before or after an instant: what a caller answers `changeAt` from. */
export function changeAt(
  from: TimeInstant,
  direction: 'previous' | 'next',
): TimeInstant | undefined {
  const point = BigInt(from);
  if (direction === 'previous') {
    for (let index = CHANGES.length - 1; index >= 0; index -= 1) {
      const at = CHANGES[index];
      if (at !== undefined && at < point) {
        return instantOf(at);
      }
    }

    return undefined;
  }

  const found = CHANGES.find((at) => at > point);
  return found === undefined ? undefined : instantOf(found);
}

export type Preset = { readonly range: TimeSpan; readonly bucketMinutes: number };

/** What a range preset shows: the last day in 15-minute buckets, the last week in hours, or everything in 4-hour buckets. */
export function presetOf(value: string): Preset {
  if (value === '24h') {
    return { range: span(instantOf(NOW - DAY), NOW_INSTANT), bucketMinutes: 15 };
  }

  if (value === '7d') {
    return { range: span(instantOf(NOW - 7n * DAY), NOW_INSTANT), bucketMinutes: 60 };
  }

  return { range: ALL, bucketMinutes: 240 };
}

/** A strip that is a stress for the drawing: some 4,900 buckets over 17 days and some 450 stretches of coverage. */
export function denseScenario(): {
  readonly range: TimeSpan;
  readonly bands: readonly TimeBand[];
  readonly density: readonly TimeBucket[];
  readonly bucketMinutes: number;
} {
  const random = sequence(11);
  const range = ALL;
  const from = BigInt(range.from);
  const to = BigInt(range.to);
  const bands: TimeBand[] = [];
  let at = from;
  let watched = true;
  while (at < to) {
    const length = watched
      ? BigInt(Math.floor((0.3 + random() * 2.2) * 60)) * MINUTE
      : BigInt(Math.floor(3 + random() * 37)) * MINUTE;
    const end = at + length < to ? at + length : to;
    bands.push(
      watched
        ? { kind: 'observed', span: span(instantOf(at), instantOf(end)) }
        : { kind: 'not-observed', span: span(instantOf(at), instantOf(end)), reason: CLOSED },
    );
    at = end;
    watched = !watched;
  }

  const width = 5n * MINUTE;
  const density: TimeBucket[] = [];
  for (let start = (from / width) * width; start < to; start += width) {
    const burst =
      start > BigInt(local(12, 4, 14, 0)) && start < BigInt(local(12, 4, 16, 0)) ? 20 : 0;
    const count = Math.floor(random() * 5) + burst;
    if (count > 0) {
      density.push({ from: instantOf(start), count, dated: random() > 0.02 });
    }
  }

  return { range, bands, density, bucketMinutes: 5 };
}
