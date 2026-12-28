/**
 * Ticks and their labels for a stretch of time, at the granularity the room allows: days when each gets a label's width, hours when
 * the range is a day or two, months when it is a year, and so on. Ticks stand on the zone's own clock (a day starts at the zone's
 * midnight, which in a zone with summer time is sometimes 23 or 25 hours after the last), so a label always sits under the time it
 * names.
 */
import { MONTHS, WEEKDAYS_SHORT } from './format';
import { civilMillis, civilOf, instantOfCivil, type Civil } from './zone';

export type TickUnit = 'second' | 'minute' | 'hour' | 'day' | 'week' | 'month' | 'year';

export type TickMark = {
  /** Pixels from the left of the strip. */
  readonly x: number;
  /** A tick that starts something larger than its step: a midnight among hours, a month among days, a year among months. */
  readonly major: boolean;
};

export type TickLabel = {
  /** The middle of the part of the label's cell that is in view. */
  readonly x: number;
  readonly text: string;
  /** A weekend day: set in the quieter colour. */
  readonly dim: boolean;
};

export type TickPlan = {
  readonly unit: TickUnit;
  /** How many of the unit between two ticks. */
  readonly every: number;
  readonly marks: readonly TickMark[];
  readonly labels: readonly TickLabel[];
};

type Step = { readonly unit: TickUnit; readonly every: number };

const SECOND = 1000;
const MINUTE = 60 * SECOND;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

/** From the finest step to the coarsest: the plan takes the first one whose cells are wide enough for their labels. */
const LADDER: readonly Step[] = [
  ...[1, 2, 5, 10, 15, 30].map((every): Step => ({ unit: 'second', every })),
  ...[1, 2, 5, 10, 15, 30].map((every): Step => ({ unit: 'minute', every })),
  ...[1, 2, 3, 6, 12].map((every): Step => ({ unit: 'hour', every })),
  ...[1, 2].map((every): Step => ({ unit: 'day', every })),
  ...[1, 2].map((every): Step => ({ unit: 'week', every })),
  ...[1, 3, 6].map((every): Step => ({ unit: 'month', every })),
  ...[1, 2, 5, 10, 20, 50, 100].map((every): Step => ({ unit: 'year', every })),
];

/** Nominal milliseconds of a unit, to choose a step by; the ticks themselves are placed on the calendar. */
const NOMINAL: Readonly<Record<TickUnit, number>> = {
  second: SECOND,
  minute: MINUTE,
  hour: HOUR,
  day: DAY,
  week: 7 * DAY,
  month: 30.4375 * DAY,
  year: 365.25 * DAY,
};

/** Pixels a cell needs for the label that is typical of its unit, and the gap to the next. */
function cellNeeds(unit: TickUnit, compact: boolean): number {
  switch (unit) {
    case 'second':
      return 64;
    case 'minute':
    case 'hour':
      return 52;
    case 'day':
      return compact ? 28 : 56;
    case 'week':
      return 54;
    case 'month':
      return 38;
    case 'year':
      return 40;
  }
}

/** A label is set at about 7 px a character in the strip's 12 px type, digits included. */
const labelWidth = (text: string): number => text.length * 7;

const two = (value: number): string => (value < 10 ? `0${value}` : String(value));

/** Whole-number milliseconds from the start of a calendar day of the zone's clock, as a civil count. */
const dayStartOf = (civil: Civil): number => Date.UTC(civil.year, civil.month - 1, civil.day);

/** The civil counts at which cells of a step begin, from the one at or before `fromMillis` to the first at or after `toMillis`. */
function boundaries(
  fromMillis: number,
  toMillis: number,
  step: Step,
  timeZone: string,
): readonly number[] {
  const first = civilOf(fromMillis, timeZone);
  const dayStart = dayStartOf(first);
  const found: number[] = [];
  const reached = (civil: number) => instantOfCivil(civil, timeZone) >= toMillis;

  switch (step.unit) {
    case 'second':
    case 'minute':
    case 'hour': {
      const size =
        step.every * (step.unit === 'second' ? SECOND : step.unit === 'minute' ? MINUTE : HOUR);
      let civil = dayStart + Math.floor((civilMillis(first) - dayStart) / size) * size;
      for (let guard = 0; guard < 4000; guard += 1) {
        found.push(civil);
        if (reached(civil)) {
          break;
        }

        civil += size;
      }

      break;
    }

    case 'day':
    case 'week': {
      const size = step.every * (step.unit === 'day' ? 1 : 7);
      let civil =
        step.unit === 'day'
          ? dayStart - (Math.floor(dayStart / DAY) % size) * DAY
          : dayStart - ((first.weekday + 6) % 7) * DAY;
      if (step.unit === 'week') {
        civil -= (Math.floor(civil / (7 * DAY)) % step.every) * 7 * DAY;
      }

      for (let guard = 0; guard < 4000; guard += 1) {
        found.push(civil);
        if (reached(civil)) {
          break;
        }

        civil += size * DAY;
      }

      break;
    }

    case 'month': {
      let index = first.year * 12 + (first.month - 1);
      index -= index % step.every;
      for (let guard = 0; guard < 4000; guard += 1) {
        const civil = Date.UTC(Math.floor(index / 12), index % 12, 1);
        found.push(civil);
        if (reached(civil)) {
          break;
        }

        index += step.every;
      }

      break;
    }

    case 'year': {
      let year = first.year - (first.year % step.every);
      for (let guard = 0; guard < 4000; guard += 1) {
        const civil = Date.UTC(year, 0, 1);
        found.push(civil);
        if (reached(civil)) {
          break;
        }

        year += step.every;
      }

      break;
    }
  }

  return found;
}

/** The label of a cell and whether it starts something larger. `civil` is the wall clock at the start of the cell. */
function describeCell(
  unit: TickUnit,
  civil: Civil,
  compact: boolean,
): { readonly text: string; readonly major: boolean } {
  const month = MONTHS[civil.month - 1] ?? '';
  const weekday = WEEKDAYS_SHORT[civil.weekday] ?? '';
  const midnight = civil.hour === 0 && civil.minute === 0 && civil.second === 0;
  switch (unit) {
    case 'second':
      return {
        text: `${two(civil.hour)}:${two(civil.minute)}:${two(civil.second)}`,
        major: midnight,
      };
    case 'minute':
    case 'hour':
      return {
        text: midnight
          ? compact
            ? `${month} ${civil.day}`
            : `${weekday} ${civil.day}`
          : `${two(civil.hour)}:${two(civil.minute)}`,
        major: midnight,
      };
    case 'day':
      if (civil.day === 1) {
        return { text: compact ? `${month} 1` : `${weekday} ${month} 1`, major: true };
      }

      return { text: compact ? String(civil.day) : `${weekday} ${civil.day}`, major: false };
    case 'week':
      return { text: `${month} ${civil.day}`, major: civil.day <= 7 };
    case 'month':
      return { text: civil.month === 1 ? String(civil.year) : month, major: civil.month === 1 };
    case 'year':
      return { text: String(civil.year), major: civil.year % 10 === 0 };
  }
}

/**
 * The ticks and labels for `fromMillis..toMillis` drawn `width` pixels wide, in the zone `timeZone`. `compact` shortens the labels
 * (`21` for `Sat 21`). Labels that would run into one another are left out, those that start something larger first.
 */
export function planTicks(input: {
  readonly fromMillis: number;
  readonly toMillis: number;
  readonly width: number;
  readonly timeZone: string;
  readonly compact: boolean;
}): TickPlan {
  const { fromMillis, toMillis, width, timeZone, compact } = input;
  const span = toMillis - fromMillis;
  if (!(span > 0) || !(width > 0)) {
    return { unit: 'day', every: 1, marks: [], labels: [] };
  }

  const pixelsPerMilli = width / span;
  const step = LADDER.find(
    (candidate) =>
      NOMINAL[candidate.unit] * candidate.every * pixelsPerMilli >=
      cellNeeds(candidate.unit, compact),
  ) ??
    LADDER[LADDER.length - 1] ?? { unit: 'year', every: 100 };

  const civils = boundaries(fromMillis, toMillis, step, timeZone);
  const cells = civils.map((civil) => {
    const at = instantOfCivil(civil, timeZone);
    return { at, x: (at - fromMillis) * pixelsPerMilli, civil: civilOf(at, timeZone) };
  });

  const marks: TickMark[] = [];
  const candidates: Array<{
    x: number;
    text: string;
    dim: boolean;
    major: boolean;
    width: number;
  }> = [];
  cells.forEach((cell, index) => {
    const described = describeCell(step.unit, cell.civil, compact);
    if (cell.x >= -0.5 && cell.x <= width + 0.5) {
      marks.push({ x: cell.x, major: described.major });
    }

    const next = cells[index + 1];
    if (next === undefined) {
      return;
    }

    const visibleFrom = Math.max(cell.x, 0);
    const visibleTo = Math.min(next.x, width);
    const size = labelWidth(described.text);
    if (visibleTo - visibleFrom < size) {
      return;
    }

    const dim =
      (step.unit === 'day' || step.unit === 'week') &&
      (cell.civil.weekday === 0 || cell.civil.weekday === 6);
    candidates.push({
      x: (visibleFrom + visibleTo) / 2,
      text: described.text,
      dim,
      major: described.major,
      width: size,
    });
  });

  // Greedy placement, the labels that start something larger first, so that `Dec 1` is kept over the `2` beside it.
  const kept = new Set<number>();
  const taken: Array<readonly [number, number]> = [];
  const place = (priority: boolean) => {
    candidates.forEach((label, index) => {
      if (label.major !== priority || kept.has(index)) {
        return;
      }

      const left = label.x - label.width / 2 - 4;
      const right = label.x + label.width / 2 + 4;
      if (taken.every(([from, to]) => right <= from || left >= to)) {
        kept.add(index);
        taken.push([left, right]);
      }
    });
  };

  place(true);
  place(false);

  return {
    unit: step.unit,
    every: step.every,
    marks,
    labels: candidates
      .filter((_label, index) => kept.has(index))
      .map(({ x, text, dim }) => ({ x, text, dim })),
  };
}
