import { createContext, useContext, useSyncExternalStore } from 'react';
import type { Location, TabId, TabsStore } from '../core/tabs';

/**
 * What the page host tells each page it draws (`PageHost`'s layers): the tab, the location the page is drawn for, and whether the tab is still at that page. A page the tab left is held on screen while the page it moved to loads: it keeps the location it was drawn for,
 * and what it reads and writes of its tab (its route, its memory) is its own entry's, never the next page's.
 */
export type DrawnPage = {
  readonly id: TabId;
  /** Where the page is: the tab's location, but for a page the tab left, which keeps its own while it is held. A page that keeps part of its route in its own state (`pageKey`) is given each place the tab goes to within it. */
  readonly location: Location;
  /**
   * Whether the tab is at this page now, at the moment it is asked: false once the tab moved to another page (this one is held on screen, or on its way out) and once the tab is gone. A page that keeps part of its route in its own state is at its page wherever that part
   * goes, in the moment after the page moved the tab itself too. A page asks before it writes to its tab.
   */
  readonly current: () => boolean;
};

export const DrawnPageContext = createContext<DrawnPage | null>(null);

/** The page this component is drawn in, or `null` for a component drawn outside a page host (a test that draws a page alone). */
export function useDrawnPage(): DrawnPage | null {
  return useContext(DrawnPageContext);
}

const noop = () => undefined;
/** The subscription of a page drawn by the host, which follows its layer and not its tab: nothing to hear. */
const quiet = () => noop;

/**
 * Where the page this component is in was drawn (`DrawnPage.location`): a page the tab left reads its own location while it is held, not the place the tab went to. Outside a page host, where the tab is now. A page drawn by the host follows its layer, so it subscribes to
 * nothing in the model.
 */
export function usePageLocation(store: TabsStore, id: TabId): Location | undefined {
  const drawn = useDrawnPage();
  const live = useSyncExternalStore(drawn === null ? store.subscribe : quiet, () =>
    drawn === null ? store.selectors.location(store.getSnapshot(), id) : undefined,
  );
  return drawn === null ? live : drawn.location;
}
