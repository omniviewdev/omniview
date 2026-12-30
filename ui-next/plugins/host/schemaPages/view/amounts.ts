import type { UnitId } from '@omniviewdev/kit';

// The amounts, lengths of time and times that a view reads, by the rules of the SDK's `pkg/view` (`ParseAmount`, `ParseDuration`), so that `ov view check` and the page say the same of a value. `testdata` holds the SDK's cases.

/** The most characters of a text that is read as an amount or as a length of time. */
const LONGEST = 64;

/** What the suffix of an amount multiplies by, or, negated, divides by: a fraction of the base unit is divided by a whole number, which is exact where a multiplication is not. */
const SCALES: ReadonlyMap<string, number> = new Map([
  ['', 1],
  ['n', -1e9],
  ['u', -1e6],
  ['m', -1e3],
  ['k', 1e3],
  ['M', 1e6],
  ['G', 1e9],
  ['T', 1e12],
  ['P', 1e15],
  ['E', 1e18],
  ['Ki', 2 ** 10],
  ['Mi', 2 ** 20],
  ['Gi', 2 ** 30],
  ['Ti', 2 ** 40],
  ['Pi', 2 ** 50],
  ['Ei', 2 ** 60],
]);

const AMOUNT = /^([+-]?(?:\d+(?:\.\d*)?|\.\d+))(.*)$/s;
const EXPONENT = /^[eE][+-]?\d+$/;

/**
 * An amount as a quantity of a resource is written ("1500m", "384Gi", "1.5e3") in the base unit of `unit`; `undefined` for a text that is no amount or one that no number holds. In seconds an amount has no suffix: "1m" reads as a minute to a person and as a
 * thousandth of a second to the rules of an amount.
 */
export function parseAmount(text: string, unit: UnitId | undefined): number | undefined {
  const found = text.length <= LONGEST ? AMOUNT.exec(text) : null;
  if (found === null) {
    return undefined;
  }

  const [, number = '', suffix = ''] = found;
  const exponent = EXPONENT.test(suffix);
  const scale = SCALES.get(suffix);
  if (unit === 'seconds' && suffix !== '' && !exponent) {
    return undefined;
  }

  if (scale === undefined && !exponent) {
    return undefined;
  }

  const read =
    scale === undefined
      ? Number(text)
      : scale < 0
        ? Number(number) / -scale
        : Number(number) * scale;
  return Number.isFinite(read) ? read : undefined;
}

const NANOSECONDS: Readonly<Record<string, number>> = {
  ns: 1,
  us: 1e3,
  µs: 1e3,
  μs: 1e3,
  ms: 1e6,
  s: 1e9,
  m: 60e9,
  h: 3600e9,
};
/** A number and its unit, as Go writes them. The longer units stand first. */
const PART = /(\d*)(?:\.(\d*))?(ns|us|µs|μs|ms|s|m|h)/y;
/** The most nanoseconds that Go's duration holds. */
const MOST = 2 ** 63;

function goDuration(text: string): number | undefined {
  const sign = text.startsWith('-') ? -1 : 1;
  const rest = text.startsWith('-') || text.startsWith('+') ? text.slice(1) : text;
  if (rest === '0') {
    return 0;
  }

  let total = 0;
  PART.lastIndex = 0;
  do {
    const part = PART.exec(rest);
    if (part === null) {
      return undefined;
    }

    const [, whole = '', fraction = '', unit = ''] = part;
    if (whole === '' && fraction === '') {
      return undefined;
    }

    const each = NANOSECONDS[unit] ?? 0;
    total += Number(whole) * each + Math.trunc(Number(`0.${fraction}`) * each);
  } while (PART.lastIndex < rest.length);

  return total < MOST ? (sign * total) / 1e9 : undefined;
}

/** ISO 8601 without years and months, whose lengths are not fixed. Only seconds have a fraction. */
const ISO = /^P(?:(\d+)W)?(?:(\d+)D)?(T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+(?:\.\d+)?)S)?)?$/;
const ISO_SECONDS = [604_800, 86_400, 3600, 60, 1] as const;

function isoDuration(text: string): number | undefined {
  const found = ISO.exec(text);
  if (found === null) {
    return undefined;
  }

  const [, weeks, days, clock, hours, minutes, seconds] = found;
  const parts = [weeks, days, hours, minutes, seconds];
  // A T is followed by a part of the time, and a duration has a part at all.
  if (clock === 'T' || parts.every((part) => part === undefined)) {
    return undefined;
  }

  const total = parts.reduce(
    (sum, part, at) => sum + Number(part ?? 0) * (ISO_SECONDS[at] ?? 0),
    0,
  );
  return Number.isFinite(total) ? total : undefined;
}

/** A length of time in seconds: as Go writes one ("30s", "1h30m", where m is a minute), or as ISO 8601 does ("PT1M", "P1DT12H"). */
export function parseDuration(text: string): number | undefined {
  // The most is of bytes, and a micro sign is two.
  const micro = text.length > LONGEST ? 0 : text.length - text.replaceAll(/[µμ]/g, '').length;
  if (text.length + micro > LONGEST) {
    return undefined;
  }

  return text.startsWith('P') ? isoDuration(text) : goDuration(text);
}

const RFC3339 =
  /^(\d{4})-(\d\d)-(\d\d)T([01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:\.\d+)?(?:Z|[+-](?:[01]\d|2[0-3]):[0-5]\d)$/;

/** The instant of an RFC 3339 time, in epoch milliseconds; `undefined` for any other text and for a day that no month has. */
export function parseTime(text: string): number | undefined {
  const found = RFC3339.exec(text);
  if (found === null) {
    return undefined;
  }

  const [, year, month, day] = found;
  const date = new Date(0);
  date.setUTCFullYear(Number(year), Number(month) - 1, Number(day));
  const at = date.getUTCMonth() === Number(month) - 1 ? Date.parse(text) : Number.NaN;
  return Number.isFinite(at) ? at : undefined;
}
