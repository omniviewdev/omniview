import type { Tab, TabId, TabsState } from '../tabs/types';
import { activePageOf } from './active';

/** Where an entry of the rail leads: nowhere (the app is on screen), to a tab of the app, or to the page the app opens with when it has none to go back to. */
export type RailTarget =
  | { readonly kind: 'here' }
  | { readonly kind: 'tab'; readonly id: TabId }
  | { readonly kind: 'landing' };

/** The tab of an app that was shown last, by the order of use and never by the strip. `undefined` for an app with none, or with only tabs that were opened behind and never shown. */
export function recentTabOf(state: TabsState, app: string): Tab | undefined {
  const id = state.recent.find((one) => state.tabs[one]?.location.route.plugin === app);
  return id === undefined ? undefined : state.tabs[id];
}

/** The rail holds no state: which entry is current is the app of the page on screen (`activePageOf`), and this is what choosing one does. It goes to the tab of the app that was used last; with none that was shown, to the only tab the app has, and with several to the landing: which of them is a guess. It names no connection, so a landing is never opened on one that nobody chose. */
export function railTarget(state: TabsState, app: string): RailTarget {
  if (activePageOf(state)?.location.route.plugin === app) {
    return { kind: 'here' };
  }

  const last = recentTabOf(state, app)?.id;
  if (last !== undefined) {
    return { kind: 'tab', id: last };
  }

  const open = state.order.filter((id) => state.tabs[id]?.location.route.plugin === app);
  return open.length === 1 ? { kind: 'tab', id: open[0] } : { kind: 'landing' };
}
