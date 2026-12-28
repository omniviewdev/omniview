import { instantOf, max, min, parseInstant } from './instant';
import type { TimeBand, TimeCoverage } from './types';

/** A band read into counts, clipped to the range it is drawn in. `start` and `end` are what the caller said, before the clip. */
export type Band = {
  readonly kind: TimeBand['kind'];
  readonly from: bigint;
  readonly to: bigint;
  readonly start: bigint;
  readonly end: bigint;
  /** The reason or the note, `''` when there is none. */
  readonly text: string;
};

/** The more a state says "do not trust this time", the higher it ranks when bands overlap. */
const RANK: Readonly<Record<TimeBand['kind'], number>> = {
  observed: 0,
  partial: 1,
  'not-observed': 2,
  'before-start': 3,
};

const byStart = (a: Band, b: Band): number => (a.from < b.from ? -1 : a.from > b.from ? 1 : 0);

/**
 * The bands in time order, clipped to `from..to`. A band with an instant that is not one, or with no time inside the range, is left
 * out: a band the strip cannot place is not drawn.
 */
export function normalizeBands(
  bands: readonly TimeBand[],
  from: bigint,
  to: bigint,
): readonly Band[] {
  const read: Band[] = [];
  for (const band of bands) {
    const start = parseInstant(band.span.from);
    const end = parseInstant(band.span.to);
    if (start === undefined || end === undefined) {
      continue;
    }

    const clippedFrom = max(start, from);
    const clippedTo = min(end, to);
    if (clippedTo <= clippedFrom) {
      continue;
    }

    const text =
      band.kind === 'not-observed' ? band.reason : band.kind === 'observed' ? undefined : band.note;
    read.push({ kind: band.kind, from: clippedFrom, to: clippedTo, start, end, text: text ?? '' });
  }

  return read.sort(byStart);
}

/**
 * What is known about an instant. A band covers `from` up to, not including, `to`; the end of the range itself belongs to the band
 * that ends there. Where bands overlap, the one that trusts the time least wins. Without bands the answer is `unknown`.
 */
export function coverageAt(
  bands: readonly Band[] | undefined,
  instant: bigint,
  last: bigint,
): TimeCoverage {
  if (bands === undefined) {
    return { state: 'unknown' };
  }

  let found: Band | undefined;
  for (const band of bands) {
    if (band.from > instant) {
      break;
    }

    const inside = instant < band.to || (instant === band.to && band.to === last);
    if (inside && (found === undefined || RANK[band.kind] > RANK[found.kind])) {
      found = band;
    }
  }

  if (found === undefined) {
    return { state: 'unknown' };
  }

  const span = { from: instantOf(found.start), to: instantOf(found.end) };
  switch (found.kind) {
    case 'observed':
      return { state: 'observed' };
    case 'partial':
      return { state: 'partial', span, note: found.text };
    case 'not-observed':
      return { state: 'not-observed', span, reason: found.text, lastKnown: span.from };
    case 'before-start':
      return { state: 'before-start', span, note: found.text };
  }
}

/** The instant the record begins at: where the latest `before-start` band ends. `undefined` when no band says the record has a start. */
export function recordStart(bands: readonly Band[] | undefined): bigint | undefined {
  let found: bigint | undefined;
  for (const band of bands ?? []) {
    if (band.kind === 'before-start' && (found === undefined || band.end > found)) {
      found = band.end;
    }
  }

  return found;
}

/** How many gaps lie, wholly or in part, between two instants (the order of the two does not matter). */
export function gapsBetween(bands: readonly Band[] | undefined, a: bigint, b: bigint): number {
  const low = min(a, b);
  const high = max(a, b);
  return (bands ?? []).filter(
    (band) => band.kind === 'not-observed' && band.from < high && band.to > low,
  ).length;
}

/** The number of gaps, and the time they add up to once overlapping gaps are counted once. */
export function gapTotals(bands: readonly Band[] | undefined): {
  readonly count: number;
  readonly total: bigint;
} {
  let count = 0;
  let total = 0n;
  let reach: bigint | undefined;
  for (const band of bands ?? []) {
    if (band.kind !== 'not-observed') {
      continue;
    }

    count += 1;
    const start = reach === undefined ? band.from : max(band.from, reach);
    if (band.to > start) {
      total += band.to - start;
    }

    reach = reach === undefined ? band.to : max(reach, band.to);
  }

  return { count, total };
}
