import type { TabRoute, TabsStore } from '../../shell/core/tabs';
import { routeKey, type PageFrame } from './contributions';
import type { Published } from './published';

// A page frame (what a mounted page told the window of itself: its tab, its path, its scope lane) is kept by the route's key, because two tabs at one route show one page and the model asks `Contributions.describe`
// by route. It is published when the page mounts and never taken back by its publisher, so the table would grow with every route a person ever visited. It lives as long as a tab is at its route: when the strip changes,
// each frame whose route no open tab is at is dropped. A name a frame said for a connection was learned into `ConnectionNames` as the page published (`createContributions`), so it outlives the frame.

/** The routes of the open tabs, in strip order; the same objects while no tab was navigated, which is how `follow` tells a change of the strip's places from any other change. */
const routesOf = (tabs: TabsStore): readonly TabRoute[] => {
  const state = tabs.getSnapshot();
  return state.order.flatMap((id) => {
    const route = state.tabs[id]?.location.route;
    return route === undefined ? [] : [route];
  });
};

const sameRoutes = (a: readonly TabRoute[], b: readonly TabRoute[]): boolean => a.length === b.length && a.every((route, index) => route === b[index]);

/**
 * Drops the frames of routes no open tab is at, after each change of the strip's places (a tab closed, moved to another route, or its history stepped). Nothing is read on a clock: it is the tab model's own change that
 * asks. Answers the function that stops it.
 */
export function dropFramesOfClosedRoutes(tabs: TabsStore, frames: Published<PageFrame>): () => void {
  return tabs.subscribeTo(
    () => routesOf(tabs),
    (routes) => {
      const open = new Set(routes.map(routeKey));
      frames.drop((key) => open.has(key));
    },
    sameRoutes,
  );
}
