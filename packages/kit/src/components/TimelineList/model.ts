// What the two lists draw, worked out from their rows with no DOM: the rows grouped by calendar day, which of them are options (all of them
// but the day headers), and for each row its clock, the words that name it for a screen reader and the line a copy carries. Pure functions
// of the rows, the zone and the density, so a test pins each.
import {
  civilAt,
  clockText,
  dayText,
  durationText,
  momentText,
  weekdayText,
  yearAt,
  zoneNameAt,
} from '../TimeAxis/format';
import { MICROS, parseInstant, type TimeInstant, type TimeSpan } from '../TimeAxis/instant';
import type { HistoryGap, HistoryStart, TimelineChange, TimelineRow } from './types';
import {
  GAP_MEANING,
  KINDS,
  START_TITLE,
  TIME_UNKNOWN,
  UNDATED_CLOCK,
  daySummary,
  foundAfterGapName,
  foundAfterGapTip,
  gapDetail,
  gapLabel,
  gapName,
  gapTip,
  gapTitle,
  joinSentences,
  sentence,
  spoken,
  startDetail,
  startName,
  startTip,
  visibleChips,
  type Nouns,
} from './words';

/** The header of a calendar day: its words, and how many changes and gaps fall in it when the list spans more than one day (in a list of one day the footer is the count, and the header says no number twice). */
export type DayEntry = {
  readonly type: 'day';
  /** Unique among the entries: the key of the first row of the day. */
  readonly key: string;
  readonly label: string;
  readonly summary: string;
};

/** A row of the list. `first` and `last` say where it sits in its day, for the line that joins the marks on the rail. */
export type RowEntry = {
  readonly type: 'row';
  readonly key: string;
  readonly row: TimelineRow;
  /** Its place among the options: the rows that can take the focus, in order, from 0. */
  readonly option: number;
  readonly first: boolean;
  readonly last: boolean;
};

export type Entry = DayEntry | RowEntry;

export type Timeline = {
  /** The day headers and the rows, in the order drawn. */
  readonly entries: readonly Entry[];
  /** The entry of each option, by option number. */
  readonly options: readonly number[];
  /** The option of each row, by the row's id. */
  readonly optionOf: ReadonlyMap<string, number>;
  /** The entry of the day header each entry sits under (its own for a header); -1 before the first header, which there never is. */
  readonly headerOf: readonly number[];
  /** Rows that are changes, and rows that are gaps: what the footer counts. */
  readonly changes: number;
  readonly gaps: number;
  /** The changes and gaps fall on more than one calendar day: the headers carry the counts of their days. In a list whose changes and gaps are all of one day (the row of the start of the history, which counts for nothing, may stand under a day of its own) they carry none, and the footer says the gaps. */
  readonly spansDays: boolean;
  /** The year of the newest time in the list: a day or a time in another year says its own, as the time axis does. `undefined` when no row has a time. */
  readonly referenceYear: number | undefined;
};

export type TimelineOptions = {
  /** The IANA name of the zone every time is read in. */
  readonly zone: string;
  readonly nouns: Nouns;
};

/** The latest instant a `Date` can show (8.64e15 ms), in microseconds: a later one is read as no time, since no clock can write it. */
const LATEST = 8_640_000_000_000_000_000n;

/** The microseconds an instant names, or `undefined` when the text is not an instant or lies past what a clock can write. */
export function countOf(instant: TimeInstant): bigint | undefined {
  const count = parseInstant(instant);
  return count === undefined || count > LATEST ? undefined : count;
}

/** Where a row is placed in time: when it happened, or for a row of unknown time the end of the span it fell in, or for a gap the end of it. */
function anchorOf(row: TimelineRow): bigint | undefined {
  switch (row.kind) {
    case 'change':
      return row.at === undefined
        ? row.between === undefined
          ? undefined
          : countOf(row.between.to)
        : countOf(row.at);
    case 'gap':
      return countOf(row.span.to);
    case 'start':
      return countOf(row.at);
  }
}

type Group = {
  readonly key: string | undefined;
  readonly rows: number[];
  label: string | undefined;
  changes: number;
  gaps: number;
};

/**
 * The rows grouped by calendar day in the zone, in the order given: the list is never sorted here, because where a row sits is the
 * caller's to say (a change of unknown time sits at the gap it was found after, and a sort by time would give it one). A new group begins
 * when the day of a row differs from the day of the row before it; a row that has no time at all joins the group it follows, or begins one of
 * its own when it comes first.
 */
export function buildTimeline(
  rows: readonly TimelineRow[],
  { zone, nouns }: TimelineOptions,
): Timeline {
  const anchors = rows.map(anchorOf);
  const civils = anchors.map((count) => (count === undefined ? undefined : civilAt(count, zone)));
  const keys = civils.map((civil) =>
    civil === undefined
      ? undefined
      : `${String(civil.year)}-${String(civil.month)}-${String(civil.day)}`,
  );
  let newest: bigint | undefined;
  for (const count of anchors) {
    if (count !== undefined && (newest === undefined || count > newest)) {
      newest = count;
    }
  }

  const referenceYear = newest === undefined ? undefined : yearAt(newest, zone);

  const groups: Group[] = [];
  let current: Group | undefined;
  rows.forEach((row, index) => {
    const key = keys[index];
    if (current === undefined || (key !== undefined && key !== current.key)) {
      current = { key, rows: [], label: undefined, changes: 0, gaps: 0 };
      groups.push(current);
    }

    current.rows.push(index);
    current.changes += row.kind === 'change' ? 1 : 0;
    current.gaps += row.kind === 'gap' ? 1 : 0;
    // The group's key is the first day it is given: a row without a time that opened it leaves it for the first row that has one.
    if (current.label === undefined) {
      const count = anchors[index];
      const civil = civils[index];
      if (count !== undefined && civil !== undefined) {
        current.label = `${weekdayText(count, zone)}, ${dayText(civil, referenceYear)}`;
      }
    }
  });

  const entries: Entry[] = [];
  const options: number[] = [];
  const optionOf = new Map<string, number>();
  const headerOf: number[] = [];
  let changes = 0;
  let gaps = 0;
  const spansDays = groups.filter((group) => group.changes + group.gaps > 0).length > 1;
  for (const group of groups) {
    const header = entries.length;
    const first = rows[group.rows[0] ?? 0];
    entries.push({
      type: 'day',
      key: `day:${first?.id ?? header}`,
      label: group.label ?? TIME_UNKNOWN,
      summary: spansDays ? daySummary(group.changes, group.gaps, nouns) : '',
    });
    headerOf.push(header);
    changes += group.changes;
    gaps += group.gaps;
    group.rows.forEach((rowIndex, place) => {
      const row = rows[rowIndex];
      if (row === undefined) {
        return;
      }

      const option = options.length;
      options.push(entries.length);
      optionOf.set(row.id, option);
      entries.push({
        type: 'row',
        key: row.id,
        row,
        option,
        first: place === 0,
        last: place === group.rows.length - 1,
      });
      headerOf.push(header);
    });
  }

  return { entries, options, optionOf, headerOf, changes, gaps, spansDays, referenceYear };
}

/** How the times of a list are written and in which zone. */
export type FaceContext = {
  /** The IANA name of the zone every time is read in. */
  readonly zone: string;
  /** The year the times are measured from: a time in another year says its own. */
  readonly referenceYear: number | undefined;
  /** The rows are dense: the detail line is not drawn, so it is not read either. */
  readonly dense: boolean;
};

/** A span this long or shorter is written to the second, so that its two ends never read alike. */
const SECONDS_BELOW = 2n * MICROS.minute;

const UNDER_A_SECOND = 'under 1 s';

/** A time as a row's name and copy say it: the day and the clock. */
const stampOf = (count: bigint, context: FaceContext, seconds: boolean): string =>
  momentText(count, context.zone, context.referenceYear, seconds);

/** The two ends of a span, written to the minute (to the second when the span is two minutes or less, so that two ends never read alike). */
function spanStamps(
  span: TimeSpan | undefined,
  context: FaceContext,
): { readonly from: string; readonly to: string } | undefined {
  const from = span === undefined ? undefined : countOf(span.from);
  const to = span === undefined ? undefined : countOf(span.to);
  if (from === undefined || to === undefined) {
    return undefined;
  }

  const seconds = to - from <= SECONDS_BELOW;
  return { from: stampOf(from, context, seconds), to: stampOf(to, context, seconds) };
}

export type ChangeFace = {
  readonly kind: 'change';
  /** The time column: the clock, or `~` when the time is unknown. */
  readonly clock: string;
  readonly dated: boolean;
  /** The tip of the time column of a change found after a gap: that it was, and the span it must have happened in. Not drawn: absent for a change with a time. */
  readonly timeTip: string | undefined;
  /** The headline: the title of a version, or the thing a change happened to. */
  readonly headline: string;
  /** What a screen reader reads for the row: the words it draws, and the ones it keeps off the page (a change found after a gap says when it must have happened). */
  readonly name: string;
  /** What a copy carries: one line. */
  readonly copy: string;
};

export type GapFace = {
  readonly kind: 'gap';
  readonly clock: string;
  /** What the row draws: how long it lasted, and nothing else. */
  readonly title: string;
  /** What the row says in a tip, a line each: when, why and what it means. */
  readonly tip: string;
  readonly name: string;
  readonly copy: string;
};

export type StartFace = {
  readonly kind: 'start';
  readonly clock: string;
  readonly title: string;
  /** What the row says in a tip, a line each: when it starts, why, and what it means. */
  readonly tip: string;
  readonly name: string;
  readonly copy: string;
};

export type Face = ChangeFace | GapFace | StartFace;

const headlineOf = (row: TimelineChange): string =>
  row.subject === undefined ? (row.title ?? '') : `${row.subject.type} ${row.subject.name}`;

function changeFace(row: TimelineChange, context: FaceContext): ChangeFace {
  const count = row.at === undefined ? undefined : countOf(row.at);
  const dated = count !== undefined;
  const between = dated ? undefined : spanStamps(row.between, context);
  const timeTip = dated ? undefined : foundAfterGapTip(between);
  const stamp = dated ? stampOf(count, context, true) : undefined;
  const headline = headlineOf(row);
  const word = KINDS[row.change].word;
  const detail = context.dense ? undefined : row.detail;
  const chips = visibleChips(row.chips);
  const chipWords = chips.shown.map((chip) => chip.text);
  const more = chips.rest === 0 ? undefined : `and ${String(chips.rest)} more.`;
  const name = joinSentences(
    `${stamp ?? TIME_UNKNOWN}.`,
    `${word}.`,
    sentence(headline),
    sentence(detail),
    dated ? undefined : foundAfterGapName(between),
    ...chipWords.map((text) => sentence(spoken(text))),
    more,
  );
  const copy = [
    dated ? `${stamp ?? ''} ${zoneNameAt(count, context.zone)}`.trim() : TIME_UNKNOWN,
    word,
    headline,
    detail,
    dated ? undefined : foundAfterGapName(between),
    chipWords.length === 0
      ? undefined
      : chipWords.join(', ') + (chips.rest === 0 ? '' : ` +${String(chips.rest)}`),
  ]
    .filter((part): part is string => part !== undefined && part.trim() !== '')
    .join(' \u00b7 ');
  return {
    kind: 'change',
    clock: dated ? clockText(civilAt(count, context.zone), true) : UNDATED_CLOCK,
    dated,
    timeTip,
    headline,
    name,
    copy,
  };
}

function gapFace(row: HistoryGap, context: FaceContext): GapFace {
  const from = countOf(row.span.from);
  const to = countOf(row.span.to);
  const stamps = spanStamps(row.span, context);
  const micros = from === undefined || to === undefined ? 0n : to - from;
  const duration =
    micros <= 0n ? undefined : micros < MICROS.second ? UNDER_A_SECOND : durationText(micros);
  const clock = from === undefined ? '?' : clockText(civilAt(from, context.zone), false);
  const title = gapTitle(duration);
  // A span whose ends are not instants is still a gap: it says what the caller said, and that changes in it are unknown.
  const detail =
    stamps === undefined
      ? joinSentences(sentence(row.reason), GAP_MEANING)
      : gapDetail(stamps.from, stamps.to, row.reason);
  const name =
    stamps === undefined
      ? joinSentences(`${title}.`, detail)
      : gapName(stamps.from, stamps.to, duration, row.reason);
  return {
    kind: 'gap',
    clock,
    title: gapLabel(duration),
    tip: gapTip(stamps, duration),
    name,
    copy: `${title} \u00b7 ${detail}`,
  };
}

function startFace(row: HistoryStart, context: FaceContext): StartFace {
  const count = countOf(row.at);
  const stamp = count === undefined ? undefined : stampOf(count, context, true);
  const detail = startDetail(row.text);
  return {
    kind: 'start',
    clock: count === undefined ? '?' : clockText(civilAt(count, context.zone), true),
    title: START_TITLE,
    tip: startTip(stamp),
    name:
      stamp === undefined ? joinSentences(`${START_TITLE}.`, detail) : startName(stamp, row.text),
    copy: [stamp, START_TITLE, detail]
      .filter((part): part is string => part !== undefined && part !== '')
      .join(' \u00b7 '),
  };
}

/** What a row says, in every form the list needs: its clock, what it draws, what it keeps for a tip, its name and its copy. */
export function faceOf(row: TimelineChange, context: FaceContext): ChangeFace;
export function faceOf(row: HistoryGap, context: FaceContext): GapFace;
export function faceOf(row: HistoryStart, context: FaceContext): StartFace;
export function faceOf(row: TimelineRow, context: FaceContext): Face;
export function faceOf(row: TimelineRow, context: FaceContext): Face {
  switch (row.kind) {
    case 'change':
      return changeFace(row, context);
    case 'gap':
      return gapFace(row, context);
    case 'start':
      return startFace(row, context);
  }
}

/** A guess at the height of an entry, in px, until it is measured: enough that the scroll bar is about right and the window is about the right rows. */
export function estimateSize(entry: Entry | undefined, dense: boolean): number {
  if (entry === undefined || entry.type === 'day') {
    return 28;
  }

  const { row } = entry;
  if (row.kind === 'gap') {
    return 36;
  }

  if (row.kind === 'start') {
    return 36;
  }

  const lines = dense ? 0 : row.detail === undefined ? 0 : 1;
  const chips = row.chips === undefined || row.chips.length === 0 ? 0 : dense ? 0 : 1;
  return (dense ? 30 : 34) + lines * 18 + chips * 24;
}

/** The change a Space or a Cmd-click on `id` makes to the two ends of a comparison: it marks A, then B, then moves A; a mark pressed again is taken off. */
export function nextCompare(
  ends: readonly [string | undefined, string | undefined],
  id: string,
): readonly [string | undefined, string | undefined] {
  const [a, b] = ends;
  if (a === id) {
    return [undefined, b];
  }

  if (b === id) {
    return [a, undefined];
  }

  if (a === undefined) {
    return [id, b];
  }

  if (b === undefined) {
    return [a, id];
  }

  return [id, b];
}
