import { UNITS } from './vocabulary';
import type { UnitId } from './vocabulary';

/**
 * Options of `formatUnit`.
 */
export type FormatUnitOptions = {
  /**
   * The most fraction digits a scaled value shows, from 0 to 20; trailing zeros are dropped (`1.5 GiB`, never `1.50 GiB`). Unset, each
   * dimension keeps its own rule. Bytes below a KiB are whole numbers whatever the precision says.
   */
  readonly precision?: number;
};

/**
 * One step of a scale: it holds a value from `size` (in the unit's base) up to the next step. `fixed` keeps `digits` whatever the
 * precision says (a byte is whole); `one` is the word when the scaled value is exactly 1.
 */
type Step = {
  readonly size: number;
  readonly suffix: string;
  readonly digits: number;
  readonly fixed?: true;
  readonly one?: string;
};

/** A scale, smallest step first. */
type Scale = readonly [Step, ...Step[]];

const KIB = 1024;

/** The size scale of the design mock: whole bytes, whole KiB and MiB with thousands grouped, then GiB and TiB with one decimal. */
const BYTE_STEPS: Scale = [
  { size: 1, suffix: ' B', digits: 0, fixed: true },
  { size: KIB, suffix: ' KiB', digits: 0 },
  { size: KIB ** 2, suffix: ' MiB', digits: 0 },
  { size: KIB ** 3, suffix: ' GiB', digits: 1 },
  { size: KIB ** 4, suffix: ' TiB', digits: 1 },
];

const SECOND_STEPS: Scale = [
  { size: 0.001, suffix: ' ms', digits: 1 },
  { size: 1, suffix: ' s', digits: 1 },
  { size: 60, suffix: ' min', digits: 1 },
  { size: 3600, suffix: ' h', digits: 1 },
  { size: 86_400, suffix: ' d', digits: 1 },
];

/** Millicores below one core, as the platforms that schedule by cores say them. */
const CORE_STEPS: Scale = [
  { size: 0.001, suffix: ' m', digits: 1 },
  { size: 1, suffix: ' cores', digits: 2, one: ' core' },
];

/** The registry's `per` words, as the text that follows a rate. Exhaustive over the generated list: a new word fails to compile here. */
const PER_SUFFIX: Readonly<Record<NonNullable<(typeof UNITS)[number]['per']>, string>> = {
  seconds: '/s',
};

const FRACTION_LIMIT = 20;
const groupers: Intl.NumberFormat[] = [];

/** `en-US` on purpose: a list reads the same on every machine, and the one the design mock draws. The formatter for each digit count is made once. */
function grouped(value: number, digits: number): string {
  let grouper = groupers[digits];
  if (grouper === undefined) {
    grouper = new Intl.NumberFormat('en-US', { maximumFractionDigits: digits });
    groupers[digits] = grouper;
  }

  return grouper.format(value);
}

/** Rounds half away from zero in the decimal text of the number (`toFixed`); `-0` becomes `0`. */
function rounded(value: number, digits: number): number {
  const result = Number(value.toFixed(digits));
  return result === 0 ? 0 : result;
}

function precisionOf(options: FormatUnitOptions | undefined): number | undefined {
  const given = options?.precision;
  if (given === undefined || !Number.isFinite(given)) {
    return undefined;
  }

  return Math.min(FRACTION_LIMIT, Math.max(0, Math.trunc(given)));
}

/**
 * A value on a scale: the largest step it reaches, rounded to the step's digits. With `carry`, a value that rounds up to the next step's
 * size reads in that step (`59.96 s` is `1 min`, not `60 s`); without it the step is kept (`1,024 KiB`), which is how the design mock's
 * sizes read.
 */
function onScale(
  value: number,
  steps: Scale,
  precision: number | undefined,
  carry: boolean,
): string {
  const magnitude = Math.abs(value);
  const digits = (step: Step): number =>
    step.fixed === true || precision === undefined ? step.digits : precision;
  let step = steps.findLast((candidate) => magnitude >= candidate.size) ?? steps[0];
  let scaled = rounded(value / step.size, digits(step));
  const next = steps[steps.indexOf(step) + 1];
  if (carry && next !== undefined && Math.abs(scaled) * step.size >= next.size) {
    step = next;
    scaled = rounded(value / step.size, digits(step));
  }

  return `${grouped(scaled, digits(step))}${scaled === 1 && step.one !== undefined ? step.one : step.suffix}`;
}

/**
 * A value in the registry's unit (`UNITS`, generated from the SDK) as the text a person reads. The value is always in the unit's base
 * (bytes, seconds, cores, a ratio of 0 to 1, a percent of 0 to 100); the scale to KiB, ms or millicores happens here and nowhere else, so
 * every list, section and chart says an amount the same way.
 *
 * - `bytes`: `12 B`, `1,023 B`, `1 KiB`, `1,000 MiB`, `32 GiB`, `2.5 TiB` (whole KiB and MiB with thousands grouped, one decimal from GiB).
 * - `seconds`: `250 ms`, `7 s`, `2.5 min`, `1.5 h`, `3 d`, one decimal at most.
 * - `cores`: millicores below one (`250 m`), else cores with two decimals at most (`1.25 cores`).
 * - `ratio` and `percent`: `42.5%`, one decimal at most; a ratio of 1 is `100%`.
 * - `count` and `none`: the number with thousands grouped and two decimals at most, and no word after it.
 * - A rate (`per`) says the unit then `/s`: `1.5 MiB/s`, `1,200/s`.
 *
 * A value that is not a finite number, or a unit that is not in the registry, gives `''`: the caller draws a missing mark.
 *
 * The signals plan's S6 (time-series charts, stat values) builds on this one formatter; do not write a second.
 */
export function formatUnit(value: number, unit: UnitId, options?: FormatUnitOptions): string {
  if (!Number.isFinite(value)) {
    return '';
  }

  const entry = UNITS.find((known) => known.id === unit);
  if (entry === undefined) {
    return '';
  }

  const precision = precisionOf(options);
  const rate = entry.per === null ? '' : PER_SUFFIX[entry.per];
  switch (entry.dimension) {
    case 'bytes':
      return `${onScale(value, BYTE_STEPS, precision, false)}${rate}`;
    case 'seconds':
      return `${onScale(value, SECOND_STEPS, precision, true)}${rate}`;
    case 'cores':
      return `${onScale(value, CORE_STEPS, precision, true)}${rate}`;
    case 'ratio': {
      const percent = entry.id === 'ratio' ? value * 100 : value;
      return `${grouped(rounded(percent, precision ?? 1), precision ?? 1)}%${rate}`;
    }

    case 'count':
    case 'none':
      return `${grouped(rounded(value, precision ?? 2), precision ?? 2)}${rate}`;
  }
}
