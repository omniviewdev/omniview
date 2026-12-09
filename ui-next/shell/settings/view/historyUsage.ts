// What the Resource history page says of how much the history holds, as plain data over what the host reports: how full the history is against its size limit, how long the limit keeps it at the rate it has grown so far, and what each
// connection holds. No React and no host call: a test reads it with a fake usage and a fake clock.
//
// What the host can say. The size is the whole history's (`Info.usage`): one number for the file, none for a connection, so a connection has no size of its own and none is made up. What a connection has is the live resources it reaches now
// (`Catalog`, while it is connected) and the instant its own history begins (`Info.historyStart`, while it reaches something). The growth is not reported at all: the rate here is the history's mean over the time it holds, which the host
// gives as its start. A connection has no growth of its own either, so no connection is marked for growing fast; one is marked large by its share of the resources that are recorded, and only while the history is near its limit.

/** The share of the size limit at which the history is marked near it. */
export const NEAR_LIMIT = 0.8;

/** The days the limit would take to be reached, at the rate so far, within which the history is marked near it. */
export const FILLS_WITHIN_DAYS = 14;

/**
 * The days of history needed before a rate is read from it. The first listing of every connection is written in the first hours and is no growth: the first days overstate it, so the limit is not projected from less than this.
 * A history that has not held this much shows its fill and no days.
 */
export const RATE_AFTER_DAYS = 2;

/** The share of the recorded resources that a connection must hold more than to be marked large while the history is near its limit. A connection is never marked for being the only one. */
export const LARGE_SHARE = 0.5;

const DAY_MS = 86_400_000;
const MEBIBYTE = 1_048_576;

/** Where the history stands against its limit: within it, near it (a person may still act), or at it, where the oldest history is deleted to stay under. */
export type Level = 'within' | 'near' | 'at';

export type HistoryFigures = {
  /** What the history uses and what it may use, in bytes. */
  readonly used: number;
  readonly limit: number;
  /** `used` as a share of `limit`: one is the limit, and more is past it. */
  readonly fill: number;
  readonly level: Level;
  /** The days of history the limit keeps at the rate so far: the days held, when the history is at its limit. Absent while the history has not held `RATE_AFTER_DAYS`, and while it holds nothing. */
  readonly keptDays: number | undefined;
};

/** An instant of the host (decimal microseconds since the epoch, as text) in milliseconds, or `undefined` when it is empty or is none. */
export function instantMs(instant: string): number | undefined {
  return /^\d+$/.test(instant) ? Number(BigInt(instant) / 1000n) : undefined;
}

/** The figures of the history: `usedBytes` of `limitMiB`, with `start` the instant its oldest history begins and `now` the time in milliseconds. */
export function historyFigures(usedBytes: number, limitMiB: number, start: string, now: number): HistoryFigures {
  const limit = limitMiB * MEBIBYTE;
  const fill = usedBytes / limit;
  const began = instantMs(start);
  const days = began === undefined ? 0 : (now - began) / DAY_MS;
  // The rate is the bytes the history holds over the days it holds them. It is the mean since the history began, and not the latest: nothing finer is reported.
  const keptDays = days >= RATE_AFTER_DAYS && usedBytes > 0 ? (limit * days) / usedBytes : undefined;
  const leftDays = keptDays === undefined ? undefined : keptDays - days;
  const level: Level = fill >= 1 ? 'at' : fill >= NEAR_LIMIT || (leftDays !== undefined && leftDays <= FILLS_WITHIN_DAYS) ? 'near' : 'within';
  return { used: usedBytes, limit, fill, level, keptDays };
}

const UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB'] as const;

/** A size in binary units, as the size limit is set (in mebibytes): `0 B`, `850 MiB`, `1.4 GiB`, `12 GiB`. */
export function sizeText(bytes: number): string {
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024;
    unit += 1;
  }

  return `${unit === 0 || value >= 10 ? String(Math.round(value)) : value.toFixed(1)} ${UNITS[unit]}`;
}

/** The days the limit keeps, as a number with its sign of estimate: `~4 d`, and `~1 y` for a year or more. */
export function daysText(days: number): string {
  return days >= 365 ? `~${String(Math.round(days / 365))} y` : `~${String(Math.max(1, Math.round(days)))} d`;
}

/** The day an instant falls on, as `Dec 4, 2026`; empty for an instant that is none. */
export function dayText(instant: string): string {
  const ms = instantMs(instant);
  return ms === undefined ? '' : new Intl.DateTimeFormat('en-US', { dateStyle: 'medium' }).format(new Date(ms));
}

/** What a connection holds, as far as the host says: the live resources it reaches now and when its own history begins. Each is absent when the host does not say it, which is never zero. */
export type ConnectionFigures = {
  readonly resources: number | undefined;
  /** The count is a lower bound: the host listed only part of what the connection reaches. */
  readonly atLeast: boolean;
  /** The instant the connection's history begins. */
  readonly since: string | undefined;
};

export const UNKNOWN: ConnectionFigures = { resources: undefined, atLeast: false, since: undefined };

/** The resources of every connection that has a count, in all: what a share is a share of. */
export const totalResources = (figures: Iterable<ConnectionFigures>): number => {
  let total = 0;
  for (const { resources } of figures) {
    total += resources ?? 0;
  }

  return total;
};

/** A connection's share of the resources that are recorded, 0 to 1, or `undefined` when it has no count or nothing is counted. */
export const shareOf = (resources: number | undefined, total: number): number | undefined => (resources === undefined || total <= 0 ? undefined : resources / total);

/**
 * Whether a connection is marked large: it holds more than `LARGE_SHARE` of the recorded resources, the history is near its limit or at it, and at least two connections have a count (the only one holds all of it, which says nothing). The mark is the
 * connection's share of what is recorded, and not its size on disk, which the host does not report.
 */
export const isLarge = (share: number | undefined, level: Level, counted: number): boolean => share !== undefined && level !== 'within' && counted > 1 && share > LARGE_SHARE;
