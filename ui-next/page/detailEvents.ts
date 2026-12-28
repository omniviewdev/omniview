import type { ChartAnnotation } from '@omniviewdev/kit';
import { CELL_LIMITS } from '../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { clipText } from './sectionClip';
import { firstOf, own } from './sectionLimits';

// The events of an Overview: what happened to the object, drawn on each of its charts. They are a plugin's data, so one that cannot be drawn is left out here: the kit refuses a whole set for one of them.

/** The events the page reads of a view. */
export const MAX_EVENTS = 10_000;

/** The most a `Date` holds, on both sides of 1970. */
const MAX_TIME = 8.64e15;
const isTime = (value: unknown): value is number =>
  typeof value === 'number' && Math.abs(value) <= MAX_TIME;
const isTone = (value: unknown): value is ChartAnnotation['tone'] =>
  value === 'info' || value === 'warning' || value === 'error';

/** An event as own data, with its words on one line of a bounded length: nothing when it has no id, no words or no valid time. */
function eventOf(given: unknown): ChartAnnotation | undefined {
  const id = own(given, 'id');
  const label = own(given, 'label');
  const startMs = own(given, 'startMs');
  const end = own(given, 'endMs');
  const tone = own(given, 'tone');
  if (
    typeof id !== 'string' ||
    id.trim() === '' ||
    typeof label !== 'string' ||
    !isTime(startMs) ||
    (end !== undefined && (!isTime(end) || end < startMs))
  ) {
    return undefined;
  }

  // Cut before it is read whole: the words are the plugin's, of any length.
  const words = clipText(
    label.trimStart().slice(0, CELL_LIMITS.text).replace(/\s+/g, ' ').trim(),
    CELL_LIMITS.word,
  );
  return words === ''
    ? undefined
    : {
        id,
        label: words,
        startMs,
        endMs: end === startMs ? undefined : end,
        tone: isTone(tone) ? tone : 'info',
      };
}

/** What `read` answers, or nothing when it throws: the events are read above the cards, so what they do is not a card's failure. */
function attempt<T>(read: () => T): T | undefined {
  try {
    return read();
  } catch {
    return undefined;
  }
}

/** The events a view gives that can be drawn: the first of each id. */
export function readEvents(given: unknown): readonly ChartAnnotation[] {
  const events = new Map<string, ChartAnnotation>();
  for (const one of attempt(() => firstOf(given, MAX_EVENTS)) ?? []) {
    const event = attempt(() => eventOf(one));
    if (event !== undefined && !events.has(event.id)) {
      events.set(event.id, event);
    }
  }

  return [...events.values()];
}
