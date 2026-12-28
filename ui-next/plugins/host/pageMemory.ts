import { useMemo } from 'react';
import type { PageMemory } from '../../page';
import { useDrawnPage, type TabId, type TabsStore } from '../../shell';

/**
 * A page's memory (`PageMemory`) in this window: the `pageState` of the tab the page is in. The tab model keeps it for as long as the tab is open and the window lives and never saves it to disk, and gives it back
 * when the tab is reloaded, when the tab is closed and reopened, and when the keep-alive cap let the page go and it is drawn again. When the tab moves to another entry of its history the entry it leaves keeps it, and
 * Back and Forward give it back to the page of that entry (`shell/core/tabs/resolve.ts`, `pushed` and `stepped`, H7); a navigation to a place the tab has been at starts with it, except where the page was scrolled.
 * It is held to the page it is drawn for (`current`): once the tab is at another page (this one is held on screen while that page loads, or is on its way out), the tab's state is that page's, so a write does nothing and a
 * read gives what this page last had.
 */
export function pageMemoryOf(tabs: TabsStore, tab: TabId, current: () => boolean): PageMemory {
  const stateOf = () => tabs.selectors.tab(tabs.getSnapshot(), tab)?.pageState;
  // What the page last had of its entry, while the tab was at it.
  let seen = current() ? stateOf() : undefined;
  return {
    read: () => {
      if (current()) {
        seen = stateOf();
      }

      return seen;
    },
    write: (value) => {
      if (!current()) {
        return;
      }

      tabs.setPageState(tab, value);
      seen = stateOf();
    },
  };
}

/** A page drawn outside a page host (a test that draws a page alone) is always at its tab. */
const always = () => true;

/**
 * The memory of the page this component is drawn in, held to that page (`useDrawnPage`): a page the tab left, held on screen while the page it moved to loads, reads what it had and writes nothing into the page the tab is at. The same object for as long as the page is,
 * so the page's own hooks may depend on it.
 */
export function usePageMemory(tabs: TabsStore, tab: TabId): PageMemory {
  const current = useDrawnPage()?.current ?? always;
  return useMemo(() => pageMemoryOf(tabs, tab, current), [tabs, tab, current]);
}
