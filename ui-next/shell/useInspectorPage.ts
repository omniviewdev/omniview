import { useState } from 'react';
import type { TabsStore } from './core/tabs';
import { useActiveId, useLocation } from './tabs/hooks';
import type { PageTab } from './tabs/PageHost';

/**
 * Which page the right region belongs to: the tab on screen and the page it shows, by the page host's own key (`pageKey`, by default the place) and its generation. Another tab, another page and a reload are another region, which is
 * drawn from scratch: its content does not carry its state over, and it remembers the focus again. Empty while no tab is on screen.
 */
export function useInspectorPage(tabs: TabsStore, pageKey: ((tab: PageTab) => string) | undefined): string {
  const id = useActiveId(tabs);
  const location = useLocation(tabs, id);
  return id === null || location === undefined ? '' : `${String(id)}|${pageKey?.({ id, location }) ?? location.key}|${String(location.generation)}`;
}

/**
 * Whether the right region that is drawn now OPENED, by an action in the page on screen: its registration appeared (there was none), and the page and the window's room are the ones of the render before. A region that is drawn for another
 * reason (another tab was shown, the window widened and drew a registration that was there) did not open, and takes no focus. The answer holds until the page, the registration or the room changes again, which is read where the region mounts.
 */
export function useInspectorOpening(page: string, registered: boolean, room: boolean): boolean {
  const [seen, setSeen] = useState({ page, registered, room, opening: false });
  if (seen.page !== page || seen.registered !== registered || seen.room !== room) {
    setSeen({ page, registered, room, opening: seen.page === page && !seen.registered && registered && room });
  }

  return seen.opening;
}
