/**
 * Every fact the strip draws, as text: the readout above it, the value of a handle, the summary a screen reader reaches from the
 * handle, the sentence spoken after a commit, and the rows of the list a person can ask for. Pure functions of the data and the
 * zone; the words are in `words.ts`.
 */
import type { ChipTone } from '../Chip';
import type { IconName } from '../Icon';
import { gapTotals, gapsBetween, type Band } from './coverage';
import {
  agoText,
  civilAt,
  clockText,
  dayText,
  durationText,
  momentText,
  weekdayText,
  yearAt,
  zoneNameAt,
} from './format';
import { MICROS } from './instant';
import type { DataModel } from './model';
import type { TimeCoverage } from './types';
import { WORDS, counted } from './words';

/** What the text needs to know that is not in the data: the zone the clock is read in, and now. */
export type TextContext = {
  /** An IANA zone name, or `UTC`. */
  readonly zone: string;
  readonly now: bigint;
  /** The year of now: a time in another year says its year. */
  readonly referenceYear: number;
};

export const textContextOf = (zone: string, now: bigint): TextContext => ({
  zone,
  now,
  referenceYear: yearAt(now, zone),
});

/** `Dec 2, 14:20:07`, or to the minute. */
export const instantText = (context: TextContext, instant: bigint, seconds = true): string =>
  momentText(instant, context.zone, context.referenceYear, seconds);

/** `Dec 2, 14:20:07 CST`: what a readout says first. */
export const namedInstantText = (context: TextContext, instant: bigint): string =>
  `${instantText(context, instant)} ${zoneNameAt(instant, context.zone)}`;

/** What is known about a time, in words; for a gap, the last time that was watched. */
export function coverageWords(context: TextContext, coverage: TimeCoverage): string {
  switch (coverage.state) {
    case 'observed':
      return WORDS.observed;
    case 'partial':
      return WORDS.partlyObserved;
    case 'not-observed': {
      const last = BigInt(coverage.lastKnown);
      return `${WORDS.notObserved}. Last known: ${instantText(context, last, false)}`;
    }

    case 'before-start':
      return WORDS.beforeStart;
    case 'unknown':
      return WORDS.coverageUnknown;
  }
}

/** The value of a handle as a screen reader says it: `Dec 2, 14:20:07 CST, Wednesday. Observed.` The instant is never read as a number. */
export function valueText(
  context: TextContext,
  instant: bigint,
  coverage: TimeCoverage,
  outsideRange: boolean,
): string {
  const head = `${namedInstantText(context, instant)}, ${weekdayText(instant, context.zone)}`;
  return `${head}. ${coverageWords(context, coverage)}.${outsideRange ? ` ${WORDS.outsideRange}` : ''}`;
}

/** The sentence a live region speaks after a commit; never while dragging. */
export function announcement(
  context: TextContext,
  instant: bigint,
  coverage: TimeCoverage,
): string {
  const when = instantText(context, instant);
  switch (coverage.state) {
    case 'observed':
      return `Showing ${when}.`;
    case 'partial':
      return `Showing ${when}. ${WORDS.partlyObserved}.`;
    case 'not-observed':
      return `${when} was not observed. Showing the last known state, from ${instantText(context, BigInt(coverage.lastKnown), false)}.`;
    case 'before-start':
      return `${when} is before history starts.`;
    case 'unknown':
      return `Showing ${when}. ${WORDS.coverageUnknown}.`;
  }
}

/** A mark the readout draws after what it says: a glyph with a name and a tip, for a state that used to be a sentence. */
export type ReadoutMark = {
  readonly icon: IconName;
  /** What it means, in a few words: its accessible name and the first line of its tip. */
  readonly label: string;
  /** One sentence more, for the tip and the description. */
  readonly detail?: string | undefined;
  readonly count?: number | undefined;
  readonly tone?: ChipTone | undefined;
};

export type Readout = {
  /** The bold part: a time, or the name of the mode. */
  readonly title: string;
  /** The quiet part: how long ago, or what is shown, in a few words. */
  readonly detail: string;
  /** Following now: the readout leads with the live dot, which pulses. */
  readonly live?: boolean | undefined;
  /** One sentence more for the tip of the live dot: how old what is shown may be. */
  readonly liveDetail?: string | undefined;
  /** What else is known about the time, as marks: a time that was observed has none. */
  readonly marks?: readonly ReadoutMark[] | undefined;
};

/** How long after a time the caller's now is: `4 d 21 h ago`. */
const agoFrom = (context: TextContext, instant: bigint): string => agoText(context.now - instant);

/** What is known about a time, as a mark: none for a time that was observed, which is the common one, else the glyph of the state; a gap says the last time that was watched in its tip. */
export function coverageMark(
  context: TextContext,
  coverage: TimeCoverage,
): ReadoutMark | undefined {
  switch (coverage.state) {
    case 'observed':
      return undefined;
    case 'partial':
      return { icon: 'circle-half', label: WORDS.partlyObserved, tone: 'muted' };
    case 'not-observed':
      return {
        icon: 'eye-off',
        label: WORDS.notObserved,
        detail: `Last known: ${instantText(context, BigInt(coverage.lastKnown), false)}`,
        tone: 'warning',
      };
    case 'before-start':
      return { icon: 'history', label: WORDS.beforeStart, tone: 'info' };
    case 'unknown':
      return { icon: 'circle-dashed', label: WORDS.coverageUnknown, tone: 'muted' };
  }
}

/** A time in the past: the time and its zone, how long ago, and a mark for what is known about it when that is not the common case. */
export function pastReadout(
  context: TextContext,
  instant: bigint,
  coverage: TimeCoverage,
): Readout {
  const mark = coverageMark(context, coverage);
  return {
    title: namedInstantText(context, instant),
    detail: agoFrom(context, instant),
    marks: mark === undefined ? [] : [mark],
  };
}

/** Following now: the live dot and the word, and the caller's sentence for the tip of the dot (`Updated Dec 4, 14:20:07.`). */
export function liveReadout(detail: string | undefined): Readout {
  return { title: WORDS.live, detail: '', live: true, liveDetail: detail };
}

/** Two times side by side: how far apart in which zone, and a mark with the number of gaps between them when there are any. */
export function compareReadout(
  context: TextContext,
  data: DataModel,
  a: bigint,
  b: bigint,
): Readout {
  const gaps = gapsBetween(data.bands, a, b);
  const apart = b >= a ? b - a : a - b;
  return {
    title: WORDS.compare,
    detail: `${durationText(apart)} \u00b7 ${zoneNameAt(a, context.zone)}`,
    marks:
      gaps === 0
        ? []
        : [{ icon: 'eye-off', label: WORDS.gapsBetween, count: gaps, tone: 'warning' }],
  };
}

const DAY_MILLIS = 86_400_000;

/**
 * A window in words. A window of whole days says its days (`Dec 4 · 1 day`, `Dec 4 to Dec 6 · 3 days`); any other says both ends and how
 * long it is (`Dec 4, 14:19 to Dec 7, 11:42 · 2 d 21 h`).
 */
export function windowWords(context: TextContext, from: bigint, to: bigint): string {
  const start = civilAt(from, context.zone);
  const end = civilAt(to, context.zone);
  const whole =
    start.hour === 0 &&
    start.minute === 0 &&
    start.second === 0 &&
    end.hour === 0 &&
    end.minute === 0 &&
    end.second === 0;
  if (whole) {
    const days = Math.round(
      (Date.UTC(end.year, end.month - 1, end.day) -
        Date.UTC(start.year, start.month - 1, start.day)) /
        DAY_MILLIS,
    );
    if (days >= 1) {
      const last = civilAt(to - MICROS.day, context.zone);
      return days === 1
        ? `${dayText(start, context.referenceYear)} · 1 day`
        : `${dayText(start, context.referenceYear)} to ${dayText(last, context.referenceYear)} · ${days} days`;
    }
  }

  return `${instantText(context, from, false)} to ${instantText(context, to, false)} · ${durationText(to - from)}`;
}

/** The label above the grips of a window: both ends to the minute, and how long. */
export const windowLabel = (context: TextContext, from: bigint, to: bigint): string =>
  `${instantText(context, from, false)} to ${instantText(context, to, false)} · ${durationText(to - from)}`;

/** `Dec 4, 14:00 and 15:00`: two times of a day, the day said once. */
function betweenText(context: TextContext, from: bigint, to: bigint): string {
  const a = civilAt(from, context.zone);
  const b = civilAt(to, context.zone);
  return a.year === b.year && a.month === b.month && a.day === b.day
    ? `${dayText(a, context.referenceYear)}, ${clockText(a, false)} and ${clockText(b, false)}`
    : `${instantText(context, from, false)} and ${instantText(context, to, false)}`;
}

/** A stretch shorter than a minute is told to the second: to the minute its two ends would read the same. */
const exact = (band: Band): boolean => band.end - band.start < MICROS.minute;

const stretch = (context: TextContext, band: Band): string =>
  `${instantText(context, band.start, exact(band))} to ${instantText(context, band.end, exact(band))} (${durationText(band.end - band.start)}${band.text === '' ? '' : `, ${band.text}`})`;

/**
 * The description of the whole strip, for a screen reader: the range, where history starts, the gaps, and where the changes are. It
 * lists what the strip shows so that no fact is only drawn.
 */
export function summaryText(context: TextContext, data: DataModel): string {
  const parts: string[] = [
    `Range ${dayText(civilAt(data.from, context.zone), context.referenceYear)} to ${dayText(civilAt(data.to, context.zone), context.referenceYear)}.`,
  ];
  const bands = data.bands;
  if (bands === undefined) {
    parts.push(`${WORDS.coverageUnknown}.`);
  } else {
    const before = bands
      .filter((band) => band.kind === 'before-start')
      .reduce<Band | undefined>(
        (latest, band) => (latest === undefined || band.end > latest.end ? band : latest),
        undefined,
      );
    if (before !== undefined) {
      parts.push(`History starts ${instantText(context, before.end, false)}.`);
    }

    const gaps = bands.filter((band) => band.kind === 'not-observed');
    const first = gaps[0];
    if (first === undefined) {
      parts.push('No gaps.');
    } else {
      const totals = gapTotals(bands);
      const rest = gaps.length - 1;
      parts.push(
        rest === 0
          ? `${WORDS.notObserved}: ${stretch(context, first)}.`
          : `${WORDS.notObserved}: ${stretch(context, first)}; and ${counted(rest, 'more gap')}, ${durationText(totals.total)} in all.`,
      );
    }

    const partial = bands.filter((band) => band.kind === 'partial');
    const firstPartial = partial[0];
    if (firstPartial !== undefined) {
      parts.push(
        `${WORDS.partlyObserved}: ${stretch(context, firstPartial)}${partial.length > 1 ? `; and ${partial.length - 1} more` : ''}.`,
      );
    }
  }

  const buckets = data.buckets;
  if (buckets !== undefined) {
    const total = buckets.reduce((sum, bucket) => sum + bucket.count, 0);
    const undated = buckets
      .filter((bucket) => !bucket.dated)
      .reduce((sum, bucket) => sum + bucket.count, 0);
    if (total === 0) {
      parts.push('No changes.');
    } else {
      const busiest = buckets
        .filter((bucket) => bucket.dated)
        .reduce<(typeof buckets)[number] | undefined>(
          (best, bucket) => (best === undefined || bucket.count > best.count ? bucket : best),
          undefined,
        );
      const where =
        busiest === undefined
          ? ''
          : `; most between ${betweenText(context, busiest.from, busiest.from + data.bucketWidth)}`;
      parts.push(`${counted(total, 'change')}${where}.`);
      if (undated > 0) {
        parts.push(`${undated} found after a gap, time unknown.`);
      }
    }
  }

  return parts.join(' ');
}

export type ListRow = {
  readonly range: string;
  readonly state: string;
  readonly duration: string;
  readonly note: string;
};

const STATE_WORDS: Readonly<Record<Band['kind'], string>> = {
  observed: WORDS.observed,
  partial: WORDS.partlyObserved,
  'not-observed': WORDS.notObserved,
  'before-start': WORDS.beforeStart,
};

/** The coverage as rows of a table: each stretch with its state, how long it lasted and its reason or note. */
export function coverageRows(context: TextContext, data: DataModel): readonly ListRow[] {
  return (data.bands ?? []).map((band) => ({
    range: `${instantText(context, band.start, exact(band))} to ${instantText(context, band.end, exact(band))}`,
    state: STATE_WORDS[band.kind],
    duration: durationText(band.end - band.start),
    note: band.text,
  }));
}

export type BusyRow = { readonly range: string; readonly count: number; readonly dated: boolean };

/** The most changes in one bucket, busiest first: the density of changes as a short list. */
export function busiestRows(
  context: TextContext,
  data: DataModel,
  limit: number,
): readonly BusyRow[] {
  return [...(data.buckets ?? [])]
    .sort((a, b) => b.count - a.count || (a.from < b.from ? -1 : a.from > b.from ? 1 : 0))
    .slice(0, limit)
    .map((bucket) => ({
      range: bucket.dated
        ? betweenText(context, bucket.from, bucket.from + data.bucketWidth)
        : `${WORDS.undatedChanges}, from ${instantText(context, bucket.from, false)}`,
      count: bucket.count,
      dated: bucket.dated,
    }));
}

/**
 * What a band says when the pointer rests on it, one line: its name, what is not known of it when that is named (the kinds of a band that was partly observed, as the caller's note gives them), and its range: `Not observed · Nov 26, 19:20 \u2013 Nov 27, 09:05`.
 * The time before history starts has no range to name: only its name is a fact worth a tip. A tip is a name: the caller's longer note is the strip's accessible description.
 */
export function bandTip(context: TextContext, band: Band): string {
  if (band.kind === 'before-start') {
    return WORDS.beforeStart;
  }

  const word =
    band.kind === 'not-observed'
      ? WORDS.notObserved
      : band.kind === 'partial'
        ? WORDS.partlyObserved
        : WORDS.observed;
  const named = band.kind === 'partial' && band.text !== '' ? `${word}: ${band.text}` : word;
  return `${named} \u00b7 ${instantText(context, band.start, exact(band))} \u2013 ${instantText(context, band.end, exact(band))}`;
}

/** What the tick where the record begins says when the pointer rests on it, one line: `History starts Dec 4, 16:22`. */
export const startTip = (context: TextContext, start: bigint): string =>
  `${WORDS.historyStarts} ${instantText(context, start, false)}`;
