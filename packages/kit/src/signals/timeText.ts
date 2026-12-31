import { resolveZone } from '../components/TimeAxis/zone';
import type { TimeStyle } from './formatTime';

/**
 * How much of a time is said. `near` is for a time that is read as so long ago, and says its clock alone today, its weekday within a week and its day before that. `clock` and `moment` are to the minute, `time` and `datetime` to the
 * second, for a tip or where seconds are compared. `listed` is a `datetime` in numbers, for a column of a list, which is narrow and compared from row to row.
 */
export type TimeTextStyle = TimeStyle | 'clock' | 'moment' | 'near' | 'listed';

const DAY = { month: 'short', day: 'numeric' } as const;
const DATE = { ...DAY, year: 'numeric' } as const;
const CLOCK = { hour: 'numeric', minute: '2-digit' } as const;
const SECONDS = { ...CLOCK, second: '2-digit' } as const;
const PARTS = {
  clock: CLOCK,
  time: SECONDS,
  date: DATE,
  moment: { ...DATE, ...CLOCK },
  datetime: { ...DATE, ...SECONDS },
  listed: { year: '2-digit', month: 'numeric', day: 'numeric', ...SECONDS },
  weekday: { weekday: 'short', ...CLOCK },
  day: { ...DAY, ...CLOCK },
} as const satisfies Readonly<Record<string, Intl.DateTimeFormatOptions>>;

/**
 * The way the system writes a time, in the language of the app's own words. The host says it as the language of the document (`en-DE-u-hc-h23`: its region, and 12 or 24 hours), because a web view knows neither. A document that says a
 * language alone goes by the region of the engine's.
 */
function localeOf(said: string): string {
  const language = said === '' ? 'en' : said;
  if (language.includes('-')) {
    return language;
  }

  const region = /-([A-Z]{2}|\d{3})(?:-|$)/.exec(globalThis.navigator?.language ?? '')?.[1];
  return region === undefined ? language : `${language}-${region}`;
}

const formatters = new Map<string, Intl.DateTimeFormat>();

/** One formatter for each form and zone: making one costs tens of microseconds, using one about one. */
function written(at: number, form: keyof typeof PARTS, timeZone: string): string {
  const said = typeof document === 'undefined' ? '' : document.documentElement.lang;
  const key = `${form} ${timeZone} ${said}`;
  let formatter = formatters.get(key);
  if (formatter === undefined) {
    formatter = new Intl.DateTimeFormat(localeOf(said), { ...PARTS[form], timeZone });
    formatters.set(key, formatter);
  }

  return formatter.format(at);
}

/** An instant whose clock in UTC is the viewer's own at `at`. The engine's `Date` follows a change of the system's zone, which a formatter that was made before it does not. */
const wallOf = (at: number): number => at - new Date(at).getTimezoneOffset() * 60_000;

const DAY_MS = 86_400_000;
const dayOf = (wall: number): number => Math.floor(wall / DAY_MS);

function nearForm(wall: number, now: number): keyof typeof PARTS {
  const days = dayOf(now) - dayOf(wall);
  if (days === 0) {
    return 'clock';
  }

  if (Math.abs(days) < 7) {
    return 'weekday';
  }

  return new Date(wall).getUTCFullYear() === new Date(now).getUTCFullYear() ? 'day' : 'moment';
}

/**
 * A time as a person reads it: in the zone, the language and the order of the system the window runs on. The one part that says a date or a clock, in the kit, in the host and in a plugin; a page makes no formatter of its own.
 *
 * `zone` is an IANA name for a time that a person asked to see elsewhere (`UTC`, `Europe/Paris`), with the words that say so beside it; unset, or a name the engine does not know, it is the viewer's own. `now` is what `near` is near
 * to. An instant that is none gives `''`: the caller draws a missing mark.
 *
 * What is not said with it: the clock of a log line and the ticks of a time axis, which are compared digit by digit in one width, and an age (`compactAge`).
 */
export function timeText(
  at: number,
  style: TimeTextStyle = 'moment',
  { zone, now }: { readonly zone?: string | undefined; readonly now?: number | undefined } = {},
): string {
  if (!Number.isFinite(at) || Math.abs(at) > 8.64e15 - DAY_MS) {
    return '';
  }

  const named = zone === undefined || zone === '' ? undefined : resolveZone('local', zone);
  if (named !== undefined) {
    return written(at, style === 'near' ? 'moment' : style, named);
  }

  const wall = wallOf(at);
  return written(wall, style === 'near' ? nearForm(wall, wallOf(now ?? Date.now())) : style, 'UTC');
}
