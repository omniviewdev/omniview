import { civilOf, resolveZone } from '../components/TimeAxis/zone';
import type { Civil } from '../components/TimeAxis/zone';

/** What a time shows: the clock (`14:03:07`), the day (`2026-11-16`) or both (`2026-11-16 14:03:07`). */
export type TimeStyle = 'time' | 'datetime' | 'date';

const two = (value: number): string => (value < 10 ? `0${value}` : String(value));

function dayOf({ year, month, day }: Civil): string {
  return `${String(year).padStart(4, '0')}-${two(month)}-${two(day)}`;
}

const clockOf = ({ hour, minute, second }: Civil): string =>
  `${two(hour)}:${two(minute)}:${two(second)}`;

/**
 * The wall clock of the viewer, from the `Date` getters: the engine follows its own zone, including a change of it while the window is
 * open, and no `Intl` formatter is made per call (that costs tens of microseconds, which a column of 5,000 times would pay in full).
 */
function viewerCivil(at: number): Civil {
  const date = new Date(at);
  return {
    year: date.getFullYear(),
    month: date.getMonth() + 1,
    day: date.getDate(),
    hour: date.getHours(),
    minute: date.getMinutes(),
    second: date.getSeconds(),
    weekday: date.getDay(),
  };
}

/**
 * An instant (epoch milliseconds) as the wall clock of a zone said it, in a form that reads the same on every machine: 24-hour, to the
 * second, the year first. The zone is an IANA name (`Europe/Paris`); unset, or a name the engine does not know, it is the viewer's own.
 * The zone follows the daylight-saving rules of its own date, so a clock reads `01:59:59` and then `03:00:00` across a spring change and
 * `01:00:00` twice across an autumn one.
 *
 * A value that is not a finite instant gives `''`: the caller draws a missing mark. Pass an instant, never a clock: this reads none.
 * The age tip (`ageTip`) stays in UTC and is not this formatter's concern.
 *
 * The signals plan's S6 builds on this one formatter (it replaces the log clock's own); do not write a second.
 */
export function formatTime(at: number, style: TimeStyle = 'datetime', zone?: string): string {
  if (!Number.isFinite(at) || Math.abs(at) > 8.64e15) {
    return '';
  }

  const civil =
    zone === undefined || zone === '' ? viewerCivil(at) : civilOf(at, resolveZone('local', zone));
  switch (style) {
    case 'time':
      return clockOf(civil);
    case 'date':
      return dayOf(civil);
    case 'datetime':
      return `${dayOf(civil)} ${clockOf(civil)}`;
  }
}
