import { MONTHS } from '../TimeAxis/format';
import { civilMillis, civilOf, zoneAbbreviation } from '../TimeAxis/zone';

const MINUTE = 60_000;
const two = (value: number) => String(value).padStart(2, '0');

/** The part of a moment's words before its time of day: "Dec 14, ", or nothing without one. */
const dayIn = (words: string) => /^.*, /.exec(words)?.[0] ?? '';

/** The words of a stretch from those of its ends, the day once when both are in it. `daily`: the words are dates alone. */
export function spanText(from: string, to: string, daily = false): string {
  const day = daily ? '' : dayIn(from);
  return from === to
    ? from
    : `${from}–${day !== '' && to.startsWith(day) ? to.slice(day.length) : to}`;
}

/** The words for the times of events beside a chart from `start` to `end`: to the minute, and with no date while all of them and the window are in one day. */
export function eventWords(
  events: ReadonlyArray<{ readonly startMs: number; readonly endMs?: number | undefined }>,
  start: number,
  end: number,
  timeZone: string,
): (event: { readonly startMs: number; readonly endMs?: number | undefined }) => string {
  const minute = (time: number) => Math.floor(time / MINUTE) * MINUTE;
  const times = [
    start,
    end,
    ...events.flatMap(({ startMs, endMs = startMs }) => [startMs, endMs]),
  ].map(minute);
  const { daily, text } = timeWords(
    [...new Set(times)].sort((a, b) => a - b),
    timeZone,
  );
  const day = daily ? '' : dayIn(text(minute(start)));
  const short = times.every((time) => text(time).startsWith(day)) ? day.length : 0;
  const words = (time: number) => text(minute(time)).slice(short);
  return ({ startMs, endMs = startMs }) => spanText(words(startMs), words(endMs), daily);
}

/**
 * The words for the instants of a table, the shortest that tell them apart, all in one form: a date for daily readings, else the time of day, with seconds or milliseconds when an instant needs them, the year
 * when they span two, and the zone's name when its offset changes among them (a clock change repeats an hour).
 */
export function timeWords(
  instants: readonly number[],
  timeZone: string,
): { readonly daily: boolean; readonly text: (timeMs: number) => string } {
  let daily = instants.length > 1;
  let seconds = false;
  let millis = false;
  let years = false;
  let zones = false;
  let year: number | undefined;
  let offset: number | undefined;
  let before: number | undefined;
  for (const instant of instants) {
    const civil = civilOf(instant, timeZone);
    const second = Math.floor(instant / 1000) * 1000;
    const wall = civilMillis(civil);
    const shift = wall - second;
    // A clock change at midnight gives one date two midnights.
    daily &&= civil.hour === 0 && civil.minute === 0 && instant % MINUTE === 0 && wall !== before;
    before = wall;
    seconds ||= instant % MINUTE !== 0;
    millis ||= instant !== second;
    years ||= civil.year !== (year ??= civil.year);
    zones ||= shift !== (offset ??= shift);
  }

  return {
    daily,
    text: (timeMs) => {
      const civil = civilOf(timeMs, timeZone);
      const day = `${MONTHS[civil.month - 1] ?? ''} ${String(civil.day)}${years ? `, ${String(civil.year)}` : ''}`;
      if (daily) {
        return day;
      }

      const part = millis
        ? `.${String(Math.floor(timeMs) - Math.floor(timeMs / 1000) * 1000).padStart(3, '0')}`
        : '';
      return `${day}, ${two(civil.hour)}:${two(civil.minute)}${seconds ? `:${two(civil.second)}${part}` : ''}${zones ? ` ${zoneAbbreviation(timeMs, timeZone)}` : ''}`;
    },
  };
}
