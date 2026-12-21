import { useMemo, useSyncExternalStore } from 'react';
import type { TabRoute } from '../../shell/core/tabs';
import { routeKey } from './contributions';
import type { PageFrames } from './frameLifetime';

/**
 * Whether an open tab is at `route`. A page publishes its frame in an effect that reads it: a page that stays mounted while its tab goes to another route cannot publish (`PageFrames`), and when the tab comes back to the route the
 * page has the same route object, so only this changing says that its frame has to be published again. It changes only when the routes the open tabs are at change, never for a title, a scroll or a draft.
 */
export function useRouteOpen(frames: PageFrames, route: TabRoute): boolean {
  const key = useMemo(() => routeKey(route), [route]);
  return useSyncExternalStore(frames.subscribeOpen, () => frames.isOpen(key));
}
