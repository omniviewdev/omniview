import type { Location, Tab, TabId, TabsState } from '../tabs/types';

/** The page on screen: the tab, the visit that shows it, and where it is. */
export type ActivePage = {
  readonly tabId: TabId;
  readonly visit: number;
  readonly location: Location;
  readonly tab: Tab;
};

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
  if (
    before?.tabId === tabId &&
    before.visit === visit &&
    before.location === tab.location &&
    before.tab === tab
  ) {
    return before;
  }

  return Object.freeze({ tabId, visit, location: tab.location, tab });
}
