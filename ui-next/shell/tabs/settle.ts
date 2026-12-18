import { PENDING_DELAY_MS } from '@omniviewdev/kit';
import { createContext, useContext, useLayoutEffect } from 'react';

/**
 * How long a tab keeps the page it was showing while the page it moved to loads. It is the delay of the kit's skeletons (`PENDING_DELAY_MS`), so the hold ends exactly when a skeleton would show: a person sees the old page and then the content or a
 * skeleton, never the new page's empty body.
 */
export const PAGE_HOLD_MS = PENDING_DELAY_MS;

/** What the page host gives the page it is drawing for the tab: a page calls it (`useReportSettled`) when it has drawn something meaningful, so the host shows it at once instead of when the hold ends. Null where nobody waits: a page that is on screen already, or one the host is replacing. */
export const SettleContext = createContext<(() => void) | null>(null);

/**
 * What the window gives every page that settles, whether or not a tab waits for it: told each time a page, or the window's state with no tab, has drawn something meaningful. The window's startup marks take
 * the first (`ui_interactive`, ui-next/telemetry/startup.ts). Null where nothing listens.
 */
export const WindowSettledContext = createContext<(() => void) | null>(null);

/** The page drew its first meaningful state (rows, an empty or failed state, an object): the shell may show it in place of the page before. Reporting more than once, or on a page nobody is waiting for, does nothing. */
export function useReportSettled(settled: boolean): void {
  const report = useContext(SettleContext);
  const windowSettled = useContext(WindowSettledContext);
  useLayoutEffect(() => {
    if (settled) {
      report?.();
      windowSettled?.();
    }
  }, [settled, report, windowSettled]);
}
