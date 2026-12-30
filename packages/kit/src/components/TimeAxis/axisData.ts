import {
  instantOf,
  MICROS,
  max,
  min,
  parseInstant,
  type TimeInstant,
  type TimeSpan,
} from './instant';
import type { TimeBand, TimeBucket } from './types';

// What a `TimeAxis` is given, worked out from what a record of changes answers: the range a preset shows, the bars of the changes in it, the stretches that were and were not observed, and the change before or after an instant. The strip is
// the kit's; this is its data, for a caller that holds a record's answers and not yet the strip's props. Pure: nothing here reads a clock, and an instant is text (decimal microseconds), never a number.

/** The values of the range presets the strip offers by default (`DEFAULT_RANGE_PRESETS`): the last day, the last week, everything the record holds. */
export type RangePresetValue = '24h' | '7d' | 'all';

const PRESETS: readonly RangePresetValue[] = ['24h', '7d', 'all'];

export const isRangePresetValue = (value: unknown): value is RangePresetValue =>
  value === '24h' || value === '7d' || value === 'all';

/** The least span a strip is drawn for: a record that began a moment ago is still drawn over a few minutes, so that its first bars have room. */
const LEAST_SPAN = 5n * MICROS.minute;

/** The lead-in before a record starts is its age divided by this: a sliver, the same share of the strip for a record of any age. */
const LEAD_IN = 50n;

/**
 * The range a preset shows, ending at `now`: the last day, the last week, or all the record; and never more than the record holds, with a small fixed lead-in before its start (a fiftieth of its age, so about 2% of the strip whatever the age: the start tick is clear
 * of the edge and the time before it never reads as part of the record). A record ten minutes old is shown over its age and the lead-in whichever
 * preset is chosen (the smaller of the preset and the age of the record), not as a week of "before the record starts" with everything squeezed at the right edge. Never less than a few minutes. `now` and `recordStart` are counts of
 * microseconds; without a start the record's age is unknown and a day is shown.
 */
export function presetRange(
  preset: RangePresetValue,
  now: bigint,
  recordStart: bigint | undefined,
): TimeSpan {
  const wanted =
    preset === '24h' ? now - MICROS.day : preset === '7d' ? now - 7n * MICROS.day : undefined;
  let from: bigint;
  if (recordStart === undefined) {
    from = wanted ?? now - MICROS.day;
  } else {
    const first = recordStart - (now - recordStart) / LEAD_IN;
    from = wanted === undefined ? first : max(wanted, first);
  }

  return { from: instantOf(max(0n, min(from, now - LEAST_SPAN))), to: instantOf(now) };
}

/** The presets that show something the others do not, by the age of the record: a day when it is older than a day, a week when it is older than a week, and all of it always. Without a start, all three. */
export function presetsForRecord(
  now: bigint,
  recordStart: bigint | undefined,
): readonly RangePresetValue[] {
  if (recordStart === undefined) {
    return PRESETS;
  }

  const age = now - recordStart;
  return PRESETS.filter((preset) =>
    preset === '24h' ? age > MICROS.day : preset === '7d' ? age > 7n * MICROS.day : true,
  );
}

/** The preset in force: the one the person chose where it is offered, else all of the record, which is what a preset longer than the record shows. The choice itself is kept by the caller, for when the record is older. */
export const presetInForce = (
  chosen: RangePresetValue,
  offered: readonly RangePresetValue[],
): RangePresetValue => (offered.includes(chosen) ? chosen : 'all');

/** The widths a bar of the density may have, in minutes: one, five, a quarter of an hour, an hour, four hours, twelve, a day, a week. */
const BUCKETS = [1, 5, 15, 60, 240, 720, 1_440, 10_080] as const;

/** How many bars a strip is kept to, about. */
const BARS = 200;

/**
 * The width of a bar, in minutes: the shortest of the widths above that keeps the range to about 200 bars, so a day is read in quarters of an hour (96 bars), a week in hours (168), a month in four hours (180), and a year in weeks (52).
 * A range longer than any of them gets the longest. `span` is a count of microseconds.
 */
export function bucketMinutesFor(span: bigint): number {
  const minutes = span / MICROS.minute;
  for (const width of BUCKETS) {
    if (minutes / BigInt(width) <= BigInt(BARS)) {
      return width;
    }
  }

  return BUCKETS[BUCKETS.length - 1] ?? 10_080;
}

/**
 * One change as the strip reads it: the instant it happened at, and, when the record found it only after a stretch nobody was watching, the instant that stretch started at (`atGap`; empty text for a change whose time is known). A
 * change found after a gap has no time of its own.
 */
export type AxisChange = { readonly at: TimeInstant; readonly atGap: TimeInstant };

/** The changes one read of a record holds: of the things in it and of the links between them. */
export type AxisChangePage = {
  readonly nodes: readonly AxisChange[];
  readonly edges: readonly AxisChange[];
};

/** The instants of the changes the reads hold whose time is known, things and links together, in order and once each. A change found after a gap has no time of its own: see `undatedChangeTimes`. */
export function changeTimes(pages: readonly AxisChangePage[]): readonly bigint[] {
  const found = new Set<bigint>();
  for (const page of pages) {
    for (const change of [...page.nodes, ...page.edges]) {
      const at = parseInstant(change.at);
      if (at !== undefined && change.atGap === '') {
        found.add(at);
      }
    }
  }

  return [...found].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
}

/** Where the changes found after a gap are drawn: each at the start of its gap, since it happened some time between that instant and the one the change carries. One for each change, in order. */
export function undatedChangeTimes(pages: readonly AxisChangePage[]): readonly bigint[] {
  const found: bigint[] = [];
  for (const page of pages) {
    for (const change of [...page.nodes, ...page.edges]) {
      const start = change.atGap === '' ? undefined : parseInstant(change.atGap);
      if (start !== undefined) {
        found.push(start);
      }
    }
  }

  return found.sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
}

/** The bars of the density: how many changes fall in each bucket of `minutes` that starts inside the range. A change found after a gap (`undated`: where its gap starts) is counted apart and drawn as not dated: it happened some time after that instant. */
export function changeDensityOf(
  times: readonly bigint[],
  range: TimeSpan,
  minutes: number,
  undated: readonly bigint[] = [],
): readonly TimeBucket[] {
  const from = parseInstant(range.from);
  const to = parseInstant(range.to);
  if (from === undefined || to === undefined) {
    return [];
  }

  const width = BigInt(minutes) * MICROS.minute;
  const bars = (instants: readonly bigint[], dated: boolean): TimeBucket[] => {
    const counts = new Map<bigint, number>();
    for (const at of instants) {
      if (at >= from && at <= to) {
        const start = (at / width) * width;
        counts.set(start, (counts.get(start) ?? 0) + 1);
      }
    }

    return [...counts]
      .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
      .map(([start, count]) => ({ from: instantOf(start), count, dated }));
  };

  return [...bars(times, true), ...bars(undated, false)];
}

/** The instant of the change before or after `from`, from the changes held (`times`, in order): what the strip asks to step by change. */
export function adjacentChange(
  times: readonly bigint[],
  from: TimeInstant,
  direction: 'previous' | 'next',
): TimeInstant | undefined {
  const point = parseInstant(from);
  if (point === undefined) {
    return undefined;
  }

  // The first index whose instant is after the point: every earlier one is at or before it.
  let low = 0;
  let high = times.length;
  while (low < high) {
    const middle = (low + high) >>> 1;
    if ((times[middle] ?? 0n) <= point) {
      low = middle + 1;
    } else {
      high = middle;
    }
  }

  if (direction === 'next') {
    const next = times[low];
    return next === undefined ? undefined : instantOf(next);
  }

  // The change before: the last one strictly before the point.
  let before = low - 1;
  while (before >= 0 && (times[before] ?? 0n) >= point) {
    before -= 1;
  }

  const found = before >= 0 ? times[before] : undefined;
  return found === undefined ? undefined : instantOf(found);
}

/** What a record says of what it observed: for each population (one kind of thing in one place) the stretches in which it was not observed, and whether the answer was cut. */
export type AxisCoverage = {
  readonly populations: ReadonlyArray<{
    readonly population: { readonly type: string };
    readonly gaps: readonly TimeSpan[];
  }>;
  readonly truncation: { readonly truncated: boolean };
};

type Event = { readonly at: bigint; readonly population: number; readonly delta: 1 | -1 };

/**
 * The stretches of the range, by what was observed of the populations in view. Before the record starts is its own stretch. After that, a stretch where every population was observed is `observed`, one where none was is `not-observed`, and
 * one where some were is `partial`, naming the kinds that were not (`kindName` writes a population's type as a word). Time no population answers for is never drawn as observed: the populations come from the read, and a read that was cut,
 * or one with no population, leaves no bands at all (`undefined`).
 */
export function observedBandsOf(input: {
  readonly coverage: AxisCoverage;
  readonly range: TimeSpan;
  readonly recordStart: bigint | undefined;
  readonly kindName: (type: string) => string;
}): readonly TimeBand[] | undefined {
  const { coverage, range, recordStart, kindName } = input;
  const from = parseInstant(range.from);
  const to = parseInstant(range.to);
  const populations = coverage.populations;
  if (
    from === undefined ||
    to === undefined ||
    to <= from ||
    populations.length === 0 ||
    coverage.truncation.truncated
  ) {
    return undefined;
  }

  const bands: TimeBand[] = [];
  const start = recordStart === undefined ? from : max(from, min(recordStart, to));
  if (start > from) {
    bands.push({ kind: 'before-start', span: { from: instantOf(from), to: instantOf(start) } });
  }

  if (start >= to) {
    return bands;
  }

  // The gaps as events, and a sweep over them in order of time: between two events the set of populations that are down does not change, so each stretch is one answer.
  const events: Event[] = [];
  populations.forEach((entry, population) => {
    for (const gap of entry.gaps) {
      const gapFrom = parseInstant(gap.from);
      const gapTo = parseInstant(gap.to);
      if (gapFrom !== undefined && gapTo !== undefined && gapTo > start && gapFrom < to) {
        events.push(
          { at: max(gapFrom, start), population, delta: 1 },
          { at: min(gapTo, to), population, delta: -1 },
        );
      }
    }
  });
  events.sort((a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : 0));

  const total = populations.length;
  const down = new Map<number, number>();
  const pieces: Array<{
    kind: 'observed' | 'not-observed' | 'partial';
    from: bigint;
    to: bigint;
    note: string;
  }> = [];
  let cursor = start;
  const sweep = (upTo: bigint): void => {
    if (upTo <= cursor) {
      return;
    }

    const kind = down.size === 0 ? 'observed' : down.size >= total ? 'not-observed' : 'partial';
    const note =
      kind === 'partial'
        ? [
            ...new Set(
              [...down.keys()].map((population) =>
                kindName(populations[population]?.population.type ?? ''),
              ),
            ),
          ]
            .sort()
            .join(', ')
        : '';
    const last = pieces[pieces.length - 1];
    if (last?.kind === kind && last.note === note) {
      last.to = upTo;
    } else {
      pieces.push({ kind, from: cursor, to: upTo, note });
    }

    cursor = upTo;
  };

  let next = 0;
  while (next < events.length) {
    const at = events[next]?.at ?? to;
    sweep(at);
    while (next < events.length && events[next]?.at === at) {
      const event = events[next];
      if (event !== undefined) {
        const held = (down.get(event.population) ?? 0) + event.delta;
        if (held > 0) {
          down.set(event.population, held);
        } else {
          down.delete(event.population);
        }
      }

      next += 1;
    }
  }

  sweep(to);

  for (const piece of pieces) {
    const span = { from: instantOf(piece.from), to: instantOf(piece.to) };
    bands.push(
      piece.kind === 'partial'
        ? { kind: 'partial', span, note: piece.note }
        : { kind: piece.kind, span },
    );
  }

  return bands;
}
