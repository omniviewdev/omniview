import { MICROS, parseInstant } from '@omniviewdev/kit';

// An instant in words, in the zone the person chose on the axis (Local or UTC). The kit's own formatting is private to its parts, so the page says a moment the same way here: `Dec 2, 14:20:07`, with the year when it is not this year's.
// Pure: nothing reads a clock, and the zone is an argument.

/** Which wall clock the page speaks, as the axis's zone toggle chooses. */
export type ZoneMode = 'local' | 'utc';

export type ClockZone = {
  readonly zone: ZoneMode;
  /** The IANA name `local` means; the viewer's own when absent. */
  readonly timeZone?: string | undefined;
};

const formatters = new Map<string, Intl.DateTimeFormat>();

function formatter(key: string, make: () => Intl.DateTimeFormat): Intl.DateTimeFormat {
  let found = formatters.get(key);
  if (found === undefined) {
    found = make();
    formatters.set(key, found);
  }

  return found;
}

/** The name `Intl` takes for the zone: `UTC`, the IANA name, or nothing for the runtime's own. */
const nameOf = ({ zone, timeZone }: ClockZone): string | undefined =>
  zone === 'utc' ? 'UTC' : timeZone;

const dateOf = (instant: string): Date | undefined => {
  const count = parseInstant(instant);
  return count === undefined ? undefined : new Date(Number(count / MICROS.millisecond));
};

/** The year of an instant in the zone. */
function yearOf(date: Date, zone: ClockZone): number {
  const name = nameOf(zone);
  const part = formatter(
    `y|${name ?? ''}`,
    () => new Intl.DateTimeFormat('en-US', { year: 'numeric', timeZone: name }),
  )
    .formatToParts(date)
    .find((item) => item.type === 'year');
  return Number(part?.value ?? Number.NaN);
}

/** `Dec 2, 14:20:07` (`Dec 2, 2025, 14:20:07` in another year than `now`'s). Empty text for something that is not an instant. */
export function momentText(instant: string, zone: ClockZone, now: string, seconds = true): string {
  const date = dateOf(instant);
  if (date === undefined) {
    return '';
  }

  const name = nameOf(zone);
  const reference = dateOf(now);
  const other = reference !== undefined && yearOf(date, zone) !== yearOf(reference, zone);
  const key = `m|${name ?? ''}|${seconds ? 's' : 'm'}|${other ? 'y' : ''}`;
  return formatter(
    key,
    () =>
      new Intl.DateTimeFormat('en-US', {
        month: 'short',
        day: 'numeric',
        ...(other ? { year: 'numeric' } : {}),
        hour: '2-digit',
        minute: '2-digit',
        ...(seconds ? { second: '2-digit' } : {}),
        hourCycle: 'h23',
        timeZone: name,
      }),
  ).format(date);
}

/** The zone's short name at an instant (`CST`, `UTC`, `GMT+1`). */
export function zoneName(instant: string, zone: ClockZone): string {
  if (zone.zone === 'utc') {
    return 'UTC';
  }

  const date = dateOf(instant) ?? new Date();
  const name = nameOf(zone);
  return (
    formatter(
      `z|${name ?? ''}`,
      () => new Intl.DateTimeFormat('en-US', { timeZoneName: 'short', timeZone: name }),
    )
      .formatToParts(date)
      .find((item) => item.type === 'timeZoneName')?.value ?? ''
  );
}

/** How long before `now` an instant was, in the short words of a status line: `3 s ago`, `12 min ago`, `4 h ago`, `5 d ago`. An instant in the future, or none, is empty text. */
export function agoShort(instant: string, now: string): string {
  const then = parseInstant(instant);
  const at = parseInstant(now);
  if (then === undefined || at === undefined || then > at) {
    return '';
  }

  const gone = at - then;
  if (gone < MICROS.minute) {
    return `${String(gone / MICROS.second)} s ago`;
  }

  if (gone < MICROS.hour) {
    return `${String(gone / MICROS.minute)} min ago`;
  }

  if (gone < MICROS.day) {
    return `${String(gone / MICROS.hour)} h ago`;
  }

  return `${String(gone / MICROS.day)} d ago`;
}

/** The same, in the words of a sentence: `5 days ago`, `1 hour ago`. */
export function agoLong(instant: string, now: string): string {
  const then = parseInstant(instant);
  const at = parseInstant(now);
  if (then === undefined || at === undefined || then > at) {
    return '';
  }

  const gone = at - then;
  const units: ReadonlyArray<readonly [bigint, string]> = [
    [MICROS.day, 'day'],
    [MICROS.hour, 'hour'],
    [MICROS.minute, 'minute'],
    [MICROS.second, 'second'],
  ];
  for (const [size, word] of units) {
    if (gone >= size) {
      const count = gone / size;
      return `${String(count)} ${word}${count === 1n ? '' : 's'} ago`;
    }
  }

  return 'just now';
}

/** How long a stretch is, in the short words of a button: `45 s`, `10 min`, `3 h 20 min`, `2 d 4 h` (the two largest units that are not zero). */
export function spanText(micros: bigint): string {
  const seconds = micros < 0n ? 0n : micros / MICROS.second;
  const days = seconds / 86_400n;
  const hours = (seconds % 86_400n) / 3_600n;
  const minutes = (seconds % 3_600n) / 60n;
  if (days > 0n) {
    return hours > 0n ? `${String(days)} d ${String(hours)} h` : `${String(days)} d`;
  }

  if (hours > 0n) {
    return minutes > 0n ? `${String(hours)} h ${String(minutes)} min` : `${String(hours)} h`;
  }

  return minutes > 0n ? `${String(minutes)} min` : `${String(seconds % 60n)} s`;
}
