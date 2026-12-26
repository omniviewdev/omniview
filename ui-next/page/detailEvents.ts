import type { ChartAnnotation } from '@omniviewdev/kit';
import { CELL_LIMITS } from '../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { clipText } from './sectionClip';
import { firstOf, own } from './sectionLimits';

// The events of an Overview: what happened to the object, drawn on each of its charts. They are a plugin's data, so one that cannot be drawn is left out here: the kit refuses a whole set for one of them.

export const EVENT_LIMITS = Object.freeze({
  /** The events the page reads of a view. */
  read: 1000,
  /** The events on one chart, its latest: with more, its lines hide what it is about. */
  shown: 12,
});

type PageEvent = Omit<ChartAnnotation, 'label'> & { readonly words: string };

/** The events of a view that can be drawn. `more`: it gave more than the page reads. */
export type PageEvents = { readonly events: readonly PageEvent[]; readonly more: boolean };

/** The most a `Date` holds, on both sides of 1970. */
const MAX_TIME = 8.64e15;
const isTime = (value: unknown): value is number => typeof value === 'number' && Math.abs(value) <= MAX_TIME;
const isTone = (value: unknown): value is ChartAnnotation['tone'] => value === 'info' || value === 'warning' || value === 'error';

/** The events a view gives, read once, as own data: the first of each id that has words and a time, on one line of a bounded length. */
export function readEvents(given: unknown): PageEvents {
  const ids = new Set<string>();
  const events: PageEvent[] = [];
  for (const one of firstOf(given, EVENT_LIMITS.read) ?? []) {
    const id = own(one, 'id');
    const label = own(one, 'label');
    const startMs = own(one, 'startMs');
    const end = own(one, 'endMs');
    const tone = own(one, 'tone');
    if (typeof id !== 'string' || id.trim() === '' || ids.has(id) || typeof label !== 'string' || !isTime(startMs) || (end !== undefined && (!isTime(end) || end < startMs))) {
      continue;
    }

    const words = clipText(label.replace(/\s+/g, ' ').trim(), CELL_LIMITS.word);
    if (words !== '') {
      ids.add(id);
      events.push({ id, words, startMs, endMs: end === startMs ? undefined : end, tone: isTone(tone) ? tone : 'info' });
    }
  }

  return { events, more: Array.isArray(given) && given.length > EVENT_LIMITS.read };
}

type Charted = {
  /** None in a section that the limits do not draw. */
  readonly series: ReadonlyArray<{ readonly points: ReadonlyArray<{ readonly timeMs: number }> }> | undefined;
  readonly range?: { readonly startMs: number; readonly endMs: number } | undefined;
  readonly bucketMs?: number | undefined;
};

/** The window of a chart, as the kit finds it: the one asked for, else its first reading to its last (points are in the order of time). */
function windowOf({ series = [], range, bucketMs = 0 }: Charted): { readonly start: number; readonly end: number } {
  let first = Infinity;
  let last = -Infinity;
  for (const { points } of series) {
    first = Math.min(first, points[0]?.timeMs ?? Infinity);
    last = Math.max(last, points.at(-1)?.timeMs ?? -Infinity);
  }

  return { start: range?.startMs ?? first, end: range?.endMs ?? last + bucketMs };
}

const CLOCK = new Intl.DateTimeFormat('en-US', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
const MOMENT = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
const dayOf = (time: number) => new Date(time).toDateString();

/** The events on one chart: those in its window, the latest `EVENT_LIMITS.shown`, in the order of time and with their time in their words. `cut`: what to say when some are left out. */
export function eventsOf({ events, more }: PageEvents, chart: Charted): { readonly items: readonly ChartAnnotation[]; readonly cut: string | undefined } {
  const { start, end } = windowOf(chart);
  const inside = events
    .filter(({ startMs, endMs }) => (endMs === undefined ? startMs >= start && startMs <= end : startMs < end && endMs > start))
    .sort((a, b) => a.startMs - b.startMs);
  const oneDay = inside.length > 0 && isTime(start) && isTime(end) && dayOf(start) === dayOf(end);
  return {
    items: inside.slice(-EVENT_LIMITS.shown).map(({ words, ...event }) => {
      const { startMs, endMs } = event;
      const short = oneDay && dayOf(startMs) === dayOf(endMs ?? startMs);
      const at = short ? CLOCK : MOMENT;
      const span = endMs === undefined ? '' : `${short ? '–' : ' – '}${at.format(endMs)}`;
      return { ...event, label: `${at.format(startMs)}${span} ${words}` };
    }),
    cut: more ? 'Some events not shown' : inside.length > EVENT_LIMITS.shown ? 'Earlier events not shown' : undefined,
  };
}
