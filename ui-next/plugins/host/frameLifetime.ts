import type { TabRoute, TabsState, TabsStore } from '../../shell/core/tabs';
import { routeKey, type PageFrame } from './contributions';
import { Published } from './published';

// A page frame (what a mounted page told the window of itself: its tab, its path, its scope lane) is kept by the route's key, because two tabs at one route show one page and the model asks `Contributions.describe` by route.
// A page publishes it when it mounts and never takes it back, so a table that held every frame would grow with every route a person ever visited. A frame lives as long as a tab is at its route:
//  - a page may publish only for a route an open tab is at, so a page that is held while its tab goes elsewhere cannot bring its frame back;
//  - when the routes the open tabs are at change, each frame whose route no tab is at is dropped;
//  - a page whose route is a tab's again (Back, to a page that stayed mounted) is told, and publishes again (`useRouteOpen`).
// A name a frame's lane said for a connection was learned into `ConnectionNames` as the page published (`createContributions`), by the connection the route names, so it outlives the frame.

const noRoutes: readonly TabRoute[] = [];
const noKeys: ReadonlySet<string> = new Set();

/** The frames the window's pages published, by `routeKey`, kept for the routes the open tabs are at. */
export class PageFrames extends Published<PageFrame> {
  private tabs: TabsStore | undefined;
  private seen: TabsState | undefined;
  private routes: readonly TabRoute[] = noRoutes;
  private keys: ReadonlySet<string> = noKeys;

  /** The tab model whose routes decide which frames are kept. Until it is given no tab is open, and no frame is held. */
  follow(tabs: TabsStore): void {
    this.tabs = tabs;
  }

  /** Whether an open tab is at the route with this key. */
  isOpen = (key: string): boolean => this.open().has(key);

  /** Tells `listener` after a change of the set of routes the open tabs are at, and after no other change of the tabs. Answers the function that stops it. */
  subscribeOpen = (listener: () => void): (() => void) => this.tabs?.subscribeTo(() => this.open(), () => {
    listener();
  }) ?? (() => undefined);

  /** Holds the frame of a route an open tab is at. A frame for any other route is refused: nobody is told, and the answer is false. */
  override publish(key: string, value: PageFrame): boolean {
    return this.isOpen(key) && super.publish(key, value);
  }

  /** Drops the frames of routes no open tab is at, each time the routes the tabs are at change. Answers the function that stops it. */
  attach(): () => void {
    return this.subscribeOpen(() => {
      this.drop(this.isOpen);
    });
  }

  /** The keys of the routes the open tabs are at: the same set while no tab was moved, however else the tabs changed. */
  private open(): ReadonlySet<string> {
    const state = this.tabs?.getSnapshot();
    if (state === undefined || state === this.seen) {
      return this.keys;
    }

    this.seen = state;
    const routes: TabRoute[] = [];
    let same = true;
    for (const id of state.order) {
      const route = state.tabs[id]?.location.route;
      if (route !== undefined) {
        same = same && this.routes[routes.length] === route;
        routes.push(route);
      }
    }

    if (!same || routes.length !== this.routes.length) {
      this.routes = routes;
      this.keys = new Set(routes.map(routeKey));
    }

    return this.keys;
  }
}
