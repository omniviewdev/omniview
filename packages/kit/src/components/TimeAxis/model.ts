/**
 * What the strip reads from its props, once: the range, the bands and the buckets as counts of microseconds, and the one step an
 * arrow moves. Everything here is a pure function of the props; nothing reads a clock.
 */
import { normalizeBands, recordStart, type Band } from './coverage';
import { MICROS, max, parseInstant } from './instant';
import type { TimeSpan } from './instant';
import type { TimeBand, TimeBucket } from './types';

export type Bucket = { readonly from: bigint; readonly count: number; readonly dated: boolean };

/** The parts of the props that decide how the data is read. */
export type ModelInput = {
  readonly range: TimeSpan;
  readonly bands: readonly TimeBand[] | undefined;
  readonly density: readonly TimeBucket[] | undefined;
  readonly bucketMinutes: number | undefined;
};

export type DataModel = {
  readonly from: bigint;
  readonly to: bigint;
  /** `undefined` when the caller gave no bands: coverage is unknown. */
  readonly bands: readonly Band[] | undefined;
  /** `undefined` when the caller gave no density. */
  readonly buckets: readonly Bucket[] | undefined;
  /** How long one bucket is. */
  readonly bucketWidth: bigint;
  /** What one arrow press moves. */
  readonly step: bigint;
  /** Where the record begins, else the start of the range. */
  readonly start: bigint;
};

/** The steps an arrow can take when the caller does not give a bucket: the first that makes about 400 of them across the range. */
const STEPS = [
  MICROS.second,
  5n * MICROS.second,
  15n * MICROS.second,
  MICROS.minute,
  5n * MICROS.minute,
  15n * MICROS.minute,
  MICROS.hour,
  4n * MICROS.hour,
  MICROS.day,
];

function defaultStep(span: bigint): bigint {
  const wanted = span / 400n;
  return STEPS.find((step) => step >= wanted) ?? MICROS.day;
}

/** Microseconds in a number of minutes, never less than one. */
export const minutes = (count: number): bigint => max(1n, BigInt(Math.round(count * 60_000_000)));

export function readBuckets(density: readonly TimeBucket[]): readonly Bucket[] {
  const read: Bucket[] = [];
  for (const bucket of density) {
    const from = parseInstant(bucket.from);
    if (from !== undefined && Number.isFinite(bucket.count) && bucket.count > 0) {
      read.push({ from, count: bucket.count, dated: bucket.dated !== false });
    }
  }

  return read.sort((a, b) => (a.from < b.from ? -1 : a.from > b.from ? 1 : 0));
}

/** The smallest distance between two buckets that start at different instants: the bucket, when the caller did not say. */
export function inferWidth(buckets: readonly Bucket[]): bigint | undefined {
  let least: bigint | undefined;
  for (let at = 1; at < buckets.length; at += 1) {
    const gap = (buckets[at]?.from ?? 0n) - (buckets[at - 1]?.from ?? 0n);
    if (gap > 0n && (least === undefined || gap < least)) {
      least = gap;
    }
  }

  return least;
}

/** The data model of a strip, or `undefined` when the range is not two instants with the second after the first. */
export function buildDataModel(input: ModelInput): DataModel | undefined {
  const from = parseInstant(input.range.from);
  const to = parseInstant(input.range.to);
  if (from === undefined || to === undefined || to <= from) {
    return undefined;
  }

  const bands = input.bands === undefined ? undefined : normalizeBands(input.bands, from, to);
  const buckets = input.density === undefined ? undefined : readBuckets(input.density);
  const given =
    input.bucketMinutes !== undefined &&
    Number.isFinite(input.bucketMinutes) &&
    input.bucketMinutes > 0
      ? minutes(input.bucketMinutes)
      : undefined;
  const step = given ?? defaultStep(to - from);
  return {
    from,
    to,
    bands,
    buckets,
    bucketWidth: given ?? (buckets === undefined ? undefined : inferWidth(buckets)) ?? step,
    step,
    start: max(from, recordStart(bands) ?? from),
  };
}

/** The width a bar gets when the caller gave no bucket and the buckets say none: a hundredth of the range. */
export const fallbackWidth = (span: bigint): bigint => span / 100n;
