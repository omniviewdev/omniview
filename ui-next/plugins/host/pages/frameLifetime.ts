import type { TabRoute, TabsState, TabsStore } from '../../../shell/core/tabs';
import { routeKey, type PageFrame } from '../context/contributions';
import { Published } from '../context/published';

// A page frame (what a mounted page told the window of itself: its tab, its path, its scope lane) is kept by the route's key, because two tabs at one route show one page and the model asks `Contributions.describe` by route.
// A page publishes it when it mounts and never takes it back, so a table that held every frame would grow with every route a person ever visited. A frame lives as long as a tab is at its route:
//  - a page may publish only for a route an open tab is at, so a page that is held while its tab goes elsewhere cannot bring its frame back;
//  - when the routes the open tabs are at change, each frame whose route no tab is at is dropped;
//  - a page whose route is a tab's again (Back, to a page that stayed mounted) is told, and publishes again (`useRouteGeneration`).
// A name a frame's lane said for a connection was learned into `ConnectionNames` as the page published (`createContributions`), by the connection the route names, so it outlives the frame.

const noRoutes: readonly TabRoute[] = [];
const noGenerations: ReadonlyMap<string, number> = new Map();

/** The frames the window's pages published, by `routeKey`, kept for the routes the open tabs are at. */
export class PageFrames extends Published<PageFrame> {
  private tabs: TabsStore | undefined;
  private seen: TabsState | undefined;
  /** The route of each open tab, in strip order, as the tabs last held them. */
  private routes: readonly TabRoute[] = noRoutes;
  /** The key of each route an open tab is at, and the generation it became open in. Held only for open routes. */
  private generations: ReadonlyMap<string, number> = noGenerations;
  private counter = 0;

  /** The tab model whose routes decide which frames are kept. Until it is given no tab is open, and no frame is held. */
  follow(tabs: TabsStore): void {
    this.tabs = tabs;
  }

  /** Whether an open tab is at the route with this key. */
  isOpen = (key: string): boolean => this.generation(key) > 0;

  /**
   * The generation the route with this key became open in: a number that is greater each time the route becomes open again, however quickly, and 0 while no tab is at it. A page that depends on it publishes again when its route is back,
   * also when a tab left and returned before the page was drawn again and `isOpen` was true both times.
   */
  generation = (key: string): number => this.open().get(key) ?? 0;

  /** Tells `listener` after a change of the set of routes the open tabs are at, and after no other change of the tabs: not a title, a scroll, a reorder, or one of two tabs at a route closing. Answers the function that stops it. */
  subscribeOpen = (listener: () => void): (() => void) =>
    this.tabs?.subscribeTo(
      () => this.open(),
      () => {
        listener();
      },
    ) ?? (() => undefined);

  /** Holds the frame of a route an open tab is at. A frame for any other route is refused: nobody is told, and the answer is false. */
  override publish(key: string, value: PageFrame): boolean {
    return this.isOpen(key) && super.publish(key, value);
  }

  /**
   * Drops the frames of routes no open tab is at now, and again each time the routes the tabs are at change. A page under the window may have published and moved its own tab before this is attached: what it left is dropped at once.
   * Answers the function that stops it.
   */
  attach(): () => void {
    this.drop(this.isOpen);
    return this.subscribeOpen(() => {
      this.drop(this.isOpen);
    });
  }

  /** The routes the open tabs are at, with their generations: the same map while that set is the same, however else the tabs changed. */
  private open(): ReadonlyMap<string, number> {
    const state = this.tabs?.getSnapshot();
    if (state === undefined || state === this.seen) {
      return this.generations;
    }

    this.seen = state;
    if (this.sameRoutes(state)) {
      return this.generations;
    }

    const routes: TabRoute[] = [];
    const generations = new Map<string, number>();
    let moved = false;
    for (const id of state.order) {
      const route = state.tabs[id]?.location.route;
      if (route === undefined) {
        continue;
      }

      routes.push(route);
      const key = routeKey(route);
      if (!generations.has(key)) {
        const held = this.generations.get(key);
        moved = moved || held === undefined;
        generations.set(key, held ?? ++this.counter);
      }
    }

    this.routes = routes;
    if (!moved && generations.size === this.generations.size) {
      return this.generations;
    }

    this.generations = generations;
    return generations;
  }

  /** Whether the open tabs are at the routes `routes` holds, in the same order: nothing is made to answer it. */
  private sameRoutes(state: TabsState): boolean {
    let at = 0;
    for (const id of state.order) {
      const route = state.tabs[id]?.location.route;
      if (route !== undefined && this.routes[at++] !== route) {
        return false;
      }
    }

    return at === this.routes.length;
  }
}
