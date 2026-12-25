import { MONTHS } from '../TimeAxis/format';
import { civilMillis, civilOf, zoneAbbreviation } from '../TimeAxis/zone';

const MINUTE = 60_000;
const two = (value: number) => String(value).padStart(2, '0');

/**
 * The words for the instants of a table, the shortest that tell them apart, all in one form: a date for daily readings, else the time of day, with seconds or milliseconds when an instant needs them, the year
 * when they span two, and the zone's name when its offset changes among them (a clock change repeats an hour).
 */
export function timeWords(instants: readonly number[], timeZone: string): { readonly daily: boolean; readonly text: (timeMs: number) => string } {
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

      const part = millis ? `.${String(Math.floor(timeMs) - Math.floor(timeMs / 1000) * 1000).padStart(3, '0')}` : '';
      return `${day}, ${two(civil.hour)}:${two(civil.minute)}${seconds ? `:${two(civil.second)}${part}` : ''}${zones ? ` ${zoneAbbreviation(timeMs, timeZone)}` : ''}`;
    },
  };
}
