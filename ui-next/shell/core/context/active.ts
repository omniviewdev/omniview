import type { Location, Tab, TabId, TabsState } from '../tabs/types';

/** The page on screen: the tab, the visit that shows it, and where it is. */
export type ActivePage = { readonly tabId: TabId; readonly visit: number; readonly location: Location; readonly tab: Tab };

/**
 * The one reader of the tab on screen: every reader of "the page the person is on" asks this, so that the window works it out once. It answers `before` itself while the tab on screen, its visit, its location and the tab are the same objects,
 * so a reader that holds the answer is told nothing by a change of another tab, a reorder, or a title or flag of a tab that is not on screen. Another tab, a new visit (a switch and back), a navigation or a change of the tab's own members
 * (a title, a flag) is a new answer. `undefined` when no tab is on screen.
 */
export function activePageOf(state: TabsState, before?: ActivePage): ActivePage | undefined {
  const { active: tabId } = state;
  if (tabId === null) {
    return undefined;
  }

  const tab = state.tabs[tabId];
  if (tab === undefined) {
    return undefined;
  }

  const visit = state.activeVisit;
  if (before?.tabId === tabId && before.visit === visit && before.location === tab.location && before.tab === tab) {
    return before;
  }

  return Object.freeze({ tabId, visit, location: tab.location, tab });
}

/** What a window's frame needs of the page on screen: which tab, which visit, and where. Unlike `ActivePage` it does not change with the tab's own title or flags. `tabId` is `null` while no tab is on screen. */
export type ActivePlace = { readonly tabId: TabId | null; readonly visit: number; readonly location: Location | undefined };

/** The tab model's store as the reader needs it: its current state. */
type TabsRead = { readonly getSnapshot: () => TabsState };

type Held = { readonly state: TabsState; readonly page: ActivePage | undefined; place: ActivePlace | undefined };

// One answer for each store: the window works the page on screen out once for a state, whatever the number of readers. The key is the store's own `getSnapshot`, which a wrapper of the store shares (the window's strip for the person is the store with its own
// `open` and `close`), so the readers of both ask one answer; two windows share nothing, and an answer goes with its store.
const held = new WeakMap<TabsRead['getSnapshot'], Held>();

function heldOf(tabs: TabsRead, state: TabsState): Held {
  const last = held.get(tabs.getSnapshot);
  if (last?.state === state) {
    return last;
  }

  const next: Held = { state, page: activePageOf(state, last?.page), place: last?.place };
  held.set(tabs.getSnapshot, next);
  return next;
}

/**
 * The page on screen in a window's tab model, for every reader that has the store and not a state of its own: the same answer as `activePageOf` (and the same object while it is the same), worked out once for a state however many readers ask. `state` is
 * the store's own, unless a reader holds one it was told of (a selector run by the store).
 */
export function activePageIn(tabs: TabsRead, state: TabsState = tabs.getSnapshot()): ActivePage | undefined {
  return heldOf(tabs, state).page;
}

/** Where the window's frame is: the same object until the tab on screen, its visit or its location changes, so a frame that holds it is not drawn again for a change of the tab's title or flags. */
export function activePlaceIn(tabs: TabsRead, state: TabsState = tabs.getSnapshot()): ActivePlace {
  const answer = heldOf(tabs, state);
  const { page } = answer;
  const tabId = page?.tabId ?? null;
  const visit = state.activeVisit;
  const where = page?.location;
  const before = answer.place;
  if (before?.tabId === tabId && before.visit === visit && before.location === where) {
    return before;
  }

  const place: ActivePlace = Object.freeze({ tabId, visit, location: where });
  answer.place = place;
  return place;
}
