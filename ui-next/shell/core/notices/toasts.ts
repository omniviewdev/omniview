import { maxSeverity } from './policy';
import { LIMITS, type RecordView, type Severity, type ToastItem } from './types';

// The stack (ch16 S79, O6; the mock's `toastEntries`, and the audit QA-SF-13): at most three toasts, the summary toast included, newest at the bottom. With more than three eligible the two newest
// and one summary toast on top that stands for the rest ("3 more notifications", whose button Show opens the centre), so no record is lost; it carries the worst severity it hides.

/** The id of the summary toast: not a record. */
export const SUMMARY = '__summary';
/** The id of the toast that stands for questions. */
const QUESTIONS = '__questions';

/** A toast the model holds: a record, and whether it stays until the user acts. Entries come in arrival order. */
export type StackEntry = { readonly id: string; readonly sticky: boolean };

const keyOf = (id: string): string => `notice:toast:${id}`;

type Live = { readonly entry: StackEntry; readonly record: RecordView };

const itemOf = ({ entry, record }: Live): ToastItem =>
  Object.freeze({
    key: keyOf(entry.id),
    id: entry.id,
    record,
    summary: undefined,
    sticky: entry.sticky,
    urgent: record.urgent,
  });

/** The newest that there are places for, under a summary of the rest. */
function folded(
  live: readonly Live[],
  places: number,
  id: string,
  asks: boolean,
): readonly ToastItem[] {
  if (live.length <= places) {
    return live.map(itemOf);
  }

  const hidden = live.slice(0, live.length - (places - 1));
  let worst: Severity = 'info';
  for (const { record } of hidden) {
    worst = maxSeverity(worst, record.severity);
  }

  const summary: ToastItem = Object.freeze({
    key: keyOf(id),
    id,
    record: undefined,
    summary: Object.freeze({
      count: hidden.length,
      severity: worst,
      ids: Object.freeze(hidden.map(({ entry }) => entry.id)),
      asks,
    }),
    sticky: true,
    urgent: false,
  });
  return [summary, ...live.slice(hidden.length).map(itemOf)];
}

/**
 * The toasts to show, top first: the newest records in arrival order, under a summary toast when records are hidden. A toast whose record is gone is skipped.
 * Questions stand below the rest, where nothing pushes them away, and are folded only with each other. Of the places, the rest has always one.
 */
export function composeStack(
  entries: readonly StackEntry[],
  view: (id: string) => RecordView | undefined,
  limit: number = LIMITS.toasts,
): readonly ToastItem[] {
  const questions: Live[] = [];
  const others: Live[] = [];
  for (const entry of entries) {
    const record = view(entry.id);
    if (record !== undefined) {
      (record.asks === true ? questions : others).push({ entry, record });
    }
  }

  const places = others.length === 0 ? limit : Math.min(questions.length, limit - 1);
  return Object.freeze([
    ...folded(others, limit - places, SUMMARY, false),
    ...folded(questions, places, QUESTIONS, true),
  ]);
}
