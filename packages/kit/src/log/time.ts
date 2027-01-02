// The clock of a line: `HH:MM:SS.mmm`, from the RFC 3339 text the backend sent. The mock shows it in the viewer's local time (`clock(l.t)`, shell-panel.js 129-132 and the default `ts: 'local'` of 1572) and, when the
// reader chose UTC (the Timestamps option, 2666), in UTC with a `Z` after it (1708). Read for the rows in the window when they render; a line that has no time, or text that is not one, has an empty clock.
import type { LogTimestamps } from './types';

const RFC3339 =
  /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:?\d{2})?$/;

const two = (value: number): string => (value < 10 ? `0${value}` : String(value));

/**
 * The instant `timestamp` names, in ms since the epoch; undefined when it is empty or not a time. Written out and not left to `Date.parse`: the backend's text has nine digits of fraction, which the two engines
 * do not read alike.
 */
export function instantOf(timestamp: string): number | undefined {
  const match = RFC3339.exec(timestamp);
  if (match === null) {
    return undefined;
  }

  const [, year, month, day, hour, minute, second, fraction, zone] = match;
  const parts = [Number(month), Number(day), Number(hour), Number(minute), Number(second)] as const;
  if (
    parts[0] < 1 ||
    parts[0] > 12 ||
    parts[1] < 1 ||
    parts[1] > 31 ||
    parts[2] > 23 ||
    parts[3] > 59 ||
    parts[4] > 59
  ) {
    return undefined;
  }

  // The first three digits of the fraction are the milliseconds; a shorter one is padded on the right ("5" is 500).
  const millis = Number((fraction ?? '').slice(0, 3).padEnd(3, '0'));
  let offset = 0;
  if (zone !== undefined && zone !== 'Z') {
    const sign = zone.startsWith('-') ? -1 : 1;
    const digits = zone.slice(1).replace(':', '');
    offset = sign * (Number(digits.slice(0, 2)) * 60 + Number(digits.slice(2, 4))) * 60_000;
  }

  const instant =
    Date.UTC(Number(year), parts[0] - 1, parts[1], parts[2], parts[3], parts[4], millis) - offset;
  return Number.isNaN(instant) ? undefined : instant;
}

/** What says when a line was written: the number of a feed that has one (`LogFeedLine.atUs`), else its text. */
type Timed = { readonly timestamp: string; readonly atUs?: number | undefined };

/** The instant of a line in ms since the epoch, with the fraction its number has; undefined when it says none. */
export function lineInstant({ timestamp, atUs }: Timed): number | undefined {
  return atUs !== undefined && Number.isSafeInteger(atUs) ? atUs / 1000 : instantOf(timestamp);
}

/** The time of a line written out, for a tip and an export: its own text, and for a line that has the number alone, that number as RFC 3339 in UTC to the microsecond. */
export function timeText({ timestamp, atUs }: Timed): string {
  if (timestamp !== '' || atUs === undefined || !Number.isSafeInteger(atUs)) {
    return timestamp;
  }

  const micros = ((atUs % 1000) + 1000) % 1000;
  return `${new Date((atUs - micros) / 1000).toISOString().slice(0, -1)}${String(micros).padStart(3, '0')}Z`;
}

/** The clock of `timestamp` (a text, or an instant in ms), in local time or, with `utc`, in UTC; '' when it is empty or not a time. */
export function formatClock(
  timestamp: string | number | undefined,
  { utc = false }: { readonly utc?: boolean } = {},
): string {
  const instant = typeof timestamp === 'string' ? instantOf(timestamp) : timestamp;
  if (instant === undefined) {
    return '';
  }

  const date = new Date(instant);
  const h = utc ? date.getUTCHours() : date.getHours();
  const m = utc ? date.getUTCMinutes() : date.getMinutes();
  const s = utc ? date.getUTCSeconds() : date.getSeconds();
  const ms = utc ? date.getUTCMilliseconds() : date.getMilliseconds();
  return `${two(h)}:${two(m)}:${two(s)}.${String(ms).padStart(3, '0')}`;
}

/**
 * The clock of a line as a row shows it and a copy carries it: `HH:MM:SS.mmm` in local time, `HH:MM:SS.mmmZ` in UTC, where the `Z` says which clock it is (the mock writes it after its UTC clock, shell-panel.js 1708).
 * Empty for a line that has no time, in either zone.
 */
export function formatStamp(
  timestamp: string | number | undefined,
  timestamps: LogTimestamps,
): string {
  const utc = timestamps === 'utc';
  const clock = formatClock(timestamp, { utc });
  return utc && clock !== '' ? `${clock}Z` : clock;
}

/** The date and the clock of a line, in the zone that its row shows: `2026-11-22 10:30:00.123`, with a Z in UTC. Empty for a line that has no time. */
export function formatDated(instant: number | undefined, timestamps: LogTimestamps): string {
  if (instant === undefined) {
    return '';
  }

  const date = new Date(instant);
  const [year, month, day] =
    timestamps === 'utc'
      ? [date.getUTCFullYear(), date.getUTCMonth(), date.getUTCDate()]
      : [date.getFullYear(), date.getMonth(), date.getDate()];
  return `${String(year)}-${two(month + 1)}-${two(day)} ${formatStamp(instant, timestamps)}`;
}
