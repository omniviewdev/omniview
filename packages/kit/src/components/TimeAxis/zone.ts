/**
 * Wall-clock time in a zone. The parts never read a clock; they only ask what the wall clock said in a zone at an instant they were
 * given. The answer comes from `Intl`, whose formatters are slow to make and are kept by zone.
 */

/** Which wall clock the strip speaks: the viewer's own, or UTC. */
export type TimeZoneMode = 'local' | 'utc';

export type Civil = {
  readonly year: number;
  /** 1 to 12. */
  readonly month: number;
  readonly day: number;
  readonly hour: number;
  readonly minute: number;
  readonly second: number;
  /** 0 is Sunday. */
  readonly weekday: number;
};

const WEEKDAY_INDEX: Readonly<Record<string, number>> = {
  Sun: 0,
  Mon: 1,
  Tue: 2,
  Wed: 3,
  Thu: 4,
  Fri: 5,
  Sat: 6,
};

const formatters = new Map<string, Intl.DateTimeFormat>();
const abbreviations = new Map<string, Intl.DateTimeFormat>();

function wallFormatter(timeZone: string): Intl.DateTimeFormat {
  let found = formatters.get(timeZone);
  if (found === undefined) {
    found = new Intl.DateTimeFormat('en-US', {
      timeZone,
      hourCycle: 'h23',
      weekday: 'short',
      year: 'numeric',
      month: 'numeric',
      day: 'numeric',
      hour: 'numeric',
      minute: 'numeric',
      second: 'numeric',
    });
    formatters.set(timeZone, found);
  }

  return found;
}

/** The zone the viewer's machine is in, as an IANA name; `UTC` when the engine will not say. */
export function environmentZone(): string {
  try {
    return new Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  } catch {
    return 'UTC';
  }
}

function known(timeZone: string): boolean {
  try {
    wallFormatter(timeZone);
    return true;
  } catch {
    return false;
  }
}

/**
 * The IANA name the wall clock of `mode` is read in: `UTC` for UTC; for local time the zone the caller named, else the machine's own.
 * A name the engine does not know reads as the machine's zone.
 */
export function resolveZone(mode: TimeZoneMode, timeZone: string | undefined): string {
  if (mode === 'utc') {
    return 'UTC';
  }

  return timeZone !== undefined && timeZone !== '' && known(timeZone)
    ? timeZone
    : environmentZone();
}

/** What the wall clock of `timeZone` said at `millis` since the epoch. */
export function civilOf(millis: number, timeZone: string): Civil {
  if (timeZone === 'UTC') {
    const date = new Date(millis);
    return {
      year: date.getUTCFullYear(),
      month: date.getUTCMonth() + 1,
      day: date.getUTCDate(),
      hour: date.getUTCHours(),
      minute: date.getUTCMinutes(),
      second: date.getUTCSeconds(),
      weekday: date.getUTCDay(),
    };
  }

  const parts: Record<string, string> = {};
  for (const part of wallFormatter(timeZone).formatToParts(millis)) {
    parts[part.type] = part.value;
  }

  return {
    year: Number(parts.year),
    month: Number(parts.month),
    day: Number(parts.day),
    hour: Number(parts.hour),
    minute: Number(parts.minute),
    second: Number(parts.second),
    weekday: WEEKDAY_INDEX[parts.weekday ?? ''] ?? 0,
  };
}

/** The wall clock as a count of milliseconds, as if it were UTC: the one number a calendar step is done on. */
export const civilMillis = (civil: Civil): number =>
  Date.UTC(civil.year, civil.month - 1, civil.day, civil.hour, civil.minute, civil.second);

/** How far east of UTC the zone's clock stood at `millis`, in milliseconds (a minus for the Americas). */
export function offsetAt(millis: number, timeZone: string): number {
  if (timeZone === 'UTC') {
    return 0;
  }

  return civilMillis(civilOf(millis, timeZone)) - Math.floor(millis / 1000) * 1000;
}

/**
 * The instant at which the zone's wall clock read `civil` (as `civilMillis` counts it). A clock reading that did not exist (the hour a
 * clock skips) is placed just after the skip, and one that happened twice is placed at its first time.
 */
export function instantOfCivil(civil: number, timeZone: string): number {
  if (timeZone === 'UTC') {
    return civil;
  }

  const first = civil - offsetAt(civil, timeZone);
  return civil - offsetAt(first, timeZone);
}

/** The zone's short name at an instant: `CST`, `CEST`, `GMT+5:30`, `UTC`. */
export function zoneAbbreviation(millis: number, timeZone: string): string {
  if (timeZone === 'UTC') {
    return 'UTC';
  }

  let found = abbreviations.get(timeZone);
  if (found === undefined) {
    found = new Intl.DateTimeFormat('en-US', { timeZone, timeZoneName: 'short' });
    abbreviations.set(timeZone, found);
  }

  return (
    found.formatToParts(millis).find((part) => part.type === 'timeZoneName')?.value ?? timeZone
  );
}
