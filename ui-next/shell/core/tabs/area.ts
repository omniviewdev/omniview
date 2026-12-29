import type { Plugins } from './plugins';
import { historyOf } from './state';
import type { AreaKey, History, PersistedHistory, Tab, TabId, TabRoute, TabsState } from './types';

// The area a page belongs to: the connection it is read in, the pages of its app that are read in none, or the window's own pages. A tab never leaves its area: what is opened from it in another is another tab.
// Only the host knows the last two (`Contributions.area`); without its word a route says its area alone where it names a connection.

/** The area of the pages of one connection of a plugin, whichever plugin draws them. */
export const connectionArea = (plugin: string, connection: string): AreaKey =>
  JSON.stringify(['connection', plugin, connection]);

/** What the host says (`Contributions.area`) of a page whose plugin has not loaded: which area it is of is not known. Not `undefined`, which is a page that waits for a choice. */
export const UNKNOWN_AREA: AreaKey = 'unknown';

/** The area a route says by itself. */
export function areaByRoute(route: TabRoute): AreaKey | undefined {
  const key = route.kind === 'extension-view' ? route.connection : route.params.connection;
  return typeof key === 'string' ? connectionArea(route.plugin, key) : undefined;
}

type Areas = Pick<Plugins, 'area'>;

/** The area of a page, where it says one. */
export function areaOfRoute(areas: Areas, route: TabRoute): AreaKey | undefined {
  const area = areas.area(route);
  return area === UNKNOWN_AREA ? undefined : area;
}

/** The one area that a history leads through: that of the entry it is at, else, while that page says none (it waits for a choice, or its plugin loads), of the nearest one that does. */
function areaOfHistory(areas: Areas, { entries, index }: PersistedHistory): AreaKey | undefined {
  for (let far = 0; far < entries.length; far += 1) {
    for (const at of [index - far, index + far]) {
      const entry = entries[at];
      const area = entry === undefined ? undefined : areaOfRoute(areas, entry);
      if (area !== undefined) {
        return area;
      }
    }
  }

  return undefined;
}

/** The area of a tab. None for a page that still waits for a choice of its connection: the first one chosen fills the tab, and is its area from then on. */
export const areaOfTab = (areas: Areas, { history }: Pick<Tab, 'history'>): AreaKey | undefined =>
  areaOfHistory(areas, history);

/** Whether a tab may go to `to`: the page is in its area, or the tab has none and the page is of the same plugin. An empty tab takes any. While the area of either page is not known, nothing may: it could be another one. */
export function sameArea(
  areas: Areas,
  tab: Pick<Tab, 'history' | 'location' | 'face'>,
  to: TabRoute,
): boolean {
  if (tab.face.empty === true && tab.history.entries.length === 1) {
    return true;
  }

  const there = areas.area(to);
  if (there === UNKNOWN_AREA || areas.area(tab.location.route) === UNKNOWN_AREA) {
    return false;
  }

  const own = areaOfTab(areas, tab);
  return own === undefined ? tab.location.route.plugin === to.plugin : own === there;
}

/** Whether a step in the history of a tab may lead to `entry`: a page of its area, or one that waits for a choice, which the tab was filled from. An older build moved a tab between connections, and a page of a plugin that loads later says only then that it is of another. */
export const mayStep = (
  areas: Areas,
  tab: Pick<Tab, 'history' | 'location' | 'face'>,
  entry: TabRoute,
): boolean => areas.area(entry) === undefined || sameArea(areas, tab, entry);

/** The tabs of the area of a tab, in the order of the strip: those of its connection, whichever plugin draws them. */
export function inArea(state: TabsState, areas: Areas, id: TabId): readonly TabId[] {
  const tab = state.tabs[id];
  if (!tab) {
    return [];
  }

  const own = areaOfTab(areas, tab);
  return state.order.filter((other) => {
    const { [other]: each } = state.tabs;
    return (
      areaOfTab(areas, each) === own &&
      (own !== undefined || each.location.route.plugin === tab.location.route.plugin)
    );
  });
}

/** A history read back, without the entries that are surely of another area than the tab: an older build moved a tab between connections. One of a page that says no area stays. */
export function withinArea(areas: Areas, history: History): History {
  const own = areaOfHistory(areas, history);
  const kept = history.entries.map((entry) => {
    const area = areaOfRoute(areas, entry);
    return area === undefined || area === own;
  });
  return kept.every(Boolean)
    ? history
    : historyOf(
        history.entries.filter((_entry, i) => kept[i]),
        kept.slice(0, history.index).filter(Boolean).length,
      );
}
