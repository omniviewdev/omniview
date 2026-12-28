import { useMemo, useSyncExternalStore } from 'react';
import type { TabRoute } from '../../../shell/core/tabs';
import { routeKey } from '../context/contributions';
import type { PageFrames } from './frameLifetime';

/**
 * The generation `route` became open in: 0 while no tab is at it, and greater each time a tab is at it again (`PageFrames.generation`). A page publishes its frame in an effect that depends on it: a page that stays mounted while its tab goes
 * to another route cannot publish, and when the tab comes back the page has the same route object, so only this changing says that its frame has to be published again, also when the tab left and came back in one batch. It changes only
 * when the routes the open tabs are at change, never for a title, a scroll or a draft.
 */
export function useRouteGeneration(frames: PageFrames, route: TabRoute): number {
  const key = useMemo(() => routeKey(route), [route]);
  return useSyncExternalStore(frames.subscribeOpen, () => frames.generation(key));
}
