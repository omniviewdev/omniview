import type { AgeFormatter } from './ageClock';

type ElapsedUnit = readonly [size: number, name: string];

const SECONDS: ElapsedUnit = [1, 's'];
const ELAPSED_UNITS: readonly ElapsedUnit[] = [[86_400, 'd'], [3600, 'h'], [60, 'min'], SECONDS];

/**
 * A span of seconds in human units, two of them at most: `7 s`, `6 min 12 s`, `1 h 2 min`, `3 d 4 h`, `3 d`. Whole seconds (rounded), never
 * negative, a unit left out when its count is 0. A span that is not a finite number gives `''`: the caller draws a missing mark.
 *
 * This is the span of a task or a run (the `elapsed` cell). An amount of seconds in a list or a chart is `formatUnit(value, 'seconds')`, one
 * unit and one decimal. The signals plan's S6 builds on both; do not write a third.
 */
export function formatElapsed(seconds: number): string {
  if (!Number.isFinite(seconds)) {
    return '';
  }

  const total = Math.max(0, Math.round(seconds));
  // The largest unit the span reaches (seconds for none, so 0 reads `0 s`), and the one below it for the remainder.
  const unit = ELAPSED_UNITS.find(([size]) => total >= size) ?? SECONDS;
  const [size, name] = unit;
  const below = ELAPSED_UNITS[ELAPSED_UNITS.indexOf(unit) + 1];
  const rest = below === undefined ? 0 : Math.floor((total % size) / below[0]);
  return `${Math.floor(total / size)} ${name}${rest === 0 || below === undefined ? '' : ` ${rest} ${below[1]}`}`;
}

/**
 * The time since a start, as `formatElapsed` says it, for the page's one age clock (`useAge`): the label changes each second below an
 * hour, each minute below a day and each hour after, and `changesAt` says exactly when. A start in the future reads `0 s` until it
 * comes. A start that is not a finite time reads `''` and never changes. A finished span needs no clock: it is
 * `formatElapsed((until - since) / 1000)`.
 */
export const elapsedSince: AgeFormatter = (date, now) => {
  const start = date.getTime();
  if (!Number.isFinite(start)) {
    return { text: '', changesAt: Infinity };
  }

  const elapsed = Math.floor((now - start) / 1000);
  if (elapsed < 0) {
    return { text: formatElapsed(0), changesAt: start };
  }

  const step = elapsed < 3600 ? 1 : elapsed < 86_400 ? 60 : 3600;
  return {
    text: formatElapsed(elapsed),
    changesAt: start + (Math.floor(elapsed / step) + 1) * step * 1000,
  };
};
