import { sameRoute } from './route';
import type { Context } from './resolve';
import { changeTab, flagsOf, historyOf, patch, type Step } from './state';
import type { ClosedTab, History, Json, Tab, TabId, TabRoute, TabsState } from './types';

// For `TabsStore.apply`, and in a module of its own: it is loaded only by a window that has a connection to take its tabs off.

/**
 * Moves every route the tabs hold, on screen, in a history or of a closed tab, to the one `to` answers for it; what the page of such a route kept goes with it, its draft too, and a page on screen that moves is drawn again. A route `to` answers
 * nothing for stays. With `anew` every tab `to` answers for is drawn again, also where its route stays: a page behind another keeps what it keeps in state for as long as it is the same page. No question is asked: the pages left are of what can no longer be reached. The same state once there is nothing left to move or to forget. Answers the tabs whose draft went.
 */
export function reroute(
  state: TabsState,
  ctx: Context,
  to: (route: TabRoute) => TabRoute | undefined,
  anew = false,
): Step<readonly TabId[]> {
  /** A tab, or a closed one, with the routes `to` answers for moved and nothing kept of their pages; the very same when that changes nothing. */
  const moved = <
    T extends {
      readonly history: History;
      readonly pageState: Json;
      readonly location: Tab['location'];
      readonly said?: Tab['said'];
    },
  >(
    held: T,
  ): T => {
    const { entries, index, states } = held.history;
    const answers = entries.map(to);
    const here = to(held.location.route);
    const goes = here !== undefined && !sameRoute(here, held.location.route);
    const redrawn = here !== undefined && (anew || goes);
    const rewritten =
      answers.some((route, at) => route !== undefined && !sameRoute(route, entries[at])) ||
      states?.some((kept, at) => kept !== null && answers[at] !== undefined) === true;
    if (
      !redrawn &&
      !rewritten &&
      (here === undefined || (held.pageState === null && held.said === undefined))
    ) {
      return held;
    }

    return {
      ...held,
      // What a view said of the tab named something there: it is not said again of what can no longer be reached.
      said: here === undefined ? held.said : undefined,
      history: rewritten
        ? historyOf(
            entries.map((route, at) => answers[at] ?? route),
            index,
            states?.map((kept, at) => (answers[at] === undefined ? kept : null)),
          )
        : held.history,
      pageState: here === undefined ? held.pageState : null,
      location: redrawn
        ? Object.freeze({
            route: here,
            key: ctx.plugins.look(here).key,
            generation: held.location.generation + 1,
          })
        : held.location,
    };
  };

  const dropped: TabId[] = [];
  const tabs: Record<TabId, Tab> = { ...state.tabs };
  let changed = false;
  for (const id of state.order) {
    const tab = state.tabs[id];
    let next = moved(tab);
    if ((tab.flags.reported || tab.flags.holding) && to(tab.location.route) !== undefined) {
      dropped.push(id);
      next = { ...next, flags: flagsOf({ ...tab.flags, reported: false, holding: false }) };
    }

    if (next !== tab) {
      changed = true;
      tabs[id] = changeTab(
        next,
        next.location === tab.location && next.said === tab.said
          ? {}
          : { face: ctx.plugins.look(next.location.route).face, reveal: undefined },
      );
    }
  }

  const closed = state.closed.map((entry): ClosedTab => {
    const next = moved(entry);
    if (next === entry) {
      return entry;
    }

    changed = true;
    return Object.freeze(
      next.location === entry.location
        ? next
        : { ...next, face: ctx.plugins.look(next.location.route).face },
    );
  });
  return {
    state: changed
      ? patch(state, { tabs: Object.freeze(tabs), closed: Object.freeze(closed) })
      : state,
    result: dropped,
  };
}
