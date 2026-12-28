import type { ChromeBar, ChromeSeat } from './types';

// Test support only: nothing in the product imports this file. The shell seats what the host gives it for the items of a bar and draws nothing of them itself, so a test of where it seats them draws a stand-in for what the host would load.

/** A bar that has nothing: the stand-in below reads nothing of it. */
const NOTHING: ChromeBar = {
  subscribe: () => () => undefined,
  ids: () => [],
  entry: () => undefined,
  arrangeable: () => false,
  activate: () => undefined,
  hide: () => undefined,
  failed: () => undefined,
  arrangement: {
    subscribe: () => () => undefined,
    getSnapshot: () => ({ items: [], layout: undefined, unwritable: undefined }),
    write: () => undefined,
  },
  customize: {
    subscribe: () => () => undefined,
    getSnapshot: () => undefined,
    open: () => undefined,
    close: () => undefined,
  },
};

/** The seat of a bar whose items are one element with `text`, found by `testId`. */
export function standInSeat(testId: string, text: string): ChromeSeat {
  return { bar: NOTHING, Items: () => <span data-testid={testId}>{text}</span> };
}
