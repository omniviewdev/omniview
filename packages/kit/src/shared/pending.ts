import { createContext, useContext } from 'react';

/**
 * Whether the collection a toolbar belongs to has nothing to work on yet (its rows are on their way). A `DataView` provides it from its `loading` state, so the controls in its toolbar
 * (a search, a filter bar) are unavailable without the caller passing it to each; a control's own `pending` prop wins where it is given.
 */
export const PendingContext = createContext(false);

/** The pending state of a control: its own prop, else the collection's. */
export function usePending(own: boolean | undefined): boolean {
  const inherited = useContext(PendingContext);
  return own ?? inherited;
}
