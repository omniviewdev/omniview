import type { ColumnSample } from './sample';

// What the text of a list's rows measured the last time the list was drawn, kept per list so that the next time the table is drawn its columns have, from the first frame (the placeholder rows included), the plan the loaded table
// keeps. Numbers only: no row, no text. It lives in memory and is bounded; the oldest list goes first.

/** Most lists remembered. */
export const MAX_FIT_PLANS = 48;

const plans = new Map<string, ReadonlyMap<string, ColumnSample>>();

/** What the list measured when it was last drawn with rows; undefined when it has not been. */
export function recallPlan(key: string): ReadonlyMap<string, ColumnSample> | undefined {
  return plans.get(key);
}

export function rememberPlan(key: string, samples: ReadonlyMap<string, ColumnSample>): void {
  plans.delete(key);
  plans.set(key, samples);
  if (plans.size > MAX_FIT_PLANS) {
    plans.delete(plans.keys().next().value!);
  }
}

/** Forgets every list, for tests. */
export function forgetPlans(): void {
  plans.clear();
}

/** How many lists are remembered, for tests. */
export function planCount(): number {
  return plans.size;
}
