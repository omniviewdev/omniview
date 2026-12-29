import { keepSaid } from './face';
import type { Context } from './resolve';
import { changeTab, historyOf, patch, placeOf, type Step } from './state';
import type { ClosedTab, Tab, TabRoute, TabsState } from './types';

/**
 * Says the routes of the tabs in fuller words, on screen, behind it, closed and in their histories: `to` answers another route for a place whose route left out what is known now, and the very same one for the rest. A tab is where it was, so nothing else of it changes: no visit, no
 * order of use, no page drawn again (`Location.place`), and nothing that was typed or kept is lost. The same state when no route changes.
 */
export function restate(
  state: TabsState,
  ctx: Context,
  to: (route: TabRoute) => TabRoute,
): Step<undefined> {
  const said = <T extends Pick<Tab, 'location' | 'history' | 'face'>>(
    tab: T,
  ): Pick<Tab, 'location' | 'history' | 'face'> | undefined => {
    const { history } = tab;
    const at = tab.location;
    const route = to(at.route);
    const entries = history.entries.map((entry, i) => (i === history.index ? route : to(entry)));
    if (entries.every((entry, i) => entry === history.entries[i])) {
      return undefined;
    }

    const looked = ctx.plugins.look(route);
    return {
      history: historyOf(entries, history.index, history.states, history.own),
      ...(route === at.route
        ? { location: at, face: tab.face }
        : {
            location: Object.freeze({ ...at, route, key: looked.key, place: placeOf(at) }),
            face: keepSaid(looked.face, tab.face),
          }),
    };
  };

  const tabs = Object.fromEntries(
    state.order.flatMap((id) => {
      const next = said(state.tabs[id]);
      return next === undefined ? [] : [[id, changeTab(state.tabs[id], next)] as const];
    }),
  );
  const closed = state.closed.map((entry): ClosedTab => {
    const next = said(entry);
    return next === undefined ? entry : Object.freeze({ ...entry, ...next });
  });
  const reopens = closed.some((entry, i) => entry !== state.closed[i]);
  return {
    state:
      Object.keys(tabs).length === 0 && !reopens
        ? state
        : patch(state, {
            tabs: Object.freeze({ ...state.tabs, ...tabs }),
            closed: reopens ? Object.freeze(closed) : state.closed,
          }),
    result: undefined,
  };
}
